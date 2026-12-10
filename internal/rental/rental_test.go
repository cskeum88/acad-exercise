package rental_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	fakeclock "campusmobility/internal/adapter/fake/clock"
	fakepay "campusmobility/internal/adapter/fake/payment"
	fakerules "campusmobility/internal/adapter/fake/rulesource"
	"campusmobility/internal/adapter/postgres"
	"campusmobility/internal/adapter/postgres/pgtest"
	"campusmobility/internal/payment"
	"campusmobility/internal/port/store"
	"campusmobility/internal/rental"
	"campusmobility/internal/rules"
)

var t0 = time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC)

// switchableRules 는 예약 뒤에 운영 규칙이 바뀌는 상황을 만든다.
type switchableRules struct {
	mu sync.Mutex
	r  rules.Rules
}

func (s *switchableRules) Get() rules.Rules {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.r
}

func (s *switchableRules) set(r rules.Rules) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.r = r
}

type env struct {
	db     *postgres.DB
	clock  *fakeclock.Clock
	gw     *fakepay.Gateway
	pay    *payment.Module
	rental *rental.Module
	rules  *switchableRules
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	content, err := os.ReadFile("../../rules/rules.toml")
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := rules.Load(ctx, fakerules.New(string(content)))
	if err != nil {
		t.Fatal(err)
	}
	e := &env{db: pgtest.New(t), clock: fakeclock.New(t0), gw: fakepay.New(), rules: &switchableRules{r: loaded.Get()}}
	e.pay = payment.New(e.db, e.gw, e.clock, payment.Config{
		CheckoutKind: "demo", DemoCheckoutURL: "/demo/pay",
		ApproveTimeout: 60 * time.Second, WaitForResult: 2 * time.Second,
		ReconcileAfter: 60 * time.Second, ReviewAfter: 5 * time.Minute,
	})
	e.rental = rental.New(e.db, e.clock, e.rules, e.pay)
	e.pay.SetGate(e.rental)
	t.Cleanup(e.pay.Wait)
	if err := e.rental.EnsureDemoDevices(ctx); err != nil {
		t.Fatal(err)
	}
	if err := e.rental.EnsureDemoDevices(ctx); err != nil {
		t.Fatal("두 번 넣어도 오류가 없어야 함:", err)
	}
	return e
}

func (e *env) users(t *testing.T, n int) []string {
	t.Helper()
	ids := make([]string, n)
	for i := range ids {
		ids[i] = fmt.Sprintf("usr_%03d", i)
		if _, err := e.db.Exec(context.Background(), `INSERT INTO users (id, subject_id, name, role, created_at)
			VALUES ($1, $2, $3, 'student', $4)`, ids[i], fmt.Sprintf("2026%04d", i), "학생", t0); err != nil {
			t.Fatal(err)
		}
	}
	return ids
}

