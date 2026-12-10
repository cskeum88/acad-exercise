// Package api 는 학생 화면이 부르는 HTTP API 다 (implementation-plan.md 3.5).
package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"campusmobility/internal/entry/authmw"
	"campusmobility/internal/payment"
	"campusmobility/internal/query"
	"campusmobility/internal/rental"
	"campusmobility/internal/user"
)

// API 는 학생용 HTTP API 다.
type API struct {
	Rentals  *rental.Module
	Payments *payment.Module
	Users    *user.Module
	Query    *query.Module
	Sessions *authmw.Manager
}

// Register 는 /api/ 아래 경로를 등록한다. 모두 로그인이 필요하다.
func (a *API) Register(mux *http.ServeMux) {
	auth := a.Sessions.RequireUser
	mux.Handle("GET /api/nearby", auth(http.HandlerFunc(a.nearby)))
	mux.Handle("GET /api/me/rental", auth(http.HandlerFunc(a.myRental)))
	mux.Handle("POST /api/me/consents", auth(http.HandlerFunc(a.consents)))
	mux.Handle("POST /api/reservations", auth(http.HandlerFunc(a.reserve)))
	mux.Handle("POST /api/rentals/start", auth(http.HandlerFunc(a.start)))
	mux.Handle("POST /api/rentals/return", auth(http.HandlerFunc(a.ret)))
	mux.Handle("POST /api/reports", auth(http.HandlerFunc(a.report)))
	mux.Handle("POST /api/unpaid/pay", auth(http.HandlerFunc(a.payUnpaid)))
}

type apiError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

var statusByCode = map[string]int{
	"DEVICE_TAKEN": http.StatusConflict, "ALREADY_ACTIVE": http.StatusConflict, "DEVICE_UNAVAILABLE": http.StatusConflict,
	"NO_RESERVATION": http.StatusConflict, "WRONG_DEVICE": http.StatusBadRequest, "HOLD_EXPIRED": http.StatusConflict,
	"NOT_IN_USE": http.StatusConflict, "BAD_REQUEST": http.StatusBadRequest,
	"NO_CONSENT": http.StatusForbidden, "LICENSE_REQUIRED": http.StatusForbidden, "UNPAID": http.StatusForbidden,
	"NOT_YOUR_DEVICE": http.StatusForbidden, "NO_UNPAID": http.StatusConflict, "PAYMENT_IN_PROGRESS": http.StatusConflict,
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, r *http.Request, err error) {
	var coded interface {
		Code() string
		Message() string
	}
	if errors.As(err, &coded) {
		status, ok := statusByCode[coded.Code()]
		if !ok {
			status = http.StatusBadRequest
		}
		writeJSON(w, status, apiError{coded.Code(), coded.Message()})
		return
	}
	slog.Error("요청 처리 실패", "path", r.URL.Path, "err", err)
	writeJSON(w, http.StatusInternalServerError, apiError{"INTERNAL", "잠시 후 다시 시도해 주세요"})
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{"BAD_REQUEST", "요청 형식이 올바르지 않아요"})
		return false
	}
	return true
}

func userID(r *http.Request) string {
	s, _ := authmw.FromContext(r.Context())
	return s.UserID
}

// nearby 는 조회 모듈의 메모리 목록만 돌려준다. DB 를 부르지 않는다 (원칙 4).
func (a *API) nearby(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.Query.Nearby())
}

type rentalJSON struct {
	ID             string     `json:"id"`
	Status         string     `json:"status"`
	DeviceID       string     `json:"deviceId"`
	DeviceNumber   string     `json:"deviceNumber"`
	Kind           string     `json:"kind"`
	PayDeadline    time.Time  `json:"payDeadline"`
	HoldUntil      *time.Time `json:"holdUntil"`
	StartedAt      *time.Time `json:"startedAt"`
	ElapsedMinutes int        `json:"elapsedMinutes"`
	ExpectedExtra  int64      `json:"expectedExtra"`
}

func (a *API) myRental(w http.ResponseWriter, r *http.Request) {
	v, err := a.Rentals.MyRental(r.Context(), userID(r))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	unpaid, err := a.Payments.UnpaidAmount(r.Context(), userID(r))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	body := map[string]any{"rental": nil, "unpaid": nil}
	if v != nil {
		body["rental"] = rentalJSON{v.ID, v.Status, v.DeviceID, v.DeviceNumber, v.Kind, v.PayDeadline.UTC(),
			utcPtr(v.HoldUntil), utcPtr(v.StartedAt), v.ElapsedMinutes, v.ExpectedExtra}
	}
	if unpaid > 0 {
		body["unpaid"] = map[string]any{"amount": unpaid}
	}
	writeJSON(w, http.StatusOK, body)
}

func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

// consents 는 위치정보 이용 동의와 면허 확인을 기록한다 (F02, F29). 보낸 항목은 true 여야 한다.
func (a *API) consents(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Location *bool `json:"location"`
		License  *bool `json:"license"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	location, license := req.Location != nil, req.License != nil
	if (!location && !license) || (location && !*req.Location) || (license && !*req.License) {
		writeJSON(w, http.StatusBadRequest, apiError{"BAD_REQUEST", "동의할 항목을 true 로 보내 주세요"})
		return
	}
	if err := a.Users.RecordConsents(r.Context(), userID(r), location, license); err != nil {
		writeErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) reserve(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DeviceID string `json:"deviceId"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	res, err := a.Rentals.Reserve(r.Context(), userID(r), req.DeviceID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"rentalId": res.RentalID, "orderId": res.Checkout.OrderID, "orderName": res.Checkout.OrderName,
		"amount": res.Checkout.Amount, "payDeadline": res.PayDeadline.UTC(), "checkout": checkoutJSON(res.Checkout),
	})
}

// checkoutJSON 은 결제창을 여는 값이다: 가짜 결제면 주소, 토스면 클라이언트 키.
func checkoutJSON(c payment.Checkout) map[string]any {
	co := map[string]any{"kind": c.Kind}
	if c.URL != "" {
		co["url"] = c.URL
	}
	if c.ClientKey != "" {
		co["clientKey"] = c.ClientKey
	}
	return co
}

func (a *API) start(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code string `json:"code"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	at, err := a.Rentals.Start(r.Context(), userID(r), req.Code)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"startedAt": at.UTC()})
}

func (a *API) ret(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Lat    float64 `json:"lat"`
		Lng    float64 `json:"lng"`
		Source string  `json:"source"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	res, err := a.Rentals.Return(r.Context(), userID(r), req.Lat, req.Lng, req.Source)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	body := map[string]any{"minutes": res.Minutes, "extraAmount": res.ExtraAmount}
	if res.Checkout != nil {
		body["orderId"] = res.Checkout.OrderID
		body["checkout"] = checkoutJSON(*res.Checkout)
	}
	writeJSON(w, http.StatusOK, body)
}

func (a *API) report(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DeviceID string `json:"deviceId"`
		Kind     string `json:"kind"`
		Memo     string `json:"memo"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	refunded, err := a.Rentals.Report(r.Context(), userID(r), req.DeviceID, req.Kind, req.Memo)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"refunded": refunded})
}

func (a *API) payUnpaid(w http.ResponseWriter, r *http.Request) {
	co, err := a.Payments.PayUnpaid(r.Context(), userID(r))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"orderId": co.OrderID, "amount": co.Amount, "checkout": checkoutJSON(co),
	})
}
