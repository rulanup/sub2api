/**
 * Pure helpers for the channel status card view.
 *
 * The card view groups matrix rows by platform and renders one row per channel
 * (group). Everything reusable lives here so the component stays declarative
 * and the math can be unit tested without mounting anything.
 */

import type {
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
export type ChannelStatusState = 'healthy' | 'degraded' | 'critical' | 'no_traffic' | 'unknown'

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
function classifyTrafficHealth(
  health: MonitorMatrixBucket['health'] | MonitorMatrixRow['health'] | undefined,
  metrics: MonitorMetric,
): ChannelStatusState {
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

/**
 * State of one time bucket.
 *
 * A bucket without traffic is "no traffic" even when the backend still
 * reports a coarse health band.
 */
export function bucketState(bucket: MonitorMatrixBucket): ChannelStatusState {
  if (!bucket || !bucket.metrics || !metricHasTraffic(bucket.metrics)) return 'no_traffic'
  return classifyTrafficHealth(bucket.health, bucket.metrics)
}

/** State of a channel row. Idle channels are "unknown" (grey dot). */
export function channelState(row: MonitorMatrixRow): ChannelStatusState {
  if (!row || !row.metrics || !metricHasTraffic(row.metrics)) return 'unknown'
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
