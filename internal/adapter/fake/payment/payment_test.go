package payment_test

import (
	"context"
	"errors"
	"testing"

	fakepay "campusmobility/internal/adapter/fake/payment"
	portpay "campusmobility/internal/port/payment"
)

func TestFakeGatewayCancelAndLookup(t *testing.T) {
	ctx := context.Background()
	g := fakepay.New()
	if st, _ := g.Lookup(ctx, "ord_none"); st != portpay.StatusNotFound {
		t.Fatalf("없는 주문 = %s", st)
	}
	key := g.Authorize("ord_1", 1500, fakepay.Success)
	if st, _ := g.Lookup(ctx, "ord_1"); st != portpay.StatusAuthOnly {
		t.Fatalf("인증만 된 주문 = %s", st)
	}
	req := portpay.ApproveRequest{OrderID: "ord_1", PaymentKey: key, Amount: 1500, IdempotencyKey: "att_1"}
	for range 2 {
		if out, _ := g.Approve(ctx, req); out != portpay.OutcomeApproved {
			t.Fatalf("승인 = %s", out)
		}
	}
	if g.Charged("ord_1") != 1 {
		t.Fatal("같은 주문을 두 번 승인해도 돈은 한 번만 나가야 함")
	}
	if out, _ := g.Cancel(ctx, portpay.CancelRequest{PaymentKey: key, Amount: 1500, IdempotencyKey: "rfd_1"}); out != portpay.OutcomeApproved {
		t.Fatalf("취소 = %s", out)
	}
	if st, _ := g.Lookup(ctx, "ord_1"); st != portpay.StatusCanceled {
		t.Fatalf("취소 후 = %s", st)
	}
	if out, _ := g.Cancel(ctx, portpay.CancelRequest{PaymentKey: "none"}); out != portpay.OutcomeFailed {
		t.Fatalf("없는 결제 취소 = %s", out)
	}
	if g.Charged("ord_none") != 0 {
		t.Fatal("없는 주문")
	}
	g.Authorize("ord_2", 1000, fakepay.Down)
	if _, err := g.Lookup(ctx, "ord_2"); !errors.Is(err, fakepay.ErrDown) {
		t.Fatalf("장애 중 조회: %v", err)
	}
	g.Authorize("ord_3", 1000, fakepay.Reject)
	if out, _ := g.Approve(ctx, portpay.ApproveRequest{OrderID: "ord_3", PaymentKey: "wrong", Amount: 1000}); out != portpay.OutcomeFailed {
		t.Fatalf("틀린 결제 키 = %s", out)
	}
}
