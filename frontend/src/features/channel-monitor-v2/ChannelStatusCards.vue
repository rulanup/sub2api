<template>
  <section
    class="card flex min-h-[360px] flex-col overflow-visible p-6 dark:!bg-dark-800"
    data-testid="channel-status-cards"
  >
    <div class="card-header mb-4 flex shrink-0 flex-wrap items-start justify-between gap-3 !border-0 !p-0">
      <div class="min-w-0">
        <h2 class="flex items-center gap-2 text-sm font-bold text-gray-900 dark:text-white">
          <span class="inline-flex h-4 w-4 text-primary-500" aria-hidden="true">
            <Icon name="grid" size="sm" />
          </span>
          {{ t('channelMonitorV2.cards.title') }}
        </h2>
        <p class="mt-0.5 text-xs text-gray-500 dark:text-dark-400">
          {{ t('channelMonitorV2.cards.description') }}
        </p>
      </div>
      <div class="flex w-full min-w-0 flex-wrap items-center justify-end gap-2 text-xs text-gray-500 dark:text-dark-400 sm:w-auto">
        <span v-if="bucketLabel" class="badge badge-gray shrink-0">{{ bucketLabel }}</span>
      </div>
    </div>

    <div class="card-body min-h-0 flex-1 !p-0">
      <div v-if="cards.length" class="grid grid-cols-1 gap-3 xl:grid-cols-2">
        <article
          v-for="card in cards"
          :key="card.platform"
          class="platform-card rounded-lg border border-gray-200 bg-white p-4 dark:border-dark-700 dark:bg-dark-800"
          :data-testid="'platform-card-' + card.platform"
          :data-platform="card.platform"
        >
          <header class="mb-3 flex items-center justify-between gap-3 border-b border-gray-100 pb-2 dark:border-dark-700">
            <h3 class="flex min-w-0 items-center gap-2 text-sm font-semibold text-gray-900 dark:text-white">
              <span class="truncate">{{ card.label }}</span>
            </h3>
            <span
              class="shrink-0 text-xs font-medium tabular-nums text-gray-600 dark:text-gray-300"
              :data-testid="'platform-availability-' + card.platform"
            >
              {{ platformAvailabilityText(card) }}
            </span>
          </header>

          <ul class="space-y-3">
            <li
              v-for="channel in card.channels"
              :key="channel.key"
              class="channel-row"
              :data-testid="'channel-row-' + channel.key"
            >
              <div class="flex flex-wrap items-center gap-x-2 gap-y-1">
                <span :class="['status-dot', channel.dotClass]" aria-hidden="true"></span>
                <strong class="truncate text-xs font-semibold text-gray-800 dark:text-gray-100">
                  {{ channel.name }}
                </strong>
                <span
                  v-if="channel.multiplier"
                  class="badge badge-primary shrink-0 !px-1.5 !py-0 text-xs"
                  :data-testid="'multiplier-' + channel.key"
                >
                  {{ channel.multiplier }}
                </span>
                <span class="ml-auto flex shrink-0 items-center gap-3 text-xs tabular-nums text-gray-600 dark:text-gray-300">
                  <span :data-testid="'availability-' + channel.key">
                    {{ channel.availabilityText ?? t('channelMonitorV2.cards.noData') }}
                  </span>
                  <span class="text-gray-400 dark:text-dark-400" :data-testid="'success-' + channel.key">
                    {{ t('channelMonitorV2.cards.successRateValue', { value: channel.successRateText }) }}
                  </span>
                  <span class="text-gray-400 dark:text-dark-400" :data-testid="'ttft-' + channel.key">
                    {{ t('channelMonitorV2.cards.blindTokenValue', { value: channel.ttftText }) }}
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
                  class="pulse-cell relative rounded-sm border-0 p-0 outline-offset-1"
                  :class="bucketClass(bucket)"
                  :aria-label="bucketLabelText(bucket)"
                  :title="bucketLabelText(bucket)"
                  :data-testid="'bucket-' + channel.key + '-' + bucket.bucket_start"
                  @click="openBucket(channel, bucket)"
                  @mouseenter="openBucket(channel, bucket)"
                >
                </button>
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

      <div class="mt-4 flex flex-wrap gap-4 text-xs text-gray-500 dark:text-dark-400">
        <span class="inline-flex items-center gap-1.5"><i class="status-dot health-score10"></i>{{ t('channelMonitorV2.cards.stateHealthy') }}</span>
        <span class="inline-flex items-center gap-1.5"><i class="status-dot health-score6"></i>{{ t('channelMonitorV2.cards.stateDegraded') }}</span>
        <span class="inline-flex items-center gap-1.5"><i class="status-dot health-score2"></i>{{ t('channelMonitorV2.cards.stateCritical') }}</span>
        <span class="inline-flex items-center gap-1.5"><i class="status-dot health-unknown"></i>{{ t('channelMonitorV2.cards.stateNoTraffic') }}</span>
      </div>
    </div>

    <Teleport to="body">
      <div
        v-if="detail"
        class="modal-overlay"
        role="dialog"
        aria-modal="true"
        :aria-labelledby="detailTitleId"
        @click.self="closeDetail"
      >
        <div class="modal-content max-w-md" @click.stop @keydown.esc="closeDetail">
          <div class="modal-header">
            <h3 :id="detailTitleId" class="modal-title text-sm">
              {{ detail.channelName }}
            </h3>
            <button
              type="button"
              class="-mr-2 rounded-md p-2 text-gray-400 transition-colors duration-150 hover:bg-gray-100 hover:text-gray-600 focus:outline-none dark:hover:bg-dark-700 dark:hover:text-gray-300"
              :aria-label="t('channelMonitorV2.cards.close')"
              @click="closeDetail"
            >
              <Icon name="x" size="md" />
            </button>
          </div>
          <div class="modal-body space-y-3 p-4 text-xs sm:p-5">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <span class="badge" :class="stateBadgeClass(detail.state)">
                {{ stateLabel(detail.state) }}
              </span>
              <span class="tabular-nums text-gray-500 dark:text-dark-400">
                {{ detail.range }}
              </span>
            </div>
            <p class="text-xs leading-relaxed text-gray-600 dark:text-gray-300">
              {{ detail.description }}
            </p>
            <dl class="grid grid-cols-2 gap-x-4 gap-y-2">
              <div class="flex flex-col">
                <dt class="text-xs text-gray-400 dark:text-dark-400">{{ t('channelMonitorV2.cards.detailBlindToken') }}</dt>
                <dd class="tabular-nums text-gray-700 dark:text-gray-200" data-testid="detail-ttft">{{ detail.ttftText }}</dd>
              </div>
              <div class="flex flex-col">
                <dt class="text-xs text-gray-400 dark:text-dark-400">{{ t('channelMonitorV2.cards.detailSuccessRate') }}</dt>
                <dd class="tabular-nums text-gray-700 dark:text-gray-200" data-testid="detail-success">{{ detail.successText }}</dd>
              </div>
              <div class="flex flex-col">
                <dt class="text-xs text-gray-400 dark:text-dark-400">{{ t('channelMonitorV2.cards.detailErrorRate') }}</dt>
                <dd class="tabular-nums text-gray-700 dark:text-gray-200" data-testid="detail-error">{{ detail.errorText }}</dd>
              </div>
              <div class="flex flex-col">
                <dt class="text-xs text-gray-400 dark:text-dark-400">{{ t('channelMonitorV2.cards.detailChannel') }}</dt>
                <dd class="truncate text-gray-700 dark:text-gray-200" data-testid="detail-channel">{{ detail.channelName }}</dd>
              </div>
            </dl>
          </div>
        </div>
      </div>
    </Teleport>
  </section>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { computed, ref } from 'vue'
