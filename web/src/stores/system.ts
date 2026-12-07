// SPDX-License-Identifier: MPL-2.0
import { defineStore } from 'pinia'
import { ref } from 'vue'
import { api, type SystemInfo } from '@/api/client'

export const useSystemStore = defineStore('system', () => {
  const info = ref<SystemInfo | null>(null)
  const loading = ref(false)
  const failed = ref(false)

  async function load(): Promise<void> {
    loading.value = true
    failed.value = false
    try {
      const { data, error } = await api.GET('/system/info')
      if (error || !data) {
        failed.value = true
        return
      }
      info.value = data
    } catch {
      failed.value = true
    } finally {
      loading.value = false
    }
  }

  return { info, loading, failed, load }
})
