// SPDX-License-Identifier: MPL-2.0
import { expect, test } from '@playwright/test'
import { apiCall, collectErrors, signIn } from './helpers'

// All tests share the e2e household; they run one after another.
test.describe.configure({ mode: 'serial' })

test('starter recipes, search, detail and exact scaling', async ({ page }) => {
  const problems = collectErrors(page)
  await signIn(page)
  await page.goto('/recipes')
  // Wait until the page shows either the archive or the empty state; the
  // current household may be a fresh one from another test.
  const starters = page.getByTestId('add-starters')
  await expect(starters.or(page.getByTestId('recipe-list'))).toBeVisible()
  if (await starters.isVisible()) await starters.click()
  await expect(page.getByTestId('recipe-list').locator('li')).not.toHaveCount(0)

  await page.getByTestId('recipe-search').fill('linsen dal')
  await expect(page.getByTestId('recipe-list').locator('li')).toHaveCount(1)
  await page.getByRole('link', { name: /Rote-Linsen-Dal/ }).click()

  const detail = page.getByTestId('recipe-detail')
  await expect(detail.getByRole('heading', { level: 1 })).toHaveText('Rote-Linsen-Dal')
  await expect(page.getByTestId('servings')).toContainText('4')
  await expect(page.getByTestId('ingredients').first().locator('li').first()).toContainText(/250\s*g/)

  // 250 g for 4 servings becomes 312.5 g for 5: exact, then formatted.
  await page.getByRole('button', { name: '+1' }).click()
  await expect(page.getByTestId('servings')).toContainText('5')
  await expect(page.getByTestId('ingredients').first().locator('li').first()).toContainText(/312[,.]5\s*g/)

  // Without prices the cost is unknown, never 0 €.
  await expect(page.getByTestId('cost-per-serving')).toHaveText(/unbekannt|unknown/)

  await page.getByTestId('favorite').click()
  await expect(page.getByTestId('favorite')).toHaveAttribute('aria-pressed', 'true')
  expect(problems, problems.join('\n')).toEqual([])
})

test('create a recipe with an unmapped line and save a second version', async ({ page }) => {
  const problems = collectErrors(page)
  await signIn(page)
  const title = `E2E-Suppe ${Date.now()}`
  await page.goto('/recipes/new')
  await page.locator('#r-title').fill(title)

  const lines = page.getByTestId('ingredient-lines').locator('li')
  await lines.nth(0).locator('.amount-input').fill('2')
  await lines.nth(0).locator('select').selectOption('piece')
  const picker = lines.nth(0).getByRole('combobox', { name: /Zutat|Ingredient/ })
  await picker.fill('Zwieb')
  await page.getByRole('option', { name: /^(Zwiebel|Onion)$/ }).click()
  await expect(picker).toHaveValue(/^(Zwiebel|Onion)$/)

  await lines.nth(1).locator('.amount-input').fill('1')
  await lines.nth(1).getByRole('combobox', { name: /Zutat|Ingredient/ }).fill('Prise Liebe')
  await expect(lines.nth(1).locator('.line-status')).toHaveClass(/warn/)

  await page.locator('#step-0').fill('Alles kochen.')
  await page.getByTestId('save-recipe').click()

  const detail = page.getByTestId('recipe-detail')
  await expect(detail.getByRole('heading', { level: 1 })).toHaveText(title)
  await expect(detail.getByText(/nicht im Katalog|not in the catalog/)).toBeVisible()

  await page.getByTestId('edit-recipe').click()
  await page.locator('#r-servings').fill('6')
  await page.locator('#r-note').fill('mehr Portionen')
  await page.getByTestId('save-recipe').click()
  await expect(page.getByTestId('servings')).toContainText('6')

  await page.getByTestId('show-versions').click()
  await expect(page.getByTestId('versions').locator('li')).toHaveCount(2)
  await expect(page.getByTestId('versions')).toContainText('mehr Portionen')
  // Version 1 stays as it was.
  await page.getByTestId('versions').getByRole('link', { name: /Version 1/ }).click()
  await expect(page.getByTestId('servings')).toContainText('4')
  expect(problems, problems.join('\n')).toEqual([])
})

