import { expect, type Browser, type BrowserContextOptions, type Page } from '@playwright/test'
import { writeFileSync } from 'node:fs'
import qrcode from 'qrcode-generator'

export const password = process.env.DEMO_PASSWORD ?? 'demo1234'

export type Student = 'student-a' | 'student-b' | 'student-c' | 'student-d'

// 학생 화면에서 로그인한다. start 를 주면 그 주소(예: QR 주소 /d/K0003)에서 시작한다.
export async function loginStudent(browser: Browser, account: Student, opts: BrowserContextOptions = {}, start = '/') {
  const context = await browser.newContext(opts)
  const page = await context.newPage()
  await page.goto(start)
  await page.getByTestId('login-button').click()
  await page.getByTestId(`demo-account-${account}`).check()
  await page.getByTestId('demo-password').fill(password)
  await page.getByTestId('demo-login-submit').click()
  await page.waitForURL((u) => u.pathname === '/')
  return { context, page }
}

// 관리자 화면에서 로그인한다.
export async function loginAdmin(browser: Browser, opts: BrowserContextOptions = {}) {
  const context = await browser.newContext(opts)
  const page = await context.newPage()
  await page.goto('/admin/')
  await page.getByTestId('admin-login').click()
  await page.getByTestId('demo-account-admin').check()
  await page.getByTestId('demo-password').fill(password)
  await page.getByTestId('demo-login-submit').click()
  await page.waitForURL((u) => u.pathname.startsWith('/admin'))
  return { context, page }
}

// 학생 지도에서 가상 캠퍼스 좌표(위도·경도)에 해당하는 곳을 눌러 내 위치를 옮긴다 (지도 둘레 여백 22).
export async function moveMe(page: Page, lat: number, lng: number) {
  const map = page.getByTestId('campus-map')
  const [, , vw, vh] = ((await map.getAttribute('viewBox')) ?? '0 0 1 1').split(' ').map(Number)
  const box = (await map.boundingBox())!
  const x = (lng - 126.974) * 88190 + 22
  const y = (37.569 - lat) * 111320 + 22
  await map.click({ position: { x: (box.width * x) / vw, y: (box.height * y) / vh } })
}

// 지도에서 기기를 눌러 상세를 열고 예약한다(반경 밖 기기도 고를 수 있다).
// 처음이면 위치 동의, 킥보드면 면허 확인 창이 먼저 뜬다. 결제창으로 넘어가면 돌아온다.
export async function reserve(page: Page, number: string) {
  await page.getByTestId(`marker-${number}`).click()
  await expect(page.getByTestId('detail-number')).toHaveText(number)
  await page.getByTestId('detail-reserve').click()
  const consent = page.getByTestId('consent-dialog')
  const license = page.getByTestId('license-dialog')
  const pay = page.getByTestId('pay-success')
  await expect(consent.or(license).or(pay).first()).toBeVisible()
  if (await consent.isVisible()) {
    await page.getByTestId('consent-agree').click()
    await expect(consent).toHaveCount(0)
    await expect(license.or(pay).first()).toBeVisible()
  }
  if (await license.isVisible()) {
    await page.getByTestId('license-check').check()
    await page.getByTestId('license-agree').click()
  }
  await page.waitForURL('**/demo/pay**')
}

export async function reserveAndPay(page: Page, number: string) {
  await reserve(page, number)
  await page.getByTestId('pay-success').click()
  await page.waitForURL((u) => u.pathname === '/')
  await expect(page.getByTestId('rental-status')).toHaveAttribute('data-status', 'reserved', { timeout: 10_000 })
}

// 카메라 없이 이용 시작: 스캔 창에서 기기에 적힌 번호를 입력한다.
export async function startByNumber(page: Page, number: string) {
  await page.getByTestId('start-button').click()
  await expect(page.getByTestId('scan-dialog')).toBeVisible()
  await page.getByTestId('code-input').fill(number)
  await page.getByTestId('code-submit').click()
  await expect(page.getByTestId('rental-status')).toHaveAttribute('data-status', 'in_use')
  await expect(page.getByTestId('scan-dialog')).toHaveCount(0)
}

// 시연용 QR 모의 인증으로 이용 시작: 예약한 기기의 QR 주소가 카메라로 읽었을 때와 같은 길로 서버에 간다.
export async function startByMockQr(page: Page, number: string) {
  await page.getByTestId('start-button').click()
  await expect(page.getByTestId('mock-qr-submit')).toHaveText(`${number} QR 모의 인증`)
  await page.getByTestId('mock-qr-submit').click()
  await expect(page.getByTestId('rental-status')).toHaveAttribute('data-status', 'in_use')
  await expect(page.getByTestId('scan-dialog')).toHaveCount(0)
}

// 반납한다. at 을 주면 먼저 그 자리로 내 위치를 옮긴다(다른 시험이 기대하는 기기 배치를 흐트러뜨리지 않으려고).
export async function giveBack(page: Page, at?: { lat: number; lng: number }) {
  if (at) await moveMe(page, at.lat, at.lng)
  await page.getByTestId('return-button').click()
  await expect(page.getByTestId('return-result')).toBeVisible()
  await expect(page.getByTestId('rental-status')).toHaveCount(0)
}

/**
 * Chrome 의 가짜 카메라(--use-file-for-fake-video-capture)에 넣을 영상 파일을 만든다.
 * 회색 바탕 가운데에 text 를 담은 QR 을 그린 Y4M(흑백) 영상이다. Chrome 은 이 파일을 되풀이해 보여 준다.
 */
export function writeQrVideo(path: string, text: string) {
  const W = 640
  const H = 480
  const qr = qrcode(0, 'M')
  qr.addData(text)
  qr.make()
  const n = qr.getModuleCount()
  const cell = Math.floor((Math.min(W, H) * 0.75) / (n + 8))
  const size = (n + 8) * cell
  const ox = Math.floor((W - size) / 2)
  const oy = Math.floor((H - size) / 2)
  const y = Buffer.alloc(W * H, 90)
  for (let py = 0; py < size; py++) {
    for (let px = 0; px < size; px++) {
      const r = Math.floor(py / cell) - 4
      const c = Math.floor(px / cell) - 4
      const dark = r >= 0 && c >= 0 && r < n && c < n && qr.isDark(r, c)
      y[(oy + py) * W + ox + px] = dark ? 0 : 255
    }
  }
  const uv = Buffer.alloc((W * H) / 4, 128)
  const frame = Buffer.concat([Buffer.from('FRAME\n'), y, uv, uv])
  writeFileSync(path, Buffer.concat([Buffer.from(`YUV4MPEG2 W${W} H${H} F10:1 Ip A1:1 C420jpeg\n`), frame, frame, frame]))
}
