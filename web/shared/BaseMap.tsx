import type { MouseEvent, ReactNode } from 'react'
import { BUILDINGS, GATE, LAWNS, MAP_H, MAP_W, POND, ROADS, SHUTTLE_ROUTE, TREES, project, unproject } from './campus'
import type { LatLng, Point } from './campus'

// 시연용 가상 캠퍼스 바탕 지도 (SVG). 학생·관리자 화면이 같이 쓰고, 위에 올리는 표시는 children 으로 받는다.

export type Kind = 'kickboard' | 'ebike'
export const KIND_COLOR: Record<Kind, string> = { kickboard: '#7c3aed', ebike: '#059669' }
export const SHUTTLE_COLOR = '#0891b2'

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

/** 셔틀 아이콘: 둥근 버스 */
export function BusIcon({ size = 28 }: { size?: number }) {
  return (
    <g transform={`scale(${size / 28}) translate(-14 -14)`}>
      <rect x="2" y="3" width="24" height="22" rx="7" fill={SHUTTLE_COLOR} stroke="#fff" strokeWidth="2" />
      <rect x="6" y="7" width="16" height="7" rx="2" fill="#fff" />
      <circle cx="9" cy="19.5" r="1.8" fill="#fff" />
      <circle cx="19" cy="19.5" r="1.8" fill="#fff" />
    </g>
  )
}

interface Props {
  children?: ReactNode
  /** 지도를 눌렀을 때 그 자리의 위도·경도 */
  onPick?: (p: LatLng) => void
  testId?: string
  showRoute?: boolean
}

export default function BaseMap({ children, onPick, testId = 'campus-map', showRoute = true }: Props) {
  // 화면 좌표를 지도 좌표로 바꾼다.
  const click = (e: MouseEvent<SVGSVGElement>) => {
    if (!onPick) return
    const ctm = e.currentTarget.getScreenCTM()
    if (!ctm) return
    const pt = new DOMPoint(e.clientX, e.clientY).matrixTransform(ctm.inverse())
    const p: Point = { x: Math.min(MAP_W, Math.max(0, pt.x)), y: Math.min(MAP_H, Math.max(0, pt.y)) }
    onPick(unproject(p))
  }
  const loop = [...SHUTTLE_ROUTE.stops, SHUTTLE_ROUTE.stops[0]].map((s) => project(s))

  return (
    <svg
      className="campus"
      data-testid={testId}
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

      {showRoute && (
        <g data-testid="shuttle-route">
          <polyline
            points={loop.map((p) => `${p.x},${p.y}`).join(' ')}
            fill="none"
            stroke={SHUTTLE_COLOR}
            strokeOpacity="0.45"
            strokeWidth="5"
            strokeLinejoin="round"
            strokeLinecap="round"
            strokeDasharray="2 9"
          />
          {loop.slice(0, -1).map((p, i) => (
            <g key={i}>
              <circle cx={p.x} cy={p.y} r="5" fill="#fff" stroke={SHUTTLE_COLOR} strokeWidth="2.5" />
              <text className="stop-label" x={p.x + 9} y={p.y + 14}>
                {SHUTTLE_ROUTE.stops[i].name}
              </text>
            </g>
          ))}
        </g>
      )}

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
            <text className="map-label" x={g.x} y={g.y + 14} textAnchor="middle">
              {GATE.name}
            </text>
          </g>
        )
      })()}

      {children}
    </svg>
  )
}
