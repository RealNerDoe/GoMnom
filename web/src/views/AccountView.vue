<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ApiError, api, call, type SessionInfo } from '@/api/client'
import { useErrorText } from '@/composables/errors'
import { withReauth } from '@/composables/reauth'
import { setLocale, type Locale } from '@/i18n'
import CalendarFeedSection from '@/components/CalendarFeedSection.vue'
import NotificationsSection from '@/components/NotificationsSection.vue'
import DataSection from '@/components/DataSection.vue'
import SecuritySection from '@/components/SecuritySection.vue'
import NavTabsSection from '@/components/NavTabsSection.vue'
import ConnectedAppsSection from '@/components/ConnectedAppsSection.vue'
import { useRoute } from 'vue-router'
import { useSessionStore } from '@/stores/session'

const { t, d } = useI18n()
const session = useSessionStore()
const errorText = useErrorText()
const recovered = useRoute().query.recovered === '1'

const displayName = ref(session.user?.displayName ?? '')
const language = ref<Locale>((session.user?.locale as Locale) ?? 'en')
const profileMsg = ref('')
const profileErr = ref('')

const currentPassword = ref('')
const newPassword = ref('')
const passwordMsg = ref('')
const passwordErr = ref('')

const sessions = ref<SessionInfo[]>([])
const sessionsErr = ref('')

async function loadSessions(): Promise<void> {
  try {
    sessions.value = (await call(api.GET('/me/sessions'))).items
  } catch (e) {
    sessionsErr.value = errorText(e)
  }
}
onMounted(loadSessions)

async function saveProfile(): Promise<void> {
  profileMsg.value = ''
  profileErr.value = ''
  try {
    await call(api.PATCH('/me', { body: { displayName: displayName.value, locale: language.value } }))
    await session.refresh()
    setLocale(language.value)
    profileMsg.value = t('account.saved')
  } catch (e) {
    profileErr.value = errorText(e)
  }
}

async function changePassword(): Promise<void> {
  passwordMsg.value = ''
  passwordErr.value = ''
  try {
    const body = { currentPassword: currentPassword.value, newPassword: newPassword.value }
    // Accounts without a password confirm with a passkey before setting one.
    const done = await withReauth(() => call(api.PUT('/me/password', { body })).then(() => true))
    if (!done) return
    currentPassword.value = ''
    newPassword.value = ''
    passwordMsg.value = t('account.passwordChanged')
    await loadSessions()
  } catch (e) {
    const fields = e instanceof ApiError ? e.fields : {}
    passwordErr.value = Object.values(fields)[0] ?? errorText(e)
  }
}

async function revoke(id: string): Promise<void> {
  try {
    await call(api.DELETE('/me/sessions/{sessionId}', { params: { path: { sessionId: id } } }))
    await loadSessions()
  } catch (e) {
    sessionsErr.value = errorText(e)
  }
}

/** A short device label from the user agent, without fingerprinting detail. */
function device(ua: string): string {
  const browser = /Firefox\//.test(ua) ? 'Firefox' : /Edg\//.test(ua) ? 'Edge' : /Chrome\//.test(ua) ? 'Chrome' : /Safari\//.test(ua) ? 'Safari' : ''
  const os = /Android/.test(ua) ? 'Android' : /iPhone|iPad/.test(ua) ? 'iOS' : /Windows/.test(ua) ? 'Windows' : /Mac OS X/.test(ua) ? 'macOS' : /Linux/.test(ua) ? 'Linux' : ''
  return [browser, os].filter(Boolean).join(' · ') || t('account.unknownDevice')
}
</script>

