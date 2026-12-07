<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { api, call, ApiError } from '@/api/client'
import { useErrorText } from '@/composables/errors'
import type { Locale } from '@/i18n'
import { useSessionStore } from '@/stores/session'

const { t, locale } = useI18n()
const router = useRouter()
const session = useSessionStore()
const errorText = useErrorText()

const enabled = ref<boolean | null>(null)
const form = ref({ displayName: '', email: '', password: '', householdName: '', timezone: Intl.DateTimeFormat().resolvedOptions().timeZone })
const error = ref('')
const fields = ref<Record<string, string>>({})
const busy = ref(false)

onMounted(async () => {
  try {
    enabled.value = (await call(api.GET('/auth/methods'))).signup
  } catch {
    enabled.value = false
  }
})

async function submit(): Promise<void> {
  error.value = ''
  fields.value = {}
  busy.value = true
  try {
    await call(api.POST('/auth/signup', { body: { ...form.value, locale: locale.value as Locale } }))
    await session.refresh()
    await router.push('/')
  } catch (e) {
    if (e instanceof ApiError) fields.value = e.fields
    error.value = errorText(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <section
    class="card narrow"
    data-testid="signup"
  >
    <h1>{{ t('signup.title') }}</h1>
    <p
      v-if="enabled === false"
      class="alert info"
    >
      {{ t('signup.disabled') }}
    </p>
    <form
      v-else-if="enabled"
      class="form-grid"
      @submit.prevent="submit"
    >
      <p class="hint">
        {{ t('signup.hint') }}
      </p>
      <p
        v-if="error"
        class="alert error"
        role="alert"
      >
        {{ error }}
      </p>
      <div class="field">
        <label for="su-name">{{ t('signup.name') }}</label>
        <input
          id="su-name"
          v-model="form.displayName"
          autocomplete="name"
          maxlength="60"
          required
          :aria-invalid="!!fields['/displayName']"
        >
      </div>
      <div class="field">
        <label for="su-email">{{ t('login.email') }}</label>
        <input
          id="su-email"
          v-model="form.email"
          type="email"
          autocomplete="email"
          required
          :aria-invalid="!!fields['/email']"
        >
      </div>
      <div class="field">
        <label for="su-password">{{ t('signup.password') }}</label>
        <input
          id="su-password"
          v-model="form.password"
          type="password"
          autocomplete="new-password"
          minlength="12"
          required
          :aria-invalid="!!fields['/password']"
        >
      </div>
      <div class="field">
        <label for="su-household">{{ t('signup.household') }}</label>
        <input
          id="su-household"
          v-model="form.householdName"
          maxlength="80"
          required
          :aria-invalid="!!fields['/householdName']"
        >
      </div>
      <button
        type="submit"
        :disabled="busy"
      >
        {{ t('signup.submit') }}
      </button>
    </form>
    <p class="hint">
      <RouterLink to="/login">
        {{ t('signup.toLogin') }}
      </RouterLink>
    </p>
  </section>
</template>
