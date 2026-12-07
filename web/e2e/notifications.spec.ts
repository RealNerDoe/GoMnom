// SPDX-License-Identifier: MPL-2.0
import { expect, test } from '@playwright/test'
import { apiCall, collectErrors, signIn, waitForMail } from './helpers'

test('notification settings for members and the household', async ({ page }) => {
  const problems = collectErrors(page)
  await signIn(page)
  const { body: h } = await apiCall(page, 'POST', '/households', { name: `E2E-Benachrichtigung ${Date.now()}` })
  await page.evaluate((hh) => localStorage.setItem('gomnom.household', hh), h.id)

  // Members: quiet hours and a test message (no channel set up here).
  await page.goto('/account')
  const section = page.getByTestId('notifications')
  await expect(section.getByTestId('email-status')).toContainText('e2e@example.org')
  // Quiet hours apply to the shared e2e user and would hold back the mails
  // other tests wait for, so the window always lies hours away from now.
  const hhmm = (offsetHours: number) => {
    const d = new Date(Date.now() + offsetHours * 3_600_000)
    return `${String(d.getUTCHours()).padStart(2, '0')}:${String(d.getUTCMinutes()).padStart(2, '0')}`
  }
  const quiet = { start: hhmm(8), end: hhmm(9) }
  await section.getByTestId('quiet-toggle').check()
  await section.locator('input[name=quietStart]').fill(quiet.start)
  await section.locator('input[name=quietEnd]').fill(quiet.end)
  await section.getByTestId('notification-save').click()
  await expect(section.getByRole('status')).toContainText(/gespeichert|saved/)
  await section.getByTestId('notification-test').click()
  await expect(section.getByRole('status')).toContainText(/Kein Kanal|No channel|unterwegs|on its way/)
  const { body: mine } = await apiCall(page, 'GET', '/me/notifications')
  expect(mine.quietHours).toEqual(quiet)

  // Household: reminders also by e-mail, only for owners and admins.
  await page.goto('/household/notifications')
  const settings = page.getByTestId('household-notifications')
  const reminder = settings.getByTestId('event-voting.reminder')
  await expect(reminder).toContainText(/Erinnerung|Reminder/)
  await reminder.locator('input[type=checkbox]').nth(1).check()
  await reminder.locator('select').selectOption('managers')
  await settings.getByTestId('household-notifications-save').click()
  await expect(settings.getByRole('status')).toContainText(/gespeichert|saved/)
  const { body: saved } = await apiCall(page, 'GET', `/households/${h.id}/notifications`)
  expect(saved.events['voting.reminder']).toEqual({ push: true, email: true, audience: 'managers' })

  // An invitation by e-mail carries the link; the page shows it as well.
  const invitee = `carla-${Date.now()}@example.org`
  await page.goto('/household/members')
  await page.getByTestId('invite-email').fill(invitee)
  await page.getByTestId('invite').locator('button[type=submit]').click()
  const link = await page.getByTestId('invite-link').locator('input').inputValue()
  await expect(page.getByRole('status')).toContainText(invitee)
  const mail = await waitForMail(page, invitee, /lädt dich|invites you/)
  expect(mail.Text).toContain(link)

  // A wrong confirmation link says so and does not sign anyone in.
  await page.goto('/verify-email#not-a-token')
  await expect(page.getByTestId('verify-email')).toContainText(/ungültig|invalid/)
  await expect(page).toHaveURL(/\/verify-email$/)
  expect(problems.filter((p) => !p.includes('404')), problems.join('\n')).toEqual([])
})
