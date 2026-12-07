// SPDX-License-Identifier: MPL-2.0
import AxeBuilder from '@axe-core/playwright'
import { expect, test, type Page } from '@playwright/test'
import { apiCall, plannedHousehold, signIn } from './helpers'

async function audit(page: Page, path: string): Promise<string[]> {
  await page.goto(path)
  await page.locator('main').waitFor()
  await page.waitForLoadState('networkidle')
  const res = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa']).analyze()
  return res.violations
    .filter((v) => v.impact === 'critical' || v.impact === 'serious')
    .map((v) => `${path}: [${v.impact}] ${v.id} – ${v.help} (${v.nodes.slice(0, 3).map((n) => n.target.join(' ')).join(', ')})`)
}

test('core screens have no serious or critical accessibility findings', async ({ page }) => {
  test.setTimeout(90_000)
  const findings: string[] = []
  findings.push(...(await audit(page, '/login')))
  await signIn(page)
  const planned = await plannedHousehold(page)
  if (planned) await page.evaluate((hh) => localStorage.setItem('gomnom.household', hh), planned.id)
  // With the nutrition target on, the plan also shows its comparison.
  if (planned) {
    await apiCall(page, 'PUT', `/households/${planned.id}/nutrition-target`, {
      enabled: true, preset: 'balanced', protein: 20, fat: 30, carbs: 50, weekTolerance: 5, dayTolerance: 10,
      fiberPerPortion: 10, saltMaxPerPortion: 2, sugarMaxPerPortion: 15,
      groupGoals: { vegetables: { minDays: 7, maxDays: 0 }, legumes: { minDays: 1, maxDays: 0 }, fish: { minDays: 1, maxDays: 0 }, meat: { minDays: 0, maxDays: 2 } },
    }, { 'If-Match': '"v0"' })
  }
  const { body: recipes } = await (async () => ({ body: await (await page.request.get(`/api/v1/households/${planned?.id ?? ''}/recipes?limit=1`)).json() }))()
  const screens = ['/', '/recipes', '/ingredients', '/pantry', '/ratings', '/household', '/household/members', '/household/nutrition', '/household/recommendations', '/household/notifications', '/household/ai', '/household/integrations', '/household/integrations/new', '/account', '/allergies']
  if (planned) screens.push(`/vote/${planned.week}`, `/plan/${planned.week}`, `/shopping/${planned.week}?check=1`)
  if (recipes?.items?.[0]) screens.push(`/recipes/${recipes.items[0].id}`)
  for (const path of screens) findings.push(...(await audit(page, path)))
  expect(findings, findings.join('\n')).toEqual([])
})

test('keyboard: skip link and visible focus', async ({ page }) => {
  await signIn(page)
  await page.goto('/')
  await page.keyboard.press('Tab')
  const skip = page.getByRole('link', { name: /Zum Inhalt|Skip to content/ })
  await expect(skip).toBeFocused()
  await page.keyboard.press('Enter')
  await expect(page.locator('main')).toBeFocused()
  // Every focusable control shows a focus ring.
  await page.keyboard.press('Tab')
  const outline = await page.evaluate(() => {
    const el = document.activeElement as HTMLElement
    const s = getComputedStyle(el)
    return s.outlineStyle !== 'none' && s.outlineWidth !== '0px' ? 'outline' : s.boxShadow !== 'none' ? 'shadow' : 'none'
  })
  expect(outline).not.toBe('none')
})

test('after logout no API data is left in caches or storage', async ({ page }) => {
  await signIn(page, { fresh: true })
  await page.goto('/shopping')
  await page.goto('/')
  await page.getByRole('button', { name: /Kontomenü|Account menu/ }).click()
  await page.getByRole('menuitem', { name: /Abmelden|Sign out/ }).click()
  await expect(page).toHaveURL(/\/login/)
  const leftovers = await page.evaluate(async () => {
    const urls: string[] = []
    for (const name of await caches.keys()) {
      for (const req of await (await caches.open(name)).keys()) if (new URL(req.url).pathname.startsWith('/api/')) urls.push(req.url)
    }
    const stored = Object.keys(localStorage).filter((k) => k.startsWith('gomnom.shopping.') || k.startsWith('gomnom.push.'))
    return [...urls, ...stored]
  })
  expect(leftovers).toEqual([])
})
