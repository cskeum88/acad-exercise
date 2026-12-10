import type { ReactNode } from 'react'
import BaseMap from '../../shared/BaseMap'
import { project } from '../../shared/campus'
import type { LatLng } from '../../shared/campus'

/** 화면 안 확인 창 (window.confirm 을 쓰지 않는다) */
export function Confirm(p: { title: string; children: ReactNode; yesLabel: string; onYes: () => void; onNo: () => void }) {
  return (
    <div className="overlay">
      <div className="dialog" role="dialog" data-testid="confirm-dialog">
        <h2>{p.title}</h2>
        <div className="muted">{p.children}</div>
        <button className="primary" data-testid="confirm-yes" onClick={p.onYes}>
          {p.yesLabel}
        </button>
        <button className="secondary" data-testid="confirm-no" onClick={p.onNo}>
          취소
        </button>
      </div>
    </div>
  )
}

/** 고른 자리 표시 (십자 핀) */
export function PickedPin({ at }: { at: LatLng }) {
  const p = project(at)
  return (
    <g data-testid="picked-pin" transform={`translate(${p.x} ${p.y})`} pointerEvents="none">
      <circle r="12" fill="#ef4444" fillOpacity="0.25" stroke="#ef4444" strokeWidth="2.5" />
      <circle r="3.5" fill="#ef4444" />
    </g>
  )
}

/** 지도를 눌러 자리를 고르는 작은 지도 */
export function PickMap(p: { picked: LatLng | null; onPick: (l: LatLng) => void; testId: string }) {
  return (
    <div className="map-box pick">
      <BaseMap onPick={p.onPick} testId={p.testId}>
        {p.picked && <PickedPin at={p.picked} />}
      </BaseMap>
    </div>
  )
}
