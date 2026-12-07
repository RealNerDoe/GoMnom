// SPDX-License-Identifier: MPL-2.0
import { expect, test } from '@playwright/test'
import { apiCall, collectErrors, plannedHousehold, signIn } from './helpers'

test('rate a cooked dish, explain suggestions, tune recommendations', async ({ page }) => {
  const problems = collectErrors(page)
  await signIn(page)
  const planned = await plannedHousehold(page)
  test.skip(planned === null, 'vote not open at this time of the week')
  const { id, week } = planned!
  await page.evaluate((hh) => localStorage.setItem('gomnom.household', hh), id)

  // Every archive proposal says why it is there.
  await page.goto(`/vote/${week}`)
  await expect(page.getByTestId('explanation').first()).toContainText(/Vorgeschlagen, weil|Suggested because/)

  const { body: plan } = await apiCall(page, 'GET', `/households/${id}/plans/${week}`)
  const cooking = plan.cookings[0]
  await page.goto('/ratings')
  await expect(page.getByTestId('pending-ratings')).toContainText(/Gerade nichts|Nothing to rate/)
  await apiCall(page, 'POST', `/households/${id}/plans/${week}/cookings/${cooking.slotIndex}/cooked`)

  await page.reload()
  const form = page.getByTestId('rating-form').filter({ hasText: cooking.title })
  await form.getByTestId('taste-4').click()
  await form.getByTestId('repeat-no').click()
  await form.getByRole('textbox').fill('etwas zu salzig')
  await form.getByTestId('rating-save').click()
  await expect(page.getByRole('status')).toContainText(cooking.title)
  const history = page.getByTestId('rating-history')
  await expect(history).toContainText('★★★★')
  await expect(history).toContainText(/nein|no/)
  await expect(history).toContainText('etwas zu salzig')

  // The recipe shows the household's view: aggregated, without the comment.
  await page.goto(`/recipes/${cooking.recipeId}`)
  const summary = page.getByTestId('rating-summary')
  await expect(summary).toContainText(/4 \/ 5/)
  await expect(summary).not.toContainText('salzig')

  // A preference by tag.
  await page.goto('/ratings')
  await page.getByTestId('pref-tag').fill('Curry')
  await page.getByTestId('pref-form').getByRole('button', { name: /Hinzufügen|Add/ }).click()
  await expect(page.getByTestId('preferences')).toContainText('curry')

  // Owners tune the mix; the shares must add up to 100.
  await page.goto('/household/recommendations')
  const rec = page.getByTestId('recommendations')
  await expect(rec.getByTestId('recommendations-state')).toContainText(/Kaltstart|Cold start/)
  await rec.getByTestId('mix-proven').fill('60')
  await expect(rec.getByTestId('recommendations-save')).toBeDisabled()
  await rec.getByTestId('mix-variation').fill('20')
  await rec.getByTestId('recommendations-save').click()
  await expect(rec.locator('p[role=status]')).toContainText(/gespeichert|saved/)
  const { body: settings } = await apiCall(page, 'GET', `/households/${id}/recommendations`)
  expect(settings.mix).toEqual({ proven: 60, variation: 20, new: 20 })
  expect(problems, problems.join('\n')).toEqual([])
})
