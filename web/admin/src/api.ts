// 관리자 API (/api/admin/...). 값은 docs/implementation-plan.md 3.5 "관리자 API의 주고받는 값"을 따른다.
import type { Kind } from '../../shared/BaseMap'

export type OpsStatus = 'active' | 'needs_check' | 'repair' | 'charging' | 'reported'
export type SettableStatus = 'active' | 'needs_check' | 'repair' | 'charging'

export interface Dashboard {
  generatedAt: string
  devices: { total: number; available: number; reserved: number; inUse: number; hidden: number }
  today: { rentals: number; paidAmount: number; refundedAmount: number }
  unpaid: { count: number; amount: number }
  needsReview: { attempts: number; refunds: number }
  overdue: number
}
export interface AdminDevice {
  id: string
  number: string
  kind: Kind
  opsStatus: OpsStatus
  lat: number
  lng: number
  rental: null | { id: string; status: string; userName: string; startedAt: string | null }
  reports: { kind: string; memo: string; createdAt: string }[]
}
export interface OverdueRental {
  id: string
  deviceId: string
  deviceNumber: string
  kind: Kind
  userName: string
  subjectId: string
  startedAt: string
  minutes: number
  maxMinutes: number
  expectedExtra: number
}
export interface ReviewAttempt {
  id: string
  orderId: string
  kind: string
  amount: number
  userName: string
  requestedAt: string
}
export interface ReviewRefund {
  id: string
  orderId: string
  amount: number
  reason: string
  lastError: string | null
  createdAt: string
  userName: string
}
// 규칙 값의 안쪽 모양은 문서에 없으므로 그대로 받아 화면에서 풀어 보여 준다.
export interface AdminRules {
  version: number | string
  appliedAt: string
  lastError: string | null
  lastErrorAt: string | null
  time: Record<string, unknown>
  license: Record<string, unknown>
  fees: Record<string, unknown>
  privacy: Record<string, unknown>
}

export class ApiError extends Error {
  status: number
  code: string
  constructor(status: number, code: string, message: string) {
    super(message)
    this.status = status
    this.code = code
  }
}

// 로그인이 풀리면 화면 전체를 로그인 안내로 바꾼다 (App 이 등록한다).
let onAuthError: (status: number) => void = () => undefined
export const setAuthHandler = (fn: (status: number) => void) => {
  onAuthError = fn
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetch(path, {
    method,
    credentials: 'same-origin',
    headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  if (!res.ok) {
    let code = 'UNKNOWN'
    let message = '요청에 실패했어요'
    try {
      const j = (await res.json()) as { code?: string; message?: string }
      code = j.code ?? code
      message = j.message ?? message
    } catch {
      /* JSON 이 아닌 오류 본문 */
    }
    if (res.status === 401 || res.status === 403) onAuthError(res.status)
    throw new ApiError(res.status, code, message)
  }
  if (res.status === 204) return undefined as T
  return (await res.json()) as T
}

const A = '/api/admin'
export const api = {
  logout: () => request<void>('POST', '/auth/logout'),
  dashboard: () => request<Dashboard>('GET', `${A}/dashboard`),
  devices: () => request<{ devices: AdminDevice[] }>('GET', `${A}/devices`),
  register: (kind: Kind, lat: number, lng: number) =>
    request<{ id: string; number: string; kind: Kind; qrUrl: string }>('POST', `${A}/devices`, { kind, lat, lng }),
  locate: (id: string, lat: number, lng: number) => request<void>('PUT', `${A}/devices/${id}/location`, { lat, lng }),
  setStatus: (id: string, status: SettableStatus) => request<void>('PUT', `${A}/devices/${id}/status`, { status }),
  overdue: () => request<{ rentals: OverdueRental[] }>('GET', `${A}/rentals/overdue`),
  forceEnd: (id: string, lat: number, lng: number) =>
    request<{ minutes: number; extraAmount: number }>('POST', `${A}/rentals/${id}/force-end`, { lat, lng }),
  needsReview: () => request<{ attempts: ReviewAttempt[]; refunds: ReviewRefund[] }>('GET', `${A}/payments/needs-review`),
  resolveAttempt: (id: string, result: 'approved' | 'failed') =>
    request<void>('POST', `${A}/payments/${id}/resolve`, { result }),
  resolveRefund: (id: string, result: 'done' | 'retry') => request<void>('POST', `${A}/refunds/${id}/resolve`, { result }),
  rules: () => request<AdminRules>('GET', `${A}/rules`),
}
