// Package rulesource 는 운영 규칙 포트다. 규칙 파일의 내용을 읽는 일만 맡는다.
// 이 포트는 운영 규칙 모듈(internal/rules)만 쓴다 (architecture.md 의존 규칙 7).
package rulesource

import (
	"context"
	"time"
)

// Source 는 운영 규칙 파일의 내용과 마지막 수정 시각을 돌려준다.
type Source interface {
	Read(ctx context.Context) (content []byte, modified time.Time, err error)
}
