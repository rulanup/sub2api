import fs from 'node:fs'
import path from 'node:path'
import type { Browser, BrowserContext, Page } from '@playwright/test'
import { test, expect } from './fixtures/monitor'
import { seedAuthStorage, type AuthSession } from './helpers/auth'
import {
  BAR_COUNTS,
  RANGES,
  bucketLocator,
  formatRangeInBrowser,
  openAdminMonitor,
  openUserMonitor,
  openUserMonitorRange,
  rowLocator,
  selectRange,
  testGroup,
} from './helpers/monitor'

const SEED_COUNTS: Record<string, number> = {
  healthy: 60,
  healthy_recent: 60,
  degraded: 56,
  critical: 150,
  insufficient_success: 1,
  insufficient_failure: 1,
  insufficient_49: 49,
  no_traffic: 0,
}

const VIEWPORTS = [
  { name: '1920x1080', width: 1920, height: 1080 },
  { name: '1440x900', width: 1440, height: 900 },
  { name: '1280x720', width: 1280, height: 720 },
  { name: '768x1024', width: 768, height: 1024 },
  { name: '390x844', width: 390, height: 844 },
  { name: '360x800', width: 360, height: 800 },
] as const

function screenshotDir() {
  const dir = path.resolve('test-results/screenshots')
  fs.mkdirSync(dir, { recursive: true })
  return dir
}

async function newAuthContext(
  browser: Browser,
  auth: AuthSession,
  options: {
    width: number
    height: number
    theme?: 'light' | 'dark'
    hasTouch?: boolean
    isMobile?: boolean
  },
): Promise<BrowserContext> {
  const context = await browser.newContext({
    viewport: { width: options.width, height: options.height },
    timezoneId: 'Asia/Shanghai',
    locale: 'zh-CN',
    colorScheme: options.theme ?? 'light',
    hasTouch: options.hasTouch,
    isMobile: options.isMobile,
  })
  await seedAuthStorage(context, auth, options.theme ?? 'light')
  return context
}

async function openUserWithAuth(page: Page, context: BrowserContext, auth: AuthSession) {
  await seedAuthStorage(context, auth)
  await openUserMonitor(page)
}

async function geometryOfTrack(row: ReturnType<typeof rowLocator>) {
  return row.locator('.pulse-track').evaluate((track) => {
    const cells = track.querySelectorAll('.pulse-cell')
    const last = cells[cells.length - 1]
    const tr = track.getBoundingClientRect()
    const lr = last.getBoundingClientRect()
    return {
      trackWidth: tr.width,
      trackRight: tr.right,
      lastRight: lr.right,
      scrollWidth: track.scrollWidth,
      clientWidth: track.clientWidth,
    }
  })
}

