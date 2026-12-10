// Package payment 는 결제 모듈이다. 낼 돈(charges)과 결제 시도(payment_attempts) 장부를 맡는다
// (architecture.md C4, implementation-plan.md 3.4).
//
// 순서는 기기 선점 → 장부 기록 → 토스 호출이다. 승인 금액은 브라우저 값이 아니라 장부 값을 쓰고,
// 승인 요청에는 결제 시도 ID 를 멱등키로 붙인다. 승인 결과는 승인·실패·모름 셋으로 다루고,
// 모르면 1분 대사가 토스에 조회해 확정한다 (AD-I002).
//
// 결제는 대여를 import 하지 않는다. 대여는 RentalGate 로만 부른다 (의존 규칙 3).
package payment

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"sync"
	"time"

	"campusmobility/internal/port/clock"
	portpay "campusmobility/internal/port/payment"
	"campusmobility/internal/port/store"
)

// ChargeKind 는 낼 돈의 종류다.
type ChargeKind string

const (
	KindPrepaid ChargeKind = "prepaid" // 선결제
	KindExtra   ChargeKind = "extra"   // 추가 요금. open 이면 곧 미납이다
)

// NewCharge 는 새로 기록할 낼 돈이다.
type NewCharge struct {
	UserID    string
	Kind      ChargeKind
	Amount    int64
	OrderName string
}

// Charge 는 기록된 낼 돈이다.
type Charge struct {
	ID        string
	UserID    string
	Kind      ChargeKind
	Amount    int64
	OrderName string
	Status    string
}

// Checkout 은 결제창을 여는 데 필요한 값이다.
type Checkout struct {
	AttemptID string
	OrderID   string
	OrderName string
	Amount    int64
	Kind      string // "demo" 또는 "toss"
	URL       string // demo: 가짜 결제창 주소
	ClientKey string // toss: 결제창 클라이언트 키
}

// RentalGate 는 결제가 정의하고 대여가 구현한다 (implementation-plan.md 3.3).
type RentalGate interface {
	// CanApprove 는 승인 요청 직전 예약이 아직 유효한지 확인한다 (원칙 9).
	// 유효하면 대여를 "승인 확인 중"으로 옮기고 true 를 돌려준다.
	CanApprove(ctx context.Context, chargeID string) (bool, error)
	OnPaid(ctx context.Context, chargeID string) error
	OnFailed(ctx context.Context, chargeID string, reason string) error
	// OnPaidTooLate 는 이미 풀어 준 예약이 뒤늦게 승인된 경우다. 대여는 환불을 요청해야 한다.
	OnPaidTooLate(ctx context.Context, chargeID string) error
}

// Service 는 대여가 부르는 결제 기능이다 (implementation-plan.md 3.3).
type Service interface {
	// CreateCharge 는 예약 트랜잭션 안에서 낼 돈을 기록한다.
	CreateCharge(ctx context.Context, tx store.Tx, c NewCharge) (Charge, error)
	// StartAttempt 는 결제 시도를 "준비됨"으로 기록하고 주문번호를 발급한다. 토스를 부르지 않는다.
	StartAttempt(ctx context.Context, chargeID string) (Checkout, error)
	// RequestRefund 는 기록만 한다. 결제 전이면 낼 돈을 취소하고, 결제 후면 환불 요청을 남긴다.
	RequestRefund(ctx context.Context, tx store.Tx, chargeID string, reason string) error
	HasUnpaid(ctx context.Context, userID string) (bool, error)
}

// Config 는 결제 흐름의 설계 상수와 결제창 종류다. 값은 조립하는 곳(cmd/server/app)에서 넣는다.
type Config struct {
	CheckoutKind    string // "demo" 또는 "toss"
	DemoCheckoutURL string // 예: /demo/pay
	TossClientKey   string

	ApproveTimeout time.Duration // 승인 응답을 기다리는 최대 시간 (60초)
	WaitForResult  time.Duration // 리다이렉트 요청을 붙잡아 두는 시간. 넘으면 "결제 확인 중" (5초)
	ReconcileAfter time.Duration // 요청 후 이 시간이 지난 시도만 대사한다 (60초)
	ReviewAfter    time.Duration // 요청 후 이 시간이 지나도 모르면 "확인 필요" (5분)
}

// Result 는 결제창에서 돌아온 학생에게 보여 줄 결과다.
type Result string

const (
	ResultDone    Result = "done"
	ResultPending Result = "pending"
	ResultFailed  Result = "failed"
)

