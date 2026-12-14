// SPDX-License-Identifier: MPL-2.0
import { expect, type Cookie, type Page } from '@playwright/test'
import { existsSync, readFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'

// Created by scripts/e2e.sh and the CI job before the tests run.
export const E2E_EMAIL = process.env.E2E_EMAIL ?? 'e2e@example.org'
export const E2E_PASSWORD = process.env.E2E_PASSWORD ?? 'e2e-password-123'

// The session of global-setup.ts, shared by all workers: the server allows
// 20 password sign-ins per minute and address, and the suite has more tests
// than that.
export const AUTH_FILE = join(tmpdir(), 'gomnom-e2e-session.json')
let shared: Cookie[] | null = existsSync(AUTH_FILE) ? (JSON.parse(readFileSync(AUTH_FILE, 'utf8')) as Cookie[]) : null

/**
 * Signs the page in. Tests that sign out must pass fresh, so they do not
 * end the session the other tests of the worker share.
 */
export async function signIn(page: Page, opts: { fresh?: boolean } = {}): Promise<void> {
  if (!opts.fresh && shared) {
    await page.context().addCookies(shared)
    await page.goto('/')
    await expect(page).not.toHaveURL(/\/login/)
    return
  }
  await page.goto('/login')
  await page.locator('#login-email').fill(E2E_EMAIL)
  await page.locator('#login-password').fill(E2E_PASSWORD)
  await page.locator('main form button[type=submit]').click()
  await expect(page).not.toHaveURL(/\/login/)
  if (!opts.fresh) shared = await page.context().cookies()
}

/** Console errors except the expected 401 of the anonymous session check. */
export function collectErrors(page: Page): string[] {
  const problems: string[] = []
  page.on('console', (msg) => {
    if (msg.type() === 'error' && !msg.text().includes('401')) problems.push(msg.text())
  })
  page.on('pageerror', (err) => problems.push(err.message))
  return problems
}

/** Calls the API with the page's session and CSRF token. */
export async function apiCall(page: Page, method: string, path: string, body?: unknown, headers: Record<string, string> = {}) {
  const me = await (await page.request.get('/api/v1/me')).json()
  const res = await page.request.fetch(`/api/v1${path}`, {
    method,
    headers: { 'X-CSRF-Token': me.csrfToken, 'Content-Type': 'application/json', ...headers },
    data: body === undefined ? undefined : JSON.stringify(body),
  })
  expect(res.status(), `${method} ${path}: ${await res.text()}`).toBeLessThan(300)
  return { body: res.status() === 204 ? null : await res.json(), etag: res.headers()['etag'] ?? '' }
}

/**
 * A household of its own whose vote is open now (null at times of the
 * week when the schedule does not allow it).
 */
export async function openHousehold(page: Page, name = `E2E-Plan ${Date.now()}`): Promise<{ id: string; name: string; week: string } | null> {
  const { body: h } = await apiCall(page, 'POST', '/households', { name })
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
  // The scheduler opens the vote right after the schedule change; under
  // load that can take a moment.
  for (let i = 0; i < 20; i++) {
    const { body: cycle } = await apiCall(page, 'GET', `/households/${h.id}/cycles/current`)
    if (cycle.status === 'voting') return { id: h.id, name, week: cycle.week }
    if (!['scheduled', 'generating'].includes(cycle.status)) return null
    await page.waitForTimeout(500)
  }
  return null
}

/** A household of its own with a published plan for the voted week. */
export async function plannedHousehold(page: Page): Promise<{ id: string; week: string } | null> {
  const open = await openHousehold(page)
  if (!open) return null
  const { id, week } = open
  const { body: cycle } = await apiCall(page, 'GET', `/households/${id}/cycles/${week}`)
  const votes = Object.fromEntries(cycle.proposals.map((p: { id: string }) => [p.id, 'like']))
  await apiCall(page, 'PUT', `/households/${id}/cycles/${week}/votes`, { votes })
  await apiCall(page, 'PUT', `/households/${id}/cycles/${week}/submitted`, { done: true })
  // The scheduler publishes the plan and its shopping list shortly after.
  await expect.poll(async () => (await page.request.get(`/api/v1/households/${id}/shopping/${week}`)).status(), { timeout: 15000 }).toBe(200)
  return { id, week }
}

/** Mailpit catches the e-mail of the e2e instance (see scripts/e2e.sh). */
export const MAILPIT = process.env.E2E_MAILPIT_URL ?? ''

export interface Mail {
  ID: string
  Subject: string
  To: { Address: string }[]
  Text: string
}

/** Waits for a mail to the address whose subject matches. */
export async function waitForMail(page: Page, to: string, subject: RegExp, timeout = 25_000): Promise<Mail> {
  const until = Date.now() + timeout
  while (Date.now() < until) {
    const list = await (await page.request.get(`${MAILPIT}/api/v1/messages?limit=200`)).json()
    const hit = (list.messages as Mail[]).find((m) => m.To.some((x) => x.Address === to) && subject.test(m.Subject))
    if (hit) return (await (await page.request.get(`${MAILPIT}/api/v1/message/${hit.ID}`)).json()) as Mail
    await page.waitForTimeout(500)
  }
  throw new Error(`no mail to ${to} matching ${subject}`)
}

/** Confirms the signed-in member's address through the mailed link. */
export async function confirmEmail(page: Page, email: string): Promise<void> {
  const verified = async () => !!(await apiCall(page, 'GET', '/me/notifications')).body.emailVerifiedAt
  if (await verified()) return
  await apiCall(page, 'POST', '/me/email-verification')
  const mail = await waitForMail(page, email, /bestätigen|Confirm/)
  const token = mail.Text.match(/verify-email#(\S+)/)?.[1]
  expect(token, mail.Text).toBeTruthy()
  const me = await (await page.request.get('/api/v1/me')).json()
  const res = await page.request.post('/api/v1/auth/email-verification/confirm', {
    headers: { 'X-CSRF-Token': me.csrfToken }, data: { token },
  })
  // Another test of the same account may have confirmed it meanwhile.
  if (res.status() !== 204) expect(await verified()).toBe(true)
}
