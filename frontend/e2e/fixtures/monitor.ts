import { test as base, expect } from '@playwright/test'
import { apiLogin, type AuthSession } from '../helpers/auth'
import { readManifest, type SeedManifest } from '../helpers/manifest'

type MonitorFixtures = {
  manifest: SeedManifest
  userAuth: AuthSession
  adminAuth: AuthSession
}

export const test = base.extend<MonitorFixtures>({
  manifest: async ({}, use) => {
    await use(readManifest())
  },
  userAuth: async ({}, use) => {
    const email = process.env.E2E_USER_EMAIL
    const password = process.env.E2E_USER_PASSWORD
    if (!email || !password) {
      throw new Error('E2E_USER_EMAIL and E2E_USER_PASSWORD are required')
    }
    await use(await apiLogin(email, password))
  },
  adminAuth: async ({}, use) => {
    const email = process.env.E2E_ADMIN_EMAIL
    const password = process.env.E2E_ADMIN_PASSWORD
    if (!email || !password) {
      throw new Error('E2E_ADMIN_EMAIL and E2E_ADMIN_PASSWORD are required')
    }
    await use(await apiLogin(email, password))
  },
})

export { expect }