// ErrRefundNotReady 는 결제 완료 후 환불이다. ③ 단계에서 만든다.
var ErrRefundNotReady = errors.New("결제 완료 후 환불은 아직 구현되지 않았습니다 (③ 단계)")

// Module 은 결제 모듈이다.
type Module struct {
	db    store.DB
	gw    portpay.Gateway
	clock clock.Clock
	cfg   Config

	mu   sync.RWMutex
	gate RentalGate

	bg sync.WaitGroup // 뒤에서 승인 응답을 기다리는 작업
}

var _ Service = (*Module)(nil)

// New 는 결제 모듈을 만든다. 대여 모듈을 만든 뒤 SetGate 로 연결한다.
func New(db store.DB, gw portpay.Gateway, c clock.Clock, cfg Config) *Module {
	return &Module{db: db, gw: gw, clock: c, cfg: cfg}
}

// SetGate 는 대여 모듈을 연결한다.
func (m *Module) SetGate(g RentalGate) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.gate = g
}

func (m *Module) rentalGate() RentalGate {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.gate
}

// Wait 는 뒤에서 진행 중인 승인 작업이 끝날 때까지 기다린다 (종료와 테스트용).
func (m *Module) Wait() { m.bg.Wait() }

func newID(prefix string) string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return prefix + hex.EncodeToString(b)
}

// CreateCharge 는 낼 돈을 "미결제"로 기록한다.
func (m *Module) CreateCharge(ctx context.Context, tx store.Tx, c NewCharge) (Charge, error) {
	if c.Amount <= 0 || (c.Kind != KindPrepaid && c.Kind != KindExtra) || c.UserID == "" {
		return Charge{}, fmt.Errorf("잘못된 낼 돈: %+v", c)
	}
	ch := Charge{ID: newID("chg_"), UserID: c.UserID, Kind: c.Kind, Amount: c.Amount, OrderName: c.OrderName, Status: "open"}
	_, err := tx.Exec(ctx, `
		INSERT INTO charges (id, user_id, kind, amount, order_name, status, created_at)
		VALUES ($1, $2, $3, $4, $5, 'open', $6)`,
		ch.ID, ch.UserID, string(ch.Kind), ch.Amount, ch.OrderName, m.clock.Now())
	return ch, err
}

// StartAttempt 는 결제 시도를 만들고 결제창 정보를 돌려준다.
func (m *Module) StartAttempt(ctx context.Context, chargeID string) (Checkout, error) {
	var amount int64
	var orderName, status string
	found, err := store.One(ctx, m.db, `SELECT amount, order_name, status FROM charges WHERE id = $1`,
		[]any{chargeID}, &amount, &orderName, &status)
	if err != nil {
		return Checkout{}, err
	}
	if !found || status != "open" {
		return Checkout{}, fmt.Errorf("결제할 수 없는 낼 돈: %s (%s)", chargeID, status)
	}
	co := Checkout{AttemptID: newID("att_"), OrderID: newID("ord_"), OrderName: orderName, Amount: amount, Kind: m.cfg.CheckoutKind}
	if _, err := m.db.Exec(ctx, `
		INSERT INTO payment_attempts (id, charge_id, order_id, amount, status, created_at)
		VALUES ($1, $2, $3, $4, 'prepared', $5)`,
		co.AttemptID, chargeID, co.OrderID, amount, m.clock.Now()); err != nil {
		return Checkout{}, err
	}
	switch m.cfg.CheckoutKind {
	case "demo":
		q := url.Values{"orderId": {co.OrderID}, "amount": {strconv.FormatInt(amount, 10)}, "orderName": {orderName}}
		co.URL = m.cfg.DemoCheckoutURL + "?" + q.Encode()
	case "toss":
		co.ClientKey = m.cfg.TossClientKey
	}
	return co, nil
}

