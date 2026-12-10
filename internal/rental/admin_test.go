package rental_test

import (
	"context"
	"errors"
	"testing"
	"time"

	fakepay "campusmobility/internal/adapter/fake/payment"
	"campusmobility/internal/payment"
	portpay "campusmobility/internal/port/payment"
	"campusmobility/internal/rental"
)

func (e *env) device(t *testing.T, number string) rental.AdminDevice {
	t.Helper()
	list, err := e.rental.Devices(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range list {
		if d.Number == number {
			return d
		}
	}
	t.Fatalf("기기 %s 없음", number)
	return rental.AdminDevice{}
}

// F15·F32: 등록하면 종류 글자 + 4자리 번호를 새로 발급하고, 정한 위치에 바로 학생 목록에 보인다.
func TestRegisterDeviceAndSetLocation(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	k, err := e.rental.RegisterDevice(ctx, "kickboard", 37.5650, 126.9800)
	if err != nil || k.Number != "K0006" || k.ID != "dev_k0006" || k.Kind != "kickboard" {
		t.Fatalf("킥보드 등록 = %+v, %v", k, err)
	}
	b, err := e.rental.RegisterDevice(ctx, "ebike", 37.5670, 126.9760)
	if err != nil || b.Number != "B0004" {
		t.Fatalf("전기자전거 등록 = %+v, %v", b, err)
	}
	if k2, _ := e.rental.RegisterDevice(ctx, "kickboard", 37.5651, 126.9801); k2.Number != "K0007" {
		t.Fatalf("다음 번호 = %s", k2.Number)
	}
	if av := e.available(t); !av["K0006"] || !av["B0004"] {
		t.Fatal("등록한 기기가 학생 목록에 보여야 함")
	}
	for _, c := range []struct {
		kind     string
		lat, lng float64
	}{{"scooter", 37.56, 126.97}, {"kickboard", 0, 0}, {"ebike", 95, 126.97}} {
		if _, err := e.rental.RegisterDevice(ctx, c.kind, c.lat, c.lng); !errors.Is(err, rental.ErrBadDevice) {
			t.Errorf("%+v: %v", c, err)
		}
	}

	if err := e.rental.SetLocation(ctx, "dev_k0006", 37.5660, 126.9770); err != nil {
		t.Fatal(err)
	}
	if d := e.device(t, "K0006"); d.Lat != 37.5660 || d.Lng != 126.9770 {
		t.Fatalf("위치 = %+v", d)
	}
	if err := e.rental.SetLocation(ctx, "dev_x", 37.5660, 126.9770); !errors.Is(err, rental.ErrDeviceNotFound) {
		t.Fatalf("없는 기기: %v", err)
	}
	if err := e.rental.SetLocation(ctx, "dev_k0006", 0, 0); !errors.Is(err, rental.ErrBadDevice) {
		t.Fatalf("잘못된 위치: %v", err)
	}
}

// F16: 운영 중이 아니면 학생 목록에서 숨는다. 진행 중인 대여가 있으면 숨기지 않는다.
// 신고된 기기를 운영 중으로 돌리면 신고를 처리한 것으로 표시한다.
func TestSetStatusHidesAndRestores(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	ab := e.users(t, 2)
	a, b := ab[0], ab[1]

	for _, st := range []string{"needs_check", "repair", "charging"} {
		if err := e.rental.SetStatus(ctx, "dev_k0001", st); err != nil {
			t.Fatal(err)
		}
		if e.available(t)["K0001"] || e.device(t, "K0001").OpsStatus != st {
			t.Fatalf("%s 인데 학생 목록에 보임", st)
		}
	}
	if _, err := e.rental.Reserve(ctx, a, "dev_k0001"); !errors.Is(err, rental.ErrDeviceUnavailable) {
		t.Fatalf("숨긴 기기 예약: %v", err)
	}
	if err := e.rental.SetStatus(ctx, "dev_k0001", "active"); err != nil || !e.available(t)["K0001"] {
		t.Fatalf("운영 중으로 돌리면 다시 보여야 함: %v", err)
	}
	for _, st := range []string{"reported", "", "broken"} {
		if err := e.rental.SetStatus(ctx, "dev_k0001", st); !errors.Is(err, rental.ErrBadDevice) {
			t.Errorf("상태 %q: %v", st, err)
		}
	}
	if err := e.rental.SetStatus(ctx, "dev_x", "repair"); !errors.Is(err, rental.ErrDeviceNotFound) {
		t.Fatalf("없는 기기: %v", err)
	}

	// 이용 중인 기기는 숨길 수 없다 (학생이 기기를 잃지 않게).
	e.riding(t, a, "dev_k0002", "K0002")
	if err := e.rental.SetStatus(ctx, "dev_k0002", "repair"); !errors.Is(err, rental.ErrDeviceBusy) {
		t.Fatalf("이용 중 숨김: %v", err)
	}
	if d := e.device(t, "K0002"); d.Rental == nil || d.Rental.Status != "in_use" || d.Rental.UserID != a || d.Rental.StartedAt == nil {
		t.Fatalf("이용 중 표시 = %+v", d.Rental)
	}

	// 신고된 기기를 복귀시키면 신고가 처리된 것으로 남는다.
	res := e.reserve(t, b, "dev_b0001")
	e.payFor(t, res, fakepay.Success)
	if _, err := e.rental.Report(ctx, b, "dev_b0001", "battery", "배터리 0%"); err != nil {
		t.Fatal(err)
	}
	d := e.device(t, "B0001")
	if d.OpsStatus != "reported" || len(d.Reports) != 1 || d.Reports[0].Kind != "battery" || d.Reports[0].Memo != "배터리 0%" || d.Rental != nil {
		t.Fatalf("신고된 기기 = %+v", d)
	}
	if err := e.rental.SetStatus(ctx, "dev_b0001", "active"); err != nil {
		t.Fatal(err)
	}
	if d := e.device(t, "B0001"); d.OpsStatus != "active" || len(d.Reports) != 0 || !e.available(t)["B0001"] {
		t.Fatalf("복귀 = %+v", d)
	}
	if n := e.count(t, `SELECT count(*) FROM device_reports WHERE resolved_at IS NOT NULL`); n != 1 {
		t.Fatal("신고 처리 시각이 남아야 함")
	}
}

// F33·F18·F20: 예약 당시 최대 이용 시간을 넘기면 목록에 오르고, 강제 종료하면 추가 요금이 미납으로 남고
// 기기는 관리자가 정한 곳에 다시 보인다.
func TestOverdueForceEndCountsAffected(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	ab := e.users(t, 2)
	a, b := ab[0], ab[1]
	res := e.riding(t, a, "dev_k0001", "K0001")
	e.reserve(t, b, "dev_b0001")

	c, err := e.rental.Counts(ctx, t0.Add(-time.Hour))
	if err != nil || c.Total != 8 || c.InUse != 1 || c.Reserved != 1 || c.Available != 6 || c.Hidden != 0 || c.RentalsToday != 2 {
		t.Fatalf("현황 = %+v, %v", c, err)
	}
	if c, _ := e.rental.Counts(ctx, t0.Add(time.Hour)); c.RentalsToday != 0 {
		t.Fatalf("오늘 시작 뒤 대여만 세야 함: %+v", c)
	}

	// 예약 뒤에 최대 이용 시간이 늘어도 예약 당시 값(120분)으로 판단한다 (원칙 10).
	longer := e.rules.Get()
	longer.Time.MaxUseMinutes = 300
	e.rules.set(longer)

	// b 는 결제하지 않아 3분 뒤 1분 정리 작업이 예약을 끝낸다.
	e.clock.Advance(4 * time.Minute)
	if _, err := e.rental.ExpireOverdue(ctx); err != nil {
		t.Fatal(err)
	}
	e.clock.Advance(115*time.Minute + 59*time.Second)
	if list, err := e.rental.Overdue(ctx); err != nil || len(list) != 0 {
		t.Fatalf("120분 전 = %+v, %v", list, err)
	}
	e.clock.Advance(time.Second)
	list, err := e.rental.Overdue(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("120분 = %+v, %v", list, err)
	}
	o := list[0]
	if o.ID != res.RentalID || o.DeviceNumber != "K0001" || o.UserID != a || o.MaxMinutes != 120 || o.Minutes < 120 || o.ExpectedExtra != 4500 {
		t.Fatalf("시간 초과 = %+v", o)
	}

	out, err := e.rental.ForceEnd(ctx, res.RentalID, 37.5662, 126.9778)
	if err != nil || out.ExtraAmount != 4500 || out.Minutes != o.Minutes || out.Checkout != nil {
		t.Fatalf("강제 종료 = %+v, %v", out, err)
	}
	if _, err := e.rental.ForceEnd(ctx, res.RentalID, 37.5662, 126.9778); !errors.Is(err, rental.ErrNotInUse) {
		t.Fatalf("두 번 강제 종료: %v", err)
	}
	if _, err := e.rental.ForceEnd(ctx, res.RentalID, 0, 0); !errors.Is(err, rental.ErrBadDevice) {
		t.Fatalf("잘못된 위치: %v", err)
	}
	if n := e.count(t, `SELECT count(*) FROM rentals WHERE id = $1 AND status = 'force_ended' AND ended_at IS NOT NULL AND extra_charge_id IS NOT NULL`, res.RentalID); n != 1 {
		t.Fatal("강제 종료로 남아야 함")
	}
	if n := e.count(t, `SELECT count(*) FROM return_locations`); n != 0 {
		t.Fatal("강제 종료는 학생 위치를 받지 않으므로 반납 위치가 없어야 함")
	}
	if d := e.device(t, "K0001"); d.Lat != 37.5662 || d.Lng != 126.9778 || d.Rental != nil || !e.available(t)["K0001"] {
		t.Fatalf("기기 = %+v", d)
	}
	if amt, _ := e.pay.UnpaidAmount(ctx, a); amt != 4500 {
		t.Fatalf("미납 = %d", amt)
	}
	if _, err := e.rental.Reserve(ctx, a, "dev_k0002"); !errors.Is(err, rental.ErrUnpaid) {
		t.Fatalf("미납인데 예약: %v", err)
	}
	if list, _ := e.rental.Overdue(ctx); len(list) != 0 {
		t.Fatal("강제 종료 뒤 목록에서 빠져야 함")
	}

	// 사고 시간대에 진행 중이던 대여: a 는 끝났어도 그 시간대에 진행 중이었다. b 의 예약은 4분 만에 끝났다.
	aff, err := e.rental.Affected(ctx, t0.Add(10*time.Minute), t0.Add(20*time.Minute))
	if err != nil || len(aff) != 1 || aff[0].UserID != a || aff[0].DeviceNumber != "K0001" || aff[0].Status != "force_ended" || aff[0].EndedAt == nil {
		t.Fatalf("영향받은 대여 = %+v, %v", aff, err)
	}
	if aff, _ := e.rental.Affected(ctx, t0, t0.Add(time.Minute)); len(aff) != 2 {
		t.Fatalf("처음 1분에는 둘 다 진행 중: %+v", aff)
	}
	if aff, _ := e.rental.Affected(ctx, t0.Add(5*time.Hour), t0.Add(6*time.Hour)); len(aff) != 0 {
		t.Fatalf("끝난 뒤 시간대: %+v", aff)
	}
}

// F22, AD-S005: 반납 위치는 운영 규칙의 보관 기간(180일)이 지나면 1분 정리 작업이 지운다.
func TestPurgeReturnLocations(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	a := e.users(t, 1)[0]
	e.riding(t, a, "dev_k0001", "K0001")
	if _, err := e.rental.Return(ctx, a, 37.5655, 126.9790, "gps"); err != nil {
		t.Fatal(err)
	}
	if days := e.rules.Get().Privacy.LocationRetentionDays; days != 180 {
		t.Fatalf("규칙 파일의 보관 기간 = %d", days)
	}
	e.clock.Advance(180*24*time.Hour - time.Minute)
	if n, err := e.rental.PurgeLocations(ctx); err != nil || n != 0 {
		t.Fatalf("보관 기간 안 = %d, %v", n, err)
	}
	e.clock.Advance(2 * time.Minute)
	if n, err := e.rental.PurgeLocations(ctx); err != nil || n != 1 {
		t.Fatalf("보관 기간 지남 = %d, %v", n, err)
	}
	if n := e.count(t, `SELECT count(*) FROM return_locations`); n != 0 {
		t.Fatal("지워지지 않음")
	}
	if n := e.count(t, `SELECT count(*) FROM rentals WHERE status = 'returned'`); n != 1 {
		t.Fatal("대여 기록은 남아야 함")
	}
	// 규칙을 모르면(0) 지우지 않는다.
	unknown := e.rules.Get()
	unknown.Privacy.LocationRetentionDays = 0
	e.rules.set(unknown)
	if n, err := e.rental.PurgeLocations(ctx); err != nil || n != 0 {
		t.Fatalf("보관 기간 모름 = %d, %v", n, err)
	}
}

// F19: 5분이 지나도 결과를 모르는 결제는 "확인 필요"가 되고, 관리자가 토스에서 확인한 결과로 처리한다.
// 승인으로 처리하면 이미 풀린 예약이라 환불을 요청하고, 실패로 처리하면 낼 돈을 취소한다.
func TestResolveNeedsReviewAttempts(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	ab := e.users(t, 2)
	a, b := ab[0], ab[1]
	resA := e.reserve(t, a, "dev_k0001")
	resB := e.reserve(t, b, "dev_b0001")
	e.payFor(t, resA, fakepay.NoResponse)
	e.payFor(t, resB, fakepay.NoResponse)
	e.net.set(true)
	e.clock.Advance(5*time.Minute + time.Second)
	if _, err := e.pay.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	l, err := e.pay.NeedsReview(ctx)
	if err != nil || len(l.Attempts) != 2 || len(l.Refunds) != 0 {
		t.Fatalf("확인 필요 = %+v, %v", l, err)
	}
	ids := map[string]string{}
	for _, at := range l.Attempts {
		if at.Kind != "prepaid" || at.RequestedAt == nil {
			t.Fatalf("시도 = %+v", at)
		}
		ids[at.OrderID] = at.ID
	}
	if e.myStatus(t, a) != "" || !e.available(t)["K0001"] {
		t.Fatal("확인 필요가 되면 예약을 풀어야 함")
	}
	tot, err := e.pay.Totals(ctx, t0.Add(-time.Hour))
	if err != nil || tot.ReviewAttempts != 2 || tot.ReviewRefunds != 0 || tot.PaidAmount != 0 {
		t.Fatalf("현황 = %+v, %v", tot, err)
	}

	e.net.set(false)
	approvedID := ids[resA.Checkout.OrderID]
	if err := e.pay.ResolveAttempt(ctx, approvedID, true); err != nil {
		t.Fatal(err)
	}
	if err := e.pay.ResolveAttempt(ctx, approvedID, false); !errors.Is(err, payment.ErrNotNeedsReview) {
		t.Fatalf("이미 처리한 건: %v", err)
	}
	if err := e.pay.ResolveAttempt(ctx, "pa_none", true); !errors.Is(err, payment.ErrNotNeedsReview) {
		t.Fatalf("없는 건: %v", err)
	}
	if e.myStatus(t, a) != "" {
		t.Fatal("승인으로 처리해도 풀린 예약을 되살리지 않음")
	}
	if n := e.count(t, `SELECT count(*) FROM refunds WHERE reason = 'paid_too_late' AND status = 'requested'`); n != 1 {
		t.Fatal("승인으로 처리하면 환불을 요청해야 함")
	}
	if _, err := e.pay.ProcessRefunds(ctx); err != nil {
		t.Fatal(err)
	}
	if st, _ := e.gw.Lookup(ctx, resA.Checkout.OrderID); st != portpay.StatusCanceled {
		t.Fatalf("토스 환불 = %s", st)
	}

	if err := e.pay.ResolveAttempt(ctx, ids[resB.Checkout.OrderID], false); err != nil {
		t.Fatal(err)
	}
	if n := e.count(t, `SELECT count(*) FROM charges c JOIN rentals r ON r.prepaid_charge_id = c.id WHERE r.id = $1 AND c.status = 'void'`, resB.RentalID); n != 1 {
		t.Fatal("실패로 처리하면 낼 돈을 취소해야 함")
	}
	tot, _ = e.pay.Totals(ctx, t0.Add(-time.Hour))
	if tot.ReviewAttempts != 0 || tot.PaidAmount != resA.Checkout.Amount || tot.RefundedAmount != resA.Checkout.Amount {
		t.Fatalf("처리 뒤 현황 = %+v", tot)
	}
	e.reserve(t, a, "dev_k0001")
}

// F19: 토스가 거절했거나 결과를 모르는 환불은 "확인 필요"로 남고, 관리자가 다시 요청하거나 환불됨으로 닫는다.
func TestResolveNeedsReviewRefunds(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	ab := e.users(t, 2)
	refunds := map[string]string{} // 사용자 → 환불 ID
	for i, u := range ab {
		dev := []string{"dev_k0001", "dev_b0001"}[i]
		res := e.reserve(t, u, dev)
		e.payFor(t, res, fakepay.Success)
		if _, err := e.rental.Report(ctx, u, dev, "broken", ""); err != nil {
			t.Fatal(err)
		}
		if n := e.count(t, `SELECT count(*) FROM refunds f JOIN charges c ON c.id = f.charge_id WHERE c.user_id = $1`, u); n != 1 {
			t.Fatal("환불 요청이 있어야 함")
		}
		if _, err := e.db.Exec(ctx, `UPDATE refunds SET status = 'needs_review', last_error = '토스가 취소를 거절함', tries = 3
			FROM charges c WHERE c.id = refunds.charge_id AND c.user_id = $1`, u); err != nil {
			t.Fatal(err)
		}
	}
	l, err := e.pay.NeedsReview(ctx)
	if err != nil || len(l.Refunds) != 2 || len(l.Attempts) != 0 {
		t.Fatalf("확인 필요 환불 = %+v, %v", l, err)
	}
	for _, f := range l.Refunds {
		if f.Reason != "device_reported" || f.LastError != "토스가 취소를 거절함" || f.Amount <= 0 || f.OrderID == "" {
			t.Fatalf("환불 = %+v", f)
		}
		refunds[f.UserID] = f.ID
	}
	if tot, _ := e.pay.Totals(ctx, t0.Add(-time.Hour)); tot.ReviewRefunds != 2 {
		t.Fatalf("현황 = %+v", tot)
	}

	// 다시 요청: 같은 멱등키(환불 ID)로 토스에 다시 보낸다.
	retry := refunds[ab[0]]
	e.clock.Advance(10 * time.Minute)
	if err := e.pay.ResolveRefund(ctx, retry, false); err != nil {
		t.Fatal(err)
	}
	if n := e.count(t, `SELECT count(*) FROM refunds WHERE id = $1 AND status = 'requested' AND tries = 0 AND last_error IS NULL AND created_at = $2`, retry, e.clock.Now()); n != 1 {
		t.Fatal("다시 요청하면 요청됨으로 돌아가야 함")
	}
	if _, err := e.pay.ProcessRefunds(ctx); err != nil {
		t.Fatal(err)
	}
	if n := e.count(t, `SELECT count(*) FROM refunds WHERE id = $1 AND status = 'done'`, retry); n != 1 {
		t.Fatal("다시 요청한 환불이 끝나야 함")
	}

	// 토스에서 환불됨을 확인: 토스에 다시 보내지 않고 닫는다.
	done := refunds[ab[1]]
	if err := e.pay.ResolveRefund(ctx, done, true); err != nil {
		t.Fatal(err)
	}
	if err := e.pay.ResolveRefund(ctx, done, true); !errors.Is(err, payment.ErrNotNeedsReview) {
		t.Fatalf("이미 처리한 환불: %v", err)
	}
	if n := e.count(t, `SELECT count(*) FROM refunds f JOIN charges c ON c.id = f.charge_id
		JOIN payment_attempts a ON a.id = f.attempt_id
		WHERE f.id = $1 AND f.status = 'done' AND c.status = 'refunded' AND a.status = 'cancelled'`, done); n != 1 {
		t.Fatal("환불됨으로 닫으면 장부도 환불로 맞춰야 함")
	}
	if tot, _ := e.pay.Totals(ctx, t0.Add(-time.Hour)); tot.ReviewRefunds != 0 || tot.RefundedAmount <= 0 {
		t.Fatalf("처리 뒤 현황 = %+v", tot)
	}
}
