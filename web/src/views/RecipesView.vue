<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { api, call, ApiError, type RecipeSummary } from '@/api/client'
import { useErrorText } from '@/composables/errors'
import { loadVoteBlockers, VOTE_BLOCKERS, type BlockedRecipe, type VoteBlockers } from '@/composables/voteBlockers'
import { useSessionStore } from '@/stores/session'

const { t } = useI18n()
const session = useSessionStore()
const router = useRouter()
const errorText = useErrorText()

const items = ref<RecipeSummary[]>([])
const next = ref<string | null>(null)
const loading = ref(false)
const error = ref('')
const message = ref('')
const q = ref('')
const favorites = ref(false)
const batch = ref(false)
const maxTime = ref(0)
const tag = ref('')
/** '' all recipes, 'in' only those in votes, 'out' only those to look up. */
const votes = ref<'' | 'in' | 'out'>('')
const tags = ref<{ tag: string; count: number }[]>([])
const blockers = ref<VoteBlockers | null>(null)
// Recipes a rule excludes from votes are hidden unless asked for.
const showExcluded = ref(false)

const importOpen = ref(false)
const importUrl = ref('')
const importBusy = ref(false)
const importError = ref('')

const sortedTags = computed(() => [...tags.value].sort((a, b) => b.count - a.count || a.tag.localeCompare(b.tag)))
const isManager = computed(() => session.current?.role === 'owner' || session.current?.role === 'admin')
const excluded = computed(() => [...(blockers.value?.byRecipe.values() ?? [])].filter((b) => b.kind === 'excluded'))
/** The rules behind the excluded recipes, in a fixed order. */
const excludedReasons = computed(() => VOTE_BLOCKERS.filter((r) => r !== 'unmapped' && excluded.value.some((b) => b.reasons.includes(r))))

function blocked(r: RecipeSummary): BlockedRecipe | undefined {
  return blockers.value?.byRecipe.get(r.id)
}

function shortReasons(b: BlockedRecipe): string {
  return b.reasons.filter((x) => x !== 'unmapped').map((x) => t(`recipes.blocked.short.${x}`)).join(', ')
}

const filtered = computed(() => q.value.trim() !== '' || favorites.value || batch.value || maxTime.value > 0 || tag.value !== '' || votes.value !== '' ||
  (excluded.value.length > 0 && !showExcluded.value))

async function load(append = false): Promise<void> {
  const householdId = session.current?.id
  if (!householdId) return
  loading.value = true
  error.value = ''
  try {
    const res = await call(api.GET('/households/{householdId}/recipes', {
      params: {
        path: { householdId },
        query: {
          q: q.value.trim() || undefined,
          favorites: favorites.value || undefined,
          batch: batch.value || undefined,
          maxTotalMinutes: maxTime.value || undefined,
          hideExcluded: !showExcluded.value || undefined,
          inVotes: votes.value ? votes.value === 'in' : undefined,
          tag: tag.value ? [tag.value] : undefined,
          cursor: append ? (next.value ?? undefined) : undefined,
          limit: 30,
        },
      },
    }))
    items.value = append ? [...items.value, ...res.items] : res.items
    next.value = res.nextCursor ?? null
  } catch (e) {
    error.value = errorText(e)
  } finally {
    loading.value = false
  }
}

async function loadBlockers(): Promise<void> {
  const householdId = session.current?.id
  if (!householdId) return
  try {
    blockers.value = await loadVoteBlockers(householdId)
  } catch {
    blockers.value = null
  }
}

async function loadTags(): Promise<void> {
  const householdId = session.current?.id
  if (!householdId) return
  try {
    tags.value = (await call(api.GET('/households/{householdId}/recipes/tags', { params: { path: { householdId } } }))).items
  } catch {
    tags.value = []
  }
}

let timer: ReturnType<typeof setTimeout> | undefined
watch(q, () => {
  clearTimeout(timer)
  timer = setTimeout(() => void load(), 250)
})
watch([favorites, batch, maxTime, tag, votes, showExcluded], () => void load())
watch(
  () => session.current?.id,
  () => {
    tag.value = ''
    void load()
    void loadTags()
    void loadBlockers()
  },
  { immediate: true },
)

