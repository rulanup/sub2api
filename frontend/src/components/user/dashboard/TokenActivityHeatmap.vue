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
    <div v-else class="overflow-x-auto">
      <div class="min-w-max">
        <div class="mb-1 flex gap-1 pl-8">
          <span
            v-for="month in monthLabels"
            :key="month.key"
            class="text-xs text-gray-500 dark:text-gray-400"
            :style="{ width: `${month.width}px` }"
          >
            {{ month.label }}
          </span>
        </div>
        <div class="flex gap-1">
          <div class="flex flex-col gap-1 pr-1">
            <span
              v-for="(label, index) in weekdayLabels"
              :key="index"
              class="text-xs leading-none text-gray-500 dark:text-gray-400"
              :style="{ height: `${cellSize}px`, lineHeight: `${cellSize}px` }"
            >
              {{ label }}
            </span>
          </div>
          <div class="flex gap-1">
            <div v-for="week in weeks" :key="week.key" class="flex flex-col gap-1">
              <span
                v-for="cell in week.cells"
                :key="cell.key"
                class="rounded-sm"
                :class="cell.className"
                :style="{ width: `${cellSize}px`, height: `${cellSize}px` }"
                :title="cell.title"
              ></span>
            </div>
          </div>
        </div>
      </div>
      <div class="mt-3 flex items-center justify-end gap-1.5 text-xs text-gray-500 dark:text-gray-400">
        <span>{{ t('dashboard.tokenActivity.legendLess') }}</span>
        <span
          v-for="level in legendLevels"
          :key="level"
          class="rounded-sm"
          :class="levelClass(level)"
          :style="{ width: `${cellSize}px`, height: `${cellSize}px` }"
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
import type { TokenActivityDay, TokenActivityPeriod, TokenActivityResponse } from '@/api/usage'
import { formatNumber } from '@/utils/format'

const { t } = useI18n()

const period = ref<TokenActivityPeriod>('year')
const activity = ref<TokenActivityResponse | null>(null)
const loading = ref(false)
const errorMessage = ref('')

const cellSize = 11
const cellGap = 3

const periodOptions = computed(() => [
  { value: 'day' as TokenActivityPeriod, label: t('dashboard.tokenActivity.periods.day') },
  { value: 'week' as TokenActivityPeriod, label: t('dashboard.tokenActivity.periods.week') },
  { value: 'month' as TokenActivityPeriod, label: t('dashboard.tokenActivity.periods.month') },
  { value: 'year' as TokenActivityPeriod, label: t('dashboard.tokenActivity.periods.year') },
])

const weekdayLabels = computed(() => [
  t('dashboard.tokenActivity.weekdays.mon'),
  t('dashboard.tokenActivity.weekdays.wed'),
  t('dashboard.tokenActivity.weekdays.fri'),
])

const updatedAt = computed(() => activity.value?.end_date || '-')

const statCards = computed(() => {
  const stats = activity.value?.stats
  return [
    { label: t('dashboard.tokenActivity.stats.totalTokens'), value: formatNumber(stats?.total_tokens || 0) },
    { label: t('dashboard.tokenActivity.stats.peakTokens'), value: formatNumber(stats?.peak_tokens || 0) },
    { label: t('dashboard.tokenActivity.stats.currentStreak'), value: `${stats?.current_streak || 0} ${t('dashboard.tokenActivity.stats.days')}` },
    { label: t('dashboard.tokenActivity.stats.longestStreak'), value: `${stats?.longest_streak || 0} ${t('dashboard.tokenActivity.stats.days')}` },
  ]
})

/** Highest daily token total, used to scale the colour intensity. */
const peakTokens = computed(() => {
  const days = activity.value?.days || []
  return days.reduce((max, day) => Math.max(max, day.tokens), 0)
})

const legendLevels = [0, 1, 2, 3, 4]

/** Map a token count onto one of the five colour buckets. */
function levelOf(tokens: number): number {
  if (tokens <= 0) return 0
  const peak = peakTokens.value
  if (peak <= 0) return 0
  // Quartiles of the peak keep the ramp readable when one day dominates.
  const ratio = tokens / peak
  if (ratio <= 0.25) return 1
  if (ratio <= 0.5) return 2
  if (ratio <= 0.75) return 3
  return 4
}

