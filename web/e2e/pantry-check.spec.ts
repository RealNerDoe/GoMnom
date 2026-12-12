// SPDX-License-Identifier: MPL-2.0
import { expect, test } from '@playwright/test'
import { apiCall, collectErrors, plannedHousehold, signIn } from './helpers'

test('pantry check before shopping: the overview reminds, answers update pantry and list', async ({ page }) => {
  const problems = collectErrors(page)
  await signIn(page)
  const planned = await plannedHousehold(page)
  test.skip(planned === null, 'vote not open at this time of the week')
  const { id, week } = planned!
  await page.evaluate((hh) => localStorage.setItem('gomnom.household', hh), id)

  // The overview points to the check once the plan is published.
  await page.goto('/overview')
  const card = page.getByTestId('home-shopping')
  await expect(card).toBeVisible({ timeout: 10_000 })
  await card.getByRole('link', { name: /Vorrat prüfen|Check the pantry/ }).click()
  await expect(page).toHaveURL(new RegExp(`/shopping/${week}\\?check=1$`))

  const check = page.getByTestId('pantry-check')
  await expect(check.locator('li').first()).toBeVisible()
  const total = await check.locator('li').count()
  // Rows with an exact need have an amount field; seasonings to taste do not.
  const rows = check.locator('li').filter({ has: page.getByRole('textbox') })
  const first = (await rows.first().locator('strong').textContent())!.trim()
  const openBefore = await page.locator('.page-head p').textContent()

  // "Enough" stores the week's need in the pantry: the item is covered.
  await rows.first().getByRole('button', { name: new RegExp(`${first}: (reicht|enough)`) }).click()
  await expect(rows.first().locator('.badge')).toBeVisible()
  await expect(check).toContainText(new RegExp(`1 (von|of) ${total}`))
  await expect(page.locator('details').filter({ hasText: first })).toHaveCount(1)
  await expect(page.locator('.page-head p')).not.toHaveText(openBefore!)

  // An exact amount works too and is kept in the pantry.
  const second = rows.nth(1)
  await second.getByRole('textbox').fill('1')
  await second.getByRole('button', { name: /übernehmen|apply/i }).click()
  await expect(second.locator('.badge')).toBeVisible()
  const { body: pantry } = await apiCall(page, 'GET', `/households/${id}/pantry`)
  expect(pantry.items.length).toBeGreaterThanOrEqual(2)

  // Seasonings to taste are asked too: at home means nothing to buy.
  const tastes = check.locator('li').filter({ hasText: /Nach Geschmack|To taste/ })
  if (await tastes.count()) {
    const spice = (await tastes.first().locator('strong').textContent())!.trim()
    await tastes.first().getByRole('button', { name: new RegExp(`${spice}: (habe ich da|at home)`) }).click()
    await expect(tastes.first().locator('.badge')).toBeVisible()
    await expect(page.locator('details').filter({ hasText: spice })).toHaveCount(1)
  }
  expect(problems, problems.join('\n')).toEqual([])
})
