// SPDX-License-Identifier: MPL-2.0
import { expect, test } from '@playwright/test'
import { signIn } from './helpers'

test('an invitation link creates an account that joins the household', async ({ page, browser }) => {
  await signIn(page)
  await page.goto('/household/members')
  const invite = page.getByTestId('invite')
  await invite.locator('#inv-label').fill('New flatmate')
  await invite.locator('form button[type=submit]').click()
  const url = await page.getByTestId('invite-link').locator('input').inputValue()
  expect(url).toMatch(/\/invite#[A-Za-z0-9_-]{43}$/)
  await expect(invite).toContainText('New flatmate')

  // The invitee opens the link in a fresh browser without an account.
  const ctx = await browser.newContext()
  const guest = await ctx.newPage()
  await guest.goto(url)
  await expect(guest.getByText(/E2E/).first()).toBeVisible()
  const email = `guest-${Date.now()}@example.org`
  await guest.locator('#inv-name').fill('Guest')
  await guest.locator('#inv-email').fill(email)
  await guest.locator('#inv-password').fill('guest-password-123')
  await guest.locator('main form button[type=submit]').click()
  await expect(guest).toHaveURL(/\/overview$/)
  await expect(guest.getByTestId('user-menu')).toBeVisible()
  expect(new URL(guest.url()).hash).toBe('')

  // The link is used up.
  const again = await ctx.newPage()
  await again.goto(url)
  await expect(again.getByRole('alert')).toBeVisible()
  await ctx.close()

  await page.reload()
  await expect(page.getByText('Guest', { exact: true })).toBeVisible()
})

test('a new household can be created from the household menu', async ({ page }) => {
  await signIn(page)
  await page.goto('/')
  await page.getByTestId('household-switcher').locator('.menu-trigger').click()
  await page.getByTestId('new-household').click()
  const dialog = page.getByTestId('app-dialog')
  await dialog.locator('input').fill('Holiday flat')
  await dialog.locator('button[type=submit]').click()
  await expect(page).toHaveURL(/\/household$/)
  await expect(page.locator('#hh-name')).toHaveValue('Holiday flat')
})
