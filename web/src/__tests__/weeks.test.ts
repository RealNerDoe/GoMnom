// SPDX-License-Identifier: MPL-2.0
import { describe, expect, it } from 'vitest'
import { addWeeks, isoWeekMonday, weekNumber, weekOf } from '@/lib/weeks'

describe('ISO weeks', () => {
  it('handles 2026-W53 and the turn of the year', () => {
    const monday = isoWeekMonday('2026-W53')
    expect([monday.getFullYear(), monday.getMonth() + 1, monday.getDate()]).toEqual([2026, 12, 28])
    expect(addWeeks('2026-W53', 1)).toBe('2027-W01')
    expect(addWeeks('2027-W01', -1)).toBe('2026-W53')
    expect(weekOf(new Date(2027, 0, 1))).toBe('2026-W53')
    expect(weekNumber('2026-W51')).toBe(51)
  })
  it('round-trips every week of a year', () => {
    let w = '2026-W01'
    for (let i = 0; i < 60; i++) {
      expect(weekOf(isoWeekMonday(w))).toBe(w)
      w = addWeeks(w, 1)
    }
  })
})
