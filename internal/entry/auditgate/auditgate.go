// Package auditgate 는 감사 경계다. 관리자 API 요청은 모두 여기를 지나며, 처리 전에 접근 기록을 남긴다
// (architecture.md C8, 원칙 7, 의존 규칙 5). 관리 모듈(internal/admin)로 가는 유일한 길이다.
//
// 기록을 남기지 못하면 요청을 처리하지 않는다(기록 누락 0건, AD-S003).
// 로그인하지 않았거나 관리자가 아닌 요청도 거부 전에 기록한다 (R005 관리자 계정 도용 추적).
package auditgate

import (
	"log/slog"
	"net/http"
	"strings"

	"campusmobility/internal/audit"
	"campusmobility/internal/entry/authmw"
	"campusmobility/internal/port/auth"
	"campusmobility/internal/port/store"
)

// Gate 는 감사 경계다.
type Gate struct {
	Sessions *authmw.Manager
	Audit    audit.Recorder
	DB       store.DB
}

// Wrap 은 관리자 요청을 기록한 뒤, 관리자일 때만 next 로 넘긴다.
func (g *Gate) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s, loggedIn := g.Sessions.Lookup(r)
		allowed := loggedIn && s.Role == auth.RoleAdmin
		err := g.Audit.Record(r.Context(), g.DB, audit.Entry{
			ActorID: s.UserID, ActorRole: string(s.Role), Action: audit.ActionAdminRequest,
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
