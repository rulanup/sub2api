<template>
  <section class="card p-5 dark:!bg-dark-800" data-testid="token-activity">
    <header class="mb-3 flex flex-wrap items-start justify-between gap-3">
      <div class="min-w-0">
        <h2 class="text-sm font-semibold text-gray-900 dark:text-white">
          {{ t('dashboard.tokenActivity.title') }}
        </h2>
        <p class="mt-0.5 text-xs text-gray-500 dark:text-gray-400">{{ windowLabel }}</p>
      </div>
      <div class="flex flex-wrap items-center gap-1.5">
        <select
          v-model="range"
          class="h-8 rounded-md border border-gray-200 bg-white px-2 text-xs text-gray-700 dark:border-dark-700 dark:bg-dark-900 dark:text-gray-200"
          :aria-label="t('dashboard.tokenActivity.rangeLabel')"
        >
          <option v-for="option in rangeOptions" :key="option.value" :value="option.value">
            {{ option.label }}
          </option>
        </select>
        <input
          v-if="range === 'custom'"
          v-model="customStart"
          type="date"
          class="h-8 rounded-md border border-gray-200 bg-white px-2 text-xs dark:border-dark-700 dark:bg-dark-900"
        />
        <input
          v-if="range === 'custom'"
          v-model="customEnd"
          type="date"
          class="h-8 rounded-md border border-gray-200 bg-white px-2 text-xs dark:border-dark-700 dark:bg-dark-900"
        />
        <button type="button" class="btn btn-secondary btn-sm h-8 !px-2 text-xs" @click="goToday">
          {{ t('dashboard.tokenActivity.today') }}
        </button>
        <button type="button" class="btn btn-secondary btn-icon h-8 w-8" :aria-label="t('dashboard.tokenActivity.prev')" @click="shift(-1)">‹</button>
        <button type="button" class="btn btn-secondary btn-icon h-8 w-8" :aria-label="t('dashboard.tokenActivity.next')" @click="shift(1)">›</button>
      </div>
    </header>

    <div class="mb-3 grid grid-cols-2 gap-3 sm:grid-cols-4">
      <div v-for="stat in statCards" :key="stat.label" class="rounded-lg bg-gray-50 p-3 dark:bg-dark-900">
        <p class="text-xs text-gray-500 dark:text-gray-400">{{ stat.label }}</p>
        <p class="mt-1 text-lg font-semibold text-gray-900 dark:text-white">{{ stat.value }}</p>
      </div>
    </div>

    <div class="mb-3 flex flex-wrap items-center gap-2">
      <div class="tabs inline-flex flex-wrap" role="group" :aria-label="t('dashboard.tokenActivity.metricLabel')">
        <button
          v-for="option in metricOptions"
          :key="option.value"
          type="button"
          class="tab !px-2 !py-1 text-xs"
          :class="metric === option.value ? 'tab-active' : ''"
          @click="setMetric(option.value)"
        >
          {{ option.label }}
        </button>
      </div>
      <div class="tabs inline-flex flex-wrap" role="group" :aria-label="t('dashboard.tokenActivity.granularityLabel')">
        <button
          v-for="option in granularityOptions"
          :key="option.value"
          type="button"
          class="tab !px-2 !py-1 text-xs"
          :class="granularity === option.value ? 'tab-active' : ''"
          @click="setGranularity(option.value)"
        >
          {{ option.label }}
        </button>
      </div>
      <span class="ml-auto shrink-0 text-xs tabular-nums text-gray-500 dark:text-gray-400">
        {{ timezoneLabel }}
      </span>
    </div>

    <div v-if="loading" class="flex min-h-[140px] items-center justify-center text-sm text-gray-400">
      <LoadingSpinner size="sm" />
    </div>
    <div v-else-if="errorMessage" class="rounded-lg bg-red-50 p-3 text-sm text-red-600 dark:bg-red-950/40 dark:text-red-400" role="alert">
      {{ errorMessage }}
    </div>
    <div v-else-if="grid" class="overflow-x-auto">
      <div class="inline-block min-w-full">
        <div class="flex gap-1">
          <div class="flex flex-col gap-[2px] pr-1 pt-[18px]">
            <span
              v-for="(label, index) in grid.rowLabels"
              :key="index"
              class="text-xs leading-[14px] text-gray-400"
              :style="{ height: cellSize + 'px' }"
            >
              {{ label }}
            </span>
          </div>
          <div class="min-w-0 flex-1">
            <div class="mb-1 grid gap-[2px]" :style="columnTemplate">
              <span v-for="(label, index) in grid.colLabels" :key="index" class="truncate text-xs text-gray-400">
                {{ label }}
              </span>
            </div>
            <div class="grid gap-[2px]" :style="gridStyle" role="grid">
              <button
                v-for="cell in grid.cells"
                :key="cell.key"
                type="button"
                class="heatmap-cell rounded-sm"
                :class="cell.pad ? 'heatmap-cell--pad' : cell.state === 'future' ? 'heatmap-cell--future' : cell.state === 'cleared' ? 'heatmap-cell--cleared' : levelClass(cell.level)"
                :disabled="cell.pad"
                :aria-label="cell.label"
                @mouseenter="onEnter(cell, $event)"
                @mouseleave="onLeave"
                @focus="onEnter(cell, $event)"
                @blur="onLeave"
              ></button>
            </div>
          </div>
        </div>
      </div>
    </div>
    <div v-else class="flex min-h-[140px] items-center justify-center text-sm text-gray-400" data-testid="token-activity-empty">
      {{ t('dashboard.tokenActivity.empty') }}
    </div>

    <div class="mt-3 flex flex-wrap items-center justify-between gap-2 text-xs text-gray-500 dark:text-gray-400">
      <span>{{ rangeNote }}</span>
      <span class="flex items-center gap-1.5">
        <span>{{ t('dashboard.tokenActivity.legendLess') }}</span>
        <span v-for="level in legendLevels" :key="level" class="heatmap-legend rounded-sm" :class="levelClass(level)"></span>
        <span>{{ t('dashboard.tokenActivity.legendMore') }}</span>
      </span>
    </div>

    <div
      v-if="tooltip"
      class="heatmap-tooltip"
      role="tooltip"
      :style="{ left: tooltip.x + 'px', top: tooltip.y + 'px' }"
      data-testid="bucket-tooltip"
    >
      <p class="text-xs font-medium text-gray-900 dark:text-white">{{ tooltip.title }}</p>
      <p class="mt-0.5 text-xs text-gray-500 dark:text-gray-400">{{ tooltip.range }}</p>
      <dl class="mt-2 space-y-0.5 text-xs">
        <div v-for="row in tooltip.rows" :key="row.label" class="flex justify-between gap-6">
          <dt class="text-gray-500 dark:text-gray-400">{{ row.label }}</dt>
          <dd class="tabular-nums text-gray-800 dark:text-gray-100">{{ row.value }}</dd>
        </div>
      </dl>
    </div>
  </section>
