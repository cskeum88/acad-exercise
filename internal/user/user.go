// Package user 는 이용자 모듈이다. 계정과 (③ 단계부터) 위치 동의·면허 확인 기록을 맡는다.
// TODO(③): user.Eligibility (위치 동의·면허 확인) 와 POST /api/me/consents.
package user

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"

	"campusmobility/internal/port/auth"
	"campusmobility/internal/port/clock"
	"campusmobility/internal/port/store"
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

// Module 은 이용자 모듈이다.
type Module struct {
	db    store.DB
	clock clock.Clock
}

// New 는 이용자 모듈을 만든다.
func New(db store.DB, c clock.Clock) *Module { return &Module{db: db, clock: c} }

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
