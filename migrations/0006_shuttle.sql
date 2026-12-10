-- ④-a 셔틀: 노선·정류장(개발자가 미리 넣음), 단말과 키 해시, 단말별 최신 위치 (implementation-plan.md 3.4, 3.6)

CREATE TABLE shuttle_routes (
    id   TEXT PRIMARY KEY,
    name TEXT NOT NULL
);

-- 정류장은 순서대로 이으면 노선이 되고, 마지막 정류장 다음은 첫 정류장이다 (순환).
CREATE TABLE shuttle_stops (
    route_id TEXT NOT NULL REFERENCES shuttle_routes (id),
    seq      INT NOT NULL,
    name     TEXT NOT NULL,
    lat      DOUBLE PRECISION NOT NULL,
    lng      DOUBLE PRECISION NOT NULL,
    PRIMARY KEY (route_id, seq)
);

-- 단말 키는 해시만 저장한다 (3.6). 키는 등록할 때 한 번만 보여 준다.
CREATE TABLE shuttle_devices (
    id         TEXT PRIMARY KEY,
    route_id   TEXT NOT NULL REFERENCES shuttle_routes (id),
    name       TEXT NOT NULL,
    key_hash   TEXT NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL
);

-- 단말마다 최신 위치 한 줄만 둔다. 끊김은 받은 시각(received_at)으로 판정한다.
CREATE TABLE shuttle_positions (
    device_id   TEXT PRIMARY KEY REFERENCES shuttle_devices (id),
    lat         DOUBLE PRECISION NOT NULL,
    lng         DOUBLE PRECISION NOT NULL,
    sent_at     TIMESTAMPTZ NOT NULL,
    received_at TIMESTAMPTZ NOT NULL
);
