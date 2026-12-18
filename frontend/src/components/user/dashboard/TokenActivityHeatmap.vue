<template>
  <section class="card p-5 dark:!bg-dark-800" data-testid="token-activity">
    <header class="mb-4 flex flex-wrap items-start justify-between gap-3">
      <div>
        <h2 class="text-sm font-semibold text-gray-900 dark:text-white">
          {{ t('dashboard.tokenActivity.title') }}
        </h2>
        <p class="mt-0.5 text-xs text-gray-500 dark:text-gray-400">
          {{ t('dashboard.tokenActivity.updatedAt', { date: updatedAt }) }}
        </p>
        <p v-if="period === 'year'" class="mt-0.5 text-xs text-gray-400 dark:text-gray-500">
          {{ t('dashboard.tokenActivity.retentionNote') }}
        </p>
      </div>
      <div class="tabs inline-flex shrink-0" role="group" :aria-label="t('dashboard.tokenActivity.periodLabel')">
        <button
          v-for="option in periodOptions"
          :key="option.value"
          type="button"
          class="tab !px-2 !py-1 text-xs"
          :class="period === option.value ? 'tab-active' : ''"
          @click="period = option.value"
        >
          {{ option.label }}
        </button>
      </div>
    </header>

    <div class="mb-4 grid grid-cols-2 gap-3 sm:grid-cols-4">
      <div v-for="stat in statCards" :key="stat.label" class="rounded-lg bg-gray-50 p-3 dark:bg-dark-900">
        <p class="text-xs text-gray-500 dark:text-gray-400">{{ stat.label }}</p>
        <p class="mt-1 text-lg font-semibold text-gray-900 dark:text-white">{{ stat.value }}</p>
      </div>
    </div>

    <div v-if="loading" class="flex min-h-[120px] items-center justify-center text-sm text-gray-400">
      <LoadingSpinner size="sm" />
    </div>
    <div v-else-if="errorMessage" class="rounded-lg bg-red-50 p-3 text-sm text-red-600 dark:bg-red-950/40 dark:text-red-400" role="alert">
      {{ errorMessage }}
    </div>
    <div v-else-if="!cells.length" class="flex min-h-[120px] items-center justify-center text-sm text-gray-400" data-testid="token-activity-empty">
      {{ t('dashboard.tokenActivity.empty') }}
    </div>
    <div v-else>
      <div class="heatmap" :style="gridStyle">
        <span
          v-for="cell in cells"
          :key="cell.key"
          class="heatmap-cell rounded-sm"
          :class="cell.className"
          :title="cell.title"
        ></span>
      </div>
      <div class="mt-3 flex items-center justify-end gap-1.5 text-xs text-gray-500 dark:text-gray-400">
        <span>{{ t('dashboard.tokenActivity.legendLess') }}</span>
        <span
          v-for="level in legendLevels"
          :key="level"
          class="heatmap-legend rounded-sm"
          :class="levelClass(level)"
        ></span>
        <span>{{ t('dashboard.tokenActivity.legendMore') }}</span>
      </div>
    </div>
  </section>
</template>
<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import { usageAPI } from '@/api/usage'
import type { TokenActivityPeriod, TokenActivityResponse } from '@/api/usage'
import { formatNumber } from '@/utils/format'

const props = withDefaults(defineProps<{ admin?: boolean }>(), { admin: false })

const { t } = useI18n()

const period = ref<TokenActivityPeriod>('year')
const activity = ref<TokenActivityResponse | null>(null)
const loading = ref(false)
const errorMessage = ref('')

const periodOptions = computed(() => [
  { value: 'day' as TokenActivityPeriod, label: t('dashboard.tokenActivity.periods.day') },
  { value: 'week' as TokenActivityPeriod, label: t('dashboard.tokenActivity.periods.week') },
  { value: 'month' as TokenActivityPeriod, label: t('dashboard.tokenActivity.periods.month') },
  { value: 'year' as TokenActivityPeriod, label: t('dashboard.tokenActivity.periods.year') },
])

