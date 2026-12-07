// SPDX-License-Identifier: MPL-2.0
import { expect, test } from '@playwright/test'
import { collectErrors, signIn } from './helpers'

test('members download their data; sign-up stays off by default', async ({ page }) => {
  const problems = collectErrors(page)
  await signIn(page)
  await page.goto('/account')
  const [download] = await Promise.all([page.waitForEvent('download'), page.getByTestId('export-me').click()])
  expect(download.suggestedFilename()).toMatch(/^gomnom-account-\d{4}-\d{2}-\d{2}\.json$/)
  const text = await (await download.createReadStream()).toArray().then((c) => Buffer.concat(c).toString())
  expect(JSON.parse(text).account[0].email).toBe('e2e@example.org')

  await page.goto('/household')
  const [hh] = await Promise.all([page.waitForEvent('download'), page.getByTestId('export-household').click()])
  expect(hh.suggestedFilename()).toMatch(/^gomnom-household-/)

  await page.context().clearCookies()
  await page.goto('/signup')
  await expect(page.getByTestId('signup')).toContainText(/nicht selbst registrieren|does not allow self-registration/)
  expect(problems.filter((p) => !p.includes('401')), problems.join('\n')).toEqual([])
})
