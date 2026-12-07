// SPDX-License-Identifier: MPL-2.0
import { expect, test } from '@playwright/test'
import { apiCall, collectErrors, plannedHousehold, signIn } from './helpers'

test('set a nutrition target and see it with the plan', async ({ page }) => {
  const problems = collectErrors(page)
  await signIn(page)
  const planned = await plannedHousehold(page)
  test.skip(planned === null, 'vote not open at this time of the week')
  const { id, week } = planned!
  await page.evaluate((hh) => localStorage.setItem('gomnom.household', hh), id)

  // Off by default: the plan shows no comparison.
  await page.goto(`/plan/${week}`)
  await expect(page.getByTestId('plan-days')).toBeVisible()
  await expect(page.getByTestId('plan-nutrition')).toHaveCount(0)

  await page.goto('/household/nutrition')
  const box = page.getByTestId('nutrition-target')
  await box.getByTestId('nutrition-enabled').check()
  await box.getByTestId('nutrition-preset').selectOption('protein')
  await expect(box.getByTestId('macro-protein')).toHaveValue('30')
  // A split of its own turns the preset to custom; the shares must add up to 100.
  await box.getByTestId('macro-protein').fill('32')
  await expect(box.getByTestId('nutrition-preset')).toHaveValue('custom')
  await expect(box.getByTestId('nutrition-save')).toBeDisabled()
  await box.getByTestId('macro-fat').fill('28')
  // Food groups: the minimum must not exceed the maximum.
  await box.getByTestId('group-fish-max').fill('1')
  await box.getByTestId('group-fish-min').fill('2')
  await expect(box.getByTestId('nutrition-save')).toBeDisabled()
  await box.getByTestId('group-fish-max').fill('2')
  await box.getByTestId('saltMaxPerPortion').fill('1.5')
  await box.getByTestId('nutrition-save').click()
  await expect(box.locator('p[role=status]')).toContainText(/gespeichert|saved/)
  const { body: target } = await apiCall(page, 'GET', `/households/${id}/nutrition-target`)
  expect(target).toMatchObject({ enabled: true, preset: 'custom', protein: 32, fat: 28, carbs: 40, saltMaxPerPortion: 1.5, version: 1 })
  expect(target.groupGoals.fish).toEqual({ minDays: 2, maxDays: 2 })

  await page.goto(`/plan/${week}`)
  await expect(page.getByTestId('plan-nutrition')).toContainText(/Ernährungsziel der Woche|Nutrition target of the week/)
  // The starter recipes are vegetarian: vegetables count, fish is missing.
  await expect(page.getByTestId('plan-groups')).toContainText(/Gemüse|Vegetables/)
  await expect(page.getByTestId('plan-groups')).toContainText(/Fisch|Fish/)
  expect(problems, problems.join('\n')).toEqual([])
})
