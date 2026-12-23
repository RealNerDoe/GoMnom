<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { api, call, ApiError, type AIJob, type ApplianceSetting, type Recipe, type RatingSummary, type RecipeEstimate, type RecipeVersionInfo } from '@/api/client'
import { contextNumber, openSuggestions, resolveSuggestion } from '@/composables/aiSuggestions'
import { confirmDialog } from '@/composables/dialog'
import { useErrorText } from '@/composables/errors'
import { loadVoteBlockers, type BlockedRecipe } from '@/composables/voteBlockers'
import { formatAmount, formatMinor } from '@/lib/amount'
import { useCatalogStore } from '@/stores/catalog'
import { useSessionStore } from '@/stores/session'
import RecipeShareSection from '@/components/RecipeShareSection.vue'

const { t, d, locale } = useI18n()
const route = useRoute()
const router = useRouter()
const session = useSessionStore()
// Deleting recipes is for owners and admins (ADR 0011).
const canDelete = computed(() => session.current?.role === 'owner' || session.current?.role === 'admin')
const errorText = useErrorText()

const recipe = ref<Recipe | null>(null)
const estimate = ref<RecipeEstimate | null>(null)
const summary = ref<RatingSummary | null>(null)
const versions = ref<RecipeVersionInfo[]>([])
const showVersions = ref(false)
const servings = ref(0)
const error = ref('')
const notFound = ref(false)
const blockedBy = ref<BlockedRecipe | null>(null)

const id = computed(() => String(route.params.id))
const versionParam = computed(() => (route.query.version ? Number(route.query.version) : 0))
const importWarnings = computed(() => {
  const w = route.query.warnings
  return (Array.isArray(w) ? w : w ? [w] : []).filter((x): x is string => typeof x === 'string')
})
const issues = computed(() => new Map((recipe.value?.derived.issues ?? []).map((i) => [i.field, i.code])))
const groups = computed(() => {
  const out: { name: string; lines: { line: Recipe['content']['ingredients'][number]; index: number }[] }[] = []
  recipe.value?.content.ingredients.forEach((line, index) => {
    const name = line.group ?? ''
    let g = out.find((x) => x.name === name)
    if (!g) out.push((g = { name, lines: [] }))
    g.lines.push({ line, index })
  })
  return out
})
const diets = computed(() => Object.entries(recipe.value?.derived.diets ?? {}) as [string, 'yes' | 'no' | 'unknown'][])

async function load(): Promise<void> {
  const householdId = session.current?.id
  if (!householdId) return
  error.value = ''
  notFound.value = false
  const query = servings.value ? { servings: servings.value } : {}
  try {
    recipe.value = versionParam.value
      ? await call(api.GET('/households/{householdId}/recipes/{recipeId}/versions/{version}', {
        params: { path: { householdId, recipeId: id.value, version: versionParam.value }, query },
      }))
      : await call(api.GET('/households/{householdId}/recipes/{recipeId}', { params: { path: { householdId, recipeId: id.value }, query } }))
    if (!servings.value) servings.value = recipe.value.content.servings
    if (!versionParam.value) {
      summary.value = await call(api.GET('/households/{householdId}/recipes/{recipeId}/rating-summary', {
        params: { path: { householdId, recipeId: id.value } },
      })).catch(() => null)
      estimate.value = await call(api.GET('/households/{householdId}/recipes/{recipeId}/estimate', {
        params: { path: { householdId, recipeId: id.value }, query },
      })).catch(() => null)
      await loadMapping(householdId)
      blockedBy.value = await loadVoteBlockers(householdId).then((b) => b.byRecipe.get(id.value) ?? null).catch(() => null)
    } else {
      blockedBy.value = null
      estimate.value = null
      mapping.value = null
    }
  } catch (e) {
    recipe.value = null
    if ((e as { status?: number }).status === 404) notFound.value = true
    else error.value = errorText(e)
  }
}

