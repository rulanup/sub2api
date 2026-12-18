import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { request } from '@playwright/test'

const here = path.dirname(fileURLToPath(import.meta.url))
const backendDir = path.resolve(here, '../../backend')
const manifestPath = path.resolve(here, '.tmp/run.json')

/** Load frontend/e2e/.env.e2e without overriding already-exported variables. */
function loadEnvFile(filePath: string) {
  if (!fs.existsSync(filePath)) return
  for (const raw of fs.readFileSync(filePath, 'utf8').split(/\r?\n/)) {
    const line = raw.trim()
    if (!line || line.startsWith('#')) continue
    const eq = line.indexOf('=')
    if (eq <= 0) continue
    const key = line.slice(0, eq).trim()
    let value = line.slice(eq + 1).trim()
    if (
      (value.startsWith('"') && value.endsWith('"')) ||
      (value.startsWith("'") && value.endsWith("'"))
    ) {
      value = value.slice(1, -1)
    }
    if (process.env[key] === undefined) process.env[key] = value
  }
}

function requiredEnv(name: string): string {
  const value = process.env[name]
  if (!value) {
    throw new Error(
      `Missing required E2E environment variable ${name}. Copy frontend/e2e/.env.example to frontend/e2e/.env.e2e and fill in real dev values, or export the variables.`,
    )
  }
  return value
}

async function login(
  api: Awaited<ReturnType<typeof request.newContext>>,
  email: string,
  password: string,
) {
  const res = await api.post('/api/v1/auth/login', {
    data: { email, password },
    timeout: 10_000,
  })
  const body = (await res.json().catch(() => null)) as {
    data?: { access_token?: string }
    message?: string
  } | null
  if (!res.ok() || !body?.data?.access_token) {
    throw new Error(`Login failed for ${email}: HTTP ${res.status()} ${body?.message ?? ''}`)
  }
  return body.data
}

function cleanupPrefix(prefix: string) {
  execFileSync('go', ['run', './cmd/monitor-e2e-seed', 'cleanup', '--prefix', prefix], {
    cwd: backendDir,
    env: { ...process.env, E2E_ALLOW_DB_SEED: '1' },
    encoding: 'utf8',
    stdio: ['ignore', 'pipe', 'pipe'],
  })
}

export default async function globalSetup() {
  loadEnvFile(path.resolve(here, '.env.e2e'))
  const baseURL = requiredEnv('E2E_BASE_URL').replace(/\/$/, '')
  const userEmail = requiredEnv('E2E_USER_EMAIL')
  const userPassword = requiredEnv('E2E_USER_PASSWORD')
  const adminEmail = requiredEnv('E2E_ADMIN_EMAIL')
  const adminPassword = requiredEnv('E2E_ADMIN_PASSWORD')
  requiredEnv('E2E_DB_DSN')
  if (process.env.E2E_ALLOW_DB_SEED !== '1') {
    throw new Error(
      'E2E_ALLOW_DB_SEED=1 is required: the suite seeds and cleans test-owned rows in the dev database.',
    )
  }

  const api = await request.newContext({ baseURL, timeout: 10_000 })
  try {
    try {
      const frontend = await api.get('/', { timeout: 5_000 })
      if (!frontend.ok()) throw new Error(`HTTP ${frontend.status()}`)
    } catch (error) {
      throw new Error(
        `E2E_BASE_URL is not reachable at ${baseURL}: ${error instanceof Error ? error.message : String(error)}. Start the Vite dev server and the Go backend first.`,
      )
    }
    const publicSettings = await api.get('/api/v1/settings/public', { timeout: 5_000 })
    if (!publicSettings.ok()) {
      throw new Error(
        `Backend API is not reachable through ${baseURL}/api/v1/settings/public (HTTP ${publicSettings.status()}). Check the Vite proxy and the Go backend.`,
      )
    }

    const runId = `${Date.now()}-${Math.random().toString(36).slice(2, 8)}`
    let manifest: { run_id: string; prefix: string; groups: Array<{ name: string }> }
    try {
      const stdout = execFileSync(
        'go',
        ['run', './cmd/monitor-e2e-seed', 'seed', '--run-id', runId],
        {
          cwd: backendDir,
          env: { ...process.env, E2E_ALLOW_DB_SEED: '1' },
          encoding: 'utf8',
          stdio: ['ignore', 'pipe', 'pipe'],
        },
      )
      manifest = JSON.parse(stdout)
    } catch (error) {
      const e = error as { stderr?: string; message?: string }
      throw new Error(
        `Failed to seed Channel Monitor V2 E2E data: ${e.stderr || e.message || String(error)}`,
      )
    }

    try {
      const user = await login(api, userEmail, userPassword)
      await login(api, adminEmail, adminPassword)
      const matrix = await api.get('/api/v1/channel-monitor-v2/matrix?range=90m', {
        headers: { Authorization: `Bearer ${user.access_token}` },
        timeout: 10_000,
      })
      const body = (await matrix.json().catch(() => null)) as {
        data?: { items?: Array<{ group_name?: string }> }
      } | null
      const names = new Set((body?.data?.items ?? []).map((item) => item.group_name))
      const missing = manifest.groups.filter((group) => !names.has(group.name))
      if (missing.length) {
        throw new Error(
          `Seeded groups are not visible in the user monitor API: ${missing
            .map((group) => group.name)
            .join(', ')}. Check channel_monitor_enabled=true, channel_monitor_mode=v2 and the aggregator.`,
        )
      }
    } catch (error) {
      try {
        cleanupPrefix(manifest.prefix)
      } catch {
        // Best-effort cleanup; the next run also removes stale test groups.
      }
      throw error
    }

    fs.mkdirSync(path.dirname(manifestPath), { recursive: true })
    fs.writeFileSync(manifestPath, JSON.stringify(manifest, null, 2))
    console.log(
      `[e2e] seeded ${manifest.groups.length} Channel Monitor V2 groups (${manifest.prefix})`,
    )
  } finally {
    await api.dispose()
  }
}
