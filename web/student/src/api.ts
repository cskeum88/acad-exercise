export type Kind = 'kickboard' | 'ebike'
export type RentalStatus = 'pending_payment' | 'confirming' | 'reserved' | 'in_use'

export interface Rental {
  id: string
  status: RentalStatus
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
export interface Nearby {
  generatedAt: string
  pollSeconds: number
  devices: Device[]
  shuttles: unknown[]
}
export interface Reservation {
  rentalId: string
  orderId: string
  orderName: string
  amount: number
  payDeadline: string
  checkout: { kind: 'demo' | 'toss'; url?: string; clientKey?: string }
}
export interface ReturnResult {
  minutes: number
  extraAmount: number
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
  meRental: () => request<MeRental>('GET', '/api/me/rental'),
  nearby: () => request<Nearby>('GET', '/api/nearby'),
  reserve: (deviceId: string) => request<Reservation>('POST', '/api/reservations', { deviceId }),
  start: (code: string) => request<{ startedAt: string }>('POST', '/api/rentals/start', { code }),
  consent: (c: { location?: true; license?: true }) => request<void>('POST', '/api/me/consents', c),
  giveBack: (lat: number, lng: number, source: 'gps' | 'map') =>
    request<ReturnResult>('POST', '/api/rentals/return', { lat, lng, source }),
}
