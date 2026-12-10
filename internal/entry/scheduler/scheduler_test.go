package scheduler_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"campusmobility/internal/entry/scheduler"
)

func TestJobsRunUntilStoppedAndFailuresDoNotStopOthers(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var ok, failing atomic.Int32
	done := make(chan struct{})
	go func() {
		scheduler.Run(ctx,
			scheduler.Job{Name: "ok", Every: 5 * time.Millisecond, Run: func(context.Context) error { ok.Add(1); return nil }},
			scheduler.Job{Name: "fail", Every: 5 * time.Millisecond, Run: func(context.Context) error { failing.Add(1); return errors.New("x") }},
		)
		close(done)
	}()
	deadline := time.Now().Add(2 * time.Second)
	for (ok.Load() < 3 || failing.Load() < 3) && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("ctx 가 끝나도 멈추지 않음")
	}
	if ok.Load() < 3 || failing.Load() < 3 {
		t.Fatalf("실행 횟수: ok %d, fail %d", ok.Load(), failing.Load())
	}
}
