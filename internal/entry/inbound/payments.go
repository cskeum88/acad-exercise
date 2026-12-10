// Package inbound 는 외부가 시스템을 부르는 입구다. 결제창 리다이렉트와 토스 웹훅을 받는다.
// TODO(④): 셔틀 위치 수신.
package inbound

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strconv"

	"campusmobility/internal/payment"
)

// Payments 는 결제창에서 돌아오는 요청을 처리한다.
type Payments struct {
	Payment *payment.Module
}

// Register 는 /payments/success 와 /payments/fail 을 등록한다.
func (p *Payments) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /payments/success", p.success)
	mux.HandleFunc("GET /payments/fail", p.fail)
	mux.HandleFunc("POST /webhooks/toss", p.webhook)
}

// webhook 은 토스 웹훅을 신호로만 쓴다. 본문에서 주문번호만 꺼내 토스에 다시 조회하게 하고, 항상 200 으로 답한다.
// 본문의 상태·금액은 믿지 않는다 (원칙 14). 결제 상태 변경 이벤트는 data.orderId, 그 밖의 형식은 orderId 를 본다.
func (p *Payments) webhook(w http.ResponseWriter, r *http.Request) {
	var body struct {
		OrderID string `json:"orderId"`
		Data    struct {
			OrderID string `json:"orderId"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&body); err != nil {
		slog.Warn("토스 웹훅 본문을 읽지 못함", "err", err)
	}
	orderID := body.Data.OrderID
	if orderID == "" {
		orderID = body.OrderID
	}
	p.Payment.Signal(orderID)
	w.WriteHeader(http.StatusOK)
}

// success 는 장부 금액으로 승인을 요청한다. 5초 안에 끝나면 결과로, 아니면 "결제 확인 중"으로 보낸다.
func (p *Payments) success(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	amount, err := strconv.ParseInt(q.Get("amount"), 10, 64)
	if err != nil {
		amount = -1 // 장부와 맞지 않으므로 승인하지 않는다
	}
	res, err := p.Payment.ConfirmRedirect(r.Context(), q.Get("orderId"), q.Get("paymentKey"), amount)
	if err != nil {
		slog.Error("결제 확인 실패", "orderId", q.Get("orderId"), "err", err)
		res = payment.ResultPending // 대사가 확정한다
	}
	http.Redirect(w, r, "/?payment="+string(res), http.StatusFound)
}

func (p *Payments) fail(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if err := p.Payment.FailRedirect(r.Context(), q.Get("orderId"), q.Get("code")); err != nil {
		slog.Error("결제 실패 기록 실패", "orderId", q.Get("orderId"), "err", err)
	}
	http.Redirect(w, r, "/?payment=failed", http.StatusFound)
}
