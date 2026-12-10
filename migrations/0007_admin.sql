-- ④-b 관리: 신고된 기기를 복귀시키면 그 신고를 처리한 것으로 표시한다 (F16).
ALTER TABLE device_reports ADD COLUMN resolved_at TIMESTAMPTZ;
CREATE INDEX device_reports_open ON device_reports (device_id) WHERE resolved_at IS NULL;
