export const won = (n: number) => `${n.toLocaleString('ko-KR')}원`
/** 한국 시간으로 보여 준다. */
export const kst = (iso: string | null | undefined) =>
  iso ? new Date(iso).toLocaleString('ko-KR', { timeZone: 'Asia/Seoul', hour12: false }) : '-'
export const KIND_LABEL = { kickboard: '킥보드', ebike: '전기자전거' } as const
export const OPS_LABEL: Record<string, string> = {
  active: '운영 중',
  needs_check: '점검 필요',
  repair: '수리 중',
  charging: '충전 중',
  reported: '신고됨',
}
/** 환불 이유 (서버가 기록하는 코드) */
export const REFUND_REASON_LABEL: Record<string, string> = {
  hold_expired: '예약 유지 시간 초과',
  paid_too_late: '풀린 예약의 늦은 승인',
  device_reported: '이용 전 고장 신고',
  pay_deadline: '결제 제한 시간 초과',
  duplicate_payment: '같은 요금의 두 번째 승인',
}
/** 낼 돈 종류 */
export const CHARGE_KIND_LABEL: Record<string, string> = { prepaid: '선결제', extra: '추가 요금' }
export const REPORT_LABEL: Record<string, string> = { broken: '고장', missing: '기기 없음', battery: '배터리 방전' }
export const RENTAL_LABEL: Record<string, string> = {
  pending_payment: '결제 대기',
  confirming: '결제 확인 중',
  reserved: '예약 확정',
  in_use: '이용 중',
}
