import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import AdminChannelStatusPanel from '@/features/channel-monitor-v2/AdminChannelStatusPanel.vue'

const { getMatrix, getDimensions, showError } = vi.hoisted(() => ({
  getMatrix: vi.fn(),
  getDimensions: vi.fn(),
  showError: vi.fn(),
}))

vi.mock('@/api/channelMonitorV2', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/channelMonitorV2')>()
  return { ...actual, getMatrix, getDimensions }
})

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    showError,
    showSuccess: vi.fn(),
    publicSettingsLoaded: true,
    fetchPublicSettings: vi.fn().mockResolvedValue(null),
  }),
}))

const { v2Mode } = vi.hoisted(() => ({ v2Mode: { value: true } }))

vi.mock('@/utils/featureFlags', () => ({
  isChannelMonitorV2Mode: () => v2Mode.value,
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({ t: (key: string, params?: Record<string, unknown>) =>
      params ? `${key}:${JSON.stringify(params)}` : key }),
  }
})

vi.mock('@/features/channel-monitor-v2/ChannelStatusCards.vue', () => ({
  default: { name: 'ChannelStatusCards', template: '<div data-testid="cards" />' },
}))

vi.mock('@/features/channel-monitor-v2/FilterMultiSelect.vue', () => ({
  default: { name: 'FilterMultiSelect', template: '<div />' },
}))

function mountPanel() {
  return mount(AdminChannelStatusPanel, {
    global: { stubs: { Icon: true } },
  })
}

describe('AdminChannelStatusPanel', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    v2Mode.value = true
    getDimensions.mockResolvedValue({ platforms: [], groups: [], models: [] })
    getMatrix.mockResolvedValue({
      coverage: { bucket_seconds: 300 },
      group_by: 'platform_group',
      items: [],
    })
  })

  it('requests the admin matrix endpoint with the admin scope flag', async () => {
    mountPanel()
    await flushPromises()

    expect(getMatrix).toHaveBeenCalled()
    const call = getMatrix.mock.calls[0]
    expect(call[2]).toBe(true)
    expect(call[1]).toBe('platform_group')
    expect(call[0]).toMatchObject({ range: '24h', platforms: [], groupIds: [], models: [] })
  })

  it('surfaces a readable error instead of an empty board when the request fails', async () => {
    getMatrix.mockRejectedValue(new Error('boom'))
    const wrapper = mountPanel()
    await flushPromises()

    expect(wrapper.find('[role="alert"]').exists()).toBe(true)
    expect(showError).toHaveBeenCalled()
  })

  it('does not call the admin matrix endpoint outside V2 passive mode', async () => {
    v2Mode.value = false
    const wrapper = mountPanel()
    await flushPromises()

    expect(getMatrix).not.toHaveBeenCalled()
    expect(getDimensions).not.toHaveBeenCalled()
    expect(wrapper.find('[data-testid="admin-channel-status-inactive"]').exists()).toBe(true)
  })

  it('hands the matrix rows to the channel status board', async () => {
    const wrapper = mountPanel()
    await flushPromises()

    // A successful (empty) matrix renders the board, which owns the empty state.
    expect(wrapper.find('[data-testid="cards"]').exists()).toBe(true)
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
  })
})
