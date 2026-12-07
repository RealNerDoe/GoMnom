// SPDX-License-Identifier: MPL-2.0
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { AIJob } from '../api/client'
import { contextNumber, openSuggestions } from '../composables/aiSuggestions'

function job(id: string, extra: Partial<AIJob> = {}): AIJob {
  return {
    id, kind: 'ingredient.suggest_mapping', status: 'completed', subject: 'r1:v1', attempts: 1, maxAttempts: 3,
    deadlineAt: '2026-12-10T00:00:00Z', createdAt: '2026-12-02T00:00:00Z', updatedAt: '2026-12-02T00:00:00Z', ...extra,
  }
}

describe('AI suggestions', () => {
  afterEach(() => vi.unstubAllGlobals())

  it('lists only completed suggestions nobody resolved', async () => {
    let url = ''
    vi.stubGlobal('fetch', vi.fn(async (r: Request) => {
      url = r.url
      const items = [job('open', { context: { version: 1 } }), job('applied', { resolution: 'applied' }), job('failed', { status: 'failed' })]
      return new Response(JSON.stringify({ items }), { headers: { 'Content-Type': 'application/json' } })
    }))
    const open = await openSuggestions('hh', 'ingredient.suggest_mapping', 'r1')
    expect(open.map((j) => j.id)).toEqual(['open'])
    expect(url).toContain('kind=ingredient.suggest_mapping')
    expect(url).toContain('subject=r1')
    expect(contextNumber(open[0]!, 'version')).toBe(1)
    expect(contextNumber(open[0]!, 'missing')).toBeUndefined()
  })
})
