import { defineComponent } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import ChannelMonitorView from '@/views/admin/ChannelMonitorView.vue'

const { listMonitors, getMatrix, getDimensions } = vi.hoisted(() => ({
  listMonitors: vi.fn(),
  getMatrix: vi.fn(),
  getDimensions: vi.fn(),
}))

vi.mock('@/utils/featureFlags', () => ({
  isChannelMonitorV1Mode: () => false,
  isChannelMonitorV2Mode: () => true,
  getChannelMonitorMode: () => 'v2' as const,
}))

vi.mock('@/features/channel-monitor-v2/MonitorSettingsPanel.vue', () => ({
  default: { name: 'MonitorSettingsPanel', template: '<div data-testid="v2-settings" />' },
}))

vi.mock('@/features/channel-monitor-v2/AdminChannelStatusPanel.vue', () => ({
  default: { name: 'AdminChannelStatusPanel', template: '<div data-testid="admin-channel-status" />' },
}))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    channelMonitor: {
      list: listMonitors,
      duplicate: vi.fn(),
      update: vi.fn(),
      runNow: vi.fn(),
      del: vi.fn(),
    },
  },
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({ showSuccess: vi.fn(), showError: vi.fn() }),
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({ t: (key: string) => key }),
  }
})

vi.mock('@/api/channelMonitorV2', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/channelMonitorV2')>()
  return {
    ...actual,
    getMatrix,
    getDimensions,
  }
})

const RouterStub = defineComponent({
  template: '<div><slot /></div>',
})

function mountView() {
  return mount(ChannelMonitorView, {
    global: {
      stubs: {
        AppLayout: RouterStub,
        TablePageLayout: RouterStub,
        DataTable: RouterStub,
        Icon: true,
      },
    },
  })
}

describe('ChannelMonitorView V2 sub tabs', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    listMonitors.mockResolvedValue({ items: [] })
  })

  it('shows the aggregation config by default and offers a channel status sub tab', async () => {
    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.find('[data-testid="v2-settings"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="admin-channel-status"]').exists()).toBe(false)

    const buttons = wrapper.findAll('button')
    const channelTab = buttons.find((b) => b.text().includes('subTabChannels'))
    expect(channelTab).toBeTruthy()
    await channelTab!.trigger('click')

    expect(wrapper.find('[data-testid="admin-channel-status"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="v2-settings"]').exists()).toBe(false)
  })

  it('keeps the V1 history tab free of the V2 sub tabs', async () => {
    const wrapper = mountView()
    await flushPromises()

    const legacyTab = wrapper.findAll('button').find((b) => b.text().includes('tabV1History'))
    expect(legacyTab).toBeTruthy()
    await legacyTab!.trigger('click')

    expect(wrapper.find('[data-testid="v2-settings"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="admin-channel-status"]').exists()).toBe(false)
  })
})
