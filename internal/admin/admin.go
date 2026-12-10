// Package admin 은 관리 모듈이다. 대시보드, 기기 등록·위치·상태, 시간 넘긴 이용의 강제 종료, 확인 필요 결제·환불 처리,
// 현재 운영 규칙, 영향받은 학생 산출을 맡는다 (F15~F20, F32, F33, F35).
//
// 이 모듈은 감사 경계(internal/entry/auditgate)로만 들어온다 (의존 규칙 5). 기기 상태는 직접 바꾸지 않고
// 대여 모듈의 rental.Admin 약속으로만 바꾼다 (의존 규칙 4). 요금은 대여 모듈이 계산한다.
package admin

import (
	"context"
	"errors"
	"time"

	"campusmobility/internal/payment"
	"campusmobility/internal/port/clock"
	"campusmobility/internal/rental"
	"campusmobility/internal/rules"
	"campusmobility/internal/user"
)

// Payments 는 관리 모듈이 쓰는 결제 모듈 기능이다.
type Payments interface {
	NeedsReview(ctx context.Context) (payment.ReviewList, error)
	ResolveAttempt(ctx context.Context, attemptID string, approved bool) error
	ResolveRefund(ctx context.Context, refundID string, done bool) error
	Totals(ctx context.Context, dayStart time.Time) (payment.Totals, error)
}

// Rules 는 관리 모듈이 쓰는 운영 규칙 모듈 기능이다.
type Rules interface {
	Get() rules.Rules
	Status() rules.Status
}

// Users 는 이름과 학번을 찾는 데 쓴다.
type Users interface {
	Get(ctx context.Context, userID string) (user.Account, error)
}

// Module 은 관리 모듈이다.
type Module struct {
	rental  rental.Admin
	pay     Payments
	rules   Rules
	users   Users
	clock   clock.Clock
	baseURL string // QR 주소 앞부분 (https://도메인). 비면 /d/{번호}
}

// New 는 관리 모듈을 만든다.
func New(r rental.Admin, p Payments, ru Rules, u Users, c clock.Clock, publicBaseURL string) *Module {
	return &Module{rental: r, pay: p, rules: ru, users: u, clock: c, baseURL: publicBaseURL}
}

// seoul 은 "오늘"을 자르는 기준 시간대다 (한국 시간 0시).
var seoul = time.FixedZone("KST", 9*60*60)

// DayStart 는 now 가 속한 날의 한국 시간 0시다.
func DayStart(now time.Time) time.Time {
	k := now.In(seoul)
	return time.Date(k.Year(), k.Month(), k.Day(), 0, 0, 0, 0, seoul)
}

// names 는 한 요청 안에서 같은 학생을 여러 번 읽지 않게 한다.
type names struct {
	users Users
	ctx   context.Context
	cache map[string]user.Account
}

func (m *Module) names(ctx context.Context) *names {
	return &names{users: m.users, ctx: ctx, cache: map[string]user.Account{}}
}

func (n *names) get(id string) (user.Account, error) {
	if a, ok := n.cache[id]; ok {
		return a, nil
	}
	a, err := n.users.Get(n.ctx, id)
	if errors.Is(err, user.ErrNotFound) {
		a, err = user.Account{ID: id, Name: "(알 수 없음)"}, nil
	}
	if err != nil {
		return user.Account{}, err
	}
	n.cache[id] = a
	return a, nil
}

// DeviceCounts 는 기기 수다. 숨김은 운영 중이 아닌 기기다.
type DeviceCounts struct {
	Total     int `json:"total"`
	Available int `json:"available"`
	Reserved  int `json:"reserved"`
	InUse     int `json:"inUse"`
	Hidden    int `json:"hidden"`
}

// TodayCounts 는 오늘(한국 시간 0시부터) 숫자다.
type TodayCounts struct {
	Rentals        int   `json:"rentals"`
	PaidAmount     int64 `json:"paidAmount"`
	RefundedAmount int64 `json:"refundedAmount"`
}

// UnpaidCounts 는 아직 내지 않은 추가 요금이다.
type UnpaidCounts struct {
	Count  int   `json:"count"`
	Amount int64 `json:"amount"`
}

