package auditgate_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	fakeclock "campusmobility/internal/adapter/fake/clock"
	"campusmobility/internal/audit"
	"campusmobility/internal/entry/auditgate"
	"campusmobility/internal/entry/authmw"
	"campusmobility/internal/port/auth"
	"campusmobility/internal/port/store"
	"campusmobility/internal/user"
)

// accounts 는 DB 의 계정 역할 대신 쓰는 표다.
type accounts map[string]auth.Role

func (a accounts) Get(_ context.Context, id string) (user.Account, error) {
	r, ok := a[id]
	if !ok {
		return user.Account{}, user.ErrNotFound
	}
	return user.Account{ID: id, Role: r}, nil
}

type downAccounts struct{}

func (downAccounts) Get(context.Context, string) (user.Account, error) {
	return user.Account{}, errors.New("DB 끊김")
}

type brokenRecorder struct{}

func (brokenRecorder) Record(context.Context, store.Tx, audit.Entry) error {
	return errors.New("DB 끊김")
}

// 기록을 남기지 못하면 관리자라도 요청을 처리하지 않는다 (기록 누락 0건).
func TestGateRefusesWhenAuditFails(t *testing.T) {
	clk := fakeclock.New(time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC))
	sessions := authmw.NewManager([]byte(strings.Repeat("s", 32)), clk, time.Hour, false)
	called := false
	g := &auditgate.Gate{Sessions: sessions, Audit: brokenRecorder{}, Users: accounts{"usr_admin": auth.RoleAdmin}}
	h := g.Wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))

	req := httptest.NewRequest("GET", "/api/admin/dashboard", nil)
	req.AddCookie(&http.Cookie{Name: "cm_session", Value: sessions.Encode(authmw.Session{UserID: "usr_admin", Role: auth.RoleAdmin, Expiry: clk.Now().Add(time.Hour).Unix()})})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if called || rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "AUDIT_UNAVAILABLE") {
		t.Fatalf("기록 실패인데 처리됨: called=%v %d %s", called, rec.Code, rec.Body.String())
	}
}

// 역할을 확인할 수 없으면(계정 DB 끊김) 관리자 요청을 처리하지 않는다.
func TestGateRefusesWhenRoleUnknown(t *testing.T) {
	clk := fakeclock.New(time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC))
	sessions := authmw.NewManager([]byte(strings.Repeat("s", 32)), clk, time.Hour, false)
	called := false
	g := &auditgate.Gate{Sessions: sessions, Audit: brokenRecorder{}, Users: downAccounts{}}
	h := g.Wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	req := httptest.NewRequest("GET", "/api/admin/dashboard", nil)
	req.AddCookie(&http.Cookie{Name: "cm_session", Value: sessions.Encode(authmw.Session{UserID: "usr_admin", Role: auth.RoleAdmin, Expiry: clk.Now().Add(time.Hour).Unix()})})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if called || rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("역할을 모르는데 처리됨: called=%v %d %s", called, rec.Code, rec.Body.String())
	}
}
