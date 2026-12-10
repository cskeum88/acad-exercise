import { useEffect, useRef, useState } from 'react'
import type { FormEvent } from 'react'
import jsQR from 'jsqr'

type Camera = 'starting' | 'on' | 'off'

// 같은 QR 을 계속 비추고 있을 때 서버에 다시 묻기까지 기다리는 시간 (틀린 기기를 비추는 동안 요청이 쏟아지지 않게)
const SAME_CODE_PAUSE_MS = 2500
// 한 번 읽는 데 쓰는 화면 크기와 간격. 휴대폰에서 배터리를 아끼면서 1초 안에 읽힐 만큼만 본다.
const SCAN_WIDTH = 640
const SCAN_EVERY_MS = 200

/**
 * 기기 앞에서 이용을 시작하는 창 (S4, F09, AD-U001).
 * 카메라로 기기의 QR(https://도메인/d/K0123)을 읽거나, 카메라를 쓸 수 없으면 기기에 적힌 번호를 입력한다.
 * 읽은 값을 그대로 onCode 로 넘기고, 예약한 기기인지는 서버가 확인한다.
 * onCode 가 오류 문장을 돌려주면 창에 보여 주고 계속 찍는다. null 이면 끝난 것이다(부모가 창을 닫는다).
 *
 * 시연에는 기기 실물과 QR 스티커가 없다. 그래서 "QR 모의 인증"을 둔다(implementation-plan.md 3.7, 2026-12-10 결정).
 * 예약한 기기의 QR 에 담길 주소(관리자 화면이 인쇄하는 것과 같은 https://도메인/d/K0123)를 카메라로 읽은 값과
 * 같은 길로 보내므로, 예약한 기기인지는 서버가 똑같이 확인한다. 화면에 보이는 번호를 입력하는 것과 확인 수준이 같다.
 * 가상 지도처럼 시연 단계 기능이다: 실서비스(APP_MODE=prod)로 바꿀 때 시연 모드에서만 보이게 한다.
 */
export function ScanDialog(p: { deviceNumber: string; onCode: (code: string) => Promise<string | null>; onCancel: () => void }) {
  const video = useRef<HTMLVideoElement>(null)
  const [camera, setCamera] = useState<Camera>('starting')
  const [typed, setTyped] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const busyRef = useRef(false)
  const onCode = useRef(p.onCode)
  onCode.current = p.onCode

  const submit = async (code: string) => {
    if (busyRef.current || !code) return
    busyRef.current = true
    setBusy(true)
    setError('')
    try {
      const msg = await onCode.current(code)
      if (msg) setError(msg)
    } finally {
      busyRef.current = false
      setBusy(false)
    }
  }
  const submitRef = useRef(submit)
  submitRef.current = submit

  useEffect(() => {
    let stream: MediaStream | null = null
    let timer: number | undefined
    let stopped = false
    let last = { text: '', at: 0 }
    const canvas = document.createElement('canvas')
    const ctx = canvas.getContext('2d', { willReadFrequently: true })

    const tick = async () => {
      const v = video.current
      if (stopped || !v || !ctx) return
      if (!busyRef.current && v.readyState >= v.HAVE_ENOUGH_DATA && v.videoWidth > 0) {
        const scale = Math.min(1, SCAN_WIDTH / v.videoWidth)
        canvas.width = Math.round(v.videoWidth * scale)
        canvas.height = Math.round(v.videoHeight * scale)
        ctx.drawImage(v, 0, 0, canvas.width, canvas.height)
        const img = ctx.getImageData(0, 0, canvas.width, canvas.height)
        const qr = jsQR(img.data, img.width, img.height, { inversionAttempts: 'dontInvert' })
        const now = Date.now()
        if (qr?.data && !(qr.data === last.text && now - last.at < SAME_CODE_PAUSE_MS)) {
          last = { text: qr.data, at: now }
          await submitRef.current(qr.data)
        }
      }
      if (!stopped) timer = window.setTimeout(() => void tick(), SCAN_EVERY_MS)
    }

    const open = async () => {
      try {
        if (!navigator.mediaDevices?.getUserMedia) throw new Error('카메라 없음')
        stream = await navigator.mediaDevices.getUserMedia({ video: { facingMode: 'environment' }, audio: false })
        if (stopped) return stream.getTracks().forEach((t) => t.stop())
        const v = video.current
        if (!v) return
        v.srcObject = stream
        await v.play()
        setCamera('on')
        void tick()
      } catch {
        // 권한 거부, 카메라 없음, HTTPS 가 아닌 주소 모두 번호 입력으로 넘어간다.
        if (!stopped) setCamera('off')
      }
    }
    void open()
    return () => {
      stopped = true
      window.clearTimeout(timer)
      stream?.getTracks().forEach((t) => t.stop())
    }
  }, [])

  const mockQr = `${window.location.origin}/d/${p.deviceNumber}`

  const onSubmit = (e: FormEvent) => {
    e.preventDefault()
    void submit(typed.trim())
  }

  return (
    <div className="overlay">
      <div className="dialog scan" role="dialog" data-testid="scan-dialog" data-camera={camera}>
        <h2>{p.deviceNumber} 이용 시작</h2>
        <div className={`viewfinder ${camera}`}>
          <video ref={video} muted playsInline data-testid="scan-video" />
          {camera === 'on' && <span className="aim" aria-hidden />}
          {camera === 'starting' && <p className="muted">카메라를 켜는 중이에요</p>}
          {camera === 'off' && (
            <p className="muted" data-testid="camera-off">
              카메라를 쓸 수 없어요. 기기에 적힌 번호를 입력해 주세요
            </p>
          )}
        </div>
        {camera === 'on' && <p className="muted">기기에 붙은 QR 코드를 네모 안에 맞춰 주세요</p>}
        <div className="mock-qr" data-testid="mock-qr">
          <p className="muted">시연용: 기기 실물이 없으면 QR을 찍은 것으로 처리해요</p>
          <button className="primary" data-testid="mock-qr-submit" disabled={busy} onClick={() => void submit(mockQr)}>
            {p.deviceNumber} QR 모의 인증
          </button>
        </div>
        {error && (
          <p className="error" data-testid="scan-error">
            {error}
          </p>
        )}
        <form className="code-form" onSubmit={onSubmit}>
          <input
            data-testid="code-input"
            aria-label="기기 번호"
            placeholder="기기 번호 (예: K0123)"
            autoCapitalize="characters"
            autoComplete="off"
            value={typed}
            onChange={(e) => setTyped(e.target.value)}
          />
          <button className="primary" data-testid="code-submit" disabled={busy || !typed.trim()}>
            번호로 시작
          </button>
        </form>
        <button className="secondary" data-testid="scan-cancel" onClick={p.onCancel}>
          닫기
        </button>
      </div>
    </div>
  )
}
