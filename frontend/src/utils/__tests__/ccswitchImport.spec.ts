import { describe, expect, it } from 'vitest'
import {
  CC_SWITCH_TARGETS_BY_PLATFORM,
  CC_SWITCH_USAGE_SCRIPT,
  GROK_CC_SWITCH_MODEL,
  OPENAI_CC_SWITCH_CODEX_MODEL,
  buildCcSwitchImportDeeplink,
  getCcSwitchTargets,
  normalizeCcSwitchRootUrl,
  resolveCcSwitchImportConfig,
  type CcSwitchAppType,
  type CcSwitchClientType
} from '@/utils/ccswitchImport'
import type { GroupPlatform } from '@/types'

function paramsFromDeeplink(deeplink: string): URLSearchParams {
  return new URLSearchParams(deeplink.split('?')[1] || '')
}

const baseInput = {
  baseUrl: 'https://api.example.com',
  providerName: 'Sub2API',
  apiKey: 'sk-test',
  usageScript: 'return true'
}

function decodeBase64Utf8(value: string): string {
  const bytes = Uint8Array.from(atob(value), (character) => character.charCodeAt(0))
  return new TextDecoder().decode(bytes)
}

describe('ccswitchImport defaults', () => {
  it('defaults OpenAI CC Switch imports to the current Codex model', () => {
    expect(OPENAI_CC_SWITCH_CODEX_MODEL).toBe('gpt-6.1-sol')
  })

  it('defaults Grok Build imports to the current Grok model', () => {
    expect(GROK_CC_SWITCH_MODEL).toBe('grok-4.5')
  })
})

function usageExtractor(): (response: Record<string, unknown>) => Record<string, unknown> {
  const definition = Function(`"use strict"; return ${CC_SWITCH_USAGE_SCRIPT}`)() as {
    extractor: (response: Record<string, unknown>) => Record<string, unknown>
  }
  return definition.extractor
}

