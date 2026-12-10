package rules_test

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	fakeclock "campusmobility/internal/adapter/fake/clock"
	fakerules "campusmobility/internal/adapter/fake/rulesource"
	"campusmobility/internal/adapter/postgres/pgtest"
	"campusmobility/internal/port/store"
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

var t0 = time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC)

// edit 은 저장소 규칙 파일의 한 줄을 바꾼다. 바꿀 줄이 없으면 테스트가 틀린 것이다.
func edit(t *testing.T, old, repl string) string {
	t.Helper()
	base := repoRules(t)
	if !strings.Contains(base, old) {
		t.Fatalf("규칙 파일에 %q 없음", old)
	}
	return strings.Replace(base, old, repl, 1)
}

func versionCount(t *testing.T, db store.DB) int {
	t.Helper()
	var n int
	if _, err := store.One(context.Background(), db, `SELECT count(*) FROM rule_versions`, nil, &n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestRepoRulesFileParses(t *testing.T) {
	r, err := rules.Parse([]byte(repoRules(t)))
	if err != nil {
		t.Fatalf("저장소의 rules.toml 이 검사를 통과하지 못함: %v", err)
	}
	if r.Time.PrepaidMinutes != 30 || r.Time.PaymentTimeoutMinutes != 3 || r.Time.HoldMinutes != 5 {
		t.Errorf("시간 규칙이 문서(3.8)와 다름: %+v", r.Time)
	}
	if r.Fees["kickboard"].PrepaidFee != 1500 || r.Fees["ebike"].ExtraFee != 300 {
		t.Errorf("요금이 문서(3.8)와 다름: %+v", r.Fees)
	}
}

func TestFromContent(t *testing.T) {
	m, err := rules.FromContent([]byte(repoRules(t)))
	if err != nil {
		t.Fatal(err)
	}
	if m.Get().Version != 1 {
		t.Errorf("버전 = %d", m.Get().Version)
	}
	if err := m.Reload(context.Background()); err == nil {
		t.Error("DB 없는 모듈은 Reload 를 지원하지 않아야 함")
	}
	if _, err := rules.FromContent([]byte("[time\n")); err == nil {
		t.Error("틀린 내용은 거부해야 함")
	}
}

func TestParseRanges(t *testing.T) {
	type c struct {
		name, old, repl string
		ok              bool
	}
	cases := []c{
		{"prepaid 하한 안", "prepaid_minutes = 30", "prepaid_minutes = 1", true},
		{"prepaid 하한 밖", "prepaid_minutes = 30", "prepaid_minutes = 0", false},
		{"prepaid 상한 안", "prepaid_minutes = 30", "prepaid_minutes = 120", true},
		{"prepaid 상한 밖", "prepaid_minutes = 30", "prepaid_minutes = 121", false},
		{"extra_unit 하한 안", "extra_unit_minutes = 10", "extra_unit_minutes = 1", true},
		{"extra_unit 하한 밖", "extra_unit_minutes = 10", "extra_unit_minutes = 0", false},
		{"extra_unit 상한 안", "extra_unit_minutes = 10", "extra_unit_minutes = 60", true},
		{"extra_unit 상한 밖", "extra_unit_minutes = 10", "extra_unit_minutes = 61", false},
		{"grace 하한 안", "extra_grace_minutes = 5", "extra_grace_minutes = 0", true},
		{"grace 하한 밖", "extra_grace_minutes = 5", "extra_grace_minutes = -1", false},
		{"grace 상한 안", "extra_grace_minutes = 5", "extra_grace_minutes = 30", true},
		{"grace 상한 밖", "extra_grace_minutes = 5", "extra_grace_minutes = 31", false},
		{"payment_timeout 하한 안", "payment_timeout_minutes = 3", "payment_timeout_minutes = 1", true},
		{"payment_timeout 하한 밖", "payment_timeout_minutes = 3", "payment_timeout_minutes = 0", false},
		{"payment_timeout 상한 안", "payment_timeout_minutes = 3", "payment_timeout_minutes = 10", true},
		{"payment_timeout 상한 밖", "payment_timeout_minutes = 3", "payment_timeout_minutes = 11", false},
		{"hold 하한 안", "hold_minutes = 5", "hold_minutes = 1", true},
		{"hold 하한 밖", "hold_minutes = 5", "hold_minutes = 0", false},
		{"hold 상한 안", "hold_minutes = 5", "hold_minutes = 30", true},
		{"hold 상한 밖", "hold_minutes = 5", "hold_minutes = 31", false},
		{"max_use 하한 안(prepaid+1)", "max_use_minutes = 120", "max_use_minutes = 31", true},
		{"max_use 하한 밖(prepaid와 같음)", "max_use_minutes = 120", "max_use_minutes = 30", false},
		{"max_use 상한 안", "max_use_minutes = 120", "max_use_minutes = 480", true},
		{"max_use 상한 밖", "max_use_minutes = 120", "max_use_minutes = 481", false},
		{"kickboard prepaid_fee 하한 안", "prepaid_fee = 1500", "prepaid_fee = 100", true},
		{"kickboard prepaid_fee 하한 밖", "prepaid_fee = 1500", "prepaid_fee = 99", false},
		{"kickboard prepaid_fee 상한 안", "prepaid_fee = 1500", "prepaid_fee = 5000", true},
		{"kickboard prepaid_fee 상한 밖", "prepaid_fee = 1500", "prepaid_fee = 5001", false},
		{"kickboard extra_fee 하한 안", "extra_fee = 500", "extra_fee = 100", true},
		{"kickboard extra_fee 하한 밖", "extra_fee = 500", "extra_fee = 99", false},
		{"kickboard extra_fee 상한 안", "extra_fee = 500", "extra_fee = 2000", true},
		{"kickboard extra_fee 상한 밖", "extra_fee = 500", "extra_fee = 2001", false},
		{"ebike prepaid_fee 하한 밖", "prepaid_fee = 1000", "prepaid_fee = 99", false},
		{"ebike extra_fee 상한 밖", "extra_fee = 300", "extra_fee = 2001", false},
		{"면허 종류 비어도 됨", `required_kinds = ["kickboard"]`, `required_kinds = []`, true},
		{"면허 종류 둘", `required_kinds = ["kickboard"]`, `required_kinds = ["kickboard", "ebike"]`, true},
		{"면허 모르는 종류", `required_kinds = ["kickboard"]`, `required_kinds = ["scooter"]`, false},
		{"fees 모르는 종류", "[fees.ebike]", "[fees.scooter]\nprepaid_fee = 1000\nextra_fee = 300\n[fees.ebike]", false},
		{"모르는 항목", "[license]", "[extra]\nfoo = 1\n[license]", false},
		{"보관 기간 하한 안", "location_retention_days = 180", "location_retention_days = 1", true},
		{"보관 기간 하한 밖", "location_retention_days = 180", "location_retention_days = 0", false},
		{"보관 기간 상한 안", "location_retention_days = 180", "location_retention_days = 1825", true},
		{"보관 기간 상한 밖", "location_retention_days = 180", "location_retention_days = 1826", false},
		{"보관 기간 없음", "[privacy]\nlocation_retention_days = 180", "", false},
		{"형식 오류", "[time]", "[time", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			base := repoRules(t)
			old := strings.TrimSpace(tc.old)
			if !strings.Contains(base, old) {
				t.Fatalf("규칙 파일에 %q 없음", old)
			}
			content := strings.Replace(base, old, tc.repl, 1)
			if tc.name == "prepaid 상한 안" { // max_use 는 prepaid 보다 커야 하므로 함께 올린다
				content = strings.Replace(content, "max_use_minutes = 120", "max_use_minutes = 121", 1)
			}
			_, err := rules.Parse([]byte(content))
			if tc.ok && err != nil {
				t.Fatalf("받아들여야 하는데 거부: %v", err)
			}
			if !tc.ok && err == nil {
				t.Fatal("거부해야 하는데 받아들임")
			}
		})
	}
}

func TestParseRejectsMissingFeeKind(t *testing.T) {
	base := repoRules(t)
	i := strings.Index(base, "[fees.ebike]")
	_, err := rules.Parse([]byte(base[:i]))
	if err == nil || !strings.Contains(err.Error(), "fees.ebike") {
		t.Fatalf("ebike 요금 없음을 거부해야 함: %v", err)
	}
}

func TestParseReportsAllProblemsTogether(t *testing.T) {
	c := edit(t, "hold_minutes = 5", "hold_minutes = 99")
	c = strings.Replace(c, "extra_fee = 500", "extra_fee = 5", 1)
	c = strings.Replace(c, "max_use_minutes = 120", "max_use_minutes = 30", 1)
	c = strings.Replace(c, `["kickboard"]`, `["scooter"]`, 1)
	_, err := rules.Parse([]byte(c))
	if err == nil {
		t.Fatal("거부해야 함")
	}
	for _, want := range []string{"time.hold_minutes", "1~30", "fees.kickboard.extra_fee", "100~2000", "time.max_use_minutes", "license.required_kinds"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("오류에 %q 가 없음:\n%v", want, err)
		}
	}
}

