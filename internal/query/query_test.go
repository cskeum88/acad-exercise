package query_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	fakeclock "campusmobility/internal/adapter/fake/clock"
	"campusmobility/internal/query"
	"campusmobility/internal/rental"
	"campusmobility/internal/rules"
	"campusmobility/internal/shuttle"
)

type fakeDevices struct {
	calls atomic.Int32
	list  []rental.DeviceView
	err   error
}

func (f *fakeDevices) ListAvailable(ctx context.Context) ([]rental.DeviceView, error) {
	f.calls.Add(1)
	return f.list, f.err
}

type fakeShuttles struct {
	calls atomic.Int32
	list  []shuttle.View
	err   error
}

func (f *fakeShuttles) Latest(ctx context.Context) ([]shuttle.View, error) {
	f.calls.Add(1)
	return f.list, f.err
}

type fixedRules struct{ r rules.Rules }

func (f fixedRules) Get() rules.Rules { return f.r }

var feeRules = fixedRules{rules.Rules{Fees: map[string]rules.Fee{
	"kickboard": {PrepaidFee: 1500, ExtraFee: 500}, "ebike": {PrepaidFee: 1000, ExtraFee: 300},
}}}

func TestNearbyIsServedFromMemory(t *testing.T) {
	clk := fakeclock.New(time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC))
	devices := &fakeDevices{list: []rental.DeviceView{
		{ID: "dev_k0001", Number: "K0001", Kind: "kickboard", Lat: 37.1, Lng: 127.1},
		{ID: "dev_b0001", Number: "B0001", Kind: "ebike", Lat: 37.2, Lng: 127.2},
	}}
	shuttles := &fakeShuttles{list: []shuttle.View{{RouteID: "R1", RouteName: "캠퍼스 순환", Lat: 37.56, Lng: 126.97, NextStop: "정문", EtaMinutes: 2, Stale: true}}}
	m := query.New(devices, shuttles, feeRules, clk, 5)

	// 첫 목록 전에도 빈 배열로 응답한다 (화면이 null 을 받지 않게).
	b, _ := json.Marshal(m.Nearby())
	if !strings.Contains(string(b), `"devices":[]`) || !strings.Contains(string(b), `"shuttles":[]`) {
		t.Fatalf("빈 목록 = %s", b)
	}
	clk.Advance(2 * time.Second)
	if err := m.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	for range 1000 {
		m.Nearby()
	}
	if devices.calls.Load() != 1 || shuttles.calls.Load() != 1 {
		t.Fatalf("폴링이 대여·셔틀 모듈을 불렀다: %d회, %d회 (원칙 4)", devices.calls.Load(), shuttles.calls.Load())
	}
	s := m.Nearby()
	if s.PollSeconds != 5 || !s.GeneratedAt.Equal(clk.Now()) || len(s.Devices) != 2 {
		t.Fatalf("목록 = %+v", s)
	}
	if d := s.Devices[0]; d.PrepaidFee != 1500 || d.ExtraFee != 500 || s.Devices[1].PrepaidFee != 1000 {
		t.Fatalf("요금은 운영 규칙의 현재 값이어야 함: %+v", s.Devices)
	}
	b, _ = json.Marshal(s.Shuttles)
	if want := `[{"routeId":"R1","routeName":"캠퍼스 순환","lat":37.56,"lng":126.97,"nextStop":"정문","etaMinutes":2,"stale":true}]`; string(b) != want {
		t.Fatalf("셔틀 = %s, 기대 %s", b, want)
	}
}

func TestShuttleFailureKeepsDevicesFresh(t *testing.T) {
	clk := fakeclock.New(time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC))
	devices := &fakeDevices{list: []rental.DeviceView{{ID: "d", Number: "K0001", Kind: "kickboard"}}}
	shuttles := &fakeShuttles{list: []shuttle.View{{RouteID: "R1", RouteName: "캠퍼스 순환", NextStop: "정문"}}}
	m := query.New(devices, shuttles, feeRules, clk, 5)
	if err := m.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	shuttles.err = errors.New("셔틀 표 읽기 실패")
	devices.list = append(devices.list, rental.DeviceView{ID: "d2", Number: "K0002", Kind: "kickboard"})
	if err := m.Refresh(context.Background()); err != nil {
		t.Fatalf("셔틀을 못 읽어도 기기 목록은 새로 만들어야 함: %v", err)
	}
	s := m.Nearby()
	if len(s.Devices) != 2 || len(s.Shuttles) != 1 || s.Shuttles[0].RouteID != "R1" {
		t.Fatalf("기기는 새 목록, 셔틀은 이전 값이어야 함: %+v", s)
	}
}

func TestRefreshFailureKeepsPreviousList(t *testing.T) {
	clk := fakeclock.New(time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC))
	devices := &fakeDevices{list: []rental.DeviceView{{ID: "d", Number: "K0001", Kind: "kickboard"}}}
	m := query.New(devices, &fakeShuttles{}, feeRules, clk, 5)
	if err := m.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	devices.err = errors.New("DB 끊김")
	if err := m.Refresh(context.Background()); err == nil {
		t.Fatal("오류를 알려야 함")
	}
	if len(m.Nearby().Devices) != 1 {
		t.Fatal("실패하면 이전 목록을 그대로 둬야 함")
	}
}
