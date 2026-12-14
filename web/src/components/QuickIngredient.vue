<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
/**
 * Adds an ingredient that is not in the catalog, right where a recipe line
 * needs it: the household's own ingredient with allergens, diets and
 * nutrition values per 100 g. Allergens are never guessed. Nutrition can
 * be left for later only on purpose, so it is not forgotten.
 */
import { computed, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, call, ApiError, type Allergen, type Ingredient, type IngredientCategory, type NutritionData, type Nutrients } from '@/api/client'
import { useErrorText } from '@/composables/errors'

const props = defineProps<{ householdId: string; name: string; unit: string }>()
const emit = defineEmits<{ created: [ingredient: Ingredient]; cancel: [] }>()
const { t } = useI18n()
const errorText = useErrorText()

const CATEGORIES: IngredientCategory[] = ['produce', 'bakery', 'chilled', 'frozen', 'dry', 'canned', 'spices', 'other']
const ALLERGENS: Allergen[] = ['gluten', 'crustaceans', 'eggs', 'fish', 'peanuts', 'soybeans', 'milk', 'nuts', 'celery', 'mustard', 'sesame', 'sulphites', 'lupin', 'molluscs']
const DIETS = ['vegetarian', 'vegan', 'pescatarian', 'gluten_free', 'lactose_free'] as const
const NUTRIENTS = ['kcal', 'protein', 'fat', 'saturatedFat', 'carbs', 'sugar', 'fiber', 'salt'] as const
const BASES = ['manufacturer', 'official', 'estimated'] as const

/** How the line measures it tells how the ingredient is measured. */
function dimensionOf(unit: string): Ingredient['dimension'] {
  if (['ml', 'l', 'tsp', 'tbsp'].includes(unit)) return 'volume'
  if (['piece', 'can', 'pack', 'bunch'].includes(unit)) return 'count'
  return 'mass'
}

const form = reactive({
  name: props.name.trim(),
  category: 'other' as IngredientCategory,
  dimension: dimensionOf(props.unit),
  allergens: [] as Allergen[],
  excludes: [] as string[],
  nutrients: Object.fromEntries(NUTRIENTS.map((k) => [k, ''])) as Record<string, string>,
  basis: 'manufacturer' as NutritionData['basis'],
  source: '',
  sourceRef: '',
  asOf: '',
  nutritionLater: false,
})
const busy = ref(false)
const error = ref('')

const hasNutrients = computed(() => NUTRIENTS.some((k) => form.nutrients[k]?.trim()))
const needsRef = computed(() => form.basis !== 'estimated')
/** Nutrition is complete enough to save, or left for later on purpose. */
const nutritionOk = computed(() =>
  form.nutritionLater || (hasNutrients.value && !!form.source.trim() && (!needsRef.value || !!form.sourceRef.trim())))
const canSave = computed(() => !!form.name.trim() && nutritionOk.value && !busy.value)

function toggle<T>(list: T[], v: T): void {
  const i = list.indexOf(v)
  if (i >= 0) list.splice(i, 1)
  else list.push(v)
}

