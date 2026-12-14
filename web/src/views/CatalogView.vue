<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import {
  api, call, ApiError,
  type Allergen, type Ingredient, type IngredientCategory, type IngredientData, type NutritionData, type Nutrients, type Price, type PriceUnit,
  type ReferencePrice,
} from '@/api/client'
import { confirmDialog } from '@/composables/dialog'
import { useErrorText } from '@/composables/errors'
import { editableMinor, formatAmount, formatMinor, parseMinor } from '@/lib/amount'
import { fold, useCatalogStore } from '@/stores/catalog'
import { useHouseholdStore } from '@/stores/household'
import { useSessionStore } from '@/stores/session'

const { t, d, locale } = useI18n()
const session = useSessionStore()
const catalog = useCatalogStore()
const household = useHouseholdStore()
const errorText = useErrorText()
const route = useRoute()

const CATEGORIES: IngredientCategory[] = ['produce', 'bakery', 'chilled', 'frozen', 'dry', 'canned', 'spices', 'other']
const ALLERGENS: Allergen[] = ['gluten', 'crustaceans', 'eggs', 'fish', 'peanuts', 'soybeans', 'milk', 'nuts', 'celery', 'mustard', 'sesame', 'sulphites', 'lupin', 'molluscs']
/** Up to this many synonyms are shown in one line; more fold away. */
const SYNONYMS_INLINE = 4
const DIETS = ['vegetarian', 'vegan', 'pescatarian', 'gluten_free', 'lactose_free'] as const
const PRICE_UNITS: PriceUnit[] = ['g', 'kg', 'ml', 'l', 'piece', 'can', 'pack', 'bunch']
const NUTRIENTS = ['kcal', 'protein', 'fat', 'saturatedFat', 'carbs', 'sugar', 'fiber', 'salt'] as const
const BASES = ['official', 'manufacturer', 'estimated'] as const
const REFERENCE_BASES = ['researched', 'estimated'] as const

const q = ref('')
const category = ref<IngredientCategory | ''>('')
const error = ref('')
const message = ref('')
const prices = ref(new Map<string, Price>())
const nutrition = ref(new Map<string, NutritionData>())
const openId = ref('')
const history = ref<Price[]>([])
const data = ref<IngredientData | null>(null)
/** Prices are entered and shown in the household's currency. */
const currency = computed(() => household.household?.profile.currency || 'EUR')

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
    if (household.household?.id !== householdId) await household.load(householdId)
    const [p, n] = await Promise.all([
      call(api.GET('/households/{householdId}/prices', { params: { path: { householdId } } })),
      call(api.GET('/households/{householdId}/nutrition', { params: { path: { householdId } } })),
    ])
    prices.value = new Map(p.items.map((x) => [x.ingredientId, x]))
    nutrition.value = new Map(n.items.map((x) => [x.ingredientId, x]))
    // From the overview: /ingredients?open=<id> opens that ingredient.
    const target = typeof route.query.open === 'string' ? catalog.byId.get(route.query.open) : undefined
    if (target && openId.value !== target.id) {
      q.value = catalog.name(target, locale.value)
      await toggle(target)
    }
  } catch (e) {
    error.value = errorText(e)
  }
}
watch(() => session.current?.id, () => void load(), { immediate: true })

/** Field errors of the ingredient form, by JSON pointer (/densityGPerMl). */
const fieldErrors = ref<Record<string, string>>({})

async function run(fn: () => Promise<void>, done = ''): Promise<void> {
  error.value = ''
  message.value = ''
  fieldErrors.value = {}
  try {
    await fn()
    message.value = done
  } catch (e) {
    error.value = e instanceof ApiError && e.slug === 'in-use' ? t('catalog.inUse') : errorText(e)
    if (e instanceof ApiError) fieldErrors.value = e.fields
  }
}

/** Own wording for the number fields; other fields show the server's message. */
const FIELD_MESSAGES: Record<string, string> = { '/gramsPerPiece': 'catalog.gramsPerPieceInvalid', '/densityGPerMl': 'catalog.densityInvalid' }

/** The error of a form field, also for nested pointers (/name/de). */
function fieldError(field: string): string | undefined {
  const msg = Object.entries(fieldErrors.value).find(([k]) => k === field || k.startsWith(field + '/'))?.[1]
  return msg && FIELD_MESSAGES[field] ? t(FIELD_MESSAGES[field]) : msg
}