<template>
  <header class="page-head">
    <h1>{{ t('account.title') }}</h1>
    <p>{{ t('account.subtitle') }}</p>
  </header>
  <p
    v-if="session.me?.secondFactorSetupRequired"
    class="alert info"
    role="status"
    style="margin-bottom: 1rem"
    data-testid="second-factor-required"
  >
    {{ t('totp.requiredBanner') }}
  </p>
  <p
    v-if="recovered"
    class="alert info"
    role="status"
    style="margin-bottom: 1rem"
  >
    {{ t('security.recovered') }}
  </p>

  <SecuritySection />

  <NotificationsSection />

  <CalendarFeedSection />

  <DataSection />

  <section class="card">
    <div class="card-head">
      <h2>{{ t('account.profile') }}</h2>
    </div>
    <form
      class="form-grid"
      @submit.prevent="saveProfile"
    >
      <div class="form-grid two">
        <div class="field">
          <label for="acc-name">{{ t('account.displayName') }}</label>
          <input
            id="acc-name"
            v-model="displayName"
            name="displayName"
            maxlength="60"
            autocomplete="name"
          >
        </div>
        <div class="field">
          <label for="acc-lang">{{ t('account.language') }}</label>
          <select
            id="acc-lang"
            v-model="language"
            name="locale"
          >
            <option value="de">
              Deutsch
            </option>
            <option value="en">
              English
            </option>
          </select>
        </div>
      </div>
      <p
        v-if="profileErr"
        class="alert error"
        role="alert"
      >
        {{ profileErr }}
      </p>
      <p
        v-if="profileMsg"
        class="alert success"
        role="status"
      >
        {{ profileMsg }}
      </p>
      <div>
        <button type="submit">
          {{ t('account.save') }}
        </button>
      </div>
    </form>
  </section>

  <NavTabsSection />

  <section class="card">
    <div class="card-head">
      <h2>{{ t('account.password') }}</h2>
    </div>
    <form
      class="form-grid"
      @submit.prevent="changePassword"
    >
      <input
        type="text"
        name="username"
        autocomplete="username"
        :value="session.user?.email"
        hidden
        readonly
      >
      <div class="form-grid two">
        <div class="field">
          <label for="pw-current">{{ t('account.currentPassword') }}</label>
          <input
            id="pw-current"
            v-model="currentPassword"
            name="currentPassword"
            type="password"
            autocomplete="current-password"
          >
        </div>
        <div class="field">
          <label for="pw-new">{{ t('account.newPassword') }}</label>
          <input
            id="pw-new"
            v-model="newPassword"
            name="newPassword"
            type="password"
            autocomplete="new-password"
            minlength="12"
          >
        </div>
      </div>
      <p
        v-if="passwordErr"
        class="alert error"
        role="alert"
      >
        {{ passwordErr }}
      </p>
      <p
        v-if="passwordMsg"
        class="alert success"
        role="status"
      >
        {{ passwordMsg }}
      </p>
      <div>
        <button
          type="submit"
          :disabled="newPassword.length < 12"
        >
          {{ t('account.changePassword') }}
        </button>
      </div>
    </form>
  </section>

  <section class="card">
    <div class="card-head">
      <h2>{{ t('account.sessions') }}</h2>
    </div>
    <p
      v-if="sessionsErr"
      class="alert error"
      role="alert"
    >
      {{ sessionsErr }}
    </p>
    <ul class="list">
      <li
        v-for="s in sessions"
        :key="s.id"
        class="list-row"
      >
        <div class="list-main">
          <span class="list-title">
            {{ device(s.userAgent) }}
            <span
              v-if="s.current"
              class="badge accent"
            >{{ t('account.thisDevice') }}</span>
          </span>
          <span class="list-sub">{{ t('account.lastSeen', { time: d(new Date(s.lastSeenAt), 'short') }) }}</span>
        </div>
        <div class="list-end">
          <button
            v-if="!s.current"
            type="button"
            class="ghost danger"
            @click="revoke(s.id)"
          >
            {{ t('account.revoke') }}
          </button>
        </div>
      </li>
    </ul>
  </section>

  <ConnectedAppsSection scope="me" />
</template>