</template>
<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import { usageAPI } from '@/api/usage'
import type { TokenActivityBucket, TokenActivityResponse } from '@/api/usage'
import { formatNumber } from '@/utils/format'

const props = withDefaults(defineProps<{ admin?: boolean }>(), { admin: false })

const { t } = useI18n()

type RangeKey = 'today' | 'yesterday' | '24h' | '7d' | '30d' | 'month' | '90d' | 'year' | '365d' | 'custom'
type Granularity = 'auto' | '1m' | '5m' | '15m' | '30m' | '1h' | '1d' | '1w' | '1M'
type Metric = 'tokens' | 'requests' | 'cost' | 'input' | 'output' | 'cache_read' | 'cache_write'

const METRIC_KEY = 'sub2api-token-activity-metric'
const GRANULARITY_KEY = 'sub2api-token-activity-granularity'

const range = ref<RangeKey>('year')
const customStart = ref('')
const customEnd = ref('')
const granularity = ref<Granularity>(readGranularity())
const metric = ref<Metric>(readMetric())
const nowRef = ref(new Date())

function readMetric(): Metric {
  try {
    const saved = localStorage.getItem(METRIC_KEY)
    if (['tokens', 'requests', 'cost', 'input', 'output', 'cache_read', 'cache_write'].includes(saved || '')) {
      return saved as Metric
    }
  } catch { /* ignore */ }
  return 'tokens'
}

