import { api } from './api'
import { kst, won } from './format'
import { useLoad } from './hooks'

// 규칙 값의 키 이름을 한글로 보여 준다. 모르는 키는 이름 그대로 둔다 (camelCase, snake_case 모두).
const KEY_LABEL: Record<string, string> = {
  prepaidMinutes: '선결제 이용 시간(분)',
  extraUnitMinutes: '추가 요금 단위(분)',
  extraGraceMinutes: '추가 요금 유예(분)',
  paymentTimeoutMinutes: '결제 제한 시간(분)',
  holdMinutes: '예약 유지 시간(분)',
  maxUseMinutes: '최대 이용 시간(분)',
  requiredKinds: '면허 확인이 필요한 종류',
  prepaidFee: '선결제 요금(원)',
  extraFee: '추가 요금 단위당(원)',
  kickboard: '킥보드',
  ebike: '전기자전거',
  locationRetentionDays: '위치 정보 보관 기간(일)',
}
const camel = (k: string) => k.replace(/_([a-z])/g, (_, c: string) => c.toUpperCase())
const label = (k: string) => KEY_LABEL[camel(k)] ?? k
const VALUE_LABEL: Record<string, string> = { kickboard: '킥보드', ebike: '전기자전거' }

// 금액 항목(요금)은 1,000원 꼴로 보여 준다.
const MONEY_KEYS = new Set(['prepaidFee', 'extraFee'])

function rows(v: unknown, path = '', key = ''): { key: string; value: string }[] {
  if (v !== null && typeof v === 'object' && !Array.isArray(v)) {
    return Object.entries(v as Record<string, unknown>).flatMap(([k, x]) =>
      rows(x, path ? `${path} › ${label(k)}` : label(k), camel(k)),
    )
  }
  const text = Array.isArray(v)
    ? v.map((x) => VALUE_LABEL[String(x)] ?? String(x)).join(', ') || '없음'
    : MONEY_KEYS.has(key) && typeof v === 'number'
      ? won(v)
      : String(v)
  return [{ key: path.replace('(원)', ''), value: text }]
}

function Group({ title, id, value }: { title: string; id: string; value: unknown }) {
  return (
    <div className="card" data-testid={`rules-${id}`}>
      <h2>{title}</h2>
      <dl>
        {rows(value).map((r) => (
          <div key={r.key} className="kv">
            <dt>{r.key}</dt>
            <dd>{r.value}</dd>
          </div>
        ))}
      </dl>
    </div>
  )
}

export default function Rules() {
  const { data: r, error } = useLoad(api.rules, 30)
  return (
    <section data-testid="rules-view">
      {error && <p className="error" data-testid="error-message">{error}</p>}
      {r && (
        <>
          <p>
            규칙 버전 <strong data-testid="rules-version">{String(r.version)}</strong> · 반영 시각{' '}
            <span data-testid="rules-applied-at">{kst(r.appliedAt)}</span>
          </p>
          {r.lastError && (
            <p className="error" data-testid="rules-error">
              규칙 파일 오류 ({kst(r.lastErrorAt)}): {r.lastError}
              <br />
              <small>오류가 있는 동안은 마지막으로 정상이던 값을 쓰고 있어요</small>
            </p>
          )}
          <div className="grid">
            <Group title="시간" id="time" value={r.time} />
            <Group title="요금" id="fees" value={r.fees} />
            <Group title="면허" id="license" value={r.license} />
            <Group title="개인정보" id="privacy" value={r.privacy} />
          </div>
        </>
      )}
    </section>
  )
}
