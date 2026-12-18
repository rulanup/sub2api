<template>
  <section
    class="card flex min-h-[360px] flex-col overflow-visible p-6 dark:!bg-dark-800"
    data-testid="channel-status-cards"
  >
    <header class="mb-4 flex flex-wrap items-center justify-between gap-3">
      <div class="flex min-w-0 flex-wrap items-center gap-3">
        <h2 class="text-sm font-bold text-gray-900 dark:text-white">
          {{ t('channelMonitorV2.cards.title') }}
        </h2>
        <span
          v-if="rangeText"
          class="text-xs tabular-nums text-gray-500 dark:text-gray-400"
          data-testid="cards-range"
        >
          {{ rangeText }}
        </span>
        <slot name="header-extra" />
      </div>
      <div class="flex flex-wrap items-center gap-x-3 gap-y-1.5 text-xs text-gray-500 dark:text-gray-400">
        <span class="inline-flex items-center gap-1.5">
          <i class="status-icon status-icon--healthy" aria-hidden="true"></i>
          {{ t('channelMonitorV2.cards.stateHealthy') }}
        </span>
        <span class="inline-flex items-center gap-1.5">
          <i class="status-icon status-icon--degraded" aria-hidden="true"></i>
          {{ t('channelMonitorV2.cards.stateDegraded') }}
        </span>
        <span class="inline-flex items-center gap-1.5">
          <i class="status-icon status-icon--critical" aria-hidden="true"></i>
          {{ t('channelMonitorV2.cards.stateCritical') }}
        </span>
        <span class="inline-flex items-center gap-1.5">
          <i class="status-icon status-icon--no_traffic" aria-hidden="true"></i>
          {{ t('channelMonitorV2.cards.stateNoTraffic') }}
        </span>
        <span class="inline-flex items-center gap-1.5">
          <i class="legend-bar legend-bar--insufficient" aria-hidden="true"></i>
          {{ t('channelMonitorV2.cards.stateInsufficient') }}
        </span>
        <span class="inline-flex items-center gap-1.5">
          <i class="legend-bar legend-bar--pending" aria-hidden="true"></i>
          {{ t('channelMonitorV2.cards.statePending') }}
        </span>
        <span class="inline-flex items-center gap-1.5">
          <i class="legend-bar legend-bar--partial" aria-hidden="true"></i>
          {{ t('channelMonitorV2.cards.statePartial') }}
        </span>
        <span class="inline-flex items-center gap-1.5">
          <i class="legend-bar legend-bar--unavailable" aria-hidden="true"></i>
          {{ t('channelMonitorV2.cards.stateUnavailable') }}
        </span>
      </div>
    </header>

    <div class="card-body min-h-0 flex-1 !p-0">
      <div v-if="cards.length" class="platform-grid">
        <article
          v-for="card in displayCards"
          :key="card.platform"
          class="platform-card rounded-lg border border-gray-200 bg-white p-4 dark:border-dark-700 dark:bg-dark-800"
          :data-testid="'platform-card-' + card.platform"
          :data-platform="card.platform"
        >
          <header class="mb-3 flex items-center justify-between gap-3">
            <button
              type="button"
              class="flex min-w-0 items-center gap-1.5 text-left"
              :aria-expanded="!collapsed.has(card.platform)"
              @click="togglePlatform(card.platform)"
            >
              <span class="truncate text-sm font-semibold text-gray-900 dark:text-white">{{ card.label }}</span>
              <span class="shrink-0 text-xs font-normal text-gray-400 dark:text-gray-500">
                {{ t('channelMonitorV2.cards.componentCount', { count: card.channels.length }) }}
              </span>
              <svg
                class="h-3.5 w-3.5 shrink-0 text-gray-400 transition-transform"
                :class="collapsed.has(card.platform) ? '-rotate-90' : ''"
                viewBox="0 0 12 12"
                fill="none"
                stroke="currentColor"
                stroke-width="1.6"
                stroke-linecap="round"
                stroke-linejoin="round"
                aria-hidden="true"
              >
                <path d="M3 4.5L6 7.5L9 4.5" />
              </svg>
            </button>
            <span
              class="shrink-0 text-xs font-medium tabular-nums text-gray-600 dark:text-gray-300"
              :data-testid="'platform-availability-' + card.platform"
            >
              {{ platformAvailabilityText(card) }}
            </span>
          </header>

          <ul v-if="!collapsed.has(card.platform)" class="space-y-3">
            <li
              v-for="channel in card.channels"
              :key="channel.key"
              class="channel-row"
              :data-testid="'channel-row-' + channel.key"
            >
              <div class="flex flex-wrap items-center gap-x-2 gap-y-1">
                <i
                  :class="['status-icon', 'status-icon--' + channel.state]"
                  :data-testid="'state-' + channel.key"
                  aria-hidden="true"
                ></i>
                <strong class="truncate text-xs font-semibold text-gray-800 dark:text-gray-100">
                  {{ channel.name }}
                </strong>
                <span
                  v-if="channel.multiplier"
                  class="shrink-0 text-xs font-medium text-gray-500 dark:text-gray-400"
                  :data-testid="'multiplier-' + channel.key"
                >
                  {{ channel.multiplier }}
                </span>
                <span class="ml-auto flex shrink-0 items-center gap-3 text-xs tabular-nums text-gray-600 dark:text-gray-300">
                  <span :data-testid="'availability-' + channel.key">
                    {{ availabilityLabel(channel) }}
                  </span>
                  <span :data-testid="'cache24h-' + channel.key">
                    {{ cacheRateLabel(channel) }}
                  </span>
                </span>
              </div>

              <div
                class="pulse-track mt-1.5 grid"
                :style="pulseStyle(channel.buckets.length)"
              >
                <button
                  v-for="bucket in channel.buckets"
                  :key="bucket.bucket_start"
                  type="button"
                  class="pulse-cell relative rounded-sm border-0 p-0"
                  :class="bucketClasses(bucket)"
                  :aria-label="bucketLabelText(channel, bucket)"
                  :data-testid="'bucket-' + channel.key + '-' + bucket.bucket_start"
                  @mouseenter="showTooltip($event, channel, bucket)"
                  @mousemove="moveTooltip($event)"
                  @focus="showTooltip($event, channel, bucket)"
                  @mouseleave="hideTooltip"
                  @blur="hideTooltip"
                ></button>
              </div>
            </li>
          </ul>
          <div
            v-if="!collapsed.has(card.platform) && axisTicks.length"
            class="pulse-axis mt-1.5 grid text-xs tabular-nums text-gray-400 dark:text-gray-500"
            aria-hidden="true"
          >
            <span
              v-for="(tick, index) in axisTicks"
              :key="index"
              :class="index === 0 ? 'text-left' : index === axisTicks.length - 1 ? 'text-right' : 'text-center'"
            >
              {{ tick }}
            </span>
          </div>
        </article>
      </div>

      <div v-else class="flex min-h-[200px] items-center justify-center py-8">
        <EmptyState
          :title="t('channelMonitorV2.cards.emptyTitle')"
          :description="t('channelMonitorV2.empty.description')"
        />
      </div>
    </div>

    <div
      v-if="tooltip"
      class="channel-tooltip"
      role="tooltip"
      :style="tooltipStyle"
      data-testid="bucket-tooltip"
    >
      <div class="flex items-center justify-between gap-3">
        <p class="truncate text-xs font-semibold text-gray-900 dark:text-white">
          {{ tooltip.channelName }}
        </p>
        <span class="inline-flex shrink-0 items-center gap-1.5 text-xs font-medium text-gray-700 dark:text-gray-200">
          <i :class="['status-icon', 'status-icon--' + tooltip.state]" aria-hidden="true"></i>
          {{ stateLabel(tooltip.state) }}
        </span>
      </div>
      <p class="mt-0.5 tabular-nums text-xs text-gray-500 dark:text-gray-400">{{ tooltip.range }}</p>
      <p
        v-if="tooltip.hasTraffic && tooltip.dataNote"
        class="mt-1 text-xs text-sky-600 dark:text-sky-400"
        data-testid="tooltip-data-note"
      >
        {{ tooltip.dataNote }}
      </p>
      <p
        v-if="tooltip.hasTraffic && tooltip.insufficientNote"
        class="mt-1 text-xs text-amber-600 dark:text-amber-400"
        data-testid="tooltip-insufficient-note"
      >
        {{ tooltip.insufficientNote }}
      </p>
      <p
        v-if="tooltip.hasTraffic && tooltip.sampleText"
        class="mt-1 text-xs text-gray-500 dark:text-gray-400"
        data-testid="tooltip-sample"
      >
        {{ tooltip.sampleText }}
      </p>
      <div
        v-if="tooltip.hasTraffic"
        class="mt-2 grid grid-cols-2 gap-x-4 gap-y-1 border-t border-gray-100 pt-2 text-xs dark:border-dark-700"
      >
        <div class="flex items-center justify-between gap-2">
          <span class="text-gray-500 dark:text-gray-400">{{ t('channelMonitorV2.metrics.requests') }}</span>
          <span class="tabular-nums text-gray-700 dark:text-gray-200">{{ tooltip.requestsText }}</span>
        </div>
        <div class="flex items-center justify-between gap-2">
          <span class="text-gray-500 dark:text-gray-400">{{ t('channelMonitorV2.metrics.successRate') }}</span>
          <span class="tabular-nums text-gray-700 dark:text-gray-200">{{ tooltip.successText }}</span>
        </div>
        <div class="flex items-center justify-between gap-2">
          <span class="text-gray-500 dark:text-gray-400">{{ t('channelMonitorV2.metrics.errorRate') }}</span>
          <span class="tabular-nums text-gray-700 dark:text-gray-200">{{ tooltip.errorText }}</span>
        </div>
        <div class="flex items-center justify-between gap-2">
          <span class="text-gray-500 dark:text-gray-400">{{ t('channelMonitorV2.metrics.cacheRate') }}</span>
          <span class="tabular-nums text-gray-700 dark:text-gray-200">{{ tooltip.cacheText }}</span>
        </div>
        <div class="flex items-center justify-between gap-2">
          <span class="text-gray-500 dark:text-gray-400">{{ t('channelMonitorV2.metrics.ttftP50') }}</span>
          <span class="tabular-nums text-gray-700 dark:text-gray-200">{{ tooltip.ttftP50Text }}</span>
        </div>
        <div class="flex items-center justify-between gap-2">
          <span class="text-gray-500 dark:text-gray-400">{{ t('channelMonitorV2.metrics.ttftP90') }}</span>
          <span class="tabular-nums text-gray-700 dark:text-gray-200">{{ tooltip.ttftP90Text }}</span>
        </div>
        <div class="flex items-center justify-between gap-2">
          <span class="text-gray-500 dark:text-gray-400">{{ t('channelMonitorV2.metrics.durationP50') }}</span>
          <span class="tabular-nums text-gray-700 dark:text-gray-200">{{ tooltip.durationP50Text }}</span>
        </div>
      </div>
      <p
        v-else
        class="mt-2 border-t border-gray-100 pt-2 text-xs text-gray-500 dark:border-dark-700 dark:text-gray-400"
      >
        {{ tooltip.emptyText }}
      </p>
    </div>
  </section>
