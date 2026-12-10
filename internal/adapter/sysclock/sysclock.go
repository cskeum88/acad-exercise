// Package sysclock 은 시계 포트의 실제 어댑터다.
package sysclock

import "time"

// Clock 은 시스템 시계를 UTC 로 돌려준다.
type Clock struct{}

func (Clock) Now() time.Time { return time.Now().UTC() }
