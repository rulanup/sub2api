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
  granularity: 'day' as const,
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

    expect(getTokenActivity).toHaveBeenCalledWith('year', false)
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

    expect(getTokenActivity).toHaveBeenCalledWith('week', false)
  })

  it('pads the grid to a full rectangle of seven rows', async () => {
    const wrapper = mountHeatmap()
    await flushPromises()

    // Two buckets -> one column of seven cells, the tail padded with blanks.
    const cells = wrapper.findAll('.heatmap-cell')
    expect(cells.length).toBe(7)
    expect(cells.filter((c) => c.classes().includes('token-activity-empty')).length).toBe(5)
  })

  it('colours a busy day stronger than an idle one', async () => {
    const wrapper = mountHeatmap()
    await flushPromises()

    const classes = wrapper.findAll('.heatmap-cell').map((c) => c.classes().join(' '))
    expect(classes.some((c) => c.includes('token-activity-level-4'))).toBe(true)
    // Padded cells keep the rectangle and stay transparent.
    expect(classes.some((c) => c.includes('token-activity-empty'))).toBe(true)
  })

  it('shows an empty state when the account has no activity yet', async () => {
    getTokenActivity.mockResolvedValue({
      ...payload,
      days: [],
      stats: { total_tokens: 0, peak_tokens: 0, current_streak: 0, longest_streak: 0, active_days: 0 },
    })
    const wrapper = mountHeatmap()
    await flushPromises()

    expect(wrapper.find('[data-testid="token-activity-empty"]').exists()).toBe(true)
    expect(wrapper.findAll('.heatmap-cell')).toHaveLength(0)
  })

  it('requests the admin endpoint when the admin prop is set', async () => {
    mount(TokenActivityHeatmap, {
      props: { admin: true },
      global: { stubs: { LoadingSpinner: true } },
    })
    await flushPromises()

    expect(getTokenActivity).toHaveBeenCalledWith('year', true)
  })

  it('shows an error message when the request fails', async () => {
    getTokenActivity.mockRejectedValue(new Error('boom'))
    const wrapper = mountHeatmap()
    await flushPromises()

    expect(wrapper.find('[role="alert"]').exists()).toBe(true)
    expect(wrapper.text()).toContain('dashboard.tokenActivity.loadFailed')
  })
})
