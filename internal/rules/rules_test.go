package rules_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	fakerules "campusmobility/internal/adapter/fake/rulesource"
	"campusmobility/internal/rules"
)

func repoRules(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("../../rules/rules.toml")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestLoadRepoRulesFile(t *testing.T) {
	m, err := rules.Load(context.Background(), fakerules.New(repoRules(t)))
	if err != nil {
		t.Fatalf("저장소의 rules.toml 을 읽지 못함: %v", err)
	}
	r := m.Get()
	if r.Time.PrepaidMinutes != 30 || r.Time.PaymentTimeoutMinutes != 3 || r.Time.HoldMinutes != 5 {
		t.Errorf("시간 규칙이 문서(3.8)와 다름: %+v", r.Time)
	}
	if r.Fees["kickboard"].PrepaidFee != 1500 || r.Fees["ebike"].ExtraFee != 300 {
		t.Errorf("요금이 문서(3.8)와 다름: %+v", r.Fees)
	}
	if r.Version != 1 {
		t.Errorf("버전 = %d", r.Version)
	}
}

func TestParseRejectsWholeFile(t *testing.T) {
	base := repoRules(t)
	cases := map[string]string{
		"0분":     strings.Replace(base, "hold_minutes = 5", "hold_minutes = 0", 1),
		"음수 유예":  strings.Replace(base, "extra_grace_minutes = 5", "extra_grace_minutes = -1", 1),
		"0원":     strings.Replace(base, "prepaid_fee = 1500", "prepaid_fee = 0", 1),
		"모르는 항목": base + "\n[extra]\nfoo = 1\n",
		"형식 오류":  "[time\n",
		"요금 없음":  "[time]\nprepaid_minutes=30\nextra_unit_minutes=10\npayment_timeout_minutes=3\nhold_minutes=5\nmax_use_minutes=120\n",
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := rules.Parse([]byte(content)); err == nil {
				t.Fatal("거부해야 하는데 받아들임")
			}
		})
	}
}

func TestLoadFailsWithoutFile(t *testing.T) {
	src := fakerules.New("")
	src.Set(nil, time.Time{})
	if _, err := rules.Load(context.Background(), src); err == nil {
		t.Fatal("파일이 없으면 시작하지 않아야 함")
	}
}
