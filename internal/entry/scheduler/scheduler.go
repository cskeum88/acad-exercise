// Package scheduler 는 같은 실행 단위 안의 주기 작업이다.
// 1분마다 결제 대사, 2초마다 조회 목록 갱신 (implementation-plan.md 1절 경로).
package scheduler

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// Job 은 주기 작업 하나다.
type Job struct {
	Name  string
	Every time.Duration
	Run   func(ctx context.Context) error
}

// Run 은 ctx 가 끝날 때까지 작업들을 돌린다. 한 작업의 실패가 다른 작업을 멈추지 않는다.
func Run(ctx context.Context, jobs ...Job) {
	var wg sync.WaitGroup
	for _, j := range jobs {
		wg.Go(func() {
			t := time.NewTicker(j.Every)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					if err := j.Run(ctx); err != nil && ctx.Err() == nil {
						slog.Error("주기 작업 실패", "job", j.Name, "err", err)
					}
				}
			}
		})
	}
	wg.Wait()
}
