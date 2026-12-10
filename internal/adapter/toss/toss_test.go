package toss

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	portpay "campusmobility/internal/port/payment"
)

const testKey = "test_sk_dummy"

type captured struct {
	method, rawPath, auth, idem, ctype string
	hasIdem                            bool
	body                               map[string]any
}

func serve(t *testing.T, status int, resp string) (*Gateway, *captured) {
	t.Helper()
	c := &captured{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.method, c.rawPath = r.Method, r.URL.EscapedPath()
		c.auth, c.ctype = r.Header.Get("Authorization"), r.Header.Get("Content-Type")
		_, c.hasIdem = r.Header["Idempotency-Key"]
		c.idem = r.Header.Get("Idempotency-Key")
		b, _ := io.ReadAll(r.Body)
		if len(b) > 0 {
			_ = json.Unmarshal(b, &c.body)
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, resp)
	}))
	t.Cleanup(srv.Close)
	return New(Config{SecretKey: testKey, BaseURL: srv.URL}), c
}

func TestApproveRequestShape(t *testing.T) {
	g, c := serve(t, 200, `{"status":"DONE"}`)
	out, err := g.Approve(context.Background(), portpay.ApproveRequest{OrderID: "ord-1", PaymentKey: "pk", Amount: 1500, IdempotencyKey: "attempt-1"})
	if err != nil || out != portpay.OutcomeApproved {
		t.Fatalf("out=%v err=%v", out, err)
	}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte(testKey+":"))
	if c.method != "POST" || c.rawPath != "/v1/payments/confirm" || c.auth != want || c.idem != "attempt-1" || c.ctype != "application/json" {
		t.Fatalf("요청 불일치: %+v", c)
	}
	if c.body["paymentKey"] != "pk" || c.body["orderId"] != "ord-1" || c.body["amount"] != float64(1500) || len(c.body) != 3 {
		t.Fatalf("본문 불일치: %v", c.body)
	}
}

func TestLookupRequestShape(t *testing.T) {
	g, c := serve(t, 200, `{"status":"DONE"}`)
	if _, err := g.Lookup(context.Background(), "a/b c?d"); err != nil {
		t.Fatal(err)
	}
	if c.method != "GET" || c.rawPath != "/v1/payments/orders/a%2Fb%20c%3Fd" || c.hasIdem || c.auth == "" {
		t.Fatalf("요청 불일치: %+v", c)
	}
}

func TestCancelRequestShape(t *testing.T) {
	g, c := serve(t, 200, `{"status":"CANCELED"}`)
	out, err := g.Cancel(context.Background(), portpay.CancelRequest{PaymentKey: "pk/1", Amount: 700, Reason: "단순 변심", IdempotencyKey: "refund-1"})
	if err != nil || out != portpay.OutcomeApproved {
		t.Fatalf("out=%v err=%v", out, err)
	}
	if c.method != "POST" || c.rawPath != "/v1/payments/pk%2F1/cancel" || c.idem != "refund-1" {
		t.Fatalf("요청 불일치: %+v", c)
	}
	if c.body["cancelReason"] != "단순 변심" || c.body["cancelAmount"] != float64(700) {
		t.Fatalf("본문 불일치: %v", c.body)
	}
}