func (e *env) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	if _, err := store.One(context.Background(), e.db, sql, args, &n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (e *env) available(t *testing.T) map[string]bool {
	t.Helper()
	list, err := e.rental.ListAvailable(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]bool{}
	for _, d := range list {
		m[d.Number] = true
	}
	return m
}

func (e *env) myStatus(t *testing.T, userID string) string {
	t.Helper()
	v, err := e.rental.MyRental(context.Background(), userID)
	if err != nil {
		t.Fatal(err)
	}
	if v == nil {
		return ""
	}
	return v.Status
}

// pay 는 학생이 가짜 결제창에서 결과를 고르고 돌아온 것과 같다.
func (e *env) payFor(t *testing.T, res rental.Reservation, b fakepay.Behavior) payment.Result {
	t.Helper()
	key := e.gw.Authorize(res.Checkout.OrderID, res.Checkout.Amount, b)
	r, err := e.pay.ConfirmRedirect(context.Background(), res.Checkout.OrderID, key, res.Checkout.Amount)
	if err != nil {
		t.Fatal(err)
	}
	e.pay.Wait()
	return r
}

func (e *env) reserve(t *testing.T, userID, deviceID string) rental.Reservation {
	t.Helper()
	res, err := e.rental.Reserve(context.Background(), userID, deviceID)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// AD-I001: 같은 기기에 동시에 100건을 예약하면 정확히 1건만 성공한다. 실제 PostgreSQL.
func TestConcurrentReservationsOnOneDevice(t *testing.T) {
	e := newEnv(t)
	users := e.users(t, 100)
	var wg sync.WaitGroup
	errs := make([]error, len(users))
	start := make(chan struct{})
	for i, u := range users {
		wg.Go(func() {
			<-start
			_, errs[i] = e.rental.Reserve(context.Background(), u, "dev_k0001")
		})
	}
	close(start)
	wg.Wait()
	ok, taken := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, rental.ErrDeviceTaken):
			taken++
		default:
			t.Errorf("예상하지 못한 오류: %v", err)
		}
	}
	if ok != 1 || taken != 99 {
		t.Fatalf("성공 %d, 선점됨 %d (성공은 정확히 1건이어야 함)", ok, taken)
	}
	if n := e.count(t, `SELECT count(*) FROM rentals WHERE device_id = 'dev_k0001'`); n != 1 {
		t.Fatalf("저장된 대여 %d건", n)
	}
	if n := e.count(t, `SELECT count(*) FROM charges`); n != 1 {
		t.Fatalf("실패한 예약의 낼 돈이 남음: %d건", n)
	}
}

// AD-I001: 한 학생이 여러 기기를 동시에 예약해도 1건만 성공한다.
func TestConcurrentReservationsByOneStudent(t *testing.T) {
	e := newEnv(t)
	user := e.users(t, 1)[0]
	devices := make([]string, 20)
	for i := range devices {
		devices[i] = fmt.Sprintf("dev_t%03d", i)
		if _, err := e.db.Exec(context.Background(), `INSERT INTO devices (id, number, kind, lat, lng, created_at)
			VALUES ($1, $2, 'kickboard', 37.5, 127.0, $3)`, devices[i], fmt.Sprintf("K9%03d", i), t0); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	errs := make([]error, len(devices))
	start := make(chan struct{})
	for i, d := range devices {
		wg.Go(func() {
			<-start
			_, errs[i] = e.rental.Reserve(context.Background(), user, d)
		})
	}
	close(start)
	wg.Wait()
	ok, active := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, rental.ErrAlreadyActive):
			active++
		default:
			t.Errorf("예상하지 못한 오류: %v", err)
		}
	}
	if ok != 1 || active != 19 {
		t.Fatalf("성공 %d, 이미 진행 중 %d", ok, active)
	}
}

// Walking Skeleton 시나리오: 예약 → 결제 성공 → 기기 번호로 이용 시작 → 반납. 그동안 목록에서 빠졌다가 돌아온다.
func TestReserveStartReturn(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	a := e.users(t, 1)[0]
	res := e.reserve(t, a, "dev_k0001")
	if res.Checkout.Amount != 1500 || res.Checkout.OrderName != "킥보드 K0001 30분 이용" || !res.PayDeadline.Equal(t0.Add(3*time.Minute)) {
		t.Fatalf("예약 = %+v", res)
	}
	if e.available(t)["K0001"] || e.myStatus(t, a) != "pending_payment" {
		t.Fatal("결제 대기 중에는 목록에서 빠져야 함")
	}
	if got := e.payFor(t, res, fakepay.Success); got != payment.ResultDone {
		t.Fatalf("결제 = %s", got)
	}
	v, _ := e.rental.MyRental(ctx, a)
	if v.Status != "reserved" || v.HoldUntil == nil || !v.HoldUntil.Equal(t0.Add(5*time.Minute)) {
		t.Fatalf("예약 확정 = %+v", v)
	}
	if _, err := e.rental.Start(ctx, a, "K0002"); !errors.Is(err, rental.ErrWrongDevice) {
		t.Fatalf("다른 기기 번호: %v", err)
	}
	e.clock.Advance(2 * time.Minute)
	if _, err := e.rental.Start(ctx, a, " https://campus.example/d/k0001?from=qr "); err != nil {
		t.Fatalf("QR 주소로 이용 시작: %v", err)
	}
	e.clock.Advance(12*time.Minute + 30*time.Second)
	if v, _ := e.rental.MyRental(ctx, a); v.Status != "in_use" || v.ElapsedMinutes != 12 {
		t.Fatalf("이용 중 = %+v", v)
	}
	out, err := e.rental.Return(ctx, a, 37.5670, 126.9790, "gps")
	if err != nil || out.Minutes != 12 {
		t.Fatalf("반납 = %+v, %v", out, err)
	}
	if !e.available(t)["K0001"] || e.myStatus(t, a) != "" {
		t.Fatal("반납 뒤에는 목록에 돌아와야 함")
	}
	if n := e.count(t, `SELECT count(*) FROM devices WHERE id = 'dev_k0001' AND lat = 37.5670 AND lng = 126.9790`); n != 1 {
		t.Fatal("기기 위치가 반납 위치로 옮겨지지 않음")
	}
}