test.describe('Channel Monitor V2 — real backend', () => {
  test('renders fixed 90/96/84/90 bars, fills the card, keeps the axis and matches the API window', async ({
    page,
    context,
    userAuth,
    manifest,
  }) => {
    await seedAuthStorage(context, userAuth)
    const groups = manifest.groups
    const outDir = screenshotDir()

    for (const range of RANGES) {
      const matrix = await openUserMonitorRange(page, range)
      const expectedBars = BAR_COUNTS[range]
      for (const group of groups) {
        const row = rowLocator(page, group)
        await expect(row).toBeVisible()
        await expect(row.locator('.pulse-cell')).toHaveCount(expectedBars)

        const card = row.locator('xpath=ancestor::article[1]')
        const axis = card.locator('.pulse-axis')
        await expect(axis).toBeVisible()
        await expect(axis.locator('span')).toHaveCount(4)
        const ticks = await axis.locator('span').allTextContents()
        expect(ticks.every((tick) => tick.trim().length > 0)).toBeTruthy()

        const geometry = await geometryOfTrack(row)
        expect(geometry.trackWidth).toBeGreaterThan(100)
        expect(Math.abs(geometry.lastRight - geometry.trackRight)).toBeLessThanOrEqual(2)
        expect(geometry.scrollWidth).toBeLessThanOrEqual(geometry.clientWidth + 1)
      }

      const overflow = await page.evaluate(() => ({
        doc: document.documentElement.scrollWidth,
        win: window.innerWidth,
      }))
      expect(overflow.doc).toBeLessThanOrEqual(overflow.win + 1)

      const expectedRange = await formatRangeInBrowser(
        page,
        matrix.coverage.requested_start,
        matrix.coverage.requested_end,
      )
      await expect(page.locator('[data-testid="cards-range"]')).toHaveText(expectedRange)
      await page.screenshot({
        path: path.join(outDir, `user-${range}.png`),
        fullPage: true,
      })
    }
  })

  test('shows healthy, degraded, critical, insufficient, no-traffic and pending states in every range', async ({
    page,
    context,
    userAuth,
    manifest,
  }) => {
    await openUserWithAuth(page, context, userAuth)
    const openai = testGroup(manifest, 'openai')

    for (const range of RANGES) {
      await selectRange(page, range)
      const row = rowLocator(page, openai)
      await expect(row).toBeVisible()
      await expect(row.locator('.pulse-cell')).toHaveCount(BAR_COUNTS[range])
      const buckets = openai.buckets[range]

      const classByState: Array<[string, string]> = [
        ['healthy', 'pulse-cell--healthy'],
        ['degraded', 'pulse-cell--degraded'],
        ['critical', 'pulse-cell--critical'],
        ['no_traffic', 'pulse-cell--no_traffic'],
      ]
      for (const [state, className] of classByState) {
        const start = buckets[state]
        if (!start) continue
        const cell = bucketLocator(page, openai, start)
        await expect(cell).toHaveCount(1)
        await expect(cell).toHaveClass(new RegExp(className))
      }

      for (const state of ['insufficient_success', 'insufficient_failure', 'insufficient_49']) {
        const start = buckets[state]
        if (!start) continue
        const cell = bucketLocator(page, openai, start)
        await expect(cell).toHaveCount(1)
        await expect(cell).toHaveClass(/pulse-cell--insufficient/)
        await expect(cell).not.toHaveClass(/pulse-cell--healthy/)
        await expect(cell).not.toHaveClass(/pulse-cell--critical/)
      }
      if (buckets.insufficient_success) {
        await expect(bucketLocator(page, openai, buckets.insufficient_success)).toHaveClass(
          /pulse-cell--trend-healthy/,
        )
      }
      if (buckets.insufficient_failure) {
        await expect(bucketLocator(page, openai, buckets.insufficient_failure)).toHaveClass(
          /pulse-cell--trend-critical/,
        )
      }

      // The newest bucket is not complete yet; it must read as pending, not as
      // a real idle bucket.
      const lastCell = row.locator('.pulse-cell').last()
      await expect(lastCell).toHaveClass(/pulse-cell--(pending|data-pending)/)
    }
  })

  test('hover draws a 2px gold ring, keeps layout, shows a bounded non-modal tooltip and cleans up quickly', async ({
    page,
    context,
    userAuth,
    manifest,
  }) => {
    await openUserWithAuth(page, context, userAuth)
    const openai = testGroup(manifest, 'openai')
    const cell = bucketLocator(page, openai, openai.buckets['90m'].healthy)
    await expect(cell).toBeVisible()
    const neighbor = cell.locator('xpath=following-sibling::*[1]')
    const before = { cell: await cell.boundingBox(), neighbor: await neighbor.boundingBox() }

    await cell.hover()
    const tooltip = page.locator('[data-testid="bucket-tooltip"]')
    await expect(tooltip).toBeVisible()

    const style = await cell.evaluate((node) => {
      const s = getComputedStyle(node)
      return { outlineColor: s.outlineColor, outlineWidth: s.outlineWidth }
    })
    expect(style.outlineColor).toBe('rgb(251, 191, 36)')
    expect(style.outlineWidth).toBe('2px')

    const after = { cell: await cell.boundingBox(), neighbor: await neighbor.boundingBox() }
    expect(after.cell).toEqual(before.cell)
    expect(after.neighbor).toEqual(before.neighbor)

    const text = await tooltip.innerText()
    expect(text).toContain(openai.name)
    expect(text).toContain('正常')
    expect(text).toContain('成功率')
    expect(text).toContain('首 Token P50')
    expect(text).toContain('请求数')
    expect(text).toContain('—')
    expect(await page.locator('[role="dialog"]').count()).toBe(0)
    expect(await page.locator('.modal-overlay').count()).toBe(0)

    const tipBox = await tooltip.boundingBox()
    const viewport = page.viewportSize()!
    expect(tipBox).not.toBeNull()
    expect(tipBox!.x).toBeGreaterThanOrEqual(0)
    expect(tipBox!.y).toBeGreaterThanOrEqual(0)
    expect(tipBox!.x + tipBox!.width).toBeLessThanOrEqual(viewport.width + 1)
    expect(tipBox!.y + tipBox!.height).toBeLessThanOrEqual(viewport.height + 1)

    const tabs = page.getByRole('group', { name: '时间范围' }).first()
    const tabsBox = await tabs.boundingBox()
    if (tabsBox) {
      const overlaps = !(
        tipBox!.x + tipBox!.width <= tabsBox.x ||
        tabsBox.x + tabsBox.width <= tipBox!.x ||
        tipBox!.y + tipBox!.height <= tabsBox.y ||
        tabsBox.y + tabsBox.height <= tipBox!.y
      )
      expect(overlaps).toBeFalsy()
    }

    await page.mouse.move(2, 2)
    await expect(tooltip).toBeHidden()

    const cells = rowLocator(page, openai).locator('.pulse-cell')
    const count = await cells.count()
    for (let i = 0; i < Math.min(5, count); i += 1) {
      await cells.nth(i).hover()
    }
    await expect(page.locator('[data-testid="bucket-tooltip"]')).toHaveCount(1)
    await page.mouse.move(2, 2)
    await expect(page.locator('[data-testid="bucket-tooltip"]')).toHaveCount(0)
  })

  test('user privacy: no absolute counts, but traffic and insufficient samples remain visible', async ({
    page,
    context,
    userAuth,
    manifest,
  }) => {
    await openUserWithAuth(page, context, userAuth)
    const openai = testGroup(manifest, 'openai')
    const matrix = await page.evaluate(async (token) => {
      const res = await fetch('/api/v1/channel-monitor-v2/matrix?range=90m', {
        headers: { Authorization: `Bearer ${token}` },
      })
      return (await res.json()).data
    }, userAuth.access_token)
    const row = matrix.items.find((item: any) => item.group_id === openai.id)
    expect(row).toBeTruthy()
    expect(row.metrics.has_traffic).toBe(true)
    expect(row.metrics.request_count).toBe(0)
    expect(row.metrics.success_requests).toBe(0)
    expect(row.metrics.error_requests).toBe(0)

    const insufficientStart = openai.buckets['90m'].insufficient_success
    const insufficientBucket = row.buckets.find(
      (bucket: any) => bucket.bucket_start === insufficientStart,
    )
    expect(insufficientBucket).toBeTruthy()
    expect(insufficientBucket.metrics.has_traffic).toBe(true)
    expect(insufficientBucket.metrics.request_count).toBe(0)
    expect(insufficientBucket.health.insufficient_samples).toBe(true)

    const cell = bucketLocator(page, openai, insufficientStart)
    await expect(cell).toHaveClass(/pulse-cell--insufficient/)
    await cell.hover()
    const tooltip = page.locator('[data-testid="bucket-tooltip"]')
    await expect(tooltip).toBeVisible()
    const text = await tooltip.innerText()
    expect(text).toContain('样本不足')
    expect(text).toContain('当前时间段请求样本不足，状态仅供参考。')
    expect(text).toContain('请求数')
    expect(text).toContain('—')
    expect(text).not.toContain('最低 50')
    expect(text).not.toContain('样本 1')

    const aria = await cell.getAttribute('aria-label')
    expect(aria).toContain('样本不足')
    expect(aria).not.toContain('请求数')
    expect(aria).not.toContain('样本 1')
    expect(await page.getByText('最低 50').count()).toBe(0)
  })

  test('admin sees real request counts and sample sizes, and platform/group filters narrow the cards', async ({
    browser,
    adminAuth,
    manifest,
  }) => {
    const context = await newAuthContext(browser, adminAuth, { width: 1440, height: 900 })
    const page = await context.newPage()
    try {
      await openAdminMonitor(page)
      await selectRange(page, '90m')
      const openai = testGroup(manifest, 'openai')
      await expect(rowLocator(page, openai)).toBeVisible()

      const healthy = bucketLocator(page, openai, openai.buckets['90m'].healthy)
      await healthy.hover()
      const tooltip = page.locator('[data-testid="bucket-tooltip"]')
      await expect(tooltip).toBeVisible()
      const healthyText = await tooltip.innerText()
      expect(healthyText).toContain('请求数')
      expect(healthyText).toContain(String(SEED_COUNTS.healthy))
      expect(healthyText).toContain('正常')
      await page.mouse.move(2, 2)

      const insufficient = bucketLocator(page, openai, openai.buckets['90m'].insufficient_success)
      await insufficient.hover()
      const insufficientText = await tooltip.innerText()
      expect(insufficientText).toContain('样本不足')
      expect(insufficientText).toContain(`样本 ${SEED_COUNTS.insufficient_success} / 最低 50`)
      expect(insufficientText).toContain('请求数')
      await page.mouse.move(2, 2)

      // Platform filter.
      await page.locator('button[aria-label="平台"]').click()
      await page.locator('[role="option"]').filter({ hasText: 'openai' }).first().click()
      await page.keyboard.press('Escape')
      await expect(page.locator('article.platform-card')).toHaveCount(1)
      await expect(rowLocator(page, openai)).toBeVisible()

      // Group filter: only the seeded group remains.
      await page.locator('button[aria-label="分组"]').click()
      await page
        .locator('[role="option"]')
        .filter({ hasText: openai.name })
        .first()
        .click()
      await page.keyboard.press('Escape')
      await expect(page.locator('article.platform-card')).toHaveCount(1)
      await expect(rowLocator(page, openai)).toBeVisible()
      await expect(page.locator('article.platform-card').first()).toContainText(openai.name)
    } finally {
      await context.close()
    }
  })

  test('responsive viewports and light/dark themes keep the timeline full-width without page overflow', async ({
    browser,
    userAuth,
    manifest,
  }) => {
    const openai = testGroup(manifest, 'openai')
    const outDir = screenshotDir()
    for (const viewport of VIEWPORTS) {
      for (const theme of ['light', 'dark'] as const) {
        const context = await newAuthContext(browser, userAuth, {
          width: viewport.width,
          height: viewport.height,
          theme,
        })
        const page = await context.newPage()
        try {
          await openUserMonitor(page)
          const row = rowLocator(page, openai)
          await expect(row).toBeVisible()
          await expect(row.locator('.pulse-cell')).toHaveCount(90)

          const overflow = await page.evaluate(() => ({
            doc: document.documentElement.scrollWidth,
            win: window.innerWidth,
          }))
          expect(overflow.doc).toBeLessThanOrEqual(overflow.win + 1)

          const geometry = await geometryOfTrack(row)
          expect(Math.abs(geometry.lastRight - geometry.trackRight)).toBeLessThanOrEqual(2)
          expect(geometry.scrollWidth).toBeLessThanOrEqual(geometry.clientWidth + 1)

          const isDark = await page.evaluate(() =>
            document.documentElement.classList.contains('dark'),
          )
          expect(isDark).toBe(theme === 'dark')
          const cardBackground = await page
            .locator('article.platform-card')
            .first()
            .evaluate((el) => getComputedStyle(el).backgroundColor)
          if (theme === 'dark') {
            expect(cardBackground).not.toBe('rgb(255, 255, 255)')
          }

          await page.screenshot({
            path: path.join(outDir, `responsive-${viewport.name}-${theme}.png`),
            fullPage: true,
          })
        } finally {
          await context.close()
        }
      }
    }
  })

  test('mobile touch opens the tooltip and closes it by tapping away', async ({
    browser,
    userAuth,
    manifest,
  }) => {
    const openai = testGroup(manifest, 'openai')
    const context = await newAuthContext(browser, userAuth, {
      width: 390,
      height: 844,
      hasTouch: true,
      isMobile: true,
    })
    const page = await context.newPage()
    try {
      await openUserMonitor(page)
      const cell = bucketLocator(page, openai, openai.buckets['90m'].insufficient_success)
      await expect(cell).toBeVisible()
      await cell.tap()
      const tooltip = page.locator('[data-testid="bucket-tooltip"]')
      await expect(tooltip).toBeVisible()
      const text = await tooltip.innerText()
      expect(text).toContain('样本不足')
      expect(text).toContain('当前时间段请求样本不足，状态仅供参考。')
      expect(text).not.toContain('最低 50')

      const tipBox = await tooltip.boundingBox()
      const viewport = page.viewportSize()!
      expect(tipBox).not.toBeNull()
      expect(tipBox!.x).toBeGreaterThanOrEqual(0)
      expect(tipBox!.y).toBeGreaterThanOrEqual(0)
      expect(tipBox!.x + tipBox!.width).toBeLessThanOrEqual(viewport.width + 1)
      expect(tipBox!.y + tipBox!.height).toBeLessThanOrEqual(viewport.height + 1)

      await page.touchscreen.tap(5, 5)
      await expect(tooltip).toBeHidden()
    } finally {
      await context.close()
    }
  })
})