func TestOpenSavesVersionOneThenReusesIt(t *testing.T) {
	ctx := context.Background()
	db := pgtest.New(t)
	src := fakerules.New(repoRules(t))
	clk := fakeclock.New(t0)

	m, err := rules.Open(ctx, src, db, clk)
	if err != nil {
		t.Fatal(err)
	}
	if m.Get().Version != 1 || versionCount(t, db) != 1 {
		t.Fatalf("버전 %d, 행 %d", m.Get().Version, versionCount(t, db))
	}
	if st := m.Status(); st.Version != 1 || !st.AppliedAt.Equal(t0) || st.LastError != "" {
		t.Fatalf("상태 = %+v", st)
	}

	clk.Advance(time.Hour)
	m2, err := rules.Open(ctx, src, db, clk)
	if err != nil {
		t.Fatal(err)
	}
	if m2.Get().Version != 1 || versionCount(t, db) != 1 {
		t.Fatalf("같은 파일은 새 행을 만들지 않아야 함: 버전 %d, 행 %d", m2.Get().Version, versionCount(t, db))
	}
	if !m2.Status().AppliedAt.Equal(t0) {
		t.Errorf("저장된 반영 시각을 그대로 써야 함: %v", m2.Status().AppliedAt)
	}
	if m2.Get().Fees["kickboard"].PrepaidFee != 1500 {
		t.Errorf("저장된 규칙을 못 읽음: %+v", m2.Get())
	}

	src.Set([]byte(edit(t, "hold_minutes = 5", "hold_minutes = 7")), t0)
	m3, err := rules.Open(ctx, src, db, clk)
	if err != nil {
		t.Fatal(err)
	}
	if m3.Get().Version != 2 || m3.Get().Time.HoldMinutes != 7 || versionCount(t, db) != 2 {
		t.Fatalf("바뀐 파일은 버전 2: %+v, 행 %d", m3.Get(), versionCount(t, db))
	}
}

