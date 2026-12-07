// SPDX-License-Identifier: MPL-2.0
import { expect, test, type Page } from '@playwright/test'
import { apiCall, collectErrors, signIn } from './helpers'

/** Calls the agent API with a bearer token, as a local agent would. */
async function agent(page: Page, token: string, path: string, body: unknown) {
  return page.request.fetch(`/api/v1/agent${path}`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' },
    data: JSON.stringify(body),
  })
}

test('AI opt-in, an agent job and a mapping suggestion applied by click', async ({ page }) => {
  const problems = collectErrors(page)
  await signIn(page)
  const { body: h } = await apiCall(page, 'POST', '/households', { name: `E2E-KI ${Date.now()}` })
  await page.evaluate((hh) => localStorage.setItem('gomnom.household', hh), h.id)

  // Opt in: the page says what would be shared before anything is.
  await page.goto('/household/ai')
  await expect(page.getByTestId('ai-disclosure')).toContainText(/ohne Namen|without names/)
  await expect(page.getByTestId('ai-agents')).toContainText(/Kein Service-Account|No service account/)
  await page.getByTestId('ai-enabled').check()
  await page.getByTestId('ai-save').click()
  await expect(page.getByRole('status')).toContainText(/gespeichert|saved/)

  // A recipe with a free-text line asks for a catalog mapping.
  const content = {
    title: 'E2E-KI-Suppe', language: 'de', servings: 2, activeMinutes: 5, totalMinutes: 15, tags: [], devices: ['stove'],
    batchSuitable: false, shelfLifeDays: 1, steps: [{ text: 'Alles kochen.' }],
    ingredients: [
      { ingredientId: 'red_lentils', name: 'Rote Linsen', amount: '100', unit: 'g' },
      { name: 'eine gelbe Zwiebel', amount: '1', unit: 'piece' },
    ],
  }
  const { body: recipe } = await apiCall(page, 'POST', `/households/${h.id}/recipes`, { content })
  const { body: account } = await apiCall(page, 'POST', `/households/${h.id}/service-accounts`,
    { name: 'E2E-Agent', scopes: ['jobs:claim', 'jobs:complete'], expiresInDays: 30 })

  const claim = await agent(page, account.token, '/jobs/claim', { kinds: ['ingredient.suggest_mapping'] })
  expect(claim.status()).toBe(200)
  const job = await claim.json()
  expect(job.input.recipeId).toBe(recipe.id)
  expect(job.input.lines).toEqual([{ index: 1, name: 'eine gelbe Zwiebel', amount: '1', unit: 'piece' }])
  // An invented ID is rejected with a field error.
  const wrong = await agent(page, account.token, `/jobs/${job.id}/complete`,
    { leaseToken: job.leaseToken, result: { mappings: [{ index: 1, ingredientId: 'yellow_onion_deluxe' }] } })
  expect(wrong.status()).toBe(422)
  expect((await wrong.json()).remainingCorrections).toBe(2)
  const done = await agent(page, account.token, `/jobs/${job.id}/complete`,
    { leaseToken: job.leaseToken, result: { mappings: [{ index: 1, ingredientId: 'onion' }] } })
  expect((await done.json()).status).toBe('completed')

  await page.goto(`/recipes/${recipe.id}`)
  const card = page.getByTestId('mapping-suggestion')
  await expect(card).toContainText(/eine gelbe Zwiebel.*(Zwiebel|Onion)/)
  await page.getByTestId('apply-mapping').click()
  await expect(card).toBeHidden()
  await expect(page.getByRole('status')).toContainText(/übernommen|applied/)
  const { body: updated } = await apiCall(page, 'GET', `/households/${h.id}/recipes/${recipe.id}`)
  expect(updated.currentVersion).toBe(2)
  expect(updated.content.ingredients[1].ingredientId).toBe('onion')

  await page.goto('/household/ai')
  await expect(page.getByTestId('ai-agents')).toContainText('E2E-Agent')
  await expect(page.getByTestId('ai-jobs').locator('li').first()).toContainText(/übernommen|applied/)
  await expect(page.getByTestId('ai-jobs').locator('li').first()).toContainText(/Zutaten zuordnen|Ingredient mapping/)
  expect(problems, problems.join('\n')).toEqual([])
})
