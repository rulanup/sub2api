<template>
  <div class="space-y-4">
    <div class="card p-4 dark:!bg-dark-800">
      <div class="flex flex-wrap items-center gap-2">
        <div class="tabs inline-flex shrink-0" role="group" :aria-label="t('channelMonitorV2.timeRange')">
          <button
            v-for="option in rangeOptions"
            :key="option.value"
            type="button"
            class="tab !px-2 !py-1 text-xs"
            :class="range === option.value ? 'tab-active' : ''"
            @click="range = option.value"
          >
            {{ option.label }}
          </button>
        </div>
        <span class="mx-0.5 hidden h-5 w-px shrink-0 bg-gray-200 dark:border-dark-700 sm:block" aria-hidden="true"></span>
        <FilterMultiSelect
          v-model="selectedPlatforms"
          compact
          :label="t('channelMonitorV2.filters.platform')"
          :all-label="t('channelMonitorV2.filters.allPlatforms')"
          :options="platformOptions"
        />
        <FilterMultiSelect
          v-model="selectedGroupIds"
          compact
          :label="t('channelMonitorV2.filters.group')"
          :all-label="t('channelMonitorV2.filters.allGroups')"
          :options="groupOptions"
        />
        <button
          type="button"
          class="btn btn-ghost btn-sm shrink-0 !px-2 !py-1 text-xs"
          :disabled="!hasDimensionFilter"
          @click="clearDimensionFilters"
        >
          {{ t('channelMonitorV2.clearFilters') }}
        </button>
        <button
          type="button"
          class="btn btn-secondary btn-icon ml-auto h-8 w-8 shrink-0"
          :title="t('common.refresh')"
          :disabled="loading"
          @click="reload"
        >
          <Icon name="refresh" size="sm" :class="loading ? 'animate-spin' : ''" />
        </button>
      </div>
    </div>

    <div v-if="errorMessage" class="card p-4 text-sm text-red-600 dark:text-red-400" role="alert">
      {{ errorMessage }}
    </div>

    <div v-else-if="loading && !matrix" class="card flex min-h-[320px] items-center justify-center text-sm text-gray-400">
      <span class="animate-pulse">{{ t('common.loading') }}</span>
    </div>

    <ChannelStatusCards
      v-else-if="matrix"
      :rows="matrixRows"
      :health-mode="healthMode"
      :group-by="groupBy"
      :bucket-seconds="matrix.coverage.bucket_seconds"
    />

    <div
      v-else
      class="card flex min-h-[320px] items-center justify-center text-sm text-gray-400"
    >
      {{ t('channelMonitorV2.cards.emptyTitle') }}
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import ChannelStatusCards from '@/features/channel-monitor-v2/ChannelStatusCards.vue'
import FilterMultiSelect from '@/features/channel-monitor-v2/FilterMultiSelect.vue'
import * as api from '@/api/channelMonitorV2'
import type {
  MonitorDimensions,
  MonitorFilter,
  MonitorMatrixGroupBy,
  MonitorMatrixResponse,
  MonitorMatrixRow,
  MonitorRange,
} from '@/api/channelMonitorV2'
import { extractApiErrorMessage } from '@/utils/apiError'
import { useAppStore } from '@/stores/app'

/** Mirrors the option shape accepted by FilterMultiSelect. */
interface SelectOption {
  value: string
  label: string
  count?: number
}

const { t } = useI18n()
const appStore = useAppStore()

const range = ref<MonitorRange>('24h')
const selectedPlatforms = ref<string[]>([])
const selectedGroupIds = ref<string[]>([])
const healthMode = ref<'overall' | 'success' | 'ttft' | 'cache'>('overall')
const groupBy = ref<MonitorMatrixGroupBy>('platform_group')

const dimensions = ref<MonitorDimensions | null>(null)
const matrix = ref<MonitorMatrixResponse | null>(null)
const loading = ref(false)
const errorMessage = ref('')

let abortController: AbortController | null = null

const rangeOptions = computed(() => [
  { value: '90m' as MonitorRange, label: t('channelMonitorV2.ranges.90m') },
  { value: '24h' as MonitorRange, label: t('channelMonitorV2.ranges.24h') },
  { value: '7d' as MonitorRange, label: t('channelMonitorV2.ranges.7d') },
  { value: '30d' as MonitorRange, label: t('channelMonitorV2.ranges.30d') },
])

const platformOptions = computed<SelectOption[]>(() =>
  (dimensions.value?.platforms || []).map((item) => ({ value: item.value, label: item.label })),
)

const groupOptions = computed<SelectOption[]>(() =>
  (dimensions.value?.groups || []).map((item) => ({ value: String(item.id), label: item.name })),
)

const hasDimensionFilter = computed(
  () => selectedPlatforms.value.length > 0 || selectedGroupIds.value.length > 0,
)

const filter = computed<MonitorFilter>(() => ({
  range: range.value,
  platforms: selectedPlatforms.value,
  groupIds: selectedGroupIds.value.map((id) => Number(id)),
  models: [],
}))

const matrixRows = computed<MonitorMatrixRow[]>(() => {
  const items = matrix.value?.items || []
  return items.filter((row) => row.group_id != null && Number(row.group_id) > 0)
})

function clearDimensionFilters() {
  selectedPlatforms.value = []
  selectedGroupIds.value = []
}

async function reload() {
  abortController?.abort()
  const ctrl = new AbortController()
  abortController = ctrl
  loading.value = true
  errorMessage.value = ''
  try {
    const res = await api.getMatrix(filter.value, groupBy.value, true, ctrl.signal)
    if (ctrl.signal.aborted || abortController !== ctrl) return
    matrix.value = res
  } catch (err: unknown) {
    if (ctrl.signal.aborted) return
    errorMessage.value = extractApiErrorMessage(err, t('channelMonitorV2.loadFailed'))
    appStore.showError(errorMessage.value)
  } finally {
    if (abortController === ctrl) {
      loading.value = false
      abortController = null
    }
  }
}

async function loadDimensions() {
  try {
    dimensions.value = await api.getDimensions(
      { range: range.value, platforms: [], groupIds: [], models: [] },
      true,
    )
  } catch {
    dimensions.value = null
  }
}

watch([range, selectedPlatforms, selectedGroupIds], () => {
  void reload()
})

onMounted(() => {
  void loadDimensions()
  void reload()
})

onUnmounted(() => {
  abortController?.abort()
})
</script>