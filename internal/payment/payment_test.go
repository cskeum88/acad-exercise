package payment_test

import (
	"context"
	"errors"
	"net/url"
	"sync"
	"testing"
	"time"

	fakeclock "campusmobility/internal/adapter/fake/clock"
	fakepay "campusmobility/internal/adapter/fake/payment"
	"campusmobility/internal/adapter/postgres"
	"campusmobility/internal/adapter/postgres/pgtest"
	"campusmobility/internal/payment"
	portpay "campusmobility/internal/port/payment"
	"campusmobility/internal/port/store"
)

// fakeGate 는 대여 모듈 대신 결제가 부른 내용을 기록한다. 결제 모듈만 따로 검증하기 위해 쓴다.
type gateCalls struct {
	approveAsks int
	paid        []string
	failed      []string
	reasons     []string
	tooLate     []string
}

type fakeGate struct {
	mu         sync.Mutex
	canApprove bool
	c          gateCalls
}

func (g *fakeGate) CanApprove(ctx context.Context, chargeID string) (bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.c.approveAsks++
	return g.canApprove, nil
}
func (g *fakeGate) OnPaid(ctx context.Context, chargeID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.c.paid = append(g.c.paid, chargeID)
	return nil
}
func (g *fakeGate) OnFailed(ctx context.Context, chargeID, reason string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.c.failed = append(g.c.failed, chargeID)
	g.c.reasons = append(g.c.reasons, reason)
	return nil
}
func (g *fakeGate) OnPaidTooLate(ctx context.Context, chargeID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.c.tooLate = append(g.c.tooLate, chargeID)
	return nil
}
func (g *fakeGate) snapshot() gateCalls {
	g.mu.Lock()
	defer g.mu.Unlock()
	return gateCalls{approveAsks: g.c.approveAsks, paid: append([]string(nil), g.c.paid...),
		failed: append([]string(nil), g.c.failed...), reasons: append([]string(nil), g.c.reasons...),
		tooLate: append([]string(nil), g.c.tooLate...)}
}

type env struct {
	db    *postgres.DB
	clock *fakeclock.Clock
	gw    *fakepay.Gateway
	gate  *fakeGate
	pay   *payment.Module
}

