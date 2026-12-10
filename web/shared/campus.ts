// 시연용 가상 캠퍼스. 실제 지도(네이버)는 ⑤에서 이 모듈을 대신한다. 학생 화면과 관리자 화면이 함께 쓴다.
// 좌표는 위도·경도를 미터로 편 평면(x: 동쪽, y: 남쪽)에 올려서 그린다. 1 단위 = 1 m.

export const BOUNDS = { south: 37.564, north: 37.569, west: 126.974, east: 126.982 }
const M_PER_DEG_LNG = 88190
const M_PER_DEG_LAT = 111320
export const MAP_W = Math.round((BOUNDS.east - BOUNDS.west) * M_PER_DEG_LNG)
export const MAP_H = Math.round((BOUNDS.north - BOUNDS.south) * M_PER_DEG_LAT)

/** 반경 300 m (F03) 와 걸음 속도 (80 m/분) */
export const RADIUS_M = 300
const WALK_M_PER_MIN = 80

export interface LatLng {
  lat: number
  lng: number
}
export interface Point {
  x: number
  y: number
}

export const project = (p: LatLng): Point => ({
  x: (p.lng - BOUNDS.west) * M_PER_DEG_LNG,
  y: (BOUNDS.north - p.lat) * M_PER_DEG_LAT,
})
export const unproject = (p: Point): LatLng => ({
  lat: BOUNDS.north - p.y / M_PER_DEG_LAT,
  lng: BOUNDS.west + p.x / M_PER_DEG_LNG,
})
export const inBounds = (p: LatLng) =>
  p.lat >= BOUNDS.south && p.lat <= BOUNDS.north && p.lng >= BOUNDS.west && p.lng <= BOUNDS.east

export const distanceM = (a: LatLng, b: LatLng) => {
  const pa = project(a)
  const pb = project(b)
  return Math.hypot(pa.x - pb.x, pa.y - pb.y)
}
export const walkMinutes = (m: number) => Math.max(1, Math.ceil(m / WALK_M_PER_MIN))

/** "내 위치" 기본값: 학생회관 앞 */
export const DEFAULT_POS: LatLng = { lat: 37.566, lng: 126.9776 }

export interface Building {
  name: string
  at: LatLng
  w: number
  h: number
  kind: 'building' | 'field' | 'gym'
}
export const BUILDINGS: Building[] = [
  { name: '학생회관', at: { lat: 37.5662, lng: 126.9778 }, w: 60, h: 36, kind: 'building' },
  { name: '중앙도서관', at: { lat: 37.568, lng: 126.976 }, w: 90, h: 50, kind: 'building' },
  { name: '공학관', at: { lat: 37.5652, lng: 126.9802 }, w: 64, h: 40, kind: 'building' },
  { name: '기숙사', at: { lat: 37.5684, lng: 126.9806 }, w: 80, h: 56, kind: 'building' },
  { name: '체육관', at: { lat: 37.5656, lng: 126.9752 }, w: 60, h: 44, kind: 'gym' },
  { name: '대운동장', at: { lat: 37.5677, lng: 126.9787 }, w: 150, h: 95, kind: 'field' },
]
/** 정문은 남쪽 가장자리의 문기둥 */
export const GATE: { name: string; at: LatLng } = { name: '정문', at: { lat: 37.5642, lng: 126.976 } }

// 길: 미터 평면의 꺾은선
export const ROADS: Point[][] = [
  [{ x: 176, y: 534 }, { x: 176, y: 345 }, { x: 546, y: 345 }, { x: 546, y: 403 }],
  [{ x: 176, y: 345 }, { x: 176, y: 205 }, { x: 582, y: 205 }, { x: 582, y: 95 }],
  [{ x: 176, y: 205 }, { x: 176, y: 136 }],
  [{ x: 414, y: 205 }, { x: 414, y: 192 }],
  [{ x: 176, y: 378 }, { x: 136, y: 378 }],
  [{ x: 270, y: 345 }, { x: 270, y: 205 }],
  [{ x: 335, y: 345 }, { x: 335, y: 330 }],
  [{ x: 546, y: 345 }, { x: 690, y: 345 }],
  // 셔틀 순환 노선이 지나는 길
  [{ x: 582, y: 205 }, { x: 582, y: 345 }],
  [{ x: 335, y: 345 }, { x: 335, y: 520 }, { x: 176, y: 520 }],
]
export const LAWNS: { x: number; y: number; rx: number; ry: number }[] = [
  { x: 110, y: 235, rx: 62, ry: 42 },
  { x: 450, y: 300, rx: 70, ry: 34 },
  { x: 640, y: 250, rx: 48, ry: 60 },
  { x: 90, y: 90, rx: 56, ry: 46 },
  { x: 300, y: 470, rx: 120, ry: 40 },
]
export const POND = { x: 650, y: 470, rx: 40, ry: 24 }
export const TREES: Point[] = [
  { x: 40, y: 300 }, { x: 60, y: 460 }, { x: 230, y: 410 }, { x: 380, y: 400 }, { x: 440, y: 500 },
  { x: 500, y: 250 }, { x: 620, y: 150 }, { x: 680, y: 60 }, { x: 250, y: 60 }, { x: 330, y: 160 },
  { x: 520, y: 140 }, { x: 40, y: 150 }, { x: 600, y: 520 }, { x: 140, y: 480 }, { x: 230, y: 250 },
]

/** 셔틀 노선 R1 "캠퍼스 순환": 정류장을 순서대로 돌고 처음으로 돌아온다. 서버가 같은 좌표를 심는다. */
export const SHUTTLE_ROUTE: { id: string; name: string; stops: (LatLng & { name: string })[] } = {
  id: 'R1',
  name: '캠퍼스 순환',
  stops: [
    { name: '정문', lat: 37.56433, lng: 126.976 },
    { name: '체육관', lat: 37.5656, lng: 126.976 },
    { name: '중앙도서관', lat: 37.56716, lng: 126.976 },
    { name: '기숙사', lat: 37.56716, lng: 126.9806 },
    { name: '공학관', lat: 37.5659, lng: 126.9806 },
    { name: '학생회관', lat: 37.5659, lng: 126.9778 },
    { name: '주차장', lat: 37.56433, lng: 126.9778 },
  ],
}

/** 같은 자리에 겹친 점들을 둥글게 벌려 화면 위치를 돌려준다. 표시만 바꾸고 거리 계산은 실제 위치로 한다. */
export function spreadPoints(items: (LatLng & { id: string })[]): Map<string, Point> {
  const groups: { at: Point; ids: string[] }[] = []
  for (const d of items) {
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
