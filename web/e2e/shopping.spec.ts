// SPDX-License-Identifier: MPL-2.0
import { expect, test } from '@playwright/test'
import { apiCall, collectErrors, plannedHousehold, signIn } from './helpers'

test('shopping list syncs live, works offline and is cleared on logout', async ({ browser }) => {
  const a = await browser.newPage()
  const b = await browser.newPage()
  const problems = [...collectErrors(a)]
  await signIn(a)
  await signIn(b, { fresh: true }) // signs out below
  const planned = await plannedHousehold(a)
  test.skip(planned === null, 'vote not open at this time of the week')
  const { id, week } = planned!
  for (const p of [a, b]) {
    await p.evaluate((hh) => localStorage.setItem('gomnom.household', hh), id)
    await p.goto(`/shopping/${week}`)
  }
  const itemsA = a.getByTestId('shopping-item')
  const itemsB = b.getByTestId('shopping-item')
  await expect(itemsA.first()).toBeVisible()
  await expect(b.getByTestId('shopping-live')).toHaveText(/^Live:/)

  // A checks the first item: B sees it within a few seconds (SSE).
  const firstName = (await itemsA.first().locator('.name').textContent())!.trim()
  await itemsA.first().getByRole('checkbox').check()
  await expect(itemsB.filter({ hasText: firstName }).first().getByRole('checkbox')).toBeChecked({ timeout: 5000 })

  // A manual item appears on the other device as well.
  await a.getByTestId('shopping-add-name').fill('Kerzen')
  await a.getByTestId('shopping-add').click()
  await expect(itemsB.filter({ hasText: 'Kerzen' })).toHaveCount(1, { timeout: 5000 })

  // B goes offline, checks an item, and catches up after reconnecting.
  await b.context().setOffline(true)
  const second = itemsB.nth(1)
  const secondName = (await second.locator('.name').textContent())!.trim()
  await second.getByRole('checkbox').check()
  await expect(b.getByTestId('shopping-offline')).toContainText(/1/)
  expect(await b.evaluate(() => Object.keys(localStorage).filter((k) => k.startsWith('gomnom.shopping.ops.')).length)).toBe(1)
  await b.context().setOffline(false)
  await expect(b.getByTestId('shopping-offline')).toHaveCount(0, { timeout: 10000 })
  await expect(itemsA.filter({ hasText: secondName }).first().getByRole('checkbox')).toBeChecked({ timeout: 5000 })

  // Plain text for copying leaves checked items out.
  const text = await (await a.request.get(`/api/v1/households/${id}/shopping/${week}/text?lang=de`)).text()
  expect(text).toContain('- Kerzen')
  expect(text).not.toContain(`- ${firstName}:`)

  // Logout removes the offline copy.
  await b.getByRole('button', { name: /Kontomenü|Account menu/ }).click()
  await b.getByRole('menuitem', { name: /Abmelden|Sign out/ }).click()
  await expect(b).toHaveURL(/\/login/)
  expect(await b.evaluate(() => Object.keys(localStorage).filter((k) => k.startsWith('gomnom.shopping.')).length)).toBe(0)
  expect(problems).toEqual([])
})

test('pantry stock reduces the shopping list', async ({ page }) => {
  await signIn(page)
  const planned = await plannedHousehold(page)
  test.skip(planned === null, 'vote not open at this time of the week')
  const { id, week } = planned!
  await page.evaluate((hh) => localStorage.setItem('gomnom.household', hh), id)
  const { body: list } = await apiCall(page, 'GET', `/households/${id}/shopping/${week}`)
  const target = list.items.find((i: { unit?: string; buy?: string; ingredientId?: string }) => i.unit === 'g' && i.buy && i.ingredientId)
  expect(target).toBeTruthy()

  await page.goto('/pantry')
  await page.getByRole('combobox', { name: /Zutat|Ingredient/ }).fill(target.name)
  const option = page.getByRole('option').first()
  const shown = (await option.textContent())!.trim()
  await option.click()
  await page.getByTestId('pantry-amount').fill('100000')
  await page.getByTestId('pantry-save').click()
  await expect(page.getByTestId('pantry-item')).toHaveCount(1)

  await page.goto(`/shopping/${week}`)
  await page.getByText(/Aus dem Vorrat gedeckt|Covered by the pantry/).click()
  await expect(page.locator('.covered')).toContainText(shown)
})
