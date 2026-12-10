// Package store 는 저장소 포트다. 트랜잭션과 SQL 실행만 맡는 얇은 경계이고,
// SQL 은 각 도메인 모듈 안에 둔다 (implementation-plan.md 3.2).
// 저장소는 대역이 없다. 동시 예약 정합성은 진짜 PostgreSQL 로만 검증할 수 있다 (architecture.md 5절).
package store

import (
	"context"
	"errors"
)

// Rows 는 여러 행의 조회 결과다. 다 읽은 뒤 Close 해야 한다.
type Rows interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
	Close()
}

// Tx 는 SQL 을 실행한다. DB 자체와 트랜잭션이 모두 Tx 를 만족한다.
type Tx interface {
	Exec(ctx context.Context, sql string, args ...any) (rowsAffected int64, err error)
	Query(ctx context.Context, sql string, args ...any) (Rows, error)
}

// DB 는 트랜잭션을 묶을 수 있는 Tx 다.
type DB interface {
	Tx
	InTx(ctx context.Context, fn func(tx Tx) error) error
}

// ErrUniqueViolation 은 고유 제약 위반이다. 어댑터가 DB 오류를 *UniqueViolation 으로 바꿔 준다.
var ErrUniqueViolation = errors.New("unique violation")

// UniqueViolation 은 어느 고유 제약에 걸렸는지 알려 준다.
type UniqueViolation struct {
	Constraint string
}

func (e *UniqueViolation) Error() string { return "unique violation: " + e.Constraint }

// Is 는 errors.Is(err, ErrUniqueViolation) 를 가능하게 한다.
func (e *UniqueViolation) Is(target error) bool { return target == ErrUniqueViolation }

// One 은 한 행을 읽어 dest 에 담는다. 행이 없으면 found 가 false 다.
func One(ctx context.Context, q Tx, sql string, args []any, dest ...any) (found bool, err error) {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	if !rows.Next() {
		return false, rows.Err()
	}
	if err := rows.Scan(dest...); err != nil {
		return false, err
	}
	return true, rows.Err()
}
