<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  api, call, ApiError,
  type Allergen, type Ingredient, type IngredientCategory, type NutritionData, type Nutrients, type Price, type PriceUnit,
} from '@/api/client'
import { confirmDialog } from '@/composables/dialog'
import { useErrorText } from '@/composables/errors'
import { formatAmount, formatCents } from '@/lib/amount'
import { fold, useCatalogStore } from '@/stores/catalog'
import { useSessionStore } from '@/stores/session'

const { t, d, locale } = useI18n()
const session = useSessionStore()
const catalog = useCatalogStore()
const errorText = useErrorText()

const CATEGORIES: IngredientCategory[] = ['produce', 'bakery', 'chilled', 'frozen', 'dry', 'canned', 'spices', 'other']
const ALLERGENS: Allergen[] = ['gluten', 'crustaceans', 'eggs', 'fish', 'peanuts', 'soybeans', 'milk', 'nuts', 'celery', 'mustard', 'sesame', 'sulphites', 'lupin', 'molluscs']
const DIETS = ['vegetarian', 'vegan', 'pescatarian', 'gluten_free', 'lactose_free'] as const
const PRICE_UNITS: PriceUnit[] = ['g', 'kg', 'ml', 'l', 'piece', 'can', 'pack', 'bunch']
const NUTRIENTS = ['kcal', 'protein', 'fat', 'carbs', 'sugar', 'fiber', 'salt'] as const

const q = ref('')
const category = ref<IngredientCategory | ''>('')
const error = ref('')
const message = ref('')
const prices = ref(new Map<string, Price>())
const nutrition = ref(new Map<string, NutritionData>())
const openId = ref('')
const history = ref<Price[]>([])

const list = computed(() => {
  const words = fold(q.value).split(/\s+/).filter(Boolean)
  return catalog.items
    .filter((i) => !category.value || i.category === category.value)
    .filter((i) => {
      if (!words.length) return true
      const names = [i.name.de ?? '', i.name.en ?? '', ...i.synonyms].map(fold)
      return words.every((w) => names.some((n) => n.includes(w)))
    })
    .sort((a, b) => Number(a.builtin) - Number(b.builtin) || catalog.name(a, locale.value).localeCompare(catalog.name(b, locale.value), locale.value))
})

async function load(): Promise<void> {
  const householdId = session.current?.id
  if (!householdId) return
  error.value = ''
  try {
    await catalog.load(householdId, true)
    const [p, n] = await Promise.all([
      call(api.GET('/households/{householdId}/prices', { params: { path: { householdId } } })),
      call(api.GET('/households/{householdId}/nutrition', { params: { path: { householdId } } })),
    ])
    prices.value = new Map(p.items.map((x) => [x.ingredientId, x]))
    nutrition.value = new Map(n.items.map((x) => [x.ingredientId, x]))
  } catch (e) {
    error.value = errorText(e)
  }
}
watch(() => session.current?.id, () => void load(), { immediate: true })

async function run(fn: () => Promise<void>, done = ''): Promise<void> {
  error.value = ''
  message.value = ''
  try {
    await fn()
    message.value = done
  } catch (e) {
    error.value = e instanceof ApiError && e.slug === 'in-use' ? t('catalog.inUse') : errorText(e)
  }
}

// ---- detail panel --------------------------------------------------------
const priceForm = reactive({ euros: '', amount: '1', unit: 'piece' as PriceUnit, store: '', observedOn: new Date().toISOString().slice(0, 10) })
const nutForm = reactive<{ values: Record<string, string>; source: string }>({ values: {}, source: '' })

async function toggle(i: Ingredient): Promise<void> {
  if (openId.value === i.id) {
    openId.value = ''
    return
  }
  openId.value = i.id
  priceForm.unit = i.dimension === 'mass' ? 'kg' : i.dimension === 'volume' ? 'l' : 'piece'
  priceForm.amount = '1'
  priceForm.euros = ''
  const n = nutrition.value.get(i.id)
  nutForm.values = Object.fromEntries(NUTRIENTS.map((k) => [k, n?.household && n.per100g[k] != null ? String(n.per100g[k]) : '']))
  nutForm.source = n?.household ? n.source : ''
  history.value = []
  try {
    history.value = (await call(api.GET('/households/{householdId}/ingredients/{ingredientId}/prices', {
      params: { path: { householdId: session.current!.id, ingredientId: i.id } },
    }))).items
  } catch {
    history.value = []
  }
}

