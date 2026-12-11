<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { ApiError, api, call, type OAuthConsentRequest, type Scope } from '@/api/client'
import { useErrorText } from '@/composables/errors'
import { useSessionStore } from '@/stores/session'

// Consent page of the remote MCP endpoint (ADR 0013). An app (ChatGPT,
// Claude, …) asked to act on behalf of the signed-in person; the person
// picks one household and the permissions, or declines.
const { t } = useI18n()
const route = useRoute()
const session = useSessionStore()
const errorText = useErrorText()

const request = ref<OAuthConsentRequest | null>(null)
const householdId = ref('')
const scopes = ref<Scope[]>([])
const loading = ref(true)
const busy = ref(false)
const leaving = ref(false)
const gone = ref(false)
const error = ref('')

const id = computed(() => (typeof route.query.request === 'string' ? route.query.request : ''))
const household = computed(() => request.value?.households.find((h) => h.id === householdId.value))
// What the person's role in the chosen household allows ...
const allowed = computed<Scope[]>(() => household.value?.scopes ?? [])
// ... what the app asked for (everything allowed when it did not say) ...
const requested = computed<Scope[]>(() => {
  const r = request.value
  if (!r) return []
  return r.scopes.length ? r.scopes : allowed.value
})
const offered = computed(() => requested.value.filter((s) => allowed.value.includes(s)))
const withheld = computed(() => requested.value.filter((s) => !offered.value.includes(s)))
// ... and what else the person may grant. Apps remember the permissions they
// saw when they were set up and miss newer ones; these start unchecked.
const extra = computed(() => allowed.value.filter((s) => !requested.value.includes(s)))

watch(offered, (o) => {
  scopes.value = [...o]
})

onMounted(async () => {
  if (!id.value) {
    gone.value = true
    loading.value = false
    return
  }
  try {
    const r = await call(api.GET('/oauth/requests/{requestId}', { params: { path: { requestId: id.value } } }))
    request.value = r
    const current = r.households.find((h) => h.id === session.current?.id)
    householdId.value = (current ?? r.households[0])?.id ?? ''
  } catch (e) {
    if (e instanceof ApiError && e.status === 404) gone.value = true
    else error.value = errorText(e)
  } finally {
    loading.value = false
  }
})

function toggle(s: Scope): void {
  const i = scopes.value.indexOf(s)
  if (i >= 0) scopes.value.splice(i, 1)
  else scopes.value.push(s)
}

function leave(url: string): void {
  leaving.value = true
  window.location.assign(url)
}

async function approve(): Promise<void> {
  error.value = ''
  busy.value = true
  try {
    const res = await call(api.POST('/oauth/requests/{requestId}/approve', {
      params: { path: { requestId: id.value } },
      body: { householdId: householdId.value, scopes: scopes.value },
    }))
    leave(res.redirectUrl)
  } catch (e) {
    if (e instanceof ApiError && e.status === 404) gone.value = true
    else error.value = errorText(e)
    busy.value = false
  }
}

async function deny(): Promise<void> {
  error.value = ''
  busy.value = true
  try {
    const res = await call(api.POST('/oauth/requests/{requestId}/deny', { params: { path: { requestId: id.value } } }))
    leave(res.redirectUrl)
  } catch (e) {
    if (e instanceof ApiError && e.status === 404) gone.value = true
    else error.value = errorText(e)
    busy.value = false
  }
}
</script>

<template>
  <div
    class="connect"
    data-testid="connect"
  >
    <p
      v-if="loading"
      class="hint"
    >
      {{ t('connect.loading') }}
    </p>
    <section
      v-else-if="gone"
      class="card"
    >
      <div class="card-head">
        <h1>{{ t('connect.goneTitle') }}</h1>
        <p>{{ t('connect.gone') }}</p>
      </div>
    </section>
    <section
      v-else-if="leaving"
      class="card"
    >
      <div class="card-head">
        <h1>{{ t('connect.leaving', { host: request?.redirectHost ?? '' }) }}</h1>
      </div>
    </section>
    <section
      v-else-if="request"
      class="card"
    >
      <div class="card-head">
        <h1>{{ t('connect.title', { name: request.clientName }) }}</h1>
        <p>{{ t('connect.intro', { name: request.clientName, person: session.user?.displayName ?? '' }) }}</p>
      </div>
      <p
        class="alert info"
        data-testid="connect-origin"
      >
        <template v-if="request.verifiedDomain">
          {{ t('connect.verified', { host: request.redirectHost }) }}
        </template>
        <template v-else>
          {{ t('connect.unverified', { host: request.redirectHost }) }}
        </template>
      </p>
      <p
        v-if="!request.households.length"
        class="alert error"
        role="alert"
      >
        {{ t('connect.noHousehold') }}
      </p>
      <form
        v-else
        class="form-grid"
        @submit.prevent="approve"
      >
        <div class="field">
          <label
            for="connect-household"
            class="label"
          >{{ t('connect.household') }}</label>
          <select
            id="connect-household"
            v-model="householdId"
            name="household"
            data-testid="connect-household"
          >
            <option
              v-for="h in request.households"
              :key="h.id"
              :value="h.id"
            >
              {{ h.name }}
            </option>
          </select>
        </div>
        <fieldset class="plain field">
          <legend class="label">
            {{ t('connect.permissions') }}
          </legend>
          <div class="stack">
            <label
              v-for="s in offered"
              :key="s"
              class="check-row"
            >
              <input
                type="checkbox"
                name="scopes"
                :value="s"
                :checked="scopes.includes(s)"
                @change="toggle(s)"
              >
              <span>{{ t(`connect.scope.${s}`) }}</span>
            </label>
          </div>
          <p
            v-if="withheld.length"
            class="hint"
          >
            {{ t('connect.withheld') }}
          </p>
        </fieldset>
        <fieldset
          v-if="extra.length"
          class="plain field"
          data-testid="connect-extra"
        >
          <legend class="label">
            {{ t('connect.extra') }}
          </legend>
          <p class="hint">
            {{ t('connect.extraHint', { name: request.clientName }) }}
          </p>
          <div class="stack">
            <label
              v-for="s in extra"
              :key="s"
              class="check-row"
            >
              <input
                type="checkbox"
                name="scopes"
                :value="s"
                :checked="scopes.includes(s)"
                @change="toggle(s)"
              >
              <span>{{ t(`connect.scope.${s}`) }}</span>
            </label>
          </div>
        </fieldset>
        <p class="hint">
          {{ t('connect.limits') }}
        </p>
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
            :disabled="busy || !scopes.length || !householdId"
            data-testid="connect-approve"
          >
            {{ t('connect.approve') }}
          </button>
          <button
            type="button"
            class="ghost"
            :disabled="busy"
            data-testid="connect-deny"
            @click="deny"
          >
            {{ t('connect.deny') }}
          </button>
        </div>
      </form>
    </section>
    <p
      v-else-if="error"
      class="alert error"
      role="alert"
    >
      {{ error }}
    </p>
  </div>
</template>

<style scoped>
.connect {
  max-width: 36rem;
  margin: 0 auto;
}
.connect h1 {
  font-size: 1.5rem;
}
</style>