async function save(): Promise<void> {
  if (!canSave.value) return
  busy.value = true
  error.value = ''
  try {
    const ing = await call(api.POST('/households/{householdId}/ingredients', {
      params: { path: { householdId: props.householdId } },
      body: {
        name: { de: form.name.trim() }, synonyms: [], category: form.category, dimension: form.dimension,
        allergens: form.allergens, excludesDiets: form.excludes as Ingredient['excludesDiets'], purchased: true,
      },
    }))
    if (!form.nutritionLater && hasNutrients.value) {
      const per100g: Nutrients = {}
      for (const k of NUTRIENTS) {
        const v = form.nutrients[k]?.trim()
        if (v) per100g[k] = Number(v.replace(',', '.'))
      }
      try {
        await call(api.PUT('/households/{householdId}/ingredients/{ingredientId}/nutrition', {
          params: { path: { householdId: props.householdId, ingredientId: ing.id } },
          body: { per100g, basis: form.basis, source: form.source.trim(), sourceRef: form.sourceRef.trim() || undefined, asOf: form.asOf.trim() || undefined },
        }))
      } catch (e) {
        // The ingredient exists; say what is missing instead of losing the line.
        emit('created', ing)
        error.value = t('quickIngredient.nutritionFailed', { error: e instanceof ApiError ? errorText(e) : String(e) })
        return
      }
    }
    emit('created', ing)
  } catch (e) {
    error.value = errorText(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <section
    class="quick-ingredient"
    :aria-label="t('quickIngredient.title', { name: form.name })"
    data-testid="quick-ingredient"
  >
    <p class="quick-title">
      {{ t('quickIngredient.title', { name: form.name }) }}
    </p>
    <div class="form-grid two">
      <div class="field">
        <label for="qi-name">{{ t('catalog.nameDe') }}</label>
        <input
          id="qi-name"
          v-model="form.name"
          maxlength="120"
        >
      </div>
      <div class="field">
        <label for="qi-cat">{{ t('catalog.category') }}</label>
        <select
          id="qi-cat"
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
        <label for="qi-dim">{{ t('catalog.dimension') }}</label>
        <select
          id="qi-dim"
          v-model="form.dimension"
        >
          <option
            v-for="dm in ['mass', 'volume', 'count'] as const"
            :key="dm"
            :value="dm"
          >
            {{ t(`dimensions.${dm}`) }}
          </option>
        </select>
      </div>
    </div>

    <fieldset class="plain field quick-important">
      <legend class="label">
        {{ t('catalog.allergens') }}
      </legend>
      <p class="hint">
        {{ t('quickIngredient.allergensHint') }}
      </p>
      <div class="chips">
        <label
          v-for="a in ALLERGENS"
          :key="a"
          class="chip"
        >
          <input
            type="checkbox"
            :checked="form.allergens.includes(a)"
            @change="toggle(form.allergens, a)"
          >
          <span>{{ t(`allergens.${a}`) }}</span>
        </label>
      </div>
    </fieldset>
    <fieldset class="plain field quick-excludes">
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
            @change="toggle(form.excludes, dt)"
          >
          <span>{{ t(`diets.${dt}`) }}</span>
        </label>
      </div>
    </fieldset>

    <fieldset
      class="plain field"
      :disabled="form.nutritionLater"
    >
      <legend class="label">
        {{ t('quickIngredient.nutrition') }}
      </legend>
      <p class="hint">
        {{ t('quickIngredient.nutritionHint') }}
      </p>
      <div class="nutrient-grid">
        <label
          v-for="k in NUTRIENTS"
          :key="k"
        >
          <span>{{ t(`recipes.nutrients.${k}`) }} ({{ k === 'kcal' ? 'kcal' : 'g' }})</span>
          <input
            v-model="form.nutrients[k]"
            inputmode="decimal"
            :data-testid="`qi-${k}`"
          >
        </label>
        <label>
          <span>{{ t('catalog.basisLabel') }}</span>
          <select v-model="form.basis">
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
            v-model="form.source"
            maxlength="80"
            :placeholder="t('catalog.nutritionSourcePlaceholder')"
            data-testid="qi-source"
          >
        </label>
        <label>
          <span>{{ needsRef ? t('catalog.sourceRefRequired') : t('catalog.sourceRef') }}</span>
          <input
            v-model="form.sourceRef"
            maxlength="200"
            :placeholder="t('catalog.sourceRefPlaceholder')"
            data-testid="qi-source-ref"
          >
        </label>
        <label>
          <span>{{ t('catalog.asOf') }}</span>
          <input
            v-model="form.asOf"
            maxlength="10"
            placeholder="2026-12"
          >
        </label>
      </div>
    </fieldset>
    <label class="check-row">
      <input
        v-model="form.nutritionLater"
        type="checkbox"
        data-testid="qi-later"
      >
      <span>{{ t('quickIngredient.later') }}</span>
    </label>

    <p
      v-if="error"
      class="alert error"
      role="alert"
    >
      {{ error }}
    </p>
    <div class="actions">
      <button
        type="button"
        :disabled="!canSave"
        data-testid="qi-save"
        @click="save"
      >
        {{ t('quickIngredient.save') }}
      </button>
      <button
        type="button"
        class="secondary"
        @click="emit('cancel')"
      >
        {{ t('catalog.cancel') }}
      </button>
    </div>
  </section>
</template>
