package app_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"campusmobility/cmd/server/app"
	fakeclock "campusmobility/internal/adapter/fake/clock"
	fakerules "campusmobility/internal/adapter/fake/rulesource"
	"campusmobility/internal/adapter/postgres"
	"campusmobility/internal/adapter/postgres/pgtest"
	"campusmobility/internal/port/store"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestConfigFromEnv(t *testing.T) {
	c, err := app.ConfigFromEnv(env(map[string]string{"DEMO_PASSWORD": "pw", "DATABASE_URL": "postgres://x"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.Mode != "dev" || c.AuthAdapter != "fake" || c.PaymentAdapter != "fake" || c.PollSeconds != 5 ||
		c.RulesDir != "rules" || c.HTTPAddr != ":8080" || len(c.SessionSecret) != 32 {
		t.Fatalf("기본값 = %+v", c)
	}
}

// 원칙 16, R006: 실서비스 모드에서 대역이 하나라도 켜져 있으면 서버가 시작하지 않는다.
func TestProdRefusesFakeAdapters(t *testing.T) {
	base := map[string]string{"APP_MODE": "prod", "DEMO_PASSWORD": "pw", "DATABASE_URL": "postgres://x",
		"SESSION_SECRET": strings.Repeat("s", 32), "AUTH_ADAPTER": "sso", "PAYMENT_ADAPTER": "toss"}
	for _, fake := range []string{"AUTH_ADAPTER", "PAYMENT_ADAPTER"} {
		m := map[string]string{}
		for k, v := range base {
			m[k] = v
		}
		m[fake] = "fake"
		_, err := app.ConfigFromEnv(env(m))
		if err == nil || !strings.Contains(err.Error(), "대역") {
			t.Errorf("%s=fake: %v", fake, err)
		}
		cfg := app.Config{Mode: "prod", AuthAdapter: m["AUTH_ADAPTER"], PaymentAdapter: m["PAYMENT_ADAPTER"],
			DemoPassword: "pw", DatabaseURL: "postgres://x", PollSeconds: 5, SessionSecret: []byte(strings.Repeat("s", 32))}
		if _, err := app.New(context.Background(), cfg, app.Overrides{}); err == nil {
			t.Errorf("%s=fake 로 서버가 만들어짐", fake)
		}
	}
	// 대역 지정이 없으면 실서비스 모드는 기본값을 채우지 않는다.
	if _, err := app.ConfigFromEnv(env(map[string]string{"APP_MODE": "prod", "DATABASE_URL": "x", "SESSION_SECRET": strings.Repeat("s", 32)})); err == nil {
		t.Error("어댑터를 지정하지 않은 실서비스 모드가 시작됨")
	}
}

func TestConfigRejectsBadValues(t *testing.T) {
	ok := map[string]string{"DEMO_PASSWORD": "pw", "DATABASE_URL": "postgres://x"}
	cases := map[string][2]string{
		"모르는 모드":     {"APP_MODE", "test"},
		"폴링 7초 초과":   {"POLL_SECONDS", "8"},
		"폴링 숫자 아님":   {"POLL_SECONDS", "five"},
		"시연 비밀번호 없음": {"DEMO_PASSWORD", ""},
		"DB 없음":      {"DATABASE_URL", ""},
		"모르는 인증":     {"AUTH_ADAPTER", "ldap"},
		"모르는 결제":     {"PAYMENT_ADAPTER", "card"},
		"SSO 미구현":    {"AUTH_ADAPTER", "sso"},
		"토스 키 없음":    {"PAYMENT_ADAPTER", "toss"},
		"짧은 세션 비밀값":  {"SESSION_SECRET", "short"},
	}
	for name, kv := range cases {
		m := map[string]string{}
		for k, v := range ok {
			m[k] = v
		}
		m[kv[0]] = kv[1]
		if _, err := app.ConfigFromEnv(env(m)); err == nil {
			t.Errorf("%s: 받아들이면 안 됨", name)
		}
	}
}

// client 는 쿠키를 들고 다니는 브라우저 한 개다.
type client struct {
	t    *testing.T
	base string
	http *http.Client
}

func newClient(t *testing.T, base string) *client {
	jar, _ := cookiejar.New(nil)
	return &client{t: t, base: base, http: &http.Client{Jar: jar, Timeout: 10 * time.Second}}
}

func (c *client) do(method, path string, body any) (*http.Response, string) {
	c.t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, c.base+path, r)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res, string(b)
}

func (c *client) form(path string, v url.Values) (*http.Response, string) {
	c.t.Helper()
	res, err := c.http.PostForm(c.base+path, v)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res, string(b)
}

func (c *client) json(method, path string, body any, wantStatus int, out any) {
	c.t.Helper()
	res, b := c.do(method, path, body)
	if res.StatusCode != wantStatus {
		c.t.Fatalf("%s %s = %d %s (기대 %d)", method, path, res.StatusCode, b, wantStatus)
	}
	if out != nil {
		if err := json.Unmarshal([]byte(b), out); err != nil {
			c.t.Fatalf("%s %s 응답 해석: %v (%s)", method, path, err, b)
		}
	}
}

var stateRe = regexp.MustCompile(`name="state" value="([0-9a-f]+)"`)

func (c *client) login(account, password string) *http.Response {
	c.t.Helper()
	_, page := c.do("GET", "/auth/login", nil) // → /demo/login?state=...
	m := stateRe.FindStringSubmatch(page)
	if m == nil {
		c.t.Fatalf("시연용 로그인 화면이 아님: %s", page)
	}
	res, _ := c.form("/demo/login", url.Values{"state": {m[1]}, "account": {account}, "password": {password}})
	return res
}

type nearby struct {
	PollSeconds int `json:"pollSeconds"`
	Devices     []struct {
		ID, Number string
		PrepaidFee int64 `json:"prepaidFee"`
	} `json:"devices"`
	Shuttles []any `json:"shuttles"`
}

func (n nearby) has(number string) bool {
	for _, d := range n.Devices {
		if d.Number == number {
			return true
		}
	}
	return false
}

// Walking Skeleton 경로를 HTTP 로 끝까지 지난다: 가짜 로그인 → 목록 → 예약 → 가짜 결제 → 이용 시작 → 반납.
// 브라우저 화면은 test/e2e 의 Playwright 테스트가 확인한다.
func TestWalkingSkeletonOverHTTP(t *testing.T) {
	ctx := context.Background()
	rulesFile, err := os.ReadFile("../../../rules/rules.toml")
	if err != nil {
		t.Fatal(err)
	}
	clk := fakeclock.New(time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC))
	cfg := app.Config{Mode: "dev", AuthAdapter: "fake", PaymentAdapter: "fake", DemoPassword: "pw",
		DatabaseURL: "unused", PollSeconds: 5, SessionSecret: []byte(strings.Repeat("s", 32))}
	a, err := app.New(ctx, cfg, app.Overrides{DB: pgtest.New(t), Clock: clk, RuleSource: fakerules.New(string(rulesFile)), Insecure: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	srv := httptest.NewServer(a.Handler)
	t.Cleanup(srv.Close)

	A, B := newClient(t, srv.URL), newClient(t, srv.URL)

	if res, b := A.do("GET", "/api/nearby", nil); res.StatusCode != http.StatusUnauthorized || !strings.Contains(b, "UNAUTHENTICATED") {
		t.Fatalf("로그인 없이 목록: %d %s", res.StatusCode, b)
	}
	if res := A.login("student-a", "wrong"); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("틀린 시연 비밀번호: %d", res.StatusCode)
	}
	if res, _ := A.do("GET", "/auth/callback?code=x&state=y", nil); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("로그인 요청 없이 콜백: %d", res.StatusCode)
	}
	A.login("student-a", "pw")
	B.login("student-b", "pw")
	B.json("POST", "/api/me/consents", map[string]bool{"location": true, "license": true}, http.StatusNoContent, nil)

	var me struct {
		Rental *struct {
			Status    string     `json:"status"`
			HoldUntil *time.Time `json:"holdUntil"`
		} `json:"rental"`
		Unpaid any `json:"unpaid"`
	}
	A.json("GET", "/api/me/rental", nil, http.StatusOK, &me)
	if me.Rental != nil {
		t.Fatalf("처음에는 대여가 없어야 함: %+v", me.Rental)
	}

	var listA, listB nearby
	A.json("GET", "/api/nearby", nil, http.StatusOK, &listA)
	B.json("GET", "/api/nearby", nil, http.StatusOK, &listB)
	if !listA.has("K0001") || !listB.has("K0001") || listA.PollSeconds != 5 || listA.Shuttles == nil || listA.Devices[0].PrepaidFee == 0 {
		t.Fatalf("목록 = %+v", listA)
	}

	var rsv struct {
		RentalID string `json:"rentalId"`
		OrderID  string `json:"orderId"`
		Amount   int64  `json:"amount"`
		Checkout struct {
			Kind string `json:"kind"`
			URL  string `json:"url"`
		} `json:"checkout"`
	}
	// 처음 킥보드를 예약하면 위치 동의(F02) → 면허 확인(F29)을 거친다 (F34).
	for _, step := range []struct{ code, consent string }{{"NO_CONSENT", "location"}, {"LICENSE_REQUIRED", "license"}} {
		res, body := A.do("POST", "/api/reservations", map[string]string{"deviceId": "dev_k0001"})
		if res.StatusCode != http.StatusForbidden || !strings.Contains(body, `"code":"`+step.code+`"`) {
			t.Fatalf("%s 여야 함: %d %s", step.code, res.StatusCode, body)
		}
		A.json("POST", "/api/me/consents", map[string]bool{step.consent: true}, http.StatusNoContent, nil)
	}
	if res, _ := A.do("POST", "/api/me/consents", map[string]bool{"location": false}); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("false 동의: %d", res.StatusCode)
	}
	A.json("POST", "/api/reservations", map[string]string{"deviceId": "dev_k0001"}, http.StatusCreated, &rsv)
	if rsv.Checkout.Kind != "demo" || !strings.HasPrefix(rsv.Checkout.URL, "/demo/pay?") || rsv.Amount != 1500 {
		t.Fatalf("예약 = %+v", rsv)
	}

	// B 가 같은 기기를 예약하면 바로 거절된다.
	res, body := B.do("POST", "/api/reservations", map[string]string{"deviceId": "dev_k0001"})
	if res.StatusCode != http.StatusConflict || !strings.Contains(body, `"code":"DEVICE_TAKEN"`) || !strings.Contains(body, "먼저 예약") {
		t.Fatalf("이중 예약: %d %s", res.StatusCode, body)
	}
	if err := a.Query.Refresh(ctx); err != nil { // 스케줄러의 2초 주기 대신
		t.Fatal(err)
	}
	B.json("GET", "/api/nearby", nil, http.StatusOK, &listB)
	if listB.has("K0001") {
		t.Fatal("A 가 예약한 기기는 B 목록에서 빠져야 함")
	}

	// 가짜 결제창에서 "성공"을 누른다 → /payments/success → /?payment=done
	if res, page := A.do("GET", rsv.Checkout.URL, nil); res.StatusCode != http.StatusOK || !strings.Contains(page, `data-testid="pay-success"`) {
		t.Fatalf("가짜 결제창: %d", res.StatusCode)
	}
	res, _ = A.form("/demo/pay", url.Values{"orderId": {rsv.OrderID}, "amount": {"1500"}, "behavior": {"success"}})
	if got := res.Request.URL.Query().Get("payment"); got != "done" {
		t.Fatalf("결제 결과 = %q (%s)", got, res.Request.URL)
	}
	A.json("GET", "/api/me/rental", nil, http.StatusOK, &me)
	if me.Rental == nil || me.Rental.Status != "reserved" || me.Rental.HoldUntil == nil {
		t.Fatalf("예약 확정 = %+v", me.Rental)
	}

	var errBody struct{ Code, Message string }
	A.json("POST", "/api/rentals/start", map[string]string{"code": "K0002"}, http.StatusBadRequest, &errBody)
	if errBody.Code != "WRONG_DEVICE" || errBody.Message == "" {
		t.Fatalf("다른 기기 번호: %+v", errBody)
	}
	A.json("POST", "/api/rentals/start", map[string]string{"code": "K0001"}, http.StatusOK, nil)
	A.json("GET", "/api/me/rental", nil, http.StatusOK, &me)
	if me.Rental.Status != "in_use" {
		t.Fatalf("이용 중 = %+v", me.Rental)
	}

	clk.Advance(7 * time.Minute)
	var ret struct {
		Minutes     int   `json:"minutes"`
		ExtraAmount int64 `json:"extraAmount"`
	}
	A.json("POST", "/api/rentals/return", map[string]any{"lat": 37.567, "lng": 126.979, "source": "gps"}, http.StatusOK, &ret)
	if ret.Minutes != 7 || ret.ExtraAmount != 0 {
		t.Fatalf("반납 = %+v", ret)
	}
	A.json("POST", "/api/rentals/return", map[string]any{"lat": 37.567, "lng": 126.979, "source": "gps"}, http.StatusConflict, &errBody)
	if errBody.Code != "NOT_IN_USE" {
		t.Fatalf("두 번 반납: %+v", errBody)
	}
	A.json("POST", "/api/reservations", "not an object", http.StatusBadRequest, &errBody)

	if err := a.Query.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	B.json("GET", "/api/nearby", nil, http.StatusOK, &listB)
	if !listB.has("K0001") {
		t.Fatal("반납한 기기는 B 목록에 돌아와야 함")
	}

	// 결제창에서 실패를 고르면 기기가 풀린다.
	B.json("POST", "/api/reservations", map[string]string{"deviceId": "dev_k0001"}, http.StatusCreated, &rsv)
	res, _ = B.form("/demo/pay", url.Values{"orderId": {rsv.OrderID}, "amount": {"1500"}, "behavior": {"reject"}})
	if got := res.Request.URL.Query().Get("payment"); got != "failed" {
		t.Fatalf("결제창 실패 결과 = %q", got)
	}
	B.json("GET", "/api/me/rental", nil, http.StatusOK, &me)
	if me.Rental != nil {
		t.Fatalf("결제 실패 뒤에는 대여가 없어야 함: %+v", me.Rental)
	}

	// 상태 확인과 화면 경로
	if res, b := A.do("GET", "/healthz", nil); res.StatusCode != http.StatusOK || b != "ok" {
		t.Fatalf("healthz: %d %s", res.StatusCode, b)
	}
	if res, _ := A.do("GET", "/api/unknown", nil); res.StatusCode != http.StatusNotFound {
		t.Fatalf("없는 API: %d", res.StatusCode)
	}
	if res, _ := A.do("GET", "/some/screen", nil); res.StatusCode != http.StatusOK && res.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("화면 경로: %d", res.StatusCode)
	}
}

