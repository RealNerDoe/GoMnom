// SPDX-License-Identifier: MPL-2.0
import { expect, test, type Page } from '@playwright/test'
import { signIn } from './helpers'

async function virtualAuthenticator(page: Page): Promise<void> {
  const cdp = await page.context().newCDPSession(page)
  await cdp.send('WebAuthn.enable', { enableUI: false })
  await cdp.send('WebAuthn.addVirtualAuthenticator', {
    options: {
      protocol: 'ctap2',
      transport: 'internal',
      hasResidentKey: true,
      hasUserVerification: true,
      isUserVerified: true,
      automaticPresenceSimulation: true,
    },
  })
}

async function signOut(page: Page): Promise<void> {
  await page.getByTestId('user-menu').locator('.menu-trigger').click()
  await page.getByRole('menuitem', { name: /sign out|abmelden/i }).click()
  await expect(page).toHaveURL(/\/login/)
}

test('a passkey can be added and used to sign in', async ({ page }) => {
  await virtualAuthenticator(page)
  await signIn(page, { fresh: true })
  await page.goto('/account')

  await page.getByTestId('add-passkey').click()
  const dialog = page.getByTestId('app-dialog')
  await dialog.locator('input').fill('Virtual key')
  await dialog.locator('button[type=submit]').click()
  await expect(page.getByTestId('security')).toContainText('Virtual key')

  await signOut(page)
  await page.getByTestId('passkey-login').click()
  await expect(page).not.toHaveURL(/\/login/)
  await expect(page.getByTestId('user-menu')).toBeVisible()
})

test('a recovery code signs in once', async ({ page }) => {
  await signIn(page, { fresh: true })
  await page.goto('/account')
  await page.getByTestId('security').getByRole('button', { name: /recovery|recovery-codes|codes/i }).click()
  const confirm = page.getByTestId('app-dialog')
  if (await confirm.isVisible()) await confirm.locator('button[type=submit]').click()
  const codes = page.getByTestId('recovery-codes').locator('li')
  await expect(codes).toHaveCount(10)
  const code = (await codes.first().textContent())?.trim() ?? ''
  expect(code).toMatch(/^[0-9A-Z]{4}(-[0-9A-Z]{4}){3}$/)

  await page.getByTestId('recovery-codes').getByRole('button').last().click()
  await signOut(page)
  await page.getByRole('button', { name: /recovery/i }).click()
  await page.locator('#recovery-email').fill(process.env.E2E_EMAIL ?? 'e2e@example.org')
  await page.locator('#recovery-code').fill(code.toLowerCase())
  await page.locator('main form button[type=submit]').click()
  await expect(page).toHaveURL(/\/account\?recovered=1$/)
  await expect(page.getByRole('status').first()).toBeVisible()
})
