// SPDX-License-Identifier: MPL-2.0
/**
 * AI suggestions waiting for a person: completed jobs of a kind that
 * nobody applied or dismissed yet.
 */
import { api, call, type AIJob, type JobKind } from '@/api/client'

export async function openSuggestions(householdId: string, kind: JobKind, subject?: string): Promise<AIJob[]> {
  const res = await call(api.GET('/households/{householdId}/ai/jobs', {
    params: { path: { householdId }, query: { kind, subject, limit: 20 } },
  }))
  return res.items.filter((j) => j.status === 'completed' && !j.resolution)
}

export async function resolveSuggestion(householdId: string, jobId: string, action: 'apply' | 'dismiss'): Promise<AIJob> {
  const path = { householdId, jobId }
  return action === 'apply'
    ? call(api.POST('/households/{householdId}/ai/jobs/{jobId}/apply', { params: { path } }))
    : call(api.POST('/households/{householdId}/ai/jobs/{jobId}/dismiss', { params: { path } }))
}

/** A number from a job's free-form context. */
export function contextNumber(j: AIJob, key: string): number | undefined {
  const v = j.context?.[key]
  return typeof v === 'number' ? v : undefined
}

export function contextString(j: AIJob, key: string): string | undefined {
  const v = j.context?.[key]
  return typeof v === 'string' ? v : undefined
}
