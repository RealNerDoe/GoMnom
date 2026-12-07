// SPDX-License-Identifier: MPL-2.0
import type { ProposalExplanation } from '@/api/client'

type T = (key: string, values?: Record<string, unknown>) => string

const pct = (v: number) => Math.round(v * 100)

/** "Suggested because …" from the ranking's score terms. */
export function explain(x: ProposalExplanation | undefined, t: T): string {
  if (!x) return ''
  const parts = [t(`explain.bucket.${x.bucket}`)]
  if (x.ratings > 0) {
    parts.push(t('explain.satisfaction', { avg: pct(x.satisfaction), min: pct(x.fairness) }))
  }
  if (x.repeat >= 0.75) parts.push(t('explain.repeat'))
  if (x.recency >= 0.75) parts.push(t('explain.recency'))
  if (x.nutrition !== undefined && x.nutrition >= 0.75) parts.push(t('explain.nutrition'))
  return parts.join(' · ')
}
