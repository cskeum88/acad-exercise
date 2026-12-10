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
// 선결제(KindPrepaid)에만 쓴다. 추가 요금은 이미 끝난 대여의 빚이라 대여에 묻지도 알리지도 않는다.
type RentalGate interface {
	// CanApprove 는 승인 요청 직전 예약이 아직 유효한지 확인한다 (원칙 9).
	// 유효하면 대여를 "승인 확인 중"으로 옮기고 true 를 돌려준다.
	CanApprove(ctx context.Context, chargeID string) (bool, error)
	// OnPaid 는 여러 번 불려도 된다. 이미 확정했으면 nil, 예약이 이미 풀렸으면 ErrNotWaiting 을 감싸 돌려준다.
	OnPaid(ctx context.Context, chargeID string) error
	OnFailed(ctx context.Context, chargeID string, reason string) error
	// OnPaidTooLate 는 이미 풀어 준 예약이 뒤늦게 승인된 경우다. 대여는 환불을 요청해야 한다.
	OnPaidTooLate(ctx context.Context, chargeID string) error
}

// ErrNotWaiting 은 승인을 알렸는데 그 예약이 이미 풀린 경우다. 결제는 OnPaidTooLate 로 환불을 맡긴다.
var ErrNotWaiting = errors.New("승인을 기다리는 예약이 없음")

// Error 는 화면에 보여 줄 수 있는 실패다 (3.5).
type Error struct {
	code, message string
}

func (e *Error) Error() string   { return e.code + ": " + e.message }
func (e *Error) Code() string    { return e.code }
func (e *Error) Message() string { return e.message }

var (
	ErrNoUnpaid          = &Error{"NO_UNPAID", "내지 않은 요금이 없어요"}
	ErrPaymentInProgress = &Error{"PAYMENT_IN_PROGRESS", "결제를 확인하고 있어요. 잠시 후 다시 확인해 주세요"}
)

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

// RequestRefund 는 기록만 한다. 결제 전 낼 돈은 취소하고, 결제한 낼 돈은 환불 요청을 남긴다.
// 토스 취소는 트랜잭션이 끝난 뒤 ProcessRefunds 가 한다 (원칙 12).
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
		var attemptID string
		var amount int64
		found, err := store.One(ctx, tx, `SELECT id, amount FROM payment_attempts WHERE charge_id = $1 AND status = 'approved'`,
			[]any{chargeID}, &attemptID, &amount)
		if err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("결제 완료인데 승인된 결제 시도가 없음: %s", chargeID)
		}
		// 낼 돈 1건에 환불은 1건이다. 이미 요청했으면 그대로 둔다.
		_, err = tx.Exec(ctx, `INSERT INTO refunds (id, charge_id, attempt_id, amount, reason, status, created_at)
			VALUES ($1, $2, $3, $4, $5, 'requested', $6) ON CONFLICT (charge_id) DO NOTHING`,
			newID("rfd_"), chargeID, attemptID, amount, reason, m.clock.Now())
		return err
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

// UnpaidAmount 는 내지 않은 추가 요금의 합이다. 없으면 0 이다.
func (m *Module) UnpaidAmount(ctx context.Context, userID string) (int64, error) {
	var sum int64
	_, err := store.One(ctx, m.db, `SELECT COALESCE(SUM(amount), 0) FROM charges WHERE user_id = $1 AND kind = 'extra' AND status = 'open'`,
		[]any{userID}, &sum)
	return sum, err
}

// PayUnpaid 는 가장 오래된 미납 추가 요금의 결제 시도를 연다 (F31). 진행 중인 시도가 있으면 새로 열지 않는다 (원칙 8).
func (m *Module) PayUnpaid(ctx context.Context, userID string) (Checkout, error) {
	var chargeID string
	var inflight bool
	found, err := store.One(ctx, m.db, `
		SELECT c.id, EXISTS (SELECT 1 FROM payment_attempts a WHERE a.charge_id = c.id AND a.status IN ('requested', 'needs_review'))
		FROM charges c WHERE c.user_id = $1 AND c.kind = 'extra' AND c.status = 'open'
		ORDER BY c.created_at LIMIT 1`, []any{userID}, &chargeID, &inflight)
	if err != nil {
		return Checkout{}, err
	}
	if !found {
		return Checkout{}, ErrNoUnpaid
	}
	if inflight {
		return Checkout{}, ErrPaymentInProgress
	}
	return m.StartAttempt(ctx, chargeID)
}

