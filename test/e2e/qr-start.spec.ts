import { test, expect, chromium } from '@playwright/test'
import { mkdtempSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { giveBack, loginStudent, reserve, reserveAndPay, writeQrVideo } from './helpers'

// 이용 시작 (S4, F09, 3.7). 학생 C 만 쓰고, 반납은 기기의 처음 자리에서 해서 다른 시험의 기기 배치를 바꾸지 않는다.
const K0005 = { lat: 37.5645, lng: 126.9763 }
const B0002 = { lat: 37.5683, lng: 126.98 }
const K0003 = { lat: 37.5679, lng: 126.9768 }

const baseURL = () => test.info().project.use.baseURL ?? 'https://localhost'

// 가짜 카메라가 qrText 를 담은 QR 을 비추는 Chrome 을 띄운다.
async function chromeWithCamera(qrText: string) {
  const file = join(mkdtempSync(join(tmpdir(), 'qr-')), 'camera.y4m')
  writeQrVideo(file, qrText)
  return chromium.launch({
    channel: 'chrome',
    args: ['--use-fake-ui-for-media-stream', '--use-fake-device-for-media-stream', `--use-file-for-fake-video-capture=${file}`],
  })
}

test('QR camera: a wrong QR is refused, the reserved device QR starts the ride', async () => {
  const opts = { baseURL: baseURL(), ignoreHTTPSErrors: true, permissions: ['camera'] }

  // 1) 다른 기기(K0003)의 QR 을 비춘다 → 예약한 기기가 아니라는 안내, 이용은 시작되지 않는다.
  const wrong = await chromeWithCamera(`${baseURL()}/d/K0003`)
  const c = await loginStudent(wrong, 'student-c', opts)
  await reserveAndPay(c.page, 'K0005')
  await c.page.getByTestId('start-button').click()
  await expect(c.page.getByTestId('scan-dialog')).toHaveAttribute('data-camera', 'on')
  await expect(c.page.getByTestId('scan-error')).toContainText('예약한 기기 번호와 달라요')
  await expect(c.page.getByTestId('rental-status')).toHaveAttribute('data-status', 'reserved')
  await c.page.getByTestId('scan-cancel').click()
  const session = await c.context.storageState()
  await wrong.close()

  // 2) 같은 학생이 예약한 기기(K0005)의 QR 을 비춘다 → 버튼을 누르고 비추기만 하면 시작된다.
  const right = await chromeWithCamera(`${baseURL()}/d/K0005`)
  const ctx = await right.newContext({ ...opts, storageState: session })
  const page = await ctx.newPage()
  await page.goto('/')
  await expect(page.getByTestId('rental-status')).toHaveAttribute('data-status', 'reserved')
  const t0 = Date.now()
  await page.getByTestId('start-button').click()
  await expect(page.getByTestId('rental-status')).toHaveAttribute('data-status', 'in_use')
  const ms = Date.now() - t0
  console.log(`QR scan → in_use: ${ms} ms`)
  test.info().annotations.push({ type: 'qr-start-ms', description: String(ms) })
  expect(ms).toBeLessThan(5000) // 카메라 켜기 포함. 서버 확인은 AD-P003(2초) 기준
  await expect(page.getByTestId('scan-dialog')).toHaveCount(0)

  await giveBack(page, K0005)
  await right.close()
})

test('no camera: the scan window falls back to typing the device number', async ({ browser }) => {
  const c = await loginStudent(browser, 'student-c')
  const page = c.page
  await reserveAndPay(page, 'B0002')
  await page.getByTestId('start-button').click()
  await expect(page.getByTestId('camera-off')).toBeVisible()

  await page.getByTestId('code-input').fill('b0001')
  await page.getByTestId('code-submit').click()
  await expect(page.getByTestId('scan-error')).toContainText('예약한 기기 번호와 달라요')
  await expect(page.getByTestId('rental-status')).toHaveAttribute('data-status', 'reserved')

  await page.getByTestId('code-input').fill('b0002') // 소문자로 넣어도 된다
  await page.getByTestId('code-submit').click()
  await expect(page.getByTestId('rental-status')).toHaveAttribute('data-status', 'in_use')
  await expect(page.getByTestId('scan-dialog')).toHaveCount(0)

  await giveBack(page, B0002)
  await c.context.close()
})

// 시연에는 기기 실물이 없다. "QR 모의 인증"은 예약한 기기의 QR 주소를 카메라로 읽은 값과 같은 길로 보내고,
// 예약한 기기인지는 서버가 똑같이 확인한다.
test('mock QR: without a real sticker, the reserved device QR address goes through the same server check', async ({ browser }) => {
  const c = await loginStudent(browser, 'student-c')
  const page = c.page
  await reserveAndPay(page, 'K0005')
  await page.getByTestId('start-button').click()
  await expect(page.getByTestId('mock-qr-submit')).toHaveText('K0005 QR 모의 인증')
  const sent = page.waitForRequest((r) => r.url().endsWith('/api/rentals/start'))
  await page.getByTestId('mock-qr-submit').click()
  expect((await sent).postDataJSON()).toEqual({ code: `${new URL(page.url()).origin}/d/K0005` })
  await expect(page.getByTestId('rental-status')).toHaveAttribute('data-status', 'in_use')
  await expect(page.getByTestId('scan-dialog')).toHaveCount(0)

  await giveBack(page, K0005)
  await c.context.close()
})

// 휴대폰 기본 카메라로 기기의 QR 을 찍으면 https://도메인/d/K0003 이 열린다.
test('phone camera link: /d/K0003 picks the device, and starts the ride once reserved', async ({ browser }) => {
  // 로그인 전에 QR 주소로 들어와도, 로그인을 마치면 그 기기가 골라져 있다.
  const c = await loginStudent(browser, 'student-c', {}, '/d/K0003')
  const page = c.page
  await expect(page.getByTestId('device-detail')).toBeVisible()
  await expect(page.getByTestId('detail-number')).toHaveText('K0003')
  expect(new URL(page.url()).pathname).toBe('/')

  await reserve(page, 'K0003')
  await page.getByTestId('pay-success').click()
  await page.waitForURL((u) => u.pathname === '/')
  await expect(page.getByTestId('rental-status')).toHaveAttribute('data-status', 'reserved', { timeout: 10_000 })
  await expect(page.getByTestId('qr-landing')).toHaveCount(0)

  // 기기 앞에서 다시 찍는다: 찍기 → 주소 열기 → "이 기기로 이용 시작" (3단계, AD-U001)
  await page.goto('/d/K0003')
  await expect(page.getByTestId('qr-landing')).toBeVisible()
  await page.getByTestId('qr-start').click()
  await expect(page.getByTestId('rental-status')).toHaveAttribute('data-status', 'in_use')
  await expect(page.getByTestId('qr-landing')).toHaveCount(0)

  await giveBack(page, K0003)
  await c.context.close()
})