const addPrice = (i: Ingredient) =>
  run(async () => {
    const cents = Math.round(Number(priceForm.euros.replace(',', '.')) * 100)
    await call(api.POST('/households/{householdId}/ingredients/{ingredientId}/prices', {
      params: { path: { householdId: session.current!.id, ingredientId: i.id } },
      body: { priceCents: Number.isFinite(cents) ? cents : -1, amount: priceForm.amount.replace(',', '.'), unit: priceForm.unit, store: priceForm.store || undefined, observedOn: priceForm.observedOn || undefined },
    }))
    await load()
    openId.value = ''
    await toggle(i)
  }, t('catalog.priceSaved'))

const removePrice = (i: Ingredient, p: Price) =>
  run(async () => {
    await call(api.DELETE('/households/{householdId}/prices/{priceId}', { params: { path: { householdId: session.current!.id, priceId: p.id } } }))
    await load()
    openId.value = ''
    await toggle(i)
  })

const saveNutrition = (i: Ingredient) =>
  run(async () => {
    const per100g: Nutrients = {}
    for (const k of NUTRIENTS) {
      const v = nutForm.values[k]?.trim()
      if (v) per100g[k] = Number(v.replace(',', '.'))
    }
    await call(api.PUT('/households/{householdId}/ingredients/{ingredientId}/nutrition', {
      params: { path: { householdId: session.current!.id, ingredientId: i.id } },
      body: { per100g, source: nutForm.source },
    }))
    await load()
  }, t('catalog.nutritionSaved'))

const removeNutrition = (i: Ingredient) =>
  run(async () => {
    await call(api.DELETE('/households/{householdId}/ingredients/{ingredientId}/nutrition', {
      params: { path: { householdId: session.current!.id, ingredientId: i.id } },
    }))
    await load()
  })

// ---- own ingredients -----------------------------------------------------
const editing = ref<{ id?: string; version?: number } | null>(null)
const form = reactive({
  nameDe: '', nameEn: '', synonyms: '', category: 'other' as IngredientCategory, dimension: 'mass' as Ingredient['dimension'],
  gramsPerPiece: '', density: '', allergens: [] as Allergen[], excludes: [] as string[], purchased: true,
})

function startEdit(i?: Ingredient): void {
  editing.value = i ? { id: i.id, version: i.version } : {}
  Object.assign(form, {
    nameDe: i?.name.de ?? '', nameEn: i?.name.en ?? '', synonyms: i?.synonyms.join(', ') ?? '', category: i?.category ?? 'other',
    dimension: i?.dimension ?? 'mass', gramsPerPiece: i?.gramsPerPiece ?? '', density: i?.densityGPerMl ?? '',
    allergens: [...(i?.allergens ?? [])], excludes: [...(i?.excludesDiets ?? [])], purchased: i?.purchased ?? true,
  })
}

const saveIngredient = () =>
  run(async () => {
    const householdId = session.current!.id
    const body = {
      name: { de: form.nameDe.trim() || undefined, en: form.nameEn.trim() || undefined },
      synonyms: form.synonyms.split(',').map((s) => s.trim()).filter(Boolean),
      category: form.category, dimension: form.dimension, allergens: form.allergens,
      excludesDiets: form.excludes as Ingredient['excludesDiets'], purchased: form.purchased,
    }
    const gpp = form.gramsPerPiece.trim().replace(',', '.')
    const dens = form.density.trim().replace(',', '.')
    if (editing.value?.id) {
      await call(api.PATCH('/households/{householdId}/ingredients/{ingredientId}', {
        params: { path: { householdId, ingredientId: editing.value.id }, header: { 'If-Match': `"v${editing.value.version}"` } },
        body: { ...body, gramsPerPiece: gpp, densityGPerMl: dens },
      }))
    } else {
      await call(api.POST('/households/{householdId}/ingredients', {
        params: { path: { householdId } },
        body: { ...body, gramsPerPiece: gpp || undefined, densityGPerMl: dens || undefined },
      }))
    }
    editing.value = null
    await load()
  })

