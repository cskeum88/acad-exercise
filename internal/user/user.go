// Package user 는 이용자 모듈이다. 계정과 위치 동의·면허 확인 기록을 맡는다 (F02, F29).
package user

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"

	"campusmobility/internal/port/auth"
	"campusmobility/internal/port/clock"
	"campusmobility/internal/port/store"
	"campusmobility/internal/rules"
)

// Account 는 로그인한 사람의 계정이다.
type Account struct {
	ID        string
	SubjectID string
	Name      string
	Role      auth.Role
}

// ErrNotFound 는 계정이 없다는 뜻이다.
var ErrNotFound = errors.New("계정 없음")

// DeviceKind 는 기기 종류다. 예: kickboard, ebike.
type DeviceKind string

// Consents 는 예약 자격 중 이용자 모듈이 답하는 부분이다.
type Consents struct {
	Location bool // 위치정보 이용에 동의했다 (F02)
	License  bool // 이 종류에 면허 확인이 필요 없거나, 면허 보유와 안전수칙을 확인했다 (F29)
}

// Eligibility 는 대여가 예약 전에 부른다 (implementation-plan.md 3.3).
type Eligibility interface {
	Check(ctx context.Context, userID string, kind DeviceKind) (Consents, error)
}

// Module 은 이용자 모듈이다.
type Module struct {
	db    store.DB
	clock clock.Clock
	rules rules.Current
}

var _ Eligibility = (*Module)(nil)

// New 는 이용자 모듈을 만든다. 면허 확인이 필요한 종류는 운영 규칙에서 읽는다.
func New(db store.DB, c clock.Clock, r rules.Current) *Module {
	return &Module{db: db, clock: c, rules: r}
}

// RecordConsents 는 위치정보 이용 동의와 면허 확인을 기록한다. 이미 있으면 처음 시각을 그대로 둔다.
// false 는 "이번에 기록하지 않음"이다. 동의 철회는 Phase 1 범위 밖이다.
func (m *Module) RecordConsents(ctx context.Context, userID string, location, license bool) error {
	if !location && !license {
		return errors.New("기록할 동의가 없습니다")
	}
	n, err := m.db.Exec(ctx, `UPDATE users SET
			location_consent_at  = CASE WHEN $2 THEN COALESCE(location_consent_at, $4) ELSE location_consent_at END,
			license_confirmed_at = CASE WHEN $3 THEN COALESCE(license_confirmed_at, $4) ELSE license_confirmed_at END
		WHERE id = $1`, userID, location, license, m.clock.Now())
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// Check 는 위치 동의와, 이 종류에 필요한 면허 확인을 했는지 알려 준다.
func (m *Module) Check(ctx context.Context, userID string, kind DeviceKind) (Consents, error) {
	var location, license bool
	found, err := store.One(ctx, m.db, `SELECT location_consent_at IS NOT NULL, license_confirmed_at IS NOT NULL
		FROM users WHERE id = $1`, []any{userID}, &location, &license)
	if err != nil {
		return Consents{}, err
	}
	if !found {
		return Consents{}, ErrNotFound
	}
	needLicense := false
	for _, k := range m.rules.Get().License.RequiredKinds {
		if k == string(kind) {
			needLicense = true
		}
	}
	return Consents{Location: location, License: license || !needLicense}, nil
}

// EnsureAccount 는 로그인한 사람의 계정을 돌려준다. 첫 로그인이면 만든다.
// 이름과 역할은 로그인할 때마다 SSO 값으로 맞춘다.
func (m *Module) EnsureAccount(ctx context.Context, id auth.Identity) (Account, error) {
	if id.SubjectID == "" || (id.Role != auth.RoleStudent && id.Role != auth.RoleAdmin) {
		return Account{}, errors.New("신원 정보가 올바르지 않습니다")
	}
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return Account{}, err
	}
	a := Account{SubjectID: id.SubjectID, Name: id.Name, Role: id.Role}
	var role string
	_, err := store.One(ctx, m.db, `
		INSERT INTO users (id, subject_id, name, role, created_at) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (subject_id) DO UPDATE SET name = EXCLUDED.name, role = EXCLUDED.role
		RETURNING id, role`,
		[]any{"usr_" + hex.EncodeToString(b), id.SubjectID, id.Name, string(id.Role), m.clock.Now()},
		&a.ID, &role)
	return a, err
}

// Get 은 계정을 읽는다.
func (m *Module) Get(ctx context.Context, userID string) (Account, error) {
	var a Account
	var role string
	found, err := store.One(ctx, m.db, `SELECT id, subject_id, name, role FROM users WHERE id = $1`,
		[]any{userID}, &a.ID, &a.SubjectID, &a.Name, &role)
	if err != nil {
		return Account{}, err
	}
	if !found {
		return Account{}, ErrNotFound
	}
	a.Role = auth.Role(role)
	return a, nil
}
