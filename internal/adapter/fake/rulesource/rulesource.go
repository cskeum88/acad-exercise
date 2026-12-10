// Package rulesource 는 운영 규칙 포트의 대역이다. 테스트가 규칙 내용을 직접 넣는다.
package rulesource

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Source 는 메모리에 든 규칙 내용을 돌려준다.
type Source struct {
	mu       sync.Mutex
	content  []byte
	modified time.Time
}

// New 는 content 를 담은 대역을 만든다.
func New(content string) *Source {
	return &Source{content: []byte(content), modified: time.Unix(0, 0).UTC()}
}

// Set 은 내용을 바꾼다. nil 이면 "파일 없음"이 된다.
func (s *Source) Set(content []byte, modified time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.content, s.modified = content, modified
}

func (s *Source) Read(ctx context.Context) ([]byte, time.Time, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.content == nil {
		return nil, time.Time{}, errors.New("규칙 파일 없음")
	}
	return append([]byte(nil), s.content...), s.modified, nil
}
