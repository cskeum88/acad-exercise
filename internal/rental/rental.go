// Package rental 은 대여 모듈이다. 예약·이용 시작·반납과 기기 운영 상태를 맡는다.
//
// 예약·이용 가능 여부는 PostgreSQL 의 조건부 고유 제약(진행 중인 대여는 기기마다 1건, 학생마다 1건)과
// 조건부 갱신으로만 판정한다 (AD-I001, 원칙 1). 예약을 저장하는 트랜잭션 안에서는 외부를 부르지 않는다 (원칙 12).
// devices 테이블은 이 모듈만 바꾼다 (의존 규칙 4).
package rental

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"campusmobility/internal/audit"
	"campusmobility/internal/payment"
	"campusmobility/internal/port/clock"
	"campusmobility/internal/port/store"
	"campusmobility/internal/rules"
	"campusmobility/internal/user"
)

// Error 는 화면에 보여 줄 수 있는 실패다. Code 로 분기하고 Message 를 그대로 보여 준다 (3.5).
type Error struct {
	code, message string
}

func (e *Error) Error() string   { return e.code + ": " + e.message }
func (e *Error) Code() string    { return e.code }
func (e *Error) Message() string { return e.message }

var (
	ErrDeviceTaken       = &Error{"DEVICE_TAKEN", "다른 학생이 먼저 예약했어요"}
	ErrAlreadyActive     = &Error{"ALREADY_ACTIVE", "이미 진행 중인 예약이나 이용이 있어요"}
	ErrDeviceUnavailable = &Error{"DEVICE_UNAVAILABLE", "지금은 이용할 수 없는 기기예요"}
	ErrNoReservation     = &Error{"NO_RESERVATION", "확정된 예약이 없어요"}
	ErrWrongDevice       = &Error{"WRONG_DEVICE", "예약한 기기 번호와 달라요"}
	ErrHoldExpired       = &Error{"HOLD_EXPIRED", "예약 유지 시간이 지났어요"}
	ErrNotInUse          = &Error{"NOT_IN_USE", "이용 중인 기기가 없어요"}
	ErrBadReturn         = &Error{"BAD_REQUEST", "반납 위치가 올바르지 않아요"}
	ErrNoConsent         = &Error{"NO_CONSENT", "기기를 예약하려면 위치정보 이용에 동의해야 해요"}
	ErrLicenseRequired   = &Error{"LICENSE_REQUIRED", "이 기기는 면허 보유와 안전수칙 확인이 필요해요"}
	ErrUnpaid            = &Error{"UNPAID", "내지 않은 추가 요금이 있어요. 먼저 결제해 주세요"}
	ErrNotYourDevice     = &Error{"NOT_YOUR_DEVICE", "내가 예약했거나 이용 중인 기기만 신고할 수 있어요"}
	ErrBadReport         = &Error{"BAD_REQUEST", "신고 종류가 올바르지 않아요"}
)

// ErrNotConfirming 은 결제 확정 알림을 받았는데 대여가 "승인 확인 중"도 이미 확정도 아닌 경우다(예약이 풀림).
// 결제 모듈은 payment.ErrNotWaiting 으로 알아보고 환불을 맡긴다.
var ErrNotConfirming = fmt.Errorf("%w (대여가 승인 확인 중이 아님)", payment.ErrNotWaiting)

// ReportKinds 는 신고 종류다: 고장, 기기 없음, 배터리 방전 (F30).
var ReportKinds = map[string]bool{"broken": true, "missing": true, "battery": true}

// activeStatuses 는 진행 중인 대여 상태다. 고유 제약의 WHERE 절과 같아야 한다.
const activeStatuses = `('pending_payment', 'confirming', 'reserved', 'in_use')`

// notStale 은 시간이 지난 "결제 대기"(결제 제한 시간)와 "확정"(예약 유지 시간)을 진행 중으로 보지 않는 조건이다.
// 이런 대여는 다음 예약 트랜잭션이나 1분 주기 정리(ExpireOverdue)가 끝내고 환불한다 (C6 지연 판정 + 주기 정리).
const notStale = `NOT ((r.status = 'pending_payment' AND r.pay_deadline <= $1) OR (r.status = 'reserved' AND r.hold_until <= $1))`