describe('CC-Switch import targets', () => {
  it('defines the compatible target choices for every group platform', () => {
    expect(CC_SWITCH_TARGETS_BY_PLATFORM).toEqual({
      anthropic: ['claude'],
      openai: ['claude', 'codex', 'codex-http', 'codex-websocket', 'opencode'],
      gemini: ['gemini'],
      antigravity: ['claude', 'gemini'],
      grok: ['grokbuild', 'opencode'],
      composite: ['claude', 'codex-http', 'gemini']
    })
    expect(getCcSwitchTargets(null)).toEqual([])
    expect(getCcSwitchTargets('unsupported')).toEqual([])
  })

  it.each<{
    platform: GroupPlatform
    clientType: CcSwitchClientType
    app: CcSwitchAppType
    endpoint: string
    model?: string
    usageBaseUrl?: string
  }>([
    {
      platform: 'openai',
      clientType: 'claude',
      app: 'claude',
      endpoint: 'https://api.example.com/gateway'
    },
    {
      platform: 'openai',
      clientType: 'codex',
      app: 'codex',
      endpoint: 'https://api.example.com/gateway',
      model: OPENAI_CC_SWITCH_CODEX_MODEL
    },
    {
      platform: 'openai',
      clientType: 'codex-http',
      app: 'codex',
      endpoint: 'https://api.example.com/gateway',
      model: OPENAI_CC_SWITCH_CODEX_MODEL
    },
    {
      platform: 'openai',
      clientType: 'codex-websocket',
      app: 'codex',
      endpoint: 'https://api.example.com/gateway',
      model: OPENAI_CC_SWITCH_CODEX_MODEL
    },
    {
      platform: 'openai',
      clientType: 'opencode',
      app: 'opencode',
      endpoint: 'https://api.example.com/gateway/v1',
      model: OPENAI_CC_SWITCH_CODEX_MODEL,
      usageBaseUrl: 'https://api.example.com/gateway'
    },
    {
      platform: 'anthropic',
      clientType: 'claude',
      app: 'claude',
      endpoint: 'https://api.example.com/gateway'
    },
    {
      platform: 'gemini',
      clientType: 'gemini',
      app: 'gemini',
      endpoint: 'https://api.example.com/gateway'
    },
    {
      platform: 'antigravity',
      clientType: 'claude',
      app: 'claude',
      endpoint: 'https://api.example.com/gateway/antigravity'
    },
    {
      platform: 'antigravity',
      clientType: 'gemini',
      app: 'gemini',
      endpoint: 'https://api.example.com/gateway/antigravity'
    },
    {
      platform: 'grok',
      clientType: 'grokbuild',
      app: 'grokbuild',
      endpoint: 'https://api.example.com/gateway/v1',
      model: GROK_CC_SWITCH_MODEL,
      usageBaseUrl: 'https://api.example.com/gateway'
    },
    {
      platform: 'grok',
      clientType: 'opencode',
      app: 'opencode',
      endpoint: 'https://api.example.com/gateway/v1',
      model: GROK_CC_SWITCH_MODEL,
      usageBaseUrl: 'https://api.example.com/gateway'
    },
    {
      platform: 'composite',
      clientType: 'claude',
      app: 'claude',
      endpoint: 'https://api.example.com/gateway'
    },
    {
      platform: 'composite',
      clientType: 'gemini',
      app: 'gemini',
      endpoint: 'https://api.example.com/gateway'
    },
    {
      platform: 'composite',
      clientType: 'codex-http',
      app: 'codex',
      endpoint: 'https://api.example.com/gateway',
      model: OPENAI_CC_SWITCH_CODEX_MODEL
    }
  ])(
    'builds the exact $platform/$clientType contract',
    ({ platform, clientType, app, endpoint, model, usageBaseUrl }) => {
      const baseUrl = 'https://api.example.com/gateway/v1///'
      const config = resolveCcSwitchImportConfig(platform, clientType, baseUrl)
      expect(config).toEqual({
        app,
        endpoint,
        ...(model ? { model } : {}),
        ...(usageBaseUrl ? { usageBaseUrl } : {})
      })

      const params = paramsFromDeeplink(
        buildCcSwitchImportDeeplink({
          baseUrl,
          platform,
          clientType,
          providerName: 'Sub2API',
          apiKey: 'sk-test',
          usageScript: CC_SWITCH_USAGE_SCRIPT
        })
      )
      expect(params.get('resource')).toBe('provider')
      expect(params.get('app')).toBe(app)
      expect(params.get('homepage')).toBe('https://api.example.com/gateway')
      expect(params.get('endpoint')).toBe(endpoint)
      expect(params.get('model')).toBe(model ?? null)
      expect(params.get('usageBaseUrl')).toBe(usageBaseUrl ?? null)
      expect(params.get('usageEnabled')).toBe('true')
      expect(params.get('usageAutoInterval')).toBe('30')
      expect(params.get('configFormat')).toBe('json')
      expect(decodeBase64Utf8(params.get('usageScript') || '')).toBe(CC_SWITCH_USAGE_SCRIPT)

      if (app === 'codex') {
        // Upstream embeds a Codex config payload; global [features] stay with CC Switch.
        const payload = JSON.parse(atob(params.get('config') || '')) as { config: string }
        expect(payload.config).toContain(`base_url = "${endpoint}"`)
        expect(payload.config).toContain(`model = "${OPENAI_CC_SWITCH_CODEX_MODEL}"`)
        expect(payload.config.split('[model_providers.')[0]).toContain('web_search = "live"')
        expect(payload.config).toContain('requires_openai_auth = false')
        expect(payload.config).toContain('experimental_bearer_token = "sk-test"')
        expect(payload.config).toContain('"x-openai-actor-authorization" = "local-image-extension"')
        // Global feature choices are preserved by CC Switch, not imported per provider.
        expect(payload.config).not.toContain('[features]')
        // Only a pinned transport writes the flag; plain codex leaves it to CC Switch.
        if (clientType === 'codex-http') {
          expect(payload.config).toContain('\nsupports_websockets = false\n')
        } else if (clientType === 'codex-websocket') {
          expect(payload.config).toContain('\nsupports_websockets = true\n')
        } else {
          expect(payload.config).not.toContain('supports_websockets')
        }
      } else {
        expect(params.has('config')).toBe(false)
      }
    }
  )

  it('normalizes roots and trailing v1 segments without damaging path prefixes', () => {
    expect(normalizeCcSwitchRootUrl(' https://api.example.com/prefix/v1/// ')).toBe(
      'https://api.example.com/prefix'
    )
    expect(normalizeCcSwitchRootUrl('https://api.example.com///')).toBe('https://api.example.com')
  })

  it('encodes embedded Codex configuration as UTF-8 and escapes TOML strings', () => {
    const apiKey = 'sk-"test\\key余额'
    const params = paramsFromDeeplink(
      buildCcSwitchImportDeeplink({
        baseUrl: 'https://example.com/网关',
        platform: 'openai',
        clientType: 'codex',
        providerName: 'Sub2API',
        apiKey,
        usageScript: CC_SWITCH_USAGE_SCRIPT
      })
    )
    const bytes = Uint8Array.from(atob(params.get('config') || ''), (char) => char.charCodeAt(0))
    const payload = JSON.parse(new TextDecoder().decode(bytes)) as { config: string }
    const root = normalizeCcSwitchRootUrl('https://example.com/网关')
    expect(payload.config).toContain(`base_url = ${JSON.stringify(root)}`)
    expect(payload.config).toContain(`experimental_bearer_token = ${JSON.stringify(apiKey)}`)
    expect(params.get('apiKey')).toBe(apiKey)
  })

  it('imports composite keys as Codex over HTTP when Codex is chosen', () => {
    const params = paramsFromDeeplink(
      buildCcSwitchImportDeeplink({
        baseUrl: 'https://api.example.com/',
        platform: 'composite',
        clientType: 'codex-http',
        providerName: 'Sub2API',
        apiKey: 'sk-test',
        usageScript: CC_SWITCH_USAGE_SCRIPT
      })
    )

    expect(params.get('resource')).toBe('provider')
    expect(params.get('app')).toBe('codex')
    expect(params.get('endpoint')).toBe('https://api.example.com')
    expect(params.get('model')).toBe(OPENAI_CC_SWITCH_CODEX_MODEL)
    expect(params.get('configFormat')).toBe('json')
    const payload = JSON.parse(atob(params.get('config') || '')) as { config: string }
    expect(payload.config).toContain('base_url = "https://api.example.com"')
    expect(payload.config).toContain(`model = "${OPENAI_CC_SWITCH_CODEX_MODEL}"`)
    expect(payload.config).toContain('wire_api = "responses"')
    expect(payload.config).toContain('\nsupports_websockets = false\n')
    expect(payload.config).toContain('experimental_bearer_token = "sk-test"')
  })

  it('imports OpenAI keys over the WebSocket transport when it is chosen', () => {
    const params = paramsFromDeeplink(
      buildCcSwitchImportDeeplink({
        baseUrl: 'https://api.example.com/',
        platform: 'openai',
        clientType: 'codex-websocket',
        providerName: 'Sub2API',
        apiKey: 'sk-test',
        usageScript: CC_SWITCH_USAGE_SCRIPT
      })
    )

    expect(params.get('app')).toBe('codex')
    expect(params.get('endpoint')).toBe('https://api.example.com')
    const payload = JSON.parse(atob(params.get('config') || '')) as { config: string }
    expect(payload.config).toContain('\nsupports_websockets = true\n')
  })

  it('rejects incompatible and unsupported targets instead of falling back to Claude', () => {
    expect(resolveCcSwitchImportConfig('grok', 'claude', 'https://api.example.com')).toBeNull()
    expect(resolveCcSwitchImportConfig('openai', 'claude', 'https://api.example.com')).toEqual({
      app: 'claude',
      endpoint: 'https://api.example.com'
    })
    expect(resolveCcSwitchImportConfig('unsupported', 'claude', 'https://api.example.com')).toBeNull()
    expect(() =>
      buildCcSwitchImportDeeplink({
        baseUrl: 'https://api.example.com',
        platform: 'unsupported',
        clientType: 'claude',
        providerName: 'Sub2API',
        apiKey: 'sk-test',
        usageScript: 'return "UTF-8: \u4f59\u989d"'
      })
    ).toThrow('Unsupported CC-Switch import target')
  })
})