import type {
  MonitorMatrixBucket,
  MonitorMatrixGroupBy,
  MonitorMatrixRow,
} from '@/api/channelMonitorV2'
import EmptyState from '@/components/common/EmptyState.vue'
import Icon from '@/components/icons/Icon.vue'
import {
  blindTokenText,
  bucketState,
  buildPlatformCards,
  successRateText,
  type ChannelStatusChannel,
  type ChannelStatusState,
} from '@/features/channel-monitor-v2/channelStatusCards'
import {
  formatMonitorPercent,
  healthScoreClass,
  type HealthDisplayMode,
} from '@/features/channel-monitor-v2/monitorFormat'
import { platformLabel } from '@/utils/platformColors'
import '@/styles/channel-monitor-v2-health.css'

const { t, locale } = useI18n()

const props = withDefaults(
  defineProps<{
    /** Matrix rows from getMatrix(); one row per channel for group_by=platform_group. */
    rows: MonitorMatrixRow[]
    /** Bucket granularity in seconds; drives the interval range of the detail panel. */
    bucketSeconds?: number
    /** Health dimension used to colour the status dots. */
    healthMode?: HealthDisplayMode
    /** The dimension the rows were fetched with. */
    groupBy?: MonitorMatrixGroupBy
  }>(),
  {
    bucketSeconds: 0,
    healthMode: 'overall',
    groupBy: 'platform_group',
  },
)

