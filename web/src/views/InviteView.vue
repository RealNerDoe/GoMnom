<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { ApiError, api, call, type InvitationPreview } from '@/api/client'
import { useErrorText } from '@/composables/errors'
import type { Locale } from '@/i18n'
import { useSessionStore } from '@/stores/session'

const { t, d, locale } = useI18n()
const route = useRoute()
const router = useRouter()
const session = useSessionStore()
const errorText = useErrorText()

// The token travels in the URL fragment, so it never reaches server logs.
const token = route.hash.replace(/^#/, '')
const state = ref<'loading' | 'invalid' | 'ready'>('loading')
const preview = ref<InvitationPreview | null>(null)
const error = ref('')
const busy = ref(false)
const fields = ref<Record<string, string>>({})

const displayName = ref('')
const email = ref('')
const password = ref('')

const signedIn = computed(() => session.user !== null)
const loginLink = computed(() => ({ name: 'login', query: { next: `/invite#${token}` } }))

onMounted(async () => {
  if (!token) {
    state.value = 'invalid'
    return
  }
  try {
    preview.value = await call(api.POST('/invitations/preview', { body: { token } }))
    state.value = 'ready'
  } catch {
    state.value = 'invalid'
  }
})

/** Selects the joined household and leaves the page without the token. */
async function finish(householdId: string | undefined): Promise<void> {
  if (householdId) session.selectHousehold(householdId)
  history.replaceState(null, '', location.pathname) // drop the token from the address bar
  await router.replace('/')
}

async function join(): Promise<void> {
  busy.value = true
  error.value = ''
  try {
    const before = new Set(session.households.map((h) => h.id))
    await call(api.POST('/invitations/accept', { body: { token } }))
    await session.refresh()
    await finish(session.households.find((h) => !before.has(h.id))?.id)
  } catch (e) {
    error.value = e instanceof ApiError && e.slug === 'already-member' ? t('invite.already') : errorText(e)
  } finally {
    busy.value = false
  }
}

async function register(): Promise<void> {
  busy.value = true
  error.value = ''
  fields.value = {}
  try {
    await session.registerWithInvitation({
      token,
      email: email.value,
      displayName: displayName.value,
      password: password.value,
      locale: locale.value as Locale,
    })
    await finish(session.households[0]?.id)
  } catch (e) {
    if (e instanceof ApiError) fields.value = e.fields
    error.value = e instanceof ApiError && e.slug === 'email-taken' ? e.problem?.title ?? errorText(e) : errorText(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <section class="card narrow">
    <div class="card-head">
      <h1>{{ t('invite.title') }}</h1>
    </div>

    <p
      v-if="state === 'loading'"
      class="hint"
      aria-live="polite"
    >
      {{ t('invite.loading') }}
    </p>

    <p
      v-else-if="state === 'invalid'"
      class="alert error"
      role="alert"
    >
      {{ t('invite.invalid') }}
    </p>

    <template v-else-if="preview">
      <p class="lead">
        {{ t('invite.intro', { name: preview.invitedBy, household: preview.householdName, role: t(`roles.${preview.role}`) }) }}
      </p>
      <p
        class="hint"
        style="margin-top: 0.35rem"
      >
        {{ t('invite.expires', { time: d(new Date(preview.expiresAt), 'short') }) }}
      </p>

      <p
        v-if="error"
        class="alert error"
        role="alert"
        style="margin-top: 1rem"
      >
        {{ error }}
      </p>

      <div
        v-if="signedIn"
        class="form-grid"
        style="margin-top: 1.25rem"
      >
        <p class="hint">
          {{ t('invite.joinAs', { name: session.user?.displayName }) }}
        </p>
        <button
          type="button"
          data-testid="accept-invitation"
          :disabled="busy"
          @click="join"
        >
          {{ t('invite.join', { household: preview.householdName }) }}
        </button>
      </div>

      <form
        v-else
        class="form-grid"
        style="margin-top: 1.25rem"
        novalidate
        @submit.prevent="register"
      >
        <p class="label">
          {{ t('invite.createAccount') }}
        </p>
        <div class="field">
          <label for="inv-name">{{ t('invite.displayName') }}</label>
          <input
            id="inv-name"
            v-model="displayName"
            name="displayName"
            autocomplete="name"
            maxlength="60"
            :aria-invalid="!!fields['/displayName']"
          >
          <small
            v-if="fields['/displayName']"
            class="field-error"
          >{{ fields['/displayName'] }}</small>
        </div>
        <div class="field">
          <label for="inv-email">{{ t('invite.email') }}</label>
          <input
            id="inv-email"
            v-model="email"
            name="email"
            type="email"
            autocomplete="username"
            :aria-invalid="!!fields['/email']"
          >
          <small
            v-if="fields['/email']"
            class="field-error"
          >{{ fields['/email'] }}</small>
        </div>
        <div class="field">
          <label for="inv-password">{{ t('invite.password') }}</label>
          <input
            id="inv-password"
            v-model="password"
            name="password"
            type="password"
            autocomplete="new-password"
            minlength="12"
            :aria-invalid="!!fields['/password']"
          >
          <small
            v-if="fields['/password']"
            class="field-error"
          >{{ fields['/password'] }}</small>
        </div>
        <button
          type="submit"
          :disabled="busy || !displayName || !email || password.length < 12"
        >
          {{ t('invite.register') }}
        </button>
        <p class="hint">
          {{ t('invite.passkeyLater') }}
        </p>
        <p class="divider">
          {{ t('invite.haveAccount') }}
        </p>
        <RouterLink
          class="button secondary"
          :to="loginLink"
        >
          {{ t('invite.signIn') }}
        </RouterLink>
      </form>
    </template>
  </section>
</template>
