import type { Device, Shuttle } from './api'
import BaseMap, { BusIcon, KindIcon } from '../../shared/BaseMap'
import type { Kind } from '../../shared/BaseMap'
import { RADIUS_M, project, spreadPoints } from '../../shared/campus'
import type { LatLng } from '../../shared/campus'

// 학생 화면의 지도 표시: 기기, 셔틀, 내 위치. 바탕 지도는 shared/BaseMap. 기기 위치는 항상 /api/nearby 값으로 그린다.

interface Props {
  devices: Device[]
  me: LatLng
  selectedId: string | null
  showLine: boolean
  /** 반경 안에 있는 기기 id (밖은 흐리게) */
  inRange: Set<string>
  /** 예약한 기기의 위치 (예약 확정 중 강조) */
  reserved: (LatLng & { number: string; kind: Kind }) | null
  /** 이용 중이면 내 위치와 함께 움직이는 기기 종류 */
  riding: Kind | null
  shuttles: Shuttle[]
  onSelect: (id: string) => void
  onMove: (p: LatLng) => void
}

export default function CampusMap({ shuttles, devices, me, selectedId, showLine, inRange, reserved, riding, onSelect, onMove }: Props) {
  const m = project(me)
  const sel = devices.find((d) => d.id === selectedId)
  const shown = spreadPoints(devices)
  const at = (d: Device) => shown.get(d.id) ?? project(d)

  return (
    <BaseMap onPick={onMove}>
      {/* 반경 300 m (F03) */}
      <circle cx={m.x} cy={m.y} r={RADIUS_M} fill="#2563eb" fillOpacity="0.07" stroke="#2563eb" strokeOpacity="0.45" strokeWidth="2" strokeDasharray="6 6" />

      {showLine && sel && (
        <line
          data-testid="nearest-line"
          x1={m.x}
          y1={m.y}
          x2={at(sel).x}
          y2={at(sel).y}
          stroke="#2563eb"
          strokeWidth="3"
          strokeDasharray="8 6"
          strokeLinecap="round"
        />
      )}

      {reserved && (
        <g transform={`translate(${project(reserved).x} ${project(reserved).y})`} data-testid="reserved-marker">
          <circle r="22" fill="none" stroke="#f59e0b" strokeWidth="4" className="pulse-ring" />
          <KindIcon kind={reserved.kind} size={26} />
        </g>
      )}

      {devices.map((d) => {
        const p = at(d)
        const on = d.id === selectedId
        return (
          <g
            key={d.id}
            data-testid={`marker-${d.number}`}
            transform={`translate(${p.x} ${p.y})`}
            opacity={inRange.has(d.id) ? 1 : 0.4}
            className="marker"
            onClick={(e) => {
              e.stopPropagation()
              onSelect(d.id)
            }}
          >
            <circle r="20" fill="transparent" />
            {on && <circle r="19" fill="none" stroke="#f59e0b" strokeWidth="4" />}
            <circle r="14.5" fill="#fff" />
            <KindIcon kind={d.kind} size={on ? 28 : 24} />
            <text className="marker-label" y="30" textAnchor="middle">
              {d.number}
            </text>
          </g>
        )
      })}

      {shuttles.map((s) => {
        const p = project(s)
        return (
          <g key={s.routeId} data-testid={`shuttle-${s.routeId}`} transform={`translate(${p.x} ${p.y})`} opacity={s.stale ? 0.4 : 1} pointerEvents="none">
            <BusIcon size={30} />
            <text className="marker-label" y="26" textAnchor="middle">
              {s.routeName}
            </text>
          </g>
        )
      })}

      {/* 내 위치 */}
      <g transform={`translate(${m.x} ${m.y})`} data-testid="my-position">
        <circle r="26" fill="#2563eb" className="pulse" />
        <circle r="9" fill="#2563eb" stroke="#fff" strokeWidth="3.5" />
        {riding && (
          <g transform="translate(15 -15)">
            <circle r="14.5" fill="#fff" />
            <KindIcon kind={riding} size={24} />
          </g>
        )}
      </g>
    </BaseMap>
  )
}
