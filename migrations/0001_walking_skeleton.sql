-- Walking Skeleton 스키마 (implementation-plan.md 3.4)
-- 이용자 모듈
CREATE TABLE users (
    id                   TEXT PRIMARY KEY,
    subject_id           TEXT NOT NULL UNIQUE,
    name                 TEXT NOT NULL,
    role                 TEXT NOT NULL CHECK (role IN ('student', 'admin')),
    location_consent_at  TIMESTAMPTZ,
    license_confirmed_at TIMESTAMPTZ,
    created_at           TIMESTAMPTZ NOT NULL
);

-- 대여 모듈. 기기 운영 상태는 대여 모듈만 바꾼다 (의존 규칙 4)
CREATE TABLE devices (
    id         TEXT PRIMARY KEY,
    number     TEXT NOT NULL UNIQUE,
    kind       TEXT NOT NULL CHECK (kind IN ('kickboard', 'ebike')),
    ops_status TEXT NOT NULL DEFAULT 'active'
               CHECK (ops_status IN ('active', 'needs_check', 'repair', 'charging', 'reported')),
    lat        DOUBLE PRECISION NOT NULL,
    lng        DOUBLE PRECISION NOT NULL,
    created_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE rentals (
    id                    TEXT PRIMARY KEY,
    user_id               TEXT NOT NULL REFERENCES users (id),
    device_id             TEXT NOT NULL REFERENCES devices (id),
    status                TEXT NOT NULL CHECK (status IN (
                              'pending_payment', 'confirming', 'reserved', 'in_use',
                              'returned', 'expired', 'payment_failed', 'cancelled', 'force_ended')),
    rules_snapshot        JSONB NOT NULL, -- 예약 당시 운영 규칙 (원칙 10)
    prepaid_charge_id     TEXT NOT NULL UNIQUE,
    created_at            TIMESTAMPTZ NOT NULL,
    pay_deadline          TIMESTAMPTZ NOT NULL,
    approval_requested_at TIMESTAMPTZ,
    confirmed_at          TIMESTAMPTZ,
    hold_until            TIMESTAMPTZ,
    started_at            TIMESTAMPTZ,
    ended_at              TIMESTAMPTZ
);

-- 진행 중인 대여는 기기마다 1건, 학생마다 1건 (AD-I001, 원칙 1)
CREATE UNIQUE INDEX rentals_one_active_per_device ON rentals (device_id)
    WHERE status IN ('pending_payment', 'confirming', 'reserved', 'in_use');
CREATE UNIQUE INDEX rentals_one_active_per_user ON rentals (user_id)
    WHERE status IN ('pending_payment', 'confirming', 'reserved', 'in_use');

-- 결제 모듈: 낼 돈과 결제 시도를 나눈다 (architecture.md C4)
CREATE TABLE charges (
    id         TEXT PRIMARY KEY,
    user_id    TEXT NOT NULL REFERENCES users (id),
    kind       TEXT NOT NULL CHECK (kind IN ('prepaid', 'extra')),
    amount     BIGINT NOT NULL CHECK (amount > 0),
    order_name TEXT NOT NULL,
    status     TEXT NOT NULL CHECK (status IN ('open', 'paid', 'refunded', 'void')),
    created_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE payment_attempts (
    id           TEXT PRIMARY KEY, -- 승인 요청의 멱등키로도 쓴다 (원칙 14)
    charge_id    TEXT NOT NULL REFERENCES charges (id),
    order_id     TEXT NOT NULL UNIQUE,
    amount       BIGINT NOT NULL,
    payment_key  TEXT,
    status       TEXT NOT NULL CHECK (status IN (
                     'prepared', 'requested', 'approved', 'failed', 'needs_review', 'expired', 'cancelled')),
    fail_reason  TEXT,
    created_at   TIMESTAMPTZ NOT NULL,
    requested_at TIMESTAMPTZ,
    resolved_at  TIMESTAMPTZ
);

-- 낼 돈 1건에 진행 중인 결제 시도는 하나만 (원칙 8)
CREATE UNIQUE INDEX attempts_one_inflight_per_charge ON payment_attempts (charge_id)
    WHERE status IN ('requested', 'needs_review');
CREATE INDEX attempts_to_reconcile ON payment_attempts (requested_at)
    WHERE status IN ('requested', 'needs_review');
