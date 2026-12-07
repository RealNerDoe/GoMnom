// SPDX-License-Identifier: MPL-2.0
import { defineStore } from 'pinia'
import { ref } from 'vue'
import { api, call, type Household, type HouseholdProfile, type Member } from '@/api/client'

export const useHouseholdStore = defineStore('household', () => {
  const household = ref<Household | null>(null)
  const etag = ref('')
  const members = ref<Member[]>([])

  async function load(id: string): Promise<void> {
    const res = await api.GET('/households/{householdId}', { params: { path: { householdId: id } } })
    const data = await call(Promise.resolve(res))
    household.value = data
    etag.value = res.response.headers.get('ETag') ?? ''
  }

  async function save(id: string, patch: { name?: string; timezone?: string; profile?: HouseholdProfile }): Promise<void> {
    const res = await api.PATCH('/households/{householdId}', {
      params: { path: { householdId: id }, header: { 'If-Match': etag.value } },
      body: patch,
    })
    household.value = await call(Promise.resolve(res))
    etag.value = res.response.headers.get('ETag') ?? ''
  }

  async function loadMembers(id: string): Promise<void> {
    members.value = (await call(api.GET('/households/{householdId}/members', { params: { path: { householdId: id } } }))).items
  }

  return { household, etag, members, load, save, loadMembers }
})
