import { useCallback, useEffect, useState } from 'react'
import { api, ApiError } from './api'
import { requestTossPayment } from './toss'
import type { Device, MeRental, Rental, ReturnResult } from './api'

const KIND_LABEL = { kickboard: '킥보드', ebike: '전기자전거' } as const
const won = (n: number) => `${n.toLocaleString('ko-KR')}원`
const time = (iso: string | null) =>
  iso ? new Date(iso).toLocaleTimeString('ko-KR', { hour: '2-digit', minute: '2-digit' }) : '-'

const PAYMENT_BANNER: Record<string, string> = {
  done: '결제가 완료됐어요',
  pending: '결제를 확인하고 있어요',
  failed: '결제가 실패했어요',
}

/** Runs fn now and then every `seconds` while the tab is visible. */
function usePolling(fn: () => void, seconds: number, enabled = true) {
  useEffect(() => {
    if (!enabled) return
    let timer: number | undefined
    const stop = () => window.clearInterval(timer)
    const run = () => {
      stop()
      if (document.visibilityState !== 'visible') return
      fn()
      timer = window.setInterval(fn, seconds * 1000)
    }
    run()
    document.addEventListener('visibilitychange', run)
    return () => {
      stop()
      document.removeEventListener('visibilitychange', run)
    }
  }, [fn, seconds, enabled])
}

function getPosition(): Promise<{ lat: number; lng: number; source: 'gps' | 'map' }> {
  return new Promise((resolve) => {
    // TODO(③): 지도에서 반납 위치 고르기
    const fallback = { lat: 37.5665, lng: 126.978, source: 'map' as const }
    if (!navigator.geolocation) return resolve(fallback)
    navigator.geolocation.getCurrentPosition(
      (p) => resolve({ lat: p.coords.latitude, lng: p.coords.longitude, source: 'gps' }),
      () => resolve(fallback),
      { timeout: 3000 },
    )
  })
}