// ReviewCounts 는 확인 필요 건수다.
type ReviewCounts struct {
	Attempts int `json:"attempts"`
	Refunds  int `json:"refunds"`
}

// Dashboard 는 대시보드 숫자다 (F18).
type Dashboard struct {
	GeneratedAt time.Time    `json:"generatedAt"`
	Devices     DeviceCounts `json:"devices"`
	Today       TodayCounts  `json:"today"`
	Unpaid      UnpaidCounts `json:"unpaid"`
	NeedsReview ReviewCounts `json:"needsReview"`
	Overdue     int          `json:"overdue"`
}

// Dashboard 는 기기·대여·결제 현황을 모은다.
func (m *Module) Dashboard(ctx context.Context) (Dashboard, error) {
	now := m.clock.Now()
	day := DayStart(now)
	c, err := m.rental.Counts(ctx, day)
	if err != nil {
		return Dashboard{}, err
	}
	t, err := m.pay.Totals(ctx, day)
	if err != nil {
		return Dashboard{}, err
	}
	over, err := m.rental.Overdue(ctx)
	if err != nil {
		return Dashboard{}, err
	}
	return Dashboard{
		GeneratedAt: now,
		Devices:     DeviceCounts{c.Total, c.Available, c.Reserved, c.InUse, c.Hidden},
		Today:       TodayCounts{c.RentalsToday, t.PaidAmount, t.RefundedAmount},
		Unpaid:      UnpaidCounts{t.UnpaidCount, t.UnpaidAmount},
		NeedsReview: ReviewCounts{t.ReviewAttempts, t.ReviewRefunds},
		Overdue:     len(over),
	}, nil
}

// Device 는 관리 화면의 기기 한 대다.
type Device struct {
	ID        string        `json:"id"`
	Number    string        `json:"number"`
	Kind      string        `json:"kind"`
	OpsStatus string        `json:"opsStatus"`
	Lat       float64       `json:"lat"`
	Lng       float64       `json:"lng"`
	Rental    *DeviceRental `json:"rental"`
	Reports   []Report      `json:"reports"`
}

// DeviceRental 은 기기의 진행 중인 대여다.
type DeviceRental struct {
	ID        string     `json:"id"`
	Status    string     `json:"status"`
	UserName  string     `json:"userName"`
	StartedAt *time.Time `json:"startedAt"`
}

// Report 는 아직 복귀하지 않은 신고다.
type Report struct {
	Kind      string    `json:"kind"`
	Memo      string    `json:"memo"`
	CreatedAt time.Time `json:"createdAt"`
}

// Devices 는 모든 기기를 돌려준다.
func (m *Module) Devices(ctx context.Context) ([]Device, error) {
	list, err := m.rental.Devices(ctx)
	if err != nil {
		return nil, err
	}
	n := m.names(ctx)
	out := make([]Device, 0, len(list))
	for _, d := range list {
		v := Device{ID: d.ID, Number: d.Number, Kind: d.Kind, OpsStatus: d.OpsStatus, Lat: d.Lat, Lng: d.Lng, Reports: []Report{}}
		if d.Rental != nil {
			a, err := n.get(d.Rental.UserID)
			if err != nil {
				return nil, err
			}
			v.Rental = &DeviceRental{ID: d.Rental.ID, Status: d.Rental.Status, UserName: a.Name, StartedAt: d.Rental.StartedAt}
		}
		for _, r := range d.Reports {
			v.Reports = append(v.Reports, Report{Kind: r.Kind, Memo: r.Memo, CreatedAt: r.CreatedAt})
		}
		out = append(out, v)
	}
	return out, nil
}

// NewDevice 는 등록 결과다. QR 에는 qrUrl 을 넣는다 (3.7).
type NewDevice struct {
	ID     string `json:"id"`
	Number string `json:"number"`
	Kind   string `json:"kind"`
	QRURL  string `json:"qrUrl"`
}

