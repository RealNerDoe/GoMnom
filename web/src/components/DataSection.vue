<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { api, call, ApiError } from '@/api/client'
import { confirmDialog } from '@/composables/dialog'
import { useErrorText } from '@/composables/errors'
import { withReauth } from '@/composables/reauth'
import { downloadJSON, fileName } from '@/lib/download'
import { useSessionStore } from '@/stores/session'

const { t } = useI18n()
const router = useRouter()
const session = useSessionStore()
const errorText = useErrorText()
const error = ref('')
const busy = ref(false)

async function exportData(): Promise<void> {
  error.value = ''
  try {
    const res = await api.GET('/me/export')
    const data = await call(Promise.resolve(res))
    downloadJSON(data, fileName(res.response.headers.get('Content-Disposition'), 'gomnom-account.json'))
  } catch (e) {
    error.value = errorText(e)
  }
}

async function deleteAccount(): Promise<void> {
  error.value = ''
  if (!(await confirmDialog(t('data.deleteConfirm'), { confirmLabel: t('data.delete'), danger: true }))) return
  busy.value = true
  try {
    const done = await withReauth(() => call(api.DELETE('/me')).then(() => true))
    if (!done) return
    session.reset()
    await router.push({ name: 'login', query: { deleted: '1' } })
  } catch (e) {
    error.value = e instanceof ApiError && e.slug === 'last-owner' ? t('data.lastOwner') : errorText(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <section
    class="card"
    data-testid="my-data"
  >
    <div class="card-head">
      <h2>{{ t('data.title') }}</h2>
      <p>{{ t('data.hint') }}</p>
    </div>
    <p
      v-if="error"
      class="alert error"
      role="alert"
    >
      {{ error }}
    </p>
    <div class="actions">
      <button
        type="button"
        class="secondary"
        data-testid="export-me"
        @click="exportData"
      >
        {{ t('data.export') }}
      </button>
      <button
        type="button"
        class="danger-solid"
        :disabled="busy"
        data-testid="delete-me"
        @click="deleteAccount"
      >
        {{ t('data.delete') }}
      </button>
    </div>
    <p class="hint">
      {{ t('data.deleteHint') }}
    </p>
  </section>
</template>
