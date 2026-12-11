// SPDX-License-Identifier: MPL-2.0
import { createHash, randomBytes } from 'node:crypto'
import { expect, test } from '@playwright/test'
import { apiCall, signIn } from './helpers'

// Remote MCP endpoint (ADR 0013): an app registers, the person consents in
// the PWA, the app calls tools with its token, the person disconnects it.
test('an app connects through OAuth, adds a recipe and is disconnected', async ({ page, request, baseURL }) => {
  const redirect = 'http://127.0.0.1:47199/callback'
  const reg = await request.post('/oauth/register', { data: { client_name: 'E2E Chat', redirect_uris: [redirect] } })
  expect(reg.status()).toBe(201)
  const { client_id: clientId } = await reg.json()

  const verifier = randomBytes(48).toString('base64url')
  const challenge = createHash('sha256').update(verifier).digest('base64url')
  const authorize = new URLSearchParams({
    client_id: clientId, redirect_uri: redirect, response_type: 'code', state: 'e2e',
    code_challenge: challenge, code_challenge_method: 'S256', scope: 'recipes:read recipes:write', resource: `${baseURL}/mcp`,
  })

  // The app's callback is not running; answer it here and read the code.
  await page.route(`${redirect}**`, (route) => route.fulfill({ body: 'back in the app' }))
  await signIn(page) // with the service worker of the installed PWA in place
  // A household of its own: the new recipe must not change other tests' archives.
  const { body: hh } = await apiCall(page, 'POST', '/households', { name: `E2E-MCP ${Date.now()}` })
  await page.goto(`/oauth/authorize?${authorize}`)
  await expect(page).toHaveURL(/\/connect\?request=/)
  const consent = page.getByTestId('connect')
  await expect(consent.getByRole('heading', { level: 1 })).toContainText('E2E Chat')
  await page.getByTestId('connect-household').selectOption(hh.id)
  // The two requested permissions are checked; permissions the app did not
  // ask for (here the newer catalog ones) are offered unchecked.
  await expect(consent.locator('input[type=checkbox]:checked')).toHaveCount(2)
  const extra = page.getByTestId('connect-extra')
  await expect(extra.locator('input[type=checkbox]')).not.toHaveCount(0)
  await expect(extra.locator('input[type=checkbox]:checked')).toHaveCount(0)
  await page.getByTestId('connect-approve').click()
  await page.waitForURL(`${redirect}**`)
  const back = new URL(page.url())
  expect(back.searchParams.get('state')).toBe('e2e')
  const code = back.searchParams.get('code') ?? ''

  const tokenRes = await request.post('/oauth/token', {
    form: { grant_type: 'authorization_code', client_id: clientId, code, redirect_uri: redirect, code_verifier: verifier },
  })
  expect(tokenRes.status()).toBe(200)
  const { access_token: token } = await tokenRes.json()
  const mcp = (body: object) =>
    request.post('/mcp', { headers: { Authorization: `Bearer ${token}`, Accept: 'application/json, text/event-stream' }, data: { jsonrpc: '2.0', id: 1, ...body } })

  const add = await mcp({
    method: 'tools/call',
    params: {
      name: 'add_recipe',
      arguments: {
        recipe: {
          title: 'E2E Zwiebelsuppe', language: 'de', servings: 2, activeMinutes: 10, totalMinutes: 30, tags: [], devices: ['stove'],
          batchSuitable: false, shelfLifeDays: 1, ingredients: [{ ingredientId: 'onion', name: 'Zwiebeln', amount: '3', unit: 'piece' }],
          steps: [{ text: 'Köcheln.' }],
        },
      },
    },
  })
  expect(add.status()).toBe(200)
  expect((await add.json()).result.isError).toBe(false)

  // The person sees the connection under Account and ends it.
  await page.goto('/account')
  const apps = page.getByTestId('connected-apps')
  await expect(apps).toContainText('E2E Chat')
  await apps.locator('li', { hasText: 'E2E Chat' }).first().getByRole('button').click()
  await page.getByTestId('app-dialog').locator('button[type=submit]').click()
  await expect(apps.locator('li', { hasText: 'E2E Chat' })).toHaveCount(0)
  expect((await mcp({ method: 'ping' })).status()).toBe(401)
})
