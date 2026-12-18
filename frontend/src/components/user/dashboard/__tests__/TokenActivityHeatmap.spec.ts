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

const bucket = (index: number, tokens: number) => ({
  index,
  start_time: '2026-12-18T00:00:00+08:00',
  end_time: '2026-12-18T00:05:00+08:00',
  requests: 2,
  input_tokens: 10,
  output_tokens: 5,
  cache_read_tokens: 1,
  cache_write_tokens: 0,
  total_tokens: tokens,
  cost: 0.001,
})

const payload = {
  start_time: '2026-12-18T00:00:00+08:00',
  end_time: '2026-12-19T00:00:00+08:00',
  granularity: 'auto',
  bucket_seconds: 300,
  slots: 288,
  timezone: 'Asia/Shanghai',
  stats: { total_tokens: 123456, peak_tokens: 6543, current_streak: 3, longest_streak: 7, active_days: 20 },
  buckets: [bucket(0, 100), bucket(1, 6543)],
}

function mountHeatmap(props: Record<string, unknown> = {}) {
  return mount(TokenActivityHeatmap, { props, global: { stubs: { LoadingSpinner: true } } })
}

describe('TokenActivityHeatmap', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    getTokenActivity.mockResolvedValue(payload)
  })

  it('requests the current window with the selected granularity', async () => {
    mountHeatmap()
    await flushPromises()

    expect(getTokenActivity).toHaveBeenCalled()
    const call = getTokenActivity.mock.calls[0]
    expect(call[0]).toMatchObject({ granularity: 'auto' })
    expect(typeof call[0].start_time).toBe('string')
    expect(call[1]).toBe(false)
  })

  it('renders the four summary metrics', async () => {
    const wrapper = mountHeatmap()
    await flushPromises()

    const text = wrapper.text()
    expect(text).toContain('dashboard.tokenActivity.stats.totalTokens')
    expect(text).toContain('dashboard.tokenActivity.stats.peakTokens')
    expect(text).toContain('123.5K')
    expect(text).toContain('6,543')
  })

  it('renders one cell per slot of a single-day window', async () => {
    const wrapper = mountHeatmap()
    await flushPromises()

    // 288 five-minute slots -> 24 columns x 12 rows.
    expect(wrapper.findAll('.heatmap-cell')).toHaveLength(288)
  })

  it('shows a floating tooltip on hover and hides it on leave', async () => {
    const wrapper = mountHeatmap()
    await flushPromises()

    const cells = wrapper.findAll('.heatmap-cell')
    await cells[0].trigger('mouseenter')
    const tip = wrapper.find('[data-testid="bucket-tooltip"]')
    expect(tip.exists()).toBe(true)
    expect(tip.text()).toContain('dashboard.tokenActivity.metrics.tokens')

    await cells[0].trigger('mouseleave')
    expect(wrapper.find('[data-testid="bucket-tooltip"]').exists()).toBe(false)
  })

  it('requests the admin endpoint when the admin prop is set', async () => {
    mountHeatmap({ admin: true })
    await flushPromises()

    expect(getTokenActivity.mock.calls[0][1]).toBe(true)
  })

  it('shows an empty state when the response has no slots', async () => {
    getTokenActivity.mockResolvedValue({ ...payload, slots: 0, buckets: [] })
    const wrapper = mountHeatmap()
    await flushPromises()

    expect(wrapper.find('[data-testid="token-activity-empty"]').exists()).toBe(true)
  })

  it('shows an error message when the request fails', async () => {
    getTokenActivity.mockRejectedValue(new Error('boom'))
    const wrapper = mountHeatmap()
    await flushPromises()

    expect(wrapper.find('[role="alert"]').exists()).toBe(true)
  })
})
