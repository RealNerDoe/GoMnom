<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, call } from '@/api/client'
import { isCancelled, passkeysSupported } from '@/api/webauthn'
import { finishReauth, reauthOpen } from '@/composables/reauth'
import { useSessionStore } from '@/stores/session'

const { t } = useI18n()
const session = useSessionStore()
const dialog = ref<HTMLDialogElement | null>(null)
const input = ref<HTMLInputElement | null>(null)
const password = ref('')
const error = ref('')
const busy = ref(false)
const canPasskey = passkeysSupported()

watch(reauthOpen, async (open) => {
  if (open) {
    password.value = ''
    error.value = ''
    dialog.value?.showModal()
    await nextTick()
    input.value?.focus()
  } else {
    dialog.value?.close()
  }
})

async function withPassword(): Promise<void> {
  busy.value = true
  error.value = ''
  try {
    await call(api.POST('/auth/reauthenticate', { body: { password: password.value } }))
    finishReauth(true)
  } catch {
    error.value = t('reauth.failed')
  } finally {
    busy.value = false
  }
}

async function withPasskey(): Promise<void> {
  busy.value = true
  error.value = ''
  try {
    await session.passkeyLogin()
    finishReauth(true)
  } catch (e) {
    error.value = isCancelled(e) ? t('security.cancelled') : t('reauth.failed')
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <dialog
    ref="dialog"
    class="dialog"
    aria-labelledby="reauth-title"
    @cancel.prevent="finishReauth(false)"
  >
    <form
      class="form-grid"
      @submit.prevent="withPassword"
    >
      <div>
        <h2 id="reauth-title">
          {{ t('reauth.title') }}
        </h2>
        <p class="hint">
          {{ t('reauth.hint') }}
        </p>
      </div>
      <div class="field">
        <label for="reauth-password">{{ t('reauth.password') }}</label>
        <input
          id="reauth-password"
          ref="input"
          v-model="password"
          name="password"
          type="password"
          autocomplete="current-password"
        >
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
          type="submit"
          :disabled="busy || !password"
        >
          {{ t('reauth.confirm') }}
        </button>
        <button
          v-if="canPasskey"
          type="button"
          class="secondary"
          :disabled="busy"
          @click="withPasskey"
        >
          {{ t('reauth.withPasskey') }}
        </button>
        <button
          type="button"
          class="ghost"
          @click="finishReauth(false)"
        >
          {{ t('reauth.cancel') }}
        </button>
      </div>
    </form>
  </dialog>
</template>
