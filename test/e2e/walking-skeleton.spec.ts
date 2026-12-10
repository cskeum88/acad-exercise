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

// 지도: 가상 캠퍼스 좌표(위도·경도)를 화면 클릭 위치로 바꾼다. 기본 위치는 학생회관 앞이다.
// 기기를 옮기거나 예약하지 않으므로 다른 시나리오에 영향이 없고, 기기들이 처음 자리에 있는 맨 앞에서 돈다.
test('find nearest: picks the closest device and follows a moved position', async ({ browser }) => {
  const b = await login(browser, 'student-b')
  const page = b.page
  await expect(page.getByTestId('device-B0001')).toBeVisible()

  await page.getByTestId('find-nearest').click()
  const detail = page.getByTestId('device-detail')
  await expect(detail).toBeVisible()
  await expect(page.getByTestId('detail-number')).toHaveText('B0001')
  await expect(page.getByTestId('detail-fee')).toContainText(/\d+분/) // 운영 규칙의 시간(분)이 보인다
  await expect(detail).toContainText('걸어서')
  await expect(page.getByTestId('nearest-line')).toBeVisible()
  await expect(page.getByTestId('detail-reserve')).toBeVisible()

  // 공학관 쪽(남동) K0004 가까이를 눌러 내 위치를 옮긴 뒤 다시 찾는다.
  const map = page.getByTestId('campus-map')
  const [, , vw, vh] = ((await map.getAttribute('viewBox')) ?? '0 0 1 1').split(' ').map(Number)
  const box = (await map.boundingBox())!
  const mx = (126.9798 - 126.974) * 88190 + 22
  const my = (37.569 - 37.565) * 111320 + 22
  await map.click({ position: { x: (box.width * mx) / vw, y: (box.height * my) / vh } })
  await page.getByTestId('find-nearest').click()
  await expect(page.getByTestId('detail-number')).toHaveText('K0004')
  await b.context.close()
})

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

// 결제창까지 가서 성공을 고른다. 처음이면 위치 동의, 킥보드면 면허 확인 창이 먼저 뜬다.
async function reserveAndPay(page: Page, number: string) {
  await page.getByTestId(`reserve-${number}`).click()
  const consent = page.getByTestId('consent-dialog')
  const license = page.getByTestId('license-dialog')
  await expect(consent.or(license).or(page.getByTestId('pay-success')).first()).toBeVisible()
  if (await consent.isVisible()) {
    await page.getByTestId('consent-agree').click()
    await expect(consent).toHaveCount(0)
    await expect(license.or(page.getByTestId('pay-success')).first()).toBeVisible()
  }
  if (await license.isVisible()) {
    await page.getByTestId('license-check').check()
    await page.getByTestId('license-agree').click()
  }
  await page.waitForURL('**/demo/pay**')
  await page.getByTestId('pay-success').click()
  await page.waitForURL((u) => u.pathname === '/')
  await expect(page.getByTestId('rental-status')).toHaveAttribute('data-status', 'reserved', { timeout: 10_000 })
}

// 한 학생이 반납한 뒤 바로 다른 기기를 빌린다. 진행 중인 대여가 있는 동안에는 다른 기기를 예약할 수 없게 보인다(1인 1대).
test('return then rent another device, one rental at a time', async ({ browser }) => {
  const b = await login(browser, 'student-b', true)
  const page = b.page
  const reserveButtons = page.locator('[data-testid^="reserve-"]')

  for (const number of ['K0002', 'B0001']) {
    await reserveAndPay(page, number)
    await expect(page.getByTestId('rental-device')).toContainText(number)
    await expect(page.getByTestId('one-at-a-time')).toBeVisible()
    await expect(reserveButtons).toHaveCount(0)
    await expect(page.getByTestId('device-list').getByTestId(`device-${number}`)).toHaveCount(0)

    await page.getByTestId('start-button').click()
    await expect(page.getByTestId('rental-status')).toHaveAttribute('data-status', 'in_use')
    await expect(page.getByTestId('payment-result')).toHaveCount(0)
    await expect(reserveButtons).toHaveCount(0)

    await page.getByTestId('return-button').click()
    await expect(page.getByTestId('return-result')).toBeVisible()
    await expect(page.getByTestId('rental-status')).toHaveCount(0)
    await expect(page.getByTestId('one-at-a-time')).toHaveCount(0)
    await expect(page.getByTestId(`reserve-${number}`)).toBeVisible({ timeout: 8000 })
    await expect(page.getByTestId('error-message')).toHaveCount(0)
  }
  await b.context.close()
})

// 고장 신고: 이용 전에 신고하면 예약이 취소되고 환불되며, 그 기기는 목록에서 사라진다.
// 앞 시나리오에서 A 는 이미 동의를 마쳤고 B0003 은 아무도 건드리지 않았다. 끝나면 진행 중인 대여가 없다.
test('report broken device before use: refunded and device disappears', async ({ browser }) => {
  const a = await login(browser, 'student-a')
  const page = a.page
  await expect(page.getByTestId('device-B0003')).toBeVisible()
  await reserveAndPay(page, 'B0003')

  await page.getByTestId('report-button').click()
  await expect(page.getByTestId('report-dialog')).toBeVisible()
  await expect(page.getByTestId('report-submit')).toBeDisabled()
  await page.getByTestId('report-kind-broken').click()
  await page.getByTestId('report-memo').fill('핸들이 헐거워요')
  await page.getByTestId('report-submit').click()

  await expect(page.getByTestId('report-result')).toContainText('환불')
  await expect(page.getByTestId('rental-status')).toHaveCount(0)
  await expect(page.getByTestId('error-message')).toHaveCount(0)
  await expect(page.getByTestId('device-B0003')).toHaveCount(0, { timeout: 10_000 })
  await a.context.close()
})