// RequestRefund 는 결제 전 낼 돈을 취소한다. 결제 후 환불은 ③ 단계에서 만든다.
func (m *Module) RequestRefund(ctx context.Context, tx store.Tx, chargeID string, reason string) error {
	var status string
	found, err := store.One(ctx, tx, `SELECT status FROM charges WHERE id = $1 FOR UPDATE`, []any{chargeID}, &status)
	if err != nil || !found {
		return err
	}
	switch status {
	case "open":
		if _, err := tx.Exec(ctx, `UPDATE charges SET status = 'void' WHERE id = $1`, chargeID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE payment_attempts SET status = 'expired', fail_reason = $2, resolved_at = $3
			WHERE charge_id = $1 AND status = 'prepared'`, chargeID, reason, m.clock.Now())
		return err
	case "paid":
		// TODO(③): 환불 요청 기록 후 트랜잭션 밖에서 토스 취소 (멱등키 = 환불 요청 ID).
		return ErrRefundNotReady
	default:
		return nil
	}
}

// HasUnpaid 는 미납(결제되지 않은 추가 요금)이 있는지 알려 준다.
func (m *Module) HasUnpaid(ctx context.Context, userID string) (bool, error) {
	var has bool
	_, err := store.One(ctx, m.db, `SELECT EXISTS (SELECT 1 FROM charges WHERE user_id = $1 AND kind = 'extra' AND status = 'open')`,
		[]any{userID}, &has)
	return has, err
}

type attempt struct {
	id, chargeID, orderID, status string
	amount                        int64
	paymentKey                    *string
	requestedAt                   *time.Time
}

const attemptCols = `id, charge_id, order_id, status, amount, payment_key, requested_at`

func scanAttempt(dest *attempt) []any {
	return []any{&dest.id, &dest.chargeID, &dest.orderID, &dest.status, &dest.amount, &dest.paymentKey, &dest.requestedAt}
}

// ConfirmRedirect 는 결제창에서 성공으로 돌아왔을 때 승인을 요청한다.
// 금액이 장부와 다르면 승인하지 않는다. 승인 결과를 WaitForResult 만큼만 기다리고, 넘으면 "확인 중"을 돌려준다.
func (m *Module) ConfirmRedirect(ctx context.Context, orderID, paymentKey string, amount int64) (Result, error) {
	var a attempt
	found, err := store.One(ctx, m.db, `SELECT `+attemptCols+` FROM payment_attempts WHERE order_id = $1`, []any{orderID}, scanAttempt(&a)...)
	if err != nil {
		return "", err
	}
	if !found {
		return ResultFailed, nil
	}
	switch a.status {
	case "approved":
		return ResultDone, nil
	case "requested", "needs_review":
		return ResultPending, nil
	case "prepared":
	default:
		return ResultFailed, nil
	}
	if amount != a.amount || paymentKey == "" {
		slog.Warn("결제 금액이 장부와 다름. 승인하지 않음", "orderId", orderID, "ledger", a.amount, "redirect", amount)
		return ResultFailed, m.settleFailed(ctx, a.id, "amount_mismatch")
	}
	ok, err := m.rentalGate().CanApprove(ctx, a.chargeID)
	if err != nil {
		return "", err
	}
	if !ok {
		return ResultFailed, m.expireAttempt(ctx, a)
	}
	now := m.clock.Now()
	n, err := m.db.Exec(ctx, `UPDATE payment_attempts SET status = 'requested', payment_key = $2, requested_at = $3
		WHERE id = $1 AND status = 'prepared'`, a.id, paymentKey, now)
	if errors.Is(err, store.ErrUniqueViolation) || (err == nil && n == 0) {
		return ResultPending, nil // 같은 낼 돈의 다른 시도가 이미 진행 중이다 (원칙 8)
	}
	if err != nil {
		return "", err
	}

	done := make(chan portpay.Outcome, 1)
	bgCtx := context.WithoutCancel(ctx)
	m.bg.Go(func() {
		actx, cancel := context.WithTimeout(bgCtx, m.cfg.ApproveTimeout)
		out, err := m.gw.Approve(actx, portpay.ApproveRequest{
			OrderID: a.orderID, PaymentKey: paymentKey, Amount: a.amount, IdempotencyKey: a.id,
		})
		cancel()
		if err != nil {
			slog.Warn("승인 응답 없음. 대사에 맡김", "orderId", a.orderID, "err", err)
			out = portpay.OutcomeUnknown
		}
		if err := m.applyOutcome(bgCtx, a.id, out); err != nil {
			slog.Error("승인 결과 반영 실패", "orderId", a.orderID, "err", err)
		}
		done <- out
	})

	select {
	case out := <-done:
		switch out {
		case portpay.OutcomeApproved:
			return ResultDone, nil
		case portpay.OutcomeFailed:
			return ResultFailed, nil
		}
		return ResultPending, nil
	case <-time.After(m.cfg.WaitForResult):
		return ResultPending, nil
	case <-ctx.Done():
		return ResultPending, nil
	}
}

// FailRedirect 는 결제창에서 실패로 돌아왔을 때 결제 시도를 실패로 기록한다.
func (m *Module) FailRedirect(ctx context.Context, orderID, code string) error {
	var a attempt
	found, err := store.One(ctx, m.db, `SELECT `+attemptCols+` FROM payment_attempts WHERE order_id = $1`, []any{orderID}, scanAttempt(&a)...)
	if err != nil || !found || a.status != "prepared" {
		return err
	}
	if code == "" {
		code = "checkout_failed"
	}
	return m.settleFailed(ctx, a.id, code)
}

func (m *Module) applyOutcome(ctx context.Context, attemptID string, out portpay.Outcome) error {
	switch out {
	case portpay.OutcomeApproved:
		return m.settleApproved(ctx, attemptID)
	case portpay.OutcomeFailed:
		return m.settleFailed(ctx, attemptID, "rejected")
	}
	return nil // 모름: 대사가 조회해 확정한다
}

// settleApproved 는 승인을 장부에 반영하고 대여에 알린다. 여러 번 불려도 한 번만 반영된다.
func (m *Module) settleApproved(ctx context.Context, attemptID string) error {
	var prev, chargeID string
	err := m.db.InTx(ctx, func(tx store.Tx) error {
		found, err := store.One(ctx, tx, `SELECT status, charge_id FROM payment_attempts WHERE id = $1 FOR UPDATE`,
			[]any{attemptID}, &prev, &chargeID)
		if err != nil || !found {
			return err
		}
		if prev != "requested" && prev != "needs_review" {
			return nil
		}
		if _, err := tx.Exec(ctx, `UPDATE payment_attempts SET status = 'approved', resolved_at = $2 WHERE id = $1`,
			attemptID, m.clock.Now()); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE charges SET status = 'paid' WHERE id = $1 AND status = 'open'`, chargeID)
		return err
	})
	if err != nil {
		return err
	}
	switch prev {
	case "requested":
		// TODO(③): 반영 직후 서버가 죽으면 대여가 "승인 확인 중"에 남는다. 대여 쪽 시간 초과 처리와 함께 보완.
		return m.rentalGate().OnPaid(ctx, chargeID)
	case "needs_review":
		return m.rentalGate().OnPaidTooLate(ctx, chargeID)
	}
	return nil
}