test.describe('Channel Monitor V2 — edge cases (network interception)', () => {
  test('empty data shows the empty state instead of fake cards', async ({
    page,
    context,
    userAuth,
  }) => {
    await seedAuthStorage(context, userAuth)
    await page.route('**/api/v1/channel-monitor-v2/matrix**', async (route) => {
      const response = await route.fetch()
      const body = await response.json()
      body.data.items = []
      await route.fulfill({ response, json: body })
    })
    await page.goto('/monitor')
    await expect(page.getByText('当前筛选窗口没有渠道卡片数据')).toBeVisible()
    await expect(page.locator('.pulse-cell')).toHaveCount(0)
  })

  test('API failure shows an error and refresh recovers', async ({
    page,
    context,
    userAuth,
    manifest,
  }) => {
    await seedAuthStorage(context, userAuth)
    let fail = true
    await page.route('**/api/v1/channel-monitor-v2/matrix**', async (route) => {
      if (fail) {
        await route.fulfill({
          status: 500,
          contentType: 'application/json',
          body: JSON.stringify({ code: 500, message: 'e2e matrix failure' }),
        })
        return
      }
      await route.continue()
    })
    await page.goto('/monitor')
    const alert = page.getByRole('alert')
    await expect(alert).toBeVisible()

    fail = false
    // The error state intentionally replaces the cards (and their refresh
    // button); a browser refresh is the recovery path.
    await page.reload()
    const openai = testGroup(manifest, 'openai')
    await expect(rowLocator(page, openai)).toBeVisible()
    await expect(page.getByRole('alert')).toBeHidden()
  })

  test('API timeout shows an error', async ({ page, context, userAuth }) => {
    await seedAuthStorage(context, userAuth)
    await page.route('**/api/v1/channel-monitor-v2/matrix**', (route) =>
      route.abort('timedout'),
    )
    await page.goto('/monitor')
    await expect(page.getByRole('alert')).toBeVisible()
  })

  test('partial backfill coverage marks unavailable, partial and pending buckets', async ({
    page,
    context,
    userAuth,
    manifest,
  }) => {
    await seedAuthStorage(context, userAuth)
    await page.route('**/api/v1/channel-monitor-v2/matrix**', async (route) => {
      const response = await route.fetch()
      const body = await response.json()
      const now = Date.now()
      body.data.coverage.coverage_start = new Date(now - 10 * 60 * 60 * 1000).toISOString()
      body.data.coverage.data_through = new Date(now).toISOString()
      body.data.coverage.coverage_complete = false
      await route.fulfill({ response, json: body })
    })
    await page.goto('/monitor?range=30d')
    await page.locator('[data-testid="channel-status-cards"]').waitFor()
    const openai = testGroup(manifest, 'openai')
    const row = rowLocator(page, openai)
    await expect(row).toBeVisible()
    await expect(row.locator('.pulse-cell')).toHaveCount(90)
    await expect(page.locator('.pulse-cell--unavailable').first()).toBeVisible()
    await expect(page.locator('.pulse-cell--partial').first()).toBeVisible()
    await expect(page.locator('.pulse-cell--pending').first()).toBeVisible()

    const unavailable = page.locator('.pulse-cell--unavailable').first()
    await unavailable.hover()
    const tooltip = page.locator('[data-testid="bucket-tooltip"]')
    await expect(tooltip).toBeVisible()
    expect(await tooltip.innerText()).toContain('数据不可用')
    expect(await tooltip.innerText()).toContain('历史数据不可用')

    const partial = page.locator('.pulse-cell--partial').first()
    await partial.hover()
    expect(await tooltip.innerText()).toContain('部分覆盖')
    expect(await tooltip.innerText()).toContain('历史数据仅部分覆盖')
  })
})