function readGranularity(): Granularity {
  try {
    const saved = localStorage.getItem(GRANULARITY_KEY)
    if (['auto', '1m', '5m', '15m', '30m', '1h', '1d', '1w', '1M'].includes(saved || '')) {
      return saved as Granularity
    }
  } catch { /* ignore */ }
  return 'auto'
}

function setMetric(next: Metric) {
  metric.value = next
  try { localStorage.setItem(METRIC_KEY, next) } catch { /* ignore */ }
}

function setGranularity(next: Granularity) {
  granularity.value = next
  try { localStorage.setItem(GRANULARITY_KEY, next) } catch { /* ignore */ }
}

const rangeOptions = computed(() => [
  { value: 'today' as RangeKey, label: t('dashboard.tokenActivity.ranges.today') },
  { value: 'yesterday' as RangeKey, label: t('dashboard.tokenActivity.ranges.yesterday') },
  { value: '24h' as RangeKey, label: t('dashboard.tokenActivity.ranges.24h') },
  { value: '7d' as RangeKey, label: t('dashboard.tokenActivity.ranges.7d') },
  { value: '30d' as RangeKey, label: t('dashboard.tokenActivity.ranges.30d') },
  { value: 'month' as RangeKey, label: t('dashboard.tokenActivity.ranges.month') },
  { value: '90d' as RangeKey, label: t('dashboard.tokenActivity.ranges.90d') },
  { value: 'year' as RangeKey, label: t('dashboard.tokenActivity.ranges.year') },
  { value: '365d' as RangeKey, label: t('dashboard.tokenActivity.ranges.365d') },
  { value: 'custom' as RangeKey, label: t('dashboard.tokenActivity.ranges.custom') },
])

const metricOptions = computed(() => [
  { value: 'tokens' as Metric, label: t('dashboard.tokenActivity.metrics.tokens') },
  { value: 'requests' as Metric, label: t('dashboard.tokenActivity.metrics.requests') },
  { value: 'cost' as Metric, label: t('dashboard.tokenActivity.metrics.cost') },
  { value: 'input' as Metric, label: t('dashboard.tokenActivity.metrics.input') },
  { value: 'output' as Metric, label: t('dashboard.tokenActivity.metrics.output') },
  { value: 'cache_read' as Metric, label: t('dashboard.tokenActivity.metrics.cacheRead') },
  { value: 'cache_write' as Metric, label: t('dashboard.tokenActivity.metrics.cacheWrite') },
])

const granularityOptions = computed(() => [
  { value: 'auto' as Granularity, label: t('dashboard.tokenActivity.granularities.auto') },
  { value: '1m' as Granularity, label: '1m' },
  { value: '5m' as Granularity, label: '5m' },
  { value: '15m' as Granularity, label: '15m' },
  { value: '30m' as Granularity, label: '30m' },
  { value: '1h' as Granularity, label: '1h' },
  { value: '1d' as Granularity, label: '1d' },
  { value: '1w' as Granularity, label: '1w' },
  { value: '1M' as Granularity, label: '1M' },
])

const DAY = 86400000

const windowRange = computed<{ start: Date; end: Date }>(() => {
  const n = nowRef.value
  const sod = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate())
  // Rolling ranges snap to local midnight so day buckets line up with the
  // calendar and streaks stay correct.
  const rollingDays = (days: number) => {
    const end = new Date(sod(n).getTime() + DAY)
    return { start: new Date(end.getTime() - days * DAY), end }
  }
  switch (range.value) {
    case 'today': {
      const s = sod(n)
      return { start: s, end: new Date(s.getTime() + DAY) }
    }
    case 'yesterday': {
      const s = sod(n)
      return { start: new Date(s.getTime() - DAY), end: s }
    }
    case '24h':
      return { start: new Date(n.getTime() - DAY), end: n }
    case '7d':
      return rollingDays(7)
    case '30d':
      return rollingDays(30)
    case 'month':
      return { start: new Date(n.getFullYear(), n.getMonth(), 1), end: new Date(n.getFullYear(), n.getMonth() + 1, 1) }
    case '90d':
      return rollingDays(90)
    case 'year':
      return { start: new Date(n.getFullYear(), 0, 1), end: new Date(n.getFullYear() + 1, 0, 1) }
    case '365d':
      return rollingDays(365)
    default: {
      const s = customStart.value ? new Date(customStart.value + 'T00:00:00') : sod(n)
      const e = customEnd.value ? new Date(customEnd.value + 'T00:00:00') : sod(n)
      return { start: s, end: new Date(e.getTime() + DAY) }
    }
  }
})

