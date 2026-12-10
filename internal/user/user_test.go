package user_test

import (
	"context"
	"errors"
	"testing"
	"time"

	fakeclock "campusmobility/internal/adapter/fake/clock"
	"campusmobility/internal/adapter/postgres/pgtest"
	"campusmobility/internal/port/auth"
	"campusmobility/internal/user"
)

func TestEnsureAccountCreatesOnceAndUpdatesName(t *testing.T) {
	ctx := context.Background()
	m := user.New(pgtest.New(t), fakeclock.New(time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC)))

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
