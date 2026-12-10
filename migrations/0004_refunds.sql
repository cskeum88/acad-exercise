-- ③ 핵심 거래: 결제 완료 후 환불 (implementation-plan.md 3.4, architecture.md C4·C6)
-- 환불도 장부에 먼저 기록한 뒤, 트랜잭션 밖에서 토스에 취소를 요청한다 (원칙 5, 12).
-- 환불 요청 ID 가 토스 취소의 멱등키다 (원칙 14). 낼 돈 1건은 한 번만, 전액 환불한다.
CREATE TABLE refunds (
    id          TEXT PRIMARY KEY,
    charge_id   TEXT NOT NULL UNIQUE REFERENCES charges (id),
    attempt_id  TEXT NOT NULL REFERENCES payment_attempts (id),
    amount      BIGINT NOT NULL CHECK (amount > 0),
    reason      TEXT NOT NULL, -- 예: hold_expired(확정 후 5분 안에 시작 안 함), paid_too_late(풀어 준 뒤 승인됨)
    status      TEXT NOT NULL CHECK (status IN ('requested', 'done', 'needs_review')),
    tries       INT NOT NULL DEFAULT 0,
    last_error  TEXT,
    created_at  TIMESTAMPTZ NOT NULL,
    resolved_at TIMESTAMPTZ
);
CREATE INDEX refunds_to_process ON refunds (created_at) WHERE status = 'requested';