export default function App() {
  const [me, setMe] = useState<MeRental | null>(null)
  const [loggedOut, setLoggedOut] = useState(false)
  const [devices, setDevices] = useState<Device[]>([])
  const [pollSeconds, setPollSeconds] = useState(5)
  const [error, setError] = useState('')
  const [banner, setBanner] = useState('')
  const [returned, setReturned] = useState<ReturnResult | null>(null)
  // 동의가 필요해 멈춘 예약: 어떤 기기인지, 어느 대화상자가 열려 있는지
  const [pending, setPending] = useState<Device | null>(null)
  const [dialog, setDialog] = useState<'consent' | 'license' | null>(null)
  const [licenseChecked, setLicenseChecked] = useState(false)

  const fail = (e: unknown) => setError(e instanceof Error ? e.message : '요청에 실패했어요')

  const loadMe = useCallback(async () => {
    try {
      setMe(await api.meRental())
      setLoggedOut(false)
    } catch (e) {
      if (e instanceof ApiError && e.status === 401) setLoggedOut(true)
      else fail(e)
    }
  }, [])

  const loadDevices = useCallback(async () => {
    try {
      const n = await api.nearby()
      setDevices(n.devices)
      setPollSeconds(n.pollSeconds)
    } catch (e) {
      if (e instanceof ApiError && e.status === 401) setLoggedOut(true)
    }
  }, [])

  // payment result banner from the redirect
  useEffect(() => {
    const p = new URLSearchParams(window.location.search).get('payment')
    if (p && PAYMENT_BANNER[p]) setBanner(PAYMENT_BANNER[p])
    if (window.location.search) history.replaceState(null, '', window.location.pathname)
  }, [])

  useEffect(() => void loadMe(), [loadMe])

  const status = me?.rental?.status
  usePolling(loadMe, 3, status === 'pending_payment' || status === 'confirming')
  usePolling(loadDevices, pollSeconds, me !== null && !loggedOut)

  if (loggedOut) {
    return (
      <main>
        <h1>캠퍼스 이동수단</h1>
        <a className="btn" href="/auth/login" data-testid="login-button">
          로그인
        </a>
      </main>
    )
  }

  const reserve = async (d: Device) => {
    setError('')
    setReturned(null)
    try {
      const r = await api.reserve(d.id)
      setDialog(null)
      setPending(null)
      if (r.checkout.kind === 'demo' && r.checkout.url) window.location.assign(r.checkout.url)
      else if (r.checkout.kind === 'toss' && r.checkout.clientKey)
        await requestTossPayment({ ...r, clientKey: r.checkout.clientKey })
      else setError('아직 지원하지 않는 결제 방식')
    } catch (e) {
      if (e instanceof ApiError && (e.code === 'NO_CONSENT' || e.code === 'LICENSE_REQUIRED')) {
        setPending(d)
        setLicenseChecked(false)
        setDialog(e.code === 'NO_CONSENT' ? 'consent' : 'license')
        return
      }
      setDialog(null)
      setPending(null)
      fail(e)
      void loadDevices()
    }
  }

  // 동의를 기록하고 같은 예약을 다시 시도한다.
  const agree = async (c: { location: true } | { license: true }) => {
    if (!pending) return
    try {
      await api.consent(c)
    } catch (e) {
      setDialog(null)
      setPending(null)
      return fail(e)
    }
    await reserve(pending)
  }

  const cancelDialog = () => {
    setDialog(null)
    setPending(null)
  }

  // 예약한 기기 번호를 그대로 보낸다. 학생이 번호를 다시 입력하지 않는다.
  // TODO(⑤): QR 카메라가 들어오면 이 버튼이 스캔을 열어, 기기 앞에 있는지 확인한다 (S4, F09).
  const start = async (deviceNumber: string) => {
    setError('')
    try {
      await api.start(deviceNumber)
      await loadMe()
    } catch (e) {
      fail(e)
    }
  }

  const giveBack = async () => {
    setError('')
    try {
      const pos = await getPosition()
      setReturned(await api.giveBack(pos.lat, pos.lng, pos.source))
      await Promise.all([loadMe(), loadDevices()])
    } catch (e) {
      fail(e)
    }
  }

  return (
    <main>
      <h1>캠퍼스 이동수단</h1>
      {banner && <p className="banner" data-testid="payment-result">{banner}</p>}
      {error && <p className="error" data-testid="error-message">{error}</p>}
      {me?.unpaid && <p className="error">미납 금액이 있어요: {won(me.unpaid.amount)}</p>}
      {returned && (
        <p className="banner" data-testid="return-result">
          반납 완료: {returned.minutes}분 이용, 추가 요금 {won(returned.extraAmount)}
        </p>
      )}
      {me?.rental && (
        <RentalPanel rental={me.rental} onStart={() => void start(me.rental!.deviceNumber)} onReturn={giveBack} />
      )}
      <h2>이용 가능한 기기</h2>
      <ul className="list" data-testid="device-list">
        {devices.map((d) => (
          <li key={d.id} data-testid={`device-${d.number}`}>
            <span>
              <strong>{d.number}</strong> {KIND_LABEL[d.kind]}
              <br />
              <small>{won(d.prepaidFee)}</small>
            </span>
            <button data-testid={`reserve-${d.number}`} onClick={() => void reserve(d)}>
              예약
            </button>
          </li>
        ))}
      </ul>
      {dialog === 'consent' && (
        <div className="overlay">
          <div className="dialog" role="dialog" data-testid="consent-dialog">
            <h2>위치정보 이용 동의</h2>
            <p>
              이 서비스는 휴대폰의 위치를 사용해 주변 기기를 보여 주고, 반납 위치를 기록해요. 기록은 법정
              기간 동안 보관한 뒤 파기해요.
            </p>
            <button data-testid="consent-agree" onClick={() => void agree({ location: true })}>
              동의하고 계속
            </button>
            <button className="secondary" data-testid="consent-cancel" onClick={cancelDialog}>
              나중에
            </button>
          </div>
        </div>
      )}
      {dialog === 'license' && (
        <div className="overlay">
          <div className="dialog" role="dialog" data-testid="license-dialog">
            <h2>킥보드 면허 확인</h2>
            <label>
              <input
                type="checkbox"
                data-testid="license-check"
                checked={licenseChecked}
                onChange={(e) => setLicenseChecked(e.target.checked)}
              />{' '}
              원동기장치자전거 면허 이상을 가지고 있고, 안전수칙(헬멧 착용, 1인 탑승, 보도 주행 금지)을
              지키겠습니다
            </label>
            <button
              data-testid="license-agree"
              disabled={!licenseChecked}
              onClick={() => void agree({ license: true })}
            >
              확인하고 예약
            </button>
            <button className="secondary" data-testid="license-cancel" onClick={cancelDialog}>
              취소
            </button>
          </div>
        </div>
      )}
      {devices.length === 0 && <p className="muted">지금 이용할 수 있는 기기가 없어요</p>}
    </main>
  )
}

interface PanelProps {
  rental: Rental
  onStart: () => void
  onReturn: () => void
}

function RentalPanel({ rental, onStart, onReturn }: PanelProps) {
  return (
    <section className="panel" data-testid="rental-status" data-status={rental.status}>
      <p className="device" data-testid="rental-device">
        <strong>{rental.deviceNumber}</strong> {KIND_LABEL[rental.kind]}
      </p>
      {rental.status === 'pending_payment' && <p>결제 대기 중 (마감 {time(rental.payDeadline)})</p>}
      {rental.status === 'confirming' && <p>결제 확인 중</p>}
      {rental.status === 'reserved' && (
        <>
          <p>예약 확정. {time(rental.holdUntil)}까지 이용을 시작해 주세요</p>
          <button data-testid="start-button" onClick={onStart}>
            {rental.deviceNumber} 이용 시작
          </button>
        </>
      )}
      {rental.status === 'in_use' && (
        <>
          <p>이용 중 ({rental.elapsedMinutes}분 경과)</p>
          <button data-testid="return-button" onClick={onReturn}>
            반납
          </button>
        </>
      )}
    </section>
  )
}