function levelClass(level: number): string {
  return `token-activity-level-${level}`
}

/** Local YYYY-MM-DD key for a Date. */
function dateKey(date: Date): string {
  const month = String(date.getMonth() + 1).padStart(2, '0')
  const day = String(date.getDate()).padStart(2, '0')
  return `${date.getFullYear()}-${month}-${day}`
}

interface HeatCell {
  key: string
  className: string
  title: string
}

interface HeatWeek {
  key: string
  cells: HeatCell[]
}

/**
 * Build the calendar grid. Weeks start on Monday and each column holds seven
 * days, matching the classic contribution-graph layout.
 */
const weeks = computed<HeatWeek[]>(() => {
  const response = activity.value
  if (!response) return []

  const byDate = new Map<string, TokenActivityDay>()
  for (const day of response.days) byDate.set(day.date, day)

  const start = new Date(`${response.start_date}T00:00:00`)
  const end = new Date(`${response.end_date}T00:00:00`)
  if (Number.isNaN(start.getTime()) || Number.isNaN(end.getTime())) return []

  // Monday-first offset: getDay() returns 0 for Sunday.
  const firstOffset = (start.getDay() + 6) % 7
  const cursor = new Date(start)
  cursor.setDate(cursor.getDate() - firstOffset)

  const result: HeatWeek[] = []
  const totalDays = Math.round((end.getTime() - start.getTime()) / 86400000) + firstOffset + 1
  const weekCount = Math.ceil(totalDays / 7)

  for (let w = 0; w < weekCount; w++) {
    const cells: HeatCell[] = []
    for (let d = 0; d < 7; d++) {
      const key = dateKey(cursor)
      const inRange = cursor >= start && cursor <= end
      const day = byDate.get(key)
      const tokens = day?.tokens || 0
      const level = inRange ? levelOf(tokens) : -1
      cells.push({
        key: `${key}-${d}`,
        className: level < 0 ? 'token-activity-empty' : levelClass(level),
        title: inRange ? `${key}: ${formatNumber(tokens)} ${t('dashboard.tokenActivity.tokensUnit')}` : '',
      })
      cursor.setDate(cursor.getDate() + 1)
    }
    result.push({ key: `w-${w}`, cells })
  }
  return result
})

/** Month captions above the grid; a label spans every column of that month. */
const monthLabels = computed(() => {
  const grid = weeks.value
  if (!grid.length) return []
  const labels: Array<{ key: string; label: string; width: number }> = []
  let currentMonth = -1
  let currentStart = 0
  grid.forEach((week, index) => {
    const date = new Date(`${week.cells[0].key.slice(0, 10)}T00:00:00`)
    const month = date.getMonth()
    if (month !== currentMonth) {
      if (currentMonth >= 0) {
        labels.push({
          key: `m-${currentMonth}`,
          label: monthName(currentMonth),
          width: Math.max(1, index - currentStart) * (cellSize + cellGap),
        })
      }
      currentMonth = month
      currentStart = index
    }
  })
  if (currentMonth >= 0) {
    labels.push({
      key: `m-${currentMonth}`,
      label: monthName(currentMonth),
      width: Math.max(1, grid.length - currentStart) * (cellSize + cellGap),
    })
  }
  return labels
})

function monthName(month: number): string {
  return new Date(2000, month, 1).toLocaleDateString(undefined, { month: 'short' })
}

async function load() {
  loading.value = true
  errorMessage.value = ''
  try {
    activity.value = await usageAPI.getTokenActivity(period.value)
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
.token-activity-level-0 { background: #e5e7eb; }
.token-activity-level-1 { background: #bfdbfe; }
.token-activity-level-2 { background: #93c5fd; }
.token-activity-level-3 { background: #60a5fa; }
.token-activity-level-4 { background: #2563eb; }
.token-activity-empty { background: transparent; }

.dark .token-activity-level-0 { background: #374151; }
.dark .token-activity-level-1 { background: #1e3a8a; }
.dark .token-activity-level-2 { background: #1d4ed8; }
.dark .token-activity-level-3 { background: #3b82f6; }
.dark .token-activity-level-4 { background: #93c5fd; }
</style>
