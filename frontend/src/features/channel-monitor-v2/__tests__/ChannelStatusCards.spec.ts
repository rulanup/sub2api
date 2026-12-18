const i18nT = (key: string, params?: Record<string, unknown>) => {
  const map: Record<string, string> = {
    'channelMonitorV2.cards.title': '渠道状态',
    'channelMonitorV2.cards.description': '按平台分组的渠道卡片',
    'channelMonitorV2.cards.emptyTitle': '没有渠道卡片',
    'channelMonitorV2.cards.noData': '无数据',
    'channelMonitorV2.cards.availabilityValue': '可用率 {value}',
    'channelMonitorV2.cards.successRateValue': '成功率 {value}',
    'channelMonitorV2.cards.blindTokenValue': '首 Token {value}',
    'channelMonitorV2.cards.close': '关闭',
    'channelMonitorV2.cards.stateHealthy': '正常',
    'channelMonitorV2.cards.stateDegraded': '性能下降',
    'channelMonitorV2.cards.stateCritical': '服务异常',
    'channelMonitorV2.cards.stateNoTraffic': '无请求',
    'channelMonitorV2.cards.stateUnknown': '未知',
    'channelMonitorV2.cards.stateInsufficient': '样本不足',
    'channelMonitorV2.cards.statePending': '等待聚合',
    'channelMonitorV2.cards.statePartial': '部分覆盖',
    'channelMonitorV2.cards.stateUnavailable': '数据不可用',
    'channelMonitorV2.cards.insufficientSamplesHint': '当前时间段请求样本不足，状态仅供参考。',
    'channelMonitorV2.cards.sampleSizeValue': '样本 {count} / 最低 {minimum}',
    'channelMonitorV2.cards.dataPendingHint': '该时段数据等待聚合',
    'channelMonitorV2.cards.dataPartialHint': '该时段历史数据仅部分覆盖',
    'channelMonitorV2.cards.dataUnavailableHint': '该时段历史数据不可用（回填未覆盖或已超出保留期）',
    'channelMonitorV2.cards.descriptionHealthy': '该时段渠道运行正常',
    'channelMonitorV2.cards.descriptionDegraded': '盲 Token 等待时间超过了设定值',
    'channelMonitorV2.cards.descriptionCritical': '网关或上游服务暂时不可用',
    'channelMonitorV2.cards.descriptionNoTraffic': '该时段没有请求流量',
    'channelMonitorV2.cards.descriptionUnknown': '样本不足，暂时无法判定健康状态',
    'channelMonitorV2.cards.detailBlindToken': '首 Token 中位数',
    'channelMonitorV2.cards.detailSuccessRate': '成功率',
    'channelMonitorV2.cards.detailErrorRate': '错误率',
    'channelMonitorV2.cards.detailChannel': '渠道',
    'channelMonitorV2.cards.componentCount': '{count} 个组件',
    'channelMonitorV2.cards.cacheRate24hValue': '近 24 小时平均缓存率 {value}',
    'channelMonitorV2.cards.cacheRate24hUnknown': '近 24 小时平均缓存率 —',
    'channelMonitorV2.empty.description': '调整时间范围或筛选条件',
    'channelMonitorV2.bucket.minutes': '{count} 分钟粒度',
    'channelMonitorV2.bucket.hours': '{count} 小时粒度',
    'channelMonitorV2.bucket.days': '{count} 天粒度',
    'channelMonitorV2.metrics.requests': '请求数',
    'channelMonitorV2.metrics.successRate': '成功率',
    'channelMonitorV2.metrics.errorRate': '错误率',
    'channelMonitorV2.metrics.cacheRate': '缓存率',
    'channelMonitorV2.metrics.ttftP50': '首 Token P50',
    'channelMonitorV2.metrics.ttftP90': '首 Token P90',
    'channelMonitorV2.metrics.durationP50': '请求时长 P50',
  }
  const template = map[key] || key
  return template.replace(/\{(\w+)\}/g, (_, name) => String(params?.[name] ?? ''))
}

