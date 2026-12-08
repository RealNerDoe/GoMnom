<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ApiError, api, call } from '@/api/client'
import { isCancelled, passkeysSupported } from '@/api/webauthn'
import { finishReauth, reauthOpen } from '@/composables/reauth'
import { useSessionStore } from '@/stores/session'

const { t } = useI18n()
const session = useSessionStore()
const dialog = ref<HTMLDialogElement | null>(null)
const input = ref<HTMLInputElement | null>(null)
const password = ref('')
const code = ref('')
// With an authenticator app, the password alone is not enough (ADR 0016).
const needsCode = computed(() => session.me?.totpEnabled === true)
const error = ref('')
const busy = ref(false)
const canPasskey = passkeysSupported()

watch(reauthOpen, async (open) => {
  if (open) {
    password.value = ''
    code.value = ''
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
    const body = needsCode.value ? { password: password.value, code: code.value } : { password: password.value }
    await call(api.POST('/auth/reauthenticate', { body }))
    finishReauth(true)
  } catch (e) {
    if (e instanceof ApiError && e.status === 429) error.value = t('login.rateLimited', { seconds: e.retryAfter ?? 60 })
    else if (e instanceof ApiError && e.fields['/code'] && !e.fields['/password']) error.value = t('totp.wrongCode')
    else error.value = t('reauth.failed')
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
      <div
        v-if="needsCode"
        class="field"
      >
        <label for="reauth-code">{{ t('totp.code') }}</label>
        <input
          id="reauth-code"
          v-model="code"
          name="code"
          inputmode="numeric"
          autocomplete="one-time-code"
          maxlength="8"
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
          :disabled="busy || !password || (needsCode && !code)"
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