// ---- detail panel --------------------------------------------------------
const priceForm = reactive({ price: '', amount: '1', unit: 'piece' as PriceUnit, store: '', observedOn: new Date().toISOString().slice(0, 10) })
const refForm = reactive({
  price: '', amount: '1', unit: 'piece' as PriceUnit, basis: 'researched' as ReferencePrice['basis'], source: '', region: '',
})
const nutForm = reactive<{ values: Record<string, string>; basis: NutritionData['basis']; source: string; sourceRef: string; asOf: string }>({
  values: {}, basis: 'manufacturer', source: '', sourceRef: '', asOf: '',
})
/** Official and manufacturer values need a checkable reference (ADR 0018). */
const nutNeedsRef = computed(() => nutForm.basis !== 'estimated')

function defaultUnit(i: Ingredient): PriceUnit {
  return i.dimension === 'mass' ? 'kg' : i.dimension === 'volume' ? 'l' : 'piece'
}

/** Loads nutrition, observations and the reference price of the open ingredient. */
async function loadData(i: Ingredient): Promise<void> {
  try {
    data.value = await call(api.GET('/households/{householdId}/ingredients/{ingredientId}/data', {
      params: { path: { householdId: session.current!.id, ingredientId: i.id } },
    }))
  } catch {
    data.value = null
  }
  history.value = data.value?.history ?? []
  const r = data.value?.reference
  Object.assign(refForm, r
    ? { price: editableMinor(r.priceMinor, r.currency), amount: r.amount, unit: r.unit, basis: r.basis, source: r.source, region: r.region }
    : { price: '', amount: '1', unit: defaultUnit(i), basis: 'researched', source: '', region: '' })
}

async function toggle(i: Ingredient): Promise<void> {
  if (openId.value === i.id) {
    openId.value = ''
    return
  }
  openId.value = i.id
  priceForm.unit = defaultUnit(i)
  priceForm.amount = '1'
  priceForm.price = ''
  fillNutrition(i)
  history.value = []
  data.value = null
  await loadData(i)
}

/** The form edits the household's own values only; instance values show as placeholders. */
function fillNutrition(i: Ingredient): void {
  const n = nutrition.value.get(i.id)
  const own = n?.household ? n : undefined
  nutForm.values = Object.fromEntries(NUTRIENTS.map((k) => [k, own && own.per100g[k] != null ? String(own.per100g[k]) : '']))
  Object.assign(nutForm, { basis: own?.basis ?? 'manufacturer', source: own?.source ?? '', sourceRef: own?.sourceRef ?? '', asOf: own?.asOf ?? '' })
}

/** Reloads the list and the open panel after a change. */
async function refresh(i: Ingredient): Promise<void> {
  await load()
  await loadData(i)
}

const addPrice = (i: Ingredient) =>
  run(async () => {
    const minor = parseMinor(priceForm.price, currency.value)
    await call(api.POST('/households/{householdId}/ingredients/{ingredientId}/prices', {
      params: { path: { householdId: session.current!.id, ingredientId: i.id } },
      body: { priceMinor: Number.isFinite(minor) ? minor : -1, amount: priceForm.amount.replace(',', '.'), unit: priceForm.unit, store: priceForm.store || undefined, observedOn: priceForm.observedOn || undefined },
    }))
    priceForm.price = ''
    await refresh(i)
  }, t('catalog.priceSaved'))

const saveReference = (i: Ingredient) =>
  run(async () => {
    const minor = parseMinor(refForm.price, currency.value)
    await call(api.PUT('/households/{householdId}/ingredients/{ingredientId}/reference-price', {
      params: { path: { householdId: session.current!.id, ingredientId: i.id } },
      body: {
        priceMinor: Number.isFinite(minor) ? minor : -1, amount: refForm.amount.replace(',', '.'), unit: refForm.unit,
        basis: refForm.basis, source: refForm.source.trim(), region: refForm.region.trim() || undefined,
      },
    }))
    await refresh(i)
  }, t('catalog.referenceSaved'))

const removeReference = (i: Ingredient) =>
  run(async () => {
    await call(api.DELETE('/households/{householdId}/ingredients/{ingredientId}/reference-price', {
      params: { path: { householdId: session.current!.id, ingredientId: i.id } },
    }))
    await refresh(i)
  })

const removePrice = (i: Ingredient, p: Price) =>
  run(async () => {
    await call(api.DELETE('/households/{householdId}/prices/{priceId}', { params: { path: { householdId: session.current!.id, priceId: p.id } } }))
    await refresh(i)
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
      body: {
        per100g, basis: nutForm.basis, source: nutForm.source.trim(),
        sourceRef: nutForm.sourceRef.trim() || undefined, asOf: nutForm.asOf.trim() || undefined,
      },
    }))
    await refresh(i)
  }, t('catalog.nutritionSaved'))

