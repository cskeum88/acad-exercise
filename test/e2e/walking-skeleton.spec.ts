import { test, expect, type Browser, type Page } from '@playwright/test'

const password = process.env.DEMO_PASSWORD ?? 'demo1234'

async function login(browser: Browser, account: 'student-a' | 'student-b', geolocation?: boolean) {
  const context = await browser.newContext(
    geolocation
      ? { geolocation: { latitude: 37.5, longitude: 127.0 }, permissions: ['geolocation'] }
      : {},
  )
  const page = await context.newPage()
  await page.goto('/')
  await page.getByTestId('login-button').click()
  await page.getByTestId(`demo-account-${account}`).check()
  await page.getByTestId('demo-password').fill(password)
  await page.getByTestId('demo-login-submit').click()
  await page.waitForURL((u) => u.pathname === '/')
  return { context, page }
}

test('walking skeleton: reserve, pay, start, return', async ({ browser }) => {
  const a = await login(browser, 'student-a', true)
  const b = await login(browser, 'student-b')
  const pa: Page = a.page
  const pb: Page = b.page

  await expect(pa.getByTestId('device-list').getByTestId('device-K0001')).toBeVisible()
  await expect(pb.getByTestId('device-list').getByTestId('device-K0001')).toBeVisible()

  // AD-U002: B 의 목록은 A 가 예약을 누른 뒤 약 7초 안에 바뀐다 (조회 목록 2초 + 화면 폴링 5초).
  // A 가 결제하는 동안에도 B 쪽 시간을 재도록 기다림을 먼저 걸어 둔다.
  // 처음 킥보드를 예약하면 위치정보 동의 → 면허 확인을 거친다. 예약은 license-agree 에서 만들어진다.
  await pa.getByTestId('reserve-K0001').click()
  await expect(pa.getByTestId('consent-dialog')).toBeVisible()
  await pa.getByTestId('consent-agree').click()
  await expect(pa.getByTestId('license-dialog')).toBeVisible()
  await expect(pa.getByTestId('license-agree')).toBeDisabled()
  await pa.getByTestId('license-check').check()
  const reservedAt = Date.now()
  await pa.getByTestId('license-agree').click()
  const hidden = expect(pb.getByTestId('device-K0001'))
    .toHaveCount(0, { timeout: 8000 })
    .then(() => Date.now() - reservedAt)
  await pa.waitForURL('**/demo/pay**')
  await pa.getByTestId('pay-success').click()
  await pa.waitForURL((u) => u.pathname === '/')
  await expect(pa.getByTestId('payment-result')).toBeVisible()
  await expect(pa.getByTestId('rental-status')).toHaveAttribute('data-status', 'reserved', {
    timeout: 10_000,
  })

  const hiddenMs = await hidden
  expect(hiddenMs).toBeLessThanOrEqual(8000)
  console.log(`B list update after A reserve click: ${hiddenMs} ms`)
  test.info().annotations.push({ type: 'list-update-ms (hide)', description: String(hiddenMs) })

  // 예약한 기기가 기본으로 보이고, 번호를 다시 입력하지 않고 버튼 하나로 시작한다.
  await expect(pa.getByTestId('rental-device')).toContainText('K0001')
  await expect(pa.getByTestId('start-button')).toContainText('K0001')
  await pa.getByTestId('start-button').click()
  await expect(pa.getByTestId('rental-status')).toHaveAttribute('data-status', 'in_use')

  await pa.getByTestId('return-button').click()
  await expect(pa.getByTestId('return-result')).toBeVisible()
  await expect(pa.getByTestId('rental-status')).toHaveCount(0)
  const returnedAt = Date.now()

  await expect(pb.getByTestId('device-K0001')).toBeVisible({ timeout: 8000 })
  const backMs = Date.now() - returnedAt
  expect(backMs).toBeLessThanOrEqual(8000)
  console.log(`B list update after A return: ${backMs} ms`)
  test.info().annotations.push({ type: 'list-update-ms (reappear)', description: String(backMs) })

  await a.context.close()
  await b.context.close()
})

// 예약을 만들지 않으므로 첫 시나리오(같은 DB)에 영향이 없다.
test('consent dialog: cancel keeps browsing without reserving', async ({ browser }) => {
  const b = await login(browser, 'student-b')
  const pb = b.page
  await expect(pb.getByTestId('device-B0001')).toBeVisible()
  await pb.getByTestId('reserve-B0001').click()
  await expect(pb.getByTestId('consent-dialog')).toBeVisible()
  await pb.getByTestId('consent-cancel').click()
  await expect(pb.getByTestId('consent-dialog')).toHaveCount(0)
  expect(new URL(pb.url()).pathname).toBe('/')
  await expect(pb.getByTestId('device-list')).toBeVisible()
  await expect(pb.getByTestId('device-B0001')).toBeVisible()
  await expect(pb.getByTestId('rental-status')).toHaveCount(0)
  await b.context.close()
})
