<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, call, ApiError, type AIJob, type AIStatus } from '@/api/client'
import { resolveSuggestion } from '@/composables/aiSuggestions'
import { useErrorText } from '@/composables/errors'
import { formatCents } from '@/lib/amount'
import { useSessionStore } from '@/stores/session'

const { t, d, n, locale } = useI18n()
const session = useSessionStore()
const errorText = useErrorText()

const status = ref<AIStatus | null>(null)
const etag = ref('')
const jobs = ref<AIJob[]>([])
const error = ref('')
const message = ref('')
const fields = ref<Record<string, string>>({})
const form = ref({ enabled: false, budgetEuros: '2', recipesPerCycle: 2 })

const hh = computed(() => session.current?.id ?? '')
const isManager = computed(() => session.current?.role === 'owner' || session.current?.role === 'admin')
const provider = computed(() => status.value?.mode === 'internal_provider')
const spentCents = computed(() => (status.value?.spentMicrocents ?? 0) / 1_000_000)
const spentShare = computed(() => {
  const budget = status.value?.budgetCents ?? 0
  return budget > 0 ? Math.min(spentCents.value / budget, 1) : 0
})
const euros = (cents: number) => formatCents(cents, locale.value)

async function load(): Promise<void> {
  if (!hh.value) return
  error.value = ''
  try {
    const res = await api.GET('/households/{householdId}/ai', { params: { path: { householdId: hh.value } } })
    status.value = await call(Promise.resolve(res))
    etag.value = res.response.headers.get('ETag') ?? ''
    form.value = {
      enabled: status.value.enabled,
      budgetEuros: String(status.value.budgetCents / 100),
      recipesPerCycle: status.value.recipesPerCycle,
    }
    jobs.value = (await call(api.GET('/households/{householdId}/ai/jobs', {
      params: { path: { householdId: hh.value }, query: { limit: 20 } },
    }))).items
  } catch (e) {
    error.value = errorText(e)
  }
}
watch(hh, () => void load(), { immediate: true })

async function save(): Promise<void> {
  error.value = ''
  message.value = ''
  fields.value = {}
  const budget = Math.round(Number(form.value.budgetEuros.replace(',', '.')) * 100)
  if (!Number.isFinite(budget)) {
    fields.value = { '/budgetCents': t('ai.budgetInvalid') }
    return
  }
  try {
    const res = await api.PUT('/households/{householdId}/ai', {
      params: { path: { householdId: hh.value }, header: { 'If-Match': etag.value } },
      body: { enabled: form.value.enabled, budgetCents: budget, recipesPerCycle: Number(form.value.recipesPerCycle) },
    })
    status.value = await call(Promise.resolve(res))
    etag.value = res.response.headers.get('ETag') ?? ''
    message.value = t('ai.saved')
    await load()
  } catch (e) {
    if (e instanceof ApiError) fields.value = e.fields
    error.value = errorText(e)
  }
}

async function resolve(j: AIJob, action: 'apply' | 'dismiss'): Promise<void> {
  error.value = ''
  message.value = ''
  try {
    await resolveSuggestion(hh.value, j.id, action)
    message.value = t(action === 'apply' ? 'ai.applied' : 'ai.dismissed')
  } catch (e) {
    error.value = e instanceof ApiError && e.status === 412 ? t('ai.stale') : errorText(e)
  }
  await load()
}

const isSuggestion = (j: AIJob) => j.kind !== 'recipe.generate' && j.status === 'completed' && !j.resolution
const canResolve = (j: AIJob) => j.kind !== 'mealplan.suggest_order' || isManager.value
const statusClass = (j: AIJob) => ({ completed: 'accent', failed: 'danger', expired: 'danger' })[j.status as string] ?? ''

function linkOf(j: AIJob): { name: string; params: Record<string, string> } | null {
  const ctx = j.context ?? {}
  if (j.kind === 'ingredient.suggest_mapping' && typeof ctx.recipeId === 'string') return { name: 'recipe', params: { id: ctx.recipeId } }
  if (typeof ctx.week === 'string') {
    return j.kind === 'mealplan.suggest_order' ? { name: 'plan-week', params: { week: ctx.week } } : { name: 'vote-week', params: { week: ctx.week } }
  }
  return null
}

function summary(j: AIJob): string {
  const r = j.result ?? {}
  switch (j.kind) {
    case 'recipe.generate':
      return t('ai.summaryGenerate', {
        created: Array.isArray(r.recipeIds) ? r.recipeIds.length : 0,
        reused: Array.isArray(r.reuse) ? r.reuse.length : 0,
      })
    case 'mealplan.suggest_order':
      return typeof r.reason === 'string' && r.reason ? r.reason : t('ai.summaryOrder')
    default:
      return t('ai.summaryMapping', { n: Array.isArray(r.mappings) ? r.mappings.length : 0 })
  }
}
</script>