</template>
<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type {
  MonitorCoverage,
  MonitorDataStatus,
  MonitorMatrixBucket,
  MonitorMatrixGroupBy,
  MonitorMatrixRow,
} from '@/api/channelMonitorV2'
import EmptyState from '@/components/common/EmptyState.vue'
import {
  blindTokenText,
  bucketDataStatus,
  bucketSampleStatus,
  bucketState,
  bucketTrend,
  buildPlatformCards,
  metricHasTraffic,
  successRateText,
  type ChannelStatusChannel,
  type ChannelStatusState,
} from '@/features/channel-monitor-v2/channelStatusCards'
import {
  formatMonitorMs,
  formatMonitorPercent,
  type HealthDisplayMode,
} from '@/features/channel-monitor-v2/monitorFormat'
import { platformLabel } from '@/utils/platformColors'
import '@/styles/channel-monitor-v2-health.css'

const { t, locale } = useI18n()

const props = withDefaults(
  defineProps<{
    /** Matrix rows from getMatrix(); one row per channel for group_by=platform_group. */
    rows: MonitorMatrixRow[]
    /** Rows of a separate 24h window, used for the "last 24h cache rate" column. */
    rows24h?: MonitorMatrixRow[]
    /** Coverage of the current window, shown as the range caption. */
    coverage?: MonitorCoverage | null
    /** Bucket granularity in seconds; drives the interval range of the tooltip. */
    bucketSeconds?: number
    /** Health dimension used to colour the status dots. */
    healthMode?: HealthDisplayMode
    /** The dimension the rows were fetched with. */
    groupBy?: MonitorMatrixGroupBy
    /** Admin-only: show the actual sample size next to the minimum threshold. */
    showSampleCount?: boolean
  }>(),
  {
    rows24h: () => [],
    coverage: null,
    bucketSeconds: 0,
    healthMode: 'overall',
    groupBy: 'platform_group',
    showSampleCount: false,
  },
)

