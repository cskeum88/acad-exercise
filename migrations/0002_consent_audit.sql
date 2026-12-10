-- ② 기반: 접근 기록 (implementation-plan.md 3.4, architecture.md C8, AD-S003)
-- 위치 동의·면허 확인 기록은 0001 의 users.location_consent_at, users.license_confirmed_at 을 쓴다.

-- 감사 모듈. 관리자 요청 경계와 반납 위치 수신, 두 곳에서만 기록이 들어온다.
-- 추가만 한다: 고치거나 지우는 SQL 은 트리거가 거부한다 (AD-CON008, 1년 이상 보관).
CREATE TABLE access_logs (
    id         BIGSERIAL PRIMARY KEY,
    at         TIMESTAMPTZ NOT NULL,
    actor_id   TEXT NOT NULL,          -- 계정 ID. 로그인하지 않은 요청은 빈 문자열
    actor_role TEXT NOT NULL,          -- student, admin, 또는 빈 문자열
    action     TEXT NOT NULL,          -- 예: admin.request, location.received
    target     TEXT NOT NULL,          -- 예: 요청 경로, 대여 ID
    ip         TEXT NOT NULL DEFAULT '',
    detail     JSONB NOT NULL DEFAULT '{}'
);
CREATE INDEX access_logs_at ON access_logs (at);
CREATE INDEX access_logs_actor ON access_logs (actor_id, at);

CREATE FUNCTION access_logs_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'access_logs 는 추가만 할 수 있습니다';
END;
$$;
CREATE TRIGGER access_logs_append_only
    BEFORE UPDATE OR DELETE OR TRUNCATE ON access_logs
    FOR EACH STATEMENT EXECUTE FUNCTION access_logs_append_only();
