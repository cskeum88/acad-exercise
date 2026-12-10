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
	"campusmobility/internal/adapter/postgres"
	"campusmobility/internal/adapter/postgres/pgtest"
	"campusmobility/internal/audit"
	"campusmobility/internal/payment"
	portpay "campusmobility/internal/port/payment"
	"campusmobility/internal/port/store"
	"campusmobility/internal/rental"
	"campusmobility/internal/rules"
	"campusmobility/internal/user"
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

// lookupSwitch 는 토스 조회가 한동안 안 되는 상황을 만든다.
type lookupSwitch struct {
	*fakepay.Gateway
	mu   sync.Mutex
	down bool
}

func (l *lookupSwitch) Lookup(ctx context.Context, orderID string) (portpay.TossStatus, error) {
	l.mu.Lock()
	down := l.down
	l.mu.Unlock()
	if down {
		return portpay.StatusUnknown, errors.New("조회 시간 초과")
	}
	return l.Gateway.Lookup(ctx, orderID)
}

func (l *lookupSwitch) set(down bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.down = down
}

type env struct {
	db     *postgres.DB
	clock  *fakeclock.Clock
	gw     *fakepay.Gateway
	net    *lookupSwitch
	pay    *payment.Module
	rental *rental.Module
	rules  *switchableRules
	people *user.Module
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	content, err := os.ReadFile("../../rules/rules.toml")
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := rules.FromContent(content)
	if err != nil {
		t.Fatal(err)
	}
	e := &env{db: pgtest.New(t), clock: fakeclock.New(t0), gw: fakepay.New(), rules: &switchableRules{r: loaded.Get()}}
	e.net = &lookupSwitch{Gateway: e.gw}
	e.pay = payment.New(e.db, e.net, e.clock, payment.Config{
		CheckoutKind: "demo", DemoCheckoutURL: "/demo/pay",
		ApproveTimeout: 60 * time.Second, WaitForResult: 2 * time.Second,
		ReconcileAfter: 60 * time.Second, ReviewAfter: 5 * time.Minute,
	})
	e.people = user.New(e.db, e.clock, e.rules)
	e.rental = rental.New(e.db, e.clock, rental.Deps{Rules: e.rules, Payment: e.pay, Eligible: e.people, Audit: audit.New(e.clock)})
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

// users 는 위치 동의와 면허 확인을 마친 학생 n명을 만든다.
func (e *env) users(t *testing.T, n int) []string {
	t.Helper()
	ids := make([]string, n)
	for i := range ids {
		ids[i] = fmt.Sprintf("usr_%03d", i)
		if _, err := e.db.Exec(context.Background(), `INSERT INTO users (id, subject_id, name, role, created_at, location_consent_at, license_confirmed_at)
			VALUES ($1, $2, $3, 'student', $4, $4, $4)`, ids[i], fmt.Sprintf("2026%04d", i), "학생", t0); err != nil {
			t.Fatal(err)
		}
	}
	return ids
}

// newcomer 는 아직 아무 동의도 하지 않은 학생이다.
func (e *env) newcomer(t *testing.T, id string) string {
	t.Helper()
	if _, err := e.db.Exec(context.Background(), `INSERT INTO users (id, subject_id, name, role, created_at)
		VALUES ($1, $1, '새 학생', 'student', $2)`, id, t0); err != nil {
		t.Fatal(err)
	}
	return id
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

func TestPaymentCallbacksForUnknownCharge(t *testing.T) {
	e := newEnv(t)
	a := e.users(t, 1)[0]
	res := e.reserve(t, a, "dev_k0001")
	if ok, err := e.rental.CanApprove(context.Background(), res.Checkout.AttemptID); ok || err != nil {
		t.Fatalf("없는 낼 돈은 승인하면 안 됨: %v, %v", ok, err)
	}
	if err := e.rental.OnPaid(context.Background(), "chg_x"); !errors.Is(err, rental.ErrNotConfirming) {
		t.Fatalf("승인 확인 중이 아닌 대여: %v", err)
	}
}

// 예약 자격 (F34): 위치 동의 → 면허 확인(킥보드만) → 미납 순으로 거부하고, 거부되면 아무것도 남기지 않는다.
func TestReserveChecksEligibility(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	u := e.newcomer(t, "usr_new")

	if _, err := e.rental.Reserve(ctx, u, "dev_k0001"); !errors.Is(err, rental.ErrNoConsent) {
		t.Fatalf("위치 동의 전에는 NO_CONSENT 여야 함: %v", err)
	}
	if err := e.people.RecordConsents(ctx, u, true, false); err != nil {
		t.Fatal(err)
	}
	if _, err := e.rental.Reserve(ctx, u, "dev_k0001"); !errors.Is(err, rental.ErrLicenseRequired) {
		t.Fatalf("킥보드는 면허 확인 전에 LICENSE_REQUIRED 여야 함: %v", err)
	}
	if n := e.count(t, `SELECT count(*) FROM rentals`); n != 0 {
		t.Fatalf("거부된 예약이 남음: %d건", n)
	}
	if n := e.count(t, `SELECT count(*) FROM charges`); n != 0 {
		t.Fatalf("거부된 예약의 낼 돈이 남음: %d건", n)
	}

	// 전기자전거는 운영 규칙(license.required_kinds)에 없으므로 면허 확인 없이 예약된다.
	res, err := e.rental.Reserve(ctx, u, "dev_b0001")
	if err != nil {
		t.Fatalf("전기자전거는 면허 확인 없이 예약돼야 함: %v", err)
	}
	if res.Checkout.Amount != e.rules.Get().Fees["ebike"].PrepaidFee {
		t.Fatalf("선결제 금액이 운영 규칙과 다름: %d", res.Checkout.Amount)
	}

	// 규칙이 바뀌어 전기자전거도 면허가 필요해지면, 다음 예약부터 적용된다.
	r := e.rules.Get()
	r.License.RequiredKinds = []string{"kickboard", "ebike"}
	e.rules.set(r)
	v := e.newcomer(t, "usr_new2")
	if err := e.people.RecordConsents(ctx, v, true, false); err != nil {
		t.Fatal(err)
	}
	if _, err := e.rental.Reserve(ctx, v, "dev_k0002"); !errors.Is(err, rental.ErrLicenseRequired) {
		t.Fatalf("면허 확인 전이면 거부돼야 함: %v", err)
	}
	if err := e.people.RecordConsents(ctx, v, false, true); err != nil {
		t.Fatal(err)
	}
	if _, err := e.rental.Reserve(ctx, v, "dev_k0002"); err != nil {
		t.Fatalf("동의와 면허 확인을 마치면 예약돼야 함: %v", err)
	}
}

func TestReserveRejectsUnpaid(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	u := e.users(t, 1)[0]
	// 지난 이용의 추가 요금이 미납(open)으로 남아 있다.
	if _, err := e.db.Exec(ctx, `INSERT INTO charges (id, user_id, kind, amount, order_name, status, created_at)
		VALUES ('chg_extra', $1, 'extra', 500, '추가 요금', 'open', $2)`, u, t0); err != nil {
		t.Fatal(err)
	}
	if _, err := e.rental.Reserve(ctx, u, "dev_k0001"); !errors.Is(err, rental.ErrUnpaid) {
		t.Fatalf("미납이 있으면 UNPAID 여야 함: %v", err)
	}
	if !e.available(t)["K0001"] {
		t.Fatal("거부된 예약이 기기를 잡고 있음")
	}
}

func TestReserveUnknownDevice(t *testing.T) {
	e := newEnv(t)
	u := e.users(t, 1)[0]
	if _, err := e.rental.Reserve(context.Background(), u, "dev_none"); !errors.Is(err, rental.ErrDeviceUnavailable) {
		t.Fatalf("없는 기기는 DEVICE_UNAVAILABLE 여야 함: %v", err)
	}
}

// 반납 위치를 받으면 같은 트랜잭션에서 접근 기록이 남는다 (F22, 원칙 7). 기록은 고치거나 지울 수 없다.
func TestReturnRecordsLocationAccess(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	u := e.users(t, 1)[0]
	res, err := e.rental.Reserve(ctx, u, "dev_k0001")
	if err != nil {
		t.Fatal(err)
	}
	if got := e.payFor(t, res, fakepay.Success); got != payment.ResultDone {
		t.Fatalf("결제 결과: %s", got)
	}
	if _, err := e.rental.Start(ctx, u, "K0001"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.rental.Return(ctx, u, 37.5, 127.0, "gps"); err != nil {
		t.Fatal(err)
	}
	if n := e.count(t, `SELECT count(*) FROM access_logs WHERE actor_id = $1 AND action = $2 AND target = $3`,
		u, audit.ActionLocationReceived, res.RentalID); n != 1 {
		t.Fatalf("반납 위치 수신 기록: %d건", n)
	}
	if _, err := e.db.Exec(ctx, `DELETE FROM access_logs`); err == nil {
		t.Fatal("접근 기록을 지울 수 있으면 안 됨")
	}
	if _, err := e.db.Exec(ctx, `UPDATE access_logs SET actor_id = 'x'`); err == nil {
		t.Fatal("접근 기록을 고칠 수 있으면 안 됨")
	}
}

// 확정 후 예약 유지 시간 안에 시작하지 않으면 예약이 끝나고 선결제가 환불되며 기기가 돌아온다 (F21, AD-I003).
// 1분 정리를 기다리지 않아도 학생 화면과 목록에서는 바로 사라지고, 같은 학생이나 다른 학생이 바로 예약할 수 있다.
func TestHoldExpiryReleasesDeviceAndRefunds(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	ids := e.users(t, 2)
	a, b := ids[0], ids[1]
	res := e.reserve(t, a, "dev_k0001")
	if got := e.payFor(t, res, fakepay.Success); got != payment.ResultDone {
		t.Fatalf("결제 = %s", got)
	}
	hold := time.Duration(e.rules.Get().Time.HoldMinutes) * time.Minute
	e.clock.Advance(hold - time.Second)
	if e.myStatus(t, a) != "reserved" || e.available(t)["K0001"] {
		t.Fatal("유지 시간 안에는 예약이 살아 있어야 함")
	}
	e.clock.Advance(time.Second)
	if s := e.myStatus(t, a); s != "" {
		t.Fatalf("유지 시간이 지나면 내 예약에서 사라져야 함: %q", s)
	}
	if !e.available(t)["K0001"] {
		t.Fatal("유지 시간이 지나면 목록에 돌아와야 함")
	}
	if _, err := e.rental.Start(ctx, a, "K0001"); !errors.Is(err, rental.ErrHoldExpired) {
		t.Fatalf("유지 시간이 지난 시작: %v", err)
	}

	// 정리 작업 전에 다른 학생이 바로 예약하면, 그 트랜잭션이 먼저 끝내고 환불을 기록한다 (원칙 12).
	if _, err := e.rental.Reserve(ctx, b, "dev_k0001"); err != nil {
		t.Fatalf("유지 시간이 지난 기기는 바로 예약돼야 함: %v", err)
	}
	if n := e.count(t, `SELECT count(*) FROM rentals WHERE id = $1 AND status = 'expired'`, res.RentalID); n != 1 {
		t.Fatal("A 의 예약이 끝나야 함")
	}
	if n := e.count(t, `SELECT count(*) FROM refunds WHERE reason = 'hold_expired' AND status = 'requested'`); n != 1 {
		t.Fatalf("환불 요청 %d건", n)
	}
	if n, err := e.pay.ProcessRefunds(ctx); err != nil || n != 1 {
		t.Fatalf("환불 처리 %d건, %v", n, err)
	}
	if st, _ := e.gw.Lookup(ctx, res.Checkout.OrderID); st != portpay.StatusCanceled {
		t.Fatalf("선결제가 취소되지 않음: %s", st)
	}

	// A 는 다른 기기를 바로 예약할 수 있다.
	if _, err := e.rental.Reserve(ctx, a, "dev_k0002"); err != nil {
		t.Fatalf("A 의 새 예약: %v", err)
	}
}

// 1분 정리 작업: 결제 제한 시간이 지난 "결제 대기"는 취소, 유지 시간이 지난 "확정"은 환불 요청 (AD-I003).
func TestExpireOverdueJob(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	ids := e.users(t, 3)
	unpaid := e.reserve(t, ids[0], "dev_k0001") // 결제창을 열고 떠남
	paid := e.reserve(t, ids[1], "dev_k0002")
	e.payFor(t, paid, fakepay.Success)
	using := e.reserve(t, ids[2], "dev_b0001")
	e.payFor(t, using, fakepay.Success)
	if _, err := e.rental.Start(ctx, ids[2], "B0001"); err != nil {
		t.Fatal(err)
	}
	if n, err := e.rental.ExpireOverdue(ctx); err != nil || n != 0 {
		t.Fatalf("아직 끝낼 것이 없어야 함: %d, %v", n, err)
	}
	r := e.rules.Get().Time
	e.clock.Advance(time.Duration(max(r.PaymentTimeoutMinutes, r.HoldMinutes)) * time.Minute)
	if n, err := e.rental.ExpireOverdue(ctx); err != nil || n != 2 {
		t.Fatalf("끝낸 예약 %d건, %v (기대 2)", n, err)
	}
	if e.count(t, `SELECT count(*) FROM charges WHERE status = 'void'`) != 1 ||
		e.count(t, `SELECT count(*) FROM refunds WHERE status = 'requested'`) != 1 {
		t.Fatal("결제 전은 취소, 결제 후는 환불 요청이어야 함")
	}
	if e.myStatus(t, ids[2]) != "in_use" {
		t.Fatal("이용 중인 대여는 건드리면 안 됨")
	}
	if n := e.count(t, `SELECT count(*) FROM rentals WHERE id IN ($1, $2) AND status = 'expired'`, unpaid.RentalID, paid.RentalID); n != 2 {
		t.Fatalf("끝난 예약 %d건", n)
	}
	if n, _ := e.rental.ExpireOverdue(ctx); n != 0 {
		t.Fatalf("두 번 끝내면 안 됨: %d", n)
	}
}

// 풀어 준 예약이 뒤늦게 승인되면 예약을 되살리지 않고 환불한다 (C4×C6, 이중 결제 0건).
func TestLateApprovalIsRefunded(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	a := e.users(t, 1)[0]
	res := e.reserve(t, a, "dev_k0001")
	e.net.set(true) // 승인 응답도, 조회도 안 된다. 토스에서는 사실 승인됐다.
	if got := e.payFor(t, res, fakepay.NoResponse); got != payment.ResultPending {
		t.Fatalf("응답 없음 = %s", got)
	}
	e.clock.Advance(5*time.Minute + time.Second)
	if _, err := e.pay.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if e.myStatus(t, a) != "" || !e.available(t)["K0001"] {
		t.Fatal("5분이 지나도 모르면 기기를 풀어 줘야 함")
	}

	e.net.set(false) // 조회가 돌아오니 승인돼 있었다
	if _, err := e.pay.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if e.myStatus(t, a) != "" {
		t.Fatal("늦게 승인된 예약을 되살리면 안 됨")
	}
	if n := e.count(t, `SELECT count(*) FROM refunds WHERE reason = 'paid_too_late'`); n != 1 {
		t.Fatalf("늦은 승인의 환불 요청 %d건", n)
	}
	if _, err := e.pay.ProcessRefunds(ctx); err != nil {
		t.Fatal(err)
	}
	if st, _ := e.gw.Lookup(ctx, res.Checkout.OrderID); st != portpay.StatusCanceled {
		t.Fatalf("늦은 승인이 취소되지 않음: %s", st)
	}
}

func (e *env) chargeOf(t *testing.T, rentalID string) string {
	t.Helper()
	var id string
	if _, err := store.One(context.Background(), e.db, `SELECT prepaid_charge_id FROM rentals WHERE id = $1`, []any{rentalID}, &id); err != nil {
		t.Fatal(err)
	}
	return id
}
