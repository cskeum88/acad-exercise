import { useState } from 'react'
import { api } from './api'
import type { OverdueRental } from './api'
import { DEFAULT_POS } from '../../shared/campus'
import type { LatLng } from '../../shared/campus'
import { KIND_LABEL, kst, won } from './format'
import { useLoad } from './hooks'
import { PickMap } from './ui'

export default function Overdue() {
  const { data, error, reload } = useLoad(api.overdue, 30)
  const [target, setTarget] = useState<OverdueRental | null>(null)
  const [picked, setPicked] = useState<LatLng | null>(null)
  const [result, setResult] = useState('')
  const [err, setErr] = useState('')

  // 이 응답에는 기기 위치가 없으므로, 기기 목록에서 그 기기의 마지막 위치를 찾아 시작 자리로 쓴다. 없으면 캠퍼스 중심.
  const open = async (r: OverdueRental) => {
    setResult('')
    setErr('')
    setTarget(r)
    setPicked(DEFAULT_POS)
    try {
      const d = (await api.devices()).devices.find((x) => x.id === r.deviceId)
      if (d) setPicked({ lat: d.lat, lng: d.lng })
    } catch {
      /* 기본 자리를 그대로 쓴다 */
    }
  }
  const forceEnd = async () => {
    if (!target || !picked) return
    try {
      const r = await api.forceEnd(target.id, picked.lat, picked.lng)
      setResult(`${target.deviceNumber} 강제 종료: ${r.minutes}분 이용, 추가 요금 ${won(r.extraAmount)} (미납으로 남음)`)
      setTarget(null)
    } catch (e) {
      setErr(e instanceof Error ? e.message : '요청에 실패했어요')
    }
    await reload()
  }

  const rows = data?.rentals ?? []
  return (
    <section>
      <h2>이용 시간 초과 <small>30초마다 새로 읽어요</small></h2>
      {(error || err) && <p className="error" data-testid="error-message">{err || error}</p>}
      {result && <p className="banner" data-testid="force-end-result">{result}</p>}
      <div className="table-wrap">
        <table data-testid="overdue-table">
          <thead>
            <tr>
              <th>기기</th>
              <th>이용자</th>
              <th>시작</th>
              <th>이용 시간</th>
              <th>예상 추가 요금</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {rows.map((r) => (
              <tr key={r.id} data-testid={`overdue-${r.deviceNumber}`}>
                <td>
                  <strong>{r.deviceNumber}</strong> {KIND_LABEL[r.kind]}
                </td>
                <td>{r.userName}</td>
                <td>{kst(r.startedAt)}</td>
                <td>
                  {r.minutes}분 <small className="muted">(최대 {r.maxMinutes}분)</small>
                </td>
                <td>{won(r.expectedExtra)}</td>
                <td>
                  <button className="primary small" data-testid={`force-end-${r.deviceNumber}`} onClick={() => void open(r)}>
                    강제 종료
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
        {rows.length === 0 && <p className="muted">시간이 지난 이용이 없어요</p>}
      </div>

      {target && (
        <div className="overlay">
          <div className="dialog wide" role="dialog" data-testid="force-end-dialog">
            <h2>{target.deviceNumber} 강제 종료</h2>
            <p className="muted">기기를 둔 자리를 지도에서 골라 주세요. 추가 요금은 미납으로 남아요.</p>
            <PickMap picked={picked} onPick={setPicked} testId="force-end-map" />
            <button className="primary" data-testid="force-end-confirm" disabled={!picked} onClick={() => void forceEnd()}>
              이 자리에서 종료
            </button>
            <button className="secondary" onClick={() => setTarget(null)}>
              취소
            </button>
          </div>
        </div>
      )}
    </section>
  )
}
