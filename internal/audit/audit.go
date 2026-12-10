// Package audit 은 감사 모듈이다. 개인정보·위치정보 접근 기록(access_logs)을 추가 전용으로 남긴다
// (architecture.md C8, 원칙 7, AD-S003).
//
// 기록이 들어오는 곳은 두 곳뿐이다: 관리자 요청 경계(internal/entry/auditgate)와 대여 모듈의 반납 위치 수신.
// 공통 모듈이라 다른 도메인 그룹에 의존하지 않는다 (의존 규칙 6).
package audit

import (
	"context"
	"encoding/json"
	"errors"

	"campusmobility/internal/port/clock"
	"campusmobility/internal/port/store"
)

// 기록 종류.
const (
	ActionAdminRequest     = "admin.request"     // 관리자 요청 (감사 경계)
	ActionLocationReceived = "location.received" // 학생의 반납 위치 수신 (개인위치정보 이용 사실, F22)
)

// Entry 는 접근 기록 1건이다.
type Entry struct {
	ActorID   string
	ActorRole string
	Action    string
	Target    string
	IP        string
	Detail    map[string]any
}

// Recorder 는 기록을 남기는 약속이다. 부르는 쪽의 트랜잭션 안에서 쓸 수 있다.
type Recorder interface {
	Record(ctx context.Context, q store.Tx, e Entry) error
}

// Module 은 감사 모듈이다.
type Module struct {
	clock clock.Clock
}

var _ Recorder = (*Module)(nil)

// New 는 감사 모듈을 만든다.
func New(c clock.Clock) *Module { return &Module{clock: c} }

// Record 는 기록 1건을 추가한다. 실패하면 부르는 쪽이 하던 일을 멈춰야 한다(기록 없는 접근 0건).
func (m *Module) Record(ctx context.Context, q store.Tx, e Entry) error {
	if e.Action == "" || e.Target == "" {
		return errors.New("감사 기록에는 종류와 대상이 필요합니다")
	}
	detail := []byte("{}")
	if len(e.Detail) > 0 {
		b, err := json.Marshal(e.Detail)
		if err != nil {
			return err
		}
		detail = b
	}
	_, err := q.Exec(ctx, `INSERT INTO access_logs (at, actor_id, actor_role, action, target, ip, detail)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		m.clock.Now(), e.ActorID, e.ActorRole, e.Action, e.Target, e.IP, detail)
	return err
}
