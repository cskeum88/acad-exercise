package user_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	fakeclock "campusmobility/internal/adapter/fake/clock"
	"campusmobility/internal/adapter/postgres/pgtest"
	"campusmobility/internal/port/auth"
	"campusmobility/internal/port/store"
	"campusmobility/internal/rules"
	"campusmobility/internal/user"
)

func TestEnsureAccountCreatesOnceAndUpdatesName(t *testing.T) {
	ctx := context.Background()
	m := user.New(pgtest.New(t), fakeclock.New(time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC)), testRules(t))

	a1, err := m.EnsureAccount(ctx, auth.Identity{SubjectID: "20260001", Name: "학생 A", Role: auth.RoleStudent})
	if err != nil {
		t.Fatal(err)
	}
	a2, err := m.EnsureAccount(ctx, auth.Identity{SubjectID: "20260001", Name: "학생 A2", Role: auth.RoleStudent})
	if err != nil {
		t.Fatal(err)
	}
	if a1.ID == "" || a1.ID != a2.ID {
		t.Fatalf("같은 학번은 같은 계정이어야 함: %q, %q", a1.ID, a2.ID)
	}
	got, err := m.Get(ctx, a1.ID)
	if err != nil || got.Name != "학생 A2" || got.Role != auth.RoleStudent {
		t.Fatalf("Get = %+v, %v", got, err)
	}
	if _, err := m.Get(ctx, "usr_none"); !errors.Is(err, user.ErrNotFound) {
		t.Fatalf("없는 계정: %v", err)
	}
	if _, err := m.EnsureAccount(ctx, auth.Identity{SubjectID: "x", Role: "guest"}); err == nil {
		t.Fatal("모르는 역할은 거부해야 함")
	}
}

func testRules(t *testing.T) *rules.Module {
	t.Helper()
	content, err := os.ReadFile("../../rules/rules.toml")
	if err != nil {
		t.Fatal(err)
	}
	m, err := rules.FromContent(content)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// 위치 동의(F02)와 면허 확인(F29)은 따로 기록되고, 처음 시각을 유지한다.
func TestConsentsAndEligibility(t *testing.T) {
	ctx := context.Background()
	clk := fakeclock.New(time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC))
	db := pgtest.New(t)
	m := user.New(db, clk, testRules(t))
	a, err := m.EnsureAccount(ctx, auth.Identity{SubjectID: "20260001", Name: "학생 A", Role: auth.RoleStudent})
	if err != nil {
		t.Fatal(err)
	}
	check := func(kind string) user.Consents {
		t.Helper()
		c, err := m.Check(ctx, a.ID, user.DeviceKind(kind))
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	if c := check("kickboard"); c.Location || c.License {
		t.Fatalf("첫 로그인은 아무 동의도 없어야 함: %+v", c)
	}
	if c := check("ebike"); c.Location || !c.License {
		t.Fatalf("전기자전거는 면허 확인이 필요 없음: %+v", c)
	}

	if err := m.RecordConsents(ctx, a.ID, true, false); err != nil {
		t.Fatal(err)
	}
	if c := check("kickboard"); !c.Location || c.License {
		t.Fatalf("위치 동의만 기록돼야 함: %+v", c)
	}
	var first time.Time
	if _, err := store.One(ctx, db, `SELECT location_consent_at FROM users WHERE id = $1`, []any{a.ID}, &first); err != nil {
		t.Fatal(err)
	}

	clk.Advance(time.Hour)
	if err := m.RecordConsents(ctx, a.ID, true, true); err != nil {
		t.Fatal(err)
	}
	if c := check("kickboard"); !c.Location || !c.License {
		t.Fatalf("둘 다 기록돼야 함: %+v", c)
	}
	var again time.Time
	if _, err := store.One(ctx, db, `SELECT location_consent_at FROM users WHERE id = $1`, []any{a.ID}, &again); err != nil {
		t.Fatal(err)
	}
	if !again.Equal(first) {
		t.Fatalf("다시 동의해도 처음 시각을 유지해야 함: %v → %v", first, again)
	}

	if err := m.RecordConsents(ctx, a.ID, false, false); err == nil {
		t.Fatal("기록할 동의가 없으면 거부해야 함")
	}
	if err := m.RecordConsents(ctx, "usr_none", true, false); !errors.Is(err, user.ErrNotFound) {
		t.Fatalf("없는 계정: %v", err)
	}
	if _, err := m.Check(ctx, "usr_none", "kickboard"); !errors.Is(err, user.ErrNotFound) {
		t.Fatalf("없는 계정: %v", err)
	}
}