func TestApproveMapping(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   portpay.Outcome
		wantEr bool
	}{
		{"DONE", 200, `{"status":"DONE"}`, portpay.OutcomeApproved, false},
		{"다른 상태", 200, `{"status":"IN_PROGRESS"}`, portpay.OutcomeUnknown, true},
		{"카드 거절", 403, `{"code":"REJECT_CARD_PAYMENT","message":"한도"}`, portpay.OutcomeFailed, true},
		{"카드사 거절", 403, `{"code":"REJECT_CARD_COMPANY","message":"x"}`, portpay.OutcomeFailed, true},
		{"잘못된 카드", 400, `{"code":"INVALID_CARD_NUMBER","message":"x"}`, portpay.OutcomeFailed, true},
		{"세션 만료", 404, `{"code":"NOT_FOUND_PAYMENT_SESSION","message":"x"}`, portpay.OutcomeFailed, true},
		{"이미 처리됨", 400, `{"code":"ALREADY_PROCESSED_PAYMENT","message":"x"}`, portpay.OutcomeUnknown, true},
		{"처리 중", 400, `{"code":"ALREADY_PROCESSING_REQUEST","message":"x"}`, portpay.OutcomeUnknown, true},
		{"일반 요청 오류", 400, `{"code":"INVALID_REQUEST","message":"x"}`, portpay.OutcomeUnknown, true},
		{"멱등 처리 중 409", 409, `{"code":"IDEMPOTENT_REQUEST_PROCESSING","message":"x"}`, portpay.OutcomeUnknown, true},
		{"5xx", 500, `{"code":"FAILED_INTERNAL_SYSTEM_PROCESSING","message":"x"}`, portpay.OutcomeUnknown, true},
		{"5xx 본문 없음", 502, ``, portpay.OutcomeUnknown, true},
		{"깨진 JSON", 200, `{not json`, portpay.OutcomeUnknown, true},
		{"깨진 오류 JSON 4xx", 400, `<html>`, portpay.OutcomeUnknown, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g, _ := serve(t, tc.status, tc.body)
			out, err := g.Approve(context.Background(), portpay.ApproveRequest{OrderID: "o", PaymentKey: "k", Amount: 1})
			if out != tc.want || (err != nil) != tc.wantEr {
				t.Fatalf("out=%v err=%v", out, err)
			}
			if err != nil && strings.Contains(err.Error(), testKey) {
				t.Fatal("오류에 시크릿 키가 있음")
			}
		})
	}
}

func TestLookupMapping(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   portpay.TossStatus
		wantEr bool
	}{
		{"DONE", 200, `{"status":"DONE"}`, portpay.StatusApproved, false},
		{"CANCELED", 200, `{"status":"CANCELED"}`, portpay.StatusCanceled, false},
		{"PARTIAL_CANCELED", 200, `{"status":"PARTIAL_CANCELED"}`, portpay.StatusCanceled, false},
		{"ABORTED", 200, `{"status":"ABORTED"}`, portpay.StatusFailed, false},
		{"EXPIRED", 200, `{"status":"EXPIRED"}`, portpay.StatusFailed, false},
		{"IN_PROGRESS", 200, `{"status":"IN_PROGRESS"}`, portpay.StatusAuthOnly, false},
		{"READY", 200, `{"status":"READY"}`, portpay.StatusNotFound, false},
		{"입금 대기", 200, `{"status":"WAITING_FOR_DEPOSIT"}`, portpay.StatusUnknown, false},
		{"404 결제 없음", 404, `{"code":"NOT_FOUND_PAYMENT","message":"x"}`, portpay.StatusNotFound, false},
		{"404 다른 코드", 404, `{"code":"NOT_FOUND","message":"x"}`, portpay.StatusUnknown, true},
		{"401", 401, `{"code":"UNAUTHORIZED_KEY","message":"x"}`, portpay.StatusUnknown, true},
		{"5xx", 500, `{"code":"FAILED_PAYMENT_INTERNAL_SYSTEM_PROCESSING","message":"x"}`, portpay.StatusUnknown, true},
		{"깨진 JSON", 200, `oops`, portpay.StatusUnknown, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g, _ := serve(t, tc.status, tc.body)
			got, err := g.Lookup(context.Background(), "o-1234")
			if got != tc.want || (err != nil) != tc.wantEr {
				t.Fatalf("got=%v err=%v", got, err)
			}
		})
	}
}

