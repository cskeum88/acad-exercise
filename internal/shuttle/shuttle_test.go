package shuttle_test

import (
	"context"
	"errors"
	"testing"
	"time"

	fakeclock "campusmobility/internal/adapter/fake/clock"
	"campusmobility/internal/adapter/postgres/pgtest"
	"campusmobility/internal/port/store"
	"campusmobility/internal/shuttle"
)

var t0 = time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC)

const demoKey = "test-demo-key"

func newModule(t *testing.T) (*shuttle.Module, *fakeclock.Clock, store.DB) {
	t.Helper()
	db := pgtest.New(t)
	clk := fakeclock.New(t0)
	m := shuttle.New(db, clk, shuttle.Config{StaleAfter: 30 * time.Second, SpeedMetersPerMin: 250})
	if err := m.EnsureDemo(context.Background(), demoKey); err != nil {
		t.Fatal(err)
	}
	if err := m.EnsureDemo(context.Background(), demoKey); err != nil {
		t.Fatal("두 번 넣어도 오류가 없어야 함:", err)
	}
	return m, clk, db
}

func latest(t *testing.T, m *shuttle.Module) []shuttle.View {
	t.Helper()
	list, err := m.Latest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// F23·F04: 등록된 단말의 위치를 받아 다음 정류장과 도착 예상(분당 250m)을 계산한다.
func TestReceiveAndNextStop(t *testing.T) {
	ctx := context.Background()
	m, clk, _ := newModule(t)
	if got := latest(t, m); len(got) != 0 {
		t.Fatalf("위치를 보낸 적 없는 단말은 보이지 않아야 함: %+v", got)
	}
	cases := []struct {
		name     string
		lat, lng float64
		next     string
		eta      int
	}{
		{"정문과 체육관 사이(남은 약 71m)", 37.564965, 126.976, "체육관", 1},
		{"중앙도서관을 막 지남(남은 약 388m)", 37.56716, 126.9762, "기숙사", 2},
		{"주차장에서 정문으로(마지막 구간, 남은 약 88m)", 37.56433, 126.9770, "정문", 1},
		{"기숙사에서 공학관으로(남은 약 11m)", 37.56600, 126.98060, "공학관", 1},
		{"노선에서 9m 벗어남(가까운 공학관→학생회관 구간에 투영, 남은 약 194m)", 37.56598, 126.98000, "학생회관", 1},
	}
	for _, c := range cases {
		clk.Advance(3 * time.Second)
		if err := m.Receive(ctx, demoKey, c.lat, c.lng, clk.Now()); err != nil {
			t.Fatal(err)
		}
		got := latest(t, m)
		if len(got) != 1 {
			t.Fatalf("%s: 셔틀 %d대", c.name, len(got))
		}
		v := got[0]
		if v.RouteID != "R1" || v.RouteName != "캠퍼스 순환" || v.Lat != c.lat || v.Lng != c.lng || v.Stale {
			t.Fatalf("%s: %+v", c.name, v)
		}
		if v.NextStop != c.next || v.EtaMinutes != c.eta {
			t.Errorf("%s: 다음 정류장 %s %d분 (기대 %s %d분)", c.name, v.NextStop, v.EtaMinutes, c.next, c.eta)
		}
	}
}

// F24: 마지막으로 받은 지 30초가 넘으면 "위치 정보 지연". 다시 받으면 풀린다.
func TestStaleAfterThirtySeconds(t *testing.T) {
	ctx := context.Background()
	m, clk, _ := newModule(t)
	if err := m.Receive(ctx, demoKey, 37.564965, 126.976, clk.Now()); err != nil {
		t.Fatal(err)
	}
	clk.Advance(30 * time.Second)
	if latest(t, m)[0].Stale {
		t.Fatal("30초까지는 지연이 아님")
	}
	clk.Advance(time.Second)
	if !latest(t, m)[0].Stale {
		t.Fatal("30초가 넘으면 지연")
	}
	if err := m.Receive(ctx, demoKey, 37.5650, 126.976, clk.Now()); err != nil {
		t.Fatal(err)
	}
	if v := latest(t, m)[0]; v.Stale || v.Lat != 37.5650 {
		t.Fatalf("다시 받으면 지연이 풀려야 함: %+v", v)
	}
}

// 늦게 도착한 옛 위치는 최신 위치를 덮지 않는다. 단말 시계가 비었거나 크게 앞서면 받은 시각을 쓴다.
func TestOlderPositionIsIgnored(t *testing.T) {
	ctx := context.Background()
	m, clk, _ := newModule(t)
	if err := m.Receive(ctx, demoKey, 37.5650, 126.976, clk.Now()); err != nil {
		t.Fatal(err)
	}
	if err := m.Receive(ctx, demoKey, 37.5644, 126.976, clk.Now().Add(-5*time.Second)); err != nil {
		t.Fatal(err)
	}
	if v := latest(t, m)[0]; v.Lat != 37.5650 {
		t.Fatalf("옛 위치가 덮어씀: %+v", v)
	}
	clk.Advance(time.Second)
	if err := m.Receive(ctx, demoKey, 37.5652, 126.976, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if err := m.Receive(ctx, demoKey, 37.5653, 126.976, clk.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if v := latest(t, m)[0]; v.Lat != 37.5653 {
		t.Fatalf("받은 시각으로 바꿔 저장해야 함: %+v", v)
	}
}

// 3.6: 등록되지 않았거나 키가 틀린 단말, 잘못된 위치는 거부한다. 키를 바꾸면 옛 키는 통하지 않는다.
func TestRejectsUnknownKeyAndBadPosition(t *testing.T) {
	ctx := context.Background()
	m, clk, _ := newModule(t)
	for _, key := range []string{"", "wrong-key", demoKey + " "} {
		if err := m.Receive(ctx, key, 37.565, 126.976, clk.Now()); !errors.Is(err, shuttle.ErrUnknownDevice) {
			t.Errorf("키 %q: %v", key, err)
		}
	}
	for _, p := range [][2]float64{{0, 0}, {91, 126.9}, {37.5, 181}} {
		if err := m.Receive(ctx, demoKey, p[0], p[1], clk.Now()); !errors.Is(err, shuttle.ErrBadPosition) {
			t.Errorf("위치 %v: %v", p, err)
		}
	}
	if err := m.EnsureDemo(ctx, "rotated-key"); err != nil {
		t.Fatal(err)
	}
	if err := m.Receive(ctx, demoKey, 37.565, 126.976, clk.Now()); !errors.Is(err, shuttle.ErrUnknownDevice) {
		t.Fatalf("바꾼 뒤 옛 키: %v", err)
	}
	if err := m.Receive(ctx, "rotated-key", 37.565, 126.976, clk.Now()); err != nil {
		t.Fatal(err)
	}
	if len(latest(t, m)) != 1 {
		t.Fatal("거부된 위치가 저장됨")
	}
}

// 3.6: 단말 등록은 키를 한 번만 돌려주고 서버에는 해시만 남긴다.
func TestRegisterStoresOnlyHash(t *testing.T) {
	ctx := context.Background()
	m, clk, db := newModule(t)
	id, key, err := m.Register(ctx, "R1", "1호차")
	if err != nil || id == "" || len(key) != 64 {
		t.Fatalf("등록 = %q, 키 %d자, %v", id, len(key), err)
	}
	var stored string
	if _, err := store.One(ctx, db, `SELECT key_hash FROM shuttle_devices WHERE id = $1`, []any{id}, &stored); err != nil {
		t.Fatal(err)
	}
	if stored == key || stored != shuttle.HashKey(key) {
		t.Fatal("키 원문이 아니라 해시만 저장해야 함")
	}
	if err := m.Receive(ctx, key, 37.5680, 126.9780, clk.Now()); err != nil {
		t.Fatal(err)
	}
	if err := m.Receive(ctx, demoKey, 37.5650, 126.976, clk.Now()); err != nil {
		t.Fatal(err)
	}
	if got := latest(t, m); len(got) != 2 {
		t.Fatalf("두 대가 보여야 함: %+v", got)
	}
	if _, _, err := m.Register(ctx, "R9", "없는 노선"); err == nil {
		t.Fatal("없는 노선에는 등록할 수 없어야 함")
	}
}