test('a recipe only to look up stays out of votes', async ({ page }) => {
  const problems = collectErrors(page)
  await signIn(page)
  const title = `E2E-Kuchen ${Date.now()}`
  await page.goto('/recipes/new')
  await page.locator('#r-title').fill(title)
  const lines = page.getByTestId('ingredient-lines').locator('li')
  await lines.nth(0).locator('.amount-input').fill('2')
  await lines.nth(0).locator('select').selectOption('piece')
  await lines.nth(0).getByRole('combobox', { name: /Zutat|Ingredient/ }).fill('Ei')
  await page.locator('#step-0').fill('Backen.')
  await page.getByText(/^(In Abstimmungen vorschlagen|Propose in votes)$/).click()
  await expect(page.getByTestId('in-votes')).not.toBeChecked()
  await page.getByTestId('save-recipe').click()

  const detail = page.getByTestId('recipe-detail')
  await expect(detail.getByRole('heading', { level: 1 })).toHaveText(title)
  await expect(page.getByTestId('not-in-votes')).toBeVisible()
  await expect(page.getByTestId('recurrence').locator('option[value="2"]')).toBeDisabled()

  // The list marks it and filters by it.
  await page.goto('/recipes')
  await page.getByTestId('votes-filter').selectOption('out')
  await page.getByTestId('recipe-search').fill(title)
  const list = page.getByTestId('recipe-list').locator('li')
  await expect(list).toHaveCount(1)
  await expect(list.first().getByTestId('not-in-votes')).toBeVisible()
  await page.getByTestId('votes-filter').selectOption('in')
  await expect(page.getByText(/Keine Rezepte gefunden|No recipes found/)).toBeVisible()

  // Let in again from the recipe page.
  await page.getByTestId('votes-filter').selectOption('')
  await list.first().getByRole('link').click()
  await page.getByTestId('let-into-votes').click()
  await expect(page.getByTestId('not-in-votes')).toHaveCount(0)
  await expect(page.getByTestId('recurrence').locator('option[value="2"]')).toBeEnabled()
  expect(problems, problems.join('\n')).toEqual([])
})

test('own ingredient with a price', async ({ page }) => {
  const problems = collectErrors(page)
  await signIn(page)
  const name = `E2E-Seitan ${Date.now()}`
  await page.goto('/ingredients')
  await page.getByTestId('new-ingredient').click()
  const form = page.getByTestId('ingredient-form')
  await form.locator('#i-de').fill(name)
  await form.locator('#i-cat').selectOption('chilled')
  // An impossible density is marked at the field, not only in a general message.
  await form.locator('#i-dens').fill('250')
  await form.getByRole('button', { name: /Speichern|Save/ }).click()
  await expect(form.locator('#i-dens')).toHaveAttribute('aria-invalid', 'true')
  await expect(form.locator('.field-error')).toContainText(/25/)
  await form.locator('#i-dens').fill('')
  // Package sizes: 1 pack = 200 g and 1 can = 400 g.
  const sizes = form.getByTestId('package-sizes')
  await sizes.getByTestId('add-package').click()
  await sizes.getByRole('textbox', { name: /Inhalt 1|Content 1/ }).fill('200')
  await sizes.getByTestId('add-package').click()
  await sizes.getByRole('combobox', { name: /Verkaufseinheit 2|Sales unit 2/ }).selectOption('can')
  await sizes.getByRole('textbox', { name: /Inhalt 2|Content 2/ }).fill('400')
  await form.getByRole('button', { name: /Speichern|Save/ }).click()

  await page.getByTestId('catalog-search').fill(name)
  const row = page.getByTestId('ingredient-list').locator('li').filter({ hasText: name })
  await expect(row).toHaveCount(1)
  await row.locator('.row-button').click()
  await expect(row).toContainText(/1 (Packung|pack) = 200 g/)
  await expect(row).toContainText(/1 (Dose|can) = 400 g/)
  const priceForm = row.getByTestId('price-form')
  await priceForm.getByRole('textbox', { name: /Preis|Price/ }).fill('2,49')
  await priceForm.getByRole('textbox', { name: /Menge|Amount/ }).fill('250')
  await priceForm.locator('select').selectOption('g')
  await priceForm.getByRole('button').click()
  await expect(page.getByRole('status')).toBeVisible()
  await expect(row.locator('.price')).toContainText(/2[,.]49/)
  await expect(row.getByTestId('price-status')).toContainText(/aktuellen|current/)

  // A reference price for when the observations get old (ADR 0018).
  const refForm = row.getByTestId('reference-form')
  await refForm.getByRole('textbox', { name: /Referenzpreis|Reference price/ }).fill('9,90')
  await refForm.getByRole('textbox', { name: /^(Quelle|Source)$/ }).fill('Website eines Markts')
  await refForm.getByRole('button', { name: /speichern|Save/ }).click()
  await expect(row.getByText(/9[,.]90/)).toBeVisible()

  // Official values need a reference; an estimate does not.
  const nutForm = row.getByTestId('nutrition-form')
  await nutForm.getByRole('textbox', { name: /Fett|Fat/ }).first().fill('2')
  await nutForm.locator('select[name="basis"]').selectOption('official')
  await nutForm.getByRole('textbox', { name: /^(Quelle|Source)$/ }).fill('BLS')
  await expect(nutForm.getByRole('button', { name: /eintragen|Enter own/ })).toBeDisabled()
  await nutForm.locator('select[name="basis"]').selectOption('estimated')
  await nutForm.getByRole('button', { name: /eintragen|Enter own/ }).click()
  await expect(row.getByTestId('nutrition-meta')).toContainText(/Schätzung|estimate/)
  // The 422 of the impossible density above is expected.
  const unexpected = problems.filter((p) => !p.includes('422'))
  expect(unexpected, unexpected.join('\n')).toEqual([])
})

