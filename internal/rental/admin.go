package rental

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"campusmobility/internal/payment"
	"campusmobility/internal/port/store"
)

// 관리 모듈이 부르는 약속이다 (implementation-plan.md 3.3, ④-b). 기기 운영 상태와 위치는 이 약속으로만 바뀐다 (의존 규칙 4).

var (
	ErrDeviceNotFound = &Error{"DEVICE_NOT_FOUND", "없는 기기예요"}
	ErrDeviceBusy     = &Error{"DEVICE_BUSY", "진행 중인 예약이나 이용이 있어 숨길 수 없어요"}
	ErrBadDevice      = &Error{"BAD_REQUEST", "기기 정보가 올바르지 않아요"}
)

// Admin 은 관리 모듈이 부른다.
type Admin interface {
	Devices(ctx context.Context) ([]AdminDevice, error)
	RegisterDevice(ctx context.Context, kind string, lat, lng float64) (DeviceView, error)
	SetLocation(ctx context.Context, deviceID string, lat, lng float64) error
	SetStatus(ctx context.Context, deviceID, status string) error
	Overdue(ctx context.Context) ([]OverdueRental, error)
	ForceEnd(ctx context.Context, rentalID string, lat, lng float64) (ReturnResult, error)
	Affected(ctx context.Context, from, to time.Time) ([]AffectedRental, error)
	Counts(ctx context.Context, dayStart time.Time) (Counts, error)
}

var _ Admin = (*Module)(nil)

// AdminDevice 는 관리 화면의 기기 한 대다.
type AdminDevice struct {
	ID, Number, Kind, OpsStatus string
	Lat, Lng                    float64
	Rental                      *DeviceRental
	Reports                     []DeviceReport
}

// DeviceRental 은 기기의 진행 중인 대여다.
type DeviceRental struct {
	ID, Status, UserID string
	StartedAt          *time.Time
}

// DeviceReport 는 아직 처리하지 않은 신고다.
type DeviceReport struct {
	Kind, Memo string
	CreatedAt  time.Time
}

// OverdueRental 은 예약 당시 최대 이용 시간을 넘긴 이용이다 (F33).
type OverdueRental struct {
	ID, DeviceID, DeviceNumber, Kind, UserID string
	StartedAt                                time.Time
	Minutes, MaxMinutes                      int
	ExpectedExtra                            int64
}

// AffectedRental 은 어떤 시간대에 진행 중이던 대여다 (F20 영향받은 학생 산출).
type AffectedRental struct {
	ID, UserID, DeviceNumber, Status string
	CreatedAt                        time.Time
	EndedAt                          *time.Time
}

// Counts 는 대시보드의 기기·대여 수다 (F18).
type Counts struct {
	Total, Available, Reserved, InUse, Hidden int
	RentalsToday                              int
}

// opsStatuses 는 관리자가 고를 수 있는 운영 상태다. "신고됨"은 학생 신고로만 된다.
var opsStatuses = map[string]bool{"active": true, "needs_check": true, "repair": true, "charging": true}

var kindPrefix = map[string]string{"kickboard": "K", "ebike": "B"}

func badLatLng(lat, lng float64) bool {
	return lat < -90 || lat > 90 || lng < -180 || lng > 180 || (lat == 0 && lng == 0)
}

