<!-- SPDX-License-Identifier: MPL-2.0 -->
<!-- Passkeys, authenticator app (ADR 0016) and recovery codes of the signed-in user. -->
<script setup lang="ts">
import { computed, nextTick, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { ApiError, api, call, type Identity, type Passkey, type TOTPSetup, type TOTPStatus } from '@/api/client'
import { createPasskey, isCancelled, passkeysSupported } from '@/api/webauthn'
import { useErrorText } from '@/composables/errors'
import { confirmDialog, promptDialog } from '@/composables/dialog'
import { withReauth } from '@/composables/reauth'
import { useSessionStore } from '@/stores/session'

const { t, d } = useI18n()
const errorText = useErrorText()
const canPasskey = passkeysSupported()

const route = useRoute()
const passkeys = ref<Passkey[]>([])
const identities = ref<Identity[]>([])
const oidcAvailable = ref(false)
const oidcName = ref('')
const remaining = ref<number | null>(null)
const session = useSessionStore()
const totp = ref<TOTPStatus | null>(null)
const totpSetup = ref<TOTPSetup | null>(null)
const totpCode = ref('')
const totpCodeInput = ref<HTMLInputElement | null>(null)
const totpError = ref('')
const qrSource = computed(() => (totpSetup.value ? 'data:image/svg+xml;charset=utf-8,' + encodeURIComponent(totpSetup.value.qrCodeSvg) : ''))
const codes = ref<string[]>([])
const message = ref('')
const error = ref('')
const busy = ref(false)

async function load(): Promise<void> {
  try {
    passkeys.value = (await call(api.GET('/me/passkeys'))).items
    totp.value = await call(api.GET('/me/totp'))
    remaining.value = (await call(api.GET('/me/recovery-codes'))).remaining
    const ids = await call(api.GET('/me/identities'))
    identities.value = ids.items
    oidcAvailable.value = ids.available
    oidcName.value = (await call(api.GET('/auth/methods'))).oidc?.name ?? ''
  } catch (e) {
    error.value = errorText(e)
  }
}
const OIDC_RESULTS: Record<string, [string, 'message' | 'error']> = {
  linked: ['security.linked', 'message'],
  taken: ['security.taken', 'error'],
  failed: ['security.linkFailed', 'error'],
  unavailable: ['login.oidcUnavailable', 'error'],
}

onMounted(async () => {
  await load()
  const result = OIDC_RESULTS[String(route.query.oidc ?? '')]
  if (result) {
    const text = t(result[0], { name: oidcName.value })
    if (result[1] === 'message') message.value = text
    else error.value = text
  }
})

const linkIdentity = () =>
  act(async () => {
    const res = await withReauth(() => call(api.POST('/me/identities')))
    if (res) window.location.assign(res.url)
  })

const unlinkIdentity = (i: Identity) =>
  act(async () => {
    if (!(await confirmDialog(t('security.confirmUnlink', { name: i.provider }), { confirmLabel: t('security.unlink'), danger: true }))) return
    await withReauth(() => call(api.DELETE('/me/identities/{identityId}', { params: { path: { identityId: i.id } } })))
    await load()
  })

async function act(fn: () => Promise<void>): Promise<void> {
  busy.value = true
  message.value = ''
  error.value = ''
  try {
    await fn()
  } catch (e) {
    if (isCancelled(e)) message.value = t('security.cancelled')
    else if (e instanceof ApiError && e.slug === 'last-credential') error.value = e.problem?.detail ?? errorText(e)
    else error.value = errorText(e)
  } finally {
    busy.value = false
  }
}

function deviceName(): string {
  const ua = navigator.userAgent
  if (/iPhone|iPad/.test(ua)) return 'iPhone / iPad'
  if (/Android/.test(ua)) return 'Android'
  if (/Mac OS X/.test(ua)) return 'Mac'
  if (/Windows/.test(ua)) return 'Windows'
  if (/Linux/.test(ua)) return 'Linux'
  return t('security.defaultName')
}

const add = () =>
  act(async () => {
    const name = await promptDialog(t('security.nameLabel'), deviceName(), t('security.add'))
    if (!name) return
    const done = await withReauth(async () => {
      const ceremony = await call(api.POST('/me/passkeys/options'))
      const credential = await createPasskey(ceremony.options)
      await call(api.POST('/me/passkeys', { body: { ceremonyId: ceremony.ceremonyId, name, credential } }))
      return true
    })
    if (done) message.value = t('security.added')
    await load()
  })

const rename = (p: Passkey) =>
  act(async () => {
    const name = await promptDialog(t('security.nameLabel'), p.name, t('security.rename'))
    if (!name || name === p.name) return
    await call(api.PATCH('/me/passkeys/{passkeyId}', { params: { path: { passkeyId: p.id } }, body: { name } }))
    await load()
  })

const remove = (p: Passkey) =>
  act(async () => {
    if (!(await confirmDialog(t('security.confirmRemove', { name: p.name }), { confirmLabel: t('security.remove'), danger: true }))) return
    await withReauth(() => call(api.DELETE('/me/passkeys/{passkeyId}', { params: { path: { passkeyId: p.id } } })))
    await load()
  })

const generate = () =>
  act(async () => {
    if (remaining.value && !(await confirmDialog(t('security.regenerateConfirm'), { confirmLabel: t('security.regenerate') }))) return
    const res = await withReauth(() => call(api.POST('/me/recovery-codes')))
    if (res) codes.value = res.codes
    await load()
  })

const startTOTP = () =>
  act(async () => {
    const setup = await withReauth(() => call(api.POST('/me/totp')))
    if (!setup) return
    totpSetup.value = setup
    totpCode.value = ''
    totpError.value = ''
    await nextTick()
    totpCodeInput.value?.focus()
  })

async function confirmTOTP(): Promise<void> {
  busy.value = true
  totpError.value = ''
  message.value = ''
  try {
    const res = await withReauth(() => call(api.POST('/me/totp/confirm', { body: { code: totpCode.value } })))
    if (!res) return
    totpSetup.value = null
    totpCode.value = ''
    if (res.recoveryCodes?.length) codes.value = res.recoveryCodes
    message.value = t('totp.enabled')
    await session.refresh()
    await load()
  } catch (e) {
    if (e instanceof ApiError && e.fields['/code']) totpError.value = t('totp.wrongCode')
    else if (e instanceof ApiError && e.status === 429) totpError.value = t('login.rateLimited', { seconds: e.retryAfter ?? 60 })
    else totpError.value = errorText(e)
  } finally {
    busy.value = false
  }
}

function cancelTOTP(): void {
  totpSetup.value = null
  totpCode.value = ''
  totpError.value = ''
}

const removeTOTP = () =>
  act(async () => {
    const warning = totp.value?.required ? t('totp.confirmRemoveRequired') : t('totp.confirmRemove')
    if (!(await confirmDialog(warning, { confirmLabel: t('totp.remove'), danger: true }))) return
    const done = await withReauth(async () => {
      await call(api.DELETE('/me/totp'))
      return true
    })
    if (!done) return
    message.value = t('totp.removed')
    await session.refresh()
    await load()
  })

async function copySecret(): Promise<void> {
  if (!totpSetup.value) return
  await navigator.clipboard.writeText(totpSetup.value.secret)
  message.value = t('security.copied')
}

async function copyCodes(): Promise<void> {
  await navigator.clipboard.writeText(codes.value.join('\n'))
  message.value = t('security.copied')
}

function downloadCodes(): void {
  const text = `${t('security.fileHeader')} (${location.host})\n\n${codes.value.join('\n')}\n`
  const url = URL.createObjectURL(new Blob([text], { type: 'text/plain' }))
  const a = Object.assign(document.createElement('a'), { href: url, download: 'gomnom-recovery-codes.txt' })
  a.click()
  URL.revokeObjectURL(url)
}
</script>

<template>
  <section
    class="card"
    data-testid="security"
  >
    <div class="card-head">
      <h2>{{ t('security.title') }}</h2>
    </div>
    <p
      v-if="error"
      class="alert error"
      role="alert"
    >
      {{ error }}
    </p>
    <p
      v-if="message"
      class="alert success"
      role="status"
    >
      {{ message }}
    </p>

    <div class="card-section">
      <p class="label">
        {{ t('security.passkeys') }}
      </p>
      <p
        class="hint"
        style="margin: 0.15rem 0 0.75rem"
      >
        {{ t('security.passkeysHint') }}
      </p>
      <ul
        v-if="passkeys.length"
        class="list"
        style="margin-bottom: 0.75rem"
      >
        <li
          v-for="p in passkeys"
          :key="p.id"
          class="list-row"
        >
          <div class="list-main">
            <span class="list-title">
              {{ p.name }}
              <span
                v-if="p.backedUp"
                class="badge"
              >{{ t('security.synced') }}</span>
            </span>
            <span class="list-sub">
              {{ p.lastUsedAt ? t('security.lastUsed', { time: d(new Date(p.lastUsedAt), 'short') }) : t('security.created', { time: d(new Date(p.createdAt), 'short') }) }}
            </span>
          </div>
          <div class="list-end">
            <button
              type="button"
              class="ghost"
              :disabled="busy"
              @click="rename(p)"
            >
              {{ t('security.rename') }}
            </button>
            <button
              type="button"
              class="ghost danger"
              :disabled="busy"
              @click="remove(p)"
            >
              {{ t('security.remove') }}
            </button>
          </div>
        </li>
      </ul>
      <p
        v-else
        class="hint"
        style="margin-bottom: 0.75rem"
      >
        {{ t('security.none') }}
      </p>
      <button
        v-if="canPasskey"
        type="button"
        data-testid="add-passkey"
        :disabled="busy"
        @click="add"
      >
        {{ t('security.add') }}
      </button>
      <p
        v-else
        class="alert info"
      >
        {{ t('security.unsupported') }}
      </p>
    </div>

    <div
      class="card-section"
      data-testid="totp"
    >
      <p class="label">
        {{ t('totp.title') }}
      </p>
      <p
        class="hint"
        style="margin: 0.15rem 0 0.75rem"
      >
        {{ t('totp.hint') }}
      </p>
      <p
        v-if="totp?.required && !totp.enabled"
        class="alert info"
        role="status"
      >
        {{ t('totp.requiredHint') }}
      </p>
      <form
        v-if="totpSetup"
        class="form-grid totp-setup"
        novalidate
        @submit.prevent="confirmTOTP"
      >
        <ol class="steps">
          <li>{{ t('totp.step1') }}</li>
          <li>{{ t('totp.step2') }}</li>
        </ol>
        <img
          class="totp-qr"
          :src="qrSource"
          :alt="t('totp.qrAlt')"
          width="200"
          height="200"
        >
        <details>
          <summary>{{ t('totp.manual') }}</summary>
          <p class="hint">
            {{ t('totp.manualHint') }}
          </p>
          <p>
            <code
              class="totp-secret"
              data-testid="totp-secret"
            >{{ totpSetup.secret }}</code>
          </p>
          <button
            type="button"
            class="ghost"
            @click="copySecret"
          >
            {{ t('security.copy') }}
          </button>
        </details>
        <div class="field">
          <label for="totp-code">{{ t('totp.code') }}</label>
          <input
            id="totp-code"
            ref="totpCodeInput"
            v-model="totpCode"
            name="code"
            inputmode="numeric"
            autocomplete="one-time-code"
            maxlength="8"
            :aria-invalid="totpError ? 'true' : undefined"
            :aria-describedby="totpError ? 'totp-error' : undefined"
          >
        </div>
        <p
          v-if="totpError"
          id="totp-error"
          class="alert error"
          role="alert"
        >
          {{ totpError }}
        </p>
        <div class="actions">
          <button
            type="submit"
            data-testid="totp-confirm"
            :disabled="busy || totpCode.replace(/\s/g, '').length < 6"
          >
            {{ t('totp.activate') }}
          </button>
          <button
            type="button"
            class="ghost"
            @click="cancelTOTP"
          >
            {{ t('reauth.cancel') }}
          </button>
        </div>
      </form>
      <template v-else-if="totp?.enabled">
        <p
          class="hint"
          style="margin-bottom: 0.75rem"
        >
          {{ totp.confirmedAt ? t('totp.activeSince', { time: d(new Date(totp.confirmedAt), 'short') }) : t('totp.active') }}
        </p>
        <button
          type="button"
          class="ghost danger"
          data-testid="totp-remove"
          :disabled="busy"
          @click="removeTOTP"
        >
          {{ t('totp.remove') }}
        </button>
      </template>
      <button
        v-else
        type="button"
        data-testid="totp-start"
        :class="{ secondary: !totp?.required }"
        :disabled="busy"
        @click="startTOTP"
      >
        {{ t('totp.setUp') }}
      </button>
    </div>

    <div
      v-if="oidcAvailable || identities.length"
      class="card-section"
      data-testid="identities"
    >
      <p class="label">
        {{ t('security.identities') }}
      </p>
      <p
        class="hint"
        style="margin: 0.15rem 0 0.75rem"
      >
        {{ t('security.identitiesHint', { name: oidcName || identities[0]?.provider }) }}
      </p>
      <ul
        v-if="identities.length"
        class="list"
        style="margin-bottom: 0.75rem"
      >
        <li
          v-for="i in identities"
          :key="i.id"
          class="list-row"
        >
          <div class="list-main">
            <span class="list-title">{{ i.provider }}</span>
            <span class="list-sub">
              {{ i.email ? i.email + ' · ' : '' }}{{ i.lastUsedAt ? t('security.lastUsed', { time: d(new Date(i.lastUsedAt), 'short') }) : t('security.created', { time: d(new Date(i.createdAt), 'short') }) }}
            </span>
          </div>
          <div class="list-end">
            <button
              type="button"
              class="ghost danger"
              :disabled="busy"
              @click="unlinkIdentity(i)"
            >
              {{ t('security.unlink') }}
            </button>
          </div>
        </li>
      </ul>
      <button
        v-else-if="oidcAvailable"
        type="button"
        class="secondary"
        :disabled="busy"
        @click="linkIdentity"
      >
        {{ t('security.link', { name: oidcName }) }}
      </button>
    </div>

    <div class="card-section">
      <p class="label">
        {{ t('security.recovery') }}
      </p>
      <p
        class="hint"
        style="margin: 0.15rem 0 0.75rem"
      >
        {{ t('security.recoveryHint') }}
      </p>
      <div
        v-if="codes.length"
        data-testid="recovery-codes"
      >
        <p class="label">
          {{ t('security.codesTitle') }}
        </p>
        <p class="hint">
          {{ t('security.codesHint') }}
        </p>
        <ol class="code-grid">
          <li
            v-for="c in codes"
            :key="c"
          >
            {{ c }}
          </li>
        </ol>
        <div class="actions">
          <button
            type="button"
            class="secondary"
            @click="copyCodes"
          >
            {{ t('security.copy') }}
          </button>
          <button
            type="button"
            class="secondary"
            @click="downloadCodes"
          >
            {{ t('security.download') }}
          </button>
          <button
            type="button"
            @click="codes = []"
          >
            {{ t('security.done') }}
          </button>
        </div>
      </div>
      <template v-else>
        <p
          class="hint"
          style="margin-bottom: 0.75rem"
        >
          {{ remaining ? t('security.remaining', { n: remaining }) : t('security.noCodes') }}
        </p>
        <button
          type="button"
          class="secondary"
          :disabled="busy"
          @click="generate"
        >
          {{ remaining ? t('security.regenerate') : t('security.generate') }}
        </button>
      </template>
    </div>
  </section>
</template>
