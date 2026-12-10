// shuttle-sim 은 시연용 셔틀 단말 시뮬레이터다 (implementation-plan.md 3.6).
// 시연용 순환 노선을 일정한 속도로 돌며 SHUTTLE_EVERY 마다 위치를 보낸다. 실제 단말과 같은 방식(키를 Authorization 헤더에)으로
// 보내므로 실제 단말로 바꿔도 서버는 그대로다. `docker compose stop shuttle-sim` 으로 끊김(위치 정보 지연)을 시연한다.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"campusmobility/internal/shuttle"
)

// aliveFile 은 마지막으로 위치를 보내는 데 성공한 시각을 남기는 파일이다. 컨테이너 상태 확인이 본다.
const aliveFile = "/tmp/shuttle-sim-ok"

func main() {
	// 컨테이너 상태 확인용: 15초 안에 보내는 데 성공했으면 정상이다.
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		if st, err := os.Stat(aliveFile); err == nil && time.Since(st.ModTime()) < 15*time.Second {
			os.Exit(0)
		}
		os.Exit(1)
	}
	url := env("SHUTTLE_URL", "http://localhost:8080/ingest/shuttles")
	key := os.Getenv("SHUTTLE_KEY")
	every, err := time.ParseDuration(env("SHUTTLE_EVERY", "3s"))
	speed, err2 := strconv.ParseFloat(env("SHUTTLE_SPEED_M_PER_MIN", "250"), 64)
	if key == "" || err != nil || err2 != nil || every <= 0 || speed <= 0 {
		slog.Error("SHUTTLE_KEY 가 필요하고, SHUTTLE_EVERY 와 SHUTTLE_SPEED_M_PER_MIN 은 양수여야 합니다")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	route := newPath(shuttle.DemoRoute.Stops)
	client := &http.Client{Timeout: 5 * time.Second}
	start := time.Now()
	ok := false
	slog.Info("셔틀 시뮬레이터 시작", "route", shuttle.DemoRoute.ID, "loopMeters", math.Round(route.total), "every", every)
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		lat, lng := route.at(time.Since(start).Minutes() * speed)
		err := send(ctx, client, url, key, lat, lng)
		switch {
		case err != nil:
			slog.Warn("위치를 보내지 못함", "err", err)
			ok = false
		case !ok:
			slog.Info("위치를 보내는 중", "lat", lat, "lng", lng)
			ok = true
		}
		if err == nil {
			_ = os.WriteFile(aliveFile, nil, 0o600)
			now := time.Now()
			_ = os.Chtimes(aliveFile, now, now)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func send(ctx context.Context, c *http.Client, url, key string, lat, lng float64) error {
	body, _ := json.Marshal(map[string]any{"lat": lat, "lng": lng, "sentAt": time.Now().UTC()})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	res, err := c.Do(req)
	if err != nil {
		return err
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		return fmt.Errorf("서버 응답 %d", res.StatusCode)
	}
	return nil
}

// path 는 정류장을 순서대로 이은 순환선이다. 거리는 미터다.
type path struct {
	stops []shuttle.Stop
	cum   []float64 // 각 정류장까지 누적 거리
	total float64
}

func newPath(stops []shuttle.Stop) path {
	p := path{stops: stops, cum: make([]float64, len(stops))}
	for i := range stops {
		p.cum[i] = p.total
		p.total += meters(stops[i], stops[(i+1)%len(stops)])
	}
	return p
}

// at 은 출발점에서 d 미터 간 위치다. 한 바퀴를 넘으면 다시 돈다.
func (p path) at(d float64) (float64, float64) {
	d = math.Mod(d, p.total)
	i := len(p.stops) - 1
	for j := 1; j < len(p.stops); j++ {
		if d < p.cum[j] {
			i = j - 1
			break
		}
	}
	a, b := p.stops[i], p.stops[(i+1)%len(p.stops)]
	seg := meters(a, b)
	f := 0.0
	if seg > 0 {
		f = (d - p.cum[i]) / seg
	}
	return a.Lat + (b.Lat-a.Lat)*f, a.Lng + (b.Lng-a.Lng)*f
}

func meters(a, b shuttle.Stop) float64 {
	dy := (b.Lat - a.Lat) * 111320
	dx := (b.Lng - a.Lng) * 111320 * math.Cos(a.Lat*math.Pi/180)
	return math.Hypot(dx, dy)
}
