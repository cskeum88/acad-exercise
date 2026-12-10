import { useEffect, useState } from 'react'
import type { Device, Kind, Rental, ReportKind, ReturnResult, Rules } from './api'
import { walkMinutes } from '../../shared/campus'

export const KIND_LABEL: Record<Kind, string> = { kickboard: '킥보드', ebike: '전기자전거' }
export const won = (n: number) => `${n.toLocaleString('ko-KR')}원`

const STATUS_CHIP: Record<Rental['status'], string> = {
  pending_payment: '결제 대기 중',
  confirming: '결제 확인 중',
  reserved: '예약 확정',
  in_use: '이용 중',
}

/** 1초마다 현재 시각(클라이언트 시계)을 갱신한다. 화면에 시간이 흐르는 곳에서만 쓴다. */
function useNow(): number {
  const [now, setNow] = useState(Date.now())
  useEffect(() => {
    const t = window.setInterval(() => setNow(Date.now()), 1000)
    return () => window.clearInterval(t)
  }, [])
  return now
}

const mmss = (sec: number) => {
  const s = Math.max(0, Math.floor(sec))
  return `${String(Math.floor(s / 60)).padStart(2, '0')}:${String(s % 60).padStart(2, '0')}`
}

export function RentalPanel(p: { rental: Rental; onStart: () => void; onReturn: () => void; onReport: () => void }) {
  const { rental } = p
  const now = useNow()
  const left = (iso: string | null) => (iso ? (new Date(iso).getTime() - now) / 1000 : 0)
  return (
    <section className="card panel" data-testid="rental-status" data-status={rental.status}>
      <div className="row">
        <p className="device" data-testid="rental-device">
          <span className={`dot ${rental.kind}`} />
          <strong>{rental.deviceNumber}</strong> {KIND_LABEL[rental.kind]}
        </p>
        <span className={`chip ${rental.status}`}>{STATUS_CHIP[rental.status]}</span>
      </div>
      {rental.status === 'pending_payment' && (
        <p className="timer-line">
          결제 마감까지 <strong data-testid="pay-countdown">{mmss(left(rental.payDeadline))}</strong>
        </p>
      )}
      {rental.status === 'confirming' && <p className="muted">결제 결과를 확인하고 있어요. 잠시만 기다려 주세요</p>}
      {rental.status === 'reserved' && (
        <>
          <p className="timer-line">
            이용 시작까지 남은 시간 <strong data-testid="hold-countdown">{mmss(left(rental.holdUntil))}</strong>
          </p>
          <button className="primary big" data-testid="start-button" onClick={p.onStart}>
            {rental.deviceNumber} 이용 시작
          </button>
          <button className="secondary" data-testid="report-button" onClick={p.onReport}>
            고장·분실 신고
          </button>
        </>
      )}
      {rental.status === 'in_use' && (
        <>
          <p className="timer-line">
            이용 시간{' '}
            <strong data-testid="elapsed">
              {rental.startedAt ? mmss((now - new Date(rental.startedAt).getTime()) / 1000) : `${rental.elapsedMinutes}분`}
            </strong>
          </p>
          <p className="muted" data-testid="expected-extra">
            예상 추가 요금 {won(rental.expectedExtra)}
          </p>
          <button className="primary big" data-testid="return-button" onClick={p.onReturn}>
            반납
          </button>
          <button className="secondary" data-testid="report-button" onClick={p.onReport}>
            고장·분실 신고
          </button>
        </>
      )}
    </section>
  )
}

export function feeText(d: Device, rules: Rules | null): string {
  if (!rules) return `선결제 ${won(d.prepaidFee)}`
  const free = rules.prepaidMinutes + rules.extraGraceMinutes
  const grace = rules.extraGraceMinutes > 0 ? ` (${free}분까지 추가 요금 없음)` : ''
  return `${rules.prepaidMinutes}분 ${won(d.prepaidFee)} · 이후 ${rules.extraUnitMinutes}분마다 ${won(d.extraFee)}${grace}`
}

export function DeviceDetail(p: { device: Device; dist: number; rules: Rules | null; canReserve: boolean; onReserve: () => void; onClose: () => void }) {
  const { device: d } = p
  return (
    <section className="card detail" data-testid="device-detail">
      <div className="row">
        <p className="device">
          <span className={`dot ${d.kind}`} />
          <strong data-testid="detail-number">{d.number}</strong> {KIND_LABEL[d.kind]}
        </p>
        <button className="icon-btn" aria-label="닫기" onClick={p.onClose}>
          ×
        </button>
      </div>
      <p className="muted">
        내 위치에서 {Math.round(p.dist)}m · 걸어서 약 {walkMinutes(p.dist)}분
      </p>
      <p data-testid="detail-fee">{feeText(d, p.rules)}</p>
      {p.canReserve && (
        <button className="primary big" data-testid="detail-reserve" onClick={p.onReserve}>
          이 기기 예약
        </button>
      )}
    </section>
  )
}

export function ReturnCard(p: { result: ReturnResult; onPay: () => void; onClose: () => void }) {
  const { result: r } = p
  return (
    <section className="card result" data-testid="return-result">
      <p>
        반납 완료: {r.minutes}분 이용, 추가 요금 {won(r.extraAmount)}
      </p>
      {r.checkout ? (
        <>
          <button className="primary" data-testid="pay-extra" onClick={p.onPay}>
            추가 요금 결제
          </button>
          <button className="secondary" data-testid="pay-later" onClick={p.onClose}>
            나중에 결제
          </button>
        </>
      ) : (
        <button className="secondary" data-testid="return-close" onClick={p.onClose}>
          닫기
        </button>
      )}
    </section>
  )
}

const REPORT_CHOICES: { kind: ReportKind; label: string }[] = [
  { kind: 'broken', label: '고장' },
  { kind: 'missing', label: '기기 없음' },
  { kind: 'battery', label: '배터리 방전' },
]

export function ReportDialog(p: { onSubmit: (kind: ReportKind, memo: string) => void; onCancel: () => void }) {
  const [kind, setKind] = useState<ReportKind | null>(null)
  const [memo, setMemo] = useState('')
  return (
    <div className="overlay">
      <div className="dialog" role="dialog" data-testid="report-dialog">
        <h2>고장·분실 신고</h2>
        <div className="choices">
          {REPORT_CHOICES.map((c) => (
            <button
              key={c.kind}
              className={`choice ${kind === c.kind ? 'on' : ''}`}
              aria-pressed={kind === c.kind}
              data-testid={`report-kind-${c.kind}`}
              onClick={() => setKind(c.kind)}
            >
              {c.label}
            </button>
          ))}
        </div>
        <textarea
          data-testid="report-memo"
          placeholder="메모 (선택)"
          value={memo}
          onChange={(e) => setMemo(e.target.value)}
          rows={3}
        />
        <button className="primary" data-testid="report-submit" disabled={!kind} onClick={() => kind && p.onSubmit(kind, memo)}>
          신고하기
        </button>
        <button className="secondary" data-testid="report-cancel" onClick={p.onCancel}>
          취소
        </button>
      </div>
    </div>
  )
}
