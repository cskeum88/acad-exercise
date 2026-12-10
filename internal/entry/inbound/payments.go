// Package inbound 는 외부가 시스템을 부르는 입구다. 결제창 리다이렉트를 받는다.
// TODO(②): 토스 웹훅(신호로만 쓰고 결과는 조회), TODO(④): 셔틀 위치 수신.
package inbound

import (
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
