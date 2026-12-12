// SPDX-License-Identifier: MPL-2.0
import { api, call } from '@/api/client'

export type VoteBlocker = 'unmapped' | 'diet' | 'member_rules' | 'appliance'

/** Order in which reasons are listed. */
export const VOTE_BLOCKERS: readonly VoteBlocker[] = ['unmapped', 'diet', 'member_rules', 'appliance']

export interface BlockedRecipe {
  recipeId: string
  title: string
  /** excluded: a rule keeps it out on purpose; incomplete: unmapped lines, fixable. */
  kind: 'excluded' | 'incomplete'
  reasons: VoteBlocker[]
  unmappedCount: number
}

export interface VoteBlockers {
  recipeCount: number
  byRecipe: Map<string, BlockedRecipe>
}

/** Recipes the weekly vote leaves out, with the reasons (same rules as the vote). */
export async function loadVoteBlockers(householdId: string): Promise<VoteBlockers> {
  const res = await call(api.GET('/households/{householdId}/recipes/vote-blockers', { params: { path: { householdId } } }))
  return { recipeCount: res.recipeCount, byRecipe: new Map(res.items.map((i) => [i.recipeId, i])) }
}
