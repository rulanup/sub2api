import { request, type BrowserContext } from '@playwright/test'

export interface AuthSession {
  access_token: string
  user: unknown
  [key: string]: unknown
}

export async function apiLogin(email: string, password: string): Promise<AuthSession> {
  const baseURL = process.env.E2E_BASE_URL
  if (!baseURL) throw new Error('E2E_BASE_URL is required for API login')
  const context = await request.newContext({ baseURL })
  try {
    const res = await context.post('/api/v1/auth/login', { data: { email, password } })
    const body = (await res.json().catch(() => null)) as {
      data?: AuthSession
      message?: string
    } | null
    if (!res.ok() || !body?.data?.access_token) {
      throw new Error(`Login failed for ${email}: HTTP ${res.status()} ${body?.message ?? ''}`)
    }
    return body.data
  } finally {
    await context.dispose()
  }
}

export async function seedAuthStorage(
  context: BrowserContext,
  session: AuthSession,
  theme: 'light' | 'dark' = 'light',
) {
  await context.addInitScript(
    ({ token, user, expires, theme }) => {
      localStorage.setItem('auth_token', token)
      localStorage.setItem('auth_user', JSON.stringify(user))
      localStorage.setItem('token_expires_at', String(expires))
      localStorage.setItem('sub2api_locale', 'zh')
      localStorage.setItem('theme', theme)
    },
    { token: session.access_token, user: session.user, expires: Date.now() + 3600 * 1000, theme },
  )
}
