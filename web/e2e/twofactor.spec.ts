// SPDX-License-Identifier: MPL-2.0
import { createHmac } from 'node:crypto'
import { expect, test } from '@playwright/test'
import { apiCall, collectErrors, signIn } from './helpers'

const BASE = process.env.E2E_UI_URL ?? 'http://localhost:18080'

function base32Decode(s: string): Buffer {
  const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567'
  let bits = ''
  for (const c of s.replace(/=+$/, '')) bits += alphabet.indexOf(c).toString(2).padStart(5, '0')
  const bytes: number[] = []
  for (let i = 0; i + 8 <= bits.length; i += 8) bytes.push(parseInt(bits.slice(i, i + 8), 2))
  return Buffer.from(bytes)
}

/** RFC 6238 code for the time step `offset` steps from now. */
function totp(secret: string, offset = 0): string {
  const step = Math.floor(Date.now() / 30000) + offset
  const msg = Buffer.alloc(8)
  msg.writeBigUInt64BE(BigInt(step))
  const mac = createHmac('sha1', base32Decode(secret)).update(msg).digest()
  const off = mac[mac.length - 1]! & 0x0f
  return String((mac.readUInt32BE(off) & 0x7fffffff) % 1_000_000).padStart(6, '0')
}

test('an authenticator app makes the password sign-in two-step', async ({ page, browser }) => {
  // An account of its own: the shared e2e user must keep signing in with the password only.
  await signIn(page)
  const { body: hh } = await apiCall(page, 'POST', '/households', { name: `E2E-2FA ${Date.now()}` })
  const { body: inv } = await apiCall(page, 'POST', `/households/${hh.id}/invitations`, { role: 'member' })
  const email = `totp-${Date.now()}@example.org`
  const password = 'member-password-123'
  const ctx = await browser.newContext({ baseURL: BASE, locale: 'en-US' })
  const res = await ctx.request.post('/api/v1/invitations/register', {
    data: { token: inv.token, email, displayName: 'Tia', password, locale: 'en' },
  })
  expect(res.status(), await res.text()).toBe(200)
  const member = await ctx.newPage()
  const problems = collectErrors(member)

  await member.goto('/account')
  const section = member.getByTestId('totp')
  await section.getByTestId('totp-start').click()
  await expect(section.getByRole('img', { name: /QR code/ })).toBeVisible()
  await section.getByText(/enter the key by hand/i).click()
  const secret = ((await section.getByTestId('totp-secret').textContent()) ?? '').trim()
  expect(secret).toMatch(/^[A-Z2-7]{32}$/)
  await section.getByLabel('Code from the authenticator app').fill('000000')
  await section.getByTestId('totp-confirm').click()
  await expect(section.getByRole('alert')).toContainText('does not match')
  await section.getByLabel('Code from the authenticator app').fill(totp(secret))
  await section.getByTestId('totp-confirm').click()
  // The first setup also creates recovery codes.
  await expect(member.getByTestId('recovery-codes').locator('li')).toHaveCount(10)
  await member.getByTestId('recovery-codes').getByRole('button', { name: 'I have saved them' }).click()
  await expect(section).toContainText('Active since')

  await member.getByTestId('user-menu').locator('.menu-trigger').click()
  await member.getByRole('menuitem', { name: /sign out/i }).click()
  await expect(member).toHaveURL(/\/login/)

  await member.locator('#login-email').fill(email)
  await member.locator('#login-password').fill(password)
  await member.locator('main form button[type=submit]').click()
  const step = member.getByTestId('second-factor')
  await expect(step).toBeVisible()
  await expect(member.getByRole('heading', { name: 'Second step' })).toBeVisible()
  await step.getByLabel('Code from the authenticator app').fill('000000')
  await step.getByRole('button', { name: 'Confirm' }).click()
  await expect(step.getByRole('alert')).toContainText('wrong')
  // The code used for the setup is spent; the next time step is accepted.
  await step.getByLabel('Code from the authenticator app').fill(totp(secret, 1))
  await step.getByRole('button', { name: 'Confirm' }).click()
  await expect(member).not.toHaveURL(/\/login/)
  await expect(member.getByTestId('user-menu')).toBeVisible()
  expect(problems.filter((p) => !p.includes('the server responded with a status of'))).toEqual([])
  await ctx.close()
})
