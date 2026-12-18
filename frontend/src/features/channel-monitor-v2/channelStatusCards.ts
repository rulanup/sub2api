/**
 * Pure helpers for the channel status card view.
 *
 * The card view groups matrix rows by platform and renders one row per channel
 * (group). Everything reusable lives here so the component stays declarative
 * and the math can be unit tested without mounting anything.
 */

import type {
  MonitorCoverage,
  MonitorDataStatus,
  MonitorMatrixBucket,
  MonitorMatrixRow,
  MonitorMetric,
} from '@/api/channelMonitorV2'
import {
  formatMonitorMs,
  formatMonitorPercent,
  formatMonitorSuccessRateFromError,
  healthScoreClass,
  type HealthDisplayMode,
} from './monitorFormat'

/**
 * Display state of a channel row or a single time bucket.
 *
 * - healthy: healthy / normal
 * - degraded: performance degraded
 * - critical: service error
 * - no_traffic: the bucket had no request at all
 * - unknown: not enough samples to judge
 */
export type ChannelStatusState =
  | 'healthy'
  | 'degraded'
  | 'critical'
  | 'no_traffic'
  | 'insufficient'
  | 'pending'
  | 'partial'
  | 'unavailable'
  | 'unknown'

/** Formal health band, or null when the bucket has no traffic. */
export type ChannelTrendState = 'healthy' | 'degraded' | 'critical' | null

export type ChannelSampleStatus = 'no_traffic' | 'insufficient' | 'sufficient'

/** A channel (group) inside a platform card. */
export interface ChannelStatusChannel {
  key: string
  row: MonitorMatrixRow
  name: string
  /** Rate multiplier badge text, null when the backend omitted the multiplier. */
  multiplier: string | null
  /** Availability ratio 0-1, null when the channel is idle (no data). */
  availability: number | null
  /** Formatted availability percent, null when there is no data. */
  availabilityText: string | null
  successRateText: string
  ttftText: string
  /** CSS class of the status dot (health palette). */
  dotClass: string
  state: ChannelStatusState
  buckets: MonitorMatrixBucket[]
  /** Cache read share over the last 24 hours; null when there is no data. */
  cacheRate24h: number | null
  cacheRate24hText: string | null
}

/** A platform card holding the channels of one platform. */
export interface ChannelStatusPlatform {
  platform: string
  label: string
  channels: ChannelStatusChannel[]
  /** Request-count weighted availability of the platform, null when unknown. */
  availability: number | null
}

/**
 * Rate multiplier badge text.
 *
 * Keeps at most two decimals and drops trailing zeros: 1 -> "×1",
 * 1.5 -> "×1.5", 0.7 -> "×0.7". Returns null when the backend did not send
 * a multiplier (the field is omitted for groups without one).
 */
export function formatRateMultiplier(value?: number | null): string | null {
  if (value == null || !Number.isFinite(value)) return null
  const rounded = Math.round(value * 100) / 100
  const text = rounded.toFixed(2).replace(/\.?0+$/, '')
  return '×' + text
}

/**
 * Availability text for a single channel.
 * An idle channel has no availability ratio at all and shows "no data".
 */
export function formatAvailability(value?: number | null): string | null {
  if (value == null || !Number.isFinite(value)) return null
  return formatMonitorPercent(value)
}

/**
 * Whether a metric row carries traffic.
 *
 * The API hides absolute volume from ordinary viewers (request_count/rpm/tpm
 * become 0), so has_traffic is the authoritative flag. Older payloads fall
 * back to the volume counters.
 */
export function metricHasTraffic(metrics?: MonitorMetric | null): boolean {
  if (!metrics) return false
  if (typeof metrics.has_traffic === 'boolean') return metrics.has_traffic
  return (
    (metrics.request_count || 0) > 0 ||
    (metrics.rpm || 0) > 0 ||
    (metrics.tpm || 0) > 0
  )
}

/**
 * Success rate text of a channel or bucket.
 * Mirrors the pulse matrix: without traffic there is nothing to show.
 */
export function successRateText(metrics: MonitorMetric): string {
  if (!metrics) return '-'
  if (!metricHasTraffic(metrics)) return '-'
  return formatMonitorSuccessRateFromError(metrics.error_rate)
}

/** Blind token median (first token P50) text; "-" when the backend has no sample. */
export function blindTokenText(metrics: MonitorMetric): string {
  return formatMonitorMs(metrics?.ttft?.p50_ms ?? null)
}

/**
 * Classify a traffic-bearing bucket/row.
 *
 * The backend only scores health once minimum_sample is reached. Sparse
 * buckets still carry a real traffic signal, so fall back to the configured
 * error-rate / TTFT thresholds instead of painting them as idle.
 */
