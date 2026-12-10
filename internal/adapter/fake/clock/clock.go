// Package clock 은 시계 포트의 대역이다. 테스트에서 시간을 앞당긴다.
package clock

import (
	"sync"
	"time"
)

// Clock 은 직접 움직이는 시계다.
type Clock struct {
	mu  sync.Mutex
	now time.Time
}

// New 는 start 에서 멈춰 있는 시계를 만든다.
func New(start time.Time) *Clock { return &Clock{now: start.UTC()} }

func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// Advance 는 시계를 d 만큼 앞당긴다.
func (c *Clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}