function shift(direction: number) {
  const w = windowRange.value
  const span = w.end.getTime() - w.start.getTime()
  nowRef.value = new Date(nowRef.value.getTime() + direction * span)
}

function goToday() {
  nowRef.value = new Date()
}

const pad2 = (n: number) => String(n).padStart(2, '0')

const windowLabel = computed(() => {
  const w = windowRange.value
  const fmt = (d: Date) => `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}`
  return `${fmt(w.start)} – ${fmt(w.end)}`
})

const timezoneLabel = computed(() => {
  const offset = -new Date().getTimezoneOffset()
  const sign = offset >= 0 ? '+' : '-'
  const abs = Math.abs(offset)
  return `UTC${sign}${Math.floor(abs / 60)}:${pad2(abs % 60)}`
})

const rangeNote = computed(() => {
  const w = windowRange.value
  const span = w.end.getTime() - w.start.getTime()
  const days = Math.round(span / DAY)
  return t('dashboard.tokenActivity.rangeNote', { days })
})

const activity = ref<TokenActivityResponse | null>(null)
const loading = ref(false)
const errorMessage = ref('')

let controller: AbortController | null = null
let seq = 0

async function load() {
  controller?.abort()
  const ctrl = new AbortController()
  controller = ctrl
  const id = ++seq
  loading.value = true
  errorMessage.value = ''
  try {
    const w = windowRange.value
    const params: { start_time: string; end_time: string; granularity: string; slots?: number } = {
      start_time: w.start.toISOString(),
      end_time: w.end.toISOString(),
      granularity: granularity.value,
    }
    // A custom window defaults to the classic 371-slot grid (53 weeks x 7 days).
    if (granularity.value === 'auto' && range.value === 'custom') {
      params.slots = 371
    }
    const resp = await usageAPI.getTokenActivity(params, props.admin)
    if (id !== seq) return
    activity.value = resp
  } catch (error) {
    if ((error as { name?: string }).name === 'CanceledError') return
    errorMessage.value = t('dashboard.tokenActivity.loadFailed')
  } finally {
    if (id === seq) loading.value = false
  }
}

function metricValue(bucket: TokenActivityBucket, m: Metric): number {
  switch (m) {
    case 'requests':
      return bucket.requests
    case 'cost':
      return bucket.cost
    case 'input':
      return bucket.input_tokens
    case 'output':
      return bucket.output_tokens
    case 'cache_read':
      return bucket.cache_read_tokens
    case 'cache_write':
      return bucket.cache_write_tokens
    default:
      return bucket.total_tokens
  }
}

type CellState = 'data' | 'zero' | 'future' | 'cleared'

interface HeatCell {
  key: string
  level: number
  label: string
  bucket: TokenActivityBucket | null
  pad?: boolean
  state?: CellState
}

interface GridModel {
  rows: number
  cols: number
  cells: HeatCell[]
  rowLabels: string[]
  colLabels: string[]
}

