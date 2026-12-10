package rental_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	fakepay "campusmobility/internal/adapter/fake/payment"
	"campusmobility/internal/payment"
	portpay "campusmobility/internal/port/payment"
	"campusmobility/internal/port/store"
	"campusmobility/internal/rental"
	"campusmobility/internal/rules"
)

func fileRules(t *testing.T) rules.Rules {
	t.Helper()
	content, err := os.ReadFile("../../rules/rules.toml")
	if err != nil {
		t.Fatal(err)
	}
	m, err := rules.FromContent(content)
	if err != nil {
		t.Fatal(err)
	}
	return m.Get()
}

// AD-I004: 시작값 기준 표. 30분 0회, 35분 0회, 36분 1회, 40분 1회, 41분 2회, 50분 2회, 2시간 9회, 3시간 9회(상한).
func TestExtraFeeBoundaries(t *testing.T) {
	r := fileRules(t)
	for _, c := range []struct{ minutes, units int }{
		{0, 0}, {30, 0}, {35, 0}, {36, 1}, {40, 1}, {41, 2}, {50, 2}, {120, 9}, {180, 9},
	} {
		if got := rental.ExtraUnits(r.Time, c.minutes); got != c.units {
			t.Errorf("%d분 = %d회 (기대 %d회)", c.minutes, got, c.units)
		}
		if got := rental.ExtraAmount(r, "kickboard", c.minutes); got != int64(c.units)*r.Fees["kickboard"].ExtraFee {
			t.Errorf("%d분 킥보드 요금 = %d", c.minutes, got)
		}
	}
	if got := rental.ExtraAmount(r, "ebike", 41); got != 2*r.Fees["ebike"].ExtraFee {
		t.Errorf("전기자전거 41분 = %d", got)
	}
	noGrace := r.Time
	noGrace.ExtraGraceMinutes = 0
	if rental.ExtraUnits(noGrace, 30) != 0 || rental.ExtraUnits(noGrace, 31) != 1 {
		t.Error("유예 0이면 31분부터 1회")
	}
}

// 이용 시작까지 마친 학생을 만든다.
func (e *env) riding(t *testing.T, userID, deviceID, number string) rental.Reservation {
	t.Helper()
	res := e.reserve(t, userID, deviceID)
	if got := e.payFor(t, res, fakepay.Success); got != payment.ResultDone {
		t.Fatalf("결제 = %s", got)
	}
	if _, err := e.rental.Start(context.Background(), userID, number); err != nil {
		t.Fatal(err)
	}
	return res
}

// F10·F12·F31, AD-I004: 이용 중 예상 요금, 반납 때 예약 당시 규칙으로 추가 요금, 미납이면 예약 차단, 미납 결제로 해제.
func TestExtraFeeUnpaidAndPayLater(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	a := e.users(t, 1)[0]
	e.riding(t, a, "dev_k0001", "K0001")

	// 예약 뒤에 규칙이 바뀌어도 진행 중인 대여는 예약 당시 값으로 계산한다 (원칙 10).
	changed := e.rules.Get()
	changed.Time.ExtraGraceMinutes = 0
	changed.Fees = map[string]rules.Fee{"kickboard": {PrepaidFee: 3000, ExtraFee: 1000}, "ebike": {PrepaidFee: 1000, ExtraFee: 300}}
	e.rules.set(changed)

	e.clock.Advance(36*time.Minute + 59*time.Second)
	if v, _ := e.rental.MyRental(ctx, a); v.ElapsedMinutes != 36 || v.ExpectedExtra != 500 || v.DeviceID != "dev_k0001" {
		t.Fatalf("이용 중 예상 요금 = %+v", v)
	}
	e.clock.Advance(4*time.Minute + time.Second) // 41분
	out, err := e.rental.Return(ctx, a, 37.5655, 126.9790, "map")
	if err != nil || out.Minutes != 41 || out.ExtraAmount != 1000 || out.Checkout == nil || out.Checkout.Amount != 1000 {
		t.Fatalf("반납 = %+v, %v", out, err)
	}
	if n := e.count(t, `SELECT count(*) FROM return_locations WHERE lat = 37.5655 AND lng = 126.9790 AND source = 'map'`); n != 1 {
		t.Fatal("반납 위치가 기록되지 않음")
	}

	// 결제창을 닫으면 미납으로 남고 다음 예약이 막힌다. 반납은 이미 끝났다.
	if amt, _ := e.pay.UnpaidAmount(ctx, a); amt != 1000 {
		t.Fatalf("미납 = %d", amt)
	}
	if _, err := e.rental.Reserve(ctx, a, "dev_b0001"); !errors.Is(err, rental.ErrUnpaid) {
		t.Fatalf("미납인데 예약: %v", err)
	}

	// 미납 결제: 처음 시도는 응답 없음 → 진행 중이면 새 결제를 열지 않는다 (원칙 8).
	co, err := e.pay.PayUnpaid(ctx, a)
	if err != nil || co.Amount != 1000 {
		t.Fatalf("미납 결제 = %+v, %v", co, err)
	}
	key := e.gw.Authorize(co.OrderID, co.Amount, fakepay.NoResponse)
	if r, err := e.pay.ConfirmRedirect(ctx, co.OrderID, key, co.Amount); err != nil || r != payment.ResultPending {
		t.Fatalf("응답 없음 = %s, %v", r, err)
	}
	e.pay.Wait()
	if _, err := e.pay.PayUnpaid(ctx, a); !errors.Is(err, payment.ErrPaymentInProgress) {
		t.Fatalf("진행 중인데 새 결제: %v", err)
	}
	// 대사가 승인을 확인하면 미납이 풀린다. 추가 요금은 대여에 묻지 않으므로 취소되지 않는다.
	e.clock.Advance(61 * time.Second)
	if _, err := e.pay.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if amt, _ := e.pay.UnpaidAmount(ctx, a); amt != 0 {
		t.Fatalf("결제 뒤 미납 = %d", amt)
	}
	if _, err := e.pay.PayUnpaid(ctx, a); !errors.Is(err, payment.ErrNoUnpaid) {
		t.Fatalf("미납이 없는데: %v", err)
	}
	if n := e.count(t, `SELECT count(*) FROM charges WHERE kind = 'extra' AND status = 'paid'`); n != 1 {
		t.Fatal("추가 요금이 결제 완료가 아님")
	}
	if e.gw.Charged(co.OrderID) != 1 {
		t.Fatal("추가 요금은 한 번만 승인돼야 함")
	}
	e.reserve(t, a, "dev_b0001")
}

