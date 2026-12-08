<!-- SPDX-License-Identifier: MPL-2.0 -->
<!-- Saving a copy of a recipe another household shared (ADR 0015). -->
<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { ApiError, api, call, type RecipeSharePreview } from '@/api/client'
import { confirmDialog } from '@/composables/dialog'
import { useErrorText } from '@/composables/errors'
import { formatAmount } from '@/lib/amount'
import { useSessionStore } from '@/stores/session'

const { t, d, locale } = useI18n()
const route = useRoute()
const router = useRouter()
const session = useSessionStore()
const errorText = useErrorText()

// The token travels in the URL fragment, so it never reaches server logs.
// It is kept for this tab while the person signs in.
const STORAGE_KEY = 'gomnom.shareToken'
function readToken(): string {
  const fromHash = location.hash.replace(/^#/, '')
  try {
    if (fromHash) sessionStorage.setItem(STORAGE_KEY, fromHash)
    return fromHash || sessionStorage.getItem(STORAGE_KEY) || ''
  } catch {
    return fromHash
  }
}
function forgetToken(): void {
  try {
    sessionStorage.removeItem(STORAGE_KEY)
  } catch {
    // nothing stored
  }
  history.replaceState(null, '', location.pathname)
}

let token = ''
const state = ref<'loading' | 'signin' | 'invalid' | 'ready' | 'declined'>('loading')
const preview = ref<RecipeSharePreview | null>(null)
const target = ref('')
const error = ref('')
const busy = ref(false)

const usable = computed(() => (preview.value?.targets ?? []).filter((x) => !x.own && !x.existingCopyId))

/** Loads the link in the address bar; a new fragment loads a new link. */
async function load(): Promise<void> {
  token = readToken()
  preview.value = null
  error.value = ''
  state.value = 'loading'
  if (!token) {
    state.value = 'invalid'
    return
  }
  if (!(await session.ensure())) {
    state.value = 'signin'
    return
  }
  try {
    preview.value = await call(api.POST('/recipe-shares/preview', { body: { token } }))
    const current = usable.value.find((x) => x.householdId === session.current?.id)
    target.value = (current ?? usable.value[0])?.householdId ?? ''
    state.value = 'ready'
  } catch (e) {
    if (e instanceof ApiError && e.status === 429) error.value = t('login.rateLimited', { seconds: e.retryAfter ?? 60 })
    state.value = 'invalid'
  }
}
onMounted(load)
// Opening another link in the same tab only changes the fragment.
watch(() => route.hash, (hash) => {
  if (hash) void load()
})

async function save(): Promise<void> {
  busy.value = true
  error.value = ''
  try {
    const res = await call(api.POST('/recipe-shares/accept', { body: { token, householdId: target.value } }))
    forgetToken()
    session.selectHousehold(res.householdId)
    await router.replace({ name: 'recipe', params: { id: res.recipeId } })
  } catch (e) {
    error.value = e instanceof ApiError && e.slug === 'already-copied' ? t('share.alreadyCopied') : errorText(e)
  } finally {
    busy.value = false
  }
}

async function decline(): Promise<void> {
  if (!(await confirmDialog(t('share.declineConfirm'), { confirmLabel: t('share.decline'), danger: true }))) return
  busy.value = true
  error.value = ''
  try {
    await call(api.POST('/recipe-shares/decline', { body: { token } }))
    forgetToken()
    preview.value = null
    state.value = 'declined'
  } catch (e) {
    error.value = errorText(e)
  } finally {
    busy.value = false
  }
}

async function openCopy(householdId: string, recipeId: string): Promise<void> {
  forgetToken()
  session.selectHousehold(householdId)
  await router.replace({ name: 'recipe', params: { id: recipeId } })
}

function amountText(amount: string | undefined, unit: string): string {
  if (unit === 'to_taste') return t('units.to_taste')
  return `${formatAmount(amount, locale.value, unit)} ${t(`units.${unit}`)}`
}
</script>

<template>
  <section
    class="card narrow"
    data-testid="share-page"
  >
    <div class="card-head">
      <h1>{{ preview ? preview.content.title : t('share.title') }}</h1>
      <p v-if="preview">
        {{ t('share.sharedBy', { name: preview.sharedBy }) }}
      </p>
    </div>

    <p
      v-if="state === 'loading'"
      class="hint"
      aria-live="polite"
    >
      {{ t('share.loading') }}
    </p>

    <template v-else-if="state === 'signin'">
      <p>{{ t('share.signIn') }}</p>
      <RouterLink
        class="button"
        :to="{ name: 'login', query: { next: '/share' } }"
        data-testid="share-sign-in"
      >
        {{ t('login.submit') }}
      </RouterLink>
    </template>

    <p
      v-else-if="state === 'declined'"
      class="alert success"
      role="status"
      data-testid="share-declined"
    >
      {{ t('share.declined') }}
    </p>

    <template v-else-if="state === 'invalid'">
      <p
        class="alert error"
        role="alert"
      >
        {{ error || t('share.invalid') }}
      </p>
    </template>

    <template v-else-if="preview">
      <p
        v-if="preview.content.description"
        class="lead"
      >
        {{ preview.content.description }}
      </p>
      <p class="hint">
        {{ t('recipes.time', { active: preview.content.activeMinutes, total: preview.content.totalMinutes }) }} ·
        {{ t('share.servings', preview.content.servings) }}
      </p>

      <h2 class="label">
        {{ t('share.ingredients') }}
      </h2>
      <ul class="plain-list">
        <li
          v-for="(line, i) in preview.content.ingredients"
          :key="i"
        >
          {{ amountText(line.amount, line.unit) }} {{ line.name }}<template v-if="line.note">
            , {{ line.note }}
          </template>
        </li>
      </ul>
      <h2 class="label">
        {{ t('share.steps') }}
      </h2>
      <ol class="steps">
        <li
          v-for="(step, i) in preview.content.steps"
          :key="i"
        >
          {{ step.text }}
        </li>
      </ol>
      <p
        v-if="preview.content.source?.url || preview.content.source?.name"
        class="hint"
      >
        {{ t('recipes.source') }}: {{ preview.content.source.name || preview.content.source.url }}
      </p>

      <form
        class="form-grid"
        style="margin-top: 1.25rem"
        novalidate
        @submit.prevent="save"
      >
        <fieldset class="plain field">
          <legend class="label">
            {{ t('share.saveIn') }}
          </legend>
          <div class="stack">
            <label
              v-for="x in preview.targets"
              :key="x.householdId"
              class="check-row"
            >
              <input
                v-model="target"
                type="radio"
                name="target"
                :value="x.householdId"
                :disabled="x.own || !!x.existingCopyId"
              >
              <span>
                {{ x.name }}
                <small
                  v-if="x.own"
                  class="hint"
                > · {{ t('share.own') }}</small>
                <small
                  v-else-if="x.existingCopyId"
                  class="hint"
                > · {{ t('share.hasCopy') }}
                  <button
                    type="button"
                    class="linklike"
                    @click="openCopy(x.householdId, x.existingCopyId)"
                  >{{ t('share.openCopy') }}</button>
                </small>
              </span>
            </label>
          </div>
        </fieldset>
        <p class="hint">
          {{ t('share.copyHint', { time: d(new Date(preview.expiresAt), 'short') }) }}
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
            data-testid="save-shared"
            :disabled="busy || !target"
          >
            {{ t('share.save') }}
          </button>
          <button
            type="button"
            class="ghost"
            data-testid="decline-shared"
            :disabled="busy"
            @click="decline"
          >
            {{ t('share.decline') }}
          </button>
        </div>
      </form>
    </template>
  </section>
</template>
