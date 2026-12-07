// SPDX-License-Identifier: MPL-2.0
import { describe, expect, it } from 'vitest'
import { issuesText, presetOf, splitText } from '../lib/macros'

const t = (key: string, v?: Record<string, unknown>) => (v ? `${key}(${Object.values(v).join(',')})` : key)

describe('macros', () => {
  it('recognizes presets and custom splits', () => {
    expect(presetOf(20, 30, 50)).toBe('balanced')
    expect(presetOf(30, 30, 40)).toBe('protein')
    expect(presetOf(25, 45, 30)).toBe('lowcarb')
    expect(presetOf(22, 30, 48)).toBe('custom')
  })
  it('describes a check', () => {
    const c = { protein: 24.6, fat: 30.2, carbs: 45.2, within: false, issues: ['carbs-low' as const, 'fiber-low' as const] }
    expect(splitText(c, t)).toBe('nutritionTarget.short.protein(25) · nutritionTarget.short.fat(30) · nutritionTarget.short.carbs(45)')
    expect(issuesText(c, t)).toBe('nutritionTarget.issues.carbs-low, nutritionTarget.issues.fiber-low')
  })
})
