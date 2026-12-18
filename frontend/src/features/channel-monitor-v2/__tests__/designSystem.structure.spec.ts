/**
 * Structure contracts: channel-monitor-v2 + studio shells must use project
 * design-system utility classes rather than isolated flat RGB skins.
 */
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'

const root = resolve(__dirname, '../../..')

function read(rel: string) {
  return readFileSync(resolve(root, rel), 'utf8')
}

describe('channel-monitor-v2 design system structure', () => {
  it('user ChannelStatus V2 shell is a channel status board built from design-system utilities', () => {
    const src = read('views/user/ChannelStatusV2View.vue')
    // The V2 shell is the channel status board itself.
    expect(src).toContain('ChannelStatusCards')
    expect(src).toContain('class="card')
    expect(src).toContain('btn btn-secondary')
    expect(src).toContain('class="tab')
    expect(src).toContain('tab-active')
    // Product surfaces use restrained radius and micro-borders.
    expect(src).not.toContain('rounded-3xl')
    expect(src).not.toContain('ring-1 ring-gray-900/5')
    // The board is the whole page: no KPI strip, no trend chart, no dimension tabs.
    expect(src).not.toContain('MonitorTrendChart')
    expect(src).not.toContain('RelayPulseMatrix')
    expect(src).not.toContain('trendView')
    expect(src).not.toContain('summaryAria')
    // No page-level fixed min-width that forces viewport horizontal scroll
    expect(src).not.toMatch(/min-width:\s*980px/)
    expect(src).not.toMatch(/min-w-\[980px\]/)
    // The time range switch stays available.
    expect(src).toContain("'90m'")
    expect(src).toContain("'30d'")
    expect(src).toContain("'platform_group'")
  })

  it('RelayPulseMatrix uses card chrome, matrix scroll, and hover tooltips (no click modal)', () => {
    const src = read('features/channel-monitor-v2/RelayPulseMatrix.vue')
    expect(src).toContain('class="card')
    expect(src).toContain('card-header')
    expect(src).toContain('card-body')
    expect(src).toContain('matrix-scroll')
    expect(src).toMatch(/max-h-\[min\(42vh/)
    expect(src).toContain('overflow-auto')
    expect(src).toContain('pulse-tooltip')
    expect(src).not.toContain('rounded-3xl')
    expect(src).not.toContain('ring-1 ring-gray-900/5')
    expect(src).toContain('rounded-lg')
    expect(src).toContain('border-gray-200')
    expect(src).not.toContain('modal-overlay')
    expect(src).not.toContain('modal-content')
  })

  it('MetricCell uses stat-card utility', () => {
    const src = read('features/channel-monitor-v2/MetricCell.vue')
    expect(src).toContain('stat-card')
    expect(src).toContain('stat-label')
    expect(src).toContain('stat-value')
    expect(src).not.toContain('rounded-3xl')
    expect(src).toContain('rounded-lg')
  })

  it('MonitorTrendChart uses Ops chart shell tokens', () => {
    const src = read('features/channel-monitor-v2/MonitorTrendChart.vue')
    expect(src).toContain('class="card')
    expect(src).not.toContain('rounded-3xl')
    expect(src).not.toContain('ring-1 ring-gray-900/5')
    expect(src).toContain('rounded-lg')
    expect(src).toContain('border-gray-200')
    expect(src).toContain('EmptyState')
    expect(src).toContain('min-h-[360px]')
  })

  it('FilterMultiSelect uses restrained input chrome and dropdown utility', () => {
    const src = read('features/channel-monitor-v2/FilterMultiSelect.vue')
    expect(src).not.toContain('rounded-xl')
    expect(src).toContain('rounded-lg')
    expect(src).toContain('dropdown')
    expect(src).toContain('dropdown-item')
  })

  it('channel monitor V2 avoids sub-12px visible text', () => {
    const files = [
      'views/user/ChannelStatusV2View.vue',
      'features/channel-monitor-v2/MetricCell.vue',
      'features/channel-monitor-v2/MonitorSettingsPanel.vue',
      'features/channel-monitor-v2/MonitorTrendChart.vue',
      'features/channel-monitor-v2/RelayPulseMatrix.vue',
      'features/channel-monitor-v2/FilterMultiSelect.vue',
      'features/channel-monitor-v2/ChannelStatusCards.vue',
    ]

    for (const file of files) {
      expect(read(file), file).not.toMatch(/text-\[(?:9|10|11)px\]/)
    }
  })

  it('MonitorSettingsPanel uses page-header, card, btn-primary, tabs', () => {
    const src = read('features/channel-monitor-v2/MonitorSettingsPanel.vue')
    expect(src).toContain('page-header')
    expect(src).toContain('btn btn-primary')
    expect(src).toContain('class="card')
    expect(src).toContain('tab-active')
    expect(src).toMatch(/max-h-\[min\(40vh/)
  })

  it('admin ChannelMonitorView V2 tab chrome uses project tabs', () => {
    const src = read('views/admin/ChannelMonitorView.vue')
    expect(src).toContain('page-header')
    expect(src).toContain('page-title')
    expect(src).toContain('class="tabs')
    expect(src).toContain('tab-active')
    expect(src).toContain('MonitorSettingsPanel')
  })
})
