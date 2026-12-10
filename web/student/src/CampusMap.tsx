import type { MouseEvent } from 'react'
import type { Device, Kind } from './api'
import { BUILDINGS, GATE, LAWNS, MAP_H, MAP_W, POND, RADIUS_M, ROADS, TREES, project, unproject } from './campus'
import type { LatLng, Point } from './campus'

// 시연용 가상 캠퍼스 지도 (SVG). 기기 위치는 항상 /api/nearby 에서 받은 값으로 그린다.

export const KIND_COLOR: Record<Kind, string> = { kickboard: '#7c3aed', ebike: '#059669' }

/** 기기 종류 아이콘: 원 안에 킥보드(바 + 발판 + 바퀴) 또는 전기자전거(바퀴 둘 + 프레임) */
export function KindIcon({ kind, size = 24 }: { kind: Kind; size?: number }) {
  return (
    <g transform={`scale(${size / 24}) translate(-12 -12)`}>
      <circle cx="12" cy="12" r="12" fill={KIND_COLOR[kind]} />
      <g stroke="#fff" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" fill="none">
        {kind === 'kickboard' ? (
          <>
            <path d="M16 6.5 L14.5 16 H7.5" />
            <path d="M14 6.5 H18" />
            <circle cx="7.5" cy="17" r="1.4" />
            <circle cx="15.5" cy="17" r="1.4" />
          </>
        ) : (
          <>
            <circle cx="7" cy="15" r="3.2" />
            <circle cx="17" cy="15" r="3.2" />
            <path d="M7 15 L10.5 9 H15 L17 15 M10.5 9 L12.5 15 H7" />
            <path d="M14 7.5 H16.5" />
          </>
        )}
      </g>
    </g>
  )
}

/**
 * 같은 자리(반납 위치가 겹침)에 있는 기기 표시를 둥글게 벌린다. 화면 표시만 바꾸고, 거리 계산은 실제 위치로 한다.
 */
function spread(devices: Device[]): Map<string, Point> {
  const groups: { at: Point; ids: string[] }[] = []
  for (const d of devices) {
    const p = project(d)
    const g = groups.find((g) => Math.hypot(g.at.x - p.x, g.at.y - p.y) < 14)
    if (g) g.ids.push(d.id)
    else groups.push({ at: p, ids: [d.id] })
  }
  const out = new Map<string, Point>()
  for (const g of groups) {
    const n = g.ids.length
    g.ids.forEach((id, i) => {
      const a = (2 * Math.PI * i) / n - Math.PI / 2
      const r = n > 1 ? 20 : 0
      out.set(id, { x: g.at.x + r * Math.cos(a), y: g.at.y + r * Math.sin(a) })
    })
  }
  return out
}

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
  onSelect: (id: string) => void
  onMove: (p: LatLng) => void
}

export default function CampusMap({ devices, me, selectedId, showLine, inRange, reserved, riding, onSelect, onMove }: Props) {
  const m = project(me)
  const sel = devices.find((d) => d.id === selectedId)
  const shown = spread(devices)
  const at = (d: Device) => shown.get(d.id) ?? project(d)

  // 화면 좌표를 지도 좌표로 바꿔 "내 위치"를 옮긴다 (시연용).
  const click = (e: MouseEvent<SVGSVGElement>) => {
    const svg = e.currentTarget
    const ctm = svg.getScreenCTM()
    if (!ctm) return
    const pt = new DOMPoint(e.clientX, e.clientY).matrixTransform(ctm.inverse())
    const p: Point = { x: Math.min(MAP_W, Math.max(0, pt.x)), y: Math.min(MAP_H, Math.max(0, pt.y)) }
    onMove(unproject(p))
  }

  return (
    <svg
      className="campus"
      data-testid="campus-map"
      viewBox={`0 0 ${MAP_W} ${MAP_H}`}
      onClick={click}
      role="img"
      aria-label="가상 캠퍼스 지도"
    >
      <rect width={MAP_W} height={MAP_H} fill="#eef3ea" />
      {LAWNS.map((l, i) => (
        <ellipse key={i} cx={l.x} cy={l.y} rx={l.rx} ry={l.ry} fill="#dcebd2" />
      ))}
      <ellipse cx={POND.x} cy={POND.y} rx={POND.rx} ry={POND.ry} fill="#bcd9f2" />
      {TREES.map((t, i) => (
        <circle key={i} cx={t.x} cy={t.y} r="7" fill="#c3dcb5" />
      ))}

      {ROADS.map((r, i) => {
        const pts = r.map((p) => `${p.x},${p.y}`).join(' ')
        return (
          <g key={i} fill="none" strokeLinejoin="round" strokeLinecap="round">
            <polyline points={pts} stroke="#d5dae2" strokeWidth="16" />
            <polyline points={pts} stroke="#fff" strokeWidth="12" />
          </g>
        )
      })}

      {BUILDINGS.map((b) => {
        const c = project(b.at)
        const fill = b.kind === 'field' ? '#b9d9a0' : b.kind === 'gym' ? '#e4d9c6' : '#e3e7ee'
        return (
          <g key={b.name}>
            <rect
              x={c.x - b.w / 2}
              y={c.y - b.h / 2}
              width={b.w}
              height={b.h}
              rx={b.kind === 'field' ? 36 : 6}
              fill={fill}
              stroke={b.kind === 'field' ? '#fff' : '#b8bfcc'}
              strokeWidth={b.kind === 'field' ? 4 : 2}
            />
            {b.kind === 'field' && (
              <rect x={c.x - 50} y={c.y - 26} width="100" height="52" rx="22" fill="none" stroke="#fff" strokeWidth="2" />
            )}
            <text className="map-label" x={c.x} y={c.y + 5} textAnchor="middle">
              {b.name}
            </text>
          </g>
        )
      })}

      {(() => {
        const g = project(GATE.at)
        return (
          <g>
            <rect x={g.x - 22} y={g.y - 16} width="8" height="16" fill="#94a3b8" />
            <rect x={g.x + 14} y={g.y - 16} width="8" height="16" fill="#94a3b8" />
            <text className="map-label" x={g.x} y={g.y - 22} textAnchor="middle">
              {GATE.name}
            </text>
          </g>
        )
      })()}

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
    </svg>
  )
}
