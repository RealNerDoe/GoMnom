// SPDX-License-Identifier: MPL-2.0
import type { NavTab } from '@/api/client'

/** The main tabs; members choose which to show and in what order. */
export const NAV_TABS: Record<NavTab, { path: string; label: string; section: boolean }> = {
  overview: { path: '/overview', label: 'nav.overview', section: false },
  vote: { path: '/vote', label: 'nav.vote', section: true },
  plan: { path: '/plan', label: 'nav.plan', section: true },
  shopping: { path: '/shopping', label: 'nav.shopping', section: true },
  ratings: { path: '/ratings', label: 'nav.ratings', section: false },
}

export const DEFAULT_TABS: NavTab[] = ['overview', 'vote', 'plan', 'shopping', 'ratings']

/** The start page is the first chosen tab. */
export function startPath(tabs: readonly NavTab[] | undefined): string {
  return NAV_TABS[tabs?.[0] ?? 'overview'].path
}
