package payment

import (
	"context"
	"time"

	"campusmobility/internal/port/store"
)

// 관리 모듈이 부르는 구체 메서드다 (④-b, F19, F18). 모듈 사이 약속(Service)이 아니다.

// ErrNotNeedsReview 는 "확인 필요"가 아닌 건을 처리하려는 경우다.
var ErrNotNeedsReview = &Error{"NOT_NEEDS_REVIEW", "이미 처리됐거나 확인 필요 상태가 아니에요"}

// ReviewAttempt 는 5분이 지나도 결과를 모르는 결제 시도다.
type ReviewAttempt struct {
	ID, OrderID, Kind, UserID string
	Amount                    int64
	RequestedAt               *time.Time
}

// ReviewRefund 는 토스가 거절했거나 결과를 모르는 환불이다.
type ReviewRefund struct {
	ID, OrderID, Reason, LastError, UserID string
	Amount                                 int64
	CreatedAt                              time.Time
}

// ReviewList 는 관리자가 봐야 할 결제와 환불이다.
type ReviewList struct {
	Attempts []ReviewAttempt
	Refunds  []ReviewRefund
}

// NeedsReview 는 "확인 필요" 결제 시도와 환불을 돌려준다.
func (m *Module) NeedsReview(ctx context.Context) (ReviewList, error) {
	l := ReviewList{Attempts: []ReviewAttempt{}, Refunds: []ReviewRefund{}}
	rows, err := m.db.Query(ctx, `SELECT a.id, a.order_id, c.kind, c.user_id, a.amount, a.requested_at
		FROM payment_attempts a JOIN charges c ON c.id = a.charge_id WHERE a.status = 'needs_review' ORDER BY a.requested_at`)
	if err != nil {
		return l, err
	}
	for rows.Next() {
		var a ReviewAttempt
		if err := rows.Scan(&a.ID, &a.OrderID, &a.Kind, &a.UserID, &a.Amount, &a.RequestedAt); err != nil {
			rows.Close()
			return l, err
		}
		l.Attempts = append(l.Attempts, a)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return l, err
	}
	rows, err = m.db.Query(ctx, `SELECT f.id, a.order_id, f.reason, COALESCE(f.last_error, ''), c.user_id, f.amount, f.created_at
		FROM refunds f JOIN payment_attempts a ON a.id = f.attempt_id JOIN charges c ON c.id = f.charge_id
		WHERE f.status = 'needs_review' ORDER BY f.created_at`)
	if err != nil {
		return l, err
	}
	defer rows.Close()
	for rows.Next() {
		var f ReviewRefund
		if err := rows.Scan(&f.ID, &f.OrderID, &f.Reason, &f.LastError, &f.UserID, &f.Amount, &f.CreatedAt); err != nil {
			return l, err
		}
		l.Refunds = append(l.Refunds, f)
	}
	return l, rows.Err()
}

// ResolveAttempt 는 관리자가 토스 관리 화면에서 확인한 결과를 반영한다.
// 승인이면 늦은 승인과 같다: 선결제는 이미 풀린 예약이라 환불을 요청하고, 추가 요금은 결제 완료가 된다.
// 실패면 선결제는 낼 돈을 취소하고, 추가 요금은 미납으로 남는다.
func (m *Module) ResolveAttempt(ctx context.Context, attemptID string, approved bool) error {
	var status string
	found, err := store.One(ctx, m.db, `SELECT status FROM payment_attempts WHERE id = $1`, []any{attemptID}, &status)
	if err != nil {
		return err
	}
	if !found || status != "needs_review" {
		return ErrNotNeedsReview
	}
	if approved {
		return m.settleApproved(ctx, attemptID)
	}
	return m.settleFailed(ctx, attemptID, "admin_failed")
}

// ResolveRefund 는 "확인 필요" 환불을 처리한다. done 이면 관리자가 토스에서 환불됨을 확인한 것이고,
// 아니면 같은 멱등키(환불 요청 ID)로 다시 요청하도록 "요청됨"으로 돌린다.
func (m *Module) ResolveRefund(ctx context.Context, refundID string, done bool) error {
	now := m.clock.Now()
	return m.db.InTx(ctx, func(tx store.Tx) error {
		var chargeID, attemptID string
		found, err := store.One(ctx, tx, `SELECT charge_id, attempt_id FROM refunds WHERE id = $1 AND status = 'needs_review' FOR UPDATE`,
			[]any{refundID}, &chargeID, &attemptID)
		if err != nil {
			return err
		}
		if !found {
			return ErrNotNeedsReview
		}
		if !done {
			_, err := tx.Exec(ctx, `UPDATE refunds SET status = 'requested', tries = 0, last_error = NULL, resolved_at = NULL, created_at = $2
				WHERE id = $1`, refundID, now)
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE refunds SET status = 'done', resolved_at = $2 WHERE id = $1`, refundID, now); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE charges SET status = 'refunded' WHERE id = $1 AND status = 'paid'`+keepIfOtherApproved, chargeID, attemptID); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE payment_attempts SET status = 'cancelled' WHERE id = $1 AND status = 'approved'`, attemptID)
		return err
	})
}

// Totals 는 대시보드의 결제 현황이다. dayStart 는 오늘 0시(한국 시간)다.
type Totals struct {
	PaidAmount, RefundedAmount int64 // 오늘 승인된 금액, 오늘 환불된 금액
	UnpaidCount                int
	UnpaidAmount               int64
	ReviewAttempts             int
	ReviewRefunds              int
}

// Totals 는 오늘 결제·환불 금액과 미납, "확인 필요" 수를 돌려준다.
func (m *Module) Totals(ctx context.Context, dayStart time.Time) (Totals, error) {
	var t Totals
	_, err := store.One(ctx, m.db, `SELECT
		(SELECT COALESCE(SUM(amount), 0) FROM payment_attempts WHERE status IN ('approved', 'cancelled') AND resolved_at >= $1),
		(SELECT COALESCE(SUM(amount), 0) FROM refunds WHERE status = 'done' AND resolved_at >= $1),
		(SELECT count(*) FROM charges WHERE kind = 'extra' AND status = 'open'),
		(SELECT COALESCE(SUM(amount), 0) FROM charges WHERE kind = 'extra' AND status = 'open'),
		(SELECT count(*) FROM payment_attempts WHERE status = 'needs_review'),
		(SELECT count(*) FROM refunds WHERE status = 'needs_review')`,
		[]any{dayStart}, &t.PaidAmount, &t.RefundedAmount, &t.UnpaidCount, &t.UnpaidAmount, &t.ReviewAttempts, &t.ReviewRefunds)
	return t, err
}
