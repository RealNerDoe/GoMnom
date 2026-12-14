// SPDX-License-Identifier: MPL-2.0
import { expect, test } from '@playwright/test'
import { apiCall, collectErrors, plannedHousehold, signIn } from './helpers'

test('vote with server confirmation, vetoes and the done signal', async ({ page }) => {
  const problems = collectErrors(page)
  await signIn(page)
  await page.goto('/')

  // An own household whose vote is open right now: opens 14 days before
  // the planned week, closes the Sunday before at 22:00.
  const { body: h } = await apiCall(page, 'POST', '/households', { name: `E2E-Abstimmung ${Date.now()}` })
  const { body: current, etag } = await apiCall(page, 'GET', `/households/${h.id}`)
  const profile = {
    ...current.profile,
    schedule: {
      generationDeadline: { daysBefore: 14, time: '00:00' },
      votingOpens: { daysBefore: 14, time: '00:01' },
      votingCloses: { daysBefore: 1, time: '22:00' },
      finalization: { daysBefore: 1, time: '23:00' },
    },
  }
  await apiCall(page, 'PATCH', `/households/${h.id}`, { profile }, { 'If-Match': etag })
  await apiCall(page, 'POST', `/households/${h.id}/recipes/starter`)

  await page.evaluate((id) => localStorage.setItem('gomnom.household', id), h.id)
  await page.goto('/vote')
  await expect(page.getByTestId('cycle-status')).toBeVisible()
  const status = await page.getByTestId('cycle-status').textContent()
  // Closed only on Sundays between 22:00 and 23:00 with this schedule.
  test.skip(!/läuft|open/.test(status ?? ''), `vote not open at this time of the week (${status})`)

  const proposals = page.getByTestId('proposal')
  await expect(proposals).toHaveCount(10)
  const first = proposals.nth(0)
  await first.locator('[data-vote=love]').click()
  await expect(first.locator('[data-vote=love]')).toHaveAttribute('aria-pressed', 'true')
  // The confirmation shows at the dish that was voted on.
  await expect(first.getByTestId('vote-saved')).toBeVisible()
  await proposals.nth(1).locator('[data-vote=veto]').click()
  await expect(proposals.nth(1).locator('[data-vote=veto]')).toHaveAttribute('aria-pressed', 'true')
  await expect(page.getByTestId('participation')).toContainText(/2 Vetos|2 vetoes left/)
  // Clicking the same vote again removes it.
  await first.locator('[data-vote=love]').click()
  await expect(first.locator('[data-vote=love]')).toHaveAttribute('aria-pressed', 'false')

  // The stored state survives a reload (server confirmation, not local state).
  await page.reload()
  await expect(page.getByTestId('proposal').nth(1).locator('[data-vote=veto]')).toHaveAttribute('aria-pressed', 'true')

  // The only member is done: the vote closes early and shows the result.
  await page.getByTestId('done').click()
  await expect(page.getByTestId('cycle-status')).toHaveText(/entschieden|decided/, { timeout: 10000 })
  await expect(page.locator('.badge.win')).toHaveCount(5)
  await expect(page.getByText(/früher geschlossen|closed early/)).toBeVisible()
  // The vetoed dish did not win.
  await expect(page.getByTestId('proposal').filter({ has: page.getByText(/⛔/) }).locator('.badge.win')).toHaveCount(0)

  // The plan exists right away: five cooking events; the two batch dishes
  // share one card for their cooking and leftover day (7 days, 5 cards).
  await page.getByRole('link', { name: /Wochenplan|Meal plan/ }).click()
  const days = page.getByTestId('plan-days').locator('> li')
  // A batch that does not fit into a row goes on in the next one.
  await expect(page.getByTestId('plan-batch')).toHaveCount(2)
  await expect(page.getByTestId('plan-days').locator('[data-testid^="away-"]')).toHaveCount(7)
  await expect(page.getByTestId('cookings').locator('.list > li')).toHaveCount(5)
  // Away on the first day: a new version with fewer portions.
  const firstDay = days.nth(0)
  await firstDay.getByRole('button', { name: /nicht da|away/i }).first().click()
  await expect(firstDay.getByRole('button', { name: /doch da|home after all/ })).toBeVisible()
  await expect(page.locator('.page-head p')).toContainText(/Version 2/)
  await expect(firstDay).toContainText(/Niemand zu Hause|Nobody at home/)

  // On the day a dish is cooked, "cook now" leads to cooking mode; on
  // other days there is none.
  const firstDate = (await page.getByTestId('plan-days').locator('[data-testid^="away-"]').first().getAttribute('data-testid'))!.slice('away-'.length)
  await expect(page.locator('[data-testid^="cook-now-"]')).toHaveCount(0)
  await page.clock.setFixedTime(new Date(`${firstDate}T18:00:00`))
  await page.reload()
  await expect(page.locator('[data-testid^="cook-now-"]')).toHaveCount(1)

  // Cooking mode walks through the steps.
  await page.getByTestId('cook-1').click()
  await expect(page.getByTestId('cook-mode')).toBeVisible()
  const firstStep = await page.getByTestId('cook-step').textContent()
  await page.getByTestId('next-step').click()
  await expect(page.getByTestId('cook-step')).not.toHaveText(firstStep ?? '')

  // A personal calendar feed with dish names only.
  await page.goto('/account')
  await page.getByTestId('calendar-create').click()
  const url = await page.getByTestId('calendar-url').inputValue()
  const ics = await page.request.get(new URL(url).pathname)
  expect(ics.status()).toBe(200)
  expect(ics.headers()['content-type']).toContain('text/calendar')
  const body = await ics.text()
  expect(body).toContain('BEGIN:VEVENT')
  expect(body).not.toContain('E2E-Abstimmung')
  expect(problems, problems.join('\n')).toEqual([])
})

test('owners call off a cooking or move a batch to the next day, and undo it', async ({ page }) => {
  const problems = collectErrors(page)
  await signIn(page)
  const planned = await plannedHousehold(page)
  test.skip(planned === null, 'vote not open at this time of the week')
  const { id, week } = planned!
  await page.evaluate((hh) => localStorage.setItem('gomnom.household', hh), id)
  await page.goto(`/plan/${week}`)
  // Default template: slot 0 is the Monday batch, slot 1 the Wednesday dish.
  await page.getByTestId('cancel-1').click()
  await page.getByTestId('cancel-skip-1').click()
  await expect(page.getByTestId('plan-canceled')).toHaveCount(1)
  await expect(page.getByTestId('plan-canceled')).toContainText(/abgesagt|called off/)

  await page.getByTestId('cancel-0').click()
  await page.getByTestId('cancel-next-0').click()
  await expect(page.getByTestId('plan-canceled')).toHaveCount(2)
  await expect(page.getByTestId('plan-canceled').first()).toContainText(/Dienstag|Tuesday/)

  await page.getByTestId('restore-1').click()
  await expect(page.getByTestId('plan-canceled')).toHaveCount(1)
  expect(problems, problems.join('\n')).toEqual([])
})