// overdue 는 끝내야 할 대여다. notStale 의 반대이고, $1 은 지금 시각이다.
const overdue = `((status = 'pending_payment' AND pay_deadline <= $1) OR (status = 'reserved' AND hold_until <= $1))`

// DeviceView 는 이용 가능한 기기다.
type DeviceView struct {
	ID     string
	Number string
	Kind   string
	Lat    float64
	Lng    float64
}

// Availability 는 조회 모듈이 2초마다 부른다 (3.3).
type Availability interface {
	ListAvailable(ctx context.Context) ([]DeviceView, error)
}

// Reservation 은 예약 결과다.
type Reservation struct {
	RentalID    string
	PayDeadline time.Time
	Checkout    payment.Checkout
}

// View 는 학생에게 보여 줄 내 예약·이용 상태다.
type View struct {
	ID             string
	Status         string
	DeviceID       string
	DeviceNumber   string
	Kind           string
	PayDeadline    time.Time
	HoldUntil      *time.Time
	StartedAt      *time.Time
	ElapsedMinutes int
	ExpectedExtra  int64
}

// ReturnResult 는 반납 결과다. 추가 요금이 있으면 Checkout 으로 바로 결제할 수 있다.
// 결제하지 않아도 반납은 끝나고, 그 요금은 미납으로 남는다 (S5, 원칙 3).
type ReturnResult struct {
	Minutes     int
	ExtraAmount int64
	Checkout    *payment.Checkout
}

// Module 은 대여 모듈이다.
type Module struct {
	db    store.DB
	clock clock.Clock
	rules rules.Current
	pay   payment.Service
	users user.Eligibility
	audit audit.Recorder
}

var (
	_ Availability       = (*Module)(nil)
	_ payment.RentalGate = (*Module)(nil)
)

// Deps 는 대여 모듈이 부르는 다른 모듈이다.
type Deps struct {
	Rules    rules.Current
	Payment  payment.Service
	Eligible user.Eligibility
	Audit    audit.Recorder
}

// New 는 대여 모듈을 만든다.
func New(db store.DB, c clock.Clock, d Deps) *Module {
	return &Module{db: db, clock: c, rules: d.Rules, pay: d.Payment, users: d.Eligible, audit: d.Audit}
}

var kindLabel = map[string]string{"kickboard": "킥보드", "ebike": "전기자전거"}

// checkEligible 은 예약 자격을 검사한다 (F34). 1인 1대는 트랜잭션의 고유 제약이 판정한다.
// TODO(2.4): 하루 예약 제한은 시간이 남으면 여기에 더한다.
func (m *Module) checkEligible(ctx context.Context, userID, deviceID string) error {
	var kind string
	found, err := store.One(ctx, m.db, `SELECT kind FROM devices WHERE id = $1`, []any{deviceID}, &kind)
	if err != nil {
		return err
	}
	if !found {
		return ErrDeviceUnavailable
	}
	c, err := m.users.Check(ctx, userID, user.DeviceKind(kind))
	if err != nil {
		return err
	}
	if !c.Location {
		return ErrNoConsent
	}
	if !c.License {
		return ErrLicenseRequired
	}
	unpaid, err := m.pay.HasUnpaid(ctx, userID)
	if err != nil {
		return err
	}
	if unpaid {
		return ErrUnpaid
	}
	return nil
}

