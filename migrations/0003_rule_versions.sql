-- 운영 규칙 버전 (implementation-plan.md 3.4, 3.8, 원칙 11)
-- 운영 규칙 모듈이 검사를 통과한 규칙 파일을 적용하기 전에 먼저 여기에 저장한다.
-- 가장 큰 version 이 마지막 정상 규칙이다. 재시작할 때 파일이 깨져 있으면 이 값으로 계속 동작한다.
CREATE TABLE rule_versions (
    version    INT PRIMARY KEY,       -- 1부터 1씩 늘어난다. 서버가 둘 동시에 저장하면 한쪽이 고유 제약에 걸린다
    content    TEXT NOT NULL,         -- 검사를 통과한 규칙 파일 원문
    rules      JSONB NOT NULL,        -- 파싱한 규칙 (예약 때 대여에 복사하는 모양과 같다)
    applied_at TIMESTAMPTZ NOT NULL   -- 반영 시각
);
