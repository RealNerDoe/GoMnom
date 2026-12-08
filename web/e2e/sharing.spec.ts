// SPDX-License-Identifier: MPL-2.0
import { expect, test } from '@playwright/test'
import { apiCall, collectErrors, signIn } from './helpers'

test('a recipe is shared by link and saved as a copy in another household', async ({ page }) => {
  await signIn(page)
  const stamp = Date.now()
  const { body: from } = await apiCall(page, 'POST', '/households', { name: `E2E-Share A ${stamp}` })
  const { body: to } = await apiCall(page, 'POST', '/households', { name: `E2E-Share B ${stamp}` })
  const { body: recipe } = await apiCall(page, 'POST', `/households/${from.id}/recipes`, {
    content: {
      title: 'Geteilter Linseneintopf', servings: 2, activeMinutes: 10, totalMinutes: 30, tags: [], batchSuitable: false, shelfLifeDays: 2,
      ingredients: [{ ingredientId: 'red_lentils', amount: '200', unit: 'g' }],
      steps: [{ text: 'Linsen kochen.' }],
    },
  })
  const problems = collectErrors(page)

  await page.evaluate((hh) => localStorage.setItem('gomnom.household', hh), from.id)
  await page.goto(`/recipes/${recipe.id}`)
  const section = page.getByTestId('recipe-share')
  await section.getByTestId('create-share').click()
  const link = await section.getByTestId('share-link').locator('input').inputValue()
  expect(link).toMatch(/\/share#gms_[\w-]+$/)
  await expect(section.getByTestId('share-list').locator('li')).toHaveCount(1)

  await page.goto(link)
  const share = page.getByTestId('share-page')
  await expect(share.getByRole('heading', { name: 'Geteilter Linseneintopf' })).toBeVisible()
  // The sharing household itself cannot receive a copy.
  await expect(share.getByRole('radio', { name: new RegExp(`E2E-Share A ${stamp}`) })).toBeDisabled()
  await share.getByRole('radio', { name: new RegExp(`E2E-Share B ${stamp}`) }).check()
  await share.getByTestId('save-shared').click()

  await expect(page).toHaveURL(/\/recipes\/[\w-]+$/)
  await expect(page).not.toHaveURL(new RegExp(recipe.id))
  await expect(page.getByTestId('shared-by')).toContainText(`E2E-Share A ${stamp}`)
  const { body: copies } = await apiCall(page, 'GET', `/households/${to.id}/recipes`)
  expect(copies.items.map((r: { title: string }) => r.title)).toContain('Geteilter Linseneintopf')

  // Single use: the link is gone once the copy is saved.
  await page.goto(link)
  await expect(page.getByTestId('share-page').getByRole('alert')).toBeVisible()

  // Declining ends a link as well; the sharing household sees the outcome.
  const { body: second } = await apiCall(page, 'POST', `/households/${from.id}/recipes/${recipe.id}/shares`, {})
  await page.goto(second.url)
  await page.getByTestId('decline-shared').click()
  await page.getByTestId('app-dialog').locator('button[type=submit]').click()
  await expect(page.getByTestId('share-declined')).toBeVisible()
  const { body: list } = await apiCall(page, 'GET', `/households/${from.id}/recipes/${recipe.id}/shares`)
  expect(list.items.map((x: { status: string }) => x.status)).toEqual(['declined', 'accepted'])
  expect(problems.filter((p) => !p.includes('the server responded with a status of 410'))).toEqual([])
})
