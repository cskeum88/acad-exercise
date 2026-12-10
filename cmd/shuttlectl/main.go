// shuttlectl 은 셔틀 단말을 등록하는 개발자 도구다 (implementation-plan.md 3.6).
//
//	DATABASE_URL=... go run ./cmd/shuttlectl register --route R1 --name 1호차
//
// 키는 이때 한 번만 화면에 나온다. 서버에는 SHA-256 해시만 저장된다. 노선과 정류장은 미리 DB 에 있어야 한다.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"campusmobility/internal/adapter/postgres"
	"campusmobility/internal/adapter/sysclock"
	"campusmobility/internal/shuttle"
)

func main() {
	if len(os.Args) < 2 || os.Args[1] != "register" {
		fmt.Fprintln(os.Stderr, "사용법: shuttlectl register --route R1 --name 1호차   (DATABASE_URL 필요)")
		os.Exit(2)
	}
	fs := flag.NewFlagSet("register", flag.ExitOnError)
	route := fs.String("route", "", "노선 ID (예: R1)")
	name := fs.String("name", "", "단말 이름 (예: 1호차)")
	_ = fs.Parse(os.Args[2:])
	url := os.Getenv("DATABASE_URL")
	if *route == "" || *name == "" || url == "" {
		fmt.Fprintln(os.Stderr, "--route, --name, DATABASE_URL 이 모두 필요합니다")
		os.Exit(2)
	}
	ctx := context.Background()
	db, err := postgres.Open(ctx, url, "")
	if err != nil {
		fmt.Fprintln(os.Stderr, "DB 에 연결할 수 없습니다:", err)
		os.Exit(1)
	}
	defer db.Close()
	id, key, err := shuttle.New(db, sysclock.Clock{}, shuttle.Config{}).Register(ctx, *route, *name)
	if err != nil {
		fmt.Fprintln(os.Stderr, "등록하지 못했습니다 (노선이 있는지 확인하세요):", err)
		os.Exit(1)
	}
	fmt.Printf("등록함: %s (%s, 노선 %s)\n단말 키(다시 볼 수 없으니 단말에 바로 넣으세요): %s\n", id, *name, *route, key)
}