const removeNutrition = (i: Ingredient) =>
  run(async () => {
    await call(api.DELETE('/households/{householdId}/ingredients/{ingredientId}/nutrition', {
      params: { path: { householdId: session.current!.id, ingredientId: i.id } },
    }))
    await refresh(i)
    fillNutrition(i)
  })

// ---- own ingredients -----------------------------------------------------
const editing = ref<{ id?: string; version?: number } | null>(null)
type PackageRow = { unit: Ingredient['packages'][number]['unit']; amount: string; contentUnit: Ingredient['packages'][number]['contentUnit'] }
const PACKAGE_UNITS = ['pack', 'can', 'bunch'] as const
const CONTENT_UNITS = ['g', 'ml', 'piece'] as const
/** At most this many sizes per ingredient (catalog rule). */
const MAX_PACKAGES = 4
const form = reactive({
  nameDe: '', nameEn: '', synonyms: '', category: 'other' as IngredientCategory, dimension: 'mass' as Ingredient['dimension'],
  gramsPerPiece: '', density: '', allergens: [] as Allergen[], excludes: [] as string[], purchased: true,
  packages: [] as PackageRow[],
})

/** A new size starts in the unit the ingredient is measured in. */
function addPackage(): void {
  const contentUnit = form.dimension === 'volume' ? 'ml' : form.dimension === 'count' ? 'piece' : 'g'
  form.packages.push({ unit: 'pack', amount: '', contentUnit })
}

/** The error of one size row, in own words for the amount. */
function packageError(k: number): string | undefined {
  const entry = Object.entries(fieldErrors.value).find(([f]) => f === `/packages/${k}` || f.startsWith(`/packages/${k}/`))
  if (!entry) return undefined
  return entry[0].endsWith('/amount') ? t('catalog.packageAmountInvalid') : entry[0] === `/packages/${k}` ? t('catalog.packageDuplicate') : entry[1]
}

