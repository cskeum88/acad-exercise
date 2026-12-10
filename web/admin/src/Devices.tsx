import { useState } from 'react'
import { api } from './api'
import type { AdminDevice, OpsStatus, SettableStatus } from './api'
import BaseMap, { KindIcon } from '../../shared/BaseMap'
import type { Kind } from '../../shared/BaseMap'
import { project, spreadPoints } from '../../shared/campus'
import type { LatLng } from '../../shared/campus'
import { KIND_LABEL, OPS_LABEL, REPORT_LABEL, RENTAL_LABEL, kst } from './format'
import { useLoad } from './hooks'
import { PickedPin } from './ui'
import { DeviceQr, qrUrlOf } from './Qr'

const OPS_COLOR: Record<OpsStatus, string> = {
  active: '#16a34a',
  needs_check: '#f59e0b',
  repair: '#dc2626',
  charging: '#2563eb',
  reported: '#9333ea',
}
const SETTABLE: SettableStatus[] = ['active', 'needs_check', 'repair', 'charging']

type Mode = { kind: 'none' } | { kind: 'locate'; device: AdminDevice } | { kind: 'register' } | { kind: 'qr'; number: string; url: string }

export default function Devices() {
  const { data, error, reload } = useLoad(api.devices, 15)
  const [msg, setMsg] = useState('')
  const [err, setErr] = useState('')
  const [mode, setMode] = useState<Mode>({ kind: 'none' })
  const [picked, setPicked] = useState<LatLng | null>(null)
  const [regKind, setRegKind] = useState<Kind>('kickboard')
  const [registered, setRegistered] = useState<{ number: string; qrUrl: string } | null>(null)

  const devices = data?.devices ?? []
  const spread = spreadPoints(devices)

  const fail = (e: unknown) => setErr(e instanceof Error ? e.message : '요청에 실패했어요')
  const setStatus = async (d: AdminDevice, status: SettableStatus) => {
    setErr('')
    setMsg('')
    try {
      await api.setStatus(d.id, status)
      setMsg(`${d.number} 상태를 "${OPS_LABEL[status]}"으로 바꿨어요`)
    } catch (e) {
      fail(e) // DEVICE_BUSY 등은 서버 메시지를 그대로 보여 준다
    }
    await reload()
  }
  const confirmLocate = async () => {
    if (mode.kind !== 'locate' || !picked) return
    setErr('')
    try {
      await api.locate(mode.device.id, picked.lat, picked.lng)
      setMsg(`${mode.device.number} 위치를 바꿨어요`)
      setMode({ kind: 'none' })
      setPicked(null)
    } catch (e) {
      fail(e)
    }
    await reload()
  }
  const submitRegister = async () => {
    if (!picked) return
    setErr('')
    try {
      const r = await api.register(regKind, picked.lat, picked.lng)
      setRegistered({ number: r.number, qrUrl: r.qrUrl })
      setPicked(null)
      // 등록하면 바로 붙일 QR 을 보여 준다 (F14: 번호와 QR 발급).
      setMode({ kind: 'qr', number: r.number, url: new URL(r.qrUrl, window.location.origin).toString() })
    } catch (e) {
      fail(e)
    }
    await reload()
  }
  const closeMode = () => {
    setMode({ kind: 'none' })
    setPicked(null)
  }

  return (
    <section>
      {(error || err) && <p className="error" data-testid="error-message">{err || error}</p>}
      {msg && <p className="banner" data-testid="device-message">{msg}</p>}
      {registered && (
        <p className="banner" data-testid="register-result">
          등록했어요: <strong data-testid="register-number">{registered.number}</strong> · QR 주소{' '}
          <span data-testid="register-qr">{registered.qrUrl}</span>
        </p>
      )}

      <div className="split">
        <div>
          <div className="map-box">
            <BaseMap
              testId="admin-map"
              onPick={mode.kind === 'none' ? undefined : setPicked}
            >
              {devices.map((d) => {
                const p = spread.get(d.id) ?? project(d)
                return (
                  <g key={d.id} data-testid={`admin-marker-${d.number}`} transform={`translate(${p.x} ${p.y})`} pointerEvents="none">
                    <circle r="17" fill={OPS_COLOR[d.opsStatus]} />
                    <circle r="14" fill="#fff" />
                    <KindIcon kind={d.kind} size={22} />
                    <text className="marker-label" y="28" textAnchor="middle">
                      {d.number}
                    </text>
                  </g>
                )
              })}
              {picked && <PickedPin at={picked} />}
            </BaseMap>
          </div>
          <p className="legend muted">
            {(Object.keys(OPS_COLOR) as OpsStatus[]).map((k) => (
              <span key={k}>
                <i style={{ background: OPS_COLOR[k] }} /> {OPS_LABEL[k]}
              </span>
            ))}
          </p>
        </div>

        <div className="side">
          {(mode.kind === 'none' || mode.kind === 'qr') && (
            <button className="primary" data-testid="register-open" onClick={() => { setRegistered(null); setMode({ kind: 'register' }) }}>
              기기 등록
            </button>
          )}
          {mode.kind === 'register' && (
            <div className="card" data-testid="register-form">
              <h2>기기 등록</h2>
              <label>
                종류{' '}
                <select data-testid="register-kind" value={regKind} onChange={(e) => setRegKind(e.target.value as Kind)}>
                  <option value="kickboard">킥보드</option>
                  <option value="ebike">전기자전거</option>
                </select>
              </label>
              <p className="muted">{picked ? '고른 자리를 확인하고 등록하세요' : '지도를 눌러 기기를 둘 자리를 고르세요'}</p>
              <button className="primary" data-testid="register-submit" disabled={!picked} onClick={() => void submitRegister()}>
                등록
              </button>
              <button className="secondary" onClick={closeMode}>
                취소
              </button>
            </div>
          )}
          {mode.kind === 'qr' && (
            <div className="card qr-card" data-testid="qr-card">
              <h2>{mode.number} QR</h2>
              <DeviceQr number={mode.number} url={mode.url} />
              <p className="muted">인쇄해서 기기에 붙이세요. 카메라를 쓸 수 없는 학생은 번호를 입력해요</p>
              <button className="secondary" onClick={() => window.print()}>
                인쇄
              </button>
              <button className="secondary" data-testid="qr-close" onClick={closeMode}>
                닫기
              </button>
            </div>
          )}
          {mode.kind === 'locate' && (
            <div className="card" data-testid="locate-form">
              <h2>{mode.device.number} 위치 지정</h2>
              <p className="muted">{picked ? '고른 자리로 바꿀까요?' : '지도를 눌러 새 자리를 고르세요'}</p>
              <button className="primary" data-testid="locate-confirm" disabled={!picked} onClick={() => void confirmLocate()}>
                이 자리로 지정
              </button>
              <button className="secondary" onClick={closeMode}>
                취소
              </button>
            </div>
          )}
        </div>
      </div>

      <div className="table-wrap">
        <table data-testid="device-table">
          <thead>
            <tr>
              <th>번호</th>
              <th>종류</th>
              <th>상태</th>
              <th>현재 이용</th>
              <th>열린 신고</th>
              <th>위치</th>
            </tr>
          </thead>
          <tbody>
            {devices.map((d) => (
              <tr key={d.id} data-testid={`admin-device-${d.number}`}>
                <td>
                  <strong>{d.number}</strong>
                </td>
                <td>{KIND_LABEL[d.kind]}</td>
                <td>
                  <select
                    data-testid={`status-${d.number}`}
                    value={d.opsStatus}
                    onChange={(e) => void setStatus(d, e.target.value as SettableStatus)}
                  >
                    {d.opsStatus === 'reported' && (
                      <option value="reported" disabled>
                        {OPS_LABEL.reported}
                      </option>
                    )}
                    {SETTABLE.map((s) => (
                      <option key={s} value={s}>
                        {OPS_LABEL[s]}
                      </option>
                    ))}
                  </select>
                </td>
                <td>{d.rental ? `${RENTAL_LABEL[d.rental.status] ?? d.rental.status} · ${d.rental.userName}` : '-'}</td>
                <td>
                  {d.reports.length === 0
                    ? '-'
                    : d.reports.map((r, i) => (
                        <div key={i}>
                          {REPORT_LABEL[r.kind] ?? r.kind}
                          {r.memo && ` · ${r.memo}`} <small className="muted">{kst(r.createdAt)}</small>
                        </div>
                      ))}
                </td>
                <td>
                  <button
                    className="secondary small"
                    data-testid={`locate-${d.number}`}
                    onClick={() => {
                      setRegistered(null)
                      setPicked(null)
                      setMode({ kind: 'locate', device: d })
                    }}
                  >
                    위치 지정
                  </button>{' '}
                  <button
                    className="secondary small"
                    data-testid={`qr-open-${d.number}`}
                    onClick={() => {
                      setRegistered(null)
                      setPicked(null)
                      setMode({ kind: 'qr', number: d.number, url: qrUrlOf(d.number) })
                    }}
                  >
                    QR
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
        {devices.length === 0 && <p className="muted">등록된 기기가 없어요</p>}
      </div>
    </section>
  )
}
