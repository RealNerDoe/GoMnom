// SPDX-License-Identifier: MPL-2.0
import { expect, request, test, type Page } from '@playwright/test'
import { apiCall, collectErrors, confirmEmail, E2E_EMAIL, MAILPIT, openHousehold, signIn, waitForMail } from './helpers'

const BASE = process.env.E2E_UI_URL ?? 'http://localhost:18080'

type Call = (method: string, path: string, body?: unknown) => Promise<any> // eslint-disable-line @typescript-eslint/no-explicit-any

/** A new member who joins through an invitation, with an API session. */
async function addMember(page: Page, hh: string, i: number): Promise<Call> {
  const { body: inv } = await apiCall(page, 'POST', `/households/${hh}/invitations`, { role: 'member' })
  const ctx = await request.newContext({ baseURL: BASE })
  const res = await ctx.post('/api/v1/invitations/register', {
    data: { token: inv.token, email: `m${i}-${Date.now()}@example.org`, displayName: `Mitglied ${i}`, password: 'member-password-123', locale: 'de' },
  })
  expect(res.status(), await res.text()).toBe(200)
  const me = await res.json()
  return async (method, path, body) => {
    const r = await ctx.fetch(`/api/v1${path}`, {
      method, headers: { 'X-CSRF-Token': me.csrfToken, 'Content-Type': 'application/json' },
      data: body === undefined ? undefined : JSON.stringify(body),
    })
    expect(r.status(), `${method} ${path}: ${await r.text()}`).toBeLessThan(300)
    return r.status() === 204 ? null : r.json()
  }
}

async function waitForStatus(owner: Call, path: string, statuses: string[]) {
  for (let i = 0; i < 60; i++) {
    const c = await owner('GET', path)
    if (statuses.includes(c.status)) return c
    await new Promise((r) => setTimeout(r, 500))
  }
  throw new Error(`cycle never reached ${statuses.join('/')}`)
}

/**
 * A whole week: everyone votes the same (a tie at every boundary), the
 * tie is resolved by lot (2 members) or a runoff (5 members), the plan is
 * published and mailed, the shopping list works offline, the dish is
 * cooked and rated.
 */
// One after the other: both confirm the same e-mail address.
test.describe.configure({ mode: 'serial' })

for (const size of [2, 5]) {
  test(`a full week with ${size} members`, async ({ page }) => {
    test.setTimeout(90_000)
    const problems = collectErrors(page)
    await signIn(page)
    const open = await openHousehold(page, `E2E-Woche ${size} ${Date.now()}`)
    test.skip(open === null, 'vote not open at this time of the week')
    const { id, name, week } = open!
    await page.evaluate((hh) => localStorage.setItem('gomnom.household', hh), id)
    if (MAILPIT) await confirmEmail(page, E2E_EMAIL)

    const owner: Call = async (method, path, body) => (await apiCall(page, method, path, body)).body
    const everyone: Call[] = [owner]
    for (let i = 1; i < size; i++) everyone.push(await addMember(page, id, i))
    const base = `/households/${id}/cycles/${week}`

    // Everyone likes everything: tied at every boundary.
    const cycle = await owner('GET', base)
    const votes = Object.fromEntries(cycle.proposals.map((p: { id: string }) => [p.id, 'like']))
    for (const m of everyone) {
      await m('PUT', `${base}/votes`, { votes })
      await m('PUT', `${base}/submitted`, { done: true })
    }
    let c = await waitForStatus(owner, base, ['published', 'runoff'])
    if (size >= 3) {
      // Three or more voters settle a tie by a runoff, not by lot.
      expect(c.status).toBe('runoff')
      await page.goto(`/vote/${week}`)
      await expect(page.getByTestId('runoff').first()).toBeVisible()
      for (const r of c.runoffs) {
        for (const m of everyone) await m('PUT', `${base}/runoff/${r.class}`, { picks: r.candidates.slice(0, r.pick) })
      }
      for (const m of everyone) await m('PUT', `${base}/submitted`, { done: true })
      c = await waitForStatus(owner, base, ['published'])
      expect(c.decisions.single.round).toBe(2)
    } else {
      expect(c.status).toBe('published')
      expect(c.decisions.single.drawn?.length ?? 0).toBeGreaterThan(0)
    }

    // The plan exists, and the owner got it by e-mail.
    const plan = await owner('GET', `/households/${id}/plans/${week}`)
    expect(plan.cookings.length).toBeGreaterThan(0)
    if (MAILPIT) await waitForMail(page, E2E_EMAIL, new RegExp(`${name}.*(Wochenplan|Meal plan)`))

    // Shopping offline: a checked item reaches the server after reconnecting.
    await page.goto(`/shopping/${week}`)
    const items = page.getByTestId('shopping-item')
    await expect(items.first()).toBeVisible()
    const checkedBefore = (await owner('GET', `/households/${id}/shopping/${week}`)).items.filter((x: { checked: boolean }) => x.checked).length
    await page.context().setOffline(true)
    await items.first().getByRole('checkbox').check()
    await expect(page.getByTestId('shopping-offline')).toBeVisible()
    await page.context().setOffline(false)
    await expect(page.getByTestId('shopping-offline')).toHaveCount(0, { timeout: 15_000 })
    const list = await owner('GET', `/households/${id}/shopping/${week}`)
    expect(list.items.filter((x: { checked: boolean }) => x.checked).length).toBe(checkedBefore + 1)

    // Cooked, then everyone who ate rates it; the household sees the summary.
    const cooking = plan.cookings[0]
    await owner('POST', `/households/${id}/plans/${week}/cookings/${cooking.slotIndex}/cooked`)
    await page.goto('/ratings')
    const form = page.getByTestId('rating-form').filter({ hasText: cooking.title })
    await form.getByTestId('taste-5').click()
    await form.getByTestId('repeat-yes').click()
    await form.getByTestId('rating-save').click()
    await expect(page.getByTestId('rating-history')).toContainText(cooking.title)
    for (const m of everyone.slice(1)) await m('PUT', `/households/${id}/ratings/${week}/${cooking.slotIndex}`, { taste: 3, repeat: 'maybe' })
    const summary = await owner('GET', `/households/${id}/recipes/${cooking.recipeId}/rating-summary`)
    expect(summary.count).toBe(size)
    expect(problems.filter((p) => !p.includes('ERR_INTERNET_DISCONNECTED')), problems.join('\n')).toEqual([])
  })
}
