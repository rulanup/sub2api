import { defineComponent } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import ChannelMonitorView from '@/views/admin/ChannelMonitorView.vue'

// 管理端 V2 tab 的两个子视图（「配置」与「渠道状态」）接入验证：
// 子视图切换、筛选参数传给 getMatrix、非 v2 模式不请求、请求失败提示。

const { listMonitors, getMatrix, getDimensions, showError } = vi.hoisted(() => ({
  listMonitors: vi.fn(),
  getMatrix: vi.fn(),
  getDimensions: vi.fn(),
  showError: vi.fn(),
}))

/** 开关式 feature flag mock：测试内切换 v1/v2 模式。 */
const { flagState } = vi.hoisted(() => ({
  flagState: { v2: true },
}))

vi.mock('@/utils/featureFlags', () => ({
  isChannelMonitorV1Mode: () => !flagState.v2,
  isChannelMonitorV2Mode: () => flagState.v2,
  getChannelMonitorMode: () => (flagState.v2 ? 'v2' : 'v1') as 'v1' | 'v2',
}))

vi.mock('@/features/channel-monitor-v2/MonitorSettingsPanel.vue', () => ({
  default: { name: 'MonitorSettingsPanel', template: '<div data-testid="v2-settings" />' },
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
  useAppStore: () => ({
    showSuccess: vi.fn(),
    showError,
    publicSettingsLoaded: true,
    fetchPublicSettings: vi.fn().mockResolvedValue(null),
  }),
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
  return { ...actual, getMatrix, getDimensions }
})

const LayoutStub = defineComponent({
  template: '<div><slot /></div>',
})

function mountView() {
  return mount(ChannelMonitorView, {
    global: {
      stubs: {
        AppLayout: LayoutStub,
        TablePageLayout: LayoutStub,
        DataTable: LayoutStub,
        Icon: true,
      },
    },
  })
}

/** 切到「渠道状态」子视图。 */
async function openChannelStatus(wrapper: ReturnType<typeof mountView>) {
  const tab = wrapper.findAll('button').find((b) => b.text().includes('subTabChannels'))
  expect(tab).toBeTruthy()
  await tab!.trigger('click')
  await flushPromises()
}

describe('ChannelMonitorView V2 sub views', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    flagState.v2 = true
    listMonitors.mockResolvedValue({ items: [] })
    getDimensions.mockResolvedValue({ platforms: [], groups: [], models: [] })
    getMatrix.mockResolvedValue({
      coverage: { bucket_seconds: 300 },
      group_by: 'platform_group',
      items: [],
    })
  })

  it('switches between the config and channel status sub views', async () => {
    const wrapper = mountView()
    await flushPromises()

    // 默认显示「配置」子视图。
    expect(wrapper.find('[data-testid="v2-settings"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="channel-status-cards"]').exists()).toBe(false)

    await openChannelStatus(wrapper)

    expect(wrapper.find('[data-testid="channel-status-cards"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="v2-settings"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it('passes the admin scope flag and the filter to getMatrix', async () => {
    const wrapper = mountView()
    await flushPromises()
    await openChannelStatus(wrapper)

    expect(getMatrix).toHaveBeenCalled()
    const [filter, groupBy, admin] = getMatrix.mock.calls[0]
    // 管理端固定 admin=true，可见全部分组（用户端受 AllowedGroupIDs 限制）。
    expect(admin).toBe(true)
    expect(groupBy).toBe('platform_group')
    expect(filter).toEqual({
      range: '24h',
      platforms: [],
      groupIds: [],
      models: [],
    })
    // 管理端不设置 restrict_groups 之类的额外限制字段。
    expect(Object.keys(filter).sort()).toEqual(['groupIds', 'models', 'platforms', 'range'])
    wrapper.unmount()
  })

  it('does not request the matrix outside V2 mode', async () => {
    flagState.v2 = false
    const wrapper = mountView()
    await flushPromises()

    // V1 mode opens the legacy tab by default; switch to the V2 tab first.
    const v2Tab = wrapper.findAll('button').find((b) => b.text().includes('tabV2'))
    expect(v2Tab).toBeTruthy()
    await v2Tab!.trigger('click')
    await flushPromises()
    await openChannelStatus(wrapper)

    expect(getMatrix).not.toHaveBeenCalled()
    expect(getDimensions).not.toHaveBeenCalled()
    // 非 v2 模式给出可读说明，而不是空白页。
    expect(wrapper.find('[data-testid="admin-channel-status-inactive"]').exists()).toBe(true)
    wrapper.unmount()
  })

  it('shows a readable error when the matrix request fails', async () => {
    getMatrix.mockRejectedValue(new Error('boom'))
    const wrapper = mountView()
    await flushPromises()
    await openChannelStatus(wrapper)

    const alert = wrapper.find('[role="alert"]')
    expect(alert.exists()).toBe(true)
    expect(alert.text()).toContain('boom')
    expect(showError).toHaveBeenCalled()
    wrapper.unmount()
  })
})