const detailTitleId = 'channel-status-detail-title'

const cards = computed(() =>
  buildPlatformCards(props.rows || [], {
    healthMode: props.healthMode,
    includeModel:
      props.groupBy === 'platform_model' || props.groupBy === 'platform_group_model',
    platformLabel,
  }),
)

const bucketLabel = computed(() => {
  const seconds = props.bucketSeconds
  if (!seconds) return ''
  const minutes = seconds / 60
  if (minutes < 60) return t('channelMonitorV2.bucket.minutes', { count: minutes })
  const hours = minutes / 60
  if (hours < 24) return t('channelMonitorV2.bucket.hours', { count: hours })
  return t('channelMonitorV2.bucket.days', { count: hours / 24 })
})

/** Equal-width bucket strip; the strip scrolls horizontally when it overflows. */
function pulseStyle(count: number) {
  return {
    gridTemplateColumns: `repeat(${Math.max(1, count)}, minmax(6px, 1fr))`,
    gap: '2px',
    height: '14px',
  }
}

function bucketClass(bucket: MonitorMatrixBucket): string {
  const requestCount = bucket?.metrics?.request_count || 0
  return healthScoreClass(bucket.health, props.healthMode, requestCount)
}

function bucketLabelText(bucket: MonitorMatrixBucket): string {
  const state = bucketState(bucket)
  return [
    formatBucketRange(bucket.bucket_start),
    stateLabel(state),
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
  })
  const startText = formatter.format(start)
  if (!props.bucketSeconds) return startText
  const end = new Date(start.getTime() + props.bucketSeconds * 1000)
  return `${startText} - ${formatter.format(end)}`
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

function stateBadgeClass(state: ChannelStatusState): string {
  switch (state) {
    case 'healthy':
      return 'badge-success'
    case 'degraded':
      return 'badge-warning'
    case 'critical':
      return 'badge-danger'
    default:
      return 'badge-gray'
  }
}

function stateDescription(state: ChannelStatusState): string {
  switch (state) {
    case 'degraded':
      return t('channelMonitorV2.cards.descriptionDegraded')
    case 'critical':
      return t('channelMonitorV2.cards.descriptionCritical')
    case 'no_traffic':
      return t('channelMonitorV2.cards.descriptionNoTraffic')
    case 'healthy':
      return t('channelMonitorV2.cards.descriptionHealthy')
    default:
      return t('channelMonitorV2.cards.descriptionUnknown')
  }
}

interface BucketDetail {
  channelName: string
  range: string
  state: ChannelStatusState
  description: string
  ttftText: string
  successText: string
  errorText: string
}

const detail = ref<BucketDetail | null>(null)

function openBucket(channel: ChannelStatusChannel, bucket: MonitorMatrixBucket) {
  const state = bucketState(bucket)
  detail.value = {
    channelName: channel.name,
    range: formatBucketRange(bucket.bucket_start),
    state,
    description: stateDescription(state),
    ttftText: blindTokenText(bucket.metrics),
    successText: successRateText(bucket.metrics),
    errorText: formatMonitorPercent(bucket.metrics?.error_rate || 0),
  }
}

function closeDetail() {
  detail.value = null
}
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
.pulse-cell:hover,
.pulse-cell:focus-visible {
  outline: 2px solid rgb(var(--color-primary-500, 99 102 241) / 0.55);
  outline-offset: 1px;
}
</style>
