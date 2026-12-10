// Package auth 는 인증 포트다. 실제는 학교 SSO, 대역은 테스트 계정 선택 화면이다
// (implementation-plan.md 3.2).
package auth

import (
	"context"
	"net/url"
)

// Role 은 "student" 또는 "admin" 이다.
type Role string

const (
	RoleStudent Role = "student"
	RoleAdmin   Role = "admin"
)

// Identity 는 로그인 결과다.
type Identity struct {
	SubjectID string // 학번 또는 교직원 번호
	Name      string
	Role      Role
}

// Provider 는 로그인 주소를 만들고, 로그인 콜백에서 신원을 받아 온다.
type Provider interface {
	LoginURL(state string) string
	Exchange(ctx context.Context, callback url.Values) (Identity, error)
}
