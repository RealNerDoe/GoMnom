// SPDX-License-Identifier: MPL-2.0
import { expect, test } from '@playwright/test'

const headless = process.env.E2E_HEADLESS_URL ?? 'http://127.0.0.1:18081'

test.describe('headless mode (GOMNOM_UI_ENABLED=false)', () => {
  for (const path of ['/', '/index.html', '/manifest.webmanifest', '/sw.js', '/registerSW.js', '/favicon.png', '/cycles/x']) {
    test(`no UI route: ${path}`, async ({ request }) => {
      const res = await request.get(headless + path, { maxRedirects: 0 })
      expect(res.status()).toBe(404)
      expect(await res.text()).not.toContain('<html')
    })
  }

  test('API and health stay available', async ({ request }) => {
    expect((await request.get(headless + '/healthz')).status()).toBe(200)
    expect((await request.get(headless + '/readyz')).status()).toBe(200)
    const info = await request.get(headless + '/api/v1/system/info')
    expect(info.status()).toBe(200)
    expect((await info.json()).uiEnabled).toBe(false)
  })
})
