// SPDX-License-Identifier: MPL-2.0
import { chromium, type FullConfig } from '@playwright/test'
import { writeFileSync } from 'node:fs'
import { AUTH_FILE, E2E_EMAIL, E2E_PASSWORD } from './helpers'

/**
 * Signs in once for the whole run. The server allows 20 password sign-ins
 * per minute and address and counts every attempt, so one sign-in per
 * worker (plus the tests that need a fresh one) can exceed it on machines
 * with many cores.
 */
export default async function globalSetup(config: FullConfig): Promise<void> {
  const baseURL = config.projects[0]?.use.baseURL
  const browser = await chromium.launch()
  try {
    const page = await browser.newPage({ baseURL })
    await page.goto('/login')
    await page.locator('#login-email').fill(E2E_EMAIL)
    await page.locator('#login-password').fill(E2E_PASSWORD)
    await page.locator('main form button[type=submit]').click()
    await page.waitForURL((url) => !url.pathname.startsWith('/login'))
    writeFileSync(AUTH_FILE, JSON.stringify(await page.context().cookies()))
  } finally {
    await browser.close()
  }
}