// An AI suggestion that maps free-text lines of the current version.
const catalog = useCatalogStore()
const mapping = ref<AIJob | null>(null)
const mappingMessage = ref('')

async function loadMapping(householdId: string): Promise<void> {
  mapping.value = null
  const r = recipe.value
  if (!r || !r.content.ingredients.some((l) => !l.ingredientId)) return
  try {
    const open = await openSuggestions(householdId, 'ingredient.suggest_mapping', r.id)
    mapping.value = open.find((j) => contextNumber(j, 'version') === r.currentVersion) ?? null
    if (mapping.value) await catalog.load(householdId)
  } catch {
    // suggestions are optional
  }
}

const mappedLines = computed(() => {
  const list = (mapping.value?.result?.mappings ?? []) as { index: number; ingredientId: string }[]
  return list.map((m) => {
    const ing = catalog.byId.get(m.ingredientId)
    return { index: m.index, line: recipe.value?.content.ingredients[m.index]?.name ?? '', to: ing ? catalog.name(ing, locale.value) : m.ingredientId }
  })
})

async function resolveMapping(action: 'apply' | 'dismiss'): Promise<void> {
  const householdId = session.current?.id
  if (!householdId || !mapping.value) return
  error.value = ''
  try {
    await resolveSuggestion(householdId, mapping.value.id, action)
    mappingMessage.value = t(action === 'apply' ? 'ai.applied' : 'ai.dismissed')
  } catch (e) {
    error.value = e instanceof ApiError && e.status === 412 ? t('ai.stale') : errorText(e)
  }
  await load()
}

watch([id, versionParam, () => session.current?.id], () => {
  servings.value = 0
  showVersions.value = false
  void load()
}, { immediate: true })

// By hand up to 50 servings, like a recipe's own size; plans and cooking
// mode compute larger batches themselves.
const MAX_SERVINGS = 50

function scale(delta: number): void {
  servings.value = Math.min(MAX_SERVINGS, Math.max(1, servings.value + delta))
  void load()
}

async function toggleFavorite(): Promise<void> {
  const r = recipe.value
  if (!r) return
  const params = { params: { path: { householdId: session.current!.id, recipeId: r.id } } }
  try {
    if (r.favorite) await call(api.DELETE('/households/{householdId}/recipes/{recipeId}/favorite', params))
    else await call(api.PUT('/households/{householdId}/recipes/{recipeId}/favorite', params))
    r.favorite = !r.favorite
  } catch (e) {
    error.value = errorText(e)
  }
}

async function setRecurrence(ev: Event): Promise<void> {
  const r = recipe.value
  if (!r) return
  const n = Number((ev.target as HTMLSelectElement).value)
  const params = { params: { path: { householdId: session.current!.id, recipeId: r.id } } }
  try {
    if (n) await call(api.PUT('/households/{householdId}/recipes/{recipeId}/recurrence', { ...params, body: { everyWeeks: n } }))
    else await call(api.DELETE('/households/{householdId}/recipes/{recipeId}/recurrence', params))
    r.everyWeeks = n || undefined
  } catch (e) {
    error.value = errorText(e)
  }
}

async function letIntoVotes(): Promise<void> {
  const r = recipe.value
  if (!r) return
  try {
    await call(api.DELETE('/households/{householdId}/recipes/{recipeId}/vote-exclusion', {
      params: { path: { householdId: session.current!.id, recipeId: r.id } },
    }))
    r.inVotes = true
  } catch (e) {
    error.value = errorText(e)
  }
}

async function loadVersions(): Promise<void> {
  showVersions.value = !showVersions.value
  if (!showVersions.value) return
  try {
    versions.value = (await call(api.GET('/households/{householdId}/recipes/{recipeId}/versions', {
      params: { path: { householdId: session.current!.id, recipeId: id.value } },
    }))).items
  } catch (e) {
    error.value = errorText(e)
  }
}

