// SPDX-License-Identifier: MPL-2.0
import { expect, test } from '@playwright/test'
import { apiCall, collectErrors, signIn } from './helpers'

const BASE = process.env.E2E_UI_URL ?? 'http://localhost:18080'

test('household management behind the gear, tabs arranged per member', async ({ page, browser }) => {
  // A member of their own: changing the tabs must not affect other tests.
  await signIn(page)
  const { body: hh } = await apiCall(page, 'POST', '/households', { name: `E2E-Nav ${Date.now()}` })
  const { body: inv } = await apiCall(page, 'POST', `/households/${hh.id}/invitations`, { role: 'member' })
  const ctx = await browser.newContext({ baseURL: BASE, locale: 'de-DE' })
  const res = await ctx.request.post('/api/v1/invitations/register', {
    data: { token: inv.token, email: `nav-${Date.now()}@example.org`, displayName: 'Navi', password: 'member-password-123', locale: 'de' },
  })
  expect(res.status(), await res.text()).toBe(200)
  const member = await ctx.newPage()
  const problems = collectErrors(member)

  // Five main tabs; everything else sits in the household management.
  await member.goto('/')
  await expect(member).toHaveURL(/\/overview$/)
  const tabs = member.getByRole('navigation', { name: 'Hauptnavigation' }).getByRole('link')
  await expect(tabs).toHaveText(['Übersicht', 'Abstimmung', 'Wochenplan', 'Einkauf', 'Bewertungen'])
  await member.getByTestId('manage-household').click()
  await expect(member).toHaveURL(/\/household$/)
  const manage = member.getByTestId('manage-nav')
  await expect(manage.getByRole('link')).toHaveText(['Rezepte', 'Zutaten', 'Vorrat', 'Allgemein', 'Mitglieder', 'Ernährungsziel', 'Empfehlungen', 'Benachrichtigungen', 'KI'])
  await manage.getByRole('link', { name: 'Rezepte' }).click()
  await expect(member).toHaveURL(/\/recipes$/)
  await expect(manage.getByRole('link', { name: 'Rezepte' })).toHaveClass(/is-active/)

  // Shopping first, ratings hidden: the start page follows.
  await member.goto('/account')
  const section = member.getByTestId('nav-tabs')
  for (let i = 0; i < 3; i++) await section.getByRole('button', { name: 'Einkauf nach oben' }).click()
  await section.getByRole('checkbox', { name: 'Bewertungen' }).uncheck()
  await section.getByRole('button', { name: 'Speichern' }).click()
  await expect(section.getByRole('status')).toContainText('Einkauf')
  await expect(tabs).toHaveText(['Einkauf', 'Übersicht', 'Abstimmung', 'Wochenplan'])
  await member.goto('/')
  await expect(member).toHaveURL(/\/shopping$/)

  // The last visible tab cannot be hidden.
  await member.goto('/account')
  for (const name of ['Einkauf', 'Übersicht', 'Abstimmung']) await section.getByRole('checkbox', { name }).uncheck()
  await expect(section.getByRole('checkbox', { name: 'Wochenplan' })).toBeDisabled()
  // The household has no plan yet: the shopping page's 404 is expected.
  expect(problems.filter((p) => !p.includes('404')), problems.join('\n')).toEqual([])
  await ctx.close()
})

test('own allergies have their own page in the user menu', async ({ page }) => {
  const problems = collectErrors(page)
  await signIn(page)
  await page.goto('/')
  await page.getByTestId('user-menu').locator('.menu-trigger').click()
  await page.getByTestId('menu-allergies').click()
  await expect(page).toHaveURL(/\/allergies$/)
  // Allergies belong to the account (ADR 0012) and reach every household
  // of the shared e2e user, so the test uses an allergen no test recipe
  // contains and removes it again.
  const box = page.getByTestId('my-allergens')
  await box.getByText(/Weichtiere|Molluscs/).click()
  // One save button for allergens and excluded ingredients.
  await page.getByTestId('save-allergens').click()
  await expect(page.getByTestId('my-diet').getByRole('status')).toBeVisible()
  await page.reload()
  await expect(box.locator('input[value=molluscs]')).toBeChecked()
  await box.getByText(/Weichtiere|Molluscs/).click()
  await page.getByTestId('save-allergens').click()
  await expect(page.getByTestId('my-diet').getByRole('status')).toBeVisible()
  expect(problems, problems.join('\n')).toEqual([])
})

test('narrow screens pick the management page from one grouped select', async ({ page }) => {
  const problems = collectErrors(page)
  await page.setViewportSize({ width: 390, height: 844 })
  await signIn(page)
  await page.goto('/household')
  await expect(page.getByTestId('manage-nav')).toBeHidden()
  const select = page.getByTestId('manage-select')
  await expect(select).toBeVisible()
  await expect(select).toHaveValue('/household')
  await expect(select.locator('optgroup')).toHaveCount(2)
  await select.selectOption('/household/nutrition')
  await expect(page).toHaveURL(/\/household\/nutrition$/)
  await expect(select).toHaveValue('/household/nutrition')
  // A sub-page keeps its section selected.
  await page.goto('/recipes/new')
  await expect(select).toHaveValue('/recipes')
  expect(problems, problems.join('\n')).toEqual([])
})

test('the diet is one level; intolerances add to it', async ({ page }) => {
  const problems = collectErrors(page)
  await signIn(page)
  const { body: h } = await apiCall(page, 'POST', '/households', { name: `E2E-Diät ${Date.now()}` })
  // Several levels from an older client: only the strictest is kept.
  const { body: cur, etag } = await apiCall(page, 'GET', `/households/${h.id}`)
  const { body: saved } = await apiCall(page, 'PATCH', `/households/${h.id}`,
    { profile: { ...cur.profile, dietTags: ['vegetarian', 'pescatarian', 'vegan'] } }, { 'If-Match': etag })
  expect(saved.profile.dietTags).toEqual(['vegan'])

  await page.evaluate((hh) => localStorage.setItem('gomnom.household', hh), h.id)
  await page.goto('/household')
  const level = page.getByTestId('diet-level')
  await expect(level.getByRole('radio', { name: /Vegan/ })).toBeChecked()
  await level.getByRole('radio', { name: /Vegetarisch|Vegetarian/ }).check()
  await page.locator('label.chip').filter({ hasText: /Glutenfrei|Gluten-free/ }).click()
  await page.getByTestId('household-form').getByRole('button', { name: /Speichern|Save/ }).last().click()
  await expect(page.getByRole('status')).toBeVisible()
  const { body: after } = await apiCall(page, 'GET', `/households/${h.id}`)
  expect([...after.profile.dietTags].sort()).toEqual(['gluten_free', 'vegetarian'])
  expect(problems, problems.join('\n')).toEqual([])
})