function startEdit(i?: Ingredient): void {
  editing.value = i ? { id: i.id, version: i.version } : {}
  Object.assign(form, {
    nameDe: i?.name.de ?? '', nameEn: i?.name.en ?? '', synonyms: i?.synonyms.join(', ') ?? '', category: i?.category ?? 'other',
    dimension: i?.dimension ?? 'mass', gramsPerPiece: i?.gramsPerPiece ?? '', density: i?.densityGPerMl ?? '',
    allergens: [...(i?.allergens ?? [])], excludes: [...(i?.excludesDiets ?? [])], purchased: i?.purchased ?? true,
    packages: (i?.packages ?? []).map((p) => ({ ...p })),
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
      // Rows left empty are dropped; the first size is the default for "1 pack".
      packages: form.packages
        .filter((p) => p.amount.trim() !== '')
        .map((p) => ({ unit: p.unit, amount: p.amount.trim().replace(',', '.'), contentUnit: p.contentUnit })),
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

function priceText(p: Pick<Price, 'priceMinor' | 'currency' | 'amount' | 'unit'>): string {
  return `${formatMinor(p.priceMinor, p.currency, locale.value)} / ${formatAmount(p.amount, locale.value, p.unit)} ${t(`units.${p.unit}`)}`
}

/** "via Claude" for AI apps and service accounts; bundled data and the operator import have their own labels. */
function viaText(enteredVia: string): string {
  if (!enteredVia) return ''
  if (enteredVia === 'bundled') return t('catalog.viaBundled')
  return enteredVia === 'operator' ? t('catalog.viaOperator') : t('catalog.via', { name: enteredVia })
}

/** Basis, source, reference, date and author of nutrition values in one line. */
function nutritionMeta(n: NutritionData): string {
  return [
    n.household ? t('catalog.ownNutrition') : t('catalog.instanceNutrition'),
    t(`catalog.basis.${n.basis}`),
    n.source,
    n.sourceRef,
    n.asOf,
    viaText(n.enteredVia),
  ].filter(Boolean).join(' · ')
}

/** Source, region, date and author of the reference price. */
function referenceMeta(r: ReferencePrice): string {
  return [t(`catalog.refBasis.${r.basis}`), r.source, r.region, d(new Date(r.asOf), 'short'), viaText(r.enteredVia)].filter(Boolean).join(' · ')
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
      <div class="form-grid two">
        <div class="field">
          <label for="i-de">{{ t('catalog.nameDe') }}</label>
          <input
            id="i-de"
            v-model="form.nameDe"
            maxlength="80"
            :aria-invalid="!!fieldError('/name')"
          >
        </div>
        <div class="field">
          <label for="i-en">{{ t('catalog.nameEn') }}</label>
          <input
            id="i-en"
            v-model="form.nameEn"
            maxlength="80"
            :aria-invalid="!!fieldError('/name')"
          >
        </div>
        <small
          v-if="fieldError('/name')"
          class="field-error full"
        >{{ fieldError('/name') }}</small>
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
            :aria-invalid="!!fieldError('/gramsPerPiece')"
            aria-describedby="i-gpp-hint"
          >
          <small
            id="i-gpp-hint"
            class="hint"
          >{{ t('catalog.gramsPerPieceHint') }}</small>
          <small
            v-if="fieldError('/gramsPerPiece')"
            class="field-error"
          >{{ fieldError('/gramsPerPiece') }}</small>
        </div>
        <div class="field">
          <label for="i-dens">{{ t('catalog.density') }}</label>
          <input
            id="i-dens"
            v-model="form.density"
            inputmode="decimal"
            :aria-invalid="!!fieldError('/densityGPerMl')"
            aria-describedby="i-dens-hint"
          >
          <small
            id="i-dens-hint"
            class="hint"
          >{{ t('catalog.densityHint') }}</small>
          <small
            v-if="fieldError('/densityGPerMl')"
            class="field-error"
          >{{ fieldError('/densityGPerMl') }}</small>
        </div>
      </div>
      <fieldset
        class="plain field"
        data-testid="package-sizes"
      >
        <legend class="label">
          {{ t('catalog.packages') }}
        </legend>
        <small class="hint">{{ t('catalog.packagesHint') }}</small>
        <ul
          v-if="form.packages.length"
          class="package-rows"
        >
          <li
            v-for="(p, k) in form.packages"
            :key="k"
          >
            <div class="package-row">
              <span aria-hidden="true">1</span>
              <select
                v-model="p.unit"
                :aria-label="t('catalog.packageUnit', { n: k + 1 })"
              >
                <option
                  v-for="u in PACKAGE_UNITS"
                  :key="u"
                  :value="u"
                >
                  {{ t(`units.${u}`) }}
                </option>
              </select>
              <span aria-hidden="true">=</span>
              <input
                v-model="p.amount"
                inputmode="decimal"
                :aria-label="t('catalog.packageAmount', { n: k + 1 })"
                :aria-invalid="!!packageError(k)"
              >
              <select
                v-model="p.contentUnit"
                :aria-label="t('catalog.packageContent', { n: k + 1 })"
              >
                <option
                  v-for="u in CONTENT_UNITS"
                  :key="u"
                  :value="u"
                >
                  {{ t(`units.${u}`) }}
                </option>
              </select>
              <button
                type="button"
                class="ghost danger"
                @click="form.packages.splice(k, 1)"
              >
                {{ t('catalog.packageRemove') }}
              </button>
            </div>
            <small
              v-if="packageError(k)"
              class="field-error"
            >{{ packageError(k) }}</small>
          </li>
        </ul>
        <div>
          <button
            v-if="form.packages.length < MAX_PACKAGES"
            type="button"
            class="secondary"
            data-testid="add-package"
            @click="addPackage"
          >
            {{ t('catalog.packageAdd') }}
          </button>
        </div>
      </fieldset>
      <div class="field">
        <label for="i-syn">{{ t('catalog.synonyms') }}</label>
        <input
          id="i-syn"
          v-model="form.synonyms"
          :placeholder="t('catalog.synonymsHint')"
          :aria-invalid="!!fieldError('/synonyms')"
        >
        <small
          v-if="fieldError('/synonyms')"
          class="field-error"
        >{{ fieldError('/synonyms') }}</small>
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

          <!-- Other names recipes may use for this ingredient; long lists fold away. -->
          <div
            v-if="i.synonyms.length"
            class="synonyms"
            data-testid="synonyms"
          >
            <p
              v-if="i.synonyms.length <= SYNONYMS_INLINE"
              class="hint"
            >
              <strong>{{ t('catalog.synonyms') }}:</strong> {{ i.synonyms.join(', ') }}
            </p>
            <details v-else>
              <summary class="hint">
                <strong>{{ t('catalog.synonyms') }}</strong> ({{ i.synonyms.length }})
              </summary>
              <ul class="synonym-list">
                <li
                  v-for="syn in i.synonyms"
                  :key="syn"
                  class="badge"
                >
                  {{ syn }}
                </li>
              </ul>
            </details>
          </div>

          <!-- Prices first, nutrition below: the nutrient fields spread over the full width. -->
          <div class="detail-stack">
            <div>
              <h3>{{ t('catalog.prices') }}</h3>
              <p
                v-if="data"
                class="hint"
                data-testid="price-status"
              >
                {{ t(`catalog.priceStatus.${data.priceStatus}`) }}
              </p>
              <h4>{{ t('catalog.observations') }}</h4>
              <form
                class="price-form"
                data-testid="price-form"
                @submit.prevent="addPrice(i)"
              >
                <input
                  v-model="priceForm.price"
                  inputmode="decimal"
                  class="small-input"
                  :aria-label="t('catalog.price', { currency })"
                  :placeholder="currency"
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
                  :disabled="!priceForm.price"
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
                    <span class="list-sub">{{ [d(new Date(p.observedOn), 'short'), p.store, p.source, viaText(p.enteredVia)].filter(Boolean).join(' · ') }}</span>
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

              <h4>{{ t('catalog.reference') }}</h4>
              <p class="hint">
                <template v-if="data?.reference">
                  <strong>{{ priceText(data.reference) }}</strong> · {{ referenceMeta(data.reference) }}
                </template>
                <template v-else>
                  {{ t('catalog.noReference') }}
                </template>
              </p>
              <form
                class="price-form"
                data-testid="reference-form"
                @submit.prevent="saveReference(i)"
              >
                <input
                  v-model="refForm.price"
                  inputmode="decimal"
                  class="small-input"
                  :aria-label="t('catalog.referencePrice', { currency })"
                  :placeholder="currency"
                >
                <span>{{ t('catalog.priceFor') }}</span>
                <input
                  v-model="refForm.amount"
                  inputmode="decimal"
                  class="small-input"
                  :aria-label="t('editor.amount')"
                >
                <select
                  v-model="refForm.unit"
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
                <select
                  v-model="refForm.basis"
                  class="compact"
                  :aria-label="t('catalog.basisLabel')"
                >
                  <option
                    v-for="b in REFERENCE_BASES"
                    :key="b"
                    :value="b"
                  >
                    {{ t(`catalog.refBasis.${b}`) }}
                  </option>
                </select>
                <input
                  v-model="refForm.source"
                  class="small-input wide"
                  maxlength="80"
                  :aria-label="t('catalog.referenceSource')"
                  :placeholder="t('catalog.referenceSource')"
                >
                <input
                  v-model="refForm.region"
                  class="small-input wide"
                  maxlength="60"
                  :aria-label="t('catalog.region')"
                  :placeholder="t('catalog.region')"
                >
                <button
                  type="submit"
                  :disabled="!refForm.price || !refForm.source.trim()"
                >
                  {{ t('catalog.saveReference') }}
                </button>
                <button
                  v-if="data?.reference"
                  type="button"
                  class="ghost danger"
                  @click="removeReference(i)"
                >
                  {{ t('catalog.removeReference') }}
                </button>
              </form>
            </div>

            <div>
              <h3>{{ t('catalog.nutrition') }}</h3>
              <p
                v-if="nutrition.get(i.id)"
                class="hint"
                data-testid="nutrition-meta"
              >
                {{ nutritionMeta(nutrition.get(i.id)!) }}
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
                  <span>{{ t('catalog.basisLabel') }}</span>
                  <select
                    v-model="nutForm.basis"
                    name="basis"
                  >
                    <option
                      v-for="b in BASES"
                      :key="b"
                      :value="b"
                    >
                      {{ t(`catalog.basis.${b}`) }}
                    </option>
                  </select>
                </label>
                <label>
                  <span>{{ t('catalog.nutritionSource') }}</span>
                  <input
                    v-model="nutForm.source"
                    maxlength="80"
                    :placeholder="t('catalog.nutritionSourcePlaceholder')"
                  >
                </label>
                <label>
                  <span>{{ nutNeedsRef ? t('catalog.sourceRefRequired') : t('catalog.sourceRef') }}</span>
                  <input
                    v-model="nutForm.sourceRef"
                    name="sourceRef"
                    maxlength="200"
                    :placeholder="t('catalog.sourceRefPlaceholder')"
                  >
                </label>
                <label>
                  <span>{{ t('catalog.asOf') }}</span>
                  <input
                    v-model="nutForm.asOf"
                    maxlength="10"
                    placeholder="2026-12"
                  >
                </label>
                <div class="actions">
                  <button
                    type="submit"
                    :disabled="!nutForm.source.trim() || (nutNeedsRef && !nutForm.sourceRef.trim())"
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
