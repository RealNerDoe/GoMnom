<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, call, type NutritionTarget } from '@/api/client'
import { useErrorText } from '@/composables/errors'
import { GROUPS, MACROS, PRESETS, presetOf, type Preset } from '@/lib/macros'

// standalone: the page shows title and hint, so the card leaves them out.
const props = defineProps<{ householdId: string; canEdit: boolean; standalone?: boolean }>()
const { t } = useI18n()
const errorText = useErrorText()

const form = ref<NutritionTarget | null>(null)
const etag = ref('')
const error = ref('')
const message = ref('')

const total = computed(() => (form.value ? form.value.protein + form.value.fat + form.value.carbs : 0))
const toleranceOk = computed(() => !form.value || form.value.dayTolerance >= form.value.weekTolerance)
const groupsOk = computed(() => !form.value || GROUPS.every((g) => {
  const x = form.value!.groupGoals[g]
  return x.maxDays === 0 || x.minDays <= x.maxDays
}))
const PER_PORTION = [
  { key: 'fiberPerPortion', max: 40 },
  { key: 'saltMaxPerPortion', max: 20 },
  { key: 'sugarMaxPerPortion', max: 100 },
] as const

async function load(): Promise<void> {
  if (!props.householdId) return
  try {
    const res = await api.GET('/households/{householdId}/nutrition-target', { params: { path: { householdId: props.householdId } } })
    form.value = await call(Promise.resolve(res))
    etag.value = res.response.headers.get('ETag') ?? ''
  } catch (e) {
    error.value = errorText(e)
  }
}
watch(() => props.householdId, () => void load(), { immediate: true })

function choosePreset(p: Preset): void {
  if (!form.value) return
  form.value.preset = p
  const split = PRESETS[p as Exclude<Preset, 'custom'>]
  if (split) [form.value.protein, form.value.fat, form.value.carbs] = split
}

/** Typing a split of its own switches to "custom" (or back to a matching preset). */
function splitChanged(): void {
  if (form.value) form.value.preset = presetOf(form.value.protein, form.value.fat, form.value.carbs)
}

async function save(): Promise<void> {
  if (!form.value) return
  error.value = ''
  message.value = ''
  const f = form.value
  try {
    const res = await api.PUT('/households/{householdId}/nutrition-target', {
      params: { path: { householdId: props.householdId }, header: { 'If-Match': etag.value } },
      body: {
        enabled: f.enabled, preset: f.preset, protein: f.protein, fat: f.fat, carbs: f.carbs,
        weekTolerance: f.weekTolerance, dayTolerance: f.dayTolerance, fiberPerPortion: f.fiberPerPortion,
        saltMaxPerPortion: f.saltMaxPerPortion, sugarMaxPerPortion: f.sugarMaxPerPortion, groupGoals: f.groupGoals,
      },
    })
    await call(Promise.resolve(res))
    message.value = t('nutritionTarget.saved')
    await load()
  } catch (e) {
    error.value = errorText(e)
  }
}

function reset(): void {
  if (!form.value) return
  choosePreset('balanced')
  form.value.weekTolerance = 5
  form.value.dayTolerance = 10
  form.value.fiberPerPortion = 10
  form.value.saltMaxPerPortion = 2
  form.value.sugarMaxPerPortion = 15
  form.value.groupGoals = {
    vegetables: { minDays: 7, maxDays: 0 },
    legumes: { minDays: 1, maxDays: 0 },
    fish: { minDays: 1, maxDays: 0 },
    meat: { minDays: 0, maxDays: 2 },
  }
}
</script>

