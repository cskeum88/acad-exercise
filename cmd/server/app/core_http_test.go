package app_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"campusmobility/cmd/server/app"
	fakeclock "campusmobility/internal/adapter/fake/clock"
	fakerules "campusmobility/internal/adapter/fake/rulesource"
	"campusmobility/internal/adapter/postgres/pgtest"
)

type checkoutBody struct {
	OrderID  string `json:"orderId"`
	Amount   int64  `json:"amount"`
	Checkout struct {
		Kind string `json:"kind"`
		URL  string `json:"url"`
	} `json:"checkout"`
}

type meBody struct {
	Rental *struct {
		Status         string `json:"status"`
		DeviceID       string `json:"deviceId"`
		ElapsedMinutes int    `json:"elapsedMinutes"`
		ExpectedExtra  int64  `json:"expectedExtra"`
	} `json:"rental"`
	Unpaid *struct {
		Amount int64 `json:"amount"`
	} `json:"unpaid"`
}

// payDemo 는 가짜 결제창에서 결과를 고른다. 돌아온 주소의 payment 값을 돌려준다.
func (c *client) payDemo(co checkoutBody, behavior string) string {
	c.t.Helper()
	res, _ := c.form("/demo/pay", url.Values{"orderId": {co.OrderID}, "amount": {strconv.FormatInt(co.Amount, 10)}, "behavior": {behavior}})
	return res.Request.URL.Query().Get("payment")
}

// ③ 핵심 거래를 HTTP 로 지난다: 규칙 시간 값 → 이용 중 예상 요금 → 반납 추가 요금 → 미납 차단 → 미납 결제 → 고장 신고와 환불.
func TestCoreTradeOverHTTP(t *testing.T) {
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
	A := newClient(t, srv.URL)
	A.login("student-a", "pw")
	A.json("POST", "/api/me/consents", map[string]bool{"location": true, "license": true}, http.StatusNoContent, nil)

	if err := a.Query.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	var list struct {
		Rules struct {
			PrepaidMinutes    int `json:"prepaidMinutes"`
			ExtraUnitMinutes  int `json:"extraUnitMinutes"`
			ExtraGraceMinutes int `json:"extraGraceMinutes"`
		} `json:"rules"`
		Devices []struct{ Number string } `json:"devices"`
	}
	A.json("GET", "/api/nearby", nil, http.StatusOK, &list)
	if list.Rules.PrepaidMinutes != 30 || list.Rules.ExtraUnitMinutes != 10 || list.Rules.ExtraGraceMinutes != 5 || len(list.Devices) != 8 {
		t.Fatalf("목록 = %+v", list)
	}

	var rsv checkoutBody
	A.json("POST", "/api/reservations", map[string]string{"deviceId": "dev_k0001"}, http.StatusCreated, &rsv)
	if got := A.payDemo(rsv, "success"); got != "done" {
		t.Fatalf("선결제 = %q", got)
	}
	var me meBody
	A.json("GET", "/api/me/rental", nil, http.StatusOK, &me)
	if me.Rental == nil || me.Rental.DeviceID != "dev_k0001" || me.Unpaid != nil {
		t.Fatalf("확정 = %+v", me)
	}
	A.json("POST", "/api/rentals/start", map[string]string{"code": "K0001"}, http.StatusOK, nil)
	clk.Advance(41*time.Minute + time.Second)
	A.json("GET", "/api/me/rental", nil, http.StatusOK, &me)
	if me.Rental.ElapsedMinutes != 41 || me.Rental.ExpectedExtra != 1000 {
		t.Fatalf("이용 중 = %+v", me.Rental)
	}

	var ret struct {
		Minutes     int   `json:"minutes"`
		ExtraAmount int64 `json:"extraAmount"`
		checkoutBody
	}
	A.json("POST", "/api/rentals/return", map[string]any{"lat": 37.5655, "lng": 126.979, "source": "map"}, http.StatusOK, &ret)
	if ret.Minutes != 41 || ret.ExtraAmount != 1000 || ret.OrderID == "" || ret.Checkout.Kind != "demo" || !strings.HasPrefix(ret.Checkout.URL, "/demo/pay?") {
		t.Fatalf("반납 = %+v", ret)
	}
	// "나중에 결제"를 고르면 미납으로 남고 예약이 막힌다.
	A.json("GET", "/api/me/rental", nil, http.StatusOK, &me)
	if me.Rental != nil || me.Unpaid == nil || me.Unpaid.Amount != 1000 {
		t.Fatalf("미납 = %+v", me)
	}
	var errBody struct{ Code, Message string }
	A.json("POST", "/api/reservations", map[string]string{"deviceId": "dev_b0001"}, http.StatusForbidden, &errBody)
	if errBody.Code != "UNPAID" {
		t.Fatalf("미납인데 예약: %+v", errBody)
	}

	var unpaid checkoutBody
	A.json("POST", "/api/unpaid/pay", nil, http.StatusOK, &unpaid)
	if unpaid.Amount != 1000 || unpaid.Checkout.Kind != "demo" {
		t.Fatalf("미납 결제 = %+v", unpaid)
	}
	if got := A.payDemo(unpaid, "success"); got != "done" {
		t.Fatalf("미납 결제 결과 = %q", got)
	}
	A.json("GET", "/api/me/rental", nil, http.StatusOK, &me)
	if me.Unpaid != nil {
		t.Fatalf("결제 뒤 미납 = %+v", me.Unpaid)
	}
	A.json("POST", "/api/unpaid/pay", nil, http.StatusConflict, &errBody)
	if errBody.Code != "NO_UNPAID" {
		t.Fatalf("미납 없음: %+v", errBody)
	}

	// 이용 전 고장 신고 → 예약 취소, 환불, 목록에서 숨김
	A.json("POST", "/api/reservations", map[string]string{"deviceId": "dev_b0003"}, http.StatusCreated, &rsv)
	if got := A.payDemo(rsv, "success"); got != "done" {
		t.Fatalf("선결제 = %q", got)
	}
	var rep struct {
		Refunded bool `json:"refunded"`
	}
	A.json("POST", "/api/reports", map[string]string{"deviceId": "dev_b0003", "kind": "broken", "memo": "체인이 빠짐"}, http.StatusOK, &rep)
	if !rep.Refunded {
		t.Fatal("이용 전 신고는 환불")
	}
	A.json("POST", "/api/reports", map[string]string{"deviceId": "dev_b0003", "kind": "broken"}, http.StatusForbidden, &errBody)
	if errBody.Code != "NOT_YOUR_DEVICE" {
		t.Fatalf("다시 신고: %+v", errBody)
	}
	A.json("GET", "/api/me/rental", nil, http.StatusOK, &me)
	if me.Rental != nil {
		t.Fatalf("신고 뒤 대여 = %+v", me.Rental)
	}
	if err := a.Query.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	A.json("GET", "/api/nearby", nil, http.StatusOK, &list)
	for _, d := range list.Devices {
		if d.Number == "B0003" {
			t.Fatal("신고한 기기는 목록에서 숨어야 함")
		}
	}
}
