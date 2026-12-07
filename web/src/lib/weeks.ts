// SPDX-License-Identifier: MPL-2.0
/** ISO weeks as the API names them: "2026-W53". */

function parse(week: string): [number, number] {
  const m = /^(\d{4})-W(\d{2})$/.exec(week)
  if (!m) throw new Error(`invalid week ${week}`)
  return [Number(m[1]), Number(m[2])]
}

/** The week number, e.g. 53 for "2026-W53". */
export function weekNumber(week: string): number {
  return parse(week)[1]
}

/** Monday of the week at local midnight. */
export function isoWeekMonday(week: string): Date {
  const [year, n] = parse(week)
  const jan4 = new Date(year, 0, 4)
  const offset = (jan4.getDay() + 6) % 7 // days since Monday
  return new Date(year, 0, 4 - offset + (n - 1) * 7)
}

/** The ISO week of a date. */
export function weekOf(date: Date): string {
  const d = new Date(date.getFullYear(), date.getMonth(), date.getDate())
  d.setDate(d.getDate() + 3 - ((d.getDay() + 6) % 7)) // Thursday of the week
  const year = d.getFullYear()
  const firstThursday = new Date(year, 0, 4)
  firstThursday.setDate(firstThursday.getDate() + 3 - ((firstThursday.getDay() + 6) % 7))
  const n = 1 + Math.round((d.getTime() - firstThursday.getTime()) / (7 * 24 * 3600 * 1000))
  return `${year}-W${String(n).padStart(2, '0')}`
}

/** Moves n weeks forward or back. */
export function addWeeks(week: string, n: number): string {
  const monday = isoWeekMonday(week)
  monday.setDate(monday.getDate() + 7 * n)
  return weekOf(monday)
}
