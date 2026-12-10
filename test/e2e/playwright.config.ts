import { defineConfig } from '@playwright/test'

// e2e: 기본 운영 규칙으로 도는 화면 시험 (make e2e).
// rehearsal: 시간 값을 줄인 규칙으로 S1~S13 을 휴대폰 화면에서 한 번에 도는 시연 리허설 (make rehearsal).
export default defineConfig({
  testDir: '.',
  testMatch: '**/*.spec.ts',
  timeout: 120_000,
  workers: 1,
  retries: 0,
  reporter: 'list',
  use: {
    channel: 'chrome',
    ignoreHTTPSErrors: true,
    baseURL: process.env.E2E_BASE_URL ?? 'https://localhost',
  },
  projects: [
    { name: 'e2e', testIgnore: 'rehearsal.spec.ts' },
    { name: 'rehearsal', testMatch: 'rehearsal.spec.ts', timeout: 10 * 60_000 },
  ],
})
