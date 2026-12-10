// Package payment 는 결제 포트의 대역이다. 가짜 결제창에서 학생이 고른 결과대로 응답한다.
// "응답 없음"과 "인증만 됨"으로 토스의 응답 유실을 재현한다 (AD-T001, AD-I002).
package payment

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"

	portpay "campusmobility/internal/port/payment"
)

// Behavior 는 가짜 결제창에서 고른 결과다.
type Behavior string

const (
	// Success 는 승인 요청에 바로 승인으로 답한다.
	Success Behavior = "success"
	// Reject 는 승인 요청을 거절한다 (카드 승인 거절).
	Reject Behavior = "reject"
	// NoResponse 는 토스에서는 승인됐지만 응답이 사라진 경우다. 조회하면 승인으로 나온다.
	NoResponse Behavior = "no_response"
	// AuthOnly 는 승인 요청이 토스에 닿지 않은 경우다. 조회하면 "인증만 됨"이고, 다시 요청하면 승인된다.
	AuthOnly Behavior = "auth_only"
	// Down 은 토스 장애다. 승인 응답도 없고 조회도 실패한다.
	Down Behavior = "down"
)

// ErrDown 은 Down 상태의 조회 실패다.
var ErrDown = errors.New("가짜 토스 장애")

type order struct {
	amount     int64
	paymentKey string
	behavior   Behavior
	status     portpay.TossStatus
	charged    int // 실제로 돈이 나간 횟수 (이중 결제 확인용)
}

// Gateway 는 portpay.Gateway 를 구현한다.
type Gateway struct {
	mu     sync.Mutex
	orders map[string]*order
}

var _ portpay.Gateway = (*Gateway)(nil)

// New 는 대역을 만든다.
func New() *Gateway { return &Gateway{orders: map[string]*order{}} }

// Authorize 는 가짜 결제창에서 학생이 결과를 고른 것을 기록하고 paymentKey 를 돌려준다.
// 토스 결제창의 "인증"에 해당한다.
func (g *Gateway) Authorize(orderID string, amount int64, b Behavior) string {
	k := make([]byte, 8)
	_, _ = rand.Read(k)
	key := "fake_" + hex.EncodeToString(k)
	g.mu.Lock()
	defer g.mu.Unlock()
	g.orders[orderID] = &order{amount: amount, paymentKey: key, behavior: b, status: portpay.StatusAuthOnly}
	return key
}

// Charged 는 주문에서 실제로 돈이 나간 횟수다. 이중 결제가 없으면 0 또는 1 이다.
func (g *Gateway) Charged(orderID string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	if o, ok := g.orders[orderID]; ok {
		return o.charged
	}
	return 0
}

func (g *Gateway) Approve(ctx context.Context, r portpay.ApproveRequest) (portpay.Outcome, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	o, ok := g.orders[r.OrderID]
	if !ok || o.paymentKey != r.PaymentKey || o.amount != r.Amount {
		return portpay.OutcomeFailed, nil
	}
	if o.status == portpay.StatusApproved {
		return portpay.OutcomeApproved, nil // 멱등: 이미 승인된 주문은 다시 돈을 받지 않는다
	}
	if o.status == portpay.StatusFailed {
		return portpay.OutcomeFailed, nil
	}
	switch o.behavior {
	case Success:
		o.status, o.charged = portpay.StatusApproved, o.charged+1
		return portpay.OutcomeApproved, nil
	case Reject:
		o.status = portpay.StatusFailed
		return portpay.OutcomeFailed, nil
	case NoResponse:
		o.status, o.charged = portpay.StatusApproved, o.charged+1
		return portpay.OutcomeUnknown, nil
	case AuthOnly:
		o.behavior = Success // 다음 요청은 닿는다
		return portpay.OutcomeUnknown, nil
	default: // Down
		return portpay.OutcomeUnknown, ErrDown
	}
}

func (g *Gateway) Lookup(ctx context.Context, orderID string) (portpay.TossStatus, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	o, ok := g.orders[orderID]
	if !ok {
		return portpay.StatusNotFound, nil
	}
	if o.behavior == Down {
		return portpay.StatusUnknown, ErrDown
	}
	return o.status, nil
}

func (g *Gateway) Cancel(ctx context.Context, r portpay.CancelRequest) (portpay.Outcome, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, o := range g.orders {
		if o.paymentKey == r.PaymentKey {
			if o.status == portpay.StatusApproved {
				o.status = portpay.StatusCanceled
			}
			return portpay.OutcomeApproved, nil
		}
	}
	return portpay.OutcomeFailed, nil
}
