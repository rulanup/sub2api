import { defineConfig } from '@playwright/test'

/**
 * Channel Monitor V2 visual acceptance.
 *
 * Required environment variables (see e2e/.env.example):
 *   E2E_BASE_URL, E2E_USER_EMAIL, E2E_USER_PASSWORD,
 *   E2E_ADMIN_EMAIL, E2E_ADMIN_PASSWORD, E2E_DB_DSN, E2E_ALLOW_DB_SEED=1
 *
 * The suite uses the real backend, PostgreSQL and Redis. The global setup
 * seeds test-owned rows through backend/cmd/monitor-e2e-seed and the global
 * teardown removes only those rows.
 */
export default defineConfig({
  testDir: './e2e',
  testMatch: /.*\.spec\.ts/,
  fullyParallel: false,
  workers: 1,
  retries: 0,
  timeout: 90_000,
  expect: { timeout: 10_000 },
  reporter: [
    ['list'],
    ['html', { outputFolder: 'playwright-report', open: 'never' }],
  ],
  globalSetup: './e2e/global-setup.ts',
  globalTeardown: './e2e/global-teardown.ts',
  use: {
    baseURL: process.env.E2E_BASE_URL,
    viewport: { width: 1440, height: 900 },
    timezoneId: 'Asia/Shanghai',
    locale: 'zh-CN',
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
    video: 'off',
  },
  projects: [
    {
      name: 'chrome',
      use: { browserName: 'chromium', channel: 'chrome' },
    },
  ],
})
