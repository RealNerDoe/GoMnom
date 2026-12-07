<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import IssuedTokenCard from '@/components/IssuedTokenCard.vue'
import { api, call, type Scope } from '@/api/client'
import { useErrorText } from '@/composables/errors'
import { withReauth } from '@/composables/reauth'
import { useSessionStore } from '@/stores/session'

const { t } = useI18n()
const session = useSessionStore()
const router = useRouter()
const errorText = useErrorText()

const SCOPES: Scope[] = ['household:read', 'recipes:read', 'recipes:write', 'jobs:claim', 'jobs:complete', 'calendar:read', 'shopping:read']
const VALIDITY = [30, 90, 365]

const name = ref('')
const scopes = ref<Scope[]>(['household:read'])
const days = ref(90)
const busy = ref(false)
const error = ref('')
const message = ref('')
const issued = ref<{ name: string; token: string } | null>(null)

const householdName = computed(() => session.current?.name ?? '')
const isManager = computed(() => session.current?.role === 'owner' || session.current?.role === 'admin')

// A token belongs to one household; switching households starts over.
watch(() => session.current?.id, () => { issued.value = null })

function toggle(s: Scope): void {
  const i = scopes.value.indexOf(s)
  if (i >= 0) scopes.value.splice(i, 1)
  else scopes.value.push(s)
}

async function create(): Promise<void> {
  if (!session.current) return
  error.value = ''
  busy.value = true
  try {
    const householdId = session.current.id
    const res = await withReauth(() =>
      call(api.POST('/households/{householdId}/service-accounts', {
        params: { path: { householdId } },
        body: { name: name.value, scopes: scopes.value, expiresInDays: days.value },
      })),
    )
    if (res) issued.value = { name: res.serviceAccount.name, token: res.token }
  } catch (e) {
    error.value = errorText(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <header class="page-head">
    <h1>{{ t('integrations.create') }}</h1>
    <p>{{ t('integrations.subtitle', { name: householdName }) }}</p>
  </header>
  <p
    v-if="!isManager"
    class="alert info"
  >
    {{ t('integrations.onlyManagers') }}
  </p>
  <template v-else-if="issued">
    <p
      v-if="message"
      class="alert success"
      role="status"
      style="margin-bottom: 1rem"
    >
      {{ message }}
    </p>
    <IssuedTokenCard
      :name="issued.name"
      :token="issued.token"
      @copied="message = t('integrations.copied')"
      @done="router.push({ name: 'integrations' })"
    />
  </template>
  <section
    v-else
    class="card"
  >
    <div class="card-head">
      <p>{{ t('integrations.createHint') }}</p>
    </div>
    <form
      class="form-grid"
      data-testid="create-service-account"
      @submit.prevent="create"
    >
      <div class="field-row">
        <div class="field">
          <label
            for="sa-name"
            class="label"
          >{{ t('integrations.name') }}</label>
          <input
            id="sa-name"
            v-model="name"
            name="name"
            maxlength="60"
            :placeholder="t('integrations.namePlaceholder')"
          >
        </div>
        <div class="field">
          <label
            for="sa-days"
            class="label"
          >{{ t('integrations.validity') }}</label>
          <select
            id="sa-days"
            v-model.number="days"
            name="days"
          >
            <option
              v-for="n in VALIDITY"
              :key="n"
              :value="n"
            >
              {{ t('integrations.days', { n }) }}
            </option>
          </select>
        </div>
      </div>
      <fieldset class="plain field">
        <legend class="label">
          {{ t('integrations.scopes') }}
        </legend>
        <div class="scope-grid">
          <label
            v-for="s in SCOPES"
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
            <span>{{ t(`scopes.${s}`) }}<code class="hint">{{ s }}</code></span>
          </label>
        </div>
      </fieldset>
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
          :disabled="busy || !name.trim() || !scopes.length"
        >
          {{ t('integrations.submit') }}
        </button>
        <RouterLink
          class="button ghost"
          :to="{ name: 'integrations' }"
        >
          {{ t('editor.cancel') }}
        </RouterLink>
      </div>
    </form>
  </section>
</template>

<style scoped>
.scope-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(16rem, 1fr));
  gap: 0.5rem 1.5rem;
}
</style>
