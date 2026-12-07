<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { ApiError, api, call } from '@/api/client'
import { isCancelled, passkeysSupported } from '@/api/webauthn'
import { useErrorText } from '@/composables/errors'
import { safeNext } from '@/router'
import { useSessionStore } from '@/stores/session'
import logoText from '@/assets/logo-text.png'

const { t } = useI18n()
const session = useSessionStore()
const route = useRoute()
const router = useRouter()
const errorText = useErrorText()

const mode = ref<'login' | 'recovery'>('login')
const email = ref('')
const password = ref('')
const code = ref('')
const busy = ref(false)
const error = ref('')
const canPasskey = passkeysSupported()
const oidcName = ref('')
const signupEnabled = ref(false)

const OIDC_MESSAGES: Record<string, string> = {
  unlinked: 'login.oidcUnlinked',
  failed: 'login.oidcFailed',
  unavailable: 'login.oidcUnavailable',
}

onMounted(async () => {
  try {
    const methods = await call(api.GET('/auth/methods'))
    oidcName.value = methods.oidc?.name ?? ''
    signupEnabled.value = methods.signup
  } catch {
    oidcName.value = ''
  }
  const reason = route.query.oidc
  if (typeof reason === 'string' && OIDC_MESSAGES[reason]) error.value = t(OIDC_MESSAGES[reason], { name: oidcName.value })
})

async function withOIDC(): Promise<void> {
  busy.value = true
  error.value = ''
  try {
    const res = await call(api.POST('/auth/oidc/start', { body: { next: safeNext(route.query.next) } }))
    window.location.assign(res.url)
  } catch (e) {
    error.value = explain(e, t('login.oidcFailed'))
    busy.value = false
  }
}

function explain(e: unknown, invalid: string): string {
  if (e instanceof ApiError && (e.slug === 'invalid-credentials' || e.slug === 'passkey-failed')) return invalid
  if (e instanceof ApiError && e.status === 429) return t('login.rateLimited', { seconds: e.retryAfter ?? 60 })
  return errorText(e)
}

async function run(action: () => Promise<void>, invalid: string, next: () => string): Promise<void> {
  busy.value = true
  error.value = ''
  try {
    await action()
    password.value = ''
    code.value = ''
    await router.replace(next())
  } catch (e) {
    error.value = isCancelled(e) ? '' : explain(e, invalid)
  } finally {
    busy.value = false
  }
}

const withPasskey = () => run(() => session.passkeyLogin(), t('login.passkeyFailed'), () => safeNext(route.query.next))
const withPassword = () => run(() => session.login(email.value, password.value), t('login.failed'), () => safeNext(route.query.next))
const withRecovery = () => run(() => session.recoveryLogin(email.value, code.value), t('login.recoveryFailed'), () => '/account?recovered=1')

function switchMode(m: 'login' | 'recovery'): void {
  mode.value = m
  error.value = ''
}
</script>

<template>
  <section class="card narrow">
    <img
      class="login-logo"
      :src="logoText"
      alt="GoMnom"
      width="160"
      height="163"
    >
    <div class="card-head">
      <h1>{{ mode === 'login' ? t('login.title') : t('login.useRecovery') }}</h1>
      <p>{{ t('login.subtitle') }}</p>
    </div>

    <div
      v-if="mode === 'login'"
      class="form-grid"
    >
      <p
        v-if="error"
        class="alert error"
        role="alert"
      >
        {{ error }}
      </p>
      <button
        v-if="canPasskey"
        type="button"
        class="block"
        data-testid="passkey-login"
        :disabled="busy"
        @click="withPasskey"
      >
        {{ t('login.passkey') }}
      </button>
      <button
        v-if="oidcName"
        type="button"
        class="block secondary"
        data-testid="oidc-login"
        :disabled="busy"
        @click="withOIDC"
      >
        {{ t('login.oidc', { name: oidcName }) }}
      </button>
      <p
        v-if="canPasskey || oidcName"
        class="divider"
      >
        {{ t('login.or') }}
      </p>
      <form
        class="form-grid"
        novalidate
        @submit.prevent="withPassword"
      >
        <div class="field">
          <label for="login-email">{{ t('login.email') }}</label>
          <input
            id="login-email"
            v-model="email"
            name="email"
            type="email"
            autocomplete="username webauthn"
            required
          >
        </div>
        <div class="field">
          <label for="login-password">{{ t('login.password') }}</label>
          <input
            id="login-password"
            v-model="password"
            name="password"
            type="password"
            autocomplete="current-password"
            required
          >
        </div>
        <button
          type="submit"
          :class="{ secondary: canPasskey }"
          :disabled="busy || !email || !password"
        >
          {{ busy ? t('login.busy') : t('login.submit') }}
        </button>
      </form>
      <p class="hint">
        <button
          type="button"
          class="linklike"
          @click="switchMode('recovery')"
        >
          {{ t('login.useRecovery') }}
        </button>
      </p>
      <p
        v-if="signupEnabled"
        class="hint"
      >
        <RouterLink
          to="/signup"
          data-testid="to-signup"
        >
          {{ t('login.signup') }}
        </RouterLink>
      </p>
      <p
        v-else
        class="hint"
      >
        {{ t('login.firstAccount') }}
      </p>
    </div>

    <form
      v-else
      class="form-grid"
      novalidate
      @submit.prevent="withRecovery"
    >
      <div class="field">
        <label for="recovery-email">{{ t('login.email') }}</label>
        <input
          id="recovery-email"
          v-model="email"
          name="email"
          type="email"
          autocomplete="username"
        >
      </div>
      <div class="field">
        <label for="recovery-code">{{ t('login.recoveryCode') }}</label>
        <input
          id="recovery-code"
          v-model="code"
          name="code"
          autocomplete="one-time-code"
          autocapitalize="characters"
          spellcheck="false"
          placeholder="XXXX-XXXX-XXXX-XXXX"
        >
      </div>
      <p
        v-if="error"
        class="alert error"
        role="alert"
      >
        {{ error }}
      </p>
      <button
        type="submit"
        :disabled="busy || !email || !code"
      >
        {{ t('login.recoverySubmit') }}
      </button>
      <p class="hint">
        <button
          type="button"
          class="linklike"
          @click="switchMode('login')"
        >
          {{ t('login.backToLogin') }}
        </button>
      </p>
    </form>
  </section>
</template>
