<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { api, call } from '@/api/client'
import { useSessionStore } from '@/stores/session'

const { t } = useI18n()
const route = useRoute()
const session = useSessionStore()

// The token is in the fragment, so it never reaches server logs. The
// link only confirms the address; it does not sign in.
const state = ref<'checking' | 'done' | 'invalid'>('checking')

onMounted(async () => {
  const token = route.hash.replace(/^#/, '')
  history.replaceState(history.state, '', route.path)
  if (!token) {
    state.value = 'invalid'
    return
  }
  try {
    await call(api.POST('/auth/email-verification/confirm', { body: { token } }))
    state.value = 'done'
  } catch {
    state.value = 'invalid'
  }
})
</script>

<template>
  <section
    class="card empty"
    data-testid="verify-email"
  >
    <template v-if="state === 'checking'">
      <p>{{ t('verifyEmail.checking') }}</p>
    </template>
    <template v-else-if="state === 'done'">
      <h1>{{ t('verifyEmail.done') }}</h1>
      <p>{{ t('verifyEmail.doneHint') }}</p>
      <RouterLink
        class="button"
        :to="session.user ? '/account' : '/login'"
      >
        {{ session.user ? t('verifyEmail.toAccount') : t('verifyEmail.toLogin') }}
      </RouterLink>
    </template>
    <template v-else>
      <h1>{{ t('verifyEmail.invalid') }}</h1>
      <p>{{ t('verifyEmail.invalidHint') }}</p>
    </template>
  </section>
</template>