/** Cache rate per group id from the 24h window. */
const cacheRate24hByGroup = computed(() => {
  const map = new Map<number, number>()
  for (const row of props.rows24h || []) {
    const groupId = row?.group_id
    if (groupId == null) continue
    const rate = row?.metrics?.cache_rate
    if (rate == null || !Number.isFinite(rate)) continue
    map.set(groupId, rate)
  }
  return map
})

const cards = computed(() =>
  buildPlatformCards(props.rows || [], {
    healthMode: props.healthMode,
    includeModel:
      props.groupBy === 'platform_model' || props.groupBy === 'platform_group_model',
    platformLabel,
    cacheRate24hByGroup: cacheRate24hByGroup.value,
  }),
)

/**
 * Cards with the full timeline materialised. The API only returns buckets
 * that carry traffic, so idle slots are padded here once per channel instead
 * of rebuilding the array twice in the template.
 */
const displayCards = computed(() =>
  cards.value.map((card) => ({
    ...card,
    channels: card.channels.map((channel) => ({
      ...channel,
      buckets: filledBuckets(channel),
    })),
  })),
)

const axisTicks = computed(() => {
  const cov = props.coverage
  if (!cov) return []
  const start = new Date(cov.requested_start).getTime()
  const end = cov.requested_end ? new Date(cov.requested_end).getTime() : 0
  if (!Number.isFinite(start) || !Number.isFinite(end) || end <= start) return []
  const span = end - start
  const count = 4
  const ticks: string[] = []
  for (let i = 0; i < count; i += 1) {
    ticks.push(formatAxisTick(start + (span * i) / (count - 1), span))
  }
  return ticks
})