type HealthBand = 'healthy' | 'degraded' | 'critical'

/**
 * Trend band for a traffic-bearing bucket. Formal health wins when the backend
 * scored it; otherwise fall back to error-rate / TTFT thresholds. This is the
 * color of the low-confidence trend, not a formal health verdict.
 */
function classifyTrafficHealth(
  health: MonitorMatrixBucket['health'] | MonitorMatrixRow['health'] | undefined,
  metrics: MonitorMetric,
): HealthBand {
  switch (health?.overall) {
    case 'critical':
      return 'critical'
    case 'warning':
      return 'degraded'
    case 'healthy':
      return 'healthy'
  }
  const thresholds = health?.thresholds
  if (thresholds) {
    const errorRate = metrics.error_rate || 0
    if (errorRate >= thresholds.critical_error_rate) return 'critical'
    if (errorRate >= thresholds.warning_error_rate) return 'degraded'
    const ttftP50 = metrics.ttft?.p50_ms
    if (ttftP50 != null) {
      if (thresholds.critical_ttft_ms > 0 && ttftP50 >= thresholds.critical_ttft_ms) return 'critical'
      if (thresholds.warning_ttft_ms > 0 && ttftP50 >= thresholds.warning_ttft_ms) return 'degraded'
    }
  }
  // Traffic without a scored signal is still healthy, never "no traffic".
  return 'healthy'
}

/** Sample credibility of a bucket, independent from its health band. */
export function bucketSampleStatus(bucket: MonitorMatrixBucket): ChannelSampleStatus {
  if (!bucket?.metrics || !metricHasTraffic(bucket.metrics)) return 'no_traffic'
  if (bucket.health?.insufficient_samples === true) return 'insufficient'
  // Older payloads: has traffic but no scored health means the sample is too small.
  if (bucket.health?.overall === 'unknown') return 'insufficient'
  return 'sufficient'
}

/** Trend color for a bucket; null for idle buckets. */
export function bucketTrend(bucket: MonitorMatrixBucket): ChannelTrendState {
  if (!bucket?.metrics || !metricHasTraffic(bucket.metrics)) return null
  return classifyTrafficHealth(bucket.health, bucket.metrics)
}

function parseTimestamp(value?: string | null): number {
  if (!value) return Number.NaN
  const parsed = new Date(value).getTime()
  return Number.isFinite(parsed) ? parsed : Number.NaN
}

/**
 * Data completeness of one bucket, independent from health and sample size.
 *
 * Order: unavailable (entire bucket before history/retention) > pending
 * (bucket ends after the aggregation watermark) > partial (bucket straddles
 * the history start) > complete.
 */
export function bucketDataStatus(
  bucketStart: string,
  coverage?: MonitorCoverage | null,
  bucketSeconds?: number,
  backendStatus?: MonitorDataStatus | null,
): MonitorDataStatus {
  if (backendStatus) return backendStatus
  if (!coverage || !bucketSeconds || bucketSeconds <= 0) return 'complete'
  const start = parseTimestamp(bucketStart)
  if (!Number.isFinite(start)) return 'complete'
  const end = start + bucketSeconds * 1000
  const dataThrough = parseTimestamp(coverage.data_through)
  const coverageStart = parseTimestamp(coverage.coverage_start)
  const retentionStart = parseTimestamp(coverage.retention_start)
  const availableStart = Math.max(
    Number.isFinite(coverageStart) ? coverageStart : -Infinity,
    Number.isFinite(retentionStart) ? retentionStart : -Infinity,
  )
  if (availableStart > -Infinity && end <= availableStart) return 'unavailable'
  if (!Number.isFinite(dataThrough)) return 'unavailable'
  if (start >= dataThrough || end > dataThrough) return 'pending'
  if (availableStart > -Infinity && start < availableStart) return 'partial'
  return 'complete'
}

/**
 * Primary visual state of one time bucket.
 *
 * Data completeness is kept as a separate dimension (see bucketDataStatus);
 * this state only folds in pending/unavailable when the bucket has no traffic
 * so an empty, not-yet-aggregated slot is never painted as real no-traffic.
 */
export function bucketState(
  bucket: MonitorMatrixBucket,
  coverage?: MonitorCoverage | null,
  bucketSeconds?: number,
): ChannelStatusState {
  if (!bucket || !bucket.metrics) return 'no_traffic'
  const dataStatus = bucketDataStatus(
    bucket.bucket_start,
    coverage,
    bucketSeconds,
    bucket.data_status,
  )
  if (!metricHasTraffic(bucket.metrics)) {
    if (dataStatus === 'unavailable') return 'unavailable'
    if (dataStatus === 'pending') return 'pending'
    if (dataStatus === 'partial') return 'partial'
    return 'no_traffic'
  }
  if (bucketSampleStatus(bucket) === 'insufficient') return 'insufficient'
  return classifyTrafficHealth(bucket.health, bucket.metrics)
}

