-- 코드 리뷰(docs/code-review.md 3) 반영: 선결제 실패와 "확인 필요"도 대여에 알렸는지 기록한다.
-- 알리지 못한 결과는 대사가 다시 알린다. 승인만 보던 색인을 실패와 "확인 필요"까지 넓힌다.
DROP INDEX attempts_to_notify;
CREATE INDEX attempts_to_notify ON payment_attempts (resolved_at)
    WHERE gate_notified_at IS NULL AND status IN ('approved', 'failed', 'needs_review');
