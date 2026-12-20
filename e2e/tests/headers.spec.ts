import { expect, test } from '@playwright/test'

// The web app is served with a Content-Security-Policy that only allows its
// own scripts. The ZAP scan checks the header is there; this checks the
// browser enforces it, and that the app itself needs nothing it forbids
// (the sharing tests fail on any console error, CSP reports included).

test('the page is served with a strict Content-Security-Policy', async ({ page }) => {
  const res = await page.goto('/')
  const csp = res?.headers()['content-security-policy'] ?? ''
  expect(csp).toContain("script-src 'self'")
  expect(csp).toContain("frame-ancestors 'none'")
  expect(csp).toContain("object-src 'none'")
  expect(csp).not.toContain('unsafe-inline')
  expect(csp).not.toContain('unsafe-eval')
})

test('an injected inline script does not run', async ({ page }) => {
  const refused: string[] = []
  page.on('console', (msg) => {
    if (msg.type() === 'error' && msg.text().includes('Content Security Policy')) refused.push(msg.text())
  })
  await page.goto('/')
  await expect(page.getByRole('button', { name: 'Sign in' })).toBeVisible()

  const ran = await page.evaluate(async () => {
    const s = document.createElement('script')
    s.textContent = 'window.__injected = true'
    document.body.append(s)
    await new Promise((r) => setTimeout(r, 50))
    return (window as unknown as { __injected?: boolean }).__injected === true
  })
  expect(ran).toBe(false)
  expect(refused.length).toBeGreaterThan(0)
})
