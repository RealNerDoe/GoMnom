// SPDX-License-Identifier: MPL-2.0
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useSystemStore } from '../stores/system'

function jsonResponse(status: number, body: unknown, type = 'application/json'): Response {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': type } })
}

describe('system store', () => {
  beforeEach(() => setActivePinia(createPinia()))
  afterEach(() => vi.unstubAllGlobals())

  it('loads the instance info from the API', async () => {
    const fetchMock = vi.fn().mockResolvedValue(
      jsonResponse(200, { version: '0.1.0', apiVersion: '0.1.0', schemaVersion: 1, uiEnabled: true }),
    )
    vi.stubGlobal('fetch', fetchMock)
    const store = useSystemStore()
    await store.load()
    expect(store.failed).toBe(false)
    expect(store.info?.schemaVersion).toBe(1)
    const req = fetchMock.mock.calls[0]?.[0] as Request
    expect(new URL(req.url).pathname).toBe('/api/v1/system/info')
  })

  it('reports problems and network errors as failure', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue(
        jsonResponse(503, { type: 'urn:gomnom:problem:service-unavailable', title: 'x', status: 503 }, 'application/problem+json'),
      ),
    )
    const store = useSystemStore()
    await store.load()
    expect(store.failed).toBe(true)

    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new TypeError('offline')))
    await store.load()
    expect(store.failed).toBe(true)
    expect(store.loading).toBe(false)
  })
})
