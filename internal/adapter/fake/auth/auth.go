// Package auth 는 인증 포트의 대역이다. 테스트 계정을 골라 로그인한다.
// 개발·시연 모드에서만 쓰고, 실서비스 모드에서는 서버가 시작하지 않는다 (원칙 16).
package auth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/url"
	"sync"

	portauth "campusmobility/internal/port/auth"
)

// Account 는 시연용 테스트 계정이다.
type Account struct {
	Key       string
	SubjectID string
	Name      string
	Role      portauth.Role
}

// DemoAccounts 는 시연용 테스트 계정 목록이다 (AD-CON011: 실제 학생 정보는 쓰지 않는다).
var DemoAccounts = []Account{
	{Key: "student-a", SubjectID: "20260001", Name: "학생 A", Role: portauth.RoleStudent},
	{Key: "student-b", SubjectID: "20260002", Name: "학생 B", Role: portauth.RoleStudent},
	// C, D 는 시연 리허설과 QR 시험이 다른 시나리오와 섞이지 않게 따로 쓰는 계정이다.
	{Key: "student-c", SubjectID: "20260003", Name: "학생 C", Role: portauth.RoleStudent},
	{Key: "student-d", SubjectID: "20260004", Name: "학생 D", Role: portauth.RoleStudent},
	{Key: "admin", SubjectID: "A0001", Name: "관리자", Role: portauth.RoleAdmin},
}

// ErrInvalidCode 는 없는 코드이거나 이미 쓴 코드다.
var ErrInvalidCode = errors.New("유효하지 않은 로그인 코드")

// Provider 는 portauth.Provider 를 구현한다.
// 시연용 로그인 화면이 비밀번호를 확인한 뒤 Issue 로 일회용 코드를 받고, 콜백이 Exchange 로 코드를 쓴다.
type Provider struct {
	mu    sync.Mutex
	codes map[string]Account
}

var _ portauth.Provider = (*Provider)(nil)

// New 는 대역을 만든다.
func New() *Provider { return &Provider{codes: map[string]Account{}} }

// LoginURL 은 시연용 로그인 화면 주소다.
func (p *Provider) LoginURL(state string) string {
	return "/demo/login?state=" + url.QueryEscape(state)
}

// Accounts 는 고를 수 있는 계정 목록이다.
func (p *Provider) Accounts() []Account { return DemoAccounts }

// Issue 는 계정에 일회용 로그인 코드를 발급한다.
func (p *Provider) Issue(key string) (string, error) {
	for _, a := range DemoAccounts {
		if a.Key == key {
			b := make([]byte, 16)
			if _, err := rand.Read(b); err != nil {
				return "", err
			}
			code := hex.EncodeToString(b)
			p.mu.Lock()
			p.codes[code] = a
			p.mu.Unlock()
			return code, nil
		}
	}
	return "", errors.New("없는 테스트 계정")
}

// Exchange 는 일회용 코드를 신원으로 바꾼다. 같은 코드는 두 번 쓸 수 없다.
func (p *Provider) Exchange(ctx context.Context, callback url.Values) (portauth.Identity, error) {
	code := callback.Get("code")
	p.mu.Lock()
	a, ok := p.codes[code]
	delete(p.codes, code)
	p.mu.Unlock()
	if !ok {
		return portauth.Identity{}, ErrInvalidCode
	}
	return portauth.Identity{SubjectID: a.SubjectID, Name: a.Name, Role: a.Role}, nil
}
