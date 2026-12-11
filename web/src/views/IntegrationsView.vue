<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import IssuedTokenCard from '@/components/IssuedTokenCard.vue'
import ConnectedAppsSection from '@/components/ConnectedAppsSection.vue'
import ScopeChecklist from '@/components/ScopeChecklist.vue'
import { api, call, type Scope, type ServiceAccount } from '@/api/client'
import { confirmDialog } from '@/composables/dialog'
import { useErrorText } from '@/composables/errors'
import { withReauth } from '@/composables/reauth'
import { useSessionStore } from '@/stores/session'
import { useSystemStore } from '@/stores/system'

const { t, d } = useI18n()
const session = useSessionStore()
const errorText = useErrorText()
const system = useSystemStore()
if (!system.info) void system.load()
const mcpUrl = computed(() => system.info?.mcpUrl ?? '')

async function copyMcpUrl(): Promise<void> {
  await navigator.clipboard.writeText(mcpUrl.value)
  message.value = t('integrations.mcpCopied')
}

const accounts = ref<ServiceAccount[]>([])
const error = ref('')
const message = ref('')
const issued = ref<{ name: string; token: string } | null>(null)

const householdName = computed(() => session.current?.name ?? '')
const isManager = computed(() => session.current?.role === 'owner' || session.current?.role === 'admin')

async function load(): Promise<void> {
  if (!session.current || !isManager.value) return
  try {
    accounts.value = (await call(api.GET('/households/{householdId}/service-accounts', { params: { path: { householdId: session.current.id } } }))).items
  } catch (e) {
    error.value = errorText(e)
  }
}
watch(
  () => session.current?.id,
  () => {
    issued.value = null
    void load()
  },
  { immediate: true },
)

async function run(fn: () => Promise<void>): Promise<void> {
  error.value = ''
  message.value = ''
  try {
    await fn()
  } catch (e) {
    error.value = errorText(e)
  }
  await load()
}

const rotate = (a: ServiceAccount) =>
  run(async () => {
    if (!(await confirmDialog(t('integrations.rotateConfirm', { name: a.name }), { confirmLabel: t('integrations.rotate') }))) return
    const householdId = session.current!.id
    const res = await withReauth(() =>
      call(api.POST('/households/{householdId}/service-accounts/{serviceAccountId}/rotate', {
        params: { path: { householdId, serviceAccountId: a.id } },
        body: { expiresInDays: 90 },
      })),
    )
    if (res) issued.value = { name: res.serviceAccount.name, token: res.token }
  })

const remove = (a: ServiceAccount) =>
  run(async () => {
    if (!(await confirmDialog(t('integrations.deleteConfirm', { name: a.name }), { confirmLabel: t('integrations.delete'), danger: true }))) return
    await call(api.DELETE('/households/{householdId}/service-accounts/{serviceAccountId}', {
      params: { path: { householdId: session.current!.id, serviceAccountId: a.id } },
    }))
  })

// ---- editing name and scopes ----------------------------------------------
const editing = ref<{ id: string; name: string; scopes: Scope[] } | null>(null)

function startEdit(a: ServiceAccount): void {
  editing.value = { id: a.id, name: a.name, scopes: [...a.scopes] }
}

/** Saves only what changed: a scope change needs a recent sign-in, a new name does not. */
const saveEdit = (a: ServiceAccount) =>
  run(async () => {
    const e = editing.value
    if (!e) return
    const name = e.name.trim()
    const scopesChanged = e.scopes.length !== a.scopes.length || e.scopes.some((s) => !a.scopes.includes(s))
    const body: { name?: string; scopes?: Scope[] } = {}
    if (name !== a.name) body.name = name
    if (scopesChanged) body.scopes = e.scopes
    if (body.name !== undefined || body.scopes) {
      const res = await withReauth(() =>
        call(api.PATCH('/households/{householdId}/service-accounts/{serviceAccountId}', {
          params: { path: { householdId: session.current!.id, serviceAccountId: a.id } },
          body,
        })),
      )
      if (!res) return
    }
    editing.value = null
    message.value = t('integrations.saved', { name: name || a.name })
  })

function expired(a: ServiceAccount): boolean {
  return !!a.expiresAt && new Date(a.expiresAt).getTime() < Date.now()
}
</script>