async function addStarters(): Promise<void> {
  error.value = ''
  try {
    const res = await call(api.POST('/households/{householdId}/recipes/starter', { params: { path: { householdId: session.current!.id } } }))
    message.value = t('recipes.startersAdded', res)
    await Promise.all([load(), loadTags(), loadBlockers()])
  } catch (e) {
    error.value = errorText(e)
  }
}

async function importFromUrl(): Promise<void> {
  importBusy.value = true
  importError.value = ''
  try {
    const res = await call(api.POST('/households/{householdId}/recipes/import-url', {
      params: { path: { householdId: session.current!.id } },
      body: { url: importUrl.value.trim() },
    }))
    importOpen.value = false
    importUrl.value = ''
    await router.push({ name: 'recipe', params: { id: res.recipe.id }, query: res.warnings.length ? { imported: '1', warnings: res.warnings } : { imported: '1' } })
  } catch (e) {
    if (e instanceof ApiError && e.status === 429) {
      // Per-household limit (GOMNOM_URL_IMPORT_BURST / _INTERVAL).
      importError.value = t('recipes.import.rateLimited', { seconds: Math.max(1, Math.ceil(e.retryAfter ?? 10)) })
    } else {
      importError.value = e instanceof ApiError && e.status === 409 ? (e.problem?.detail ?? errorText(e)) : errorText(e)
    }
  } finally {
    importBusy.value = false
  }
}
</script>

