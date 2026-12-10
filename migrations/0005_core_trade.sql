-- ③ 핵심 거래: 반납 위치, 추가 요금, 고장 신고 (implementation-plan.md 3.4, F11·F12·F30)

-- 반납 때 청구한 추가 요금. open 이면 곧 미납이다 (결제 장부 charges, kind = 'extra').
ALTER TABLE rentals ADD COLUMN extra_charge_id TEXT UNIQUE REFERENCES charges (id);

-- 서버가 학생 위치를 받는 곳은 반납 하나다 (C5). 보관 기간이 지나면 파기한다 (F22, 잠정 6개월).
CREATE TABLE return_locations (
    rental_id   TEXT PRIMARY KEY REFERENCES rentals (id),
    lat         DOUBLE PRECISION NOT NULL,
    lng         DOUBLE PRECISION NOT NULL,
    source      TEXT NOT NULL CHECK (source IN ('gps', 'map')),
    recorded_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX return_locations_by_time ON return_locations (recorded_at);

-- 고장·분실·배터리 방전 신고. 신고된 기기는 운영 상태가 reported 가 되어 목록에서 숨는다.
CREATE TABLE device_reports (
    id         TEXT PRIMARY KEY,
    device_id  TEXT NOT NULL REFERENCES devices (id),
    user_id    TEXT NOT NULL REFERENCES users (id),
    rental_id  TEXT NOT NULL REFERENCES rentals (id),
    kind       TEXT NOT NULL CHECK (kind IN ('broken', 'missing', 'battery')),
    memo       TEXT NOT NULL DEFAULT '',
    refunded   BOOLEAN NOT NULL, -- 이용 전 신고라 선결제를 환불하기로 했는가
    created_at TIMESTAMPTZ NOT NULL
);

-- 승인을 대여에 알렸는지. 승인 반영 직후 서버가 멈춰도 대사가 다시 알린다 (AD-I002, 대사 완성).
ALTER TABLE payment_attempts ADD COLUMN gate_notified_at TIMESTAMPTZ;
UPDATE payment_attempts SET gate_notified_at = resolved_at WHERE status IN ('approved', 'cancelled');
CREATE INDEX attempts_to_notify ON payment_attempts (resolved_at)
    WHERE status = 'approved' AND gate_notified_at IS NULL;
