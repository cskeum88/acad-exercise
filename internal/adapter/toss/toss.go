// Package toss 는 결제 포트(internal/port/payment)의 실제 어댑터로, 토스페이먼츠 API 를 부른다.
//
// 결과 판정의 원칙: 승인 결과는 승인·실패·모름 셋이며, 조금이라도 불확실하면 "모름"이다.
// 1분 대사가 주문번호로 토스에 조회해 결정하므로, 돈이 나갔을 수 있는 예약을
// "실패"로 잘못 풀어주는 것보다 "모름"이 안전하다.
// 이 패키지는 도메인 모듈을 import 하지 않고 포트와 표준 라이브러리만 쓴다.
package toss

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	portpay "campusmobility/internal/port/payment"
)

// DefaultBaseURL 은 토스페이먼츠 API 주소다.
const DefaultBaseURL = "https://api.tosspayments.com"

// 응답 본문은 이 크기까지만 읽는다.
const maxBody = 1 << 20

// Config 는 어댑터 설정이다.
type Config struct {
	SecretKey  string       // 시크릿 키. 오류나 로그에 넣지 않는다.
	BaseURL    string       // 비면 DefaultBaseURL
	HTTPClient *http.Client // 비면 자체 타임아웃 없는 클라이언트. 시간 제한은 ctx 로 건다 (승인 60초).
}

// Gateway 는 portpay.Gateway 의 토스페이먼츠 구현이다.
type Gateway struct {
	authHeader string
	baseURL    string
	client     *http.Client
}

var _ portpay.Gateway = (*Gateway)(nil)

// New 는 어댑터를 만든다.
func New(cfg Config) *Gateway {
	base := strings.TrimRight(cfg.BaseURL, "/")
	if base == "" {
		base = DefaultBaseURL
	}
	c := cfg.HTTPClient
	if c == nil {
		c = &http.Client{}
	}
	return &Gateway{
		authHeader: "Basic " + base64.StdEncoding.EncodeToString([]byte(cfg.SecretKey+":")),
		baseURL:    base,
		client:     c,
	}
}

// 결제 상태 (토스 Payment 객체의 status).
const (
	tossDone            = "DONE"
	tossCanceled        = "CANCELED"
	tossPartialCanceled = "PARTIAL_CANCELED"
	tossAborted         = "ABORTED"
	tossExpired         = "EXPIRED"
	tossInProgress      = "IN_PROGRESS"
	tossReady           = "READY"
)

const (
	codeAlreadyProcessed = "ALREADY_PROCESSED_PAYMENT"
	codeNotFoundPayment  = "NOT_FOUND_PAYMENT"
	codeAlreadyCanceled  = "ALREADY_CANCELED_PAYMENT"
	codeAlreadyRefund    = "ALREADY_REFUND_PAYMENT"
)

