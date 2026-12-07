// SPDX-License-Identifier: MPL-2.0
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiError, api, call, setCsrfToken } from '../api/client'
import { safeNext } from '../router'

describe('safeNext', () => {
  it('accepts local paths only', () => {
    expect(safeNext('/household')).toBe('/household')
    expect(safeNext('//evil.example/x')).toBe('/')
    expect(safeNext('/\\evil.example')).toBe('/')
    expect(safeNext('https://evil.example')).toBe('/')
    expect(safeNext(undefined)).toBe('/')
    expect(safeNext('/login?next=/x')).toBe('/')
  })
})

describe('api client', () => {
  afterEach(() => {
    vi.unstubAllGlobals()
    setCsrfToken('')
  })

  it('sends the CSRF token on unsafe requests only', async () => {
    const seen: Request[] = []
    vi.stubGlobal('fetch', vi.fn(async (r: Request) => {
      seen.push(r)
      return new Response('{"csrfToken":"x","user":{},"households":[]}', { status: 200, headers: { 'Content-Type': 'application/json' } })
    }))
    setCsrfToken('token-1')
    await api.GET('/me')
    await api.PATCH('/me', { body: { displayName: 'A' } })
    expect(seen[0]?.headers.get('X-CSRF-Token')).toBeNull()
    expect(seen[1]?.headers.get('X-CSRF-Token')).toBe('token-1')
  })

  it('turns problems into ApiError with fields and Retry-After', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({
      type: 'urn:gomnom:problem:validation-failed', title: 'Validation failed', status: 422,
      errors: [{ field: '/name', message: 'too long' }],
    }), { status: 422, headers: { 'Content-Type': 'application/problem+json', 'Retry-After': '30' } })))
    const err = await call(api.GET('/me')).catch((e: unknown) => e)
    expect(err).toBeInstanceOf(ApiError)
    const e = err as ApiError
    expect(e.slug).toBe('validation-failed')
    expect(e.fields).toEqual({ '/name': 'too long' })
    expect(e.retryAfter).toBe(30)
  })

  it('reports network failures as status 0', async () => {
    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new TypeError('offline')))
    const err = (await call(api.GET('/me')).catch((e: unknown) => e)) as ApiError
    expect(err.status).toBe(0)
  })
})
