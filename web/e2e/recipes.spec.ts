// SPDX-License-Identifier: MPL-2.0
import { expect, test } from '@playwright/test'
import { collectErrors, signIn } from './helpers'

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
  await form.getByRole('button', { name: /Speichern|Save/ }).click()

  await page.getByTestId('catalog-search').fill(name)
  const row = page.getByTestId('ingredient-list').locator('li').filter({ hasText: name })
  await expect(row).toHaveCount(1)
  await row.locator('.row-button').click()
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
