import { useCallback, useEffect, useRef, useState } from 'react'
import { api, ApiError } from './api'
import type { Checkout, Device, MeRental, ReportKind, Rules, ReturnResult, Shuttle } from './api'
import CampusMap from './CampusMap'
import { BusIcon, KindIcon } from '../../shared/BaseMap'
import { DEFAULT_POS, RADIUS_M, distanceM } from '../../shared/campus'
import type { LatLng } from '../../shared/campus'
import { DeviceDetail, KIND_LABEL, RentalPanel, ReportDialog, ReturnCard, won } from './Panel'
import { requestTossPayment } from './toss'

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

/** 결제창으로 간다. 시연 결제는 서버의 가짜 결제 화면, 토스는 SDK 결제창. */
async function goCheckout(c: Checkout, o: { orderId: string; orderName: string; amount: number }) {
  if (c.kind === 'demo' && c.url) window.location.assign(c.url)
  else if (c.kind === 'toss' && c.clientKey) await requestTossPayment({ ...o, clientKey: c.clientKey })
  else throw new Error('아직 지원하지 않는 결제 방식')
}

// 예약한 기기는 주변 목록에서 빠지므로, 지도에 강조할 위치를 예약 때 적어 둔다 (결제창을 다녀와도 남도록 sessionStorage).
const RESERVED_KEY = 'reservedDevice'
interface ReservedDevice extends LatLng {
  number: string
  kind: Device['kind']
}

type Pos = LatLng & { source: 'gps' | 'map' }

