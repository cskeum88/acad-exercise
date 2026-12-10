// Package authmw 는 인증 미들웨어다. 로그인 흐름(/auth/login, /auth/callback)과 세션 쿠키를 맡는다.
// 세션 쿠키는 서버 비밀값으로 서명한다. DB 를 읽지 않으므로 /api/nearby 폴링에 부담이 없다 (원칙 4).
package authmw

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"campusmobility/internal/port/auth"
	"campusmobility/internal/port/clock"
)

const (
	sessionCookie = "cm_session"
	stateCookie   = "cm_state"
)

// Session 은 로그인한 사람이다.
type Session struct {
	UserID string    `json:"u"`
	Role   auth.Role `json:"r"`
	Expiry int64     `json:"e"`
}

// Manager 는 세션 쿠키를 발급하고 확인한다.
type Manager struct {
	secret []byte
	clock  clock.Clock
	ttl    time.Duration
	secure bool
}

// NewManager 는 세션 관리자를 만든다. secure 는 쿠키의 Secure 속성이다(운영은 항상 true).
func NewManager(secret []byte, c clock.Clock, ttl time.Duration, secure bool) *Manager {
	return &Manager{secret: secret, clock: c, ttl: ttl, secure: secure}
}

func (m *Manager) sign(payload string) string {
	mac := hmac.New(sha256.New, m.secret)
	mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// Encode 는 세션을 서명된 문자열로 만든다.
func (m *Manager) Encode(s Session) string {
	s.Expiry = m.clock.Now().Add(m.ttl).Unix()
	b, _ := json.Marshal(s)
	payload := base64.RawURLEncoding.EncodeToString(b)
	return payload + "." + m.sign(payload)
}

// Decode 는 서명과 만료를 확인한다.
func (m *Manager) Decode(v string) (Session, bool) {
	payload, sig, ok := strings.Cut(v, ".")
	if !ok || !hmac.Equal([]byte(sig), []byte(m.sign(payload))) {
		return Session{}, false
	}
	b, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return Session{}, false
	}
	var s Session
	if json.Unmarshal(b, &s) != nil || s.UserID == "" || m.clock.Now().Unix() >= s.Expiry {
		return Session{}, false
	}
	return s, true
}

// Issue 는 세션 쿠키를 심는다.
func (m *Manager) Issue(w http.ResponseWriter, s Session) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: m.Encode(s), Path: "/",
		MaxAge: int(m.ttl.Seconds()), HttpOnly: true, Secure: m.secure, SameSite: http.SameSiteLaxMode})
}

type ctxKey struct{}

// Clear 는 세션 쿠키를 지운다 (로그아웃).
// 세션은 서명된 쿠키라 서버에 지울 것이 없다. 쿠키를 들고 간 사람은 만료(12시간)까지 쓸 수 있으므로,
// 관리자 권한은 감사 경계가 요청마다 DB 에서 다시 확인한다.
func (m *Manager) Clear(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: m.secure, SameSite: http.SameSiteLaxMode})
}

// FromContext 는 RequireUser 를 지난 요청의 세션을 꺼낸다.
func FromContext(ctx context.Context) (Session, bool) {
	s, ok := ctx.Value(ctxKey{}).(Session)
	return s, ok
}

// Lookup 은 요청의 세션 쿠키를 확인한다. 없거나 틀리거나 만료됐으면 false 다.
func (m *Manager) Lookup(r *http.Request) (Session, bool) {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return Session{}, false
	}
	return m.Decode(c.Value)
}

// WithSession 은 확인한 세션을 요청 문맥에 넣는다. FromContext 로 꺼낸다.
func WithSession(ctx context.Context, s Session) context.Context {
	return context.WithValue(ctx, ctxKey{}, s)
}

// Unauthenticated 는 401 UNAUTHENTICATED 를 보낸다. 화면은 이것을 보고 로그인 버튼을 보여 준다.
func Unauthenticated(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = w.Write([]byte(`{"code":"UNAUTHENTICATED","message":"로그인이 필요해요"}`))
}

// RequireUser 는 로그인하지 않은 요청을 401 로 막는다.
func (m *Manager) RequireUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s, ok := m.Lookup(r)
		if !ok {
			Unauthenticated(w)
			return
		}
		next.ServeHTTP(w, r.WithContext(WithSession(r.Context(), s)))
	})
}
