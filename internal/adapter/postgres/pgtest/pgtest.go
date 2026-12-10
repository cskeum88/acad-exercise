// Package pgtest 는 테스트마다 실제 PostgreSQL 에 따로 쓰는 스키마를 만들어 준다.
// 동시 예약(AD-I001)과 결제 일치(AD-I002)는 진짜 DB 로만 검증한다 (implementation-plan.md 4절).
package pgtest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"testing"

	"campusmobility/internal/adapter/postgres"
	"campusmobility/migrations"
)

// DefaultURL 은 deploy/docker-compose.yml 의 db 서비스에 있는 테스트 DB 다.
const DefaultURL = "postgres://campus:campus@localhost:5432/campus_test?sslmode=disable"

// URL 은 TEST_DATABASE_URL 이 있으면 그 값을, 없으면 DefaultURL 을 돌려준다.
func URL() string {
	if u := os.Getenv("TEST_DATABASE_URL"); u != "" {
		return u
	}
	return DefaultURL
}

// New 는 새 스키마에 마이그레이션을 적용한 DB 를 돌려준다. 테스트가 끝나면 스키마를 지운다.
func New(t testing.TB) *postgres.DB {
	t.Helper()
	ctx := context.Background()
	admin, err := postgres.Open(ctx, URL(), "")
	if err != nil {
		t.Fatalf("테스트 DB에 접속할 수 없습니다. `make db-up` 으로 PostgreSQL 을 먼저 띄우세요: %v", err)
	}
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	schema := "t_" + hex.EncodeToString(b)
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		admin.Close()
		t.Fatalf("스키마 생성: %v", err)
	}
	db, err := postgres.Open(ctx, URL(), schema)
	if err != nil {
		admin.Close()
		t.Fatalf("스키마 접속: %v", err)
	}
	t.Cleanup(func() {
		db.Close()
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		admin.Close()
	})
	if err := db.Migrate(ctx, migrations.FS); err != nil {
		t.Fatalf("마이그레이션: %v", err)
	}
	return db
}