<template>
  <header class="page-head with-actions">
    <div>
      <h1>{{ t('recipes.title') }}</h1>
      <p>{{ t('recipes.subtitle', { name: session.current?.name ?? '' }) }}</p>
    </div>
    <div class="actions">
      <RouterLink
        class="button"
        to="/recipes/new"
        data-testid="new-recipe"
      >
        {{ t('recipes.new') }}
      </RouterLink>
      <button
        type="button"
        class="secondary"
        data-testid="import-url"
        @click="importOpen = !importOpen"
      >
        {{ t('recipes.importUrl') }}
      </button>
    </div>
  </header>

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

  <section
    v-if="importOpen"
    class="card"
    data-testid="import-form"
  >
    <div class="card-head">
      <h2>{{ t('recipes.import.title') }}</h2>
      <p>{{ t('recipes.import.hint') }}</p>
    </div>
    <form
      class="inline-form"
      @submit.prevent="importFromUrl"
    >
      <label
        class="visually-hidden"
        for="import-url"
      >{{ t('recipes.import.url') }}</label>
      <input
        id="import-url"
        v-model="importUrl"
        type="url"
        inputmode="url"
        placeholder="https://"
        required
      >
      <button
        type="submit"
        :disabled="importBusy || !importUrl.trim()"
      >
        {{ importBusy ? t('recipes.import.busy') : t('recipes.import.submit') }}
      </button>
    </form>
    <p
      v-if="importError"
      class="alert error"
      role="alert"
      style="margin-top: 0.75rem"
    >
      {{ importError }}
    </p>
  </section>

  <div
    v-if="excluded.length"
    class="excluded-hint"
    data-testid="excluded-hint"
  >
    <span>
      {{ t('recipes.blocked.excludedHint', { n: excluded.length, reasons: excludedReasons.map((r) => t(`recipes.blocked.short.${r}`)).join(', ') }, excluded.length) }}
      <template v-if="excludedReasons.includes('appliance')">
        <br>
        <RouterLink
          class="appliance-hint"
          to="/household"
        >{{ t('recipes.blocked.applianceHint') }}</RouterLink>
      </template>
    </span>
    <label class="chip">
      <input
        v-model="showExcluded"
        type="checkbox"
        data-testid="show-excluded"
      >
      <span>{{ t('recipes.blocked.showExcluded') }}</span>
    </label>
  </div>

  <section class="card filters">
    <div class="field grow">
      <label
        for="recipe-search"
        class="visually-hidden"
      >{{ t('recipes.search') }}</label>
      <input
        id="recipe-search"
        v-model="q"
        type="search"
        :placeholder="t('recipes.searchPlaceholder')"
        data-testid="recipe-search"
      >
    </div>
    <div class="chips">
      <label class="chip">
        <input
          v-model="favorites"
          type="checkbox"
        >
        <span>★ {{ t('recipes.favoritesOnly') }}</span>
      </label>
      <label class="chip">
        <input
          v-model="batch"
          type="checkbox"
        >
        <span>{{ t('recipes.batchOnly') }}</span>
      </label>
      <select
        v-model.number="maxTime"
        :aria-label="t('recipes.maxTime')"
        class="compact"
      >
        <option :value="0">
          {{ t('recipes.anyTime') }}
        </option>
        <option
          v-for="m in [20, 30, 45, 60]"
          :key="m"
          :value="m"
        >
          ≤ {{ t('recipes.minutes', { n: m }) }}
        </option>
      </select>
      <select
        v-if="tags.length"
        v-model="tag"
        class="compact"
        :aria-label="t('recipes.tag')"
        data-testid="tag-filter"
      >
        <option value="">
          {{ t('recipes.allTags') }}
        </option>
        <option
          v-for="tg in sortedTags"
          :key="tg.tag"
          :value="tg.tag"
        >
          #{{ tg.tag }} ({{ tg.count }})
        </option>
      </select>
      <select
        v-model="votes"
        class="compact"
        :aria-label="t('recipes.votesFilter')"
        data-testid="votes-filter"
      >
        <option value="">
          {{ t('recipes.votesAll') }}
        </option>
        <option value="in">
          {{ t('recipes.votesIn') }}
        </option>
        <option value="out">
          {{ t('recipes.votesOut') }}
        </option>
      </select>
    </div>
  </section>

  <section
    v-if="!loading && !items.length && !filtered"
    class="card empty"
  >
    <h2>{{ t('recipes.empty') }}</h2>
    <p>{{ t('recipes.emptyHint') }}</p>
    <button
      v-if="isManager"
      type="button"
      data-testid="add-starters"
      @click="addStarters"
    >
      {{ t('recipes.addStarters') }}
    </button>
  </section>
  <p
    v-else-if="!loading && !items.length"
    class="hint"
  >
    {{ t('recipes.noResults') }}
  </p>

  <ul
    v-if="items.length"
    class="recipe-grid"
    data-testid="recipe-list"
  >
    <li
      v-for="r in items"
      :key="r.id"
    >
      <RouterLink
        class="recipe-card"
        :class="blocked(r)?.kind"
        :to="{ name: 'recipe', params: { id: r.id } }"
      >
        <span class="recipe-card-title">
          <span
            v-if="r.favorite"
            class="star"
            :title="t('recipes.favorite')"
          >★</span>
          {{ r.title }}
        </span>
        <span class="list-sub">
          {{ t('recipes.servings', { n: r.servings }) }} · {{ t('recipes.minutes', { n: r.totalMinutes }) }}
        </span>
        <span class="chips">
          <span
            v-for="tg in r.tags.slice(0, 4)"
            :key="tg"
            class="badge"
          >#{{ tg }}</span>
          <span
            v-if="!r.inVotes"
            class="badge accent"
            data-testid="not-in-votes"
          >{{ t('recipes.notInVotes') }}</span>
          <span
            v-if="r.unmappedCount"
            class="badge warn"
          >{{ t('recipes.unmapped', r.unmappedCount) }}</span>
        </span>
        <span
          v-if="blocked(r)"
          class="blocked-note"
          data-testid="blocked-note"
        >
          {{ blocked(r)!.kind === 'excluded' ? t('recipes.blocked.excludedNote', { reasons: shortReasons(blocked(r)!) }) : t('recipes.blocked.incompleteNote') }}
        </span>
      </RouterLink>
    </li>
  </ul>
  <div
    v-if="next"
    class="actions center"
  >
    <button
      type="button"
      class="secondary"
      :disabled="loading"
      @click="load(true)"
    >
      {{ t('recipes.more') }}
    </button>
  </div>
</template>