// RegisterDevice 는 기기를 등록한다 (F15, F32).
func (m *Module) RegisterDevice(ctx context.Context, kind string, lat, lng float64) (NewDevice, error) {
	d, err := m.rental.RegisterDevice(ctx, kind, lat, lng)
	if err != nil {
		return NewDevice{}, err
	}
	return NewDevice{ID: d.ID, Number: d.Number, Kind: d.Kind, QRURL: m.baseURL + "/d/" + d.Number}, nil
}

// SetLocation 은 기기 위치를 정한다 (F32).
func (m *Module) SetLocation(ctx context.Context, deviceID string, lat, lng float64) error {
	return m.rental.SetLocation(ctx, deviceID, lat, lng)
}

// SetStatus 는 기기 운영 상태를 바꾼다 (F16).
func (m *Module) SetStatus(ctx context.Context, deviceID, status string) error {
	return m.rental.SetStatus(ctx, deviceID, status)
}

// Overdue 는 최대 이용 시간을 넘긴 이용 한 건이다 (F33).
type Overdue struct {
	ID            string    `json:"id"`
	DeviceID      string    `json:"deviceId"`
	DeviceNumber  string    `json:"deviceNumber"`
	Kind          string    `json:"kind"`
	UserName      string    `json:"userName"`
	SubjectID     string    `json:"subjectId"`
	StartedAt     time.Time `json:"startedAt"`
	Minutes       int       `json:"minutes"`
	MaxMinutes    int       `json:"maxMinutes"`
	ExpectedExtra int64     `json:"expectedExtra"`
}

// Overdue 는 최대 이용 시간을 넘긴 이용 목록이다.
func (m *Module) Overdue(ctx context.Context) ([]Overdue, error) {
	list, err := m.rental.Overdue(ctx)
	if err != nil {
		return nil, err
	}
	n := m.names(ctx)
	out := make([]Overdue, 0, len(list))
	for _, o := range list {
		a, err := n.get(o.UserID)
		if err != nil {
			return nil, err
		}
		out = append(out, Overdue{ID: o.ID, DeviceID: o.DeviceID, DeviceNumber: o.DeviceNumber, Kind: o.Kind,
			UserName: a.Name, SubjectID: a.SubjectID, StartedAt: o.StartedAt, Minutes: o.Minutes,
			MaxMinutes: o.MaxMinutes, ExpectedExtra: o.ExpectedExtra})
	}
	return out, nil
}

// ForceEnd 는 이용을 강제로 끝낸다. 추가 요금은 미납으로 남는다 (F33).
func (m *Module) ForceEnd(ctx context.Context, rentalID string, lat, lng float64) (rental.ReturnResult, error) {
	return m.rental.ForceEnd(ctx, rentalID, lat, lng)
}

// ReviewAttempt 는 확인 필요 결제 시도다.
type ReviewAttempt struct {
	ID          string     `json:"id"`
	OrderID     string     `json:"orderId"`
	Kind        string     `json:"kind"`
	Amount      int64      `json:"amount"`
	UserName    string     `json:"userName"`
	RequestedAt *time.Time `json:"requestedAt"`
}

// ReviewRefund 는 확인 필요 환불이다.
type ReviewRefund struct {
	ID        string    `json:"id"`
	OrderID   string    `json:"orderId"`
	Amount    int64     `json:"amount"`
	Reason    string    `json:"reason"`
	LastError string    `json:"lastError"`
	CreatedAt time.Time `json:"createdAt"`
	UserName  string    `json:"userName"`
}

// Review 는 관리자가 확인할 결제와 환불이다 (F19).
type Review struct {
	Attempts []ReviewAttempt `json:"attempts"`
	Refunds  []ReviewRefund  `json:"refunds"`
}