<template>
  <p
    v-if="!form && error"
    class="alert error"
    role="alert"
  >
    {{ error }}
  </p>
  <section
    v-if="form"
    class="card"
    data-testid="nutrition-target"
  >
    <div
      v-if="!standalone"
      class="card-head"
    >
      <h2>{{ t('nutritionTarget.title') }}</h2>
      <p>{{ t('nutritionTarget.hint') }}</p>
    </div>
    <form
      class="form-grid"
      @submit.prevent="save"
    >
      <fieldset
        :disabled="!canEdit"
        class="plain-fieldset"
      >
        <label class="check-row">
          <input
            v-model="form.enabled"
            type="checkbox"
            name="nutritionEnabled"
            data-testid="nutrition-enabled"
          >
          <span>{{ t('nutritionTarget.enabled') }}</span>
        </label>
        <label class="field">
          <span class="label">{{ t('nutritionTarget.preset') }}</span>
          <select
            :value="form.preset"
            name="preset"
            data-testid="nutrition-preset"
            @change="choosePreset(($event.target as HTMLSelectElement).value as Preset)"
          >
            <option
              v-for="p in ['balanced', 'protein', 'lowcarb', 'custom']"
              :key="p"
              :value="p"
            >
              {{ t(`nutritionTarget.presets.${p}`) }}
            </option>
          </select>
        </label>
        <div class="field-row">
          <label
            v-for="m in MACROS"
            :key="m"
            class="field"
          >
            <span class="label">{{ t(`nutritionTarget.macro.${m}`) }} (%)</span>
            <input
              v-model.number="form[m]"
              type="number"
              min="5"
              max="80"
              :name="`macro-${m}`"
              :data-testid="`macro-${m}`"
              @input="splitChanged"
            >
          </label>
        </div>
        <p
          class="hint"
          :class="{ 'field-error': total !== 100 }"
        >
          {{ t('nutritionTarget.total', { n: total }) }}
        </p>
        <div class="field-row">
          <label class="field">
            <span class="label">{{ t('nutritionTarget.weekTolerance') }}</span>
            <input
              v-model.number="form.weekTolerance"
              type="number"
              min="0"
              max="25"
              name="weekTolerance"
            >
          </label>
          <label class="field">
            <span class="label">{{ t('nutritionTarget.dayTolerance') }}</span>
            <input
              v-model.number="form.dayTolerance"
              type="number"
              min="0"
              max="25"
              name="dayTolerance"
              :aria-invalid="!toleranceOk"
            >
          </label>
        </div>
        <p
          class="hint"
          :class="{ 'field-error': !toleranceOk }"
        >
          {{ toleranceOk ? t('nutritionTarget.toleranceHint') : t('nutritionTarget.toleranceOrder') }}
        </p>
      </fieldset>
      <fieldset
        :disabled="!canEdit"
        class="plain-fieldset"
      >
        <legend class="label">
          {{ t('nutritionTarget.perPortion') }}
        </legend>
        <div class="field-row">
          <label
            v-for="x in PER_PORTION"
            :key="x.key"
            class="field"
          >
            <span class="label">{{ t(`nutritionTarget.${x.key}`) }}</span>
            <input
              v-model.number="form[x.key]"
              type="number"
              min="0"
              :max="x.max"
              step="0.5"
              :name="x.key"
              :data-testid="x.key"
            >
          </label>
        </div>
        <p class="hint">
          {{ t('nutritionTarget.perPortionHint') }}
        </p>
      </fieldset>
      <fieldset
        :disabled="!canEdit"
        class="plain-fieldset"
      >
        <legend class="label">
          {{ t('nutritionTarget.groupsTitle') }}
        </legend>
        <p class="hint">
          {{ t('nutritionTarget.groupsHint') }}
        </p>
        <div
          v-for="g in GROUPS"
          :key="g"
          class="field-row"
        >
          <label class="field">
            <span class="label">{{ t(`nutritionTarget.groups.${g}`) }}: {{ t('nutritionTarget.minDays') }}</span>
            <input
              v-model.number="form.groupGoals[g].minDays"
              type="number"
              min="0"
              max="7"
              :name="`group-${g}-min`"
              :data-testid="`group-${g}-min`"
            >
          </label>
          <label class="field">
            <span class="label">{{ t(`nutritionTarget.groups.${g}`) }}: {{ t('nutritionTarget.maxDays') }}</span>
            <input
              v-model.number="form.groupGoals[g].maxDays"
              type="number"
              min="0"
              max="7"
              :name="`group-${g}-max`"
              :data-testid="`group-${g}-max`"
            >
          </label>
        </div>
        <p
          v-if="!groupsOk"
          class="hint field-error"
        >
          {{ t('nutritionTarget.groupsOrder') }}
        </p>
      </fieldset>
      <p class="hint">
        {{ t('nutritionTarget.disclaimer') }}
      </p>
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
      <div
        v-if="canEdit"
        class="actions"
      >
        <button
          type="submit"
          :disabled="total !== 100 || !toleranceOk || !groupsOk"
          data-testid="nutrition-save"
        >
          {{ t('nutritionTarget.save') }}
        </button>
        <button
          type="button"
          class="ghost"
          @click="reset"
        >
          {{ t('nutritionTarget.defaults') }}
        </button>
      </div>
    </form>
  </section>
</template>

<style scoped>
.plain-fieldset {
  border: 0;
  margin: 0;
  padding: 0;
  display: grid;
  gap: 0.5rem;
  min-width: 0;
}
</style>