// 반납 결제창에서 바로 결제해도 된다. 유예 안이면 추가 요금이 없다.
func TestExtraFeePaidRightAway(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	ab := e.users(t, 2)
	a, b := ab[0], ab[1]
	e.riding(t, a, "dev_k0002", "K0002")
	e.clock.Advance(50 * time.Minute)
	out, err := e.rental.Return(ctx, a, 37.566, 126.978, "gps")
	if err != nil || out.ExtraAmount != 1000 || out.Checkout == nil {
		t.Fatalf("반납 = %+v, %v", out, err)
	}
	key := e.gw.Authorize(out.Checkout.OrderID, out.Checkout.Amount, fakepay.Success)
	if r, err := e.pay.ConfirmRedirect(ctx, out.Checkout.OrderID, key, out.Checkout.Amount); err != nil || r != payment.ResultDone {
		t.Fatalf("추가 요금 결제 = %s, %v", r, err)
	}
	e.pay.Wait()
	if amt, _ := e.pay.UnpaidAmount(ctx, a); amt != 0 {
		t.Fatalf("미납 = %d", amt)
	}

	e.riding(t, b, "dev_b0001", "B0001")
	e.clock.Advance(35*time.Minute + 59*time.Second)
	if out, err := e.rental.Return(ctx, b, 37.566, 126.978, "gps"); err != nil || out.ExtraAmount != 0 || out.Checkout != nil {
		t.Fatalf("유예 안 반납 = %+v, %v", out, err)
	}
}

// F30·S10: 이용 전 신고는 예약을 취소하고 전액 환불한다. 기기는 목록에서 숨는다.
func TestReportBeforeUseRefunds(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	ab := e.users(t, 2)
	a, b := ab[0], ab[1]
	if _, err := e.rental.Report(ctx, a, "dev_b0003", "broken", ""); !errors.Is(err, rental.ErrNotYourDevice) {
		t.Fatalf("예약 없이 신고: %v", err)
	}
	res := e.reserve(t, a, "dev_b0003")
	e.payFor(t, res, fakepay.Success)
	if _, err := e.rental.Report(ctx, b, "dev_b0003", "broken", ""); !errors.Is(err, rental.ErrNotYourDevice) {
		t.Fatalf("남의 기기 신고: %v", err)
	}
	if _, err := e.rental.Report(ctx, a, "dev_b0003", "stolen", ""); !errors.Is(err, rental.ErrBadReport) {
		t.Fatalf("없는 신고 종류: %v", err)
	}
	refunded, err := e.rental.Report(ctx, a, "dev_b0003", "broken", "  브레이크가 안 들어요  ")
	if err != nil || !refunded {
		t.Fatalf("신고 = %v, %v", refunded, err)
	}
	if e.myStatus(t, a) != "" || e.available(t)["B0003"] {
		t.Fatal("신고 뒤 예약이 끝나고 기기가 숨어야 함")
	}
	if n := e.count(t, `SELECT count(*) FROM device_reports WHERE kind = 'broken' AND memo = '브레이크가 안 들어요' AND refunded`); n != 1 {
		t.Fatal("신고가 기록되지 않음")
	}
	if n := e.count(t, `SELECT count(*) FROM rentals WHERE status = 'cancelled'`); n != 1 {
		t.Fatal("예약이 취소되지 않음")
	}
	if _, err := e.pay.ProcessRefunds(ctx); err != nil {
		t.Fatal(err)
	}
	if st, _ := e.gw.Lookup(ctx, res.Checkout.OrderID); st != portpay.StatusCanceled {
		t.Fatalf("환불 안 됨: %s", st)
	}
	if n := e.count(t, `SELECT count(*) FROM refunds WHERE reason = 'device_reported' AND status = 'done'`); n != 1 {
		t.Fatal("환불 기록")
	}
	// 숨긴 기기는 예약할 수 없다. 학생은 바로 다른 기기를 빌릴 수 있다.
	if _, err := e.rental.Reserve(ctx, b, "dev_b0003"); !errors.Is(err, rental.ErrDeviceUnavailable) {
		t.Fatalf("신고된 기기 예약: %v", err)
	}
	e.reserve(t, a, "dev_b0002")
}