// Reserve 는 기기를 선점하고 낼 돈을 기록한 뒤 결제 시도를 연다.
// 예약 자격(미납·위치 동의·면허)은 트랜잭션 전에 검사한다 (3.4).
func (m *Module) Reserve(ctx context.Context, userID, deviceID string) (Reservation, error) {
	if err := m.checkEligible(ctx, userID, deviceID); err != nil {
		return Reservation{}, err
	}
	r := m.rules.Get()
	snapshot, err := json.Marshal(r)
	if err != nil {
		return Reservation{}, err
	}
	now := m.clock.Now()
	payDeadline := now.Add(time.Duration(r.Time.PaymentTimeoutMinutes) * time.Minute)
	rentalID := newID("rnt_")
	var chargeID string

	err = m.db.InTx(ctx, func(tx store.Tx) error {
		// 1. 이 기기와 이 학생의 시간 지난 "결제 대기"·"확정"을 끝낸다. 환불은 기록만 한다.
		if _, err := m.expire(ctx, tx, now, `AND (device_id = $2 OR user_id = $3)`, deviceID, userID); err != nil {
			return err
		}

		// 2. 기기가 숨김 상태가 아닌지 확인한다.
		var number, kind, ops string
		found, err := store.One(ctx, tx, `SELECT number, kind, ops_status FROM devices WHERE id = $1`,
			[]any{deviceID}, &number, &kind, &ops)
		if err != nil {
			return err
		}
		fee, hasFee := r.Fees[kind]
		if !found || ops != "active" || !hasFee {
			return ErrDeviceUnavailable
		}

		// 3. 낼 돈과 대여(결제 대기, 예약 당시 규칙 복사)를 넣는다.
		ch, err := m.pay.CreateCharge(ctx, tx, payment.NewCharge{
			UserID: userID, Kind: payment.KindPrepaid, Amount: fee.PrepaidFee,
			OrderName: fmt.Sprintf("%s %s %d분 이용", kindLabel[kind], number, r.Time.PrepaidMinutes),
		})
		if err != nil {
			return err
		}
		chargeID = ch.ID
		if _, err := tx.Exec(ctx, `INSERT INTO rentals (id, user_id, device_id, status, rules_snapshot, prepaid_charge_id, created_at, pay_deadline)
			VALUES ($1, $2, $3, 'pending_payment', $4, $5, $6, $7)`,
			rentalID, userID, deviceID, snapshot, chargeID, now, payDeadline); err != nil {
			return err
		}

		// 4. 기기를 공유 잠금으로 다시 읽는다. 2단계 뒤에 관리자가 숨겼으면 되돌린다.
		//    이 잠금과 관리자 상태 변경(SetStatus)의 잠금이 서로를 기다리게 하므로 둘이 함께 성공하지 않는다.
		//    대여를 넣은 뒤에 잠가야, 같은 기기의 반납과 엇갈려도 서로를 기다리다 멈추지 않는다.
		var opsNow string
		if _, err := store.One(ctx, tx, `SELECT ops_status FROM devices WHERE id = $1 FOR SHARE`, []any{deviceID}, &opsNow); err != nil {
			return err
		}
		if opsNow != "active" {
			return ErrDeviceUnavailable
		}
		return nil
	})
	// 5. 고유 제약에 걸리면 되돌리고 바로 알려 준다.
	var uv *store.UniqueViolation
	if errors.As(err, &uv) {
		switch uv.Constraint {
		case "rentals_one_active_per_device":
			return Reservation{}, ErrDeviceTaken
		case "rentals_one_active_per_user":
			return Reservation{}, ErrAlreadyActive
		}
	}
	if err != nil {
		return Reservation{}, err
	}

	// 트랜잭션이 끝난 뒤 결제 시도를 연다. 실패하면 대여는 결제 제한 시간이 지나 끝난다.
	co, err := m.pay.StartAttempt(ctx, chargeID)
	if err != nil {
		return Reservation{}, err
	}
	return Reservation{RentalID: rentalID, PayDeadline: payDeadline, Checkout: co}, nil
}