const removeIngredient = (i: Ingredient) =>
  run(async () => {
    if (!(await confirmDialog(t('catalog.deleteConfirm', { name: catalog.name(i, locale.value) }), { confirmLabel: t('catalog.delete'), danger: true }))) return
    await call(api.DELETE('/households/{householdId}/ingredients/{ingredientId}', { params: { path: { householdId: session.current!.id, ingredientId: i.id } } }))
    await load()
  })

function priceText(p: Price): string {
  return `${formatCents(p.priceCents, locale.value)} / ${formatAmount(p.amount, locale.value, p.unit)} ${t(`units.${p.unit}`)}`
}

function toggleIn<T>(list: T[], v: T): void {
  const i = list.indexOf(v)
  if (i >= 0) list.splice(i, 1)
  else list.push(v)
}
</script>

<template>
  <header class="page-head with-actions">
    <div>
      <h1>{{ t('catalog.title') }}</h1>
      <p>{{ t('catalog.subtitle', { name: session.current?.name ?? '' }) }}</p>
    </div>
    <div class="actions">
      <button
        type="button"
        data-testid="new-ingredient"
        @click="startEdit()"
      >
        + {{ t('catalog.new') }}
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
    v-if="editing"
    class="card"
    data-testid="ingredient-form"
  >
    <form
      class="form-grid"
      @submit.prevent="saveIngredient"
    >
      <div class="code-grid">
        <div class="field">
          <label for="i-de">{{ t('catalog.nameDe') }}</label>
          <input
            id="i-de"
            v-model="form.nameDe"
            maxlength="80"
          >
        </div>
        <div class="field">
          <label for="i-en">{{ t('catalog.nameEn') }}</label>
          <input
            id="i-en"
            v-model="form.nameEn"
            maxlength="80"
          >
        </div>
        <div class="field">
          <label for="i-cat">{{ t('catalog.category') }}</label>
          <select
            id="i-cat"
            v-model="form.category"
          >
            <option
              v-for="c in CATEGORIES"
              :key="c"
              :value="c"
            >
              {{ t(`categories.${c}`) }}
            </option>
          </select>
        </div>
        <div class="field">
          <label for="i-dim">{{ t('catalog.dimension') }}</label>
          <select
            id="i-dim"
            v-model="form.dimension"
          >
            <option
              v-for="dm in ['mass', 'volume', 'count']"
              :key="dm"
              :value="dm"
            >
              {{ t(`dimensions.${dm}`) }}
            </option>
          </select>
        </div>
        <div class="field">
          <label for="i-gpp">{{ t('catalog.gramsPerPiece') }}</label>
          <input
            id="i-gpp"
            v-model="form.gramsPerPiece"
            inputmode="decimal"
          >
        </div>
        <div class="field">
          <label for="i-dens">{{ t('catalog.density') }}</label>
          <input
            id="i-dens"
            v-model="form.density"
            inputmode="decimal"
          >
        </div>
      </div>
      <div class="field">
        <label for="i-syn">{{ t('catalog.synonyms') }}</label>
        <input
          id="i-syn"
          v-model="form.synonyms"
          :placeholder="t('catalog.synonymsHint')"
        >
      </div>
      <fieldset class="plain field">
        <legend class="label">
          {{ t('catalog.allergens') }}
        </legend>
        <div class="chips">
          <label
            v-for="a in ALLERGENS"
            :key="a"
            class="chip"
          >
            <input
              type="checkbox"
              :checked="form.allergens.includes(a)"
              @change="toggleIn(form.allergens, a)"
            >
            <span>{{ t(`allergens.${a}`) }}</span>
          </label>
        </div>
      </fieldset>
      <fieldset class="plain field">
        <legend class="label">
          {{ t('catalog.excludes') }}
        </legend>
        <div class="chips">
          <label
            v-for="dt in DIETS"
            :key="dt"
            class="chip"
          >
            <input
              type="checkbox"
              :checked="form.excludes.includes(dt)"
              @change="toggleIn(form.excludes, dt)"
            >
            <span>{{ t(`diets.${dt}`) }}</span>
          </label>
        </div>
      </fieldset>
      <label class="check-row">
        <input
          v-model="form.purchased"
          type="checkbox"
        >
        <span>{{ t('catalog.purchased') }}</span>
      </label>
      <div class="actions">
        <button
          type="submit"
          :disabled="!form.nameDe.trim() && !form.nameEn.trim()"
        >
          {{ t('catalog.save') }}
        </button>
        <button
          type="button"
          class="secondary"
          @click="editing = null"
        >
          {{ t('catalog.cancel') }}
        </button>
      </div>
    </form>
  </section>

  <section class="card filters">
    <div class="field grow">
      <label
        for="catalog-search"
        class="visually-hidden"
      >{{ t('catalog.search') }}</label>
      <input
        id="catalog-search"
        v-model="q"
        type="search"
        :placeholder="t('catalog.search')"
        data-testid="catalog-search"
      >
    </div>
    <select
      v-model="category"
      class="compact"
      :aria-label="t('catalog.category')"
    >
      <option value="">
        {{ t('catalog.allCategories') }}
      </option>
      <option
        v-for="c in CATEGORIES"
        :key="c"
        :value="c"
      >
        {{ t(`categories.${c}`) }}
      </option>
    </select>
    <span class="hint">{{ t('catalog.count', { n: list.length }) }}</span>
  </section>

  <section class="card">
    <ul
      class="list"
      data-testid="ingredient-list"
    >
      <li
        v-for="i in list"
        :key="i.id"
        class="list-row column"
      >
        <button
          type="button"
          class="row-button"
          :aria-expanded="openId === i.id"
          @click="toggle(i)"
        >
          <span class="list-main">
            <span class="list-title">
              {{ catalog.name(i, locale) }}
              <span
                v-if="!i.builtin"
                class="badge"
              >{{ t('catalog.own') }}</span>
            </span>
            <span class="list-sub">{{ t(`categories.${i.category}`) }}</span>
          </span>
          <span class="list-end">
            <span
              v-if="prices.get(i.id)"
              class="price"
            >{{ priceText(prices.get(i.id)!) }}</span>
            <span
              v-else
              class="hint"
            >{{ t('catalog.noPrice') }}</span>
          </span>
        </button>

        <div
          v-if="openId === i.id"
          class="detail"
          data-testid="ingredient-detail"
        >
          <div class="chips">
            <span
              v-for="a in i.allergens"
              :key="a"
              class="badge warn"
            >{{ t(`allergens.${a}`) }}</span>
            <span
              v-for="x in i.excludesDiets"
              :key="x"
              class="badge"
            >✕ {{ t(`diets.${x}`) }}</span>
            <span
              v-if="i.gramsPerPiece"
              class="badge"
            >{{ formatAmount(i.gramsPerPiece, locale, 'g') }} g / {{ t('units.piece') }}</span>
            <span
              v-for="(p, k) in i.packages"
              :key="k"
              class="badge"
            >1 {{ t(`units.${p.unit}`) }} = {{ formatAmount(p.amount, locale, p.contentUnit) }} {{ t(`units.${p.contentUnit}`) }}</span>
          </div>

          <!-- Prices first, nutrition below: the nutrient fields spread over the full width. -->
          <div class="detail-stack">
            <div>
              <h3>{{ t('catalog.prices') }}</h3>
              <form
                class="price-form"
                data-testid="price-form"
                @submit.prevent="addPrice(i)"
              >
                <input
                  v-model="priceForm.euros"
                  inputmode="decimal"
                  class="small-input"
                  :aria-label="t('catalog.priceCents')"
                  placeholder="€"
                >
                <span>{{ t('catalog.priceFor') }}</span>
                <input
                  v-model="priceForm.amount"
                  inputmode="decimal"
                  class="small-input"
                  :aria-label="t('editor.amount')"
                >
                <select
                  v-model="priceForm.unit"
                  class="compact"
                  :aria-label="t('editor.unit')"
                >
                  <option
                    v-for="u in PRICE_UNITS"
                    :key="u"
                    :value="u"
                  >
                    {{ t(`units.${u}`) }}
                  </option>
                </select>
                <input
                  v-model="priceForm.store"
                  class="small-input wide"
                  maxlength="60"
                  :aria-label="t('catalog.store')"
                  :placeholder="t('catalog.store')"
                >
                <input
                  v-model="priceForm.observedOn"
                  type="date"
                  class="compact"
                  :aria-label="t('catalog.observedOn')"
                >
                <button
                  type="submit"
                  :disabled="!priceForm.euros"
                >
                  {{ t('catalog.addPrice') }}
                </button>
              </form>
              <ul
                v-if="history.length"
                class="list compact-list"
              >
                <li
                  v-for="p in history"
                  :key="p.id"
                  class="list-row"
                >
                  <span class="list-main">
                    <span>{{ priceText(p) }}</span>
                    <span class="list-sub">{{ d(new Date(p.observedOn), 'short') }}<template v-if="p.store"> · {{ p.store }}</template></span>
                  </span>
                  <button
                    type="button"
                    class="ghost icon danger"
                    :aria-label="t('catalog.removePrice')"
                    @click="removePrice(i, p)"
                  >
                    ×
                  </button>
                </li>
              </ul>
            </div>

            <div>
              <h3>{{ t('catalog.nutrition') }}</h3>
              <p
                v-if="nutrition.get(i.id)"
                class="hint"
              >
                {{ nutrition.get(i.id)!.household ? t('catalog.ownNutrition') : t('catalog.instanceNutrition', { source: nutrition.get(i.id)!.source }) }}
              </p>
              <p
                v-else
                class="hint"
              >
                {{ t('catalog.noNutrition') }}
              </p>
              <form
                class="nutrient-grid"
                data-testid="nutrition-form"
                @submit.prevent="saveNutrition(i)"
              >
                <label
                  v-for="k in NUTRIENTS"
                  :key="k"
                >
                  <span>{{ t(`recipes.nutrients.${k}`) }} ({{ k === 'kcal' ? 'kcal' : 'g' }})</span>
                  <input
                    v-model="nutForm.values[k]"
                    inputmode="decimal"
                    :placeholder="nutrition.get(i.id)?.per100g[k] != null ? String(nutrition.get(i.id)!.per100g[k]) : ''"
                  >
                </label>
                <label>
                  <span>{{ t('catalog.nutritionSource') }}</span>
                  <input
                    v-model="nutForm.source"
                    maxlength="80"
                    :placeholder="t('catalog.nutritionSourcePlaceholder')"
                  >
                </label>
                <div class="actions">
                  <button
                    type="submit"
                    :disabled="!nutForm.source.trim()"
                  >
                    {{ t('catalog.editNutrition') }}
                  </button>
                  <button
                    v-if="nutrition.get(i.id)?.household"
                    type="button"
                    class="ghost danger"
                    @click="removeNutrition(i)"
                  >
                    {{ t('catalog.removeNutrition') }}
                  </button>
                </div>
              </form>
            </div>
          </div>

          <div
            v-if="!i.builtin"
            class="actions"
          >
            <button
              type="button"
              class="secondary"
              @click="startEdit(i)"
            >
              {{ t('catalog.edit') }}
            </button>
            <button
              type="button"
              class="ghost danger"
              @click="removeIngredient(i)"
            >
              {{ t('catalog.delete') }}
            </button>
          </div>
          <p
            v-else
            class="hint"
          >
            {{ t('catalog.readOnly') }}
          </p>
        </div>
      </li>
    </ul>
  </section>
</template>