test('excluded recipes are hidden, incomplete ones marked and listed on the overview', async ({ page }) => {
  const problems = collectErrors(page)
  await signIn(page)
  // An own household: vegetarian, only a stove.
  const { body: h } = await apiCall(page, 'POST', '/households', { name: `E2E-Abstimmung ${Date.now()}` })
  const { body: current, etag } = await apiCall(page, 'GET', `/households/${h.id}`)
  await apiCall(page, 'PATCH', `/households/${h.id}`, { profile: { ...current.profile, dietTags: ['vegetarian'], devices: ['stove'] } }, { 'If-Match': etag })
  const base = { language: 'de', servings: 2, activeMinutes: 5, totalMinutes: 15, tags: [], batchSuitable: false, shelfLifeDays: 1, steps: [{ text: 'Kochen.' }] }
  const lentils = { ingredientId: 'red_lentils', name: 'Rote Linsen', amount: '100', unit: 'g' }
  const add = async (title: string, devices: string[], ingredients: object[]) =>
    (await apiCall(page, 'POST', `/households/${h.id}/recipes`, { content: { ...base, title, devices, ingredients } })).body
  await add('E2E Linsen', ['stove'], [lentils])
  const unmapped = await add('E2E Linsen mit Schwarzkümmel', ['stove'], [lentils, { name: 'Schwarzkümmel', amount: '1', unit: 'tsp' }])
  await add('E2E Linsen aus dem Ofen', ['oven'], [lentils])
  await page.evaluate((hh) => localStorage.setItem('gomnom.household', hh), h.id)

  // The recipe a rule excludes is hidden until asked for.
  await page.goto('/recipes')
  const card = (title: RegExp) => page.getByTestId('recipe-list').getByRole('link', { name: title })
  await expect(card(/^E2E Linsen 2/)).toBeVisible()
  await expect(page.getByTestId('excluded-hint')).toContainText(/Ein Rezept|One recipe/)
  await expect(page.getByTestId('excluded-hint')).toContainText(/Gerät|appliance/)
  await expect(card(/^E2E Linsen aus dem Ofen/)).toHaveCount(0)
  await expect(card(/^E2E Linsen 2/)).not.toHaveClass(/incomplete|excluded/)
  await expect(card(/^E2E Linsen mit Schwarzkümmel/)).toHaveClass(/incomplete/)
  // The checkbox of a chip is hidden; people click the chip.
  await page.getByTestId('excluded-hint').locator('label.chip').click()
  await expect(page.getByTestId('show-excluded')).toBeChecked()
  await expect(card(/^E2E Linsen aus dem Ofen/)).toHaveClass(/excluded/)
  await expect(card(/^E2E Linsen aus dem Ofen/).getByTestId('blocked-note')).toContainText(/Gerät|appliance/)

  // The overview asks to act on the incomplete one only.
  await page.goto('/overview')
  const action = page.getByTestId('home-action')
  await expect(action.locator('li')).toHaveCount(1)
  await expect(action).toContainText(/1 Zutat zuordnen|Map 1 ingredient/)
  await action.getByRole('link', { name: 'E2E Linsen mit Schwarzkümmel' }).click()
  await expect(page).toHaveURL(new RegExp(`/recipes/${unmapped.id}$`))
  await expect(page.getByTestId('recipe-blocked')).toContainText(/außerhalb des Katalogs|outside the catalog/)
  expect(problems, problems.join('\n')).toEqual([])
})