const grid = computed<GridModel | null>(() => {
  const resp = activity.value
  if (!resp || !resp.slots) return null

  const start = new Date(resp.start_time)
  const end = new Date(resp.end_time)
  const spanMs = end.getTime() - start.getTime()
  const slots = resp.slots

  const byIndex = new Map<number, TokenActivityBucket>()
  for (const bucket of resp.buckets) byIndex.set(bucket.index, bucket)

  let max = 0
  for (const bucket of resp.buckets) max = Math.max(max, metricValue(bucket, metric.value))

  // Log-normalised ramp: a single extreme peak must not flatten every other
  // cell to the same colour.
  const levelOf = (value: number) => {
    if (value <= 0 || max <= 0) return 0
    const ratio = Math.log1p(value) / Math.log1p(max)
    return Math.min(5, Math.max(1, Math.ceil(ratio * 5)))
  }

  // Usage rows older than the retention window have been pruned; distinguish
  // them from a genuine zero so the grid never lies about missing history.
  const retentionCutoff = Date.now() - 90 * DAY
  const nowMs = Date.now()

  const makeCell = (index: number): HeatCell => {
    const bucket = byIndex.get(index) || null
    const value = bucket ? metricValue(bucket, metric.value) : 0
    const at = new Date(start.getTime() + index * resp.bucket_seconds * 1000)
    const label = `${at.getFullYear()}-${pad2(at.getMonth() + 1)}-${pad2(at.getDate())} ${pad2(at.getHours())}:${pad2(at.getMinutes())}`
    let state: CellState = 'zero'
    if (bucket) state = 'data'
    else if (at.getTime() > nowMs) state = 'future'
    else if (at.getTime() < retentionCutoff) state = 'cleared'
    return { key: `c-${index}`, level: levelOf(value), label, bucket, state }
  }

  // Single-day layout: columns are hours, rows are sub-hour slots.
  if (spanMs <= DAY + 1000 && slots >= 24) {
    const rows = Math.max(1, Math.round(slots / 24))
    const cells: HeatCell[] = []
    for (let r = 0; r < rows; r++) {
      for (let c = 0; c < 24; c++) {
        cells.push(makeCell(c * rows + r))
      }
    }
    return {
      rows,
      cols: 24,
      cells,
      rowLabels: Array.from({ length: rows }, (_, r) => pad2(Math.floor((r * 60) / rows))),
      colLabels: Array.from({ length: 24 }, (_, c) => pad2(c)),
    }
  }

  // Week layout: columns are hours, rows are days.
  if (spanMs <= 8 * DAY && slots >= 24) {
    const rows = Math.max(1, Math.min(7, Math.round(slots / 24)))
    const cells: HeatCell[] = []
    for (let r = 0; r < rows; r++) {
      for (let c = 0; c < 24; c++) {
        cells.push(makeCell(r * 24 + c))
      }
    }
    return {
      rows,
      cols: 24,
      cells,
      rowLabels: Array.from({ length: rows }, (_, r) => {
        const at = new Date(start.getTime() + r * DAY)
        return `${t('dashboard.tokenActivity.weekdays.short')} ${pad2(at.getMonth() + 1)}/${pad2(at.getDate())}`
      }),
      colLabels: Array.from({ length: 24 }, (_, c) => pad2(c)),
    }
  }

  // Month / year / custom layout: 7 rows (Mon..Sun), one column per week,
  // aligned to the weekday of the first slot so every date lands on its own
  // weekday row (GitHub contribution-graph layout).
  const firstWeekday = (start.getDay() + 6) % 7
  const total = firstWeekday + slots
  const cols = Math.max(1, Math.ceil(total / 7))
  const cells: HeatCell[] = []
  for (let r = 0; r < 7; r++) {
    for (let c = 0; c < cols; c++) {
      const index = c * 7 + r - firstWeekday
      if (index < 0 || index >= slots) {
        cells.push({ key: `pad-${r}-${c}`, level: 0, label: '', bucket: null, pad: true })
      } else {
        cells.push(makeCell(index))
      }
    }
  }
  // Month captions: show a label on the first column of each month.
  let lastMonth = -1
  const colLabels = Array.from({ length: cols }, (_, c) => {
    const at = new Date(start.getTime() + (c * 7 - firstWeekday) * DAY)
    const month = at.getMonth()
    if (month === lastMonth) return ''
    lastMonth = month
    return String(month + 1)
  })
  return {
    rows: 7,
    cols,
    cells,
    rowLabels: ['一', '二', '三', '四', '五', '六', '日'],
    colLabels,
  }
})

const gridStyle = computed(() => ({
  gridTemplateColumns: `repeat(${grid.value?.cols || 1}, minmax(0, 1fr))`,
  // Never squeeze a 53-week grid into a phone width: keep a readable minimum
  // column size and let the container scroll horizontally instead.
  minWidth: `${(grid.value?.cols || 1) * 12}px`,
}))
const columnTemplate = computed(() => ({
  gridTemplateColumns: `repeat(${grid.value?.cols || 1}, minmax(0, 1fr))`,
}))
const cellSize = 14
const legendLevels = [0, 1, 2, 3, 4, 5]

