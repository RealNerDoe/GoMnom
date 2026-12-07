// SPDX-License-Identifier: MPL-2.0
import type { Router } from 'vue-router'
import { api, call } from '@/api/client'
import { promptDialog } from '@/composables/dialog'
import type { useSessionStore } from '@/stores/session'

type Translate = (key: string) => string

/** Asks for a name, creates the household and opens its settings. */
export async function createHousehold(t: Translate, session: ReturnType<typeof useSessionStore>, router: Router): Promise<void> {
  const name = await promptDialog(t('nav.newHouseholdName'), '', t('nav.newHousehold'))
  if (!name) return
  const created = await call(api.POST('/households', { body: { name } }))
  await session.refresh()
  session.selectHousehold(created.id)
  await router.push('/household')
}