func TestReloadAppliesChangeAndRecoversFromBadFile(t *testing.T) {
	ctx := context.Background()
	db := pgtest.New(t)
	src := fakerules.New(repoRules(t))
	clk := fakeclock.New(t0)
	m, err := rules.Open(ctx, src, db, clk)
	if err != nil {
		t.Fatal(err)
	}

	// 같은 내용: DB 에 아무것도 쓰지 않는다
	if err := m.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	if versionCount(t, db) != 1 || m.Get().Version != 1 {
		t.Fatalf("같은 내용은 그대로여야 함: 버전 %d, 행 %d", m.Get().Version, versionCount(t, db))
	}

	// 바뀐 정상 파일
	clk.Advance(30 * time.Second)
	src.Set([]byte(edit(t, "hold_minutes = 5", "hold_minutes = 8")), t0)
	if err := m.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	if got := m.Get(); got.Version != 2 || got.Time.HoldMinutes != 8 {
		t.Fatalf("적용 안 됨: %+v", got)
	}
	if versionCount(t, db) != 2 {
		t.Fatalf("행 = %d", versionCount(t, db))
	}

	// 틀린 파일: 기존 값 유지, 오류 기록, 행 추가 없음
	clk.Advance(30 * time.Second)
	bad := edit(t, "hold_minutes = 5", "hold_minutes = 99")
	src.Set([]byte(bad), t0)
	if err := m.Reload(ctx); err == nil {
		t.Fatal("틀린 파일은 오류를 돌려줘야 함")
	}
	if got := m.Get(); got.Version != 2 || got.Time.HoldMinutes != 8 {
		t.Fatalf("틀린 파일이 적용됨: %+v", got)
	}
	st := m.Status()
	if !strings.Contains(st.LastError, "time.hold_minutes") || !st.LastErrorAt.Equal(clk.Now()) || st.Version != 2 {
		t.Fatalf("상태 = %+v", st)
	}
	if versionCount(t, db) != 2 {
		t.Fatalf("틀린 파일이 저장됨: 행 %d", versionCount(t, db))
	}

	// 읽을 수 없는 파일도 같은 취급
	src.Set(nil, time.Time{})
	if err := m.Reload(ctx); err == nil || m.Get().Version != 2 || m.Status().LastError == "" {
		t.Fatalf("파일 없음: err=%v, 상태=%+v", err, m.Status())
	}

	// 고친 파일: 적용되고 오류가 지워진다
	src.Set([]byte(edit(t, "hold_minutes = 5", "hold_minutes = 9")), t0)
	if err := m.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	if got := m.Get(); got.Version != 3 || got.Time.HoldMinutes != 9 {
		t.Fatalf("고친 파일이 적용 안 됨: %+v", got)
	}
	if st := m.Status(); st.LastError != "" || !st.LastErrorAt.IsZero() || st.Version != 3 {
		t.Fatalf("오류가 지워져야 함: %+v", st)
	}
}