// settleFailed 는 실패를 장부에 반영한다. 선결제면 낼 돈을 취소하고 대여에 알린다.
func (m *Module) settleFailed(ctx context.Context, attemptID, reason string) error {
	var prev, chargeID, kind string
	err := m.db.InTx(ctx, func(tx store.Tx) error {
		found, err := store.One(ctx, tx, `
			SELECT a.status, a.charge_id, c.kind FROM payment_attempts a JOIN charges c ON c.id = a.charge_id
			WHERE a.id = $1 FOR UPDATE OF a`, []any{attemptID}, &prev, &chargeID, &kind)
		if err != nil || !found {
			return err
		}
		if prev != "prepared" && prev != "requested" && prev != "needs_review" {
			return nil
		}
		if _, err := tx.Exec(ctx, `UPDATE payment_attempts SET status = 'failed', fail_reason = $2, resolved_at = $3 WHERE id = $1`,
			attemptID, reason, m.clock.Now()); err != nil {
			return err
		}
		if kind == string(KindPrepaid) {
			_, err = tx.Exec(ctx, `UPDATE charges SET status = 'void' WHERE id = $1 AND status = 'open'`, chargeID)
		}
		return err
	})
	if err != nil {
		return err
	}
	if prev == "prepared" || prev == "requested" {
		return m.rentalGate().OnFailed(ctx, chargeID, reason)
	}
	return nil
}

// expireAttempt 는 예약이 이미 끝나 승인할 수 없는 시도를 만료로 기록한다.
func (m *Module) expireAttempt(ctx context.Context, a attempt) error {
	return m.db.InTx(ctx, func(tx store.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE payment_attempts SET status = 'expired', fail_reason = 'reservation_gone', resolved_at = $2
			WHERE id = $1 AND status = 'prepared'`, a.id, m.clock.Now()); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE charges SET status = 'void' WHERE id = $1 AND status = 'open'`, a.chargeID)
		return err
	})
}

