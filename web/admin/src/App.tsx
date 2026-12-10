import { useEffect, useState } from 'react'
import { api, setAuthHandler } from './api'
import Dashboard from './Dashboard'
import Devices from './Devices'
import Overdue from './Overdue'
import Review from './Review'
import Rules from './Rules'

type Tab = 'dashboard' | 'devices' | 'overdue' | 'review' | 'rules'
const TABS: { id: Tab; label: string }[] = [
  { id: 'dashboard', label: '대시보드' },
  { id: 'devices', label: '기기' },
  { id: 'overdue', label: '이용 시간 초과' },
  { id: 'review', label: '확인 필요' },
  { id: 'rules', label: '운영 규칙' },
]

type Gate = 'checking' | 'ok' | 'loggedOut' | 'forbidden'

export default function App() {
  const [gate, setGate] = useState<Gate>('checking')
  const [tab, setTab] = useState<Tab>('dashboard')

  // 처음에 관리자 API 를 한 번 불러 로그인·권한을 확인한다. 이후 401/403 은 어느 화면에서든 여기로 모인다.
  useEffect(() => {
    setAuthHandler((status) => setGate(status === 401 ? 'loggedOut' : 'forbidden'))
    api.dashboard().then(
      () => setGate('ok'),
      () => undefined, // 401·403 은 위 핸들러가 처리한다
    )
  }, [])

  const logout = async () => {
    try {
      await api.logout()
    } finally {
      setGate('loggedOut')
    }
  }

  if (gate === 'checking') {
    return <Shell>{null}</Shell>
  }
  if (gate === 'loggedOut') {
    return (
      <Shell>
        <main className="center">
          <div className="card">
            <h2>관리자 로그인이 필요해요</h2>
            <a className="btn primary big" href="/auth/login" data-testid="admin-login">
              로그인
            </a>
          </div>
        </main>
      </Shell>
    )
  }
  if (gate === 'forbidden') {
    return (
      <Shell onLogout={() => void logout()}>
        <main className="center">
          <div className="card" data-testid="admin-forbidden">
            <h2>관리자만 쓸 수 있어요</h2>
            <p className="muted">이 계정에는 관리자 권한이 없어요.</p>
            <a className="btn secondary" href="/" data-testid="to-student">
              학생 화면으로
            </a>
          </div>
        </main>
      </Shell>
    )
  }

  return (
    <Shell onLogout={() => void logout()}>
      <nav className="tabs">
        {TABS.map((t) => (
          <button
            key={t.id}
            className={tab === t.id ? 'on' : ''}
            data-testid={`tab-${t.id}`}
            aria-selected={tab === t.id}
            onClick={() => setTab(t.id)}
          >
            {t.label}
          </button>
        ))}
      </nav>
      <main className="content">
        {tab === 'dashboard' && <Dashboard />}
        {tab === 'devices' && <Devices />}
        {tab === 'overdue' && <Overdue />}
        {tab === 'review' && <Review />}
        {tab === 'rules' && <Rules />}
      </main>
    </Shell>
  )
}

function Shell({ children, onLogout }: { children: React.ReactNode; onLogout?: () => void }) {
  return (
    <div className="app">
      <header className="topbar">
        <span className="brand">캠퍼스 이동수단 관리</span>
        <span className="tag">시연</span>
        {onLogout && (
          <button className="secondary logout" data-testid="logout-button" onClick={onLogout}>
            로그아웃
          </button>
        )}
      </header>
      {children}
    </div>
  )
}
