package rental_test

// 코드 리뷰(docs/code-review.md)에서 실제 PostgreSQL 로 재현한 결함의 회귀 테스트다.
// 결제 결과가 대여에 닿지 않거나 중간에 멈춰도 기기와 학생이 묶이지 않는지,
// 관리자 상태 변경과 예약이 겹쳐도 둘 다 성공하지 않는지 본다 (AD-I001, AD-I002, AD-F003).

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	fakepay "campusmobility/internal/adapter/fake/payment"
	"campusmobility/internal/payment"
	"campusmobility/internal/port/store"
	"campusmobility/internal/rental"
)

// flakyGate 는 대여 모듈 앞에서 지정한 알림을 한 번만 실패시킨다 (DB 일시 오류, 서버 중단 흉내).
type flakyGate struct {
	payment.RentalGate
	mu                      sync.Mutex
	failApprove, failFailed bool
}

var errBlip = errors.New("일시 오류")

func (g *flakyGate) CanApprove(ctx context.Context, chargeID string) (bool, error) {
	g.mu.Lock()
	fail := g.failApprove
	g.failApprove = false
	g.mu.Unlock()
	if fail {
		return false, errBlip
	}
	return g.RentalGate.CanApprove(ctx, chargeID)
}

func (g *flakyGate) OnFailed(ctx context.Context, chargeID, reason string) error {
	g.mu.Lock()
	fail := g.failFailed
	g.failFailed = false
	g.mu.Unlock()
	if fail {
		return errBlip
	}
	return g.RentalGate.OnFailed(ctx, chargeID, reason)
}

