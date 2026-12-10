package authmw_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	fakeclock "campusmobility/internal/adapter/fake/clock"
	"campusmobility/internal/entry/authmw"
	"campusmobility/internal/port/auth"
)

func TestSessionSignatureAndExpiry(t *testing.T) {
	clk := fakeclock.New(time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC))
	m := authmw.NewManager([]byte(strings.Repeat("k", 32)), clk, time.Hour, true)
	v := m.Encode(authmw.Session{UserID: "usr_a", Role: auth.RoleStudent})
	if s, ok := m.Decode(v); !ok || s.UserID != "usr_a" || s.Role != auth.RoleStudent {
		t.Fatalf("Decode = %+v, %v", s, ok)
	}
	other := authmw.NewManager([]byte(strings.Repeat("x", 32)), clk, time.Hour, true)
	for name, bad := range map[string]string{
		"다른 비밀값": other.Encode(authmw.Session{UserID: "usr_a"}),
		"내용 변조":  "eyJ1IjoidXNyX2IiLCJyIjoiYWRtaW4iLCJlIjo5OTk5OTk5OTk5fQ." + strings.SplitN(v, ".", 2)[1],
		"형식 오류":  "garbage",
		"빈 값":    "",
	} {
		if _, ok := m.Decode(bad); ok {
			t.Errorf("%s: 받아들이면 안 됨", name)
		}
	}
	clk.Advance(time.Hour)
	if _, ok := m.Decode(v); ok {
		t.Fatal("만료된 세션을 받아들임")
	}
}

func TestRequireUser(t *testing.T) {
	clk := fakeclock.New(time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC))
	m := authmw.NewManager([]byte(strings.Repeat("k", 32)), clk, time.Hour, true)
	h := m.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s, _ := authmw.FromContext(r.Context())
		_, _ = w.Write([]byte(s.UserID))
	}))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/nearby", nil))
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), `"code":"UNAUTHENTICATED"`) {
		t.Fatalf("로그인 없이: %d %s", rec.Code, rec.Body)
	}

	issue := httptest.NewRecorder()
	m.Issue(issue, authmw.Session{UserID: "usr_a", Role: auth.RoleStudent})
	c := issue.Result().Cookies()[0]
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode {
		t.Fatalf("세션 쿠키 속성 (3.5): %+v", c)
	}
	req := httptest.NewRequest("GET", "/api/nearby", nil)
	req.AddCookie(c)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "usr_a" {
		t.Fatalf("로그인 후: %d %s", rec.Code, rec.Body)
	}
}