describe('CC-Switch usage script', () => {
  const extract = usageExtractor()

  it('returns quota totals and status fields', () => {
    expect(
      extract({
        mode: 'quota_limited',
        status: 'active',
        isValid: true,
        quota: { limit: 100, used: 35, remaining: 65, unit: 'USD' },
        expires_at: '2026-08-01T00:00:00Z'
      })
    ).toMatchObject({
      planName: 'API key quota',
      remaining: 65,
      total: 100,
      used: 35,
      unit: 'USD',
      isValid: true,
      extra: 'Expires: 2026-08-01T00:00:00Z'
    })
  })

  it('uses the minimum finite remaining value for rate-limit-only responses', () => {
    expect(
      extract({
        mode: 'quota_limited',
        isValid: true,
        rate_limits: [
          { window: '5h', limit: 20, used: 3, remaining: 17 },
          { window: '1d', limit: 10, used: 8, remaining: 2, reset_at: '2026-07-19T00:00:00Z' },
          { window: '7d', limit: 50, used: 5, remaining: Number.NaN }
        ]
      })
    ).toMatchObject({
      planName: 'API key rate limits',
      remaining: 2,
      total: 10,
      used: 8,
      extra: 'Resets: 2026-07-19T00:00:00Z'
    })
  })

  it('handles wallet balance and subscription response shapes', () => {
    expect(extract({ balance: 42.5, unit: 'USD' })).toMatchObject({
      planName: 'Wallet balance',
      remaining: 42.5
    })

    expect(
      extract({
        planName: 'Weekly plan',
        subscription: {
          daily_limit_usd: 20,
          daily_usage_usd: 5,
          weekly_limit_usd: 40,
          weekly_usage_usd: 37,
          monthly_limit_usd: null,
          monthly_usage_usd: 0,
          weekly_window_start: '2026-07-13T00:30:00+08:00'
        }
      })
    ).toMatchObject({
      planName: 'Weekly plan',
      remaining: 3,
      total: 40,
      used: 37,
      extra: 'Weekly window: 2026-07-13T00:30:00+08:00'
    })
  })

  it('returns a stable invalid result from API error fields', () => {
    expect(
      extract({ isValid: false, status: 'expired', error: { message: 'Key expired' } })
    ).toMatchObject({
      planName: 'Wallet balance',
      isValid: false,
      invalidMessage: 'Key expired'
    })
  })

  it('imports composite keys as Claude Code when Claude Code is chosen', () => {
    const params = paramsFromDeeplink(
      buildCcSwitchImportDeeplink({
        ...baseInput,
        platform: 'composite',
        clientType: 'claude'
      })
    )

    expect(params.get('app')).toBe('claude')
    expect(params.get('endpoint')).toBe(baseInput.baseUrl)
    expect(params.has('model')).toBe(false)
    expect(params.has('config')).toBe(false)
  })

  it('imports composite keys as Gemini CLI when Gemini CLI is chosen', () => {
    const params = paramsFromDeeplink(
      buildCcSwitchImportDeeplink({
        ...baseInput,
        platform: 'composite',
        clientType: 'gemini'
      })
    )

    expect(params.get('app')).toBe('gemini')
    expect(params.get('endpoint')).toBe(baseInput.baseUrl)
    expect(params.has('config')).toBe(false)
  })

  it('imports composite keys as Codex over HTTP when Codex is chosen', () => {
    const params = paramsFromDeeplink(
      buildCcSwitchImportDeeplink({
        ...baseInput,
        baseUrl: 'https://api.example.com/',
        platform: 'composite',
        clientType: 'codex-http'
      })
    )

    expect(params.get('app')).toBe('codex')
    expect(params.get('endpoint')).toBe('https://api.example.com')
    expect(params.get('model')).toBe(OPENAI_CC_SWITCH_CODEX_MODEL)
    const payload = JSON.parse(atob(params.get('config') || '')) as { config: string }
    expect(payload.config).toContain('base_url = "https://api.example.com"')
    expect(payload.config).toContain(`model = "${OPENAI_CC_SWITCH_CODEX_MODEL}"`)
    expect(payload.config).toContain('wire_api = "responses"')
    expect(payload.config).toContain('\nsupports_websockets = false\n')
    expect(payload.config).toContain('experimental_bearer_token = "sk-test"')
  })
})

