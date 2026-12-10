// Package rulefile 은 운영 규칙 포트의 실제 어댑터다. 폴더 안의 rules.toml 을 읽는다.
// 파일 하나가 아니라 폴더를 마운트하는 이유: 편집기가 파일을 새로 만들어 바꿔치기해도 변경을 놓치지 않기 위해서다
// (implementation-plan.md 3.8).
package rulefile

import (
	"context"
	"os"
	"path/filepath"
	"time"
)

// FileName 은 규칙 파일 이름이다.
const FileName = "rules.toml"

// Source 는 Dir/rules.toml 을 읽는다.
type Source struct {
	Dir string
}

func (s Source) Read(ctx context.Context) ([]byte, time.Time, error) {
	path := filepath.Join(s.Dir, FileName)
	info, err := os.Stat(path)
	if err != nil {
		return nil, time.Time{}, err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, time.Time{}, err
	}
	return b, info.ModTime().UTC(), nil
}
