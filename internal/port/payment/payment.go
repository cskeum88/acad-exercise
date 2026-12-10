// Package payment 는 결제 포트다. 실제는 토스페이먼츠, 대역은 가짜 결제창이다
// (implementation-plan.md 3.2, architecture.md C4).
package payment

import "context"

// Outcome 은 승인·취소 요청의 결과다. 응답이 사라지거나 시간이 지나면 "unknown" 이다.
type Outcome string

const (
	OutcomeApproved Outcome = "approved"
	OutcomeFailed   Outcome = "failed"
	OutcomeUnknown  Outcome = "unknown"
)

// TossStatus 는 주문번호로 조회한 결제 상태다.
type TossStatus string

const (
	StatusApproved TossStatus = "approved"
	StatusFailed   TossStatus = "failed"
	StatusAuthOnly TossStatus = "auth_only" // 결제창 인증만 되고 승인 전
	StatusNotFound TossStatus = "not_found"
	StatusCanceled TossStatus = "canceled"
	StatusUnknown  TossStatus = "unknown"
)

// ApproveRequest 의 금액은 장부의 값이다. 브라우저가 보낸 값을 쓰지 않는다 (원칙 13).
type ApproveRequest struct {
	OrderID        string
	PaymentKey     string
	Amount         int64
	IdempotencyKey string // 결제 시도 ID
}

// CancelRequest 는 환불 요청이다.
type CancelRequest struct {
	PaymentKey     string
	Amount         int64
	Reason         string
	IdempotencyKey string // 환불 요청 ID
}

// Gateway 는 결제 대행사와 통신한다. 시간 제한(60초)은 부르는 쪽이 ctx 로 건다.
// Cancel 의 OutcomeApproved 는 "취소가 처리됨"을 뜻한다.
type Gateway interface {
	Approve(ctx context.Context, r ApproveRequest) (Outcome, error)
	Lookup(ctx context.Context, orderID string) (TossStatus, error)
	Cancel(ctx context.Context, r CancelRequest) (Outcome, error)
}