async function remove(): Promise<void> {
  const r = recipe.value
  if (!r || !(await confirmDialog(t('recipes.deleteConfirm', { title: r.content.title }), { confirmLabel: t('recipes.delete'), danger: true }))) return
  try {
    await call(api.DELETE('/households/{householdId}/recipes/{recipeId}', { params: { path: { householdId: session.current!.id, recipeId: r.id } } }))
    await router.push({ name: 'recipes' })
  } catch (e) {
    error.value = errorText(e)
  }
}

function lineLabel(index: number): string {
  return recipe.value?.content.ingredients[index]?.name ?? ''
}

const NUTRIENT_ROWS = ['kcal', 'protein', 'fat', 'carbs'] as const

const money = (minor: number) => formatMinor(minor, estimate.value?.currency ?? 'EUR', locale.value)

/** "(3 of 4)" behind a nutrient value that not every line has. */
function nutrientCoverage(k: string): string {
  const n = estimate.value?.nutrition
  if (!n || !n.lines) return ''
  const c = n.covered[k] ?? 0
  return c < n.lines ? ` (${t('recipes.coverage', { n: c, of: n.lines })})` : ''
}

/** "current 3,20 € · outdated 1,10 € · reference 0,80 €", only when not all prices are current. */
const costSplit = computed(() => {
  const c = estimate.value?.cost
  if (!c || (!c.byKind.outdated && !c.byKind.reference)) return ''
  return (['current', 'outdated', 'reference'] as const)
    .filter((k) => c.byKind[k])
    .map((k) => `${t(`prices.kind.${k}`)} ${money(c.byKind[k])}`)
    .join(' · ')
})

/** Names the lines without data; long lists are summarized. */
function missingNames(list: { field: string }[]): string {
  const names = list.map((m) => lineLabel(Number(m.field.split('/').pop())))
  return names.length <= 4 ? names.join(', ') : t('recipes.missingCount', { n: names.length, total: recipe.value?.content.ingredients.length ?? 0 })
}

function deviceText(s: ApplianceSetting): string {
  const parts: string[] = [t(`devices.${s.kind}`)]
  if (s.model) parts.push(s.model.toUpperCase())
  if (s.mode) parts.push(t(`modes.${s.mode}`))
  if (s.temperatureC) parts.push(`${s.temperatureC} °C`)
  if (s.speed) parts.push(`${t('editor.speed')} ${s.speed}`)
  if (s.reverse) parts.push(t('editor.reverse'))
  if (s.watts) parts.push(`${s.watts} W`)
  if (s.seconds) parts.push(s.seconds < 60 ? `${s.seconds} s` : `${Math.round(s.seconds / 60)} min`)
  return parts.join(' · ')
}

function amountText(amount: string | undefined, unit: string): string {
  if (unit === 'to_taste') return ''
  return `${formatAmount(amount, locale.value, unit)} ${t(`units.${unit}`)}`
}
</script>

