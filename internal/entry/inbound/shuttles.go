package inbound

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"campusmobility/internal/shuttle"
)

// Shuttles 는 셔틀 단말이 보내는 위치를 받는다 (F23, 3.6).
type Shuttles struct {
	Shuttle *shuttle.Module
}

// Register 는 POST /ingest/shuttles 를 등록한다.
func (s *Shuttles) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /ingest/shuttles", s.ingest)
}

// ingest 는 Authorization: Bearer {단말 키} 를 확인하고 최신 위치를 저장한다. 키가 틀리면 401 로 거부하고 기록한다.
func (s *Shuttles) ingest(w http.ResponseWriter, r *http.Request) {
	key, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	var body struct {
		Lat    float64   `json:"lat"`
		Lng    float64   `json:"lng"`
		SentAt time.Time `json:"sentAt"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&body); err != nil {
		writeCode(w, http.StatusBadRequest, "BAD_REQUEST", "위치 형식이 올바르지 않음")
		return
	}
	if !ok {
		key = ""
	}
	err := s.Shuttle.Receive(r.Context(), strings.TrimSpace(key), body.Lat, body.Lng, body.SentAt)
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, shuttle.ErrUnknownDevice):
		slog.Warn("등록되지 않은 셔틀 단말 거부", "ip", r.Header.Get("X-Forwarded-For"), "remote", r.RemoteAddr)
		writeCode(w, http.StatusUnauthorized, "UNKNOWN_DEVICE", "등록되지 않은 단말")
	case errors.Is(err, shuttle.ErrBadPosition):
		writeCode(w, http.StatusBadRequest, "BAD_REQUEST", "위치 값이 올바르지 않음")
	default:
		slog.Error("셔틀 위치 저장 실패", "err", err)
		writeCode(w, http.StatusInternalServerError, "INTERNAL", "잠시 후 다시 보내 주세요")
	}
}

func writeCode(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"code": code, "message": message})
}
