// Package auditgate 는 감사 경계다. 관리자 API 요청은 모두 여기를 지나며, 처리 전에 접근 기록을 남긴다
// (architecture.md C8, 원칙 7, 의존 규칙 5). 관리 모듈(internal/admin)로 가는 유일한 길이다.
//
// 기록을 남기지 못하면 요청을 처리하지 않는다(기록 누락 0건, AD-S003).
// 로그인하지 않았거나 관리자가 아닌 요청도 거부 전에 기록한다 (R005 관리자 계정 도용 추적).
// 관리자 여부는 쿠키가 아니라 요청마다 DB 의 계정 역할로 판정한다. 권한을 뺏으면 다음 요청부터 막힌다.
package auditgate

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"campusmobility/internal/audit"
	"campusmobility/internal/entry/authmw"
	"campusmobility/internal/port/auth"
	"campusmobility/internal/port/store"
	"campusmobility/internal/user"
)

// Accounts 는 요청한 사람의 현재 역할을 읽는 데 쓴다.
type Accounts interface {
	Get(ctx context.Context, userID string) (user.Account, error)
}

// Gate 는 감사 경계다.
type Gate struct {
	Sessions *authmw.Manager
	Audit    audit.Recorder
	DB       store.DB
	Users    Accounts
}

// currentRole 은 DB 에 저장된 지금 역할이다. 계정이 없으면 빈 역할이다.
func (g *Gate) currentRole(ctx context.Context, userID string) (auth.Role, error) {
	a, err := g.Users.Get(ctx, userID)
	if errors.Is(err, user.ErrNotFound) {
		return "", nil
	}
	return a.Role, err
}

// Wrap 은 관리자 요청을 기록한 뒤, 관리자일 때만 next 로 넘긴다.
func (g *Gate) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s, loggedIn := g.Sessions.Lookup(r)
		var role auth.Role
		if loggedIn {
			var err error
			if role, err = g.currentRole(r.Context(), s.UserID); err != nil {
				slog.Error("관리자 역할 확인 실패", "path", r.URL.Path, "err", err)
				writeErr(w, http.StatusServiceUnavailable, "UNAVAILABLE", "잠시 후 다시 시도해 주세요")
				return
			}
			s.Role = role
		}
		allowed := loggedIn && role == auth.RoleAdmin
		err := g.Audit.Record(r.Context(), g.DB, audit.Entry{
			ActorID: s.UserID, ActorRole: string(role), Action: audit.ActionAdminRequest,
			Target: r.Method + " " + r.URL.Path, IP: clientIP(r),
			Detail: map[string]any{"query": r.URL.RawQuery, "allowed": allowed},
		})
		if err != nil {
			slog.Error("관리자 요청 기록 실패", "path", r.URL.Path, "err", err)
			writeErr(w, http.StatusServiceUnavailable, "AUDIT_UNAVAILABLE", "접근 기록을 남길 수 없어 요청을 처리하지 않았어요")
			return
		}
		switch {
		case !loggedIn:
			authmw.Unauthenticated(w)
		case !allowed:
			writeErr(w, http.StatusForbidden, "FORBIDDEN", "관리자만 쓸 수 있어요")
		default:
			next.ServeHTTP(w, r.WithContext(authmw.WithSession(r.Context(), s)))
		}
	})
}

func writeErr(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(`{"code":"` + code + `","message":"` + message + `"}`))
}

// clientIP 는 접속지다. 앱은 Caddy 뒤에서만 받으므로 Caddy 가 붙인 X-Forwarded-For 의 마지막 값을 쓴다.
func clientIP(r *http.Request) string {
	if v := r.Header.Get("X-Forwarded-For"); v != "" {
		parts := strings.Split(v, ",")
		return strings.TrimSpace(parts[len(parts)-1])
	}
	host := r.RemoteAddr
	if i := strings.LastIndex(host, ":"); i > 0 {
		host = host[:i]
	}
	return host
}