// approveFailedCodes 는 승인 응답(4xx)에서 "결제가 거절되었거나 더는 승인할 수 없음"이
// 분명한 토스 오류 코드다. 출처: https://docs.tosspayments.com/reference/error-codes (결제 승인).
// 여기에 없는 4xx(INVALID_REQUEST, PROVIDER_ERROR, ALREADY_PROCESSING_REQUEST, 인증키 오류 등)는
// 모름으로 두어 대사가 조회로 결정한다. 토스에는 금액 불일치 전용 코드가 없고 INVALID_REQUEST 로 온다.
var approveFailedCodes = map[string]bool{
	// 카드·계좌 거절, 한도, 잔액
	"REJECT_CARD_PAYMENT":                             true, // 한도 초과 또는 잔액 부족
	"REJECT_CARD_COMPANY":                             true, // 카드사 승인 거절
	"REJECT_ACCOUNT_PAYMENT":                          true, // 잔액 부족
	"REJECT_TOSSPAY_INVALID_ACCOUNT":                  true,
	"INVALID_REJECT_CARD":                             true, // 카드 사용 거절
	"INVALID_STOPPED_CARD":                            true, // 정지된 카드
	"INVALID_CARD_LOST_OR_STOLEN":                     true, // 분실·도난 카드
	"INVALID_CARD_NUMBER":                             true,
	"INVALID_CARD_EXPIRATION":                         true,
	"INVALID_PASSWORD":                                true,
	"FDS_ERROR":                                       true,
	"EXCEED_MAX_DAILY_PAYMENT_COUNT":                  true,
	"EXCEED_MAX_PAYMENT_AMOUNT":                       true,
	"EXCEED_MAX_MONTHLY_PAYMENT_AMOUNT":               true,
	"EXCEED_MAX_AMOUNT":                               true,
	"EXCEED_MAX_ONE_DAY_AMOUNT":                       true,
	"EXCEED_MAX_ONE_DAY_WITHDRAW_AMOUNT":              true,
	"EXCEED_MAX_ONE_TIME_WITHDRAW_AMOUNT":             true,
	"EXCEED_MAX_AUTH_COUNT":                           true,
	"EXCEED_MAX_CARD_INSTALLMENT_PLAN":                true,
	"BELOW_MINIMUM_AMOUNT":                            true,
	"NOT_SUPPORTED_INSTALLMENT_PLAN_CARD_OR_MERCHANT": true,
	"INVALID_CARD_INSTALLMENT_PLAN":                   true,
	"NOT_SUPPORTED_MONTHLY_INSTALLMENT_PLAN":          true,
	"NOT_ALLOWED_POINT_USE":                           true,
	"INVALID_AUTHORIZE_AUTH":                          true,
	"RESTRICTED_TRANSFER_ACCOUNT":                     true,
	"INVALID_ACCOUNT_INFO_RE_REGISTER":                true,
	"NOT_AVAILABLE_BANK":                              true,
	// 결제 세션 만료: 더는 승인할 수 없다.
	"NOT_FOUND_PAYMENT_SESSION": true,
}

// cancelUnknownCodes 는 취소가 진행 중이거나 일시 오류여서 결과를 단정할 수 없는 4xx 코드다.
var cancelUnknownCodes = map[string]bool{
	"IDEMPOTENT_REQUEST_PROCESSING": true,
	"PROVIDER_ERROR":                true,
	"FORBIDDEN_CONSECUTIVE_REQUEST": true,
}

// apiError 는 토스 오류 응답이다. 시크릿 키는 담지 않는다.
type apiError struct {
	Status  int
	Code    string
	Message string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("토스 응답 오류 (HTTP %d, code=%s): %s", e.Status, e.Code, e.Message)
}