vi.mock('vue-i18n', async (importOriginal) => {
  const actual = await importOriginal<typeof import('vue-i18n')>()
  return {
    ...actual,
    useI18n: () => ({
      t: i18nT,
      te: (key: string) => key.startsWith('channelMonitorV2.'),
      locale: { value: 'zh' },
    }),
  }
})
import { mount } from '@vue/test-utils'
import { afterEach, describe, expect, it } from 'vitest'
import ChannelStatusCards from '../ChannelStatusCards.vue'
import {
  bucketDataStatus,
  bucketSampleStatus,
  bucketState,
  bucketTrend,
  channelState,
  formatAvailability,
  formatRateMultiplier,
  metricHasTraffic,
  successRateText,
  weightedAvailability,
} from '../channelStatusCards'
import type { MonitorHealth, MonitorMatrixRow, MonitorMetric } from '@/api/channelMonitorV2'

const thresholds = {
  minimum_sample: 50,
  warning_error_rate: 0.05,
  critical_error_rate: 0.2,
  target_ttft_ms: 3000,
  warning_ttft_ms: 3000,
  critical_ttft_ms: 10000,
  warning_cache_rate: 0,
  critical_cache_rate: 0,
  error_weight: 0.6,
  ttft_weight: 0.2,
  cache_weight: 0.2,
}

const health = (overall: string, score = 90): MonitorHealth => ({
  overall: overall as MonitorHealth['overall'],
  error_rate: overall as MonitorHealth['error_rate'],
  ttft: overall as MonitorHealth['ttft'],
  cache: 'unknown',
  score,
  minimum_sample: 50,
  thresholds,
})

const metrics = (requestCount: number, overrides: Partial<MonitorMetric> = {}): MonitorMetric => ({
  success_requests: requestCount ? Math.round(requestCount * 0.9) : 0,
  error_requests: requestCount ? Math.round(requestCount * 0.1) : 0,
  request_count: requestCount,
  token_count: 0,
  rpm: requestCount ? 1 : 0,
  tpm: requestCount ? 10 : 0,
  error_rate: requestCount ? 0.1 : 0,
  cache_rate: 0.5,
  cache_rate_numerator: 0,
  cache_rate_denominator: 0,
  ttft: { sample_count: requestCount, p50_ms: 420, p90_ms: null, p95_ms: null, avg_ms: 420 },
  duration: { sample_count: requestCount, p50_ms: 900, p90_ms: null, p95_ms: null, avg_ms: 900 },
  ...overrides,
})

const bucket = (start: string, requestCount: number, overall: string) => ({
  bucket_start: start,
  metrics: metrics(requestCount),
  health: health(overall, overall === 'critical' ? 10 : 90),
})

const row = (overrides: Partial<MonitorMatrixRow> = {}): MonitorMatrixRow => ({
  platform: 'openai',
  group_id: 7,
  group_name: 'Codex Pro',
  group_rate_multiplier: 1.5,
  metrics: metrics(100, { availability_rate: 0.92 }),
  health: health('healthy'),
  buckets: [bucket('2026-09-01T10:00:00Z', 60, 'healthy')],
  ...overrides,
})

// The detail dialog is teleported to document.body; drop it between tests so a
// stale dialog from an earlier case cannot be picked up by the next one.
afterEach(() => {
  document.body.innerHTML = ''
})

