// SPDX-License-Identifier: MPL-2.0
import type { Scope } from '@/api/client'

/**
 * Every scope a service account can get, in display order. The object form
 * makes the type check fail when the API gains a scope that is missing here.
 */
const ALL = {
  'household:read': true,
  'recipes:read': true,
  'recipes:write': true,
  'nutrition:write': true,
  'prices:write': true,
  'prices:estimate': true,
  'jobs:claim': true,
  'jobs:complete': true,
  'calendar:read': true,
  'shopping:read': true,
  'shopping:write': true,
} satisfies Record<Scope, true>

export const SCOPES = Object.keys(ALL) as Scope[]