// 시연용 결제창에서 금액을 바꿔 보내도 장부 금액과 다르면 승인하지 않는다 (원칙 13).
func TestTamperedAmountIsRejectedOverHTTP(t *testing.T) {
	ctx := context.Background()
	rulesFile, _ := os.ReadFile("../../../rules/rules.toml")
	cfg := app.Config{Mode: "demo", AuthAdapter: "fake", PaymentAdapter: "fake", DemoPassword: "pw",
		DatabaseURL: "unused", PollSeconds: 5, SessionSecret: []byte(strings.Repeat("s", 32))}
	a, err := app.New(ctx, cfg, app.Overrides{DB: pgtest.New(t), RuleSource: fakerules.New(string(rulesFile)), Insecure: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	srv := httptest.NewServer(a.Handler)
	t.Cleanup(srv.Close)
	A := newClient(t, srv.URL)
	A.login("student-a", "pw")
	A.json("POST", "/api/me/consents", map[string]bool{"location": true, "license": true}, http.StatusNoContent, nil)
	var rsv struct {
		OrderID string `json:"orderId"`
	}
	A.json("POST", "/api/reservations", map[string]string{"deviceId": "dev_k0001"}, http.StatusCreated, &rsv)
	res, _ := A.form("/demo/pay", url.Values{"orderId": {rsv.OrderID}, "amount": {"10"}, "behavior": {"success"}})
	if got := res.Request.URL.Query().Get("payment"); got != "failed" || a.FakePay.Charged(rsv.OrderID) != 0 {
		t.Fatalf("바뀐 금액: 결과 %q, 결제 %d회", got, a.FakePay.Charged(rsv.OrderID))
	}
}

func newApp(t *testing.T, cfg app.Config, o app.Overrides) (*app.App, *httptest.Server) {
	t.Helper()
	rulesFile, err := os.ReadFile("../../../rules/rules.toml")
	if err != nil {
		t.Fatal(err)
	}
	if o.DB == nil {
		o.DB = pgtest.New(t)
	}
	if o.RuleSource == nil {
		o.RuleSource = fakerules.New(string(rulesFile))
	}
	o.Insecure = true
	a, err := app.New(context.Background(), cfg, o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	srv := httptest.NewServer(a.Handler)
	t.Cleanup(srv.Close)
	return a, srv
}

func count(t *testing.T, db *postgres.DB, sql string, args ...any) int {
	t.Helper()
	var n int
	if _, err := store.One(context.Background(), db, sql, args, &n); err != nil {
		t.Fatal(err)
	}
	return n
}

var devCfg = app.Config{Mode: "dev", AuthAdapter: "fake", PaymentAdapter: "fake", DemoPassword: "pw",
	DatabaseURL: "unused", PollSeconds: 5, SessionSecret: []byte(strings.Repeat("s", 32))}

// 관리자 API 요청은 로그인 여부와 역할에 상관없이 처리 전에 모두 기록된다 (원칙 7, AD-S003).
func TestAdminRequestsPassAuditGate(t *testing.T) {
	a, srv := newApp(t, devCfg, app.Overrides{})
	anon, student, admin := newClient(t, srv.URL), newClient(t, srv.URL), newClient(t, srv.URL)
	student.login("student-a", "pw")
	admin.login("admin", "pw")

	if res, b := anon.do("GET", "/api/admin/dashboard", nil); res.StatusCode != http.StatusUnauthorized || !strings.Contains(b, "UNAUTHENTICATED") {
		t.Fatalf("로그인 없이: %d %s", res.StatusCode, b)
	}
	if res, b := student.do("GET", "/api/admin/dashboard?x=1", nil); res.StatusCode != http.StatusForbidden || !strings.Contains(b, "FORBIDDEN") {
		t.Fatalf("학생: %d %s", res.StatusCode, b)
	}
	if res, b := admin.do("GET", "/api/admin/dashboard", nil); res.StatusCode != http.StatusNotFound || !strings.Contains(b, "NOT_FOUND") {
		t.Fatalf("관리자 (기능은 ④-b): %d %s", res.StatusCode, b)
	}
	if n := count(t, a.DB, `SELECT count(*) FROM access_logs WHERE action = 'admin.request' AND target = 'GET /api/admin/dashboard'`); n != 3 {
		t.Fatalf("관리자 요청 기록: %d건 (기대 3)", n)
	}
	if n := count(t, a.DB, `SELECT count(*) FROM access_logs WHERE actor_role = 'admin' AND (detail->>'allowed')::bool`); n != 1 {
		t.Fatalf("허용된 관리자 요청 기록: %d건", n)
	}
	if n := count(t, a.DB, `SELECT count(*) FROM access_logs WHERE actor_role = 'student' AND detail->>'query' = 'x=1' AND NOT (detail->>'allowed')::bool`); n != 1 {
		t.Fatalf("거부된 학생 요청 기록: %d건", n)
	}
}

// 운영 규칙 파일을 고치면 30초 주기 작업이 반영하고, 틀린 파일은 반영하지 않는다 (AD-M003, 원칙 11).
func TestRulesReloadJob(t *testing.T) {
	ctx := context.Background()
	rulesFile, _ := os.ReadFile("../../../rules/rules.toml")
	src := fakerules.New(string(rulesFile))
	a, _ := newApp(t, devCfg, app.Overrides{RuleSource: src})
	var reload func(context.Context) error
	for _, j := range a.Jobs {
		if j.Name == "운영 규칙" {
			if j.Every != 30*time.Second {
				t.Fatalf("다시 읽기 주기: %v", j.Every)
			}
			reload = j.Run
		}
	}
	if reload == nil {
		t.Fatal("운영 규칙 작업이 없음")
	}
	fee := func() int64 {
		if err := a.Query.Refresh(ctx); err != nil {
			t.Fatal(err)
		}
		for _, d := range a.Query.Nearby().Devices {
			if d.Number == "K0001" {
				return d.PrepaidFee
			}
		}
		t.Fatal("K0001 없음")
		return 0
	}
	before := fee()
	src.Set([]byte(strings.Replace(string(rulesFile), "prepaid_fee = 1500", "prepaid_fee = 1700", 1)), time.Now())
	if err := reload(ctx); err != nil {
		t.Fatal(err)
	}
	if got := fee(); before != 1500 || got != 1700 {
		t.Fatalf("요금 %d → %d (기대 1500 → 1700)", before, got)
	}
	src.Set([]byte(strings.Replace(string(rulesFile), "prepaid_fee = 1500", "prepaid_fee = 99999", 1)), time.Now())
	if err := reload(ctx); err == nil {
		t.Fatal("범위 밖 값을 받아들임")
	}
	if got := fee(); got != 1700 {
		t.Fatalf("틀린 파일이 반영됨: %d", got)
	}
	if st := a.Rules.Status(); st.LastError == "" || st.Version != 2 {
		t.Fatalf("상태 = %+v", st)
	}
}

// fakeToss 는 토스 API 를 흉내 낸다. 받은 요청을 기록한다.
type fakeToss struct {
	mu            sync.Mutex
	confirmStatus int    // 승인 요청에 돌려줄 HTTP 상태
	lookupStatus  string // 주문 조회에 돌려줄 결제 상태
	confirms      []map[string]any
	idemKeys      []string
	lookups       int
	auth          string
}

func (f *fakeToss) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.auth = r.Header.Get("Authorization")
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Method == "POST" && r.URL.Path == "/v1/payments/confirm":
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.confirms = append(f.confirms, body)
		f.idemKeys = append(f.idemKeys, r.Header.Get("Idempotency-Key"))
		w.WriteHeader(f.confirmStatus)
		if f.confirmStatus == http.StatusOK {
			_, _ = w.Write([]byte(`{"status":"DONE","orderId":"` + body["orderId"].(string) + `"}`))
		} else {
			_, _ = w.Write([]byte(`{"code":"PROVIDER_ERROR","message":"잠시 후 다시"}`))
		}
	case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/v1/payments/orders/"):
		f.lookups++
		_, _ = w.Write([]byte(`{"status":"` + f.lookupStatus + `"}`))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *fakeToss) set(confirmStatus int, lookupStatus string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.confirmStatus, f.lookupStatus = confirmStatus, lookupStatus
}

// 토스 결제(테스트 모드) 경로: 결제창 정보 → 장부 금액으로 승인 → 웹훅은 신호로만 쓰고 결과는 조회 (F25, F26).
func TestTossPaymentOverHTTP(t *testing.T) {
	toss := &fakeToss{confirmStatus: http.StatusOK, lookupStatus: "DONE"}
	tossSrv := httptest.NewServer(toss)
	t.Cleanup(tossSrv.Close)
	cfg := devCfg
	cfg.PaymentAdapter, cfg.TossClientKey, cfg.TossSecretKey = "toss", "test_ck_client", "test_sk_secret"
	a, srv := newApp(t, cfg, app.Overrides{TossAPI: tossSrv.URL})
	if a.FakePay != nil {
		t.Fatal("토스를 쓰면 가짜 결제가 없어야 함")
	}
	A, B := newClient(t, srv.URL), newClient(t, srv.URL)
	if res, _ := A.do("GET", "/demo/pay?orderId=x", nil); res.StatusCode != http.StatusNotFound {
		t.Fatalf("토스를 쓰면 가짜 결제창이 열리면 안 됨: %d", res.StatusCode)
	}
	type reservation struct {
		RentalID, OrderID string
		Amount            int64
		Checkout          struct{ Kind, ClientKey, URL string }
	}
	reserve := func(c *client, deviceID string) reservation {
		t.Helper()
		c.json("POST", "/api/me/consents", map[string]bool{"location": true, "license": true}, http.StatusNoContent, nil)
		var r reservation
		c.json("POST", "/api/reservations", map[string]string{"deviceId": deviceID}, http.StatusCreated, &r)
		return r
	}
	status := func(c *client) string {
		t.Helper()
		var me struct{ Rental *struct{ Status string } }
		c.json("GET", "/api/me/rental", nil, http.StatusOK, &me)
		if me.Rental == nil {
			return ""
		}
		return me.Rental.Status
	}

	A.login("student-a", "pw")
	r := reserve(A, "dev_k0001")
	if r.Checkout.Kind != "toss" || r.Checkout.ClientKey != "test_ck_client" || r.Checkout.URL != "" {
		t.Fatalf("결제창 정보 = %+v", r.Checkout)
	}
	// 토스 결제창에서 인증을 마치고 돌아온다. 주소의 금액이 아니라 장부 금액으로 승인한다.
	res, _ := A.do("GET", "/payments/success?paymentKey=pk_a&orderId="+r.OrderID+"&amount="+fmt.Sprint(r.Amount), nil)
	if got := res.Request.URL.Query().Get("payment"); got != "done" || status(A) != "reserved" {
		t.Fatalf("결과 %q, 상태 %q", got, status(A))
	}
	toss.mu.Lock()
	if len(toss.confirms) != 1 || toss.confirms[0]["amount"] != float64(r.Amount) || toss.confirms[0]["paymentKey"] != "pk_a" || toss.idemKeys[0] == "" {
		t.Fatalf("승인 요청 = %+v, 멱등키 %v", toss.confirms, toss.idemKeys)
	}
	if want := "Basic " + base64.StdEncoding.EncodeToString([]byte("test_sk_secret:")); toss.auth != want {
		t.Fatalf("인증 헤더 = %q", toss.auth)
	}
	toss.mu.Unlock()

	// B: 토스가 승인 요청에 답하지 못했다(모름) → "결제 확인 중". 웹훅이 오면 조회해 확정한다.
	toss.set(http.StatusInternalServerError, "IN_PROGRESS")
	B.login("student-b", "pw")
	rb := reserve(B, "dev_k0002")
	res, _ = B.do("GET", "/payments/success?paymentKey=pk_b&orderId="+rb.OrderID+"&amount="+fmt.Sprint(rb.Amount), nil)
	if got := res.Request.URL.Query().Get("payment"); got != "pending" {
		t.Fatalf("응답 없는 승인: %q", got)
	}
	a.Payment.Wait()
	webhook := func(body string) {
		t.Helper()
		res, err := http.Post(srv.URL+"/webhooks/toss", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("웹훅 응답 %d (항상 200 이어야 함)", res.StatusCode)
		}
		a.Payment.Wait()
	}
	// 웹훅 본문이 DONE 이라고 해도 믿지 않는다. 조회 결과가 확정이 아니면 그대로 둔다.
	webhook(`{"eventType":"PAYMENT_STATUS_CHANGED","data":{"orderId":"` + rb.OrderID + `","status":"DONE"}}`)
	if got := status(B); got != "confirming" {
		t.Fatalf("조회가 확정이 아닌데 상태가 바뀜: %q", got)
	}
	// 모르는 주문이나 읽을 수 없는 본문도 200 으로 답하고 아무것도 하지 않는다.
	toss.mu.Lock()
	lookups := toss.lookups
	toss.mu.Unlock()
	webhook(`{"eventType":"PAYMENT_STATUS_CHANGED","data":{"orderId":"ord_unknown"}}`)
	webhook(`not json`)
	toss.mu.Lock()
	if toss.lookups != lookups {
		t.Fatalf("모르는 주문을 조회함: %d → %d", lookups, toss.lookups)
	}
	toss.mu.Unlock()

	toss.set(http.StatusInternalServerError, "DONE")
	webhook(`{"eventType":"PAYMENT_STATUS_CHANGED","data":{"orderId":"` + rb.OrderID + `"}}`)
	if got := status(B); got != "reserved" {
		t.Fatalf("조회가 승인인데 확정되지 않음: %q", got)
	}
	if n := count(t, a.DB, `SELECT count(*) FROM charges WHERE status = 'paid'`); n != 2 {
		t.Fatalf("결제 완료 장부: %d건", n)
	}
}

// 범위 밖 값이 든 규칙 파일로 재시작해도, DB 에 저장된 마지막 정상 규칙으로 시작한다 (AD-M003, ② 완료 기준).
func TestRestartWithBrokenRulesFileKeepsLastGoodRules(t *testing.T) {
	ctx := context.Background()
	rulesFile, _ := os.ReadFile("../../../rules/rules.toml")
	db := pgtest.New(t)
	good := strings.Replace(string(rulesFile), "prepaid_fee = 1500", "prepaid_fee = 1700", 1)
	first, _ := newApp(t, devCfg, app.Overrides{DB: db, RuleSource: fakerules.New(good)})
	first.Close()

	broken := strings.Replace(string(rulesFile), "hold_minutes = 5", "hold_minutes = 0", 1)
	if broken == string(rulesFile) {
		t.Fatal("테스트 준비: hold_minutes 를 찾지 못함")
	}
	second, _ := newApp(t, devCfg, app.Overrides{DB: db, RuleSource: fakerules.New(broken)})
	r := second.Rules.Get()
	if r.Fees["kickboard"].PrepaidFee != 1700 || r.Time.HoldMinutes != 5 || r.Version != 1 {
		t.Fatalf("마지막 정상 규칙이 아님: 버전 %d, 요금 %d, 유지 %d분", r.Version, r.Fees["kickboard"].PrepaidFee, r.Time.HoldMinutes)
	}
	if st := second.Rules.Status(); !strings.Contains(st.LastError, "hold_minutes") {
		t.Fatalf("파일 오류가 상태에 없음: %+v", st)
	}
	if err := second.Query.Refresh(ctx); err != nil {
		t.Fatal(err)
	}

	// 저장본도 없는 새 DB 에 틀린 파일이면 서버가 시작하지 않는다.
	cfg := devCfg
	if _, err := app.New(ctx, cfg, app.Overrides{DB: pgtest.New(t), RuleSource: fakerules.New(broken), Insecure: true}); err == nil {
		t.Fatal("정상 규칙이 하나도 없는데 시작함")
	}
}