// tick 은 1분 주기 작업(대사, 시간 초과 정리)을 n번 돌린다.
func (e *env) tick(t *testing.T, n int) {
	t.Helper()
	for range n {
		e.clock.Advance(time.Minute)
		_, _ = e.pay.Reconcile(context.Background())
		if _, err := e.rental.ExpireOverdue(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
}

// 리뷰 1: 반납 화면과 미납 안내에서 결제창을 둘 열고 차례로 결제해도 추가 요금은 한 번만 승인된다.
func TestExtraFeeIsApprovedOnceAcrossTwoCheckouts(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	a := e.users(t, 1)[0]
	e.riding(t, a, "dev_k0001", "K0001")
	e.clock.Advance(41 * time.Minute)
	out, err := e.rental.Return(ctx, a, 37.5655, 126.979, "map")
	if err != nil || out.Checkout == nil {
		t.Fatalf("반납 = %+v, %v", out, err)
	}
	second, err := e.pay.PayUnpaid(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	for _, co := range []payment.Checkout{*out.Checkout, second} {
		key := e.gw.Authorize(co.OrderID, co.Amount, fakepay.Success)
		if r, err := e.pay.ConfirmRedirect(ctx, co.OrderID, key, co.Amount); err != nil || r != payment.ResultDone {
			t.Fatalf("%s → %s, %v", co.OrderID, r, err)
		}
		e.pay.Wait()
	}
	if n := e.count(t, `SELECT count(*) FROM payment_attempts a JOIN charges c ON c.id = a.charge_id
		WHERE c.kind = 'extra' AND a.status = 'approved'`); n != 1 || e.gw.Charged(second.OrderID) != 0 {
		t.Fatalf("추가 요금 승인 = %d건, 두 번째 결제창 토스 승인 = %d", n, e.gw.Charged(second.OrderID))
	}
	if has, _ := e.pay.HasUnpaid(ctx, a); has {
		t.Fatal("미납이 풀려야 함")
	}
}

// 리뷰 2: 장부에 "요청됨"을 적은 뒤 대여에 묻기 전에 멈추면(여기서는 묻기가 한 번 실패),
// 대사가 예약을 다시 확인해 이어서 승인한다.
func TestStopBeforeAskingRentalIsFinishedByReconcile(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	gate := &flakyGate{RentalGate: e.rental, failApprove: true}
	e.pay.SetGate(gate)
	a := e.users(t, 1)[0]
	res := e.reserve(t, a, "dev_k0001")
	key := e.gw.Authorize(res.Checkout.OrderID, res.Checkout.Amount, fakepay.Success)
	if _, err := e.pay.ConfirmRedirect(ctx, res.Checkout.OrderID, key, res.Checkout.Amount); !errors.Is(err, errBlip) {
		t.Fatalf("묻기 실패가 드러나야 함: %v", err)
	}
	if st := e.myStatus(t, a); st != "pending_payment" || e.gw.Charged(res.Checkout.OrderID) != 0 {
		t.Fatalf("멈춘 직후 = %s, 토스 승인 %d", st, e.gw.Charged(res.Checkout.OrderID))
	}
	e.tick(t, 1) // 60초가 지난 "요청됨"을 조회 → 인증만 됨 → 예약 유효 → 같은 멱등키로 승인
	e.pay.Wait()
	if st := e.myStatus(t, a); st != "reserved" || e.gw.Charged(res.Checkout.OrderID) != 1 {
		t.Fatalf("대사 뒤 = %s, 토스 승인 %d", st, e.gw.Charged(res.Checkout.OrderID))
	}
}

// 리뷰 2: 같은 상황에서 대사 전에 결제 제한 시간이 지나면, 승인하지 않고 기기와 학생을 풀어 준다.
func TestStopBeforeAskingRentalReleasesAfterDeadline(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.pay.SetGate(&flakyGate{RentalGate: e.rental, failApprove: true})
	a := e.users(t, 1)[0]
	res := e.reserve(t, a, "dev_k0001")
	key := e.gw.Authorize(res.Checkout.OrderID, res.Checkout.Amount, fakepay.Success)
	_, _ = e.pay.ConfirmRedirect(ctx, res.Checkout.OrderID, key, res.Checkout.Amount)
	e.clock.Advance(3 * time.Minute)
	e.tick(t, 2)
	if st := e.myStatus(t, a); st != "" || !e.available(t)["K0001"] || e.gw.Charged(res.Checkout.OrderID) != 0 {
		t.Fatalf("상태 = %q, 목록에 K0001 = %v, 토스 승인 %d", st, e.available(t)["K0001"], e.gw.Charged(res.Checkout.OrderID))
	}
	if n := e.count(t, `SELECT count(*) FROM rentals WHERE user_id = $1 AND status = 'expired'`, a); n != 1 {
		t.Fatal("시간 초과 정리가 만료로 끝내야 함")
	}
	if _, err := e.rental.Reserve(ctx, a, "dev_k0002"); err != nil {
		t.Fatalf("학생이 다시 예약할 수 있어야 함: %v", err)
	}
}

// 리뷰 3: 토스가 거절했는데 대여에 알리는 것이 한 번 실패해도, 대사가 다시 알려 기기를 풀어 준다.
func TestLostFailureNoticeIsResent(t *testing.T) {
	e := newEnv(t)
	e.pay.SetGate(&flakyGate{RentalGate: e.rental, failFailed: true})
	a := e.users(t, 1)[0]
	res := e.reserve(t, a, "dev_k0001")
	if got := e.payFor(t, res, fakepay.Reject); got != payment.ResultFailed {
		t.Fatalf("결제 = %s", got)
	}
	if st := e.myStatus(t, a); st != "confirming" {
		t.Fatalf("알림이 실패했으니 아직 승인 확인 중이어야 함: %q", st)
	}
	e.tick(t, 2)
	if st := e.myStatus(t, a); st != "" || !e.available(t)["K0001"] {
		t.Fatalf("다시 알린 뒤 = %q", st)
	}
	if n := e.count(t, `SELECT count(*) FROM rentals WHERE user_id = $1 AND status = 'payment_failed'`, a); n != 1 {
		t.Fatal("결제 실패로 끝나야 함")
	}
}

// 리뷰 3 (추가 발견): 5분이 지나 "확인 필요"로 바꾼 뒤 대여에 알리는 것이 실패해도, 대사가 다시 알린다.
func TestLostNeedsReviewNoticeIsResent(t *testing.T) {
	e := newEnv(t)
	e.pay.SetGate(&flakyGate{RentalGate: e.rental, failFailed: true})
	a := e.users(t, 1)[0]
	res := e.reserve(t, a, "dev_k0001")
	e.net.set(true) // 토스 조회 장애
	if got := e.payFor(t, res, fakepay.NoResponse); got != payment.ResultPending {
		t.Fatalf("결제 = %s", got)
	}
	e.tick(t, 5) // 5분: "확인 필요"로 바꾸고 알리려다 실패
	if n := e.count(t, `SELECT count(*) FROM payment_attempts WHERE status = 'needs_review'`); n != 1 || e.myStatus(t, a) != "confirming" {
		t.Fatalf("확인 필요 = %d, 상태 = %q", n, e.myStatus(t, a))
	}
	e.tick(t, 2)
	if st := e.myStatus(t, a); st != "" || !e.available(t)["K0001"] {
		t.Fatalf("다시 알린 뒤 = %q", st)
	}
}

// 리뷰 4: 예약이 기기 상태를 읽은 뒤 저장하기 전에 관리자가 수리 중으로 바꾸면, 예약이 되돌려진다.
func TestRepairDuringReservationWins(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	a := e.users(t, 1)[0]
	// charges 를 잠가 예약 트랜잭션을 "기기 확인 뒤, 낼 돈 넣기 전"에 세운다.
	locked, release, held := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		held <- e.db.InTx(ctx, func(tx store.Tx) error {
			if _, err := tx.Exec(ctx, `LOCK TABLE charges IN SHARE MODE`); err != nil {
				return err
			}
			close(locked)
			<-release
			return nil
		})
	}()
	<-locked
	done := make(chan error, 1)
	go func() { _, err := e.rental.Reserve(ctx, a, "dev_k0001"); done <- err }()
	e.waitFor(t, `SELECT count(*) FROM pg_locks WHERE NOT granted AND relation = 'charges'::regclass`)
	if err := e.rental.SetStatus(ctx, "dev_k0001", "repair"); err != nil {
		t.Fatalf("수리 중으로 바꾸기: %v", err)
	}
	close(release)
	if err := <-held; err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, rental.ErrDeviceUnavailable) {
		t.Fatalf("예약 = %v, 수리 중 기기는 예약되지 않아야 함", err)
	}
	if n := e.count(t, `SELECT count(*) FROM rentals WHERE device_id = 'dev_k0001'`); n != 0 {
		t.Fatalf("대여 %d건이 남음", n)
	}
}

// 리뷰 4: 예약이 기기를 잡고 있는 동안 관리자 상태 변경은 기다렸다가, 그 예약을 보고 거절한다.
func TestRepairWaitsForReservationInProgress(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	a := e.users(t, 1)[0]
	pid, release, held := make(chan int, 1), make(chan struct{}), make(chan error, 1)
	go func() {
		held <- e.db.InTx(ctx, func(tx store.Tx) error {
			// 예약 트랜잭션의 마지막 모습: 낼 돈과 대여를 넣고 기기를 공유 잠금했다.
			ch, err := e.pay.CreateCharge(ctx, tx, payment.NewCharge{UserID: a, Kind: payment.KindPrepaid, Amount: 1000, OrderName: "킥보드 K0001"})
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO rentals (id, user_id, device_id, status, rules_snapshot, prepaid_charge_id, created_at, pay_deadline)
				VALUES ('rnt_hold', $1, 'dev_k0001', 'pending_payment', '{}', $2, $3, $4)`, a, ch.ID, t0, t0.Add(3*time.Minute)); err != nil {
				return err
			}
			var p int
			if _, err := store.One(ctx, tx, `SELECT pg_backend_pid() FROM devices WHERE id = 'dev_k0001' FOR SHARE`, nil, &p); err != nil {
				return err
			}
			pid <- p
			<-release
			return nil
		})
	}()
	holder := <-pid
	done := make(chan error, 1)
	go func() { done <- e.rental.SetStatus(ctx, "dev_k0001", "repair") }()
	e.waitFor(t, `SELECT count(*) FROM pg_stat_activity WHERE $1 = ANY (pg_blocking_pids(pid))`, holder)
	close(release)
	if err := <-held; err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, rental.ErrDeviceBusy) {
		t.Fatalf("상태 변경 = %v, 방금 예약된 기기는 숨기지 않아야 함", err)
	}
	if d := e.device(t, "K0001"); d.OpsStatus != "active" {
		t.Fatalf("기기 상태 = %s", d.OpsStatus)
	}
}

// waitFor 는 sql 의 개수가 1 이상이 될 때까지 최대 5초 기다린다.
func (e *env) waitFor(t *testing.T, sql string, args ...any) {
	t.Helper()
	for range 500 {
		if e.count(t, sql, args...) > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("기다리던 잠금 대기가 생기지 않음: %s", sql)
}