var t0 = time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC)

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{db: pgtest.New(t), clock: fakeclock.New(t0), gw: fakepay.New(), gate: &fakeGate{canApprove: true}}
	e.pay = payment.New(e.db, e.gw, e.clock, payment.Config{
		CheckoutKind: "demo", DemoCheckoutURL: "/demo/pay",
		ApproveTimeout: 60 * time.Second, WaitForResult: 2 * time.Second,
		ReconcileAfter: 60 * time.Second, ReviewAfter: 5 * time.Minute,
	})
	e.pay.SetGate(e.gate)
	t.Cleanup(e.pay.Wait)
	if _, err := e.db.Exec(context.Background(), `INSERT INTO users (id, subject_id, name, role, created_at)
		VALUES ('usr_a', '20260001', '학생 A', 'student', $1)`, t0); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *env) charge(t *testing.T, kind payment.ChargeKind, amount int64) string {
	t.Helper()
	var id string
	err := e.db.InTx(context.Background(), func(tx store.Tx) error {
		c, err := e.pay.CreateCharge(context.Background(), tx, payment.NewCharge{UserID: "usr_a", Kind: kind, Amount: amount, OrderName: "킥보드 K0001 30분 이용"})
		id = c.ID
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (e *env) checkout(t *testing.T, chargeID string) payment.Checkout {
	t.Helper()
	co, err := e.pay.StartAttempt(context.Background(), chargeID)
	if err != nil {
		t.Fatal(err)
	}
	return co
}

func (e *env) status(t *testing.T, table, id string) string {
	t.Helper()
	var s string
	if _, err := store.One(context.Background(), e.db, `SELECT status FROM `+table+` WHERE id = $1`, []any{id}, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func (e *env) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	if _, err := store.One(context.Background(), e.db, sql, args, &n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (e *env) confirm(t *testing.T, co payment.Checkout, b fakepay.Behavior, amount int64) payment.Result {
	t.Helper()
	key := e.gw.Authorize(co.OrderID, amount, b)
	res, err := e.pay.ConfirmRedirect(context.Background(), co.OrderID, key, amount)
	if err != nil {
		t.Fatal(err)
	}
	e.pay.Wait()
	return res
}

func (e *env) reconcile(t *testing.T) int {
	t.Helper()
	n, err := e.pay.Reconcile(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestStartAttemptBuildsDemoCheckoutFromLedger(t *testing.T) {
	e := newEnv(t)
	co := e.checkout(t, e.charge(t, payment.KindPrepaid, 1500))
	u, err := url.Parse(co.URL)
	if err != nil || u.Path != "/demo/pay" || u.Query().Get("orderId") != co.OrderID || u.Query().Get("amount") != "1500" {
		t.Fatalf("결제창 주소가 장부와 다름: %q", co.URL)
	}
	if co.Kind != "demo" || co.Amount != 1500 || e.status(t, "payment_attempts", co.AttemptID) != "prepared" {
		t.Fatalf("결제 시도 = %+v", co)
	}
}

func TestStartAttemptRejectsClosedCharge(t *testing.T) {
	e := newEnv(t)
	if _, err := e.pay.StartAttempt(context.Background(), "chg_none"); err == nil {
		t.Fatal("없는 낼 돈으로 결제 시도를 만들면 안 됨")
	}
}

func TestSuccessIsApprovedOnce(t *testing.T) {
	e := newEnv(t)
	chg := e.charge(t, payment.KindPrepaid, 1500)
	co := e.checkout(t, chg)
	if got := e.confirm(t, co, fakepay.Success, 1500); got != payment.ResultDone {
		t.Fatalf("결과 = %s", got)
	}
	if e.status(t, "charges", chg) != "paid" || e.status(t, "payment_attempts", co.AttemptID) != "approved" {
		t.Fatal("장부가 결제 완료로 바뀌지 않음")
	}
	if g := e.gate.snapshot(); len(g.paid) != 1 || g.paid[0] != chg {
		t.Fatalf("대여에 결제 확정을 알리지 않음: %+v", g)
	}
	// 학생이 새로고침해 같은 리다이렉트가 다시 와도 다시 승인하지 않는다.
	res, err := e.pay.ConfirmRedirect(context.Background(), co.OrderID, "any", 1500)
	if err != nil || res != payment.ResultDone || e.gw.Charged(co.OrderID) != 1 {
		t.Fatalf("다시 온 리다이렉트: %s, %v, 결제 %d회", res, err, e.gw.Charged(co.OrderID))
	}
	if n := e.reconcile(t); n != 0 {
		t.Fatalf("확정된 시도는 대사 대상이 아님: %d", n)
	}
}

func TestAmountMismatchIsNeverApproved(t *testing.T) {
	e := newEnv(t)
	chg := e.charge(t, payment.KindPrepaid, 1500)
	co := e.checkout(t, chg)
	if got := e.confirm(t, co, fakepay.Success, 100); got != payment.ResultFailed {
		t.Fatalf("결과 = %s", got)
	}
	if e.gw.Charged(co.OrderID) != 0 || e.status(t, "charges", chg) != "void" {
		t.Fatal("금액이 장부와 다르면 승인하지 않고 낼 돈을 취소해야 함")
	}
	if g := e.gate.snapshot(); len(g.failed) != 1 || g.approveAsks != 0 {
		t.Fatalf("대여 알림: %+v", g)
	}
}

// AD-I002: 승인 응답이 사라져도 1분 대사가 토스에 조회해 확정한다. 60초 전에는 건드리지 않는다.
func TestNoResponseIsSettledByReconcile(t *testing.T) {
	e := newEnv(t)
	chg := e.charge(t, payment.KindPrepaid, 1500)
	co := e.checkout(t, chg)
	if got := e.confirm(t, co, fakepay.NoResponse, 1500); got != payment.ResultPending {
		t.Fatalf("결과 = %s", got)
	}
	e.clock.Advance(30 * time.Second)
	if n := e.reconcile(t); n != 0 || e.status(t, "payment_attempts", co.AttemptID) != "requested" {
		t.Fatal("60초 전에는 대사하지 않아야 함")
	}
	e.clock.Advance(31 * time.Second)
	if n := e.reconcile(t); n != 1 {
		t.Fatalf("대사 대상 = %d", n)
	}
	if e.status(t, "payment_attempts", co.AttemptID) != "approved" || e.status(t, "charges", chg) != "paid" {
		t.Fatal("대사가 승인을 반영하지 않음")
	}
	if g := e.gate.snapshot(); len(g.paid) != 1 || e.gw.Charged(co.OrderID) != 1 {
		t.Fatalf("확정 알림 %d회, 결제 %d회", len(g.paid), e.gw.Charged(co.OrderID))
	}
}

// 승인 요청이 토스에 닿지 않았으면(인증만 됨) 예약이 유효할 때 같은 멱등키로 다시 요청한다.
func TestAuthOnlyIsReapprovedWithSameKey(t *testing.T) {
	e := newEnv(t)
	chg := e.charge(t, payment.KindPrepaid, 1500)
	co := e.checkout(t, chg)
	if got := e.confirm(t, co, fakepay.AuthOnly, 1500); got != payment.ResultPending {
		t.Fatalf("결과 = %s", got)
	}
	e.clock.Advance(61 * time.Second)
	e.reconcile(t)
	if e.status(t, "payment_attempts", co.AttemptID) != "approved" || e.gw.Charged(co.OrderID) != 1 {
		t.Fatal("다시 요청해 승인돼야 함")
	}
	if g := e.gate.snapshot(); g.approveAsks != 2 || len(g.paid) != 1 {
		t.Fatalf("다시 요청 전에 예약 유효를 확인해야 함: %+v", g)
	}
}

func TestRejectedApprovalReleasesReservation(t *testing.T) {
	e := newEnv(t)
	chg := e.charge(t, payment.KindPrepaid, 1500)
	co := e.checkout(t, chg)
	if got := e.confirm(t, co, fakepay.Reject, 1500); got != payment.ResultFailed {
		t.Fatalf("결과 = %s", got)
	}
	if e.status(t, "charges", chg) != "void" || len(e.gate.snapshot().failed) != 1 {
		t.Fatal("승인 거절이면 낼 돈을 취소하고 대여에 알려야 함")
	}
}

func TestFailRedirectRecordsFailure(t *testing.T) {
	e := newEnv(t)
	chg := e.charge(t, payment.KindPrepaid, 1500)
	co := e.checkout(t, chg)
	if err := e.pay.FailRedirect(context.Background(), co.OrderID, "PAY_PROCESS_CANCELED"); err != nil {
		t.Fatal(err)
	}
	if e.status(t, "payment_attempts", co.AttemptID) != "failed" || e.status(t, "charges", chg) != "void" {
		t.Fatal("결제창 실패가 기록되지 않음")
	}
	if g := e.gate.snapshot(); len(g.failed) != 1 || g.reasons[0] != "PAY_PROCESS_CANCELED" {
		t.Fatalf("대여 알림: %+v", g)
	}
	// 같은 실패 리다이렉트가 다시 와도 한 번만 반영한다.
	if err := e.pay.FailRedirect(context.Background(), co.OrderID, ""); err != nil || len(e.gate.snapshot().failed) != 1 {
		t.Fatal("실패가 두 번 반영됨")
	}
}

func TestExpiredReservationIsNotApproved(t *testing.T) {
	e := newEnv(t)
	e.gate.canApprove = false
	chg := e.charge(t, payment.KindPrepaid, 1500)
	co := e.checkout(t, chg)
	if got := e.confirm(t, co, fakepay.Success, 1500); got != payment.ResultFailed {
		t.Fatalf("결과 = %s", got)
	}
	// 장부를 먼저 "요청됨"으로 적은 뒤 예약을 묻는다. 끝난 예약이면 토스에 요청하지 않고 실패로 정리한다.
	if e.gw.Charged(co.OrderID) != 0 || e.status(t, "payment_attempts", co.AttemptID) != "failed" || e.status(t, "charges", chg) != "void" {
		t.Fatal("끝난 예약은 승인하지 않아야 함")
	}
	if g := e.gate.snapshot(); len(g.failed) != 0 {
		t.Fatalf("끝난 예약은 대여에 다시 알리지 않음: %+v", g)
	}
}

// 5분이 지나도 모르면 "확인 필요"로 돌리고 기기를 풀어 준다. 그 뒤 승인으로 밝혀지면 환불 대상으로 알린다.
func TestUnknownForFiveMinutesNeedsReview(t *testing.T) {
	e := newEnv(t)
	chg := e.charge(t, payment.KindPrepaid, 1500)
	co := e.checkout(t, chg)
	if got := e.confirm(t, co, fakepay.Down, 1500); got != payment.ResultPending {
		t.Fatalf("결과 = %s", got)
	}
	e.clock.Advance(61 * time.Second)
	e.reconcile(t)
	if e.status(t, "payment_attempts", co.AttemptID) != "requested" {
		t.Fatal("5분 전에는 기다려야 함")
	}
	e.clock.Advance(4 * time.Minute)
	e.reconcile(t)
	if e.status(t, "payment_attempts", co.AttemptID) != "needs_review" {
		t.Fatal("5분이 지나면 확인 필요여야 함")
	}
	if g := e.gate.snapshot(); len(g.failed) != 1 || g.reasons[0] != "needs_review" {
		t.Fatalf("기기를 풀어 줘야 함: %+v", g)
	}
	// 토스가 돌아와 보니 승인돼 있었다.
	key := e.gw.Authorize(co.OrderID, 1500, fakepay.Success)
	if out, _ := e.gw.Approve(context.Background(), fakeApprove(co, key)); out != "approved" {
		t.Fatal("준비 실패")
	}
	e.reconcile(t)
	if e.status(t, "payment_attempts", co.AttemptID) != "approved" || len(e.gate.snapshot().tooLate) != 1 || len(e.gate.snapshot().paid) != 0 {
		t.Fatalf("늦은 승인은 환불 대상으로 알려야 함: %+v", e.gate.snapshot())
	}
}

// 원칙 8: 낼 돈 1건에 진행 중인 결제 시도는 하나만.
func TestOneInflightAttemptPerCharge(t *testing.T) {
	e := newEnv(t)
	chg := e.charge(t, payment.KindPrepaid, 1500)
	first, second := e.checkout(t, chg), e.checkout(t, chg)
	if got := e.confirm(t, first, fakepay.NoResponse, 1500); got != payment.ResultPending {
		t.Fatalf("첫 시도 = %s", got)
	}
	if got := e.confirm(t, second, fakepay.Success, 1500); got != payment.ResultPending {
		t.Fatalf("둘째 시도 = %s", got)
	}
	if e.status(t, "payment_attempts", second.AttemptID) != "prepared" || e.gw.Charged(second.OrderID) != 0 {
		t.Fatal("진행 중인 시도가 있으면 둘째 시도는 승인 요청하지 않아야 함")
	}
}

func TestRequestRefundBeforePaymentVoidsCharge(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	open := e.charge(t, payment.KindPrepaid, 1500)
	co := e.checkout(t, open)
	if err := e.db.InTx(ctx, func(tx store.Tx) error { return e.pay.RequestRefund(ctx, tx, open, "test") }); err != nil {
		t.Fatal(err)
	}
	if e.status(t, "charges", open) != "void" || e.status(t, "payment_attempts", co.AttemptID) != "expired" {
		t.Fatal("결제 전 낼 돈은 취소돼야 함")
	}
}

// 결제한 낼 돈의 환불: 트랜잭션 안에서는 기록만 하고, ProcessRefunds 가 토스에 취소를 요청한다 (원칙 12, 14).
func TestRefundAfterPayment(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	paid := e.charge(t, payment.KindPrepaid, 1500)
	co := e.checkout(t, paid)
	if got := e.confirm(t, co, fakepay.Success, 1500); got != payment.ResultDone {
		t.Fatalf("결제 = %s", got)
	}
	for range 2 { // 두 번 요청해도 환불은 1건
		if err := e.db.InTx(ctx, func(tx store.Tx) error { return e.pay.RequestRefund(ctx, tx, paid, "hold_expired") }); err != nil {
			t.Fatal(err)
		}
	}
	if n := e.count(t, `SELECT count(*) FROM refunds WHERE charge_id = $1 AND status = 'requested'`, paid); n != 1 {
		t.Fatalf("환불 요청 %d건", n)
	}
	if st, _ := e.gw.Lookup(ctx, co.OrderID); st != portpay.StatusApproved || e.status(t, "charges", paid) != "paid" {
		t.Fatal("기록만 해야 하는데 취소가 이미 일어남")
	}
	if n, err := e.pay.ProcessRefunds(ctx); err != nil || n != 1 {
		t.Fatalf("환불 처리 %d건, %v", n, err)
	}
	if st, _ := e.gw.Lookup(ctx, co.OrderID); st != portpay.StatusCanceled {
		t.Fatalf("토스 상태 = %s", st)
	}
	if e.status(t, "charges", paid) != "refunded" || e.status(t, "payment_attempts", co.AttemptID) != "cancelled" {
		t.Fatal("장부가 환불됨·취소됨이어야 함")
	}
	if n, _ := e.pay.ProcessRefunds(ctx); n != 0 {
		t.Fatalf("끝난 환불을 다시 처리함: %d건", n)
	}
}

// flakyCancel 은 취소 요청에 답하지 않거나(down) 거절하는(reject) 토스다.
type flakyCancel struct {
	*fakepay.Gateway
	mu   sync.Mutex
	mode string
	keys []string
}

func (f *flakyCancel) Cancel(ctx context.Context, r portpay.CancelRequest) (portpay.Outcome, error) {
	f.mu.Lock()
	mode := f.mode
	f.keys = append(f.keys, r.IdempotencyKey)
	f.mu.Unlock()
	switch mode {
	case "down":
		return portpay.OutcomeUnknown, errors.New("시간 초과")
	case "reject":
		return portpay.OutcomeFailed, nil
	}
	return f.Gateway.Cancel(ctx, r)
}

func (f *flakyCancel) set(mode string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.mode = mode
}

// 취소 결과를 모르면 같은 멱등키로 다시 요청하고, 5분이 지나도 모르거나 거절되면 "확인 필요"로 둔다.
func TestRefundRetriesWithSameKeyThenNeedsReview(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	flaky := &flakyCancel{Gateway: e.gw, mode: "down"}
	pay := payment.New(e.db, flaky, e.clock, payment.Config{ApproveTimeout: time.Minute, ReviewAfter: 5 * time.Minute})
	refund := func() (chargeID string) {
		t.Helper()
		id := e.charge(t, payment.KindPrepaid, 1500)
		e.confirm(t, e.checkout(t, id), fakepay.Success, 1500)
		if err := e.db.InTx(ctx, func(tx store.Tx) error { return pay.RequestRefund(ctx, tx, id, "test") }); err != nil {
			t.Fatal(err)
		}
		return id
	}
	refundStatus := func(chargeID string) string {
		t.Helper()
		var s string
		if _, err := store.One(ctx, e.db, `SELECT status FROM refunds WHERE charge_id = $1`, []any{chargeID}, &s); err != nil {
			t.Fatal(err)
		}
		return s
	}

	first := refund()
	if _, err := pay.ProcessRefunds(ctx); err != nil {
		t.Fatal(err)
	}
	if refundStatus(first) != "requested" || e.status(t, "charges", first) != "paid" {
		t.Fatal("모르면 그대로 두고 다시 요청해야 함")
	}
	flaky.set("")
	if _, err := pay.ProcessRefunds(ctx); err != nil {
		t.Fatal(err)
	}
	if refundStatus(first) != "done" || e.status(t, "charges", first) != "refunded" {
		t.Fatal("다시 요청해 취소되면 완료여야 함")
	}
	if len(flaky.keys) != 2 || flaky.keys[0] != flaky.keys[1] {
		t.Fatalf("다시 요청할 때 같은 멱등키를 써야 함: %v", flaky.keys)
	}

	flaky.set("down")
	slow := refund()
	e.clock.Advance(5 * time.Minute)
	if _, err := pay.ProcessRefunds(ctx); err != nil {
		t.Fatal(err)
	}
	if refundStatus(slow) != "needs_review" || e.status(t, "charges", slow) != "paid" {
		t.Fatal("5분이 지나도 모르면 확인 필요여야 함")
	}

	flaky.set("reject")
	rejected := refund()
	if _, err := pay.ProcessRefunds(ctx); err != nil {
		t.Fatal(err)
	}
	if refundStatus(rejected) != "needs_review" {
		t.Fatal("거절되고 조회해도 취소가 아니면 확인 필요여야 함")
	}
}

func TestHasUnpaidAndChargeValidation(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if has, err := e.pay.HasUnpaid(ctx, "usr_a"); err != nil || has {
		t.Fatalf("미납 = %v, %v", has, err)
	}
	e.charge(t, payment.KindExtra, 500)
	if has, err := e.pay.HasUnpaid(ctx, "usr_a"); err != nil || !has {
		t.Fatalf("추가 요금 미결제는 미납: %v, %v", has, err)
	}
	for _, c := range []payment.NewCharge{{UserID: "usr_a", Kind: payment.KindPrepaid, Amount: 0}, {UserID: "usr_a", Kind: "x", Amount: 1}} {
		err := e.db.InTx(ctx, func(tx store.Tx) error { _, err := e.pay.CreateCharge(ctx, tx, c); return err })
		if err == nil {
			t.Fatalf("잘못된 낼 돈을 받아들임: %+v", c)
		}
	}
}

func fakeApprove(co payment.Checkout, key string) portpay.ApproveRequest {
	return portpay.ApproveRequest{OrderID: co.OrderID, PaymentKey: key, Amount: co.Amount, IdempotencyKey: co.AttemptID}
}

// 코드 리뷰 1: 같은 낼 돈에 결제창을 둘 열고 차례로 결제해도 승인은 한 번만 나간다.
// 두 번째 결제창은 토스에 승인을 요청하지 않고, 이미 냈으니 "완료"로 안내한다.
func TestSecondCheckoutOfPaidChargeIsNotApproved(t *testing.T) {
	e := newEnv(t)
	chg := e.charge(t, payment.KindExtra, 900)
	first, second := e.checkout(t, chg), e.checkout(t, chg)
	if got := e.confirm(t, first, fakepay.Success, 900); got != payment.ResultDone {
		t.Fatalf("첫 결제 = %s", got)
	}
	if got := e.confirm(t, second, fakepay.Success, 900); got != payment.ResultDone {
		t.Fatalf("두 번째 결제창 = %s, 이미 낸 돈이라 완료로 안내해야 함", got)
	}
	if e.gw.Charged(second.OrderID) != 0 || e.count(t, `SELECT count(*) FROM payment_attempts WHERE status = 'approved'`) != 1 {
		t.Fatal("같은 낼 돈이 두 번 승인됨")
	}
	var reason string
	if _, err := store.One(context.Background(), e.db, `SELECT fail_reason FROM payment_attempts WHERE id = $1`, []any{second.AttemptID}, &reason); err != nil {
		t.Fatal(err)
	}
	if e.status(t, "payment_attempts", second.AttemptID) != "expired" || reason != "charge_paid" {
		t.Fatalf("두 번째 시도 = %s (%s)", e.status(t, "payment_attempts", second.AttemptID), reason)
	}
}

// 코드 리뷰 1 방어: 어떤 경로로든 이미 결제된 낼 돈에 승인이 또 들어오면, 그 시도만 환불한다.
// 환불이 끝나도 낼 돈은 첫 결제로 "결제 완료"인 채로 남는다.
func TestDuplicateApprovalIsRefunded(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	chg := e.charge(t, payment.KindExtra, 900)
	first, second := e.checkout(t, chg), e.checkout(t, chg)
	if got := e.confirm(t, first, fakepay.Success, 900); got != payment.ResultDone {
		t.Fatalf("첫 결제 = %s", got)
	}
	// 예전 버전이나 사람이 남긴 상태: 두 번째 시도가 "요청됨"이고 토스는 승인했다.
	key := e.gw.Authorize(second.OrderID, 900, fakepay.Success)
	if _, err := e.gw.Approve(ctx, portpay.ApproveRequest{OrderID: second.OrderID, PaymentKey: key, Amount: 900, IdempotencyKey: second.AttemptID}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(ctx, `UPDATE payment_attempts SET status = 'requested', payment_key = $2, requested_at = $3 WHERE id = $1`,
		second.AttemptID, key, t0); err != nil {
		t.Fatal(err)
	}
	e.clock.Advance(2 * time.Minute)
	if _, err := e.pay.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if n := e.count(t, `SELECT count(*) FROM refunds WHERE attempt_id = $1 AND reason = 'duplicate_payment'`, second.AttemptID); n != 1 {
		t.Fatalf("두 번째 승인의 환불 요청 = %d건", n)
	}
	if _, err := e.pay.ProcessRefunds(ctx); err != nil {
		t.Fatal(err)
	}
	if e.status(t, "payment_attempts", second.AttemptID) != "cancelled" || e.status(t, "payment_attempts", first.AttemptID) != "approved" {
		t.Fatal("두 번째 시도만 취소돼야 함")
	}
	if e.status(t, "charges", chg) != "paid" {
		t.Fatalf("낼 돈 = %s, 첫 결제가 남아 있으니 결제 완료여야 함", e.status(t, "charges", chg))
	}
	if g := e.gate.snapshot(); len(g.paid)+len(g.tooLate) != 0 {
		t.Fatalf("추가 요금은 대여에 알리지 않음: %+v", g)
	}
}
