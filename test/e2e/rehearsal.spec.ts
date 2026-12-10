import { test, expect, devices, type BrowserContext, type Page } from '@playwright/test'
import { giveBack, loginAdmin, loginStudent, reserve, reserveAndPay, startByNumber } from './helpers'

/**
 * 시연 리허설 (make rehearsal). 휴대폰 화면(Pixel 7)으로 S1~S12 를, 관리자 PC 화면으로 S8·S9·S11·S13 을 한 번에 돈다.
 * - 외부 없이 실행 (AD-T001): 스택은 바깥으로 나가는 길이 없는 망에서 돌고, 브라우저 요청도 이 서버 밖으로 나가지 않는지 센다.
 * - 시간 처리 (AD-I003): 리허설 규칙은 결제 제한·예약 유지 1분, 선결제 1분, 최대 이용 2분이다.
 *   1분 주기 정리가 한 번 돌 시간을 더해 "마감 + 1분 + 화면 폴링" 안에 처리되는지 본다.
 * 학생 네 명이 서로 다른 기기로 동시에 움직여 전체가 3분 안팎에 끝난다.
 * S7 실제 SSO 와 S13 결제 불일치 만들기는 리허설 밖이다(가짜 로그인, 시연 버튼 없음). S13 은 관리자 화면에서 목록만 연다.
 */
const phone = { ...devices['Pixel 7'] }
delete (phone as { defaultBrowserType?: string }).defaultBrowserType

// 1분 마감 + 1분 정리 주기 + 화면 폴링(5초) + 여유
const AFTER_DEADLINE = 150_000

const outside: string[] = []
let seen = 0
function watchOutside(ctx: BrowserContext) {
  const host = new URL(test.info().project.use.baseURL ?? 'https://localhost').hostname
  ctx.on('request', (r) => {
    seen++
    const u = new URL(r.url())
    if (!['data:', 'blob:'].includes(u.protocol) && u.hostname !== host) outside.push(r.url())
  })
  return ctx
}

const step = (name: string, body: () => Promise<void>) => test.step(name, body)

