// Package postgres 는 저장소 포트의 실제 어댑터다 (PostgreSQL 18).
package postgres

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"campusmobility/internal/port/store"
)

// DB 는 store.DB 를 구현한다.
type DB struct {
	pool *pgxpool.Pool
}

var _ store.DB = (*DB)(nil)

// Open 은 접속 풀을 만든다. searchPath 가 비어 있지 않으면 그 스키마를 기본으로 쓴다(테스트 격리용).
func Open(ctx context.Context, url, searchPath string) (*DB, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("DB 접속 문자열: %w", err)
	}
	if searchPath != "" {
		cfg.ConnConfig.RuntimeParams["search_path"] = searchPath
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("DB 접속 실패: %w", err)
	}
	return &DB{pool: pool}, nil
}

// Close 는 접속 풀을 닫는다.
func (d *DB) Close() { d.pool.Close() }

func (d *DB) Exec(ctx context.Context, sql string, args ...any) (int64, error) {
	return execOn(ctx, d.pool, sql, args)
}

func (d *DB) Query(ctx context.Context, sql string, args ...any) (store.Rows, error) {
	return queryOn(ctx, d.pool, sql, args)
}

// InTx 는 fn 을 한 트랜잭션으로 실행한다. fn 이 오류를 돌려주면 되돌린다.
func (d *DB) InTx(ctx context.Context, fn func(tx store.Tx) error) error {
	t, err := d.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = t.Rollback(ctx) }()
	if err := fn(txAdapter{t}); err != nil {
		return err
	}
	return convert(t.Commit(ctx))
}

type querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

type txAdapter struct{ t pgx.Tx }

func (a txAdapter) Exec(ctx context.Context, sql string, args ...any) (int64, error) {
	return execOn(ctx, a.t, sql, args)
}

func (a txAdapter) Query(ctx context.Context, sql string, args ...any) (store.Rows, error) {
	return queryOn(ctx, a.t, sql, args)
}

func execOn(ctx context.Context, q querier, sql string, args []any) (int64, error) {
	tag, err := q.Exec(ctx, sql, args...)
	if err != nil {
		return 0, convert(err)
	}
	return tag.RowsAffected(), nil
}

func queryOn(ctx context.Context, q querier, sql string, args []any) (store.Rows, error) {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, convert(err)
	}
	return rowsAdapter{rows}, nil
}

type rowsAdapter struct{ pgx.Rows }

func (r rowsAdapter) Err() error { return convert(r.Rows.Err()) }

// convert 는 PostgreSQL 고유 제약 위반(23505)을 store.UniqueViolation 으로 바꾼다.
func convert(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return &store.UniqueViolation{Constraint: pgErr.ConstraintName}
	}
	return err
}

// Migrate 는 fsys 의 *.sql 파일을 이름 순서대로 한 번씩 적용한다.
func (d *DB) Migrate(ctx context.Context, fsys fs.FS) error {
	conn, err := d.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	// 여러 프로세스가 동시에 시작해도 한 번만 적용되도록 잠근다.
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock(727001)`); err != nil {
		return err
	}
	defer func() { _, _ = conn.Exec(context.Background(), `SELECT pg_advisory_unlock(727001)`) }()
	if _, err := conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version TEXT PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT now())`); err != nil {
		return err
	}
	names, err := fs.Glob(fsys, "*.sql")
	if err != nil {
		return err
	}
	sort.Strings(names)
	for _, name := range names {
		version := strings.TrimSuffix(name, ".sql")
		var exists bool
		if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = $1)`, version).Scan(&exists); err != nil {
			return err
		}
		if exists {
			continue
		}
		body, err := fs.ReadFile(fsys, name)
		if err != nil {
			return err
		}
		tx, err := conn.Begin(ctx)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, string(body)); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("마이그레이션 %s: %w", name, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (version) VALUES ($1)`, version); err != nil {
			_ = tx.Rollback(ctx)
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
	}
	return nil
}