test('built-in ingredients show their synonyms, long lists folded', async ({ page }) => {
  await signIn(page)
  await page.goto('/ingredients')
  const open = async (name: RegExp) => {
    await page.getByTestId('catalog-search').fill('')
    const row = page.getByTestId('ingredient-list').locator('li').filter({ has: page.locator('.row-button', { hasText: name }) }).first()
    await row.locator('.row-button').click()
    return row.getByTestId('synonyms')
  }
  // Risotto rice: three synonyms in one line.
  const short = await open(/^Risottoreis|^Risotto rice/)
  await expect(short).toContainText('arborio')
  await expect(short.locator('details')).toHaveCount(0)
  // Rice: six synonyms, folded until opened.
  const long = await open(/^Reis\b|^Rice\b/)
  await expect(long.locator('summary')).toContainText('(6)')
  await expect(long.getByText('basmatireis')).toBeHidden()
  await long.locator('summary').click()
  await expect(long.getByText('basmatireis')).toBeVisible()
})

test('a missing ingredient is added at the recipe line, nutrition now or later', async ({ page }) => {
  const problems = collectErrors(page)
  await signIn(page)
  const { body: h } = await apiCall(page, 'POST', '/households', { name: `E2E-Neue-Zutat ${Date.now()}` })
  const content = {
    title: 'E2E Pak Choi mit Erdnussöl', language: 'de', servings: 2, activeMinutes: 10, totalMinutes: 20, tags: [], devices: ['stove'],
    batchSuitable: false, shelfLifeDays: 1, steps: [{ text: 'Braten.' }],
    ingredients: [
      { ingredientId: 'onion', name: 'Zwiebel', amount: '1', unit: 'piece' },
      { name: 'Erdnussöl', amount: '30', unit: 'g' },
      { name: 'Pak Choi', amount: '600', unit: 'g' },
    ],
  }
  const { body: recipe } = await apiCall(page, 'POST', `/households/${h.id}/recipes`, { content })
  await page.evaluate((hh) => localStorage.setItem('gomnom.household', hh), h.id)

  // From the recipe page straight to the form at that line.
  await page.goto(`/recipes/${recipe.id}`)
  await page.getByRole('link', { name: /Als Zutat anlegen|Add as an ingredient/ }).first().click()
  const form = page.getByTestId('quick-ingredient')
  await expect(form).toContainText('Erdnussöl')
  await expect(form.getByTestId('qi-save')).toBeDisabled() // nutrition or "later" first
  await form.locator('label.chip').filter({ hasText: /Erdnüsse|Peanuts/ }).click()
  await form.getByTestId('qi-kcal').fill('884')
  await form.getByTestId('qi-fat').fill('100')
  await form.getByTestId('qi-source').fill('Packung')
  await form.getByTestId('qi-source-ref').fill('Erdnussöl 500 ml')
  await form.getByTestId('qi-save').click()
  await expect(form).toHaveCount(0)

  // Pak Choi without nutrition, on purpose.
  await page.getByTestId('add-to-catalog-2').click()
  await form.getByTestId('qi-later').check()
  await form.getByTestId('qi-save').click()
  await expect(form).toHaveCount(0)
  await page.getByTestId('save-recipe').click()
  await expect(page.getByTestId('recipe-detail')).toBeVisible()
  await expect(page.getByTestId('recipe-detail').getByText(/nicht im Katalog|not in the catalog/)).toHaveCount(0)
  await expect(page.getByTestId('recipe-detail')).toContainText(/Erdnüsse|Peanuts/)

  // The overview reminds of the missing nutrition and leads to the ingredient.
  await page.goto('/overview')
  const reminder = page.getByTestId('home-action')
  await expect(reminder.getByTestId('home-no-nutrition')).toBeVisible()
  await expect(reminder.getByRole('link', { name: 'Erdnussöl' })).toHaveCount(0)
  await reminder.getByRole('link', { name: 'Pak Choi' }).click()
  await expect(page).toHaveURL(/\/ingredients\?open=/)
  await expect(page.getByTestId('ingredient-detail')).toBeVisible()
  expect(problems, problems.join('\n')).toEqual([])
})