// AD-I002 (Walking Skeleton 완료 기준 3): 가짜 결제창에서 "응답 없음"을 골라도 대사가 예약을 확정한다.
func TestNoResponsePaymentIsConfirmedByReconcile(t *testing.T) {
	e := newEnv(t)
	a := e.users(t, 1)[0]
	res := e.reserve(t, a, "dev_k0001")
	if got := e.payFor(t, res, fakepay.NoResponse); got != payment.ResultPending {
		t.Fatalf("결제 = %s", got)
	}
	if e.myStatus(t, a) != "confirming" || e.available(t)["K0001"] {
		t.Fatal("승인 확인 중에도 기기를 잡고 있어야 함")
	}
	e.clock.Advance(61 * time.Second)
	if _, err := e.pay.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if e.myStatus(t, a) != "reserved" || e.gw.Charged(res.Checkout.OrderID) != 1 {
		t.Fatal("대사가 예약을 확정해야 함 (결제는 1번만)")
	}
}

// 원칙 10: 진행 중인 대여는 예약 때 복사한 규칙으로 계산한다.
func TestHoldTimeUsesRulesCopiedAtReservation(t *testing.T) {
	e := newEnv(t)
	a := e.users(t, 1)[0]
	res := e.reserve(t, a, "dev_k0001")
	changed := e.rules.Get()
	changed.Time.HoldMinutes = 15
	e.rules.set(changed)
	e.payFor(t, res, fakepay.Success)
	if v, _ := e.rental.MyRental(context.Background(), a); !v.HoldUntil.Equal(t0.Add(5 * time.Minute)) {
		t.Fatalf("예약 유지 시간은 예약 당시 값(5분)이어야 함: %v", v.HoldUntil)
	}
}

// 결제 제한 시간(3분)이 지난 결제 대기는 목록에서 다시 보이고, 다음 예약이 끝낸다.
func TestUnpaidReservationExpiresAfterDeadline(t *testing.T) {
	e := newEnv(t)
	u := e.users(t, 2)
	res := e.reserve(t, u[0], "dev_k0001")
	e.clock.Advance(3*time.Minute + time.Second)
	if !e.available(t)["K0001"] || e.myStatus(t, u[0]) != "" {
		t.Fatal("결제 제한 시간이 지나면 기기가 다시 보여야 함")
	}
	if got := e.payFor(t, res, fakepay.Success); got != payment.ResultFailed || e.gw.Charged(res.Checkout.OrderID) != 0 {
		t.Fatal("시간이 지난 예약은 승인하지 않아야 함")
	}
	e.reserve(t, u[1], "dev_k0001")
	if n := e.count(t, `SELECT count(*) FROM rentals WHERE user_id = $1 AND status = 'expired'`, u[0]); n != 1 {
		t.Fatal("다음 예약이 시간 지난 대여를 끝내야 함")
	}
	// 시간 지난 학생도 다시 예약할 수 있다.
	if _, err := e.rental.Reserve(context.Background(), u[0], "dev_k0002"); err != nil {
		t.Fatalf("다시 예약: %v", err)
	}
}