type tossBody struct {
	Status  string `json:"status"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// do 는 요청을 보내고 상태 코드와 본문을 돌려준다. 전송 오류는 URL 을 벗기고 원인만 감싼다.
func (g *Gateway) do(ctx context.Context, method, path string, body any, idemKey string) (int, []byte, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, fmt.Errorf("토스 요청 본문 직렬화 실패: %w", err)
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, g.baseURL+path, rd)
	if err != nil {
		return 0, nil, fmt.Errorf("토스 요청 생성 실패: %w", err)
	}
	req.Header.Set("Authorization", g.authHeader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if idemKey != "" {
		req.Header.Set("Idempotency-Key", idemKey)
	}
	resp, err := g.client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return 0, nil, fmt.Errorf("토스 호출 실패 (%s): %w", method, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return resp.StatusCode, nil, fmt.Errorf("토스 응답 읽기 실패 (HTTP %d): %w", resp.StatusCode, err)
	}
	return resp.StatusCode, data, nil
}

// parseError 는 오류 응답 본문에서 code/message 를 꺼낸다. 읽을 수 없어도 오류를 돌려준다.
func parseError(status int, data []byte) *apiError {
	var b tossBody
	_ = json.Unmarshal(data, &b)
	return &apiError{Status: status, Code: b.Code, Message: b.Message}
}

// Approve 는 결제를 승인한다. 금액은 요청의 장부 값 그대로 보낸다.
func (g *Gateway) Approve(ctx context.Context, r portpay.ApproveRequest) (portpay.Outcome, error) {
	status, data, err := g.do(ctx, http.MethodPost, "/v1/payments/confirm", map[string]any{
		"paymentKey": r.PaymentKey,
		"orderId":    r.OrderID,
		"amount":     r.Amount,
	}, r.IdempotencyKey)
	if err != nil {
		return portpay.OutcomeUnknown, err
	}
	if status/100 == 2 {
		var b tossBody
		if err := json.Unmarshal(data, &b); err != nil {
			return portpay.OutcomeUnknown, fmt.Errorf("토스 승인 응답을 해석할 수 없음 (HTTP %d): %w", status, err)
		}
		if b.Status == tossDone {
			return portpay.OutcomeApproved, nil
		}
		return portpay.OutcomeUnknown, fmt.Errorf("토스 승인 응답의 결제 상태가 DONE 이 아님: %q", b.Status)
	}
	ae := parseError(status, data)
	if status/100 == 4 && ae.Code != codeAlreadyProcessed && approveFailedCodes[ae.Code] {
		return portpay.OutcomeFailed, ae
	}
	return portpay.OutcomeUnknown, ae
}

// Lookup 은 주문번호로 결제 상태를 조회한다.
func (g *Gateway) Lookup(ctx context.Context, orderID string) (portpay.TossStatus, error) {
	status, data, err := g.do(ctx, http.MethodGet, "/v1/payments/orders/"+url.PathEscape(orderID), nil, "")
	if err != nil {
		return portpay.StatusUnknown, err
	}
	if status/100 != 2 {
		ae := parseError(status, data)
		if status == http.StatusNotFound && ae.Code == codeNotFoundPayment {
			return portpay.StatusNotFound, nil
		}
		return portpay.StatusUnknown, ae
	}
	var b tossBody
	if err := json.Unmarshal(data, &b); err != nil {
		return portpay.StatusUnknown, fmt.Errorf("토스 조회 응답을 해석할 수 없음 (HTTP %d): %w", status, err)
	}
	switch b.Status {
	case tossDone:
		return portpay.StatusApproved, nil
	case tossCanceled, tossPartialCanceled:
		return portpay.StatusCanceled, nil
	case tossAborted, tossExpired:
		return portpay.StatusFailed, nil
	case tossInProgress:
		return portpay.StatusAuthOnly, nil
	case tossReady:
		return portpay.StatusNotFound, nil // 결제창 인증 전: 승인할 것이 없다
	default:
		return portpay.StatusUnknown, nil
	}
}

// Cancel 은 결제를 취소(환불)한다. OutcomeApproved 는 "취소가 처리됨"이다.
func (g *Gateway) Cancel(ctx context.Context, r portpay.CancelRequest) (portpay.Outcome, error) {
	status, data, err := g.do(ctx, http.MethodPost, "/v1/payments/"+url.PathEscape(r.PaymentKey)+"/cancel", map[string]any{
		"cancelReason": r.Reason,
		"cancelAmount": r.Amount,
	}, r.IdempotencyKey)
	if err != nil {
		return portpay.OutcomeUnknown, err
	}
	if status/100 == 2 {
		return portpay.OutcomeApproved, nil
	}
	ae := parseError(status, data)
	if ae.Code == codeAlreadyCanceled || ae.Code == codeAlreadyRefund {
		return portpay.OutcomeApproved, nil
	}
	if status/100 == 4 && status != http.StatusConflict && status != http.StatusTooManyRequests && !cancelUnknownCodes[ae.Code] {
		return portpay.OutcomeFailed, ae
	}
	return portpay.OutcomeUnknown, ae
}
