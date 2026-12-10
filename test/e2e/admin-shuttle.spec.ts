import { test, expect, type Browser, type Page } from '@playwright/test'

const password = process.env.DEMO_PASSWORD ?? 'demo1234'

type Account = 'student-a' | 'student-b' | 'admin'

// start 에서 로그인 버튼을 눌러 가짜 로그인 화면으로 가고, 계정을 골라 로그인한다.
async function login(browser: Browser, account: Account, start: string, loginButton: string) {
  const context = await browser.newContext()
  const page = await context.newPage()
  await page.goto(start)
  await page.getByTestId(loginButton).click()
  await page.getByTestId(`demo-account-${account}`).check()
  await page.getByTestId('demo-password').fill(password)
  await page.getByTestId('demo-login-submit').click()
  return { context, page }
}

// 가상 캠퍼스 좌표(위도·경도)에 해당하는 화면 위치를 눌러 지도에서 자리를 고른다.
async function clickMap(page: Page, testId: string, lat: number, lng: number) {
  const map = page.getByTestId(testId)
  const [, , vw, vh] = ((await map.getAttribute('viewBox')) ?? '0 0 1 1').split(' ').map(Number)
  const box = (await map.boundingBox())!
  const x = (lng - 126.974) * 88190
  const y = (37.569 - lat) * 111320
  await map.click({ position: { x: (box.width * x) / vw, y: (box.height * y) / vh } })
}

// 학생 화면 바깥(남동쪽 모서리 근처)에 기기를 등록해 다른 시연 기기와 섞이지 않게 한다.
const SPOT = { lat: 37.56505, lng: 126.98126 }

test('admin: register a device, hide it for repair, bring it back; student list follows', async ({ browser }) => {
  const admin = await login(browser, 'admin', '/admin/', 'admin-login')
  await admin.page.waitForURL('**/admin/**')
  const pa = admin.page
  await expect(pa.getByTestId('dashboard')).toBeVisible()
  await expect(pa.getByTestId('stat-devices-total')).toBeVisible()

  // 학생 A 는 내 위치를 그 자리 쪽으로 옮겨 두고 기다린다 (반경 300 m 목록).
  const student = await login(browser, 'student-a', '/', 'login-button')
  const ps = student.page
  await ps.waitForURL((u) => u.pathname === '/')
  await expect(ps.getByTestId('device-list')).toBeVisible()
  await clickMap(ps, 'campus-map', SPOT.lat, SPOT.lng)

  // 등록: 종류를 고르고 지도에서 자리를 눌러 등록한다.
  await pa.getByTestId('tab-devices').click()
  await pa.getByTestId('register-open').click()
  await pa.getByTestId('register-kind').selectOption('kickboard')
  await expect(pa.getByTestId('register-submit')).toBeDisabled()
  await clickMap(pa, 'admin-map', SPOT.lat, SPOT.lng)
  await pa.getByTestId('register-submit').click()
  const number = ((await pa.getByTestId('register-number').textContent()) ?? '').trim()
  expect(number).toMatch(/^K\d{4}$/)
  await expect(pa.getByTestId('register-qr')).toContainText(number)
  await expect(pa.getByTestId(`admin-device-${number}`)).toBeVisible()
  await expect(pa.getByTestId(`status-${number}`)).toHaveValue('active')
  await expect(ps.getByTestId(`device-${number}`)).toBeVisible({ timeout: 10_000 })

  // 수리 중으로 바꾸면 학생 목록에서 사라지고, 운영 중으로 돌리면 다시 보인다.
  await pa.getByTestId(`status-${number}`).selectOption('repair')
  await expect(pa.getByTestId(`status-${number}`)).toHaveValue('repair')
  await expect(ps.getByTestId(`device-${number}`)).toHaveCount(0, { timeout: 10_000 })
  await pa.getByTestId(`status-${number}`).selectOption('active')
  await expect(pa.getByTestId(`status-${number}`)).toHaveValue('active')
  await expect(ps.getByTestId(`device-${number}`)).toBeVisible({ timeout: 10_000 })

  // 운영 규칙: 버전과 위치 정보 보관 기간
  await pa.getByTestId('tab-rules').click()
  await expect(pa.getByTestId('rules-view')).toBeVisible()
  await expect(pa.getByTestId('rules-version')).not.toBeEmpty()
  await expect(pa.getByTestId('rules-view')).toContainText('180')

  // 확인 필요: 비어 있어도 화면은 뜬다
  await pa.getByTestId('tab-review').click()
  await expect(pa.getByTestId('review')).toBeVisible()
  await pa.getByTestId('tab-overdue').click()
  await expect(pa.getByTestId('overdue-table')).toBeVisible()

  await admin.context.close()
  await student.context.close()
})

test('admin: a student cannot open the admin screen', async ({ browser }) => {
  const b = await login(browser, 'student-b', '/', 'login-button')
  await b.page.waitForURL((u) => u.pathname === '/')
  await b.page.goto('/admin/')
  await expect(b.page.getByTestId('admin-forbidden')).toContainText('관리자만 쓸 수 있어요')
  await expect(b.page.getByTestId('to-student')).toBeVisible()
  await b.context.close()
})

test('logout: the session ends and a reload still shows the login button', async ({ browser }) => {
  const a = await login(browser, 'student-a', '/', 'login-button')
  const page = a.page
  await page.waitForURL((u) => u.pathname === '/')
  await expect(page.getByTestId('device-list')).toBeVisible()
  await page.getByTestId('logout-button').click()
  await expect(page.getByTestId('login-button')).toBeVisible()
  await page.reload()
  await expect(page.getByTestId('login-button')).toBeVisible()
  await a.context.close()
})

test('shuttle: the simulator bus shows up and moves', async ({ browser }) => {
  const a = await login(browser, 'student-a', '/', 'login-button')
  const page = a.page
  await page.waitForURL((u) => u.pathname === '/')
  const marker = page.getByTestId('shuttle-R1')
  await expect(marker).toBeAttached({ timeout: 15_000 })
  await expect(page.getByTestId('shuttle-item-R1')).toContainText('다음 정류장')
  await expect(page.getByTestId('shuttle-stale')).toHaveCount(0)
  const first = await marker.getAttribute('transform')
  await expect
    .poll(async () => marker.getAttribute('transform'), { timeout: 12_000, intervals: [1000] })
    .not.toBe(first)
  await a.context.close()
})
