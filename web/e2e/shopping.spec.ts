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

test('a price noted when checking off, online and offline', async ({ page }) => {
  const problems = collectErrors(page)
  await signIn(page)
  const planned = await plannedHousehold(page)
  test.skip(planned === null, 'vote not open at this time of the week')
  const { id, week } = planned!
  await page.evaluate((hh) => localStorage.setItem('gomnom.household', hh), id)
  // The plan is published by the scheduler; wait for its shopping list.
  await expect.poll(async () => (await page.request.get(`/api/v1/households/${id}/shopping/${week}`)).status(), { timeout: 15000 }).toBe(200)
  const { body: list } = await apiCall(page, 'GET', `/households/${id}/shopping/${week}`)
  type Item = { id: string; ingredientId?: string; checked: boolean; manual: boolean; buy?: string; unit?: string; toBuy?: string }
  const open = (list.items as Item[]).filter((i) => i.ingredientId && !i.checked && !i.manual && i.buy && i.toBuy !== '0')
  expect(open.length).toBeGreaterThanOrEqual(3)
  const [first, second, third] = open as [Item, Item, Item]
  const row = (it: Item) => page.locator(`[data-testid=shopping-item][data-ingredient="${it.ingredientId}"]`).first()
  await page.goto(`/shopping/${week}`)
  await expect(row(first)).toBeVisible()

  // Checking off offers the price; amount comes from the list, store is free.
  await row(first).getByRole('checkbox').check()
  const capture = page.getByTestId('price-capture')
  await expect(capture).toBeVisible()
  await expect(capture.getByRole('textbox', { name: /Menge|Amount/ })).not.toHaveValue('')
  await capture.getByTestId('capture-price').fill('2,49')
  await capture.getByTestId('capture-store').fill('E2E-Markt')
  await capture.getByTestId('capture-save').click()
  await expect(capture).toHaveCount(0)
  await expect(page.getByRole('status').filter({ hasText: /gespeichert|saved/ })).toBeVisible()
  const latest = async (it: Item) => {
    const { body } = await apiCall(page, 'GET', `/households/${id}/prices`)
    return (body.items as { ingredientId: string; priceMinor: number; store: string; source: string }[]).find((p) => p.ingredientId === it.ingredientId)
  }
  expect(await latest(first)).toMatchObject({ priceMinor: 249, store: 'E2E-Markt' })

  // Offline: the price waits in the queue and is sent once back online.
  await page.context().setOffline(true)
  await row(second).getByRole('checkbox').check()
  // The store of a price saved within the hour is where one stands now.
  await expect(capture.getByTestId('capture-store')).toHaveValue('E2E-Markt')
  await expect(capture.getByTestId('capture-store-chip').filter({ hasText: 'E2E-Markt' })).toHaveAttribute('aria-pressed', 'true')
  await capture.getByTestId('capture-price').fill('1,19')
  await capture.getByTestId('capture-save').click()
  await expect(page.getByTestId('shopping-offline')).toContainText(/2/)
  await page.context().setOffline(false)
  await expect(page.getByTestId('shopping-offline')).toHaveCount(0, { timeout: 10000 })
  await expect.poll(async () => (await latest(second))?.priceMinor, { timeout: 10000 }).toBe(119)

  // "Stop asking" turns it off on this device.
  await row(third).getByRole('checkbox').check()
  await capture.getByTestId('capture-off').click()
  await expect(capture).toHaveCount(0)
  await expect(page.getByTestId('capture-toggle')).not.toBeChecked()
  await row(third).getByRole('checkbox').uncheck()
  await row(third).getByRole('checkbox').check()
  await expect(capture).toHaveCount(0)
  expect(problems.filter((p) => !/ERR_INTERNET_DISCONNECTED|Failed to fetch/.test(p)), problems.join('\n')).toEqual([])
})

test('with several stores, all start folded until one is opened', async ({ page }) => {
  await signIn(page)
  const planned = await plannedHousehold(page)
  test.skip(planned === null, 'vote not open at this time of the week')
  const { id, week } = planned!
  await page.evaluate((hh) => localStorage.setItem('gomnom.household', hh), id)
  await expect.poll(async () => (await page.request.get(`/api/v1/households/${id}/shopping/${week}`)).status(), { timeout: 15000 }).toBe(200)
  const { body: list } = await apiCall(page, 'GET', `/households/${id}/shopping/${week}`)
  const [a, b] = (list.items as { id: string; ingredientId?: string }[]).filter((i) => i.ingredientId)
  await apiCall(page, 'POST', `/households/${id}/shopping/${week}/stores`, { items: [{ itemId: a!.id, store: 'E2E-Markt A' }, { itemId: b!.id, store: 'E2E-Markt B' }] })

  await page.goto(`/shopping/${week}`)
  const toggles = page.getByTestId('store-toggle')
  await expect(toggles).toHaveCount(3) // two stores and "no store"
  for (const tg of await toggles.all()) await expect(tg).toHaveAttribute('aria-expanded', 'false')
  // Opening one is remembered on this device.
  await toggles.filter({ hasText: 'E2E-Markt A' }).click()
  await page.reload()
  await expect(toggles.filter({ hasText: 'E2E-Markt A' })).toHaveAttribute('aria-expanded', 'true')
  await expect(toggles.filter({ hasText: 'E2E-Markt B' })).toHaveAttribute('aria-expanded', 'false')
})