export default function App() {
  const [me, setMe] = useState<MeRental | null>(null)
  const [loggedOut, setLoggedOut] = useState(false)
  const [devices, setDevices] = useState<Device[]>([])
  const [rules, setRules] = useState<Rules | null>(null)
  const [shuttles, setShuttles] = useState<Shuttle[]>([])
  const [pollSeconds, setPollSeconds] = useState(5)
  const [error, setError] = useState('')
  const [banner, setBanner] = useState('')
  const [returned, setReturned] = useState<ReturnResult | null>(null)
  // 동의가 필요해 멈춘 예약: 어떤 기기인지, 어느 대화상자가 열려 있는지
  const [pending, setPending] = useState<Device | null>(null)
  const [dialog, setDialog] = useState<'consent' | 'license' | 'report' | null>(null)
  const [licenseChecked, setLicenseChecked] = useState(false)
  const [reportResult, setReportResult] = useState('')
  // 지도: 내 위치(시연용 가상 위치 또는 GPS), 선택한 기기, 가까운 기기까지의 점선
  const [pos, setPos] = useState<Pos>({ ...DEFAULT_POS, source: 'map' })
  const [selectedId, setSelectedId] = useState<string | null>(null)
  const [showLine, setShowLine] = useState(false)

  const fail = (e: unknown) => setError(e instanceof Error ? e.message : '요청에 실패했어요')

  // 확정된 예약이 반납 없이 사라지면 예약 유지 시간이 지나 취소된 것이다 (서버가 끝내고 환불한다).
  const lastStatus = useRef<string | undefined>(undefined)
  const returning = useRef(false)

  const loadMe = useCallback(async () => {
    try {
      const next = await api.meRental()
      if (lastStatus.current === 'reserved' && !next.rental && !returning.current) {
        setBanner('')
        setError('예약 유지 시간이 지나 예약이 취소됐어요. 낸 요금은 환불돼요')
      }
      lastStatus.current = next.rental?.status
      setMe(next)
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
      setRules(n.rules)
      setShuttles(n.shuttles ?? [])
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

  // 시연 단계에서는 브라우저 GPS 를 읽지 않는다. 가상 캠퍼스 밖의 실제 위치는 쓸모가 없고,
  // 위치정보 동의(F02) 전에 위치를 묻지 않기 위해서다. 실제 GPS 는 ⑤ 단계의 실제 지도와 함께 붙인다.

  const status = me?.rental?.status
  const active = !!me?.rental
  // 진행 중인 대여가 있을 때만 내 상태를 다시 읽는다: 결제 결과는 3초, 이용 시작 마감·이용 시간은 폴링 간격마다.
  const paying = status === 'pending_payment' || status === 'confirming'
  usePolling(loadMe, paying ? 3 : pollSeconds, active)
  usePolling(loadDevices, pollSeconds, me !== null && !loggedOut)

  if (loggedOut) {
    return (
      <div className="app">
        <TopBar />
        <main className="login">
          <div className="card">
            <h2>학교 안 이동수단, 가까운 곳에서 바로</h2>
            <p className="muted">로그인하면 내 주변의 킥보드와 전기자전거를 찾을 수 있어요</p>
            <a className="btn primary big" href="/auth/login" data-testid="login-button">
              로그인
            </a>
          </div>
        </main>
      </div>
    )
  }

  const reserve = async (d: Device) => {
    setError('')
    setReturned(null)
    setReportResult('')
    sessionStorage.setItem(RESERVED_KEY, JSON.stringify({ number: d.number, kind: d.kind, lat: d.lat, lng: d.lng } satisfies ReservedDevice))
    try {
      const r = await api.reserve(d.id)
      setDialog(null)
      setPending(null)
      await goCheckout(r.checkout, r)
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
    setBanner('')
    try {
      await api.start(deviceNumber)
      await loadMe()
    } catch (e) {
      fail(e)
      if (e instanceof ApiError && e.code === 'HOLD_EXPIRED') {
        lastStatus.current = undefined
        await Promise.all([loadMe(), loadDevices()])
      }
    }
  }

  // 반납 위치는 "내 위치"(지도에서 옮긴 값이면 source map). 서버로 가는 위치는 이것뿐이다.
  const giveBack = async () => {
    setError('')
    setBanner('')
    returning.current = true
    try {
      setReturned(await api.giveBack(pos.lat, pos.lng, pos.source))
      await Promise.all([loadMe(), loadDevices()])
      // 반납한 기기는 서버 목록이 새로 만들어진 뒤(2초) 다시 보인다.
      window.setTimeout(() => void loadDevices(), 2500)
    } catch (e) {
      fail(e)
    } finally {
      returning.current = false
    }
  }

  const payExtra = async () => {
    if (!returned?.checkout || !returned.orderId) return
    try {
      await goCheckout(returned.checkout, { orderId: returned.orderId, orderName: '추가 요금', amount: returned.extraAmount })
    } catch (e) {
      fail(e)
    }
  }

  const payUnpaid = async () => {
    setError('')
    try {
      const r = await api.unpaidPay()
      await goCheckout(r.checkout, { ...r, orderName: '미납 요금' })
    } catch (e) {
      fail(e)
    }
  }

  const sendReport = async (kind: ReportKind, memo: string) => {
    const rental = me?.rental
    if (!rental) return
    setDialog(null)
    setError('')
    try {
      const r = await api.report(rental.deviceId, kind, memo)
      lastStatus.current = undefined // 신고로 끝난 예약은 "시간 지나 취소"가 아니다
      setReportResult(
        r.refunded
          ? '신고가 접수됐어요. 예약이 취소되고 낸 요금은 환불돼요'
          : '신고가 접수됐어요. 이용을 마치면 그 자리에 반납해 주세요',
      )
      await Promise.all([loadMe(), loadDevices()])
    } catch (e) {
      fail(e)
    }
  }

  // 로그아웃: 서버가 세션 쿠키를 지운다. 화면은 상태를 비우고 로그인 화면을 보여 준다.
  const logout = async () => {
    try {
      await api.logout()
    } catch (e) {
      return fail(e)
    }
    lastStatus.current = undefined
    setMe(null)
    setDevices([])
    setShuttles([])
    setReturned(null)
    setBanner('')
    setError('')
    setLoggedOut(true)
  }

  const select = (id: string) => {
    setSelectedId(id)
    setShowLine(false)
  }

  // 1인 1대: 진행 중인 대여가 있으면 내 기기는 목록에서 빼고, 다른 기기는 예약 버튼 없이 보여 준다.
  // 가까운 기기 계산은 브라우저에서 한다. 내 위치는 서버로 보내지 않는다 (C5).
  const ranked = devices
    .filter((d) => d.number !== me?.rental?.deviceNumber)
    .map((d) => ({ d, dist: distanceM(pos, d) }))
    .sort((a, b) => a.dist - b.dist)
  const near = ranked.filter((r) => r.dist <= RADIUS_M)
  const inRange = new Set(near.map((r) => r.d.id))
  const sel = ranked.find((r) => r.d.id === selectedId)

  const findNearest = () => {
    setError('')
    const first = ranked[0]
    if (!first) return setError('지금 이용할 수 있는 기기가 없어요')
    setSelectedId(first.d.id)
    setShowLine(true)
  }

  let reservedMark: (ReservedDevice) | null = null
  if (me?.rental?.status === 'reserved') {
    try {
      const saved = JSON.parse(sessionStorage.getItem(RESERVED_KEY) ?? 'null') as ReservedDevice | null
      if (saved && saved.number === me.rental.deviceNumber) reservedMark = saved
    } catch {
      /* 저장값이 깨졌으면 강조만 생략 */
    }
  }

  return (
    <div className="app">
      <TopBar onLogout={() => void logout()} />
      <div className="layout">
        <section className="map-card">
          <div className="map-box">
            <CampusMap
              devices={ranked.map((r) => r.d)}
              me={pos}
              selectedId={sel?.d.id ?? null}
              showLine={showLine}
              inRange={inRange}
              reserved={reservedMark}
              riding={status === 'in_use' ? me!.rental!.kind : null}
              shuttles={shuttles}
              onSelect={select}
              onMove={(p) => {
                setPos({ ...p, source: 'map' })
              }}
            />
            <button className="primary float" data-testid="find-nearest" onClick={findNearest}>
              가까운 기기 찾기
            </button>
            <p className="map-hint">
              지도를 눌러 내 위치를 옮길 수 있어요 (시연용)
            </p>
          </div>
        </section>

        <div className="sheet">
          {banner && <p className="banner" data-testid="payment-result">{banner}</p>}
          {reportResult && <p className="banner" data-testid="report-result">{reportResult}</p>}
          {/* 반납 카드에 추가 요금 결제 버튼이 떠 있는 동안에는 같은 돈의 미납 안내를 겹쳐 보이지 않는다 */}
          {me?.unpaid && !returned?.checkout && (
            <div className="banner warn" data-testid="unpaid-banner">
              <span>미납 요금이 있어요: <strong>{won(me.unpaid.amount)}</strong></span>
              <button className="primary" data-testid="pay-unpaid" onClick={() => void payUnpaid()}>
                미납 요금 결제
              </button>
            </div>
          )}
          {error && <p className="error" data-testid="error-message">{error}</p>}
          {returned && <ReturnCard result={returned} onPay={() => void payExtra()} onClose={() => setReturned(null)} />}
          {me?.rental && (
            <RentalPanel
              rental={me.rental}
              onStart={() => void start(me.rental!.deviceNumber)}
              onReturn={giveBack}
              onReport={() => setDialog('report')}
            />
          )}
          {sel && (
            <DeviceDetail
              device={sel.d}
              dist={sel.dist}
              rules={rules}
              canReserve={!active}
              onReserve={() => void reserve(sel.d)}
              onClose={() => {
                setSelectedId(null)
                setShowLine(false)
              }}
            />
          )}
          {shuttles.length > 0 && (
            <>
              <h2>셔틀</h2>
              <ul className="list shuttles" data-testid="shuttle-list">
                {shuttles.map((sh) => (
                  <li key={sh.routeId} data-testid={`shuttle-item-${sh.routeId}`}>
                    <svg width="34" height="34" viewBox="-17 -17 34 34" aria-hidden>
                      <BusIcon size={30} />
                    </svg>
                    <span className="grow">
                      <strong>{sh.routeName}</strong> · 다음 정류장 {sh.nextStop} · 약 {sh.etaMinutes}분
                      {sh.stale && (
                        <>
                          <br />
                          <small className="stale" data-testid="shuttle-stale">위치 정보 지연</small>
                        </>
                      )}
                    </span>
                  </li>
                ))}
              </ul>
            </>
          )}
          <h2>내 주변 기기 <small>반경 {RADIUS_M}m</small></h2>
          {active && (
            <p className="muted" data-testid="one-at-a-time">
              진행 중인 예약·이용이 끝나면 다른 기기를 예약할 수 있어요
            </p>
          )}
          <ul className="list" data-testid="device-list">
            {near.map(({ d, dist }) => (
              <li key={d.id} data-testid={`device-${d.number}`} className={d.id === sel?.d.id ? 'on' : ''} onClick={() => select(d.id)}>
                <svg width="34" height="34" viewBox="-17 -17 34 34" aria-hidden>
                  <KindIcon kind={d.kind} size={32} />
                </svg>
                <span className="grow">
                  <strong>{d.number}</strong> {KIND_LABEL[d.kind]}
                  <br />
                  <small className="muted">
                    {Math.round(dist)}m · 도보 {Math.max(1, Math.ceil(dist / 80))}분 · {won(d.prepaidFee)}
                  </small>
                </span>
                {!active && (
                  <button
                    className="primary"
                    data-testid={`reserve-${d.number}`}
                    onClick={(e) => {
                      e.stopPropagation()
                      void reserve(d)
                    }}
                  >
                    예약
                  </button>
                )}
              </li>
            ))}
          </ul>
          {near.length === 0 && (
            <p className="muted">
              {ranked.length === 0 ? '지금 이용할 수 있는 기기가 없어요' : `반경 ${RADIUS_M}m 안에 이용할 수 있는 기기가 없어요. 지도를 눌러 위치를 옮겨 보세요`}
            </p>
          )}
        </div>
      </div>

      {dialog === 'consent' && (
        <div className="overlay">
          <div className="dialog" role="dialog" data-testid="consent-dialog">
            <h2>위치정보 이용 동의</h2>
            <p>
              이 서비스는 휴대폰의 위치를 사용해 주변 기기를 보여 주고, 반납 위치를 기록해요. 기록은 법정
              기간 동안 보관한 뒤 파기해요.
            </p>
            <button className="primary" data-testid="consent-agree" onClick={() => void agree({ location: true })}>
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
            <label className="check">
              <input
                type="checkbox"
                data-testid="license-check"
                checked={licenseChecked}
                onChange={(e) => setLicenseChecked(e.target.checked)}
              />
              <span>
                원동기장치자전거 면허 이상을 가지고 있고, 안전수칙(헬멧 착용, 1인 탑승, 보도 주행 금지)을
                지키겠습니다
              </span>
            </label>
            <button className="primary" data-testid="license-agree" disabled={!licenseChecked} onClick={() => void agree({ license: true })}>
              확인하고 예약
            </button>
            <button className="secondary" data-testid="license-cancel" onClick={cancelDialog}>
              취소
            </button>
          </div>
        </div>
      )}
      {dialog === 'report' && <ReportDialog onSubmit={(k, m) => void sendReport(k, m)} onCancel={() => setDialog(null)} />}
    </div>
  )
}

function TopBar({ onLogout }: { onLogout?: () => void }) {
  return (
    <header className="topbar">
      <span className="brand">캠퍼스 이동수단</span>
      <span className="tag">시연</span>
      {onLogout && (
        <button className="secondary logout" data-testid="logout-button" onClick={onLogout}>
          로그아웃
        </button>
      )}
    </header>
  )
}