<template>
  <header class="page-head">
    <h1>{{ t('ai.title') }}</h1>
    <p>{{ t('ai.subtitle') }}</p>
  </header>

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

  <template v-if="status">
    <p
      v-if="status.mode === 'disabled'"
      class="alert info"
      style="margin-bottom: 1rem"
    >
      {{ t('ai.instanceOff') }}
    </p>

    <section class="card">
      <div class="card-head">
        <h2>{{ t('ai.status') }}</h2>
      </div>
      <dl class="facts">
        <template v-if="provider">
          <dt>{{ t('ai.provider') }}</dt>
          <dd>{{ status.providerReady ? `${status.provider} · ${status.model}` : t('ai.providerMissing') }}</dd>
          <dt>{{ t('ai.spent') }}</dt>
          <dd data-testid="ai-spent">
            {{ euros(spentCents) }} / {{ euros(status.budgetCents) }}
            <progress
              :value="spentShare"
              max="1"
              style="display: block; width: 100%; margin-top: 0.3rem"
              :aria-label="t('ai.spent')"
            />
          </dd>
          <dt>{{ t('ai.usage') }}</dt>
          <dd>{{ t('ai.usageText', { calls: status.calls, input: n(status.inputTokens), output: n(status.outputTokens) }) }}</dd>
        </template>
        <dt>{{ t('ai.openJobs') }}</dt>
        <dd>{{ status.openJobs }}</dd>
        <dt>{{ t('ai.agents') }}</dt>
        <dd data-testid="ai-agents">
          <template v-if="status.agents.length">
            <span
              v-for="a in status.agents"
              :key="a.id"
              style="display: block"
            >
              {{ a.name }} · {{ a.lastUsedAt ? t('ai.lastSeen', { time: d(new Date(a.lastUsedAt), 'short') }) : t('ai.neverSeen') }}
            </span>
          </template>
          <span v-else>
            {{ t('ai.noAgents') }}
            <RouterLink
              v-if="isManager"
              to="/household/integrations"
            >{{ t('ai.createAgent') }}</RouterLink>
          </span>
        </dd>
      </dl>
    </section>

    <section class="card">
      <div class="card-head">
        <h2>{{ t('ai.settings') }}</h2>
        <p>{{ t(`ai.mode.${status.mode}`) }}</p>
      </div>
      <form
        class="form-grid"
        data-testid="ai-settings"
        @submit.prevent="save"
      >
        <label class="check-row">
          <input
            v-model="form.enabled"
            type="checkbox"
            name="enabled"
            :disabled="!isManager"
            data-testid="ai-enabled"
          >
          <span>{{ t('ai.enable') }}</span>
        </label>
        <div
          class="alert info"
          data-testid="ai-disclosure"
        >
          <strong>{{ t(provider ? 'ai.sharedProvider' : 'ai.sharedAgent') }}</strong>
          <ul style="margin: 0.4rem 0 0.4rem 1.1rem; padding: 0">
            <li>{{ t('ai.sharedProfile') }}</li>
            <li>{{ t('ai.sharedAllergens') }}</li>
            <li>{{ t('ai.sharedRecipes') }}</li>
            <li>{{ t('ai.sharedCatalog') }}</li>
          </ul>
          {{ t('ai.notShared') }}
        </div>
        <label class="field">
          <span class="label">{{ t('ai.recipesPerCycle') }}</span>
          <input
            v-model.number="form.recipesPerCycle"
            type="number"
            min="0"
            max="10"
            name="recipesPerCycle"
            :disabled="!isManager"
            :aria-invalid="!!fields['/recipesPerCycle']"
          >
          <span class="hint">{{ t('ai.recipesPerCycleHint') }}</span>
        </label>
        <label
          v-if="provider"
          class="field"
        >
          <span class="label">{{ t('ai.budget') }}</span>
          <input
            v-model="form.budgetEuros"
            inputmode="decimal"
            name="budget"
            maxlength="10"
            :disabled="!isManager"
            :aria-invalid="!!fields['/budgetCents']"
            data-testid="ai-budget"
          >
          <span
            v-if="fields['/budgetCents']"
            class="field-error"
          >{{ fields['/budgetCents'] }}</span>
          <span
            v-else
            class="hint"
          >{{ t('ai.budgetHint') }}</span>
        </label>
        <div
          v-if="isManager"
          class="actions"
        >
          <button
            type="submit"
            data-testid="ai-save"
          >
            {{ t('ai.save') }}
          </button>
        </div>
        <p
          v-else
          class="hint"
        >
          {{ t('ai.onlyManagers') }}
        </p>
      </form>
    </section>

    <section class="card">
      <div class="card-head">
        <h2>{{ t('ai.jobs') }}</h2>
      </div>
      <ul
        v-if="jobs.length"
        class="list"
        data-testid="ai-jobs"
      >
        <li
          v-for="j in jobs"
          :key="j.id"
          class="list-row"
        >
          <div class="list-main">
            <span class="list-title">
              {{ t(`ai.kind.${j.kind.replace('.', '_')}`) }}
              <span
                class="badge"
                :class="statusClass(j)"
              >{{ t(`ai.jobStatus.${j.status}`) }}</span>
              <span
                v-if="j.resolution"
                class="badge"
              >{{ t(`ai.resolution.${j.resolution}`) }}</span>
            </span>
            <span class="list-sub">
              {{ d(new Date(j.createdAt), 'short') }}
              <template v-if="j.producedBy"> · {{ j.producedBy }}</template>
              <template v-if="j.status === 'completed'"> · {{ summary(j) }}</template>
              <template v-else-if="j.error"> · {{ j.error }}</template>
            </span>
          </div>
          <div class="list-end stacked">
            <RouterLink
              v-if="linkOf(j)"
              :to="linkOf(j)!"
              class="button ghost"
            >
              {{ t('ai.show') }}
            </RouterLink>
            <template v-if="isSuggestion(j) && canResolve(j)">
              <button
                type="button"
                @click="resolve(j, 'apply')"
              >
                {{ t('ai.apply') }}
              </button>
              <button
                type="button"
                class="ghost"
                @click="resolve(j, 'dismiss')"
              >
                {{ t('ai.dismiss') }}
              </button>
            </template>
          </div>
        </li>
      </ul>
      <p
        v-else
        class="hint"
      >
        {{ t('ai.noJobs') }}
      </p>
    </section>
  </template>
</template>