// MyRental 은 학생의 진행 중인 대여를 돌려준다. 없으면 nil 이다.
func (m *Module) MyRental(ctx context.Context, userID string) (*View, error) {
	now := m.clock.Now()
	var v View
	var snap []byte
	found, err := store.One(ctx, m.db, `
		SELECT r.id, r.status, d.id, d.number, d.kind, r.pay_deadline, r.hold_until, r.started_at, r.rules_snapshot
		FROM rentals r JOIN devices d ON d.id = r.device_id
		WHERE r.user_id = $2 AND r.status IN `+activeStatuses+` AND `+notStale,
		[]any{now, userID}, &v.ID, &v.Status, &v.DeviceID, &v.DeviceNumber, &v.Kind, &v.PayDeadline, &v.HoldUntil, &v.StartedAt, &snap)
	if err != nil || !found {
		return nil, err
	}
	if v.StartedAt != nil {
		// 지금 반납하면 낼 추가 요금이다. 예약 당시 규칙으로 계산한다 (F10, AD-I004).
		v.ElapsedMinutes = usedMinutes(*v.StartedAt, now)
		r, err := snapshotRules(snap)
		if err != nil {
			return nil, err
		}
		v.ExpectedExtra = ExtraAmount(r, v.Kind, v.ElapsedMinutes)
	}
	return &v, nil
}

// normalizeCode 는 QR 내용(https://도메인/d/K0001) 또는 기기 번호를 기기 번호로 바꾼다 (3.7).
func normalizeCode(code string) string {
	c := strings.TrimSpace(code)
	if i := strings.LastIndex(c, "/d/"); i >= 0 {
		c = c[i+3:]
	}
	c = strings.TrimRight(strings.SplitN(c, "?", 2)[0], "/")
	return strings.ToUpper(c)
}

// Start 는 예약한 기기 번호가 맞으면 이용을 시작한다.
func (m *Module) Start(ctx context.Context, userID, code string) (time.Time, error) {
	now := m.clock.Now()
	var rentalID, number string
	var holdUntil time.Time
	found, err := store.One(ctx, m.db, `
		SELECT r.id, d.number, r.hold_until FROM rentals r JOIN devices d ON d.id = r.device_id
		WHERE r.user_id = $1 AND r.status = 'reserved'`, []any{userID}, &rentalID, &number, &holdUntil)
	if err != nil {
		return time.Time{}, err
	}
	if !found {
		return time.Time{}, ErrNoReservation
	}
	if normalizeCode(code) != number {
		return time.Time{}, ErrWrongDevice
	}
	// 유지 시간이 지났으면 시작하지 않는다. 그 예약은 1분 주기 정리가 끝내고 환불한다.
	n, err := m.db.Exec(ctx, `UPDATE rentals SET status = 'in_use', started_at = $2
		WHERE id = $1 AND status = 'reserved' AND hold_until > $2`, rentalID, now)
	if err != nil {
		return time.Time{}, err
	}
	if n == 0 {
		return time.Time{}, ErrHoldExpired
	}
	return now, nil
}

