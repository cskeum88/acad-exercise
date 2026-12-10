export type Kind = 'kickboard' | 'ebike'
export type RentalStatus = 'pending_payment' | 'confirming' | 'reserved' | 'in_use'

export interface Rental {
  id: string
  status: RentalStatus
  deviceId: string
  deviceNumber: string
  kind: Kind
  payDeadline: string
  holdUntil: string | null
  startedAt: string | null
  elapsedMinutes: number
  expectedExtra: number
}
export interface MeRental {
  rental: Rental | null
  unpaid: { amount: number } | null
}
export interface Device {
  id: string
  number: string
  kind: Kind
  lat: number
  lng: number
  prepaidFee: number
  extraFee: number
}
export interface Rules {
  prepaidMinutes: number
  extraUnitMinutes: number
  extraGraceMinutes: number
}
export interface Shuttle {
  routeId: string
  routeName: string
  lat: number
  lng: number
  nextStop: string
  etaMinutes: number
  stale: boolean
}
export interface Nearby {
  generatedAt: string
  pollSeconds: number
  rules: Rules
  devices: Device[]
  shuttles: Shuttle[]
}
export interface Reservation {
  rentalId: string
  orderId: string
  orderName: string
  amount: number
  payDeadline: string
  checkout: Checkout
}
export interface Checkout {
  kind: 'demo' | 'toss'
  url?: string
  clientKey?: string
}
export interface ReturnResult {
  minutes: number
  extraAmount: number
  orderId?: string
  checkout?: Checkout
}
export interface UnpaidPay {
  orderId: string
  amount: number
  checkout: Checkout
}
export type ReportKind = 'broken' | 'missing' | 'battery'

export class ApiError extends Error {
  status: number
  code: string
  constructor(status: number, code: string, message: string) {
    super(message)
    this.status = status
    this.code = code
  }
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
      /* non-JSON error body */
    }
    throw new ApiError(res.status, code, message)
  }
  if (res.status === 204) return undefined as T
  return (await res.json()) as T
}

export const api = {
  logout: () => request<void>('POST', '/auth/logout'),
  meRental: () => request<MeRental>('GET', '/api/me/rental'),
  nearby: () => request<Nearby>('GET', '/api/nearby'),
  reserve: (deviceId: string) => request<Reservation>('POST', '/api/reservations', { deviceId }),
  start: (code: string) => request<{ startedAt: string }>('POST', '/api/rentals/start', { code }),
  consent: (c: { location?: true; license?: true }) => request<void>('POST', '/api/me/consents', c),
  unpaidPay: () => request<UnpaidPay>('POST', '/api/unpaid/pay'),
  report: (deviceId: string, kind: ReportKind, memo: string) =>
    request<{ refunded: boolean }>('POST', '/api/reports', { deviceId, kind, memo }),
  giveBack: (lat: number, lng: number, source: 'gps' | 'map') =>
    request<ReturnResult>('POST', '/api/rentals/return', { lat, lng, source }),
}