<template>
  <header class="page-head">
    <h1>{{ t('integrations.title') }}</h1>
    <p>{{ t('integrations.subtitle', { name: householdName }) }}</p>
  </header>
  <p
    v-if="!isManager"
    class="alert info"
  >
    {{ t('integrations.onlyManagers') }}
  </p>
  <template v-else>
    <p
      v-if="error"
      class="alert error"
      role="alert"
      style="margin-bottom: 1rem"
    >
      {{ error }}
    </p>
    <p
      v-if="message"
      class="alert success"
      role="status"
      style="margin-bottom: 1rem"
    >
      {{ message }}
    </p>

    <IssuedTokenCard
      v-if="issued"
      :name="issued.name"
      :token="issued.token"
      @copied="message = t('integrations.copied')"
      @done="issued = null"
    />

    <section
      class="card"
      data-testid="mcp-endpoint"
    >
      <div class="card-head">
        <h2>{{ t('integrations.mcpTitle') }}</h2>
        <p>{{ mcpUrl ? t('integrations.mcpHint') : t('integrations.mcpOff') }}</p>
      </div>
      <div
        v-if="mcpUrl"
        class="mcp-row"
      >
        <code
          class="mcp-url"
          data-testid="mcp-url"
        >{{ mcpUrl }}</code>
        <button
          type="button"
          class="ghost"
          @click="copyMcpUrl"
        >
          {{ t('integrations.mcpCopy') }}
        </button>
      </div>
    </section>

    <section class="card">
      <div class="card-head row">
        <h2>{{ t('integrations.list') }}</h2>
        <RouterLink
          class="button"
          :to="{ name: 'integration-new' }"
          data-testid="new-service-account"
        >
          {{ t('integrations.create') }}
        </RouterLink>
      </div>
      <ul
        v-if="accounts.length"
        class="list"
        data-testid="service-accounts"
      >
        <li
          v-for="a in accounts"
          :key="a.id"
          class="list-row"
        >
          <div class="list-main">
            <span class="list-title">
              {{ a.name }}
              <code
                v-if="a.tokenHint"
                class="hint"
              >{{ a.tokenHint }}…</code>
            </span>
            <span class="list-sub">
              <span
                v-if="a.expiresAt"
                :class="{ 'field-error': expired(a) }"
              >{{ expired(a) ? t('integrations.expired') : t('integrations.expires', { time: d(new Date(a.expiresAt), 'short') }) }}</span>
              · {{ a.lastUsedAt ? t('integrations.lastUsed', { time: d(new Date(a.lastUsedAt), 'short') }) : t('integrations.neverUsed') }}
            </span>
            <span
              class="chips"
              style="margin-top: 0.4rem"
            >
              <span
                v-for="s in a.scopes"
                :key="s"
                class="badge"
              >{{ t(`scopes.${s}`) }}</span>
            </span>
          </div>
          <div class="list-end stacked">
            <button
              v-if="editing?.id !== a.id"
              type="button"
              class="ghost"
              data-testid="edit-service-account"
              @click="startEdit(a)"
            >
              {{ t('integrations.edit') }}
            </button>
            <button
              type="button"
              class="ghost"
              @click="rotate(a)"
            >
              {{ t('integrations.rotate') }}
            </button>
            <button
              type="button"
              class="ghost danger"
              @click="remove(a)"
            >
              {{ t('integrations.delete') }}
            </button>
          </div>
          <form
            v-if="editing?.id === a.id"
            class="account-edit"
            data-testid="service-account-edit"
            @submit.prevent="saveEdit(a)"
          >
            <div class="field">
              <label :for="`sa-name-${a.id}`">{{ t('integrations.name') }}</label>
              <input
                :id="`sa-name-${a.id}`"
                v-model="editing.name"
                maxlength="60"
                required
              >
            </div>
            <ScopeChecklist v-model="editing.scopes" />
            <p class="hint">
              {{ t('integrations.editHint') }}
            </p>
            <div class="actions">
              <button
                type="submit"
                :disabled="!editing.scopes.length || !editing.name.trim()"
              >
                {{ t('integrations.save') }}
              </button>
              <button
                type="button"
                class="secondary"
                @click="editing = null"
              >
                {{ t('integrations.cancel') }}
              </button>
            </div>
          </form>
        </li>
      </ul>
      <p
        v-else
        class="hint"
      >
        {{ t('integrations.none') }}
      </p>
    </section>
    <ConnectedAppsSection scope="household" />
  </template>
</template>

<style scoped>
.mcp-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.5rem 1rem;
}
.mcp-url {
  font-size: 1rem;
}
.account-edit {
  flex-basis: 100%;
  display: grid;
  gap: 0.75rem;
  padding: 0.75rem 0 0.25rem;
}
</style>