describe('CC Switch usage script', () => {
  // Mirrors CC Switch: substitute the template vars as text, evaluate, read request.url.
  function usageUrlFor(baseUrl: string): string {
    const script = CC_SWITCH_USAGE_SCRIPT.split('{{baseUrl}}').join(baseUrl).split('{{apiKey}}').join('sk-test')
    // eslint-disable-next-line no-new-func
    const config = new Function(`return ${script}`)() as { request: { url: string } }
    return config.request.url
  }

  it.each([
    'https://api.example.com',
    'https://api.example.com/',
    'https://api.example.com/v1',
    'https://api.example.com/v1/'
  ])('queries exactly one /v1/usage for base URL %s', (baseUrl) => {
    expect(usageUrlFor(baseUrl)).toBe('https://api.example.com/v1/usage')
  })

  it('works against the endpoint every platform import stores', () => {
    for (const platform of ['anthropic', 'openai', 'grok', 'gemini'] as GroupPlatform[]) {
      for (const clientType of getCcSwitchTargets(platform)) {
        const endpoint = paramsFromDeeplink(
          buildCcSwitchImportDeeplink({
            baseUrl: 'https://api.example.com',
            platform,
            clientType,
            providerName: 'Sub2API',
            apiKey: 'sk-test',
            usageScript: CC_SWITCH_USAGE_SCRIPT
          })
        ).get('endpoint') as string
        expect(usageUrlFor(endpoint)).toBe('https://api.example.com/v1/usage')
      }
    }
  })
})
