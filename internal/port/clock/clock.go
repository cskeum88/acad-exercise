// Package clock 는 시계 포트다. 현재 시각은 이 포트로만 읽는다.
// 3분·5분·2시간 만료와 대사 시점을 테스트에서 앞당기기 위해 둔다 (architecture.md 5절 포트, AD-T001, AD-I003).
package clock

import "time"

// Clock 은 지금 시각을 알려 준다.
type Clock interface {
	Now() time.Time
}
