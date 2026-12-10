// Package migrations 는 DB 스키마 파일을 실행 파일에 넣는다. 파일 이름 순서대로 적용한다.
package migrations

import "embed"

// FS 는 이 폴더의 *.sql 파일이다.
//
//go:embed *.sql
var FS embed.FS