function formatAxisTick(timestamp: number, spanMs: number): string {
  const options: Intl.DateTimeFormatOptions =
    spanMs > 36 * 3600 * 1000
      ? { month: '2-digit', day: '2-digit' }
      : { hour: '2-digit', minute: '2-digit', hour12: false }
  return new Intl.DateTimeFormat(locale.value || undefined, options).format(
    new Date(timestamp),
  )
}

/** Platforms the user collapsed. */
const collapsed = ref<Set<string>>(new Set())

function togglePlatform(platform: string) {
  const next = new Set(collapsed.value)
  if (next.has(platform)) next.delete(platform)
  else next.add(platform)
  collapsed.value = next
}

const rangeText = computed(() => {
  const coverage = props.coverage
  if (!coverage) return ''
  const start = new Date(coverage.requested_start)
  const end = coverage.requested_end ? new Date(coverage.requested_end) : new Date(coverage.data_through)
  if (Number.isNaN(start.getTime()) || Number.isNaN(end.getTime())) return ''
  const fmt = (d: Date) => {
    const formatter = new Intl.DateTimeFormat(locale.value || undefined, {
      month: '2-digit',
      day: '2-digit',
      hour: '2-digit',
      minute: '2-digit',
      hour12: false,
    })
    return formatter.format(d).replace(/\//g, '/')
  }
  return `${fmt(start)} - ${fmt(end)}`
})

/** Equal-width bucket strip: every bar stretches so the strip fills the card. */
function pulseStyle(count: number) {
  return {
    gridTemplateColumns: `repeat(${Math.max(1, count)}, minmax(0, 1fr))`,
  }
}

// The backend only returns buckets that carry traffic. Rebuild the full
// timeline from the requested window so the grid always has a fixed number of
// bars (90 / 96 / 84 / 90) and idle slots render as grey instead of collapsing.
function filledBuckets(channel: ChannelStatusChannel): MonitorMatrixBucket[] {
  const cov = props.coverage
  const bs = props.bucketSeconds
  if (!cov || !bs) return channel.buckets
  const start = new Date(cov.requested_start).getTime()
  const end = cov.requested_end ? new Date(cov.requested_end).getTime() : 0
  if (!Number.isFinite(start) || !Number.isFinite(end) || end <= start) return channel.buckets
  const total = Math.max(1, Math.round((end - start) / (bs * 1000)))
  const out: MonitorMatrixBucket[] = new Array(total)
  for (const bucket of channel.buckets) {
    const index = Math.floor((new Date(bucket.bucket_start).getTime() - start) / (bs * 1000))
    if (index >= 0 && index < total) out[index] = bucket
  }
  for (let i = 0; i < total; i += 1) {
    if (!out[i]) {
      out[i] = {
        // Match the API's whole-second RFC3339 bucket_start so keys and
        // data-testids are stable for padded (no-traffic) buckets too.
        bucket_start: new Date(start + i * bs * 1000).toISOString().replace(/\.\d{3}Z$/, 'Z'),
        metrics: { request_count: 0, has_traffic: false },
      } as MonitorMatrixBucket
    }
  }
  return out
}

function bucketDataStatusFor(bucket: MonitorMatrixBucket): MonitorDataStatus {
  return bucketDataStatus(
    bucket.bucket_start,
    props.coverage,
    props.bucketSeconds,
    bucket.data_status,
  )
}

function dataStatusNote(status: MonitorDataStatus): string {
  switch (status) {
    case 'pending':
      return t('channelMonitorV2.cards.dataPendingHint')
    case 'partial':
      return t('channelMonitorV2.cards.dataPartialHint')
    case 'unavailable':
      return t('channelMonitorV2.cards.dataUnavailableHint')
    default:
      return ''
  }
}

function dataStatusEmptyText(status: MonitorDataStatus): string {
  switch (status) {
    case 'pending':
      return t('channelMonitorV2.cards.dataPendingHint')
    case 'partial':
      return t('channelMonitorV2.cards.dataPartialHint')
    case 'unavailable':
      return t('channelMonitorV2.cards.dataUnavailableHint')
    default:
      return t('channelMonitorV2.cards.descriptionNoTraffic')
  }
}

function bucketClasses(bucket: MonitorMatrixBucket): string[] {
  const state = bucketState(bucket, props.coverage, props.bucketSeconds)
  const classes = ['pulse-cell--' + state]
  const dataStatus = bucketDataStatusFor(bucket)
  if (metricHasTraffic(bucket.metrics)) {
    if (dataStatus === 'pending') classes.push('pulse-cell--data-pending')
    if (dataStatus === 'partial') classes.push('pulse-cell--data-partial')
    if (state === 'insufficient') {
      const trend = bucketTrend(bucket)
      if (trend) classes.push('pulse-cell--trend-' + trend)
    }
  }
  return classes
}

function bucketLabelText(channel: ChannelStatusChannel, bucket: MonitorMatrixBucket): string {
  const parts = [
    channel.name,
    formatBucketRange(bucket.bucket_start),
    stateLabel(bucketState(bucket, props.coverage, props.bucketSeconds)),
    t('channelMonitorV2.cards.successRateValue', { value: successRateText(bucket.metrics) }),
    t('channelMonitorV2.cards.blindTokenValue', { value: blindTokenText(bucket.metrics) }),
  ]
  const note = dataStatusNote(bucketDataStatusFor(bucket))
  if (note) parts.push(note)
  return parts.join(' - ')
}

function formatBucketRange(value: string): string {
  const start = new Date(value)
  const formatter = new Intl.DateTimeFormat(locale.value || undefined, {
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  })
  const startText = formatter.format(start)
  if (!props.bucketSeconds) return startText
  const end = new Date(start.getTime() + props.bucketSeconds * 1000)
  return `${startText} - ${formatter.format(end)}`
}

function availabilityLabel(channel: ChannelStatusChannel): string {
  return channel.availabilityText == null
    ? t('channelMonitorV2.cards.noData')
    : t('channelMonitorV2.cards.availabilityValue', { value: channel.availabilityText })
}

function cacheRateLabel(channel: ChannelStatusChannel): string {
  return channel.cacheRate24hText == null
    ? t('channelMonitorV2.cards.cacheRate24hUnknown')
    : t('channelMonitorV2.cards.cacheRate24hValue', { value: channel.cacheRate24hText })
}

function platformAvailabilityText(card: { availability: number | null }): string {
  if (card.availability == null) return t('channelMonitorV2.cards.noData')
  return t('channelMonitorV2.cards.availabilityValue', {
    value: formatMonitorPercent(card.availability),
  })
}

function stateLabel(state: ChannelStatusState): string {
  switch (state) {
    case 'healthy':
      return t('channelMonitorV2.cards.stateHealthy')
    case 'degraded':
      return t('channelMonitorV2.cards.stateDegraded')
    case 'critical':
      return t('channelMonitorV2.cards.stateCritical')
    case 'no_traffic':
      return t('channelMonitorV2.cards.stateNoTraffic')
    case 'insufficient':
      return t('channelMonitorV2.cards.stateInsufficient')
    case 'pending':
      return t('channelMonitorV2.cards.statePending')
    case 'partial':
      return t('channelMonitorV2.cards.statePartial')
    case 'unavailable':
      return t('channelMonitorV2.cards.stateUnavailable')
    default:
      return t('channelMonitorV2.cards.stateUnknown')
  }
}

interface BucketTooltip {
  channelName: string
  range: string
  state: ChannelStatusState
  hasTraffic: boolean
  dataStatus: MonitorDataStatus
  dataNote: string
  insufficientNote: string
  sampleText: string
  emptyText: string
  requestsText: string
  successText: string
  errorText: string
  cacheText: string
  ttftP50Text: string
  ttftP90Text: string
  durationP50Text: string
  x: number
  y: number
}

const tooltip = ref<BucketTooltip | null>(null)

function requestCountText(value?: number | null): string {
  if (value == null || value <= 0) return '—'
  return new Intl.NumberFormat(locale.value || undefined).format(value)
}

function showTooltip(event: Event, channel: ChannelStatusChannel, bucket: MonitorMatrixBucket) {
  const state = bucketState(bucket, props.coverage, props.bucketSeconds)
  const point = event as MouseEvent
  const metrics = bucket.metrics
  const dataStatus = bucketDataStatusFor(bucket)
  const hasTraffic = metricHasTraffic(metrics)
  const insufficient = bucketSampleStatus(bucket) === 'insufficient'
  const minimumSample = bucket.health?.minimum_sample ?? 0
  const sampleText =
    props.showSampleCount && insufficient && minimumSample > 0
      ? t('channelMonitorV2.cards.sampleSizeValue', {
          count: metrics?.request_count ?? 0,
          minimum: minimumSample,
        })
      : ''
  tooltip.value = {
    channelName: channel.name,
    range: formatBucketRange(bucket.bucket_start),
    state,
    hasTraffic,
    dataStatus,
    dataNote: hasTraffic ? dataStatusNote(dataStatus) : '',
    insufficientNote:
      hasTraffic && insufficient ? t('channelMonitorV2.cards.insufficientSamplesHint') : '',
    sampleText,
    emptyText: dataStatusEmptyText(dataStatus),
    requestsText: requestCountText(metrics?.request_count),
    successText: successRateText(metrics),
    errorText: formatMonitorPercent(metrics?.error_rate ?? 0),
    cacheText: formatMonitorPercent(metrics?.cache_rate ?? 0),
    ttftP50Text: formatMonitorMs(metrics?.ttft?.p50_ms ?? null),
    ttftP90Text: formatMonitorMs(metrics?.ttft?.p90_ms ?? null),
    durationP50Text: formatMonitorMs(metrics?.duration?.p50_ms ?? null),
    x: Number.isFinite(point.clientX) ? point.clientX : 0,
    y: Number.isFinite(point.clientY) ? point.clientY : 0,
  }
}

function moveTooltip(event: Event) {
  const current = tooltip.value
  if (!current) return
  const point = event as MouseEvent
  if (!Number.isFinite(point.clientX) || !Number.isFinite(point.clientY)) return
  tooltip.value = { ...current, x: point.clientX, y: point.clientY }
}

function hideTooltip() {
  tooltip.value = null
}

/** Keep the floating card above the hovered cell and inside the viewport. */
const tooltipStyle = computed(() => {
  const current = tooltip.value
  if (!current) return {}
  const width = 264
  const noteHeight =
    (current.dataNote ? 20 : 0) +
    (current.insufficientNote ? 20 : 0) +
    (current.sampleText ? 20 : 0)
  const height = current.hasTraffic ? 196 + noteHeight : 96
  const viewportWidth = typeof window !== 'undefined' ? window.innerWidth : width
  const viewportHeight = typeof window !== 'undefined' ? window.innerHeight : height
  const maxLeft = Math.max(8, viewportWidth - width - 8)
  const maxTop = Math.max(8, viewportHeight - height - 8)
  const left = Math.min(Math.max(8, current.x - width / 2), maxLeft)
  const above = current.y - height - 14
  // Keep the tooltip below the range/header controls for cells near the top
  // of the card instead of covering the primary interactions.
  const topSafe = 170
  const top = above >= topSafe ? above : Math.min(current.y + 18, maxTop)
  return { left: `${left}px`, top: `${top}px`, width: `${width}px` }
})
</script>
<style scoped>
.platform-grid {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 0.75rem;
}
@media (min-width: 1280px) {
  .platform-grid {
    grid-template-columns: repeat(auto-fit, minmax(520px, 1fr));
  }
}
.pulse-track {
  min-width: 0;
  gap: 2px;
  height: 20px;
}
.pulse-axis {
  grid-template-columns: repeat(4, minmax(0, 1fr));
}
@media (max-width: 640px) {
  .pulse-track {
    gap: 1px;
  }
}
.pulse-cell {
  position: relative;
  min-width: 0;
  cursor: pointer;
  border-radius: 2px;
}
.pulse-cell--healthy { background: #22c55e; }
.pulse-cell--degraded { background: #f59e0b; }
.pulse-cell--critical { background: #ef4444; }
.pulse-cell--no_traffic { background: #e5e7eb; }
.pulse-cell--unknown { background: #d1d5db; }
:global(.dark) .pulse-cell--no_traffic { background: #374151; }
:global(.dark) .pulse-cell--unknown { background: #4b5563; }

/* Low-confidence traffic: keep the trend hue but de-emphasize it. */
.pulse-cell--insufficient { background: transparent; }
.pulse-cell--insufficient.pulse-cell--trend-healthy { background: rgb(34 197 94 / 0.45); }
.pulse-cell--insufficient.pulse-cell--trend-degraded { background: rgb(245 158 11 / 0.45); }
.pulse-cell--insufficient.pulse-cell--trend-critical { background: rgb(239 68 68 / 0.45); }
:global(.dark) .pulse-cell--insufficient.pulse-cell--trend-healthy { background: rgb(34 197 94 / 0.55); }
:global(.dark) .pulse-cell--insufficient.pulse-cell--trend-degraded { background: rgb(245 158 11 / 0.55); }
:global(.dark) .pulse-cell--insufficient.pulse-cell--trend-critical { background: rgb(239 68 68 / 0.55); }

/* Data completeness states (independent from health). */
.pulse-cell--pending { background: #bfdbfe; }
.pulse-cell--partial { background: linear-gradient(to bottom, #bfdbfe 0 50%, #e5e7eb 50% 100%); }
.pulse-cell--unavailable {
  background: repeating-linear-gradient(135deg, #cbd5e1 0 2px, #f1f5f9 2px 4px);
}
:global(.dark) .pulse-cell--pending { background: #1e40af; }
:global(.dark) .pulse-cell--partial { background: linear-gradient(to bottom, #1e40af 0 50%, #374151 50% 100%); }
:global(.dark) .pulse-cell--unavailable {
  background: repeating-linear-gradient(135deg, #475569 0 2px, #1e293b 2px 4px);
}
.pulse-cell--data-pending { box-shadow: inset 0 0 0 1px rgb(59 130 246 / 0.55); }
.pulse-cell--data-partial { box-shadow: inset 0 0 0 1px rgb(148 163 184 / 0.8); }

.legend-bar {
  display: inline-block;
  width: 8px;
  height: 14px;
  flex: none;
  border-radius: 2px;
}
.legend-bar--insufficient {
  background: linear-gradient(
    90deg,
    rgb(34 197 94 / 0.45) 0 33%,
    rgb(245 158 11 / 0.45) 33% 66%,
    rgb(239 68 68 / 0.45) 66% 100%
  );
}
.legend-bar--pending { background: #bfdbfe; }
.legend-bar--partial { background: linear-gradient(to bottom, #bfdbfe 0 50%, #e5e7eb 50% 100%); }
.legend-bar--unavailable {
  background: repeating-linear-gradient(135deg, #cbd5e1 0 2px, #f1f5f9 2px 4px);
}
:global(.dark) .legend-bar--pending { background: #1e40af; }
:global(.dark) .legend-bar--partial { background: linear-gradient(to bottom, #1e40af 0 50%, #374151 50% 100%); }
:global(.dark) .legend-bar--unavailable {
  background: repeating-linear-gradient(135deg, #475569 0 2px, #1e293b 2px 4px);
}
.pulse-cell:hover,
.pulse-cell:focus-visible {
  outline: 2px solid #fbbf24;
  outline-offset: 0;
  box-shadow: 0 0 0 2px rgb(251 191 36 / 0.3), 0 0 8px rgb(251 191 36 / 0.45);
  z-index: 1;
}

.status-icon {
  display: inline-block;
  width: 14px;
  height: 14px;
  flex: none;
  border-radius: 9999px;
  background-repeat: no-repeat;
  background-position: center;
  background-size: 9px 9px;
}
.status-icon--healthy {
  background-color: #16a34a;
  background-image: url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 12 12'%3E%3Cpath d='M2.6 6.2l2.2 2.2L9.4 3.8' fill='none' stroke='%23fff' stroke-width='1.8' stroke-linecap='round' stroke-linejoin='round'/%3E%3C/svg%3E");
}
.status-icon--degraded {
  background-color: #f59e0b;
  background-image: url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 12 12'%3E%3Cpath d='M6 2.6v4.2' fill='none' stroke='%23fff' stroke-width='1.8' stroke-linecap='round'/%3E%3Ccircle cx='6' cy='9.3' r='0.9' fill='%23fff'/%3E%3C/svg%3E");
}
.status-icon--critical {
  background-color: #ef4444;
  background-image: url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 12 12'%3E%3Cpath d='M6 2.6v4.2' fill='none' stroke='%23fff' stroke-width='1.8' stroke-linecap='round'/%3E%3Ccircle cx='6' cy='9.3' r='0.9' fill='%23fff'/%3E%3C/svg%3E");
}
.status-icon--no_traffic,
.status-icon--unknown {
  background-color: #9ca3af;
  background-image: url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 12 12'%3E%3Cpath d='M2.8 6h6.4' fill='none' stroke='%23fff' stroke-width='1.8' stroke-linecap='round'/%3E%3C/svg%3E");
}
.status-icon--insufficient {
  background-color: #64748b;
  background-image: url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 12 12'%3E%3Cpath d='M4.4 4.2a1.8 1.8 0 1 1 2.6 1.6c-.6.3-1 .7-1 1.4' fill='none' stroke='%23fff' stroke-width='1.4' stroke-linecap='round'/%3E%3Ccircle cx='6' cy='9.2' r='0.8' fill='%23fff'/%3E%3C/svg%3E");
}
.status-icon--pending {
  background-color: #3b82f6;
  background-image: url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 12 12'%3E%3Ccircle cx='3' cy='6' r='0.9' fill='%23fff'/%3E%3Ccircle cx='6' cy='6' r='0.9' fill='%23fff'/%3E%3Ccircle cx='9' cy='6' r='0.9' fill='%23fff'/%3E%3C/svg%3E");
}
.status-icon--partial {
  background-color: #94a3b8;
  background-image: url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 12 12'%3E%3Cpath d='M6 2a4 4 0 0 1 0 8z' fill='%23fff'/%3E%3C/svg%3E");
}
.status-icon--unavailable {
  background-color: #cbd5e1;
  background-image: url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 12 12'%3E%3Cpath d='M2.8 6h6.4' fill='none' stroke='%23fff' stroke-width='1.8' stroke-linecap='round'/%3E%3C/svg%3E");
}

.channel-tooltip {
  position: fixed;
  z-index: 50;
  border-radius: 8px;
  border: 1px solid #e5e7eb;
  background: #fff;
  padding: 10px 12px;
  box-shadow: 0 8px 24px rgb(0 0 0 / 0.12);
  pointer-events: none;
}
:global(.dark) .channel-tooltip {
  border-color: #374151;
  background: #1f2937;
}
</style>
