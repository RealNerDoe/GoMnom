// SPDX-License-Identifier: MPL-2.0
import { api, call } from '@/api/client'
import { weekOf } from '@/lib/weeks'

/** The week to show by default: this week if planned, else the next planned one, else this week. */
export async function defaultPlanWeek(householdId: string): Promise<string> {
  const thisWeek = weekOf(new Date())
  const cycles = (await call(api.GET('/households/{householdId}/cycles', { params: { path: { householdId } } }))).items
  const published = cycles.filter((c) => c.status === 'published').map((c) => c.week)
  if (published.includes(thisWeek)) return thisWeek
  const upcoming = published.filter((w) => w > thisWeek).sort()
  return upcoming[0] ?? thisWeek
}
