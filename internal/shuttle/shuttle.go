// Package shuttle 은 셔틀 모듈이다. 단말 위치 수신, 노선·정류장, 도착 예상과 끊김 판정을 맡는다 (F04, F23, F24).
// 셔틀은 조회 모듈을 import 하지 않는다. 조회가 2초마다 Latest 를 부른다 (의존 규칙 6, 원칙 15).
package shuttle

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"math"
	"time"

	"campusmobility/internal/port/clock"
	"campusmobility/internal/port/store"
)

// Config 는 셔틀의 설계 상수다. 값은 조립하는 곳(cmd/server/app)에서 넣는다 (implementation-plan.md 3.4).
type Config struct {
	StaleAfter        time.Duration // 마지막으로 받은 지 이 시간이 지나면 "위치 정보 지연" (30초)
	SpeedMetersPerMin float64       // 도착 예상에 쓰는 평균 속도 (분당 250m)
}

// View 는 학생 화면에 보여 줄 셔틀 한 대다.
type View struct {
	RouteID    string
	RouteName  string
	Lat, Lng   float64
	NextStop   string
	EtaMinutes int
	Stale      bool
}

// Positions 는 조회 모듈이 2초마다 부른다 (implementation-plan.md 3.3).
type Positions interface {
	Latest(ctx context.Context) ([]View, error)
}

var (
	// ErrUnknownDevice 는 등록되지 않았거나 키가 틀린 단말이다 (401).
	ErrUnknownDevice = errors.New("등록되지 않은 셔틀 단말")
	// ErrBadPosition 은 위치 값이 올바르지 않은 경우다 (400).
	ErrBadPosition = errors.New("셔틀 위치가 올바르지 않음")
)

// Module 은 셔틀 모듈이다.
type Module struct {
	db    store.DB
	clock clock.Clock
	cfg   Config
}

var _ Positions = (*Module)(nil)

// New 는 셔틀 모듈을 만든다.
func New(db store.DB, c clock.Clock, cfg Config) *Module {
	return &Module{db: db, clock: c, cfg: cfg}
}

// HashKey 는 단말 키의 해시다. 서버에는 이 값만 저장한다 (3.6).
func HashKey(key string) string {
	h := sha256.Sum256([]byte(key))
	return hex.EncodeToString(h[:])
}

// NewKey 는 무작위 32바이트 단말 키를 만든다.
func NewKey() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func newID(prefix string) string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return prefix + hex.EncodeToString(b)
}

// Receive 는 단말이 보낸 위치를 최신 위치로 저장한다. 늦게 도착한 옛 위치는 무시한다.
func (m *Module) Receive(ctx context.Context, key string, lat, lng float64, sentAt time.Time) error {
	if key == "" {
		return ErrUnknownDevice
	}
	if lat < -90 || lat > 90 || lng < -180 || lng > 180 || (lat == 0 && lng == 0) {
		return ErrBadPosition
	}
	var deviceID string
	found, err := store.One(ctx, m.db, `SELECT id FROM shuttle_devices WHERE key_hash = $1`, []any{HashKey(key)}, &deviceID)
	if err != nil {
		return err
	}
	if !found {
		return ErrUnknownDevice
	}
	now := m.clock.Now()
	if sentAt.IsZero() || sentAt.After(now.Add(time.Minute)) {
		sentAt = now // 단말 시계가 비었거나 크게 앞서면 받은 시각을 쓴다
	}
	_, err = m.db.Exec(ctx, `INSERT INTO shuttle_positions (device_id, lat, lng, sent_at, received_at)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (device_id) DO UPDATE SET lat = EXCLUDED.lat, lng = EXCLUDED.lng,
			sent_at = EXCLUDED.sent_at, received_at = EXCLUDED.received_at
		WHERE shuttle_positions.sent_at <= EXCLUDED.sent_at`, deviceID, lat, lng, sentAt, now)
	return err
}

// Register 는 단말을 등록하고 키를 돌려준다. 키는 이때 한 번만 알 수 있다 (cmd/shuttlectl).
func (m *Module) Register(ctx context.Context, routeID, name string) (id, key string, err error) {
	key = NewKey()
	id = newID("shd_")
	_, err = m.db.Exec(ctx, `INSERT INTO shuttle_devices (id, route_id, name, key_hash, created_at) VALUES ($1, $2, $3, $4, $5)`,
		id, routeID, name, HashKey(key), m.clock.Now())
	return id, key, err
}

// Stop 은 정류장이다.
type Stop struct {
	Name     string
	Lat, Lng float64
}

