import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import TokenActivityHeatmap from '../TokenActivityHeatmap.vue'

const { getTokenActivity } = vi.hoisted(() => ({ getTokenActivity: vi.fn() }))

vi.mock('@/api/usage', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/usage')>()
  return { ...actual, usageAPI: { ...actual.usageAPI, getTokenActivity } }
})

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string, params?: Record<string, unknown>) =>
        params ? `${key}:${JSON.stringify(params)}` : key,
    }),
  }
})

const payload = {
  period: 'year' as const,
  start_date: '2026-01-01',
  end_date: '2026-01-31',
  stats: {
    total_tokens: 123456,
    peak_tokens: 6543,
    current_streak: 3,
    longest_streak: 7,
    active_days: 20,
  },
  days: [
    { date: '2026-01-01', tokens: 100, requests: 2 },
    { date: '2026-01-02', tokens: 6543, requests: 9 },
  ],
}

function mountHeatmap() {
  return mount(TokenActivityHeatmap, { global: { stubs: { LoadingSpinner: true } } })
}

describe('TokenActivityHeatmap', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    getTokenActivity.mockResolvedValue(payload)
  })

  it('requests the yearly window by default', async () => {
    mountHeatmap()
    await flushPromises()

    expect(getTokenActivity).toHaveBeenCalledWith('year')
  })

  it('renders the four summary metrics', async () => {
    const wrapper = mountHeatmap()
    await flushPromises()

    const text = wrapper.text()
    expect(text).toContain('dashboard.tokenActivity.stats.totalTokens')
    expect(text).toContain('dashboard.tokenActivity.stats.peakTokens')
    expect(text).toContain('dashboard.tokenActivity.stats.currentStreak')
    expect(text).toContain('dashboard.tokenActivity.stats.longestStreak')
    // formatNumber abbreviates large counts (123456 -> 123.5K).
    expect(text).toContain('123.5K')
    expect(text).toContain('6,543')
  })

  it('reloads with the selected period when the switch changes', async () => {
    const wrapper = mountHeatmap()
    await flushPromises()

    const weekButton = wrapper
      .findAll('button')
      .find((b) => b.text().includes('periods.week'))
    expect(weekButton).toBeTruthy()
    await weekButton!.trigger('click')
    await flushPromises()

    expect(getTokenActivity).toHaveBeenCalledWith('week')
  })

  it('renders one calendar cell per day of the window', async () => {
    const wrapper = mountHeatmap()
    await flushPromises()

    // January 2026 spans five Monday-first weeks; the grid always has full weeks.
    const cells = wrapper.findAll('.rounded-sm')
    expect(cells.length).toBeGreaterThan(28)
  })

  it('colours a busy day stronger than an idle one', async () => {
    const wrapper = mountHeatmap()
    await flushPromises()

    const classes = wrapper.findAll('.rounded-sm').map((c) => c.classes().join(' '))
    expect(classes.some((c) => c.includes('token-activity-level-4'))).toBe(true)
    expect(classes.some((c) => c.includes('token-activity-level-0'))).toBe(true)
  })

  it('shows an error message when the request fails', async () => {
    getTokenActivity.mockRejectedValue(new Error('boom'))
    const wrapper = mountHeatmap()
    await flushPromises()

    expect(wrapper.find('[role="alert"]').exists()).toBe(true)
    expect(wrapper.text()).toContain('dashboard.tokenActivity.loadFailed')
  })
})
