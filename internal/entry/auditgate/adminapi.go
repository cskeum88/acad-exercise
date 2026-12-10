package auditgate

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"campusmobility/internal/admin"
)

// 관리자 API (implementation-plan.md 3.5 "관리자 API의 주고받는 값"). 관리 모듈로 가는 유일한 길이라 여기 둔다 (의존 규칙 5).
// 이 핸들러는 Gate.Wrap 뒤에만 붙인다: 기록과 관리자 확인은 Wrap 이 이미 마쳤다.

// AdminRoutes 는 /api/admin/ 아래 요청을 관리 모듈로 넘기는 핸들러다.
func AdminRoutes(m *admin.Module) http.Handler {
	h := &adminAPI{m: m}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/admin/dashboard", h.dashboard)
	mux.HandleFunc("GET /api/admin/devices", h.devices)
	mux.HandleFunc("POST /api/admin/devices", h.registerDevice)
	mux.HandleFunc("PUT /api/admin/devices/{id}/location", h.setLocation)
	mux.HandleFunc("PUT /api/admin/devices/{id}/status", h.setStatus)
	mux.HandleFunc("GET /api/admin/rentals/overdue", h.overdue)
	mux.HandleFunc("POST /api/admin/rentals/{id}/force-end", h.forceEnd)
	mux.HandleFunc("GET /api/admin/payments/needs-review", h.needsReview)
	mux.HandleFunc("POST /api/admin/payments/{id}/resolve", h.resolveAttempt)
	mux.HandleFunc("POST /api/admin/refunds/{id}/resolve", h.resolveRefund)
	mux.HandleFunc("GET /api/admin/rules", h.rules)
	mux.HandleFunc("GET /api/admin/incidents/affected", h.affected)
	mux.HandleFunc("/api/admin/", func(w http.ResponseWriter, r *http.Request) {
		writeErr(w, http.StatusNotFound, "NOT_FOUND", "없는 관리자 기능이에요")
	})
	return mux
}

type adminAPI struct {
	m *admin.Module
}

var adminStatusByCode = map[string]int{
	"BAD_REQUEST": http.StatusBadRequest, "DEVICE_NOT_FOUND": http.StatusNotFound, "DEVICE_BUSY": http.StatusConflict,
	"NOT_IN_USE": http.StatusConflict, "NOT_NEEDS_REVIEW": http.StatusConflict,
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func badRequest(w http.ResponseWriter) {
	writeErr(w, http.StatusBadRequest, "BAD_REQUEST", "요청 값이 올바르지 않아요")
}

// fail 은 모듈 오류를 응답으로 바꾼다. 코드가 있는 오류는 그 코드로, 나머지는 500 으로 답한다.
func fail(w http.ResponseWriter, r *http.Request, err error) {
	var coded interface {
		Code() string
		Message() string
	}
	if errors.As(err, &coded) {
		status, ok := adminStatusByCode[coded.Code()]
		if !ok {
			status = http.StatusBadRequest
		}
		writeJSON(w, status, map[string]string{"code": coded.Code(), "message": coded.Message()})
		return
	}
	if errors.Is(err, admin.ErrBadRange) {
		badRequest(w)
		return
	}
	slog.Error("관리자 요청 처리 실패", "path", r.URL.Path, "err", err)
	writeErr(w, http.StatusInternalServerError, "INTERNAL", "잠시 후 다시 시도해 주세요")
}

func readBody(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		badRequest(w)
		return false
	}
	return true
}

type latLng struct {
	Lat *float64 `json:"lat"`
	Lng *float64 `json:"lng"`
}

func (p latLng) ok() bool { return p.Lat != nil && p.Lng != nil }

func (h *adminAPI) dashboard(w http.ResponseWriter, r *http.Request) {
	d, err := h.m.Dashboard(r.Context())
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (h *adminAPI) devices(w http.ResponseWriter, r *http.Request) {
	list, err := h.m.Devices(r.Context())
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": list})
}

func (h *adminAPI) registerDevice(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Kind string `json:"kind"`
		latLng
	}
	if !readBody(w, r, &body) {
		return
	}
	if !body.ok() {
		badRequest(w)
		return
	}
	d, err := h.m.RegisterDevice(r.Context(), body.Kind, *body.Lat, *body.Lng)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, d)
}

func (h *adminAPI) setLocation(w http.ResponseWriter, r *http.Request) {
	var body latLng
	if !readBody(w, r, &body) {
		return
	}
	if !body.ok() {
		badRequest(w)
		return
	}
	if err := h.m.SetLocation(r.Context(), r.PathValue("id"), *body.Lat, *body.Lng); err != nil {
		fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *adminAPI) setStatus(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Status string `json:"status"`
	}
	if !readBody(w, r, &body) {
		return
	}
	if err := h.m.SetStatus(r.Context(), r.PathValue("id"), body.Status); err != nil {
		fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *adminAPI) overdue(w http.ResponseWriter, r *http.Request) {
	list, err := h.m.Overdue(r.Context())
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rentals": list})
}

func (h *adminAPI) forceEnd(w http.ResponseWriter, r *http.Request) {
	var body latLng
	if !readBody(w, r, &body) {
		return
	}
	if !body.ok() {
		badRequest(w)
		return
	}
	res, err := h.m.ForceEnd(r.Context(), r.PathValue("id"), *body.Lat, *body.Lng)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"minutes": res.Minutes, "extraAmount": res.ExtraAmount})
}

func (h *adminAPI) needsReview(w http.ResponseWriter, r *http.Request) {
	l, err := h.m.NeedsReview(r.Context())
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, l)
}

func (h *adminAPI) resolveAttempt(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Result string `json:"result"`
	}
	if !readBody(w, r, &body) {
		return
	}
	if body.Result != "approved" && body.Result != "failed" {
		badRequest(w)
		return
	}
	if err := h.m.ResolveAttempt(r.Context(), r.PathValue("id"), body.Result == "approved"); err != nil {
		fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *adminAPI) resolveRefund(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Result string `json:"result"`
	}
	if !readBody(w, r, &body) {
		return
	}
	if body.Result != "done" && body.Result != "retry" {
		badRequest(w)
		return
	}
	if err := h.m.ResolveRefund(r.Context(), r.PathValue("id"), body.Result == "done"); err != nil {
		fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *adminAPI) rules(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.m.Rules())
}

func (h *adminAPI) affected(w http.ResponseWriter, r *http.Request) {
	from, err1 := time.Parse(time.RFC3339, r.URL.Query().Get("from"))
	to, err2 := time.Parse(time.RFC3339, r.URL.Query().Get("to"))
	if err1 != nil || err2 != nil {
		badRequest(w)
		return
	}
	list, err := h.m.Affected(r.Context(), from, to)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"students": list})
}