func TestCancelMapping(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   portpay.Outcome
		wantEr bool
	}{
		{"성공", 200, `{"status":"CANCELED"}`, portpay.OutcomeApproved, false},
		{"이미 취소", 400, `{"code":"ALREADY_CANCELED_PAYMENT","message":"x"}`, portpay.OutcomeApproved, false},
		{"취소 불가", 403, `{"code":"NOT_CANCELABLE_PAYMENT","message":"불가"}`, portpay.OutcomeFailed, true},
		{"일반 4xx", 400, `{"code":"INVALID_REQUEST","message":"x"}`, portpay.OutcomeFailed, true},
		{"멱등 처리 중", 409, `{"code":"IDEMPOTENT_REQUEST_PROCESSING","message":"x"}`, portpay.OutcomeUnknown, true},
		{"일시 오류", 400, `{"code":"PROVIDER_ERROR","message":"x"}`, portpay.OutcomeUnknown, true},
		{"5xx", 500, `{"code":"FAILED_REFUND_PROCESS","message":"x"}`, portpay.OutcomeUnknown, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g, _ := serve(t, tc.status, tc.body)
			out, err := g.Cancel(context.Background(), portpay.CancelRequest{PaymentKey: "k", Amount: 1, Reason: "r", IdempotencyKey: "i"})
			if out != tc.want || (err != nil) != tc.wantEr {
				t.Fatalf("out=%v err=%v", out, err)
			}
			if tc.want == portpay.OutcomeFailed && !strings.Contains(err.Error(), "code=") {
				t.Fatalf("오류에 code 없음: %v", err)
			}
		})
	}
}

func TestTimeoutIsUnknown(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)
	g := New(Config{SecretKey: testKey, BaseURL: srv.URL})

	short := func() (context.Context, context.CancelFunc) {
		return context.WithTimeout(context.Background(), 50*time.Millisecond)
	}
	ctx, cancel := short()
	defer cancel()
	if out, err := g.Approve(ctx, portpay.ApproveRequest{OrderID: "o", PaymentKey: "k", Amount: 1}); out != portpay.OutcomeUnknown || err == nil {
		t.Fatalf("approve out=%v err=%v", out, err)
	}
	ctx2, cancel2 := short()
	defer cancel2()
	if st, err := g.Lookup(ctx2, "o-1234"); st != portpay.StatusUnknown || err == nil {
		t.Fatalf("lookup st=%v err=%v", st, err)
	}
	ctx3, cancel3 := short()
	defer cancel3()
	if out, err := g.Cancel(ctx3, portpay.CancelRequest{PaymentKey: "k"}); out != portpay.OutcomeUnknown || err == nil {
		t.Fatalf("cancel out=%v err=%v", out, err)
	}
}

func TestConnectionRefusedIsUnknown(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	g := New(Config{SecretKey: testKey, BaseURL: "http://" + addr})
	ctx := context.Background()
	if out, err := g.Approve(ctx, portpay.ApproveRequest{}); out != portpay.OutcomeUnknown || err == nil {
		t.Fatalf("approve out=%v err=%v", out, err)
	}
	if st, err := g.Lookup(ctx, "o-1234"); st != portpay.StatusUnknown || err == nil {
		t.Fatalf("lookup st=%v err=%v", st, err)
	}
	if out, err := g.Cancel(ctx, portpay.CancelRequest{}); out != portpay.OutcomeUnknown || err == nil {
		t.Fatalf("cancel out=%v err=%v", out, err)
	}
}

func TestDefaults(t *testing.T) {
	g := New(Config{SecretKey: "k"})
	if g.baseURL != DefaultBaseURL || g.client == nil || g.client.Timeout != 0 {
		t.Fatalf("기본값 불일치: %+v", g)
	}
}

// 실제 토스 서버를 부르는 선택 테스트. TOSS_SECRET_KEY 가 있을 때만 실행한다.
func TestLiveLookupNotFound(t *testing.T) {
	key := os.Getenv("TOSS_SECRET_KEY")
	if key == "" {
		t.Skip("TOSS_SECRET_KEY 환경변수가 없어 실제 토스 호출 테스트를 건너뜀")
	}
	g := New(Config{SecretKey: key})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	id := "nonexistent-" + time.Now().Format("20060102150405.000000000")
	id = strings.ReplaceAll(id, ".", "-")
	st, err := g.Lookup(ctx, id)
	if err != nil || st != portpay.StatusNotFound {
		t.Fatalf("st=%v err=%v", st, err)
	}
}