// Return 은 이용을 끝내고 반납 위치를 기록한 뒤 기기 위치를 그곳으로 옮긴다 (F11).
// 이용 시간이 선결제 시간 + 유예를 넘으면 예약 당시 규칙으로 추가 요금을 청구한다 (F12, AD-I004).
// 추가 요금 결제창은 트랜잭션이 끝난 뒤 연다. 결제가 안 돼도 반납은 끝난다 (원칙 3).
func (m *Module) Return(ctx context.Context, userID string, lat, lng float64, source string) (ReturnResult, error) {
	if (source != "gps" && source != "map") || lat < -90 || lat > 90 || lng < -180 || lng > 180 {
		return ReturnResult{}, ErrBadReturn
	}
	now := m.clock.Now()
	var res ReturnResult
	var extraChargeID string
	err := m.db.InTx(ctx, func(tx store.Tx) error {
		var rentalID, deviceID, number, kind string
		var startedAt time.Time
		var snap []byte
		found, err := store.One(ctx, tx, `UPDATE rentals r SET status = 'returned', ended_at = $2
			FROM devices d WHERE d.id = r.device_id AND r.user_id = $1 AND r.status = 'in_use'
			RETURNING r.id, r.device_id, d.number, d.kind, r.started_at, r.rules_snapshot`,
			[]any{userID, now}, &rentalID, &deviceID, &number, &kind, &startedAt, &snap)
		if err != nil {
			return err
		}
		if !found {
			return ErrNotInUse
		}
		// 학생의 위치가 서버로 들어오는 곳은 반납 하나다. 같은 트랜잭션에서 이용 사실을 기록한다 (F22, 원칙 7).
		if err := m.audit.Record(ctx, tx, audit.Entry{
			ActorID: userID, ActorRole: "student", Action: audit.ActionLocationReceived, Target: rentalID,
			Detail: map[string]any{"source": source},
		}); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO return_locations (rental_id, lat, lng, source, recorded_at)
			VALUES ($1, $2, $3, $4, $5)`, rentalID, lat, lng, source, now); err != nil {
			return err
		}

		r, err := snapshotRules(snap)
		if err != nil {
			return err
		}
		res.Minutes = usedMinutes(startedAt, now)
		res.ExtraAmount = ExtraAmount(r, kind, res.Minutes)
		if res.ExtraAmount > 0 {
			ch, err := m.pay.CreateCharge(ctx, tx, payment.NewCharge{
				UserID: userID, Kind: payment.KindExtra, Amount: res.ExtraAmount,
				OrderName: fmt.Sprintf("%s %s 추가 요금 (%d분 이용)", kindLabel[kind], number, res.Minutes),
			})
			if err != nil {
				return err
			}
			extraChargeID = ch.ID
			if _, err := tx.Exec(ctx, `UPDATE rentals SET extra_charge_id = $2 WHERE id = $1`, rentalID, ch.ID); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `UPDATE devices SET lat = $2, lng = $3 WHERE id = $1`, deviceID, lat, lng)
		return err
	})
	if err != nil {
		return ReturnResult{}, err
	}
	if extraChargeID != "" {
		co, err := m.pay.StartAttempt(ctx, extraChargeID)
		if err != nil {
			// 반납은 이미 끝났다. 학생은 미납 결제(F31)로 나중에 낼 수 있다.
			slog.Warn("추가 요금 결제창을 열지 못함. 미납으로 남음", "chargeId", extraChargeID, "err", err)
		} else {
			res.Checkout = &co
		}
	}
	return res, nil
}

// Report 는 고장·분실·배터리 방전 신고다 (F30, S10). 신고한 기기는 운영 상태를 "신고됨"으로 바꿔 목록에서 숨긴다.
// 이용 전(확정)이면 예약을 취소하고 선결제 환불을 요청한다(refunded = true). 이용 중이면 이용은 이어지고,
// 반납하면 그 자리에 숨긴 채로 남는다. 자기가 예약했거나 이용 중인 기기만 신고할 수 있다.
func (m *Module) Report(ctx context.Context, userID, deviceID, kind, memo string) (refunded bool, err error) {
	if !ReportKinds[kind] {
		return false, ErrBadReport
	}
	memo = strings.TrimSpace(memo)
	if r := []rune(memo); len(r) > 500 {
		memo = string(r[:500])
	}
	now := m.clock.Now()
	err = m.db.InTx(ctx, func(tx store.Tx) error {
		var rentalID, status, chargeID string
		found, err := store.One(ctx, tx, `SELECT r.id, r.status, r.prepaid_charge_id FROM rentals r
			WHERE r.user_id = $2 AND r.device_id = $3 AND r.status IN ('reserved', 'in_use') AND `+notStale+`
			FOR UPDATE`, []any{now, userID, deviceID}, &rentalID, &status, &chargeID)
		if err != nil {
			return err
		}
		if !found {
			return ErrNotYourDevice
		}
		if status == "reserved" {
			if _, err := tx.Exec(ctx, `UPDATE rentals SET status = 'cancelled', ended_at = $2 WHERE id = $1`, rentalID, now); err != nil {
				return err
			}
			if err := m.pay.RequestRefund(ctx, tx, chargeID, "device_reported"); err != nil {
				return err
			}
			refunded = true
		}
		if _, err := tx.Exec(ctx, `UPDATE devices SET ops_status = 'reported' WHERE id = $1 AND ops_status = 'active'`, deviceID); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO device_reports (id, device_id, user_id, rental_id, kind, memo, refunded, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, newID("rpt_"), deviceID, userID, rentalID, kind, memo, refunded, now)
		return err
	})
	if err != nil {
		return false, err
	}
	return refunded, nil
}

// expire 는 시간이 지난 대여를 끝내고 낼 돈을 정리한다. 결제 전이면 취소, 결제했으면 환불 요청을 기록한다.
// 토스 취소는 트랜잭션 밖에서 결제 모듈이 한다. "승인 확인 중"은 결제 대사가 정한다 (C4×C6).
// RETURNING 의 status 는 바뀐 값('expired')이라, 확정이었는지는 확정 시각(confirmed_at)으로 가른다.
func (m *Module) expire(ctx context.Context, tx store.Tx, now time.Time, filter string, args ...any) (int, error) {
	rows, err := tx.Query(ctx, `UPDATE rentals SET status = 'expired', ended_at = $1
		WHERE `+overdue+` `+filter+`
		RETURNING prepaid_charge_id, CASE WHEN confirmed_at IS NOT NULL THEN 'hold_expired' ELSE 'pay_deadline' END`,
		append([]any{now}, args...)...)
	if err != nil {
		return 0, err
	}
	type ended struct{ chargeID, reason string }
	var list []ended
	for rows.Next() {
		var e ended
		if err := rows.Scan(&e.chargeID, &e.reason); err != nil {
			rows.Close()
			return 0, err
		}
		list = append(list, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for _, e := range list {
		if err := m.pay.RequestRefund(ctx, tx, e.chargeID, e.reason); err != nil {
			return 0, err
		}
	}
	return len(list), nil
}

// ExpireOverdue 는 1분마다 불린다. 결제 제한 시간(3분)이 지난 "결제 대기"와 예약 유지 시간(5분)이 지난 "확정"을
// 끝내고, 결제한 예약은 환불을 요청한다 (F21, AD-I003). 시간은 예약 당시 규칙으로 정해져 있다 (원칙 10).
// "승인 확인 중" 5분은 결제 대사가 "확인 필요"로 돌리며 처리한다.
// TODO(③): 이용 2시간 초과 표시는 관리자 화면(④-b)과 함께.
func (m *Module) ExpireOverdue(ctx context.Context) (int, error) {
	var n int
	err := m.db.InTx(ctx, func(tx store.Tx) error {
		var err error
		n, err = m.expire(ctx, tx, m.clock.Now(), "")
		return err
	})
	return n, err
}

// ListAvailable 은 숨김이 아니고 진행 중인 대여가 없는 기기를 돌려준다.
func (m *Module) ListAvailable(ctx context.Context) ([]DeviceView, error) {
	rows, err := m.db.Query(ctx, `
		SELECT d.id, d.number, d.kind, d.lat, d.lng FROM devices d
		WHERE d.ops_status = 'active' AND NOT EXISTS (
			SELECT 1 FROM rentals r WHERE r.device_id = d.id AND r.status IN `+activeStatuses+` AND `+notStale+`)
		ORDER BY d.number`, m.clock.Now())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []DeviceView{}
	for rows.Next() {
		var d DeviceView
		if err := rows.Scan(&d.ID, &d.Number, &d.Kind, &d.Lat, &d.Lng); err != nil {
			return nil, err
		}
		list = append(list, d)
	}
	return list, rows.Err()
}

// CanApprove 는 결제 제한 시간 안이면 대여를 "승인 확인 중"으로 옮긴다.
// 이미 "승인 확인 중"이면 같은 멱등키로 다시 요청하는 경우라 true 다. 그 5분 한도는 결제 모듈이 지킨다.
func (m *Module) CanApprove(ctx context.Context, chargeID string) (bool, error) {
	now := m.clock.Now()
	n, err := m.db.Exec(ctx, `UPDATE rentals SET status = 'confirming', approval_requested_at = $2
		WHERE prepaid_charge_id = $1 AND status = 'pending_payment' AND pay_deadline > $2`, chargeID, now)
	if err != nil {
		return false, err
	}
	if n == 1 {
		return true, nil
	}
	var status string
	found, err := store.One(ctx, m.db, `SELECT status FROM rentals WHERE prepaid_charge_id = $1`, []any{chargeID}, &status)
	return found && status == "confirming", err
}

// OnPaid 는 결제 확정을 받아 예약을 확정한다. 예약 유지 시간은 예약 당시 규칙으로 계산한다 (원칙 10).
// 대사가 다시 알릴 수 있으므로 이미 확정한 대여면 아무것도 하지 않는다.
func (m *Module) OnPaid(ctx context.Context, chargeID string) error {
	n, err := m.db.Exec(ctx, `UPDATE rentals SET status = 'reserved', confirmed_at = $2,
			hold_until = $2::timestamptz + make_interval(mins => (rules_snapshot->'time'->>'holdMinutes')::int)
		WHERE prepaid_charge_id = $1 AND status = 'confirming'`, chargeID, m.clock.Now())
	if err != nil || n == 1 {
		return err
	}
	var confirmed bool
	found, err := store.One(ctx, m.db, `SELECT confirmed_at IS NOT NULL FROM rentals WHERE prepaid_charge_id = $1`,
		[]any{chargeID}, &confirmed)
	if err != nil || (found && confirmed) {
		return err
	}
	return fmt.Errorf("%w: %s", ErrNotConfirming, chargeID)
}

// OnFailed 는 결제 실패나 "확인 필요"를 받아 기기를 풀어 준다.
func (m *Module) OnFailed(ctx context.Context, chargeID string, reason string) error {
	_, err := m.db.Exec(ctx, `UPDATE rentals SET status = 'payment_failed', ended_at = $2
		WHERE prepaid_charge_id = $1 AND status IN ('pending_payment', 'confirming')`, chargeID, m.clock.Now())
	return err
}

// OnPaidTooLate 는 이미 풀어 준 예약이 뒤늦게 승인된 경우다. 예약을 되살리지 않고 환불을 요청한다 (C4×C6).
func (m *Module) OnPaidTooLate(ctx context.Context, chargeID string) error {
	slog.Warn("풀어 준 예약이 뒤늦게 승인됨. 환불 요청", "chargeId", chargeID)
	return m.db.InTx(ctx, func(tx store.Tx) error {
		return m.pay.RequestRefund(ctx, tx, chargeID, "paid_too_late")
	})
}

// EnsureDemoDevices 는 개발·시연 모드에서 시연용 기기를 넣는다. 이미 있으면 그대로 둔다.
func (m *Module) EnsureDemoDevices(ctx context.Context) error {
	// 위치는 시연용 가상 캠퍼스(web/student/src/campus.ts) 안이다. 반납하면 반납 위치로 옮겨진다.
	demo := []DeviceView{
		{ID: "dev_k0001", Number: "K0001", Kind: "kickboard", Lat: 37.5665, Lng: 126.9780},
		{ID: "dev_k0002", Number: "K0002", Kind: "kickboard", Lat: 37.5668, Lng: 126.9786},
		{ID: "dev_b0001", Number: "B0001", Kind: "ebike", Lat: 37.5661, Lng: 126.9774},
		{ID: "dev_k0003", Number: "K0003", Kind: "kickboard", Lat: 37.5679, Lng: 126.9768},
		{ID: "dev_k0004", Number: "K0004", Kind: "kickboard", Lat: 37.5650, Lng: 126.9798},
		{ID: "dev_k0005", Number: "K0005", Kind: "kickboard", Lat: 37.5645, Lng: 126.9763},
		{ID: "dev_b0002", Number: "B0002", Kind: "ebike", Lat: 37.5683, Lng: 126.9800},
		{ID: "dev_b0003", Number: "B0003", Kind: "ebike", Lat: 37.5657, Lng: 126.9757},
	}
	for _, d := range demo {
		if _, err := m.db.Exec(ctx, `INSERT INTO devices (id, number, kind, lat, lng, created_at)
			VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT (number) DO NOTHING`,
			d.ID, d.Number, d.Kind, d.Lat, d.Lng, m.clock.Now()); err != nil {
			return err
		}
	}
	return nil
}

func newID(prefix string) string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return prefix + hex.EncodeToString(b)
}
