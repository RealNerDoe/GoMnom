// SPDX-License-Identifier: MPL-2.0
import { expect, test } from '@playwright/test'
import { signIn } from './helpers'

test('a service account token works for its scopes only', async ({ page, request }) => {
  await signIn(page)
  await page.goto('/household/integrations')
  await page.getByTestId('new-service-account').click()
  await expect(page).toHaveURL(/\/household\/integrations\/new$/)
  const form = page.getByTestId('create-service-account')
  const name = `E2E agent ${Date.now()}`
  await form.locator('#sa-name').fill(name)
  await form.locator('button[type=submit]').click()

  const token = await page.getByTestId('issued-token').locator('input').inputValue()
  expect(token).toMatch(/^gmn_[A-Za-z0-9_-]{43}$/)
  await page.getByTestId('token-done').click()
  await expect(page).toHaveURL(/\/household\/integrations$/)
  await expect(page.getByTestId('service-accounts')).toContainText(name)

  const auth = { Authorization: `Bearer ${token}` }
  const self = await request.get('/api/v1/service-accounts/me', { headers: auth })
  expect(self.status()).toBe(200)
  const body = await self.json()
  expect(body.scopes).toEqual(['household:read'])

  const household = await request.get(`/api/v1/households/${body.householdId}`, { headers: auth })
  expect(household.status()).toBe(200)

  // Tokens never act as a person.
  const me = await request.get('/api/v1/me', { headers: auth })
  expect(me.status()).toBe(403)

  // Scopes change in place; the token stays the same.
  const row = page.getByTestId('service-accounts').locator('li').filter({ hasText: name })
  await row.getByTestId('edit-service-account').click()
  const edit = row.getByTestId('service-account-edit')
  await edit.getByRole('checkbox', { name: /nutrition:write/ }).check()
  await edit.getByRole('checkbox', { name: /household:read/ }).uncheck()
  await edit.getByRole('button', { name: /Speichern|Save/ }).click()
  await expect(page.getByRole('status')).toBeVisible()
  await expect(edit).toHaveCount(0)
  const after = await (await request.get('/api/v1/service-accounts/me', { headers: auth })).json()
  expect(after.scopes).toEqual(['nutrition:write'])
  expect((await request.get(`/api/v1/households/${body.householdId}`, { headers: auth })).status()).toBe(403)
})