function levelClass(level: number): string {
  return `token-activity-level-${level}`
}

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

interface TooltipState {
  x: number
  y: number
  title: string
  range: string
  rows: Array<{ label: string; value: string }>
}

const tooltip = ref<TooltipState | null>(null)

function fmtClock(d: Date): string {
  return `${pad2(d.getHours())}:${pad2(d.getMinutes())}`
}

function onEnter(cell: HeatCell, event: Event) {
  if (cell.pad || !cell.bucket) {
    tooltip.value = null
    return
  }
  const bucket = cell.bucket
  const at = new Date(bucket.start_time)
  const to = new Date(bucket.end_time)
  const point = event as MouseEvent
  tooltip.value = {
    x: (point.clientX ?? 0) + 14,
    y: Math.max(8, (point.clientY ?? 0) - 8),
    title: `${at.getFullYear()}-${pad2(at.getMonth() + 1)}-${pad2(at.getDate())}`,
    range: `${fmtClock(at)} – ${fmtClock(to)} ${timezoneLabel.value}`,
    rows: [
      { label: t('dashboard.tokenActivity.metrics.tokens'), value: formatNumber(bucket.total_tokens) },
      { label: t('dashboard.tokenActivity.metrics.input'), value: formatNumber(bucket.input_tokens) },
      { label: t('dashboard.tokenActivity.metrics.output'), value: formatNumber(bucket.output_tokens) },
      { label: t('dashboard.tokenActivity.metrics.cacheRead'), value: formatNumber(bucket.cache_read_tokens) },
      { label: t('dashboard.tokenActivity.metrics.cacheWrite'), value: formatNumber(bucket.cache_write_tokens) },
      { label: t('dashboard.tokenActivity.metrics.requests'), value: formatNumber(bucket.requests) },
      { label: t('dashboard.tokenActivity.metrics.cost'), value: bucket.cost.toFixed(4) },
    ],
  }
}

function onLeave() {
  tooltip.value = null
}

watch([range, customStart, customEnd, granularity], () => {
  void load()
})

onMounted(() => {
  void load()
})

onBeforeUnmount(() => {
  controller?.abort()
})
</script>

<style scoped>
.heatmap-cell {
  width: 100%;
  aspect-ratio: 1;
  max-width: 16px;
  min-width: 4px;
  border: none;
  padding: 0;
  cursor: pointer;
}
.heatmap-cell--pad,
.heatmap-cell--future {
  background: transparent;
  cursor: default;
  pointer-events: none;
}
.heatmap-cell--cleared {
  background: #f3f4f6;
  opacity: 0.55;
}
:global(.dark) .heatmap-cell--cleared {
  background: #1f2937;
}
.heatmap-cell:hover,
.heatmap-cell:focus-visible {
  outline: 2px solid rgb(var(--color-primary-500, 99 102 241) / 0.55);
  outline-offset: 1px;
}
.heatmap-legend {
  width: 10px;
  height: 10px;
}
.token-activity-level-0 { background: #e5e7eb; }
.token-activity-level-1 { background: #dbeafe; }
.token-activity-level-2 { background: #93c5fd; }
.token-activity-level-3 { background: #60a5fa; }
.token-activity-level-4 { background: #3b82f6; }
.token-activity-level-5 { background: #1d4ed8; }

:global(.dark) .token-activity-level-0 { background: #374151; }
:global(.dark) .token-activity-level-1 { background: #1e3a8a; }
:global(.dark) .token-activity-level-2 { background: #1d4ed8; }
:global(.dark) .token-activity-level-3 { background: #2563eb; }
:global(.dark) .token-activity-level-4 { background: #3b82f6; }
:global(.dark) .token-activity-level-5 { background: #60a5fa; }

.heatmap-tooltip {
  position: fixed;
  z-index: 50;
  border-radius: 8px;
  border: 1px solid #e5e7eb;
  background: #fff;
  padding: 8px 10px;
  box-shadow: 0 6px 20px rgb(0 0 0 / 0.12);
  pointer-events: none;
  max-width: 260px;
}
:global(.dark) .heatmap-tooltip {
  border-color: #374151;
  background: #1f2937;
}
</style>
