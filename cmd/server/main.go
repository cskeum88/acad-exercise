// 캠퍼스 이동수단 공유 시스템 서버. 모듈러 모놀리스 하나로 실행한다 (architecture.md).
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"campusmobility/cmd/server/app"
	"campusmobility/internal/entry/scheduler"
)

func main() {
	// 컨테이너 상태 확인용. 배포 이미지에 셸 도구가 없어 서버 실행 파일이 직접 확인한다.
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(healthcheck())
	}
	if err := run(); err != nil {
		slog.Error("서버를 시작할 수 없습니다", "err", err)
		os.Exit(1)
	}
}

func healthcheck() int {
	addr := os.Getenv("HTTP_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	c := http.Client{Timeout: 3 * time.Second}
	res, err := c.Get("http://127.0.0.1" + addr[strings.LastIndex(addr, ":"):] + "/healthz")
	if err != nil {
		return 1
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := app.ConfigFromEnv(os.Getenv)
	if err != nil {
		return err
	}
	a, err := app.New(ctx, cfg, app.Overrides{})
	if err != nil {
		return err
	}
	defer a.Close()

	go scheduler.Run(ctx, a.Jobs...)

	srv := &http.Server{Addr: cfg.HTTPAddr, Handler: a.Handler, ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout: 30 * time.Second, WriteTimeout: 90 * time.Second, IdleTimeout: 120 * time.Second}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	slog.Info("서버 시작", "addr", cfg.HTTPAddr, "mode", cfg.Mode, "auth", cfg.AuthAdapter, "payment", cfg.PaymentAdapter)

	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 70*time.Second)
	defer cancel()
	return srv.Shutdown(shutdown)
}