describe('ChannelStatusCards', () => {
  it('groups channels by platform and shows the rate multiplier badge', () => {
    const wrapper = mount(ChannelStatusCards, {
      props: { rows: [row()], bucketSeconds: 300 },
      attachTo: document.body,
      global: { stubs: { Icon: true } },
    })

    expect(wrapper.text()).toContain('OpenAI')
    expect(wrapper.find('[data-platform="openai"]').exists()).toBe(true)
    expect(wrapper.text()).toContain('Codex Pro')
    expect(wrapper.text()).toContain('×1.5')
  })

  it('formats the multiplier without trailing zeros and hides it when absent', () => {
    const whole = mount(ChannelStatusCards, {
      props: { rows: [row({ group_rate_multiplier: 1 })] },
      attachTo: document.body,
      global: { stubs: { Icon: true } },
    })
    expect(whole.text()).toContain('×1')
    expect(whole.text()).not.toContain('×1.0')

    const none = mount(ChannelStatusCards, {
      props: { rows: [row({ group_rate_multiplier: undefined })] },
      attachTo: document.body,
      global: { stubs: { Icon: true } },
    })
    expect(none.text()).not.toContain('×')
  })

  it('shows no-data instead of a misleading percentage when availability is missing', () => {
    const wrapper = mount(ChannelStatusCards, {
      props: { rows: [row({ metrics: metrics(100) })] },
      attachTo: document.body,
      global: { stubs: { Icon: true } },
    })

    expect(wrapper.text()).toContain('无数据')
    expect(wrapper.text()).not.toContain('92.0%')
  })

  it('renders one pulse cell per bucket and shows a floating tooltip on hover', async () => {
    const wrapper = mount(ChannelStatusCards, {
      props: {
        rows: [
          row({
            buckets: [
              bucket('2026-09-01T10:00:00Z', 60, 'healthy'),
              bucket('2026-09-01T10:05:00Z', 0, 'unknown'),
              bucket('2026-09-01T10:10:00Z', 60, 'critical'),
            ],
          }),
        ],
        bucketSeconds: 300,
      },
      attachTo: document.body,
      global: { stubs: { Icon: true } },
    })

    const cells = wrapper.findAll('.pulse-cell')
    expect(cells).toHaveLength(3)

    await cells[2].trigger('mouseenter')
    const tooltip = wrapper.find('[data-testid="bucket-tooltip"]')
    expect(tooltip.exists()).toBe(true)
    expect(tooltip.text()).toContain('服务异常')
    expect(tooltip.text()).toContain('Codex Pro')
    // No blocking modal dialog: hovering never opens a dialog.
    expect(document.body.querySelector('[role="dialog"]')).toBeNull()
  })

  it('reports the degraded interval as a performance drop in the tooltip', async () => {
    const wrapper = mount(ChannelStatusCards, {
      props: {
        rows: [row({ buckets: [bucket('2026-09-01T10:00:00Z', 60, 'warning')] })],
        bucketSeconds: 300,
      },
      attachTo: document.body,
      global: { stubs: { Icon: true } },
    })

    await wrapper.findAll('.pulse-cell')[0].trigger('mouseenter')
    const tooltip = wrapper.find('[data-testid="bucket-tooltip"]')
    expect(tooltip.exists()).toBe(true)
    expect(tooltip.text()).toContain('性能下降')
    expect(tooltip.text()).toContain('首 Token P50')
    expect(tooltip.text()).toContain('请求数')

    // Leaving the cell hides the tooltip again.
    await wrapper.findAll('.pulse-cell')[0].trigger('mouseleave')
    expect(wrapper.find('[data-testid="bucket-tooltip"]').exists()).toBe(false)
  })

  it('keeps channels of different platforms in separate cards', () => {
    const wrapper = mount(ChannelStatusCards, {
      props: {
        rows: [
          row(),
          row({ platform: 'gemini', group_id: 9, group_name: 'Gemini Ultra', group_rate_multiplier: undefined }),
        ],
      },
      attachTo: document.body,
      global: { stubs: { Icon: true } },
    })

    const cards = wrapper.findAll('article.platform-card')
    expect(cards).toHaveLength(2)
    expect(cards[0].attributes('data-platform')).toBe('openai')
    expect(cards[1].attributes('data-platform')).toBe('gemini')
    expect(cards[0].text()).toContain('OpenAI')
    expect(cards[1].text()).toContain('Gemini')
  })

  it('renders a channel without traffic as unknown and shows no availability', () => {
    const wrapper = mount(ChannelStatusCards, {
      props: {
        rows: [
          row({
            metrics: metrics(0),
            health: health('unknown', 0),
            buckets: [],
          }),
        ],
      },
      attachTo: document.body,
      global: { stubs: { Icon: true } },
    })

    expect(wrapper.text()).toContain('无数据')
    // No buckets and no coverage: the track renders without any bars.
    expect(wrapper.findAll('.pulse-cell')).toHaveLength(0)
  })

  it('pads a sparse channel to the full timeline of the requested window', () => {
    const wrapper = mount(ChannelStatusCards, {
      props: {
        rows: [
          row({
            buckets: [
              {
                bucket_start: '2026-12-18T00:01:00Z',
                metrics: metrics(3),
                health: health('healthy', 3),
              } as never,
            ],
          }),
        ],
        coverage: {
          requested_start: '2026-12-18T00:00:00Z',
          requested_end: '2026-12-18T01:30:00Z',
          bucket_seconds: 60,
        } as never,
        bucketSeconds: 60,
      },
      attachTo: document.body,
      global: { stubs: { Icon: true } },
    })

    // 90 minutes at one-minute buckets -> 90 bars, idle slots stay grey.
    expect(wrapper.findAll('.pulse-cell')).toHaveLength(90)
  })

  it('shows the request-weighted platform availability in the card header', () => {
    const wrapper = mount(ChannelStatusCards, {
      props: {
        rows: [
          row({
            group_id: 1,
            group_name: 'A',
            metrics: metrics(100, { availability_rate: 1 }),
          }),
          row({
            group_id: 2,
            group_name: 'B',
            metrics: metrics(300, { availability_rate: 0.5 }),
          }),
        ],
      },
      attachTo: document.body,
      global: { stubs: { Icon: true } },
    })

    // (1 * 100 + 0.5 * 300) / 400 = 0.625 -> 62.5%
    const header = wrapper.find('[data-testid="platform-availability-openai"]')
    expect(header.exists()).toBe(true)
    expect(header.text()).toContain('62.5%')
  })

  it('shows the average cache rate of the last 24 hours per channel', () => {
    const wrapper = mount(ChannelStatusCards, {
      props: {
        rows: [row()],
        rows24h: [row({ metrics: metrics(100, { cache_rate: 0.9218 }) })],
      },
      attachTo: document.body,
      global: { stubs: { Icon: true } },
    })

    const cache = wrapper.find('[data-testid="cache24h-openai:7:"]')
    expect(cache.exists()).toBe(true)
    expect(cache.text()).toContain('92.2%')
  })

  it('keeps the 24h cache column empty when no 24h rows were supplied', () => {
    const wrapper = mount(ChannelStatusCards, {
      props: { rows: [row()] },
      attachTo: document.body,
      global: { stubs: { Icon: true } },
    })

    const cache = wrapper.find('[data-testid="cache24h-openai:7:"]')
    expect(cache.exists()).toBe(true)
    expect(cache.text()).toContain('—')
  })
})