<template>
  <p v-if="notFound">
    {{ t('notFound.title') }} · <RouterLink to="/recipes">
      {{ t('recipes.title') }}
    </RouterLink>
  </p>
  <p
    v-if="error"
    class="alert error"
    role="alert"
  >
    {{ error }}
  </p>

  <article
    v-if="recipe"
    class="recipe"
    data-testid="recipe-detail"
  >
    <p
      v-if="route.query.imported"
      class="alert success"
      role="status"
    >
      {{ t('recipes.import.done') }}
      <span v-if="importWarnings.length"><br>{{ t('recipes.import.warnings') }}: {{ importWarnings.join('; ') }}</span>
    </p>
    <p
      v-if="versionParam"
      class="alert info"
    >
      {{ t('recipes.olderVersion', { n: recipe.version, current: recipe.currentVersion }) }}
      <RouterLink :to="{ name: 'recipe', params: { id: recipe.id } }">
        {{ t('recipes.showCurrent') }}
      </RouterLink>
    </p>

    <div
      v-if="blockedBy"
      class="alert vote-blockers"
      :class="blockedBy.kind === 'incomplete' ? 'error' : 'info'"
      data-testid="recipe-blocked"
    >
      <p>{{ t(`recipes.blocked.${blockedBy.kind}`) }}</p>
      <ul>
        <li
          v-for="b in blockedBy.reasons.filter((r) => blockedBy!.kind === 'incomplete' || r !== 'unmapped')"
          :key="b"
        >
          {{ t(`recipes.blocked.reasons.${b}`) }}
        </li>
      </ul>
    </div>

    <header class="page-head with-actions">
      <div>
        <h1>{{ recipe.content.title }}</h1>
        <p>{{ t('recipes.time', { active: recipe.content.activeMinutes, total: recipe.content.totalMinutes }) }}</p>
        <p
          v-if="recipe.sharedBy"
          class="hint"
          data-testid="shared-by"
        >
          {{ t('share.sharedBy', { name: recipe.sharedBy }) }}
        </p>
        <p
          v-if="!recipe.inVotes"
          class="hint"
          data-testid="not-in-votes"
        >
          <span class="badge accent">{{ t('recipes.notInVotes') }}</span>
          {{ t('recipes.notInVotesHint') }}
        </p>
      </div>
      <div
        v-if="!versionParam"
        class="actions"
      >
        <button
          type="button"
          class="secondary"
          :aria-pressed="recipe.favorite"
          data-testid="favorite"
          @click="toggleFavorite"
        >
          {{ recipe.favorite ? '★ ' + t('recipes.removeFavorite') : '☆ ' + t('recipes.addFavorite') }}
        </button>
        <RouterLink
          class="button"
          :to="{ name: 'recipe-edit', params: { id: recipe.id } }"
          data-testid="edit-recipe"
        >
          {{ t('recipes.edit') }}
        </RouterLink>
      </div>
    </header>

    <p
      v-if="mappingMessage"
      class="alert success"
      role="status"
    >
      {{ mappingMessage }}
    </p>
    <section
      v-if="mapping && mappedLines.length"
      class="card"
      data-testid="mapping-suggestion"
    >
      <div class="card-head">
        <h2>{{ t('ai.mappingTitle') }}</h2>
        <p>{{ t('ai.mappingHint') }}</p>
      </div>
      <ul class="plain-list">
        <li
          v-for="m in mappedLines"
          :key="m.index"
        >
          {{ t('ai.mappingLine', { line: m.line, to: m.to }) }}
        </li>
      </ul>
      <div
        class="actions"
        style="margin-top: 0.75rem"
      >
        <button
          type="button"
          data-testid="apply-mapping"
          @click="resolveMapping('apply')"
        >
          {{ t('ai.apply') }}
        </button>
        <button
          type="button"
          class="ghost"
          @click="resolveMapping('dismiss')"
        >
          {{ t('ai.dismiss') }}
        </button>
      </div>
    </section>

    <p
      v-if="recipe.content.description"
      class="lead"
    >
      {{ recipe.content.description }}
    </p>
    <div class="chips">
      <span
        v-for="tg in recipe.content.tags ?? []"
        :key="tg"
        class="badge"
      >#{{ tg }}</span>
      <span
        v-if="recipe.content.batchSuitable"
        class="badge"
      >{{ t('recipes.batch') }}</span>
      <span
        v-if="recipe.content.shelfLifeDays"
        class="badge"
      >{{ t('recipes.shelfLife', recipe.content.shelfLifeDays) }}</span>
    </div>

    <div class="recipe-layout">
      <section class="card">
        <div class="card-head row">
          <h2>{{ t('recipes.ingredients') }}</h2>
          <div
            class="stepper"
            role="group"
            :aria-label="t('recipes.servingsLabel')"
          >
            <button
              type="button"
              class="ghost"
              :aria-label="'−1'"
              :disabled="servings <= 1"
              @click="scale(-1)"
            >
              −
            </button>
            <span data-testid="servings">{{ t('recipes.servings', { n: servings }) }}</span>
            <button
              type="button"
              class="ghost"
              :aria-label="'+1'"
              :disabled="servings >= MAX_SERVINGS"
              @click="scale(1)"
            >
              +
            </button>
          </div>
        </div>
        <p
          v-if="recipe.scaledFrom && recipe.scaledFrom !== recipe.content.servings"
          class="hint"
        >
          {{ t('recipes.scaled', { n: recipe.content.servings, orig: recipe.scaledFrom }) }}
        </p>
        <template
          v-for="g in groups"
          :key="g.name"
        >
          <h3
            v-if="g.name"
            class="group-title"
          >
            {{ g.name }}
          </h3>
          <ul
            class="ingredients"
            data-testid="ingredients"
          >
            <li
              v-for="{ line, index } in g.lines"
              :key="index"
            >
              <span class="amount">{{ amountText(line.amount, line.unit) }}</span>
              <span>
                <!-- The comma sticks to the name, so a wrapped note never starts with it. -->
                {{ line.name }}<span
                  v-if="line.note"
                  class="hint sep"
                >, </span><small
                  v-if="line.note"
                  class="hint note"
                >{{ line.note }}</small>
                <small
                  v-if="line.unit === 'to_taste'"
                  class="hint"
                >{{ t('units.to_taste') }}</small>
                <small
                  v-if="line.optional"
                  class="hint"
                >({{ t('recipes.optional') }})</small>
                <span
                  v-if="issues.get(`/ingredients/${index}`) === 'unmapped'"
                  class="badge warn"
                >{{ t('recipes.unmappedLine') }}</span>
                <span
                  v-else-if="issues.get(`/ingredients/${index}`) === 'unit_not_convertible'"
                  class="badge warn"
                >{{ t('recipes.notConvertible') }}</span>
                <RouterLink
                  v-if="issues.get(`/ingredients/${index}`) === 'unmapped' && !versionParam"
                  class="add-to-catalog"
                  :to="{ name: 'recipe-edit', params: { id: recipe.id }, query: { line: String(index) } }"
                >{{ t('quickIngredient.open') }}</RouterLink>
                <span
                  v-else-if="issues.get(`/ingredients/${index}`) === 'retired'"
                  class="badge warn"
                >{{ t('recipes.retired') }}</span>
              </span>
            </li>
          </ul>
        </template>
      </section>

      <section class="card">
        <div class="card-head">
          <h2>{{ t('recipes.allergens') }} &amp; {{ t('recipes.diets') }}</h2>
        </div>
        <p class="chips">
          <span
            v-for="a in recipe.derived.allergens"
            :key="a"
            class="badge warn"
          >{{ t(`allergens.${a}`) }}</span>
          <span
            v-if="!recipe.derived.allergens.length"
            class="hint"
          >{{ t('recipes.noAllergens') }}</span>
        </p>
        <dl class="facts">
          <template
            v-for="[diet, value] in diets"
            :key="diet"
          >
            <dt>{{ t(`diets.${diet}`) }}</dt>
            <dd :class="`suit-${value}`">
              {{ t(`suitability.${value}`) }}
            </dd>
          </template>
        </dl>
        <p
          v-if="recipe.content.devices?.length"
          class="hint"
        >
          {{ t('recipes.devices') }}: {{ recipe.content.devices.map((x) => t(`devices.${x}`)).join(', ') }}
        </p>
      </section>
    </div>

    <!-- Steps, ratings and estimate in full width, one below the other. -->
    <div class="recipe-stack">
      <section class="card">
        <div class="card-head">
          <h2>{{ t('recipes.steps') }}</h2>
        </div>
        <ol class="steps">
          <li
            v-for="(s, i) in recipe.content.steps"
            :key="i"
          >
            <p>{{ s.text }}</p>
            <span
              v-if="s.device"
              class="badge device"
            >{{ deviceText(s.device) }}</span>
          </li>
        </ol>
      </section>

      <section
        v-if="summary && summary.count"
        class="card"
        data-testid="rating-summary"
      >
        <div class="card-head">
          <h2>{{ t('ratings.summaryTitle') }}</h2>
          <p>{{ t('ratings.summaryHint') }}</p>
        </div>
        <p
          v-if="summary.tooFew"
          class="hint"
          data-testid="rating-summary-too-few"
        >
          {{ t('ratings.tooFew', { n: summary.count }, summary.count) }}
        </p>
        <dl
          v-else
          class="facts"
        >
          <dt>{{ t('ratings.taste') }}</dt>
          <dd>{{ summary.avgTaste ? `${summary.avgTaste.toLocaleString(locale)} / 5` : t('recipes.unknown') }} ({{ t('ratings.count', { n: summary.count }, summary.count) }})</dd>
          <dt>{{ t('ratings.repeatLabel') }}</dt>
          <dd>{{ ['yes', 'maybe', 'no'].filter((k) => summary!.repeat[k]).map((k) => `${t(`ratings.repeat.${k}`)} ${summary!.repeat[k]}`).join(' · ') || '–' }}</dd>
          <dt>{{ t('ratings.effortLabel') }}</dt>
          <dd>{{ ['easy', 'normal', 'too_much'].filter((k) => summary!.effort[k]).map((k) => `${t(`ratings.effort.${k}`)} ${summary!.effort[k]}`).join(' · ') || '–' }}</dd>
        </dl>
      </section>

      <section
        v-if="estimate"
        class="card"
        data-testid="estimate"
      >
        <div class="card-head">
          <h2>{{ t('recipes.estimate') }}</h2>
          <p>{{ t('recipes.estimateHint') }}</p>
        </div>
        <dl class="facts">
          <dt>{{ t('recipes.costPerServing') }}</dt>
          <dd data-testid="cost-per-serving">
            {{ estimate.cost.perServingMinor != null ? money(estimate.cost.perServingMinor) : t('recipes.unknown') }}
          </dd>
          <dt>{{ t('recipes.costTotal') }}</dt>
          <dd>{{ estimate.cost.totalMinor != null ? money(estimate.cost.totalMinor) : t('recipes.unknown') }}</dd>
          <template v-if="estimate.cost.lines">
            <dt>{{ t('recipes.pricesKnown') }}</dt>
            <dd data-testid="cost-coverage">
              {{ t('recipes.coverage', { n: estimate.cost.priced, of: estimate.cost.lines }) }}
            </dd>
          </template>
          <template
            v-for="k in NUTRIENT_ROWS"
            :key="k"
          >
            <dt>{{ t(`recipes.nutrients.${k}`) }}</dt>
            <dd>{{ estimate.nutrition.perServing[k] != null ? `${estimate.nutrition.perServing[k]} ${k === 'kcal' ? 'kcal' : 'g'}${nutrientCoverage(k)}` : t('recipes.unknown') }}</dd>
          </template>
        </dl>
        <p
          v-if="estimate.cost.missing.length"
          class="hint"
        >
          {{ t('recipes.costMissing', { lines: missingNames(estimate.cost.missing) }) }}
          <template v-if="estimate.cost.knownMinor">
            · {{ t('recipes.costPartial', { amount: money(estimate.cost.knownMinor) }) }}
          </template>
        </p>
        <p
          v-if="costSplit"
          class="hint"
          data-testid="cost-split"
        >
          {{ t('recipes.costSplit', { split: costSplit }) }}
        </p>
        <p
          v-if="estimate.nutrition.missing.length"
          class="hint"
        >
          {{ t('recipes.nutritionMissing', { lines: missingNames(estimate.nutrition.missing) }) }}
        </p>
        <p
          v-if="estimate.cost.oldestPrice"
          class="hint"
        >
          {{ t('recipes.priceAsOf', { date: d(new Date(estimate.cost.oldestPrice), 'short') }) }}
        </p>
      </section>
    </div>

    <section
      v-if="!versionParam"
      class="card"
    >
      <div class="card-head row">
        <h2>{{ t('recipes.recurrence') }}</h2>
        <select
          class="compact"
          :value="recipe.everyWeeks ?? 0"
          :aria-label="t('recipes.recurrence')"
          data-testid="recurrence"
          @change="setRecurrence"
        >
          <option :value="0">
            {{ t('recipes.recurrenceNone') }}
          </option>
          <option
            v-for="n in [1, 2, 3, 4, 6, 8, 12]"
            :key="n"
            :value="n"
            :disabled="!recipe.inVotes && n !== recipe.everyWeeks"
          >
            {{ t('recipes.recurrenceEvery', { n }, n) }}
          </option>
        </select>
      </div>
      <p class="hint">
        {{ t('recipes.recurrenceHint') }}
      </p>
      <template v-if="!recipe.inVotes">
        <p
          class="hint"
          data-testid="recurrence-resting"
        >
          {{ t(recipe.everyWeeks ? 'recipes.recurrenceResting' : 'recipes.recurrenceNeedsVotes') }}
        </p>
        <div class="actions">
          <button
            type="button"
            class="secondary"
            data-testid="let-into-votes"
            @click="letIntoVotes"
          >
            {{ t('recipes.letIntoVotes') }}
          </button>
        </div>
      </template>
    </section>

    <section class="card">
      <div class="card-head row">
        <h2>{{ t('recipes.versions') }}</h2>
        <button
          type="button"
          class="ghost"
          data-testid="show-versions"
          @click="loadVersions"
        >
          {{ t('recipes.version', { n: recipe.currentVersion }) }} ▾
        </button>
      </div>
      <ul
        v-if="showVersions"
        class="list"
        data-testid="versions"
      >
        <li
          v-for="v in versions"
          :key="v.version"
          class="list-row"
        >
          <div class="list-main">
            <RouterLink
              class="list-title"
              :to="v.version === recipe.currentVersion ? { name: 'recipe', params: { id: recipe.id } } : { name: 'recipe', params: { id: recipe.id }, query: { version: v.version } }"
            >
              {{ t('recipes.version', { n: v.version }) }}
              <small v-if="v.version === recipe.currentVersion">({{ t('recipes.currentVersion') }})</small>
            </RouterLink>
            <span class="list-sub">{{ d(new Date(v.createdAt), 'short') }}<template v-if="v.note"> · {{ v.note }}</template></span>
          </div>
        </li>
      </ul>
      <p
        v-if="recipe.content.source?.url || recipe.content.source?.name"
        class="hint"
      >
        {{ t('recipes.source') }}:
        <a
          v-if="recipe.content.source?.url"
          :href="recipe.content.source.url"
          rel="noopener noreferrer nofollow"
          target="_blank"
        >{{ recipe.content.source.name || recipe.content.source.url }}</a>
        <span v-else>{{ recipe.content.source?.name }}</span>
        <template v-if="recipe.content.source?.license">
          ({{ recipe.content.source.license }})
        </template>
      </p>
      <div
        v-if="!versionParam && canDelete"
        class="actions"
      >
        <button
          type="button"
          class="ghost danger"
          data-testid="delete-recipe"
          @click="remove"
        >
          {{ t('recipes.delete') }}
        </button>
      </div>
    </section>
    <!-- Sharing follows the export right (ADR 0015): owners and admins. -->
    <RecipeShareSection
      v-if="!versionParam && canDelete && session.current"
      :household-id="session.current.id"
      :recipe-id="recipe.id"
      :has-source="!!(recipe.content.source?.url || recipe.content.source?.name)"
    />
  </article>
</template>
