// Package web 은 빌드된 학생 화면과 관리자 화면을 실행 파일에 넣는다. `make web` 이 */dist/app 을 만든다.
package web

import "embed"

// Student 는 학생 화면 빌드 결과다. 빌드 전에는 dist/.keep 만 있다.
//
//go:embed all:student/dist
var Student embed.FS

// Admin 은 관리자 화면 빌드 결과다 (/admin/ 에서 열림). 빌드 전에는 dist/.keep 만 있다.
//
//go:embed all:admin/dist
var Admin embed.FS
