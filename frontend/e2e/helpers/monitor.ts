import { request, type Page } from '@playwright/test'
import type { SeedManifest, SeededGroup } from './manifest'

export const BAR_COUNTS: Record<string, number> = {
  '90m': 90,
  '24h': 96,
  '7d': 84,
  '30d': 90,
}

export const RANGES = ['90m', '24h', '7d', '30d'] as const

export function channelKey(group: SeededGroup): string {
  return `${group.platform}:${group.id}:`
}

export function rowTestId(group: SeededGroup): string {
  return `channel-row-${channelKey(group)}`
}

export function bucketTestId(group: SeededGroup, bucketStart: string): string {
  return `bucket-${channelKey(group)}-${bucketStart}`
}

export async function openUserMonitor(page: Page) {
  await page.goto('/monitor')
  await page.locator('[data-testid="channel-status-cards"]').waitFor()
}

/** Open the user monitor on a specific range and return the matrix payload it rendered. */
export async function openUserMonitorRange(page: Page, range: string): Promise<any> {
  const responsePromise = page.waitForResponse((res) => {
    const url = new URL(res.url())
    return (
      url.pathname === '/api/v1/channel-monitor-v2/matrix' &&
      url.searchParams.get('range') === range &&
      res.status() === 200
    )
  })
  await page.goto(`/monitor?range=${range}`)
  const response = await responsePromise
  const body = (await response.json()) as { data?: any }
  await page.locator('[data-testid="channel-status-cards"]').waitFor()
  if (!body?.data) throw new Error(`Monitor matrix response for ${range} had no data`)
  return body.data
}

async function dismissDriverTour(page: Page) {
  if (await page.locator('.driver-overlay').count()) {
    await page.keyboard.press('Escape')
    await page.waitForTimeout(300)
  }
  if (await page.locator('.driver-overlay').count()) {
    const skip = page.getByRole('button', { name: /跳过|Skip/ })
    if (await skip.count()) await skip.first().click()
  }
}

export async function openAdminMonitor(page: Page) {
  await page.goto('/admin/channels/monitor')
  await page.waitForLoadState('networkidle')
  // The admin page shows a driver.js product tour on first visit. Wait for it
  // to mount, dismiss it, then open the channel-status subtab.
  await page.waitForTimeout(1200)
  await dismissDriverTour(page)
  await page.getByRole('button', { name: '渠道状态', exact: true }).first().click()
  await page.waitForTimeout(500)
  await dismissDriverTour(page)
  await page.locator('[data-testid="channel-status-cards"]').waitFor()
}

export async function selectRange(page: Page, range: string) {
  await page.getByRole('button', { name: range, exact: true }).first().click()
}

export function rowLocator(page: Page, group: SeededGroup) {
  return page.locator(`[data-testid="${rowTestId(group)}"]`)
}

export function bucketLocator(page: Page, group: SeededGroup, bucketStart: string) {
  return page.locator(`[data-testid="${bucketTestId(group, bucketStart)}"]`)
}

export async function fetchMatrix(
  role: 'user' | 'admin',
  token: string,
  range: string,
): Promise<any> {
  const baseURL = process.env.E2E_BASE_URL
  if (!baseURL) throw new Error('E2E_BASE_URL is required')
  const context = await request.newContext({ baseURL })
  try {
    const path =
      role === 'admin'
        ? '/api/v1/admin/channel-monitor-v2/matrix'
        : '/api/v1/channel-monitor-v2/matrix'
    const res = await context.get(path, {
      params: { range },
      headers: { Authorization: `Bearer ${token}` },
    })
    if (!res.ok()) throw new Error(`Matrix API failed: HTTP ${res.status()}`)
    const body = (await res.json()) as { data?: any }
    if (!body?.data) throw new Error('Matrix API returned no data')
    return body.data
  } finally {
    await context.dispose()
  }
}

export function testGroup(manifest: SeedManifest, platform: string): SeededGroup {
  const group = manifest.groups.find((item) => item.platform === platform)
  if (!group) throw new Error(`No seeded E2E group for platform ${platform}`)
  return group
}

/** Formats an API timestamp exactly like the card header (zh locale, Asia/Shanghai). */
export async function formatRangeInBrowser(page: Page, start: string, end: string): Promise<string> {
  return page.evaluate(
    ({ start, end }) => {
      const formatter = new Intl.DateTimeFormat('zh', {
        month: '2-digit',
        day: '2-digit',
        hour: '2-digit',
        minute: '2-digit',
        hour12: false,
      })
      return `${formatter.format(new Date(start))} - ${formatter.format(new Date(end))}`
    },
    { start, end },
  )
}
