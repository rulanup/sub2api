import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const here = path.dirname(fileURLToPath(import.meta.url))
const backendDir = path.resolve(here, '../../backend')
const manifestPath = path.resolve(here, '.tmp/run.json')

export default async function globalTeardown() {
  if (!fs.existsSync(manifestPath)) {
    console.warn('[e2e] no run manifest found; skipping test-data cleanup')
    return
  }
  const manifest = JSON.parse(fs.readFileSync(manifestPath, 'utf8')) as {
    prefix: string
  }
  try {
    execFileSync('go', ['run', './cmd/monitor-e2e-seed', 'cleanup', '--prefix', manifest.prefix], {
      cwd: backendDir,
      env: { ...process.env, E2E_ALLOW_DB_SEED: '1' },
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'pipe'],
    })
    console.log(`[e2e] cleaned ${manifest.prefix}*`)
  } finally {
    fs.rmSync(manifestPath, { force: true })
  }
}
