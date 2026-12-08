// SPDX-License-Identifier: MPL-2.0
import { defineStore } from 'pinia'
import { forgetPush } from '@/composables/push'
import { computed, ref } from 'vue'
import { ApiError, api, call, setCsrfToken, type HouseholdSummary, type Me, type SecondFactorChallenge } from '@/api/client'
import { getPasskey } from '@/api/webauthn'
import { setLocale, type Locale } from '@/i18n'
import { claimShoppingStorage, useShoppingStore } from './shopping'

const CURRENT_KEY = 'gomnom.household'

function readCurrent(): string | null {
  try {
    return localStorage.getItem(CURRENT_KEY)
  } catch {
    return null
  }
}

export const useSessionStore = defineStore('session', () => {
  const me = ref<Me | null>(null)
  const loaded = ref(false)
  const currentId = ref<string | null>(readCurrent())

  const user = computed(() => me.value?.user ?? null)
  const households = computed<HouseholdSummary[]>(() => me.value?.households ?? [])
  const current = computed<HouseholdSummary | null>(
    () => households.value.find((h) => h.id === currentId.value) ?? households.value[0] ?? null,
  )

  function apply(data: Me): void {
    claimShoppingStorage(data.user.id)
    me.value = data
    setCsrfToken(data.csrfToken)
    loaded.value = true
  }

  /** Loads the session once; returns whether a user is signed in. */
  async function ensure(): Promise<boolean> {
    if (loaded.value) return me.value !== null
    try {
      apply(await call(api.GET('/me')))
    } catch {
      me.value = null
      loaded.value = true
    }
    return me.value !== null
  }

  /**
   * Signs in with e-mail and password. With an authenticator app set up
   * (ADR 0016) it returns the pending sign-in instead; finish it with
   * secondFactor().
   */
  async function login(email: string, password: string): Promise<SecondFactorChallenge | null> {
    try {
      const data = await call(api.POST('/auth/password-login', { body: { email, password } }))
      apply(data)
      setLocale(data.user.locale as Locale)
      return null
    } catch (e) {
      if (e instanceof ApiError && e.slug === 'second-factor-required' && e.problem?.secondFactor) return e.problem.secondFactor
      throw e
    }
  }

  /** Second step of a password sign-in: TOTP, recovery code or passkey. */
  async function secondFactor(token: string, method: 'totp' | 'recovery', code: string): Promise<void> {
    const data = await call(api.POST('/auth/second-factor', { body: { token, method, code } }))
    apply(data)
    setLocale(data.user.locale as Locale)
  }

  async function secondFactorPasskey(token: string): Promise<void> {
    const ceremony = await call(api.POST('/auth/second-factor/passkey-options', { body: { token } }))
    const credential = await getPasskey(ceremony.options)
    const data = await call(
      api.POST('/auth/second-factor', { body: { token, method: 'passkey', ceremonyId: ceremony.ceremonyId, credential } }),
    )
    apply(data)
    setLocale(data.user.locale as Locale)
  }

  /** Signs in with a passkey; also used to confirm sensitive actions. */
  async function passkeyLogin(): Promise<void> {
    const ceremony = await call(api.POST('/auth/passkey-login/options'))
    const credential = await getPasskey(ceremony.options)
    const data = await call(api.POST('/auth/passkey-login', { body: { ceremonyId: ceremony.ceremonyId, credential } }))
    const first = me.value === null
    apply(data)
    if (first) setLocale(data.user.locale as Locale)
  }

  async function recoveryLogin(email: string, code: string): Promise<void> {
    const data = await call(api.POST('/auth/recovery-login', { body: { email, code } }))
    apply(data)
    setLocale(data.user.locale as Locale)
  }

  async function registerWithInvitation(body: {
    token: string
    email: string
    displayName: string
    password: string
    locale: Locale
  }): Promise<void> {
    const data = await call(api.POST('/invitations/register', { body }))
    apply(data)
    setLocale(data.user.locale as Locale)
  }

  async function logout(): Promise<void> {
    await forgetPush()
    try {
      await call(api.POST('/auth/logout'))
    } finally {
      reset()
    }
  }

  async function refresh(): Promise<void> {
    apply(await call(api.GET('/me')))
  }

  function reset(): void {
    // Offline copies of shopping lists must not outlive the session.
    useShoppingStore().reset()
    me.value = null
    setCsrfToken('')
    loaded.value = true
  }

  function selectHousehold(id: string): void {
    currentId.value = id
    try {
      localStorage.setItem(CURRENT_KEY, id)
    } catch {
      // only remembered for this session
    }
  }

  return { me, user, households, current, loaded, ensure, login, secondFactor, secondFactorPasskey, passkeyLogin, recoveryLogin, registerWithInvitation, logout, refresh, reset, selectHousehold }
})