type attempt struct {
	id, chargeID, orderID, status, kind string
	amount                              int64
	paymentKey                          *string
	requestedAt                         *time.Time
}

// prepaid 는 선결제 시도인지 알려 준다. 선결제만 대여(RentalGate)에 묻고 알린다.
func (a attempt) prepaid() bool { return a.kind == string(KindPrepaid) }

// selectAttempts 뒤에는 a.(결제 시도)와 c.(낼 돈) 별칭으로 조건을 붙인다.
const selectAttempts = `SELECT a.id, a.charge_id, a.order_id, a.status, c.kind, a.amount, a.payment_key, a.requested_at
	FROM payment_attempts a JOIN charges c ON c.id = a.charge_id `

func scanAttempt(dest *attempt) []any {
	return []any{&dest.id, &dest.chargeID, &dest.orderID, &dest.status, &dest.kind, &dest.amount, &dest.paymentKey, &dest.requestedAt}
}

// ConfirmRedirect 는 결제창에서 성공으로 돌아왔을 때 승인을 요청한다.
// 금액이 장부와 다르면 승인하지 않는다. 승인 결과를 WaitForResult 만큼만 기다리고, 넘으면 "확인 중"을 돌려준다.
//
// 순서는 장부 → 대여 → 토스다.
//  1. 낼 돈이 아직 미결제일 때만 시도를 "요청됨"으로 기록한다 (markRequested).
//  2. 선결제면 대여에 예약이 유효한지 묻는다. 유효하면 대여가 "승인 확인 중"으로 바뀐다 (원칙 9).
//  3. 토스에 승인을 요청한다.
//
// 장부를 먼저 적으므로 1과 3 사이 어디서 멈춰도 대사가 "요청됨"을 찾아 마무리한다.
// 토스에 승인이 닿지 않았으면 대사가 예약을 다시 확인해 이어서 승인하거나 실패로 정리한다.
func (m *Module) ConfirmRedirect(ctx context.Context, orderID, paymentKey string, amount int64) (Result, error) {
	var a attempt
	found, err := store.One(ctx, m.db, selectAttempts+`WHERE a.order_id = $1`, []any{orderID}, scanAttempt(&a)...)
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
	if r, err := m.markRequested(ctx, a, paymentKey); r != "" || err != nil {
		return r, err
	}
	if a.prepaid() {
		ok, err := m.rentalGate().CanApprove(ctx, a.chargeID)
		if err != nil {
			return "", err // 시도는 "요청됨"으로 남는다. 대사가 예약을 다시 확인한다
		}
		if !ok {
			// 예약이 이미 끝났다. 토스에 승인을 요청하지 않았으므로 돈은 나가지 않는다.
			return ResultFailed, m.reservationGone(ctx, a.id)
		}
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

// markRequested 는 낼 돈이 아직 미결제일 때만 결제 시도를 "준비됨" → "요청됨"으로 바꾼다.
// 낼 돈을 먼저 잠그므로, 같은 낼 돈에 결제창을 여럿 열었어도 승인 요청은 하나씩만 나가고
// 이미 결제된 낼 돈에는 승인을 다시 요청하지 않는다 (원칙 8).
// 결과가 정해졌으면 그 결과를, 이어서 승인을 요청해야 하면 빈 값을 돌려준다.
func (m *Module) markRequested(ctx context.Context, a attempt, paymentKey string) (Result, error) {
	var res Result
	err := m.db.InTx(ctx, func(tx store.Tx) error {
		var charge string
		if _, err := store.One(ctx, tx, `SELECT status FROM charges WHERE id = $1 FOR UPDATE`, []any{a.chargeID}, &charge); err != nil {
			return err
		}
		now := m.clock.Now()
		if charge != "open" {
			// 다른 결제창으로 이미 냈거나(paid) 예약이 끝나 취소된(void) 낼 돈이다.
			res = ResultFailed
			if charge == "paid" {
				res = ResultDone
			}
			_, err := tx.Exec(ctx, `UPDATE payment_attempts SET status = 'expired', fail_reason = $2, resolved_at = $3
				WHERE id = $1 AND status = 'prepared'`, a.id, "charge_"+charge, now)
			return err
		}
		n, err := tx.Exec(ctx, `UPDATE payment_attempts SET status = 'requested', payment_key = $2, requested_at = $3
			WHERE id = $1 AND status = 'prepared'`, a.id, paymentKey, now)
		if err == nil && n == 0 {
			res = ResultPending // 같은 시도가 동시에 두 번 돌아왔다
		}
		return err
	})
	if errors.Is(err, store.ErrUniqueViolation) {
		return ResultPending, nil // 같은 낼 돈의 다른 시도가 이미 진행 중이다 (원칙 8)
	}
	return res, err
}

// FailRedirect 는 결제창에서 실패로 돌아왔을 때 결제 시도를 실패로 기록한다.
func (m *Module) FailRedirect(ctx context.Context, orderID, code string) error {
	var a attempt
	found, err := store.One(ctx, m.db, selectAttempts+`WHERE a.order_id = $1`, []any{orderID}, scanAttempt(&a)...)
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

// locked 는 정산하려고 잠근 결제 시도와 그 낼 돈이다.
type locked struct {
	status, chargeID, kind, chargeStatus string
}

// lockAttempt 는 낼 돈, 결제 시도 순서로 잠근다. 같은 낼 돈을 다루는 작업(승인 요청, 정산, 환불 요청)이
// 모두 낼 돈부터 잠가야 서로를 기다리다 멈추지 않는다.
func lockAttempt(ctx context.Context, tx store.Tx, attemptID string) (locked, bool, error) {
	var l locked
	found, err := store.One(ctx, tx, `SELECT id, kind, status FROM charges
		WHERE id = (SELECT charge_id FROM payment_attempts WHERE id = $1) FOR UPDATE`, []any{attemptID}, &l.chargeID, &l.kind, &l.chargeStatus)
	if err != nil || !found {
		return l, found, err
	}
	found, err = store.One(ctx, tx, `SELECT status FROM payment_attempts WHERE id = $1 FOR UPDATE`, []any{attemptID}, &l.status)
	return l, found, err
}

// settleApproved 는 승인을 장부에 반영하고 대여에 알린다. 여러 번 불려도 한 번만 반영된다.
// 낼 돈이 이미 결제됐거나 취소된 뒤에 들어온 승인은 돈이 두 번 나간 것이라 이 시도를 환불 요청한다.
func (m *Module) settleApproved(ctx context.Context, attemptID string) error {
	var l locked
	duplicate := false
	err := m.db.InTx(ctx, func(tx store.Tx) error {
		var found bool
		var err error
		if l, found, err = lockAttempt(ctx, tx, attemptID); err != nil || !found {
			return err
		}
		if l.status != "requested" && l.status != "needs_review" {
			return nil
		}
		now := m.clock.Now()
		duplicate = l.chargeStatus != "open"
		// 추가 요금과 두 번째 승인은 대여에 알릴 것이 없다. 추가 요금은 장부만 바꾸면 미납이 풀린다.
		var notified *time.Time
		if l.kind != string(KindPrepaid) || duplicate {
			notified = &now
		}
		if _, err := tx.Exec(ctx, `UPDATE payment_attempts SET status = 'approved', resolved_at = $2, gate_notified_at = $3 WHERE id = $1`,
			attemptID, now, notified); err != nil {
			return err
		}
		if !duplicate {
			_, err = tx.Exec(ctx, `UPDATE charges SET status = 'paid' WHERE id = $1`, l.chargeID)
			return err
		}
		slog.Error("이미 정리된 낼 돈에 승인이 또 들어옴. 이 시도를 환불 요청", "attemptId", attemptID, "charge", l.chargeStatus)
		n, err := tx.Exec(ctx, `INSERT INTO refunds (id, charge_id, attempt_id, amount, reason, status, created_at)
			SELECT $1, charge_id, id, amount, 'duplicate_payment', 'requested', $3 FROM payment_attempts WHERE id = $2
			ON CONFLICT (charge_id) DO NOTHING`, newID("rfd_"), attemptID, now)
		if err == nil && n == 0 {
			slog.Error("이 낼 돈에는 이미 환불 요청이 있어 두 번째 승인을 자동 환불하지 못함. 토스 관리 화면에서 취소 필요", "attemptId", attemptID)
		}
		return err
	})
	if err != nil || l.kind != string(KindPrepaid) || duplicate {
		return err
	}
	prev, chargeID := l.status, l.chargeID
	switch prev {
	case "requested":
		return m.notifyPaid(ctx, attemptID, chargeID, false)
	case "needs_review":
		return m.notifyPaid(ctx, attemptID, chargeID, true)
	}
	return nil
}

// notifyPaid 는 선결제 승인을 대여에 알리고, 알렸다고 기록한다. 알리기 전에 서버가 멈추면 대사가 다시 부른다.
// 예약이 이미 풀렸으면(tooLate, 또는 대여가 ErrNotWaiting) 되살리지 않고 환불을 맡긴다 (C4×C6).
func (m *Module) notifyPaid(ctx context.Context, attemptID, chargeID string, tooLate bool) error {
	gate := m.rentalGate()
	var err error
	if !tooLate {
		err = gate.OnPaid(ctx, chargeID)
	}
	if tooLate || errors.Is(err, ErrNotWaiting) {
		err = gate.OnPaidTooLate(ctx, chargeID)
	}
	if err != nil {
		return err
	}
	return m.markNotified(ctx, attemptID)
}

// notifyFailed 는 선결제 실패나 "확인 필요"를 대여에 알려 기기를 풀고, 알렸다고 기록한다.
// 알리기 전에 서버가 멈추거나 알림이 실패하면 대사가 다시 부른다.
func (m *Module) notifyFailed(ctx context.Context, attemptID, chargeID, reason string) error {
	if err := m.rentalGate().OnFailed(ctx, chargeID, reason); err != nil {
		return err
	}
	return m.markNotified(ctx, attemptID)
}

func (m *Module) markNotified(ctx context.Context, attemptID string) error {
	_, err := m.db.Exec(ctx, `UPDATE payment_attempts SET gate_notified_at = $2 WHERE id = $1 AND gate_notified_at IS NULL`,
		attemptID, m.clock.Now())
	return err
}

// settleFailed 는 실패를 장부에 반영한다. 선결제면 낼 돈을 취소하고 대여에 알린다.
// 대여에 알릴 때까지 통지 시각(gate_notified_at)을 비워 두므로, 알림이 실패해도 대사가 다시 알린다.
// "확인 필요"에서 온 실패는 그때 이미 알렸으므로 그 기록을 그대로 둔다.
func (m *Module) settleFailed(ctx context.Context, attemptID, reason string) error {
	return m.fail(ctx, attemptID, reason, true)
}

// reservationGone 은 예약이 이미 끝나 승인을 요청하지 않은 시도를 실패로 정리한다.
// 그 대여는 이미 끝났거나 시간 초과 정리가 "만료"로 끝내므로 대여에 알리지 않는다.
func (m *Module) reservationGone(ctx context.Context, attemptID string) error {
	return m.fail(ctx, attemptID, "reservation_gone", false)
}

func (m *Module) fail(ctx context.Context, attemptID, reason string, tellRental bool) error {
	var l locked
	notify := false
	err := m.db.InTx(ctx, func(tx store.Tx) error {
		var found bool
		var err error
		if l, found, err = lockAttempt(ctx, tx, attemptID); err != nil || !found {
			return err
		}
		if l.status != "prepared" && l.status != "requested" && l.status != "needs_review" {
			return nil
		}
		now := m.clock.Now()
		prepaid := l.kind == string(KindPrepaid)
		notify = tellRental && prepaid && l.status != "needs_review"
		var notified *time.Time // 알릴 것이면 비워 둔다. "확인 필요"였던 선결제는 그때의 기록을 그대로 둔다
		if !notify && !(prepaid && l.status == "needs_review") {
			notified = &now
		}
		if _, err := tx.Exec(ctx, `UPDATE payment_attempts SET status = 'failed', fail_reason = $2, resolved_at = $3,
			gate_notified_at = COALESCE(gate_notified_at, $4) WHERE id = $1`, attemptID, reason, now, notified); err != nil {
			return err
		}
		if prepaid {
			_, err = tx.Exec(ctx, `UPDATE charges SET status = 'void' WHERE id = $1 AND status = 'open'`, l.chargeID)
		}
		return err
	})
	if err != nil || !notify {
		return err
	}
	return m.notifyFailed(ctx, attemptID, l.chargeID, reason)
}

// Reconcile 은 1분마다 불린다. 요청 후 ReconcileAfter 가 지난 시도와 "확인 필요" 시도를 토스에 조회해 확정한다.
// 돌려주는 값은 살펴본 시도 수다.
func (m *Module) Reconcile(ctx context.Context) (int, error) {
	now := m.clock.Now()
	// 다시 알리기가 실패해도 대사는 계속한다. 오류는 끝에 돌려준다.
	renotifyErr := m.renotify(ctx, now)
	rows, err := m.db.Query(ctx, selectAttempts+`
		WHERE (a.status = 'requested' AND a.requested_at <= $1) OR a.status = 'needs_review'
		ORDER BY a.requested_at`, now.Add(-m.cfg.ReconcileAfter))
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
	firstErr := renotifyErr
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

// renotify 는 장부에는 반영했는데 대여에 알리지 못한 선결제 결과(반영 직후 서버 중단, 알림 실패)를 다시 알린다.
// 승인은 OnPaid, 실패와 "확인 필요"는 OnFailed 로 알린다. 둘 다 여러 번 불려도 된다.
// 한 건이 실패해도 나머지는 계속 알리고, 첫 오류를 돌려준다.
func (m *Module) renotify(ctx context.Context, now time.Time) error {
	rows, err := m.db.Query(ctx, `SELECT a.id, a.charge_id, a.status, COALESCE(a.fail_reason, a.status)
		FROM payment_attempts a JOIN charges c ON c.id = a.charge_id
		WHERE a.gate_notified_at IS NULL AND a.status IN ('approved', 'failed', 'needs_review') AND c.kind = 'prepaid'
		AND COALESCE(a.resolved_at, a.requested_at) <= $1`, now.Add(-m.cfg.ReconcileAfter))
	if err != nil {
		return err
	}
	type pending struct{ attemptID, chargeID, status, reason string }
	var list []pending
	for rows.Next() {
		var p pending
		if err := rows.Scan(&p.attemptID, &p.chargeID, &p.status, &p.reason); err != nil {
			rows.Close()
			return err
		}
		list = append(list, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	var firstErr error
	for _, p := range list {
		slog.Warn("결제 결과를 대여에 다시 알림", "chargeId", p.chargeID, "status", p.status)
		var err error
		if p.status == "approved" {
			err = m.notifyPaid(ctx, p.attemptID, p.chargeID, false)
		} else {
			err = m.notifyFailed(ctx, p.attemptID, p.chargeID, p.reason)
		}
		if err != nil {
			slog.Error("다시 알리기 실패", "chargeId", p.chargeID, "err", err)
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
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
		// 승인 요청 전에 서버가 멈춘 경우도 여기로 온다 (장부는 "요청됨", 대여는 아직 "결제 대기"일 수 있다).
		if a.status == "requested" && a.paymentKey != nil {
			ok := true
			if a.prepaid() {
				var err error
				if ok, err = m.rentalGate().CanApprove(ctx, a.chargeID); err != nil {
					return err
				}
			}
			if !ok {
				// 예약이 끝났다. 토스에 승인이 닿지 않았으므로 돈은 나가지 않았다.
				return m.reservationGone(ctx, a.id)
			}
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
	if a.status == "requested" && a.requestedAt != nil && now.Sub(*a.requestedAt) >= m.cfg.ReviewAfter {
		return m.markNeedsReview(ctx, a)
	}
	return nil
}

// ProcessRefunds 는 1분마다 불린다. 요청된 환불을 토스에 취소 요청한다. 멱등키는 환불 요청 ID 다.
//   - 취소됨 → 환불 완료 (낼 돈 "환불됨", 결제 시도 "취소됨")
//   - 거절 → 토스에 조회해 이미 취소된 건이면 완료, 아니면 "확인 필요" (사람이 본다, ④-b)
//   - 모름 → 다음에 같은 멱등키로 다시 요청한다. ReviewAfter 가 지나도 모르면 "확인 필요"
//
// 돌려주는 값은 살펴본 환불 수다.
func (m *Module) ProcessRefunds(ctx context.Context) (int, error) {
	type refund struct {
		id, chargeID, attemptID, orderID, reason string
		paymentKey                               *string
		amount                                   int64
		createdAt                                time.Time
	}
	rows, err := m.db.Query(ctx, `SELECT f.id, f.charge_id, f.attempt_id, a.order_id, f.reason, a.payment_key, f.amount, f.created_at
		FROM refunds f JOIN payment_attempts a ON a.id = f.attempt_id
		WHERE f.status = 'requested' ORDER BY f.created_at`)
	if err != nil {
		return 0, err
	}
	var list []refund
	for rows.Next() {
		var f refund
		if err := rows.Scan(&f.id, &f.chargeID, &f.attemptID, &f.orderID, &f.reason, &f.paymentKey, &f.amount, &f.createdAt); err != nil {
			rows.Close()
			return 0, err
		}
		list = append(list, f)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	var firstErr error
	note := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	for _, f := range list {
		if f.paymentKey == nil {
			note(m.refundNeedsReview(ctx, f.id, "결제 키 없음"))
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, m.cfg.ApproveTimeout)
		out, cerr := m.gw.Cancel(cctx, portpay.CancelRequest{
			PaymentKey: *f.paymentKey, Amount: f.amount, Reason: f.reason, IdempotencyKey: f.id,
		})
		cancel()
		switch {
		case cerr == nil && out == portpay.OutcomeApproved:
			note(m.refundDone(ctx, f.id, f.chargeID, f.attemptID))
		case cerr == nil && out == portpay.OutcomeFailed:
			lctx, cancel := context.WithTimeout(ctx, m.cfg.ApproveTimeout)
			st, _ := m.gw.Lookup(lctx, f.orderID)
			cancel()
			if st == portpay.StatusCanceled {
				note(m.refundDone(ctx, f.id, f.chargeID, f.attemptID))
			} else {
				note(m.refundNeedsReview(ctx, f.id, "토스가 취소를 거절함"))
			}
		default:
			msg := "취소 결과 모름"
			if cerr != nil {
				msg = cerr.Error()
			}
			if m.clock.Now().Sub(f.createdAt) >= m.cfg.ReviewAfter {
				note(m.refundNeedsReview(ctx, f.id, msg))
				continue
			}
			_, err := m.db.Exec(ctx, `UPDATE refunds SET tries = tries + 1, last_error = $2 WHERE id = $1 AND status = 'requested'`, f.id, msg)
			note(err)
		}
	}
	return len(list), firstErr
}

// keepIfOtherApproved 는 환불을 끝낼 때 붙이는 조건이다. 같은 낼 돈에 승인된 다른 시도가 남아 있으면
// (두 번째 승인을 환불한 경우) 낼 돈은 "결제 완료"로 둔다. $2 는 환불한 결제 시도다.
const keepIfOtherApproved = ` AND NOT EXISTS (SELECT 1 FROM payment_attempts o WHERE o.charge_id = $1 AND o.id <> $2 AND o.status = 'approved')`

func (m *Module) refundDone(ctx context.Context, refundID, chargeID, attemptID string) error {
	return m.db.InTx(ctx, func(tx store.Tx) error {
		n, err := tx.Exec(ctx, `UPDATE refunds SET status = 'done', resolved_at = $2 WHERE id = $1 AND status = 'requested'`,
			refundID, m.clock.Now())
		if err != nil || n == 0 {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE charges SET status = 'refunded' WHERE id = $1 AND status = 'paid'`+keepIfOtherApproved, chargeID, attemptID); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE payment_attempts SET status = 'cancelled' WHERE id = $1 AND status = 'approved'`, attemptID)
		return err
	})
}

func (m *Module) refundNeedsReview(ctx context.Context, refundID, reason string) error {
	slog.Warn("환불 확인 필요", "refundId", refundID, "reason", reason)
	_, err := m.db.Exec(ctx, `UPDATE refunds SET status = 'needs_review', last_error = $2, resolved_at = $3
		WHERE id = $1 AND status = 'requested'`, refundID, reason, m.clock.Now())
	return err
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
	found, err := store.One(ctx, m.db, selectAttempts+`
		WHERE a.order_id = $1 AND a.status IN ('requested', 'needs_review')`, []any{orderID}, scanAttempt(&a)...)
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
// 선결제는 대여에 알릴 때까지 통지 시각을 비워 두어, 알림이 실패해도 대사가 다시 알린다.
func (m *Module) markNeedsReview(ctx context.Context, a attempt) error {
	var notified *time.Time
	if !a.prepaid() {
		now := m.clock.Now()
		notified = &now // 추가 요금은 미납으로 남는다. 시도가 "확인 필요"인 동안 새 결제는 막는다
	}
	n, err := m.db.Exec(ctx, `UPDATE payment_attempts SET status = 'needs_review', gate_notified_at = $2
		WHERE id = $1 AND status = 'requested'`, a.id, notified)
	if err != nil || n == 0 {
		return err
	}
	slog.Warn("결제 확인 필요", "orderId", a.orderID)
	if !a.prepaid() {
		return nil
	}
	return m.notifyFailed(ctx, a.id, a.chargeID, "needs_review")
}