// DemoRoute 는 시연용 가상 캠퍼스의 순환 노선이다. 화면(web/shared 캠퍼스 데이터)과 같은 좌표다.
var DemoRoute = struct {
	ID, Name string
	Stops    []Stop
}{"R1", "캠퍼스 순환", []Stop{
	{"정문", 37.56433, 126.97600},
	{"체육관", 37.56560, 126.97600},
	{"중앙도서관", 37.56716, 126.97600},
	{"기숙사", 37.56716, 126.98060},
	{"공학관", 37.56590, 126.98060},
	{"학생회관", 37.56590, 126.97780},
	{"주차장", 37.56433, 126.97780},
}}

// EnsureDemo 는 개발·시연 모드에서 시연용 노선과 단말(키는 key)을 넣는다. 여러 번 불러도 된다.
func (m *Module) EnsureDemo(ctx context.Context, key string) error {
	return m.db.InTx(ctx, func(tx store.Tx) error {
		r := DemoRoute
		if _, err := tx.Exec(ctx, `INSERT INTO shuttle_routes (id, name) VALUES ($1, $2)
			ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name`, r.ID, r.Name); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM shuttle_stops WHERE route_id = $1`, r.ID); err != nil {
			return err
		}
		for i, s := range r.Stops {
			if _, err := tx.Exec(ctx, `INSERT INTO shuttle_stops (route_id, seq, name, lat, lng) VALUES ($1, $2, $3, $4, $5)`,
				r.ID, i+1, s.Name, s.Lat, s.Lng); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `INSERT INTO shuttle_devices (id, route_id, name, key_hash, created_at)
			VALUES ('shd_demo', $1, '시연 1호차', $2, $3)
			ON CONFLICT (id) DO UPDATE SET key_hash = EXCLUDED.key_hash, route_id = EXCLUDED.route_id`,
			r.ID, HashKey(key), m.clock.Now())
		return err
	})
}

// Latest 는 위치를 한 번이라도 보낸 단말마다 최신 위치, 다음 정류장, 도착 예상, 끊김 여부를 돌려준다.
func (m *Module) Latest(ctx context.Context) ([]View, error) {
	stops := map[string][]Stop{}
	rows, err := m.db.Query(ctx, `SELECT route_id, name, lat, lng FROM shuttle_stops ORDER BY route_id, seq`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var route string
		var s Stop
		if err := rows.Scan(&route, &s.Name, &s.Lat, &s.Lng); err != nil {
			rows.Close()
			return nil, err
		}
		stops[route] = append(stops[route], s)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = m.db.Query(ctx, `SELECT r.id, r.name, p.lat, p.lng, p.received_at
		FROM shuttle_positions p JOIN shuttle_devices d ON d.id = p.device_id JOIN shuttle_routes r ON r.id = d.route_id
		ORDER BY r.id, d.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	now := m.clock.Now()
	list := []View{}
	for rows.Next() {
		var v View
		var received time.Time
		if err := rows.Scan(&v.RouteID, &v.RouteName, &v.Lat, &v.Lng, &received); err != nil {
			return nil, err
		}
		v.Stale = now.Sub(received) > m.cfg.StaleAfter
		v.NextStop, v.EtaMinutes = m.nextStop(stops[v.RouteID], v.Lat, v.Lng)
		list = append(list, v)
	}
	return list, rows.Err()
}

// nextStop 은 위치를 노선(정류장을 순서대로 이은 순환선)에 투영해 다음 정류장과 도착 예상(분)을 구한다.
func (m *Module) nextStop(stops []Stop, lat, lng float64) (string, int) {
	if len(stops) < 2 || m.cfg.SpeedMetersPerMin <= 0 {
		return "", 0
	}
	// 캠퍼스 크기에서는 위도·경도를 미터 평면으로 펴도 충분히 정확하다.
	mPerLat := 111320.0
	mPerLng := 111320.0 * math.Cos(stops[0].Lat*math.Pi/180)
	xy := func(la, ln float64) (float64, float64) { return ln * mPerLng, la * mPerLat }
	px, py := xy(lat, lng)
	best, bestDist, remain := 0, math.Inf(1), 0.0
	for i := range stops {
		a, b := stops[i], stops[(i+1)%len(stops)]
		ax, ay := xy(a.Lat, a.Lng)
		bx, by := xy(b.Lat, b.Lng)
		dx, dy := bx-ax, by-ay
		segLen := math.Hypot(dx, dy)
		t := 0.0
		if segLen > 0 {
			t = math.Max(0, math.Min(1, ((px-ax)*dx+(py-ay)*dy)/(segLen*segLen)))
		}
		d := math.Hypot(px-(ax+t*dx), py-(ay+t*dy))
		if d < bestDist {
			best, bestDist, remain = i, d, (1-t)*segLen
		}
	}
	next := stops[(best+1)%len(stops)]
	return next.Name, int(math.Ceil(remain / m.cfg.SpeedMetersPerMin))
}