const updatedAt = computed(() => activity.value?.end_date || '-')

const statCards = computed(() => {
  const stats = activity.value?.stats
  return [
    { label: t('dashboard.tokenActivity.stats.totalTokens'), value: formatNumber(stats?.total_tokens || 0) },
    { label: t('dashboard.tokenActivity.stats.peakTokens'), value: formatNumber(stats?.peak_tokens || 0) },
    {
      label: t('dashboard.tokenActivity.stats.currentStreak'),
      value: `${stats?.current_streak || 0} ${t('dashboard.tokenActivity.stats.days')}`,
    },
    {
      label: t('dashboard.tokenActivity.stats.longestStreak'),
      value: `${stats?.longest_streak || 0} ${t('dashboard.tokenActivity.stats.days')}`,
    },
  ]
})

/** Highest bucket total, used to scale the colour intensity. */
const peakTokens = computed(() => {
  const buckets = activity.value?.days || []
  return buckets.reduce((max, bucket) => Math.max(max, bucket.tokens), 0)
})

const legendLevels = [0, 1, 2, 3, 4]

/** Map a token count onto one of the five colour buckets. */
function levelOf(tokens: number): number {
  if (tokens <= 0) return 0
  const peak = peakTokens.value
  if (peak <= 0) return 0
  const ratio = tokens / peak
  if (ratio <= 0.25) return 1
  if (ratio <= 0.5) return 2
  if (ratio <= 0.75) return 3
  return 4
}

function levelClass(level: number): string {
  return `token-activity-level-${level}`
}

interface HeatCell {
  key: string
  className: string
  title: string
}

/**
 * One cell per bucket, laid out in seven rows and as many columns as needed.
 * The tail is padded with blank cells so the grid always stays a rectangle.
 */
const cells = computed<HeatCell[]>(() => {
  const buckets = activity.value?.days || []
  if (!buckets.length) return []
  const columns = Math.max(1, Math.ceil(buckets.length / 7))
  const total = columns * 7
  const out: HeatCell[] = []
  for (let i = 0; i < total; i++) {
    const bucket = buckets[i]
    if (!bucket) {
      out.push({ key: `empty-${i}`, className: 'token-activity-empty', title: '' })
      continue
    }
    out.push({
      key: bucket.date,
      className: levelClass(levelOf(bucket.tokens)),
      title: `${bucket.date}: ${formatNumber(bucket.tokens)} ${t('dashboard.tokenActivity.tokensUnit')}`,
    })
  }
  return out
})

const gridStyle = computed(() => ({ gridTemplateRows: 'repeat(7, auto)' }))

async function load() {
  loading.value = true
  errorMessage.value = ''
  try {
    activity.value = await usageAPI.getTokenActivity(period.value, props.admin)
  } catch (error) {
    console.error('Failed to load token activity:', error)
    errorMessage.value = t('dashboard.tokenActivity.loadFailed')
  } finally {
    loading.value = false
  }
}

watch(period, () => {
  void load()
})

onMounted(() => {
  void load()
})
</script>

<style scoped>
.heatmap {
  display: grid;
  grid-auto-flow: column;
  grid-auto-columns: minmax(0, 10px);
  gap: 2px;
}
.heatmap-cell {
  width: 100%;
  aspect-ratio: 1;
}
.heatmap-legend {
  width: 11px;
  height: 11px;
}
.token-activity-level-0 { background: #e5e7eb; }
.token-activity-level-1 { background: #bfdbfe; }
.token-activity-level-2 { background: #93c5fd; }
.token-activity-level-3 { background: #60a5fa; }
.token-activity-level-4 { background: #2563eb; }
.token-activity-empty { background: transparent; }

:global(.dark) .token-activity-level-0 { background: #374151; }
:global(.dark) .token-activity-level-1 { background: #1e3a8a; }
:global(.dark) .token-activity-level-2 { background: #1d4ed8; }
:global(.dark) .token-activity-level-3 { background: #3b82f6; }
:global(.dark) .token-activity-level-4 { background: #93c5fd; }
</style>
