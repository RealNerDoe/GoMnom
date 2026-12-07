// SPDX-License-Identifier: MPL-2.0
import { expect, test } from '@playwright/test'
import { collectErrors, signIn } from './helpers'

test('app shell renders with a strict CSP and no console errors', async ({ page }) => {
  const problems = collectErrors(page)
  const response = await page.goto('/')
  expect(response?.status()).toBe(200)
  const csp = response?.headers()['content-security-policy'] ?? ''
  expect(csp).toContain("script-src 'self'")
  expect(csp).not.toContain('unsafe-inline')
  expect(csp).not.toContain('unsafe-eval')

  // Anonymous visitors land on the sign-in page.
  await expect(page).toHaveURL(/\/login$/)
  await expect(page.locator('#login-email')).toBeVisible()
  expect(problems, problems.join('\n')).toEqual([])
})

test('sign-in leads to the overview and back after sign-out', async ({ page }) => {
  const problems = collectErrors(page)
  await page.goto('/household')
  await expect(page).toHaveURL(/\/login\?next=(%2F|\/)household$/)
  await page.locator('#login-email').fill('e2e@example.org')
  await page.locator('#login-password').fill('wrong password!')
  await page.locator('main form button[type=submit]').click()
  await expect(page.getByRole('alert')).toBeVisible()

  await signIn(page, { fresh: true })
  await page.goto('/')
  await expect(page.getByTestId('system-info')).toBeVisible()
  await page.getByTestId('user-menu').locator('.menu-trigger').click()
  await page.getByRole('menuitem', { name: /sign out|abmelden/i }).click()
  await expect(page).toHaveURL(/\/login/)
  expect(problems.filter((p) => !p.includes('401')), problems.join('\n')).toEqual([])
})

test('selects render inside the page and menus work with the keyboard', async ({ page }) => {
  await signIn(page)
  await page.goto('/household')
  const appearance = await page.locator('#hh-tz').evaluate((el) => getComputedStyle(el).appearance)
  expect(appearance).toBe('base-select')

  const trigger = page.getByTestId('user-menu').locator('.menu-trigger')
  await trigger.focus()
  await page.keyboard.press('ArrowDown')
  await expect(page.getByRole('menu')).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(page.getByRole('menu')).toBeHidden()
  await expect(trigger).toBeFocused()
})

test('household settings can be changed and are validated', async ({ page }) => {
  await signIn(page)
  await page.goto('/household')
  const name = page.locator('#hh-name')
  await name.fill('E2E household')
  await page.getByTestId('household-form').locator('button[type=submit]').click()
  await expect(page.getByTestId('household-form').getByRole('status')).toBeVisible()
  await page.reload()
  await expect(name).toHaveValue('E2E household')
})

test('language can be switched and is remembered', async ({ page }) => {
  await page.goto('/login')
  await page.getByTestId('locale-switcher').getByRole('button', { name: 'DE' }).click()
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Anmelden')
  await expect(page.locator('html')).toHaveAttribute('lang', 'de')
  await page.reload()
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Anmelden')
})

test('service worker registers and never caches API responses', async ({ page }) => {
  await page.goto('/')
  const scope = await page.evaluate(async () => (await navigator.serviceWorker.ready).scope)
  expect(scope).toMatch(/\/$/)
  const cachedApi = await page.evaluate(async () => {
    const urls: string[] = []
    for (const name of await caches.keys()) {
      for (const req of await (await caches.open(name)).keys()) urls.push(req.url)
    }
    return urls.filter((u) => new URL(u).pathname.startsWith('/api/'))
  })
  expect(cachedApi).toEqual([])
})

test('PWA files are served with the right caching', async ({ request, page }) => {
  const manifest = await request.get('/manifest.webmanifest')
  expect(manifest.status()).toBe(200)
  expect(manifest.headers()['content-type']).toContain('application/manifest+json')
  expect((await manifest.json()).name).toBe('GoMnom')

  const sw = await request.get('/sw.js')
  expect(sw.headers()['cache-control']).toBe('no-cache')
  // New releases must take over immediately (no stuck "waiting" worker).
  const swCode = await sw.text()
  expect(swCode).toMatch(/self\.skipWaiting\(\)/)
  expect(swCode).toMatch(/clientsClaim\(\)/)

  await page.goto('/')
  const asset = await page.evaluate(() => {
    const el = document.querySelector<HTMLScriptElement>('script[type="module"][src^="/assets/"]')
    return el?.getAttribute('src') ?? ''
  })
  expect(asset).not.toBe('')
  const res = await request.get(asset)
  expect(res.headers()['cache-control']).toBe('public, max-age=31536000, immutable')
})

test('deep links fall back to the app shell, API paths do not', async ({ request }) => {
  const deep = await request.get('/cycles/some-id/vote')
  expect(deep.status()).toBe(200)
  expect(deep.headers()['content-type']).toContain('text/html')

  const api = await request.get('/api/v1/nope')
  expect(api.status()).toBe(404)
  expect(api.headers()['content-type']).toBe('application/problem+json')
})

test('system info reports the UI as enabled', async ({ request }) => {
  const res = await request.get('/api/v1/system/info')
  expect(res.status()).toBe(200)
  expect((await res.json()).uiEnabled).toBe(true)
})