/** State of a channel row. Idle channels are "unknown" (grey dot). */
export function channelState(row: MonitorMatrixRow): ChannelStatusState {
  if (!row || !row.metrics || !metricHasTraffic(row.metrics)) return 'unknown'
  if (row.health?.insufficient_samples === true || row.health?.overall === 'unknown') {
    return 'insufficient'
  }
  return classifyTrafficHealth(row.health, row.metrics)
}

/**
 * Request-count weighted availability of a set of channels.
 *
 * Channels without an availability ratio are excluded from both the numerator
 * and the denominator instead of being counted as zero. Returns null when no
 * channel in the set reports availability (the whole platform is idle).
 */
export function weightedAvailability(rows: MonitorMatrixRow[]): number | null {
  const defined: number[] = []
  let weight = 0
  let sum = 0
  for (const row of rows || []) {
    const rate = row?.metrics?.availability_rate
    if (rate == null || !Number.isFinite(rate)) continue
    defined.push(rate)
    const requestWeight = Math.max(0, row?.metrics?.request_count || 0)
    weight += requestWeight
    sum += rate * requestWeight
  }
  if (!defined.length) return null
  if (weight <= 0) {
    // Availability exists but no request weight: fall back to an even mean.
    return defined.reduce((acc, rate) => acc + rate, 0) / defined.length
  }
  return sum / weight
}

/** Stable key for one matrix row (platform + group + model). */
export function channelKey(row: MonitorMatrixRow): string {
  return [row?.platform || '', row?.group_id || 0, row?.model || ''].join(':')
}

/** Display name of a channel (group) row. */
export function channelName(row: MonitorMatrixRow, includeModel = false): string {
  const base = row?.group_name || (row?.group_id ? '#' + row.group_id : '') || row?.platform || ''
  if (includeModel && row?.model) return base + ' / ' + row.model
  return base
}

/** Group matrix rows by platform, keeping the incoming order of platforms. */
export function groupRowsByPlatform(
  rows: MonitorMatrixRow[],
): Array<{ platform: string; rows: MonitorMatrixRow[] }> {
  const groups = new Map<string, MonitorMatrixRow[]>()
  for (const row of rows || []) {
    const key = row?.platform || ''
    const bucket = groups.get(key)
    if (bucket) bucket.push(row)
    else groups.set(key, [row])
  }
  return Array.from(groups.entries()).map(([platform, groupRows]) => ({
    platform,
    rows: groupRows,
  }))
}

/**
 * Build the platform cards from matrix rows.
 *
 * `groupBy` decides whether the model dimension is part of the channel name;
 * the card view is meant for platform_group rows, where every row is one
 * channel.
 */
export function buildPlatformCards(
  rows: MonitorMatrixRow[],
  options: {
    healthMode?: HealthDisplayMode
    includeModel?: boolean
    platformLabel?: (platform: string) => string
    /** Cache rate per group id from a separate 24h window, keyed by group id. */
    cacheRate24hByGroup?: Map<number, number>
  } = {},
): ChannelStatusPlatform[] {
  const healthMode = options.healthMode || 'overall'
  const includeModel = options.includeModel ?? false
  const labelOf = options.platformLabel || ((platform: string) => platform)
  const cache24h = options.cacheRate24hByGroup

  return groupRowsByPlatform(rows).map((group) => {
    const channels = group.rows.map((row): ChannelStatusChannel => {
      const availability = row?.metrics?.availability_rate ?? null
      const groupId = row?.group_id
      const rate24h = groupId != null && cache24h ? cache24h.get(groupId) ?? null : null
      return {
        key: channelKey(row),
        row,
        name: channelName(row, includeModel),
        multiplier: formatRateMultiplier(row?.group_rate_multiplier),
        availability,
        availabilityText: formatAvailability(availability),
        successRateText: successRateText(row?.metrics),
        ttftText: blindTokenText(row?.metrics),
        dotClass: healthScoreClass(row.health, healthMode, row?.metrics?.request_count || 0),
        state: channelState(row),
        buckets: row?.buckets || [],
        cacheRate24h: rate24h,
        cacheRate24hText: rate24h == null ? null : formatMonitorPercent(rate24h),
      }
    })
    return {
      platform: group.platform,
      label: labelOf(group.platform),
      channels,
      availability: weightedAvailability(group.rows),
    }
  })
}
