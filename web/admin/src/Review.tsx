import { useState } from 'react'
import { api } from './api'
import { CHARGE_KIND_LABEL, REFUND_REASON_LABEL, kst, won } from './format'
import { useLoad } from './hooks'
import { Confirm } from './ui'

type Pending =
  | { type: 'attempt'; id: string; orderId: string; result: 'approved' | 'failed' }
  | { type: 'refund'; id: string; orderId: string; result: 'done' | 'retry' }

const EXPLAIN: Record<string, string> = {
  approved:
    '승인으로 처리하면 결제는 성립한 것이지만 예약이 이미 풀렸으므로, 학생에게 환불을 요청해요.',
  failed: '실패로 처리하면 선결제는 취소하고, 추가 요금은 미납으로 남아요.',
  done: '토스 상점 화면에서 이 환불이 끝난 것을 확인했을 때만 누르세요. 환불 건을 완료로 닫아요.',
  retry: '같은 환불을 토스에 다시 요청해요.',
}
const LABEL: Record<string, string> = {
  approved: '승인으로 처리',
  failed: '실패로 처리',
  done: '토스에서 환불됨 확인',
  retry: '다시 요청',
}

export default function Review() {
  const { data, error, reload } = useLoad(api.needsReview, 30)
  const [pending, setPending] = useState<Pending | null>(null)
  const [msg, setMsg] = useState('')
  const [err, setErr] = useState('')

  const run = async () => {
    if (!pending) return
    setErr('')
    try {
      if (pending.type === 'attempt') await api.resolveAttempt(pending.id, pending.result)
      else await api.resolveRefund(pending.id, pending.result)
      setMsg(`${pending.orderId}: ${LABEL[pending.result]} 처리했어요`)
    } catch (e) {
      setErr(e instanceof Error ? e.message : '요청에 실패했어요')
    }
    setPending(null)
    await reload()
  }

  const attempts = data?.attempts ?? []
  const refunds = data?.refunds ?? []
  return (
    <section data-testid="review">
      {(error || err) && <p className="error" data-testid="error-message">{err || error}</p>}
      {msg && <p className="banner" data-testid="review-message">{msg}</p>}

      <h2>확인 필요 결제 <small>{attempts.length}건</small></h2>
      <div className="table-wrap">
        <table data-testid="review-attempts">
          <thead>
            <tr>
              <th>주문번호</th>
              <th>종류</th>
              <th>금액</th>
              <th>학생</th>
              <th>요청 시각</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {attempts.map((a) => (
              <tr key={a.id} data-testid={`review-attempt-${a.orderId}`}>
                <td>{a.orderId}</td>
                <td>{CHARGE_KIND_LABEL[a.kind] ?? a.kind}</td>
                <td>{won(a.amount)}</td>
                <td>{a.userName}</td>
                <td>{kst(a.requestedAt)}</td>
                <td className="actions">
                  <button
                    className="primary small"
                    data-testid={`resolve-approved-${a.orderId}`}
                    onClick={() => setPending({ type: 'attempt', id: a.id, orderId: a.orderId, result: 'approved' })}
                  >
                    승인으로 처리
                  </button>
                  <button
                    className="secondary small"
                    data-testid={`resolve-failed-${a.orderId}`}
                    onClick={() => setPending({ type: 'attempt', id: a.id, orderId: a.orderId, result: 'failed' })}
                  >
                    실패로 처리
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
        {attempts.length === 0 && <p className="muted">확인이 필요한 결제가 없어요</p>}
      </div>

      <h2>확인 필요 환불 <small>{refunds.length}건</small></h2>
      <div className="table-wrap">
        <table data-testid="review-refunds">
          <thead>
            <tr>
              <th>주문번호</th>
              <th>금액</th>
              <th>이유</th>
              <th>마지막 오류</th>
              <th>학생</th>
              <th>요청 시각</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {refunds.map((r) => (
              <tr key={r.id} data-testid={`review-refund-${r.id}`}>
                <td>{r.orderId}</td>
                <td>{won(r.amount)}</td>
                <td>{REFUND_REASON_LABEL[r.reason] ?? r.reason}</td>
                <td>{r.lastError ?? '-'}</td>
                <td>{r.userName}</td>
                <td>{kst(r.createdAt)}</td>
                <td className="actions">
                  <button
                    className="primary small"
                    data-testid={`refund-done-${r.id}`}
                    onClick={() => setPending({ type: 'refund', id: r.id, orderId: r.orderId, result: 'done' })}
                  >
                    토스에서 환불됨 확인
                  </button>
                  <button
                    className="secondary small"
                    data-testid={`refund-retry-${r.id}`}
                    onClick={() => setPending({ type: 'refund', id: r.id, orderId: r.orderId, result: 'retry' })}
                  >
                    다시 요청
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
        {refunds.length === 0 && <p className="muted">확인이 필요한 환불이 없어요</p>}
      </div>

      {pending && (
        <Confirm title={`${pending.orderId}: ${LABEL[pending.result]}`} yesLabel={LABEL[pending.result]} onYes={() => void run()} onNo={() => setPending(null)}>
          {EXPLAIN[pending.result]}
        </Confirm>
      )}
    </section>
  )
}
