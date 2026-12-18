<template>
  <AppLayout>
    <div class="space-y-4 pb-10">
      <!-- First-upgrade silent backfill: show until 30d product window is covered -->
      <div
        v-if="bootstrapActive"
        class="card border-blue-100 bg-blue-50/90 p-4 dark:border-blue-900/40 dark:bg-blue-950/40"
        role="status"
        aria-live="polite"
      >
        <div class="flex flex-wrap items-start justify-between gap-3">
          <div class="min-w-0 flex-1">
            <p class="text-sm font-semibold text-blue-900 dark:text-blue-100">
              {{ t('channelMonitorV2.bootstrap.title') }}
            </p>
            <p class="mt-0.5 text-xs text-blue-800/80 dark:text-blue-200/80">
              {{ t('channelMonitorV2.bootstrap.description') }}
            </p>
          </div>
          <span class="shrink-0 text-xs font-medium tabular-nums text-blue-700 dark:text-blue-300">
            {{ t('channelMonitorV2.bootstrap.progress', { percent: bootstrapPercent }) }}
          </span>
        </div>
        <div
          class="mt-2.5 h-1.5 overflow-hidden rounded-full bg-blue-200/80 dark:bg-blue-900/60"
          role="progressbar"
          :aria-valuenow="bootstrapPercent"
          aria-valuemin="0"
          aria-valuemax="100"
          :aria-label="t('channelMonitorV2.bootstrap.working')"
        >
          <div
            class="h-full rounded-full bg-blue-500 transition-[width] duration-500 ease-out dark:bg-blue-400"
            :style="{ width: `${bootstrapPercent}%` }"
          />
        </div>
      </div>

      <div
        v-if="loading && !matrix"
        class="card flex min-h-[320px] items-center justify-center text-sm text-gray-400"
      >
        <LoadingSpinner />
      </div>

      <div
        v-else-if="errorMessage"
        class="card p-4 text-sm text-red-600 dark:text-red-400"
        role="alert"
      >
        {{ errorMessage }}
      </div>

      <ChannelStatusCards
        v-else-if="matrix"
        :rows="matrixRows"
        :rows-24h="matrix24h?.items || []"
        :coverage="matrix.coverage"
        group-by="platform_group"
        :bucket-seconds="matrix.coverage.bucket_seconds"
      >
        <template #header-extra>
          <div
            class="tabs inline-flex shrink-0"
            role="group"
            :aria-label="t('channelMonitorV2.timeRange')"
          >
            <button
              v-for="item in ranges"
              :key="item.value"
              type="button"
              class="tab !px-2 !py-1 text-xs"
              :class="filter.range === item.value ? 'tab-active' : ''"
              :disabled="loading || refreshing"
              @click="setRange(item.value)"
            >
              {{ item.label }}
            </button>
          </div>
          <button
            type="button"
            class="btn btn-secondary btn-icon h-8 w-8 shrink-0"
            :title="t('common.refresh')"
            :disabled="loading || refreshing"
            @click="load()"
          >
            <Icon name="refresh" size="sm" :class="loading || refreshing ? 'animate-spin' : ''" />
          </button>
        </template>
      </ChannelStatusCards>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import AppLayout from '@/components/layout/AppLayout.vue'
import Icon from '@/components/icons/Icon.vue'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import ChannelStatusCards from '@/features/channel-monitor-v2/ChannelStatusCards.vue'
import { useAuthStore } from '@/stores/auth'
import { extractApiErrorMessage } from '@/utils/apiError'
import * as api from '@/api/channelMonitorV2'
import type { MonitorFilter, MonitorMatrixResponse, MonitorRange } from '@/api/channelMonitorV2'

const route = useRoute()
const router = useRouter()
const authStore = useAuthStore()
const { t } = useI18n()
const isAdmin = computed(() => authStore.isAdmin)

const ranges = computed(() => [
  { value: '90m' as MonitorRange, label: t('channelMonitorV2.ranges.90m') },
  { value: '24h' as MonitorRange, label: t('channelMonitorV2.ranges.24h') },
  { value: '7d' as MonitorRange, label: t('channelMonitorV2.ranges.7d') },
  { value: '30d' as MonitorRange, label: t('channelMonitorV2.ranges.30d') },
])

const filter = ref<MonitorFilter>({
  range: parseRange(route.query.range),
  platforms: [],
  groupIds: [],
  models: [],
})

const matrix = ref<MonitorMatrixResponse | null>(null)
const matrix24h = ref<MonitorMatrixResponse | null>(null)
const loading = ref(false)
const refreshing = ref(false)
const errorMessage = ref('')

let controller: AbortController | null = null
let sequence = 0
let autoRefreshTimer: number | null = null

const matrixRows = computed(() => {
  const items = matrix.value?.items || []
  // platform_group views should only show real groups, never bare platform placeholders.
  return items.filter((row) => row.group_id != null && Number(row.group_id) > 0)
})

const bootstrapActive = computed(() => Boolean(matrix.value?.coverage?.bootstrap?.active))
const bootstrapPercent = computed(() => {
  const raw = matrix.value?.coverage?.bootstrap?.progress_percent
  if (typeof raw !== 'number' || Number.isNaN(raw)) return 0
  return Math.min(100, Math.max(0, Math.round(raw)))
})

async function load(silent = true) {
  controller?.abort()
  const request = new AbortController()
  controller = request
  const id = ++sequence
  if (silent) refreshing.value = true
  else loading.value = true
  errorMessage.value = ''
  try {
    const [nextMatrix, nextMatrix24h] = await Promise.all([
      api.getMatrix(filter.value, 'platform_group', isAdmin.value, request.signal),
      api.getMatrix({ ...filter.value, range: '24h' }, 'platform_group', isAdmin.value, request.signal),
    ])
    if (id !== sequence) return
    matrix.value = nextMatrix
    matrix24h.value = nextMatrix24h
    scheduleAutoRefresh()
  } catch (error) {
    if ((error as { name?: string }).name === 'CanceledError') return
    errorMessage.value = extractApiErrorMessage(error, t('channelMonitorV2.loadFailed'))
  } finally {
    if (id === sequence) {
      loading.value = false
      refreshing.value = false
    }
  }
}

function setRange(value: MonitorRange) {
  if (filter.value.range === value) return
  filter.value.range = value
  syncQuery()
  void load()
}

function syncQuery() {
  void router.replace({ query: { ...route.query, range: filter.value.range } })
}

function scheduleAutoRefresh() {
  if (autoRefreshTimer) {
    window.clearInterval(autoRefreshTimer)
    autoRefreshTimer = null
  }
  // Poll faster while first-upgrade bootstrap is filling 90m→30d so the progress bar moves.
  const seconds = bootstrapActive.value ? 10 : 300
  autoRefreshTimer = window.setInterval(
    () => {
      if (!loading.value && !refreshing.value) {
        void load()
      }
    },
    Math.max(bootstrapActive.value ? 10 : 60, seconds) * 1000,
  )
}

function parseRange(value: unknown): MonitorRange {
  return ['90m', '24h', '7d', '30d'].includes(String(value)) ? (value as MonitorRange) : '90m'
}

watch(
  () => filter.value.range,
  () => syncQuery(),
)

onMounted(() => void load(false))
onBeforeUnmount(() => {
  controller?.abort()
  if (autoRefreshTimer) window.clearInterval(autoRefreshTimer)
})
</script>
