import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

export interface SeededGroup {
  id: number
  name: string
  platform: string
  rate_multiplier: number
  buckets: Record<string, Record<string, string>>
}

export interface SeedManifest {
  run_id: string
  prefix: string
  groups: SeededGroup[]
}

const here = path.dirname(fileURLToPath(import.meta.url))
export const manifestPath = path.resolve(here, '../.tmp/run.json')

export function readManifest(): SeedManifest {
  if (!fs.existsSync(manifestPath)) {
    throw new Error(
      `E2E run manifest not found at ${manifestPath}. The global setup did not seed the test data.`,
    )
  }
  return JSON.parse(fs.readFileSync(manifestPath, 'utf8')) as SeedManifest
}