// 이용 중 신고는 환불하지 않고 이용을 이어 간다. 반납하면 기기는 숨긴 채로 남는다.
func TestReportDuringUseKeepsRide(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	a := e.users(t, 1)[0]
	e.riding(t, a, "dev_k0003", "K0003")
	refunded, err := e.rental.Report(ctx, a, "dev_k0003", "battery", "")
	if err != nil || refunded {
		t.Fatalf("이용 중 신고 = %v, %v", refunded, err)
	}
	if e.myStatus(t, a) != "in_use" {
		t.Fatal("이용은 이어져야 함")
	}
	e.clock.Advance(10 * time.Minute)
	if _, err := e.rental.Return(ctx, a, 37.566, 126.978, "gps"); err != nil {
		t.Fatal(err)
	}
	if e.available(t)["K0003"] {
		t.Fatal("신고된 기기는 반납 뒤에도 숨어야 함")
	}
	if n := e.count(t, `SELECT count(*) FROM refunds`); n != 0 {
		t.Fatal("이용 중 신고는 환불하지 않음")
	}
}

// 대사 완성: 승인을 장부에 반영한 직후 서버가 멈춰 대여에 알리지 못해도, 대사가 다시 알려 예약을 확정한다.
func TestApprovalIsRenotifiedAfterCrash(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	a := e.users(t, 1)[0]
	res := e.reserve(t, a, "dev_k0004")
	if got := e.payFor(t, res, fakepay.NoResponse); got != payment.ResultPending {
		t.Fatalf("응답 없음 = %s", got)
	}
	// 멈추기 직전 상태: 시도는 승인, 낼 돈은 결제 완료인데 대여는 "승인 확인 중"
	if _, err := e.db.Exec(ctx, `UPDATE payment_attempts SET status = 'approved', resolved_at = $1 WHERE order_id = $2`, e.clock.Now(), res.Checkout.OrderID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(ctx, `UPDATE charges SET status = 'paid' WHERE id IN (SELECT charge_id FROM payment_attempts WHERE order_id = $1)`, res.Checkout.OrderID); err != nil {
		t.Fatal(err)
	}
	if e.myStatus(t, a) != "confirming" {
		t.Fatal("준비: 승인 확인 중이어야 함")
	}
	e.clock.Advance(61 * time.Second)
	if _, err := e.pay.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if e.myStatus(t, a) != "reserved" {
		t.Fatalf("다시 알려 확정돼야 함: %s", e.myStatus(t, a))
	}
	if n := e.count(t, `SELECT count(*) FROM payment_attempts WHERE gate_notified_at IS NOT NULL`); n != 1 {
		t.Fatal("알렸다는 기록")
	}
	// 여러 번 알려도 그대로다.
	if err := e.rental.OnPaid(ctx, chargeOfOrder(t, e, res.Checkout.OrderID)); err != nil {
		t.Fatalf("이미 확정한 예약에 다시 알림: %v", err)
	}
	if n := e.count(t, `SELECT count(*) FROM refunds`); n != 0 {
		t.Fatal("확정한 예약을 환불하면 안 됨")
	}
}

func chargeOfOrder(t *testing.T, e *env, orderID string) string {
	t.Helper()
	var id string
	if _, err := store.One(context.Background(), e.db, `SELECT charge_id FROM payment_attempts WHERE order_id = $1`, []any{orderID}, &id); err != nil {
		t.Fatal(err)
	}
	return id
}