// Devices 는 모든 기기와 진행 중인 대여, 처리 안 된 신고를 돌려준다.
func (m *Module) Devices(ctx context.Context) ([]AdminDevice, error) {
	now := m.clock.Now()
	rows, err := m.db.Query(ctx, `
		SELECT d.id, d.number, d.kind, d.ops_status, d.lat, d.lng, r.id, r.status, r.user_id, r.started_at
		FROM devices d LEFT JOIN rentals r ON r.device_id = d.id AND r.status IN `+activeStatuses+` AND `+notStale+`
		ORDER BY d.number`, now)
	if err != nil {
		return nil, err
	}
	list := []AdminDevice{}
	index := map[string]int{}
	for rows.Next() {
		var d AdminDevice
		var rid, rstatus, ruser *string
		var started *time.Time
		if err := rows.Scan(&d.ID, &d.Number, &d.Kind, &d.OpsStatus, &d.Lat, &d.Lng, &rid, &rstatus, &ruser, &started); err != nil {
			rows.Close()
			return nil, err
		}
		if rid != nil {
			d.Rental = &DeviceRental{ID: *rid, Status: *rstatus, UserID: *ruser, StartedAt: started}
		}
		d.Reports = []DeviceReport{}
		index[d.ID] = len(list)
		list = append(list, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = m.db.Query(ctx, `SELECT device_id, kind, memo, created_at FROM device_reports WHERE resolved_at IS NULL ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var r DeviceReport
		if err := rows.Scan(&id, &r.Kind, &r.Memo, &r.CreatedAt); err != nil {
			return nil, err
		}
		if i, ok := index[id]; ok {
			list[i].Reports = append(list[i].Reports, r)
		}
	}
	return list, rows.Err()
}

// RegisterDevice 는 기기를 등록하고 번호(종류 글자 + 숫자 4자리)를 새로 발급한다 (F15, 3.7). 위치도 함께 정한다 (F32).
func (m *Module) RegisterDevice(ctx context.Context, kind string, lat, lng float64) (DeviceView, error) {
	prefix, ok := kindPrefix[kind]
	if !ok || badLatLng(lat, lng) {
		return DeviceView{}, ErrBadDevice
	}
	for try := 0; try < 5; try++ {
		var last *string
		if _, err := store.One(ctx, m.db, `SELECT max(number) FROM devices WHERE number LIKE $1`, []any{prefix + "%"}, &last); err != nil {
			return DeviceView{}, err
		}
		next := 1
		if last != nil {
			n, err := strconv.Atoi(strings.TrimPrefix(*last, prefix))
			if err != nil {
				return DeviceView{}, fmt.Errorf("기기 번호 형식이 다름: %s", *last)
			}
			next = n + 1
		}
		if next > 9999 {
			return DeviceView{}, ErrBadDevice
		}
		d := DeviceView{Number: fmt.Sprintf("%s%04d", prefix, next), Kind: kind, Lat: lat, Lng: lng}
		d.ID = "dev_" + strings.ToLower(d.Number)
		_, err := m.db.Exec(ctx, `INSERT INTO devices (id, number, kind, lat, lng, created_at) VALUES ($1, $2, $3, $4, $5, $6)`,
			d.ID, d.Number, d.Kind, lat, lng, m.clock.Now())
		if errors.Is(err, store.ErrUniqueViolation) {
			continue // 다른 관리자가 같은 번호를 먼저 받았다
		}
		return d, err
	}
	return DeviceView{}, errors.New("기기 번호를 발급하지 못함")
}

// SetLocation 은 기기 위치를 정한다 (F32: 등록, 수리·재배치 후, 강제 종료 때).
func (m *Module) SetLocation(ctx context.Context, deviceID string, lat, lng float64) error {
	if badLatLng(lat, lng) {
		return ErrBadDevice
	}
	n, err := m.db.Exec(ctx, `UPDATE devices SET lat = $2, lng = $3 WHERE id = $1`, deviceID, lat, lng)
	if err == nil && n == 0 {
		return ErrDeviceNotFound
	}
	return err
}

// SetStatus 는 운영 상태를 바꾼다 (F16). active 가 아니면 학생 목록에서 숨는다.
// 진행 중인 대여가 있는 기기는 숨기지 않는다(학생이 기기를 잃지 않도록). active 로 돌리면 남은 신고를 처리한 것으로 표시한다.
func (m *Module) SetStatus(ctx context.Context, deviceID, status string) error {
	if !opsStatuses[status] {
		return ErrBadDevice
	}
	now := m.clock.Now()
	return m.db.InTx(ctx, func(tx store.Tx) error {
		// 기기를 먼저 잠그고, 진행 중인 대여는 다음 문장에서 본다. 예약이 기기를 공유 잠금한 채 끝나기를 기다렸다면
		// 그 예약이 넣은 대여는 새 문장에서만 보인다(문장마다 그 시작 시점의 데이터를 읽는다).
		var exists bool
		found, err := store.One(ctx, tx, `SELECT true FROM devices WHERE id = $1 FOR UPDATE`, []any{deviceID}, &exists)
		if err != nil {
			return err
		}
		if !found {
			return ErrDeviceNotFound
		}
		var busy bool
		if _, err := store.One(ctx, tx, `SELECT EXISTS (SELECT 1 FROM rentals r WHERE r.device_id = $2 AND r.status IN `+activeStatuses+` AND `+notStale+`)`,
			[]any{now, deviceID}, &busy); err != nil {
			return err
		}
		if busy && status != "active" {
			return ErrDeviceBusy
		}
		if _, err := tx.Exec(ctx, `UPDATE devices SET ops_status = $2 WHERE id = $1`, deviceID, status); err != nil {
			return err
		}
		if status == "active" {
			_, err = tx.Exec(ctx, `UPDATE device_reports SET resolved_at = $2 WHERE device_id = $1 AND resolved_at IS NULL`, deviceID, now)
		}
		return err
	})
}

// overdueCond 는 예약 당시 최대 이용 시간을 넘긴 이용이다. $1 은 지금 시각이다.
const overdueCond = `r.status = 'in_use' AND r.started_at + make_interval(mins => (r.rules_snapshot->'time'->>'maxUseMinutes')::int) <= $1`

// Overdue 는 최대 이용 시간을 넘긴 이용이다 (F33). 요청할 때마다 계산하므로 넘긴 순간부터 보인다.
func (m *Module) Overdue(ctx context.Context) ([]OverdueRental, error) {
	now := m.clock.Now()
	rows, err := m.db.Query(ctx, `SELECT r.id, d.id, d.number, d.kind, r.user_id, r.started_at, r.rules_snapshot
		FROM rentals r JOIN devices d ON d.id = r.device_id WHERE `+overdueCond+` ORDER BY r.started_at`, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []OverdueRental{}
	for rows.Next() {
		var o OverdueRental
		var snap []byte
		if err := rows.Scan(&o.ID, &o.DeviceID, &o.DeviceNumber, &o.Kind, &o.UserID, &o.StartedAt, &snap); err != nil {
			return nil, err
		}
		r, err := snapshotRules(snap)
		if err != nil {
			return nil, err
		}
		o.Minutes = usedMinutes(o.StartedAt, now)
		o.MaxMinutes = r.Time.MaxUseMinutes
		o.ExpectedExtra = ExtraAmount(r, o.Kind, o.Minutes)
		list = append(list, o)
	}
	return list, rows.Err()
}

// ForceEnd 는 이용을 강제로 끝내고 기기를 관리자가 정한 곳에 둔다 (F33, F32).
// 추가 요금은 예약 당시 규칙으로 계산해 미납으로 남긴다(상한이 있다). 학생 위치를 받지 않으므로 반납 위치는 기록하지 않는다.
func (m *Module) ForceEnd(ctx context.Context, rentalID string, lat, lng float64) (ReturnResult, error) {
	if badLatLng(lat, lng) {
		return ReturnResult{}, ErrBadDevice
	}
	now := m.clock.Now()
	var res ReturnResult
	err := m.db.InTx(ctx, func(tx store.Tx) error {
		var userID, deviceID, number, kind string
		var startedAt time.Time
		var snap []byte
		found, err := store.One(ctx, tx, `UPDATE rentals r SET status = 'force_ended', ended_at = $2
			FROM devices d WHERE d.id = r.device_id AND r.id = $1 AND r.status = 'in_use'
			RETURNING r.user_id, r.device_id, d.number, d.kind, r.started_at, r.rules_snapshot`,
			[]any{rentalID, now}, &userID, &deviceID, &number, &kind, &startedAt, &snap)
		if err != nil {
			return err
		}
		if !found {
			return ErrNotInUse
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
				OrderName: fmt.Sprintf("%s %s 추가 요금 (%d분 이용, 강제 종료)", kindLabel[kind], number, res.Minutes),
			})
			if err != nil {
				return err
			}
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
	slog.Info("강제 종료", "rentalId", rentalID, "minutes", res.Minutes, "extra", res.ExtraAmount)
	return res, nil
}

// Affected 는 [from, to) 시간대에 진행 중이던 대여다. 사고 때 영향받은 학생을 찾는 데 쓴다 (F20).
func (m *Module) Affected(ctx context.Context, from, to time.Time) ([]AffectedRental, error) {
	rows, err := m.db.Query(ctx, `SELECT r.id, r.user_id, d.number, r.status, r.created_at, r.ended_at
		FROM rentals r JOIN devices d ON d.id = r.device_id
		WHERE r.created_at < $2 AND (r.ended_at IS NULL OR r.ended_at >= $1)
		ORDER BY r.user_id, r.created_at`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []AffectedRental{}
	for rows.Next() {
		var a AffectedRental
		if err := rows.Scan(&a.ID, &a.UserID, &a.DeviceNumber, &a.Status, &a.CreatedAt, &a.EndedAt); err != nil {
			return nil, err
		}
		list = append(list, a)
	}
	return list, rows.Err()
}

// Counts 는 대시보드의 기기·대여 수다. dayStart 는 오늘 0시(한국 시간)다.
func (m *Module) Counts(ctx context.Context, dayStart time.Time) (Counts, error) {
	now := m.clock.Now()
	var c Counts
	_, err := store.One(ctx, m.db, `
		WITH active AS (
			SELECT r.device_id, r.status FROM rentals r WHERE r.status IN `+activeStatuses+` AND `+notStale+`)
		SELECT
			(SELECT count(*) FROM devices),
			(SELECT count(*) FROM devices d WHERE d.ops_status = 'active' AND NOT EXISTS (SELECT 1 FROM active a WHERE a.device_id = d.id)),
			(SELECT count(*) FROM active WHERE status <> 'in_use'),
			(SELECT count(*) FROM active WHERE status = 'in_use'),
			(SELECT count(*) FROM devices WHERE ops_status <> 'active'),
			(SELECT count(*) FROM rentals WHERE created_at >= $2)`,
		[]any{now, dayStart}, &c.Total, &c.Available, &c.Reserved, &c.InUse, &c.Hidden, &c.RentalsToday)
	return c, err
}

// PurgeLocations 는 보관 기간(운영 규칙 privacy.location_retention_days)이 지난 반납 위치를 지운다 (F22, AD-S005).
// 1분 정리 작업이 부른다. 보관 기간을 모르면(0) 지우지 않는다.
func (m *Module) PurgeLocations(ctx context.Context) (int64, error) {
	days := m.rules.Get().Privacy.LocationRetentionDays
	if days < 1 {
		slog.Warn("반납 위치 보관 기간을 몰라 파기하지 않음", "days", days)
		return 0, nil
	}
	return m.db.Exec(ctx, `DELETE FROM return_locations WHERE recorded_at < $1`,
		m.clock.Now().Add(-time.Duration(days)*24*time.Hour))
}