// Reconcile 은 1분마다 불린다. 요청 후 ReconcileAfter 가 지난 시도와 "확인 필요" 시도를 토스에 조회해 확정한다.
// 돌려주는 값은 살펴본 시도 수다.
func (m *Module) Reconcile(ctx context.Context) (int, error) {
	now := m.clock.Now()
	rows, err := m.db.Query(ctx, `SELECT `+attemptCols+` FROM payment_attempts
		WHERE (status = 'requested' AND requested_at <= $1) OR status = 'needs_review'
		ORDER BY requested_at`, now.Add(-m.cfg.ReconcileAfter))
	if err != nil {
		return 0, err
	}
	var list []attempt
	for rows.Next() {
		var a attempt
		if err := rows.Scan(scanAttempt(&a)...); err != nil {
			rows.Close()
			return 0, err
		}
		list = append(list, a)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	var firstErr error
	for _, a := range list {
		if err := m.reconcileOne(ctx, a, now); err != nil {
			slog.Error("결제 대사 실패", "orderId", a.orderID, "err", err)
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return len(list), firstErr
}

func (m *Module) reconcileOne(ctx context.Context, a attempt, now time.Time) error {
	lctx, cancel := context.WithTimeout(ctx, m.cfg.ApproveTimeout)
	st, err := m.gw.Lookup(lctx, a.orderID)
	cancel()
	if err != nil {
		st = portpay.StatusUnknown
	}
	switch st {
	case portpay.StatusApproved:
		return m.settleApproved(ctx, a.id)
	case portpay.StatusFailed, portpay.StatusNotFound, portpay.StatusCanceled:
		return m.settleFailed(ctx, a.id, "lookup_"+string(st))
	case portpay.StatusAuthOnly:
		// 승인 요청이 토스에 닿지 않았다. 예약이 아직 유효하면 같은 멱등키로 다시 요청한다.
		if a.status == "requested" && a.paymentKey != nil {
			ok, err := m.rentalGate().CanApprove(ctx, a.chargeID)
			if err != nil {
				return err
			}
			if ok {
				actx, cancel := context.WithTimeout(ctx, m.cfg.ApproveTimeout)
				out, err := m.gw.Approve(actx, portpay.ApproveRequest{
					OrderID: a.orderID, PaymentKey: *a.paymentKey, Amount: a.amount, IdempotencyKey: a.id,
				})
				cancel()
				if err == nil && out != portpay.OutcomeUnknown {
					return m.applyOutcome(ctx, a.id, out)
				}
			}
		}
	}
	if a.status == "requested" && a.requestedAt != nil && now.Sub(*a.requestedAt) >= m.cfg.ReviewAfter {
		return m.markNeedsReview(ctx, a)
	}
	return nil
}

// Signal 은 토스 웹훅이 알려 준 주문을 바로 토스에 조회해, 확정된 결과만 반영한다 (원칙 14, F25).
// 웹훅 내용은 믿지 않는다. 확정되지 않았으면 아무것도 하지 않고 1분 대사에 맡긴다.
// 웹훅에 바로 답하도록 뒤에서 처리한다 (Wait 로 기다릴 수 있다).
func (m *Module) Signal(orderID string) {
	if orderID == "" {
		return
	}
	m.bg.Go(func() {
		ctx, cancel := context.WithTimeout(context.Background(), m.cfg.ApproveTimeout)
		defer cancel()
		if err := m.signal(ctx, orderID); err != nil {
			slog.Error("웹훅 신호 처리 실패", "orderId", orderID, "err", err)
		}
	})
}

func (m *Module) signal(ctx context.Context, orderID string) error {
	var a attempt
	found, err := store.One(ctx, m.db, `SELECT `+attemptCols+` FROM payment_attempts
		WHERE order_id = $1 AND status IN ('requested', 'needs_review')`, []any{orderID}, scanAttempt(&a)...)
	if err != nil || !found {
		return err // 모르는 주문이거나 이미 확정된 주문
	}
	st, err := m.gw.Lookup(ctx, orderID)
	if err != nil {
		return err
	}
	switch st {
	case portpay.StatusApproved:
		return m.settleApproved(ctx, a.id)
	case portpay.StatusFailed, portpay.StatusCanceled:
		return m.settleFailed(ctx, a.id, "lookup_"+string(st))
	}
	return nil // 인증만 됨, 없음, 모름: 대사가 정한다
}

// markNeedsReview 는 5분이 지나도 결과를 모르는 시도를 "확인 필요"로 돌리고 예약을 풀어 준다.
func (m *Module) markNeedsReview(ctx context.Context, a attempt) error {
	n, err := m.db.Exec(ctx, `UPDATE payment_attempts SET status = 'needs_review' WHERE id = $1 AND status = 'requested'`, a.id)
	if err != nil || n == 0 {
		return err
	}
	slog.Warn("결제 확인 필요", "orderId", a.orderID)
	return m.rentalGate().OnFailed(ctx, a.chargeID, "needs_review")
}
