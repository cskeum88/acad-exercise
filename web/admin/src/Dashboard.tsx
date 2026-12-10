import { api } from './api'
import { kst, won } from './format'
import { useLoad } from './hooks'

function Stat(p: { label: string; value: string | number; warn?: boolean; id: string }) {
  return (
    <div className={`stat ${p.warn ? 'warn' : ''}`} data-testid={`stat-${p.id}`}>
      <span className="muted">{p.label}</span>
      <strong>{p.value}</strong>
    </div>
  )
}

export default function Dashboard() {
  const { data: d, error } = useLoad(api.dashboard, 30)
  return (
    <section data-testid="dashboard">
      {error && <p className="error" data-testid="error-message">{error}</p>}
      {d && (
        <>
          <h2>기기 <small>{kst(d.generatedAt)} 기준</small></h2>
          <div className="stats">
            <Stat id="devices-total" label="전체" value={d.devices.total} />
            <Stat id="devices-available" label="빌릴 수 있음" value={d.devices.available} />
            <Stat id="devices-reserved" label="예약 중" value={d.devices.reserved} />
            <Stat id="devices-inuse" label="이용 중" value={d.devices.inUse} />
            <Stat id="devices-hidden" label="숨김(점검·수리 등)" value={d.devices.hidden} />
          </div>
          <h2>오늘</h2>
          <div className="stats">
            <Stat id="today-rentals" label="대여" value={d.today.rentals} />
            <Stat id="today-paid" label="결제 금액" value={won(d.today.paidAmount)} />
            <Stat id="today-refunded" label="환불 금액" value={won(d.today.refundedAmount)} />
          </div>
          <h2>확인할 일</h2>
          <div className="stats">
            <Stat id="unpaid" label={`미납 ${d.unpaid.count}건`} value={won(d.unpaid.amount)} warn={d.unpaid.count > 0} />
            <Stat id="review-attempts" label="확인 필요 결제" value={d.needsReview.attempts} warn={d.needsReview.attempts > 0} />
            <Stat id="review-refunds" label="확인 필요 환불" value={d.needsReview.refunds} warn={d.needsReview.refunds > 0} />
            <Stat id="overdue" label="이용 시간 초과" value={d.overdue} warn={d.overdue > 0} />
          </div>
        </>
      )}
    </section>
  )
}