describe('channelStatusCards helpers', () => {
  it('formats rate multipliers to at most two decimals without trailing zeros', () => {
    expect(formatRateMultiplier(1)).toBe('×1')
    expect(formatRateMultiplier(1.5)).toBe('×1.5')
    expect(formatRateMultiplier(0.7)).toBe('×0.7')
    expect(formatRateMultiplier(1.25)).toBe('×1.25')
    expect(formatRateMultiplier(1.234)).toBe('×1.23')
  })

  it('omits the multiplier badge when the backend did not send one', () => {
    expect(formatRateMultiplier(undefined)).toBeNull()
    expect(formatRateMultiplier(null)).toBeNull()
    expect(formatRateMultiplier(Number.NaN)).toBeNull()
  })

  it('formats availability and keeps idle channels as no data', () => {
    expect(formatAvailability(0.9948)).toBe('99.5%')
    expect(formatAvailability(undefined)).toBeNull()
    expect(formatAvailability(null)).toBeNull()
  })

  it('weights platform availability by request count and excludes missing rates', () => {
    const rows = [
      row({ metrics: metrics(100, { availability_rate: 1 }) }),
      row({ metrics: metrics(300, { availability_rate: 0.5 }) }),
    ]
    expect(weightedAvailability(rows)).toBeCloseTo(0.625, 6)

    // A channel without availability is excluded, not counted as zero.
    const withIdle = [...rows, row({ metrics: metrics(999) })]
    expect(weightedAvailability(withIdle)).toBeCloseTo(0.625, 6)

    // Every channel idle -> no data at all.
    expect(weightedAvailability([row({ metrics: metrics(0) })])).toBeNull()
    expect(weightedAvailability([])).toBeNull()
  })

  it('classifies channel and bucket states from the health band', () => {
    expect(channelState(row({ health: health('healthy') }))).toBe('healthy')
    expect(channelState(row({ health: health('warning') }))).toBe('degraded')
    expect(channelState(row({ health: health('critical') }))).toBe('critical')
    // No traffic -> unknown, never a misleading health band.
    expect(channelState(row({ metrics: metrics(0), health: health('healthy') }))).toBe('unknown')

    expect(bucketState(bucket('2026-09-01T10:00:00Z', 10, 'healthy'))).toBe('healthy')
    expect(bucketState(bucket('2026-09-01T10:00:00Z', 10, 'warning'))).toBe('degraded')
    expect(bucketState(bucket('2026-09-01T10:00:00Z', 10, 'critical'))).toBe('critical')
    expect(bucketState(bucket('2026-09-01T10:00:00Z', 0, 'healthy'))).toBe('no_traffic')
  })

  it('keeps traffic visible when absolute volume is redacted', () => {
    const redacted = metrics(0, {
      has_traffic: true,
      request_count: 0,
      success_requests: 0,
      error_requests: 0,
      rpm: 0,
      tpm: 0,
      error_rate: 0,
    })
    expect(metricHasTraffic(redacted)).toBe(true)
    expect(successRateText(redacted)).toBe('100.0%')
    const redactedBucket = {
      bucket_start: '2026-09-01T10:00:00Z',
      metrics: redacted,
      health: health('unknown', 0),
    }
    expect(bucketState(redactedBucket)).toBe('insufficient')
    expect(bucketTrend(redactedBucket)).toBe('healthy')
    expect(channelState(row({ metrics: redacted, health: health('unknown', 0) }))).toBe('insufficient')
  })

  it('keeps the trend band for sparse traffic buckets while marking them insufficient', () => {
    const sparse = (errorRate: number) => ({
      bucket_start: '2026-09-01T10:00:00Z',
      metrics: metrics(0, { has_traffic: true, request_count: 0, error_rate: errorRate }),
      health: health('unknown', 0),
    })
    expect(bucketState(sparse(0))).toBe('insufficient')
    expect(bucketTrend(sparse(0))).toBe('healthy')
    expect(bucketState(sparse(0.1))).toBe('insufficient')
    expect(bucketTrend(sparse(0.1))).toBe('degraded')
    expect(bucketState(sparse(0.3))).toBe('insufficient')
    expect(bucketTrend(sparse(0.3))).toBe('critical')
  })

  it('pads every supported window to the fixed bar count', () => {
    const cases: Array<[string, string, number, number]> = [
      ['2026-12-18T00:00:00Z', '2026-12-18T01:30:00Z', 60, 90],
      ['2026-12-17T14:45:00Z', '2026-12-18T14:45:00Z', 900, 96],
      ['2026-12-11T16:00:00Z', '2026-12-18T16:00:00Z', 7200, 84],
      ['2026-11-18T16:00:00Z', '2026-12-18T16:00:00Z', 28800, 90],
    ]
    for (const [start, end, bucketSeconds, expected] of cases) {
      const wrapper = mount(ChannelStatusCards, {
        props: {
          rows: [row({ buckets: [] })],
          coverage: {
            requested_start: start,
            requested_end: end,
            bucket_seconds: bucketSeconds,
          } as never,
          bucketSeconds,
        },
        attachTo: document.body,
        global: { stubs: { Icon: true } },
      })
      expect(wrapper.findAll('.pulse-cell')).toHaveLength(expected)
      wrapper.unmount()
    }
  })
})

