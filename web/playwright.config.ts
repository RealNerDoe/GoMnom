// SPDX-License-Identifier: MPL-2.0
import { defineConfig, devices } from '@playwright/test'

// Two instances of the built image are expected (see scripts/e2e.sh):
// one with the PWA and one in headless mode.
export default defineConfig({
  testDir: './e2e',
  // One sign-in for the whole run (see e2e/global-setup.ts).
  globalSetup: './e2e/global-setup.ts',
  fullyParallel: true,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 1 : 0,
  reporter: process.env.CI ? [['list'], ['html', { open: 'never' }]] : 'list',
  use: {
    // localhost, not 127.0.0.1: passkeys need a host name.
    baseURL: process.env.E2E_UI_URL ?? 'http://localhost:18080',
    trace: 'retain-on-failure',
  },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'] } }],
})
