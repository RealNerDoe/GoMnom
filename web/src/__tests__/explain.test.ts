// SPDX-License-Identifier: MPL-2.0
import { describe, expect, it } from 'vitest'
import { explain } from '../lib/explain'

const t = (key: string, v?: Record<string, unknown>) => (v ? `${key}(${Object.values(v).join(',')})` : key)

describe('explain', () => {
  it('builds the reason from the score terms', () => {
    const base = { bucket: 'proven' as const, satisfaction: 0.81, fairness: 0.6, repeat: 0.8, recency: 1, score: 0.7, ratings: 3 }
    expect(explain(base, t)).toBe('explain.bucket.proven · explain.satisfaction(81,60) · explain.repeat · explain.recency')
    expect(explain({ ...base, bucket: 'cold_start', ratings: 0, repeat: 0.5, recency: 0.2 }, t)).toBe('explain.bucket.cold_start')
    expect(explain({ ...base, repeat: 0.5, recency: 0.2, nutrition: 0.9 }, t)).toBe('explain.bucket.proven · explain.satisfaction(81,60) · explain.nutrition')
    expect(explain({ ...base, repeat: 0.5, recency: 0.2, nutrition: 0.4 }, t)).toBe('explain.bucket.proven · explain.satisfaction(81,60)')
    expect(explain(undefined, t)).toBe('')
  })
})