func TestStudentRestrictionsAfterStaleReservation(t *testing.T) {
	e := newEnv(t)
	u := e.users(t, 1)[0]
	e.reserve(t, u, "dev_k0001")
	e.clock.Advance(3*time.Minute + time.Second)
	// 같은 학생이 바로 다른 기기를 예약하면 자기 시간 지난 대여부터 끝낸다.
	e.reserve(t, u, "dev_b0001")
	if n := e.count(t, `SELECT count(*) FROM charges WHERE status = 'void'`); n != 1 {
		t.Fatalf("시간 지난 예약의 낼 돈은 취소돼야 함: %d", n)
	}
}

func TestRejectedPaymentReleasesDevice(t *testing.T) {
	e := newEnv(t)
	a := e.users(t, 1)[0]
	res := e.reserve(t, a, "dev_k0001")
	if err := e.pay.FailRedirect(context.Background(), res.Checkout.OrderID, "PAY_PROCESS_CANCELED"); err != nil {
		t.Fatal(err)
	}
	if e.myStatus(t, a) != "" || !e.available(t)["K0001"] {
		t.Fatal("결제가 실패하면 기기를 풀어 줘야 함")
	}
	res2 := e.reserve(t, a, "dev_k0001")
	if got := e.payFor(t, res2, fakepay.Reject); got != payment.ResultFailed || !e.available(t)["K0001"] {
		t.Fatal("승인이 거절돼도 기기를 풀어 줘야 함")
	}
}

func TestUnavailableDevices(t *testing.T) {
	e := newEnv(t)
	a := e.users(t, 1)[0]
	if _, err := e.db.Exec(context.Background(), `UPDATE devices SET ops_status = 'repair' WHERE id = 'dev_k0002'`); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"dev_k0002", "dev_none"} {
		if _, err := e.rental.Reserve(context.Background(), a, id); !errors.Is(err, rental.ErrDeviceUnavailable) {
			t.Errorf("%s: %v", id, err)
		}
	}
	if e.available(t)["K0002"] {
		t.Fatal("수리 중인 기기는 목록에서 숨겨야 함")
	}
}

func TestStartAndReturnErrors(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	a := e.users(t, 1)[0]
	if _, err := e.rental.Start(ctx, a, "K0001"); !errors.Is(err, rental.ErrNoReservation) {
		t.Fatalf("예약 없음: %v", err)
	}
	if _, err := e.rental.Return(ctx, a, 37.5, 127.0, "gps"); !errors.Is(err, rental.ErrNotInUse) {
		t.Fatalf("이용 중 아님: %v", err)
	}
	if _, err := e.rental.Return(ctx, a, 37.5, 127.0, "wifi"); !errors.Is(err, rental.ErrBadReturn) {
		t.Fatalf("반납 위치 출처: %v", err)
	}
	e.payFor(t, e.reserve(t, a, "dev_k0001"), fakepay.Success)
	e.clock.Advance(5*time.Minute + time.Second)
	if _, err := e.rental.Start(ctx, a, "K0001"); !errors.Is(err, rental.ErrHoldExpired) {
		t.Fatalf("유지 시간 지남: %v", err)
	}
}

func TestLatePaymentAfterReleaseIsReported(t *testing.T) {
	e := newEnv(t)
	a := e.users(t, 1)[0]
	res := e.reserve(t, a, "dev_k0001")
	if ok, err := e.rental.CanApprove(context.Background(), res.Checkout.AttemptID); ok || err != nil {
		t.Fatalf("없는 낼 돈은 승인하면 안 됨: %v, %v", ok, err)
	}
	if err := e.rental.OnPaidTooLate(context.Background(), "chg_x"); !errors.Is(err, payment.ErrRefundNotReady) {
		t.Fatalf("늦은 승인은 환불이 필요하다고 알려야 함: %v", err)
	}
	if err := e.rental.OnPaid(context.Background(), "chg_x"); !errors.Is(err, rental.ErrNotConfirming) {
		t.Fatalf("승인 확인 중이 아닌 대여: %v", err)
	}
}
