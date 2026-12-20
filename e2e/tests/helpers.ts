import { type Browser, expect, type Page } from '@playwright/test'
import { readFile } from 'node:fs/promises'

export type User = 'alice' | 'bob' | 'carol' | 'dana'

// The sample users from deploy/opentdf/keycloak_data.yaml. On a deployed
// site their password is DEMO_PASSWORD.
const password = (user: User) => process.env.DEMO_PASSWORD ?? user

/**
 * Opens a fresh browser context and signs in through Keycloak, the same
 * authorization code flow with PKCE a person goes through. Console errors
 * and Content-Security-Policy violations are collected so a test can fail on
 * them.
 */
export async function signIn(browser: Browser, user: User) {
  const context = await browser.newContext()
  const page = await context.newPage()
  const problems: string[] = []
  page.on('console', (msg) => {
    if (msg.type() === 'error') problems.push(msg.text())
  })
  page.on('pageerror', (err) => problems.push(err.message))

  await page.goto('/')
  await page.getByRole('button', { name: 'Sign in' }).click()
  await page.getByRole('textbox', { name: 'Username or email' }).fill(user)
  await page.getByRole('textbox', { name: 'Password' }).fill(password(user))
  await page.getByRole('button', { name: 'Sign In' }).click()
  await expect(page.getByRole('banner').getByText(user, { exact: true })).toBeVisible()

  return { page, problems, close: () => context.close() }
}

/** The access token the web app holds for the signed-in person. */
export async function accessToken(page: Page): Promise<string> {
  const token = await page.evaluate(() => {
    for (let i = 0; i < sessionStorage.length; i++) {
      const key = sessionStorage.key(i)
      if (key?.startsWith('oidc.user:')) return JSON.parse(sessionStorage.getItem(key) ?? '{}').access_token as string
    }
    return ''
  })
  expect(token, 'access token in sessionStorage').not.toBe('')
  return token
}

export const library = (page: Page) => page.getByRole('region', { name: 'Files you can open' })

export const fileRow = (page: Page, name: string) => library(page).getByRole('listitem').filter({ hasText: name })

/** Clicks a button that starts a download and returns the downloaded bytes. */
export async function downloadFrom(page: Page, click: () => Promise<void>) {
  const pending = page.waitForEvent('download')
  await click()
  const file = await pending
  return { name: file.suggestedFilename(), bytes: await readFile(await file.path()) }
}