// NeedsReview 는 확인 필요 결제와 환불이다.
func (m *Module) NeedsReview(ctx context.Context) (Review, error) {
	l, err := m.pay.NeedsReview(ctx)
	if err != nil {
		return Review{}, err
	}
	n := m.names(ctx)
	out := Review{Attempts: make([]ReviewAttempt, 0, len(l.Attempts)), Refunds: make([]ReviewRefund, 0, len(l.Refunds))}
	for _, a := range l.Attempts {
		u, err := n.get(a.UserID)
		if err != nil {
			return Review{}, err
		}
		out.Attempts = append(out.Attempts, ReviewAttempt{ID: a.ID, OrderID: a.OrderID, Kind: a.Kind, Amount: a.Amount,
			UserName: u.Name, RequestedAt: a.RequestedAt})
	}
	for _, f := range l.Refunds {
		u, err := n.get(f.UserID)
		if err != nil {
			return Review{}, err
		}
		out.Refunds = append(out.Refunds, ReviewRefund{ID: f.ID, OrderID: f.OrderID, Amount: f.Amount, Reason: f.Reason,
			LastError: f.LastError, CreatedAt: f.CreatedAt, UserName: u.Name})
	}
	return out, nil
}

// ResolveAttempt 는 관리자가 토스 관리 화면에서 확인한 결제 결과를 반영한다.
func (m *Module) ResolveAttempt(ctx context.Context, attemptID string, approved bool) error {
	return m.pay.ResolveAttempt(ctx, attemptID, approved)
}

// ResolveRefund 는 확인 필요 환불을 처리한다.
func (m *Module) ResolveRefund(ctx context.Context, refundID string, done bool) error {
	return m.pay.ResolveRefund(ctx, refundID, done)
}

// RulesView 는 현재 운영 규칙과 반영 상태다 (F35).
type RulesView struct {
	Version     int                  `json:"version"`
	AppliedAt   time.Time            `json:"appliedAt"`
	LastError   string               `json:"lastError"`
	LastErrorAt *time.Time           `json:"lastErrorAt"`
	Time        rules.Time           `json:"time"`
	License     rules.License        `json:"license"`
	Fees        map[string]rules.Fee `json:"fees"`
	Privacy     rules.Privacy        `json:"privacy"`
}

// Rules 는 현재 운영 규칙을 돌려준다.
func (m *Module) Rules() RulesView {
	r, s := m.rules.Get(), m.rules.Status()
	v := RulesView{Version: s.Version, AppliedAt: s.AppliedAt, LastError: s.LastError,
		Time: r.Time, License: r.License, Fees: r.Fees, Privacy: r.Privacy}
	if s.LastError != "" {
		at := s.LastErrorAt
		v.LastErrorAt = &at
	}
	return v
}

// AffectedStudent 는 사고 시간대에 대여가 진행 중이던 학생이다 (F20).
type AffectedStudent struct {
	UserID    string           `json:"userId"`
	SubjectID string           `json:"subjectId"`
	Name      string           `json:"name"`
	Rentals   []AffectedRental `json:"rentals"`
}

// AffectedRental 은 그 학생의 대여 한 건이다.
type AffectedRental struct {
	ID           string     `json:"id"`
	DeviceNumber string     `json:"deviceNumber"`
	Status       string     `json:"status"`
	CreatedAt    time.Time  `json:"createdAt"`
	EndedAt      *time.Time `json:"endedAt"`
}

// ErrBadRange 는 시간대가 올바르지 않은 경우다.
var ErrBadRange = errors.New("시간대가 올바르지 않음")

// Affected 는 [from, to) 시간대에 대여가 진행 중이던 학생을 학생별로 묶어 돌려준다.
func (m *Module) Affected(ctx context.Context, from, to time.Time) ([]AffectedStudent, error) {
	if !from.Before(to) {
		return nil, ErrBadRange
	}
	list, err := m.rental.Affected(ctx, from, to)
	if err != nil {
		return nil, err
	}
	n := m.names(ctx)
	out := []AffectedStudent{}
	index := map[string]int{}
	for _, a := range list {
		i, ok := index[a.UserID]
		if !ok {
			u, err := n.get(a.UserID)
			if err != nil {
				return nil, err
			}
			i = len(out)
			index[a.UserID] = i
			out = append(out, AffectedStudent{UserID: a.UserID, SubjectID: u.SubjectID, Name: u.Name, Rentals: []AffectedRental{}})
		}
		out[i].Rentals = append(out[i].Rentals, AffectedRental{ID: a.ID, DeviceNumber: a.DeviceNumber, Status: a.Status,
			CreatedAt: a.CreatedAt, EndedAt: a.EndedAt})
	}
	return out, nil
}
