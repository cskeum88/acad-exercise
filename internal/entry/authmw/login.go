package authmw

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"log/slog"
	"net/http"

	"campusmobility/internal/port/auth"
	"campusmobility/internal/user"
)

// Login 은 로그인 시작과 콜백을 처리한다. 인증 포트 뒤의 어댑터(SSO 또는 대역)를 가리지 않는다.
type Login struct {
	Provider auth.Provider
	Users    *user.Module
	Sessions *Manager
}

// Register 는 /auth/login 과 /auth/callback 을 등록한다.
func (l *Login) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /auth/login", l.start)
	mux.HandleFunc("GET /auth/callback", l.callback)
}

func (l *Login) start(w http.ResponseWriter, r *http.Request) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		http.Error(w, "잠시 후 다시 시도해 주세요", http.StatusInternalServerError)
		return
	}
	state := hex.EncodeToString(b)
	http.SetCookie(w, &http.Cookie{Name: stateCookie, Value: state, Path: "/auth", MaxAge: 600,
		HttpOnly: true, Secure: l.Sessions.secure, SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, l.Provider.LoginURL(state), http.StatusFound)
}

func (l *Login) callback(w http.ResponseWriter, r *http.Request) {
	c, err := r.Cookie(stateCookie)
	state := r.URL.Query().Get("state")
	if err != nil || state == "" || subtle.ConstantTimeCompare([]byte(c.Value), []byte(state)) != 1 {
		http.Error(w, "로그인 요청이 만료됐어요. 처음부터 다시 로그인해 주세요.", http.StatusBadRequest)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: stateCookie, Value: "", Path: "/auth", MaxAge: -1})
	id, err := l.Provider.Exchange(r.Context(), r.URL.Query())
	if err != nil {
		slog.Warn("로그인 실패", "err", err)
		http.Error(w, "로그인에 실패했어요. 다시 시도해 주세요.", http.StatusUnauthorized)
		return
	}
	acct, err := l.Users.EnsureAccount(r.Context(), id)
	if err != nil {
		slog.Error("계정 생성 실패", "err", err)
		http.Error(w, "잠시 후 다시 시도해 주세요", http.StatusInternalServerError)
		return
	}
	l.Sessions.Issue(w, Session{UserID: acct.ID, Role: acct.Role})
	http.Redirect(w, r, "/", http.StatusFound)
}