func TestOpenWithBrokenFileRunsOnStoredRules(t *testing.T) {
	ctx := context.Background()
	db := pgtest.New(t)
	src := fakerules.New(repoRules(t))
	clk := fakeclock.New(t0)
	if _, err := rules.Open(ctx, src, db, clk); err != nil {
		t.Fatal(err)
	}

	src.Set([]byte(edit(t, "prepaid_fee = 1500", "prepaid_fee = 9999")), t0)
	m, err := rules.Open(ctx, src, db, clk)
	if err != nil {
		t.Fatalf("저장된 규칙으로 시작해야 함: %v", err)
	}
	if m.Get().Version != 1 || m.Get().Fees["kickboard"].PrepaidFee != 1500 {
		t.Fatalf("저장된 규칙이 아님: %+v", m.Get())
	}
	if !strings.Contains(m.Status().LastError, "fees.kickboard.prepaid_fee") {
		t.Fatalf("파일 오류가 상태에 없음: %+v", m.Status())
	}
	if versionCount(t, db) != 1 {
		t.Fatalf("행 = %d", versionCount(t, db))
	}

	// 파일이 아예 없어도 같다
	src.Set(nil, time.Time{})
	m, err = rules.Open(ctx, src, db, clk)
	if err != nil || m.Get().Version != 1 || m.Status().LastError == "" {
		t.Fatalf("파일 없음: %v, %+v", err, m.Status())
	}
}

func TestOpenFailsWithoutGoodFileAndStoredVersion(t *testing.T) {
	ctx := context.Background()
	clk := fakeclock.New(t0)
	empty := fakerules.New("")
	empty.Set(nil, time.Time{})
	if _, err := rules.Open(ctx, empty, pgtest.New(t), clk); err == nil {
		t.Fatal("파일도 저장본도 없으면 시작하지 않아야 함")
	}
	bad := fakerules.New(edit(t, "hold_minutes = 5", "hold_minutes = 0"))
	db := pgtest.New(t)
	if _, err := rules.Open(ctx, bad, db, clk); err == nil {
		t.Fatal("틀린 파일뿐이면 시작하지 않아야 함")
	}
	if versionCount(t, db) != 0 {
		t.Fatal("틀린 파일이 저장됨")
	}
}

func TestTwoServersReloadSameFile(t *testing.T) {
	ctx := context.Background()
	db := pgtest.New(t)
	src := fakerules.New(repoRules(t))
	clk := fakeclock.New(t0)
	a, err := rules.Open(ctx, src, db, clk)
	if err != nil {
		t.Fatal(err)
	}
	b, err := rules.Open(ctx, src, db, clk)
	if err != nil {
		t.Fatal(err)
	}

	src.Set([]byte(edit(t, "hold_minutes = 5", "hold_minutes = 12")), t0)
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, m := range []*rules.Module{a, b} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = m.Reload(ctx)
			_ = m.Get() // Reload 와 동시에 읽어도 안전해야 함
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("서버 %d: %v", i, err)
		}
	}
	if a.Get().Version != 2 || b.Get().Version != 2 || a.Get().Time.HoldMinutes != 12 || b.Get().Time.HoldMinutes != 12 {
		t.Fatalf("같은 버전이어야 함: %+v / %+v", a.Get(), b.Get())
	}
	if n := versionCount(t, db); n != 2 {
		t.Fatalf("새 행은 하나여야 함: 총 %d", n)
	}
}

func TestGetWhileReloading(t *testing.T) {
	ctx := context.Background()
	db := pgtest.New(t)
	src := fakerules.New(repoRules(t))
	m, err := rules.Open(ctx, src, db, fakeclock.New(t0))
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-done:
				return
			default:
				if r := m.Get(); r.Version < 1 || r.Time.HoldMinutes < 1 {
					t.Errorf("깨진 규칙: %+v", r)
					return
				}
				_ = m.Status()
			}
		}
	}()
	for i := 2; i <= 6; i++ {
		src.Set([]byte(edit(t, "hold_minutes = 5", fmt.Sprintf("hold_minutes = %d", i))), t0)
		if err := m.Reload(ctx); err != nil {
			t.Fatal(err)
		}
	}
	close(done)
	wg.Wait()
	if m.Get().Version != 6 {
		t.Fatalf("버전 = %d", m.Get().Version)
	}
}