describe('channelStatusCards small-sample and data completeness', () => {
  const insufficientHealth = (overall = 'unknown'): MonitorHealth => ({
    ...health(overall, 0),
    insufficient_samples: true,
  })

  const coverage = (overrides: Record<string, unknown> = {}) =>
    ({
      requested_start: '2026-12-18T10:00:00Z',
      requested_end: '2026-12-18T11:00:00Z',
      coverage_start: '2026-12-18T09:00:00Z',
      data_through: '2026-12-18T11:00:00Z',
      computed_at: '2026-12-18T11:00:00Z',
      aggregation_lag_seconds: 0,
      coverage_complete: true,
      bucket_seconds: 60,
      ...overrides,
    }) as never

  const bucketWith = (
    start: string,
    requestCount: number,
    overall: string,
    healthOverrides: Partial<MonitorHealth> = {},
    metricOverrides: Record<string, unknown> = {},
  ) => ({
    bucket_start: start,
    metrics: metrics(requestCount, metricOverrides),
    health: { ...health(overall, overall === 'critical' ? 10 : 90), ...healthOverrides },
  })

  it('keeps small samples distinct from formal health', () => {
    const cases: Array<[string, number, number, string]> = [
      ['one success', 1, 0, 'healthy'],
      ['one failure', 1, 1, 'critical'],
      ['two requests one failure', 2, 1, 'critical'],
      ['49 requests', 49, 0, 'healthy'],
    ]
    for (const [name, requests, errors, trend] of cases) {
      const b = bucketWith(
        '2026-12-18T10:00:00Z',
        requests,
        'unknown',
        { insufficient_samples: true },
        { success_requests: requests - errors, error_requests: errors, error_rate: errors / requests },
      )
      expect(bucketSampleStatus(b)).toBe('insufficient')
      expect(bucketState(b)).toBe('insufficient')
      expect(bucketTrend(b)).toBe(trend)
    }

    const sufficient = bucketWith('2026-12-18T10:00:00Z', 50, 'healthy', { insufficient_samples: false })
    expect(bucketSampleStatus(sufficient)).toBe('sufficient')
    expect(bucketState(sufficient)).toBe('healthy')
    expect(bucketTrend(sufficient)).toBe('healthy')

    const critical = bucketWith('2026-12-18T10:00:00Z', 51, 'critical', { insufficient_samples: false })
    expect(bucketState(critical)).toBe('critical')

    const highLatency = bucketWith(
      '2026-12-18T10:00:00Z',
      5,
      'unknown',
      { insufficient_samples: true },
      { error_rate: 0, ttft: { sample_count: 5, p50_ms: 30000, p90_ms: null, p95_ms: null, avg_ms: 30000 } },
    )
    expect(bucketState(highLatency)).toBe('insufficient')
    expect(bucketTrend(highLatency)).toBe('critical')
  })

  it('honours a changed minimum_sample from the backend', () => {
    const b = bucketWith('2026-12-18T10:00:00Z', 49, 'healthy', {
      minimum_sample: 10,
      insufficient_samples: false,
    })
    expect(bucketSampleStatus(b)).toBe('sufficient')
    expect(bucketState(b)).toBe('healthy')
  })

  it('separates data completeness from health', () => {
    const start = '2026-12-18T10:00:00Z'
    expect(bucketDataStatus(start, coverage(), 60)).toBe('complete')
    expect(bucketDataStatus(start, coverage({ data_through: '2026-12-18T10:00:30Z' }), 60)).toBe('pending')
    expect(bucketDataStatus(start, coverage({ coverage_start: '2026-12-18T10:10:00Z' }), 60)).toBe('unavailable')
    expect(bucketDataStatus(start, coverage({ coverage_start: '2026-12-18T10:00:30Z' }), 60)).toBe('partial')
    expect(
      bucketDataStatus(start, coverage({ retention_start: '2026-12-18T10:10:00Z' }), 60),
    ).toBe('unavailable')
    expect(
      bucketDataStatus(start, coverage({ retention_start: '2026-12-18T10:00:30Z' }), 60),
    ).toBe('partial')

    const pendingIdle = bucketWith(start, 0, 'unknown')
    expect(bucketState(pendingIdle, coverage({ data_through: '2026-12-18T10:00:30Z' }), 60)).toBe('pending')
    const unavailableIdle = bucketWith(start, 0, 'unknown')
    expect(bucketState(unavailableIdle, coverage({ coverage_start: '2026-12-18T10:10:00Z' }), 60)).toBe(
      'unavailable',
    )
    const pendingTraffic = bucketWith(start, 10, 'healthy', { insufficient_samples: false })
    expect(bucketState(pendingTraffic, coverage({ data_through: '2026-12-18T10:00:30Z' }), 60)).toBe(
      'healthy',
    )
    expect(
      bucketDataStatus(start, coverage({ data_through: '2026-12-18T10:00:30Z' }), 60),
    ).toBe('pending')
  })

  it('renders low-confidence cells and the insufficient tooltip without leaking sample counts', async () => {
    const userMetrics = metrics(0, {
      has_traffic: true,
      request_count: 0,
      success_requests: 0,
      error_requests: 0,
      error_rate: 1,
      rpm: 0,
      tpm: 0,
    })
    const wrapper = mount(ChannelStatusCards, {
      props: {
        rows: [
          row({
            buckets: [
              {
                bucket_start: '2026-12-18T10:00:00Z',
                metrics: userMetrics,
                health: insufficientHealth('unknown'),
              },
            ],
          }),
        ],
        coverage: coverage(),
        bucketSeconds: 60,
      },
      attachTo: document.body,
      global: { stubs: { Icon: true } },
    })

    const cell = wrapper.findAll('.pulse-cell')[0]
    expect(cell.classes()).toContain('pulse-cell--insufficient')
    expect(cell.classes()).toContain('pulse-cell--trend-critical')
    await cell.trigger('mouseenter')
    const tooltip = wrapper.find('[data-testid="bucket-tooltip"]')
    expect(tooltip.exists()).toBe(true)
    expect(tooltip.text()).toContain('样本不足')
    expect(tooltip.text()).toContain('当前时间段请求样本不足，状态仅供参考。')
    expect(tooltip.text()).not.toContain('最低 50')
    expect(tooltip.text()).toContain('请求数')
    expect(tooltip.text()).toContain('—')
    await wrapper.findAll('.pulse-cell')[0].trigger('mouseleave')
    expect(wrapper.find('[data-testid="bucket-tooltip"]').exists()).toBe(false)
  })

  it('shows the actual sample size and minimum only in the admin view', async () => {
    const adminMetrics = metrics(1, {
      has_traffic: true,
      request_count: 1,
      success_requests: 0,
      error_requests: 1,
      error_rate: 1,
    })
    const wrapper = mount(ChannelStatusCards, {
      props: {
        rows: [
          row({
            buckets: [
              {
                bucket_start: '2026-12-18T10:00:00Z',
                metrics: adminMetrics,
                health: insufficientHealth('unknown'),
              },
            ],
          }),
        ],
        coverage: coverage(),
        bucketSeconds: 60,
        showSampleCount: true,
      },
      attachTo: document.body,
      global: { stubs: { Icon: true } },
    })

    await wrapper.findAll('.pulse-cell')[0].trigger('mouseenter')
    const tooltip = wrapper.find('[data-testid="bucket-tooltip"]')
    expect(tooltip.text()).toContain('样本 1 / 最低 50')
    expect(tooltip.text()).toContain('请求数')
    expect(tooltip.text()).toContain('1')
  })

  it('renders pending and unavailable data states without pretending they are no-traffic', async () => {
    const wrapper = mount(ChannelStatusCards, {
      props: {
        rows: [
          row({
            buckets: [
              bucketWith('2026-12-18T10:00:00Z', 0, 'unknown'),
              bucketWith('2026-12-18T10:01:00Z', 10, 'healthy', { insufficient_samples: false }),
            ],
          }),
        ],
        coverage: coverage({ data_through: '2026-12-18T10:00:30Z' }),
        bucketSeconds: 60,
      },
      attachTo: document.body,
      global: { stubs: { Icon: true } },
    })

    const cells = wrapper.findAll('.pulse-cell')
    expect(cells[0].classes()).toContain('pulse-cell--pending')
    expect(cells[1].classes()).toContain('pulse-cell--data-pending')
    await cells[0].trigger('mouseenter')
    expect(wrapper.find('[data-testid="bucket-tooltip"]').text()).toContain('该时段数据等待聚合')
    await cells[0].trigger('mouseleave')
    await cells[1].trigger('mouseenter')
    expect(wrapper.find('[data-testid="bucket-tooltip"]').text()).toContain('该时段数据等待聚合')
  })

  it('shows the new states in the legend', () => {
    const wrapper = mount(ChannelStatusCards, {
      props: { rows: [row()], bucketSeconds: 60 },
      attachTo: document.body,
      global: { stubs: { Icon: true } },
    })
    expect(wrapper.text()).toContain('样本不足')
    expect(wrapper.text()).toContain('等待聚合')
    expect(wrapper.text()).toContain('部分覆盖')
    expect(wrapper.text()).toContain('数据不可用')
  })
})
