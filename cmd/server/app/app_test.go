package app_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"campusmobility/cmd/server/app"
	fakeclock "campusmobility/internal/adapter/fake/clock"
	fakerules "campusmobility/internal/adapter/fake/rulesource"
	"campusmobility/internal/adapter/postgres/pgtest"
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
		"토스 미구현":     {"PAYMENT_ADAPTER", "toss"},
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
	var rsv struct {
		OrderID string `json:"orderId"`
	}
	A.json("POST", "/api/reservations", map[string]string{"deviceId": "dev_k0001"}, http.StatusCreated, &rsv)
	res, _ := A.form("/demo/pay", url.Values{"orderId": {rsv.OrderID}, "amount": {"10"}, "behavior": {"success"}})
	if got := res.Request.URL.Query().Get("payment"); got != "failed" || a.FakePay.Charged(rsv.OrderID) != 0 {
		t.Fatalf("바뀐 금액: 결과 %q, 결제 %d회", got, a.FakePay.Charged(rsv.OrderID))
	}
}
