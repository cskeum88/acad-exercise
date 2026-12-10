// Package query 는 조회 모듈이다. 주변 조회(/api/nearby)와 폴링은 이 모듈의 메모리 목록에서만 응답하고,
// 요청 처리 중에는 DB 나 외부를 부르지 않는다 (원칙 4, AD-P001).
// 목록은 2초마다 대여와 셔틀을 읽어 새로 만든다.
package query

import (
	"context"
	"sync/atomic"
	"time"

	"log/slog"

	"campusmobility/internal/port/clock"
	"campusmobility/internal/rental"
	"campusmobility/internal/rules"
	"campusmobility/internal/shuttle"
)

// Device 는 학생 화면에 보여 줄 이용 가능한 기기다.
type Device struct {
	ID         string  `json:"id"`
	Number     string  `json:"number"`
	Kind       string  `json:"kind"`
	Lat        float64 `json:"lat"`
	Lng        float64 `json:"lng"`
	PrepaidFee int64   `json:"prepaidFee"`
	ExtraFee   int64   `json:"extraFee"`
}

// Shuttle 은 셔틀 위치와 다음 정류장 도착 예상이다. stale 이면 화면은 "위치 정보 지연"을 보인다 (F24).
type Shuttle struct {
	RouteID    string  `json:"routeId"`
	RouteName  string  `json:"routeName"`
	Lat        float64 `json:"lat"`
	Lng        float64 `json:"lng"`
	NextStop   string  `json:"nextStop"`
	EtaMinutes int     `json:"etaMinutes"`
	Stale      bool    `json:"stale"`
}

// RuleTimes 는 기기 상세에 보여 줄 현재 운영 규칙의 시간 값이다. 단위는 분이다.
type RuleTimes struct {
	PrepaidMinutes    int `json:"prepaidMinutes"`
	ExtraUnitMinutes  int `json:"extraUnitMinutes"`
	ExtraGraceMinutes int `json:"extraGraceMinutes"`
}

// Snapshot 은 /api/nearby 응답 그대로의 메모리 목록이다.
type Snapshot struct {
	GeneratedAt time.Time `json:"generatedAt"`
	PollSeconds int       `json:"pollSeconds"`
	Rules       RuleTimes `json:"rules"`
	Devices     []Device  `json:"devices"`
	Shuttles    []Shuttle `json:"shuttles"`
}

func ruleTimes(r rules.Rules) RuleTimes {
	return RuleTimes{PrepaidMinutes: r.Time.PrepaidMinutes, ExtraUnitMinutes: r.Time.ExtraUnitMinutes, ExtraGraceMinutes: r.Time.ExtraGraceMinutes}
}

// Module 은 조회 모듈이다.
type Module struct {
	devices     rental.Availability
	shuttles    shuttle.Positions
	rules       rules.Current
	clock       clock.Clock
	pollSeconds int
	cur         atomic.Pointer[Snapshot]
}

// New 는 조회 모듈을 만든다. 첫 Refresh 전에는 빈 목록을 돌려준다.
func New(devices rental.Availability, shuttles shuttle.Positions, r rules.Current, c clock.Clock, pollSeconds int) *Module {
	m := &Module{devices: devices, shuttles: shuttles, rules: r, clock: c, pollSeconds: pollSeconds}
	m.cur.Store(&Snapshot{GeneratedAt: c.Now(), PollSeconds: pollSeconds, Rules: ruleTimes(r.Get()), Devices: []Device{}, Shuttles: []Shuttle{}})
	return m
}

// Refresh 는 목록을 새로 만든다. 스케줄러가 2초마다 부른다. 실패하면 이전 목록을 그대로 둔다.
func (m *Module) Refresh(ctx context.Context) error {
	list, err := m.devices.ListAvailable(ctx)
	if err != nil {
		return err
	}
	r := m.rules.Get()
	fees := r.Fees
	devices := make([]Device, 0, len(list))
	for _, d := range list {
		f := fees[d.Kind]
		devices = append(devices, Device{ID: d.ID, Number: d.Number, Kind: d.Kind, Lat: d.Lat, Lng: d.Lng,
			PrepaidFee: f.PrepaidFee, ExtraFee: f.ExtraFee})
	}
	// 셔틀을 읽지 못해도 기기 목록은 새로 만든다. 셔틀은 이전 값을 두고, 오래되면 화면이 지연으로 보인다.
	shuttles := m.cur.Load().Shuttles
	if views, err := m.shuttles.Latest(ctx); err != nil {
		slog.Warn("셔틀 위치를 읽지 못해 이전 값을 둠", "err", err)
	} else {
		shuttles = make([]Shuttle, 0, len(views))
		for _, v := range views {
			shuttles = append(shuttles, Shuttle{RouteID: v.RouteID, RouteName: v.RouteName, Lat: v.Lat, Lng: v.Lng,
				NextStop: v.NextStop, EtaMinutes: v.EtaMinutes, Stale: v.Stale})
		}
	}
	m.cur.Store(&Snapshot{GeneratedAt: m.clock.Now(), PollSeconds: m.pollSeconds, Rules: ruleTimes(r), Devices: devices, Shuttles: shuttles})
	return nil
}

// Nearby 는 메모리 목록을 돌려준다. DB 를 부르지 않는다.
func (m *Module) Nearby() *Snapshot { return m.cur.Load() }
