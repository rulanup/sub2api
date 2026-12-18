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
      <div class="flex flex-wrap items-center gap-3 text-xs text-gray-500 dark:text-gray-400">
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
      </div>
    </header>

    <div class="card-body min-h-0 flex-1 !p-0">
      <div v-if="cards.length" class="grid grid-cols-1 gap-3 xl:grid-cols-2">
        <article
          v-for="card in cards"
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
                v-if="channel.buckets.length"
                class="pulse-track mt-1.5 grid"
                :style="pulseStyle(channel.buckets.length)"
              >
                <button
                  v-for="bucket in channel.buckets"
                  :key="bucket.bucket_start"
                  type="button"
                  class="pulse-cell relative rounded-sm border-0 p-0"
                  :class="'pulse-cell--' + bucketState(bucket)"
                  :aria-label="bucketLabelText(channel, bucket)"
                  :data-testid="'bucket-' + channel.key + '-' + bucket.bucket_start"
                  @mouseenter="showTooltip($event, channel, bucket)"
                  @focus="showTooltip($event, channel, bucket)"
                  @mouseleave="hideTooltip"
                  @blur="hideTooltip"
                ></button>
              </div>
              <div
                v-else
                class="pulse-track pulse-track--empty mt-1.5 rounded-sm bg-gray-100 dark:bg-dark-700"
                aria-hidden="true"
              ></div>
            </li>
          </ul>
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
      <p class="tabular-nums text-xs text-gray-500 dark:text-gray-400">{{ tooltip.range }}</p>
      <div class="mt-1 flex items-center justify-between gap-4">
        <span class="inline-flex items-center gap-1.5 text-xs font-medium text-gray-900 dark:text-white">
          <i :class="['status-icon', 'status-icon--' + tooltip.state]" aria-hidden="true"></i>
          {{ stateLabel(tooltip.state) }}
        </span>
        <span class="tabular-nums text-xs text-gray-600 dark:text-gray-300">
          {{ t('channelMonitorV2.cards.successRateValue', { value: tooltip.successText }) }}
        </span>
      </div>
      <div class="mt-1 flex items-center justify-between gap-4 text-xs text-gray-600 dark:text-gray-300">
        <span>{{ t('channelMonitorV2.cards.detailBlindToken') }}</span>
        <span class="tabular-nums">{{ tooltip.ttftText }}</span>
      </div>
      <div class="mt-2 border-t border-gray-100 pt-1 text-xs text-gray-400 dark:border-dark-700 dark:text-gray-500">
        {{ tooltip.channelName }}
      </div>
    </div>
  </section>
</template>
<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type {
  MonitorCoverage,
  MonitorMatrixBucket,
  MonitorMatrixGroupBy,
  MonitorMatrixRow,
} from '@/api/channelMonitorV2'
import EmptyState from '@/components/common/EmptyState.vue'
import {
  blindTokenText,
  bucketState,
  buildPlatformCards,
  successRateText,
  type ChannelStatusChannel,
  type ChannelStatusState,
} from '@/features/channel-monitor-v2/channelStatusCards'
import { formatMonitorPercent, type HealthDisplayMode } from '@/features/channel-monitor-v2/monitorFormat'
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
  }>(),
  {
    rows24h: () => [],
    coverage: null,
    bucketSeconds: 0,
    healthMode: 'overall',
    groupBy: 'platform_group',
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

/** Equal-width bucket strip. */
function pulseStyle(count: number) {
  return {
    gridTemplateColumns: `repeat(${Math.max(1, count)}, minmax(4px, 1fr))`,
    gap: '2px',
    height: '14px',
  }
}

function bucketLabelText(channel: ChannelStatusChannel, bucket: MonitorMatrixBucket): string {
  return [
    channel.name,
    formatBucketRange(bucket.bucket_start),
    stateLabel(bucketState(bucket)),
    t('channelMonitorV2.cards.successRateValue', { value: successRateText(bucket.metrics) }),
    t('channelMonitorV2.cards.blindTokenValue', { value: blindTokenText(bucket.metrics) }),
  ].join(' - ')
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
    default:
      return t('channelMonitorV2.cards.stateUnknown')
  }
}

interface BucketTooltip {
  channelName: string
  range: string
  state: ChannelStatusState
  successText: string
  ttftText: string
  x: number
  y: number
}

const tooltip = ref<BucketTooltip | null>(null)

function showTooltip(event: Event, channel: ChannelStatusChannel, bucket: MonitorMatrixBucket) {
  const state = bucketState(bucket)
  const point = event as MouseEvent
  tooltip.value = {
    channelName: channel.name,
    range: formatBucketRange(bucket.bucket_start),
    state,
    successText: successRateText(bucket.metrics),
    ttftText: blindTokenText(bucket.metrics),
    x: Number.isFinite(point.clientX) ? point.clientX : 0,
    y: Number.isFinite(point.clientY) ? point.clientY : 0,
  }
}

function hideTooltip() {
  tooltip.value = null
}

/** Keep the floating card above the hovered cell and inside the viewport. */
const tooltipStyle = computed(() => {
  const current = tooltip.value
  if (!current) return {}
  const width = 232
  const maxLeft = typeof window !== 'undefined' ? Math.max(8, window.innerWidth - width - 8) : 0
  const left = Math.min(Math.max(8, current.x - width / 2), maxLeft)
  const top = Math.max(8, current.y - 124)
  return { left: `${left}px`, top: `${top}px`, width: `${width}px` }
})
</script>
<style scoped>
.pulse-track {
  min-width: 0;
  overflow-x: auto;
  scrollbar-width: thin;
}
.pulse-track--empty {
  height: 14px;
}
.pulse-cell {
  position: relative;
  min-width: 0;
  cursor: pointer;
}
.pulse-cell--healthy { background: #22c55e; }
.pulse-cell--degraded { background: #f59e0b; }
.pulse-cell--critical { background: #ef4444; }
.pulse-cell--no_traffic { background: #e5e7eb; }
.pulse-cell--unknown { background: #d1d5db; }
:global(.dark) .pulse-cell--no_traffic { background: #374151; }
:global(.dark) .pulse-cell--unknown { background: #4b5563; }
.pulse-cell:hover,
.pulse-cell:focus-visible {
  outline: 2px solid rgb(var(--color-primary-500, 99 102 241) / 0.55);
  outline-offset: 1px;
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