test('rehearsal: S1–S13 on phones, offline, with real timers', async ({ browser }) => {
  const admin = await loginAdmin(browser, { viewport: { width: 1280, height: 860 } })
  watchOutside(admin.context)
  const A = await loginStudent(browser, 'student-a', phone)
  const B = await loginStudent(browser, 'student-b', phone)
  const C = await loginStudent(browser, 'student-c', phone)
  const D = await loginStudent(browser, 'student-d', phone)
  for (const s of [A, B, C, D]) watchOutside(s.context)

  await step('S1·S2 지도에 주변 기기와 셔틀, 셔틀 도착 예상', async () => {
    const p = A.page
    await expect(p.getByTestId('campus-map')).toBeVisible()
    await expect(p.getByTestId('device-list').locator('li').first()).toBeVisible()
    await expect(p.getByTestId('shuttle-list')).toContainText(/약 \d+분/, { timeout: 15_000 })
    await p.getByTestId('find-nearest').click()
    await expect(p.getByTestId('device-detail')).toBeVisible()
  })

  // 각 학생의 흐름을 동시에 돌린다.
  const laneA = async (p: Page) => {
    await step('A · S3 결제하고 예약 확정, 남은 시간 표시 (처음이라 위치 동의·면허 확인)', async () => {
      await reserveAndPay(p, 'K0003')
      await expect(p.getByTestId('hold-countdown')).toHaveText(/^00:[0-5]\d$/)
    })
    await step('A · S4 휴대폰 카메라로 찍은 QR 주소로 이용 시작', async () => {
      await p.goto('/d/K0003')
      await p.getByTestId('qr-start').click()
      await expect(p.getByTestId('rental-status')).toHaveAttribute('data-status', 'in_use')
    })
    const ap = admin.page
    await step('A · S11 최대 이용 시간이 지나면 관리자 화면에 나타나고, 관리자가 강제 종료', async () => {
      await expect(async () => {
        await ap.getByTestId('tab-dashboard').click()
        await ap.getByTestId('tab-overdue').click()
        await expect(ap.getByTestId('overdue-K0003')).toBeVisible({ timeout: 3000 })
      }).toPass({ timeout: 4 * 60_000, intervals: [5000] })
      await ap.getByTestId('force-end-K0003').click()
      await expect(ap.getByTestId('force-end-dialog')).toBeVisible()
      await ap.getByTestId('force-end-confirm').click()
      await expect(ap.getByTestId('force-end-result')).toContainText('미납')
    })
    await step('A · S12 미납이 있으면 예약이 막히고, 미납을 내면 다시 예약된다', async () => {
      await expect(p.getByTestId('rental-status')).toHaveCount(0, { timeout: 15_000 })
      await expect(p.getByTestId('unpaid-banner')).toBeVisible()
      await p.getByTestId('marker-K0002').click()
      await p.getByTestId('detail-reserve').click()
      await expect(p.getByTestId('error-message')).toContainText('내지 않은 추가 요금')
      await p.getByTestId('pay-unpaid').click()
      await p.waitForURL('**/demo/pay**')
      await p.getByTestId('pay-success').click()
      await p.waitForURL((u) => u.pathname === '/')
      await expect(p.getByTestId('unpaid-banner')).toHaveCount(0, { timeout: 15_000 })
      await reserveAndPay(p, 'K0002')
      await startByNumber(p, 'K0002')
      await giveBack(p)
    })
  }

  const laneB = async (p: Page) => {
    await step('B · S5 선결제 시간을 넘겨 반납하면 추가 요금, 바로 결제', async () => {
      await reserveAndPay(p, 'K0005')
      await startByNumber(p, 'K0005')
      await expect(p.getByTestId('expected-extra')).toHaveText(/[1-9][\d,]*원/, { timeout: AFTER_DEADLINE })
      await giveBack(p)
      await expect(p.getByTestId('return-result')).toContainText('추가 요금')
      await p.getByTestId('pay-extra').click()
      await p.waitForURL('**/demo/pay**')
      await p.getByTestId('pay-success').click()
      await p.waitForURL((u) => u.pathname === '/')
      await expect(p.getByTestId('payment-result')).toBeVisible()
      await expect(p.getByTestId('unpaid-banner')).toHaveCount(0, { timeout: 15_000 })
    })
  }

  const laneC = async (p: Page) => {
    await step('C · S6 결제 제한 시간 안에 결제하지 않으면 기기를 풀어 준다', async () => {
      await reserve(p, 'B0002')
      await p.goto('/') // 결제창을 닫고 돌아온다
      await expect(p.getByTestId('rental-status')).toHaveAttribute('data-status', 'pending_payment')
      await expect(p.getByTestId('pay-countdown')).toBeVisible()
      await expect(p.getByTestId('rental-status')).toHaveCount(0, { timeout: AFTER_DEADLINE })
      await expect(p.getByTestId('marker-B0002')).toBeVisible({ timeout: 15_000 })
    })
    await step('C · S10 도착해 보니 고장: 신고하면 예약이 취소·환불되고 기기는 지도에서 사라진다', async () => {
      await reserveAndPay(p, 'B0002')
      await p.getByTestId('report-button').click()
      await p.getByTestId('report-kind-missing').click()
      await p.getByTestId('report-submit').click()
      await expect(p.getByTestId('report-result')).toContainText('환불')
      await expect(p.getByTestId('marker-B0002')).toHaveCount(0, { timeout: 15_000 })
    })
  }

  const laneD = async (p: Page) => {
    await step('D · S6 결제 후 예약 유지 시간 안에 이용을 시작하지 않으면 취소하고 환불', async () => {
      await reserveAndPay(p, 'K0001')
      await expect(p.getByTestId('error-message')).toContainText('예약 유지 시간이 지나', { timeout: AFTER_DEADLINE })
      await expect(p.getByTestId('rental-status')).toHaveCount(0)
      await expect(p.getByTestId('device-K0001')).toBeVisible({ timeout: 15_000 })
    })
  }

  const laneAdmin = async (ap: Page) => {
    await step('관리 · S8 기기 등록(번호·QR 발급), 수리 중으로 숨기면 학생 지도에서 사라지고 되돌리면 다시 보인다', async () => {
      await ap.getByTestId('tab-devices').click()
      await ap.getByTestId('register-open').click()
      const map = ap.getByTestId('admin-map')
      const box = (await map.boundingBox())!
      await map.click({ position: { x: box.width * 0.93, y: box.height * 0.93 } })
      await ap.getByTestId('register-submit').click()
      await expect(ap.getByTestId('register-number')).toHaveText(/^K\d{4}$/)
      await expect(ap.getByTestId('qr-card').locator('svg')).toBeVisible()
      await ap.getByTestId('status-K0004').selectOption('repair')
      await expect(ap.getByTestId('device-message')).toContainText('K0004')
      await expect(D.page.getByTestId('marker-K0004')).toHaveCount(0, { timeout: 15_000 })
      await ap.getByTestId('status-K0004').selectOption('active')
      await expect(D.page.getByTestId('marker-K0004')).toBeVisible({ timeout: 15_000 })
    })
  }

  await Promise.all([laneA(A.page), laneB(B.page), laneC(C.page), laneD(D.page), laneAdmin(admin.page)])

  await step('관리 · S9 대시보드에 오늘의 대여·결제·환불, S13 확인 필요 결제 목록', async () => {
    const ap = admin.page
    await ap.getByTestId('tab-dashboard').click()
    // 대시보드는 30초마다 다시 읽는다. 환불은 1분 주기로 처리되므로 탭을 바꿔 가며 기다린다.
    await expect(async () => {
      await ap.getByTestId('tab-devices').click()
      await ap.getByTestId('tab-dashboard').click()
      await expect(ap.getByTestId('stat-today-rentals').locator('strong')).toHaveText(/^[1-9]\d*$/, { timeout: 3000 })
      await expect(ap.getByTestId('stat-today-paid').locator('strong')).toHaveText(/^[1-9][\d,]*원$/, { timeout: 3000 })
      await expect(ap.getByTestId('stat-today-refunded').locator('strong')).toHaveText(/^[1-9][\d,]*원$/, { timeout: 3000 })
    }).toPass({ timeout: 150_000, intervals: [5000] })
    await expect(ap.getByTestId('stat-devices-inuse').locator('strong')).toHaveText('0')
    await ap.getByTestId('tab-review').click()
    await expect(ap.getByTestId('review')).toBeVisible()
    await expect(ap.getByTestId('review').getByTestId('error-message')).toHaveCount(0)
  })

  await step('외부 없이 실행: 브라우저가 이 서버 밖으로 요청을 보내지 않았다', async () => {
    expect(seen).toBeGreaterThan(100) // 요청을 실제로 세고 있었다
    expect(outside).toEqual([])
  })

  for (const s of [A, B, C, D, admin]) await s.context.close()
})
