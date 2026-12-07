<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, call, type RecommendationSettings } from '@/api/client'
import { useErrorText } from '@/composables/errors'

// standalone: the page shows title and hint, so the card leaves them out.
const props = defineProps<{ householdId: string; canEdit: boolean; standalone?: boolean }>()
const { t } = useI18n()
const errorText = useErrorText()

const WEIGHTS = ['satisfaction', 'fairness', 'repeat', 'recency', 'diversity', 'nutrition'] as const
const MIX = ['proven', 'variation', 'new'] as const

const current = ref<RecommendationSettings | null>(null)
const form = ref<RecommendationSettings | null>(null)
const etag = ref('')
const error = ref('')
const message = ref('')

const mixTotal = computed(() => (form.value ? form.value.mix.proven + form.value.mix.variation + form.value.mix.new : 0))
const active = computed(() => !!current.value && current.value.mixEnabled && current.value.ratedRecipes >= current.value.threshold)

async function load(): Promise<void> {
  if (!props.householdId) return
  try {
    const res = await api.GET('/households/{householdId}/recommendations', { params: { path: { householdId: props.householdId } } })
    const loaded = await call(Promise.resolve(res))
    etag.value = res.response.headers.get('ETag') ?? ''
    current.value = loaded
    form.value = JSON.parse(JSON.stringify(loaded)) as RecommendationSettings
  } catch (e) {
    error.value = errorText(e)
  }
}
watch(() => props.householdId, () => void load(), { immediate: true })

async function save(): Promise<void> {
  if (!form.value) return
  error.value = ''
  message.value = ''
  const f = form.value
  try {
    const res = await api.PUT('/households/{householdId}/recommendations', {
      params: { path: { householdId: props.householdId }, header: { 'If-Match': etag.value } },
      body: { weights: f.weights, mix: f.mix, threshold: f.threshold, mixEnabled: f.mixEnabled, minSatisfaction: f.minSatisfaction },
    })
    await call(Promise.resolve(res))
    message.value = t('recommendations.saved')
    await load()
  } catch (e) {
    error.value = errorText(e)
  }
}

function reset(): void {
  if (!form.value) return
  form.value.weights = { satisfaction: 0.35, fairness: 0.25, repeat: 0.2, recency: 0.2, diversity: 0.5, nutrition: 0.15 }
  form.value.mix = { proven: 40, variation: 40, new: 20 }
  form.value.threshold = 8
  form.value.mixEnabled = true
  form.value.minSatisfaction = 0.3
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
    v-if="form && current"
    class="card"
    data-testid="recommendations"
  >
    <div
      v-if="!standalone"
      class="card-head"
    >
      <h2>{{ t('recommendations.title') }}</h2>
      <p>{{ t('recommendations.hint') }}</p>
    </div>
    <p
      class="alert info"
      data-testid="recommendations-state"
    >
      {{ active ? t('recommendations.mixActive', { n: current.ratedRecipes }) : t('recommendations.coldStart', { n: current.ratedRecipes, threshold: current.threshold }) }}
    </p>
    <form
      class="form-grid"
      @submit.prevent="save"
    >
      <fieldset
        :disabled="!canEdit"
        class="plain-fieldset"
      >
        <legend class="label">
          {{ t('recommendations.weights') }}
        </legend>
        <label
          v-for="w in WEIGHTS"
          :key="w"
          class="slider-row"
        >
          <span>{{ t(`recommendations.weight.${w}`) }}</span>
          <input
            v-model.number="form.weights[w]"
            type="range"
            min="0"
            max="1"
            step="0.05"
            :name="`weight-${w}`"
          >
          <output>{{ Math.round((form.weights[w] ?? 0) * 100) }} %</output>
        </label>
      </fieldset>
      <fieldset
        :disabled="!canEdit"
        class="plain-fieldset"
      >
        <legend class="label">
          {{ t('recommendations.mix') }}
        </legend>
        <label class="check-row">
          <input
            v-model="form.mixEnabled"
            type="checkbox"
            name="mixEnabled"
          >
          <span>{{ t('recommendations.mixEnabled') }}</span>
        </label>
        <div class="field-row">
          <label
            v-for="m in MIX"
            :key="m"
            class="field"
          >
            <span class="label">{{ t(`recommendations.bucket.${m}`) }} (%)</span>
            <input
              v-model.number="form.mix[m]"
              type="number"
              min="0"
              max="100"
              :name="`mix-${m}`"
              :data-testid="`mix-${m}`"
            >
          </label>
        </div>
        <p
          class="hint"
          :class="{ 'field-error': mixTotal !== 100 }"
        >
          {{ t('recommendations.mixTotal', { n: mixTotal }) }}
        </p>
        <div class="field-row">
          <label class="field">
            <span class="label">{{ t('recommendations.threshold') }}</span>
            <input
              v-model.number="form.threshold"
              type="number"
              min="0"
              max="200"
              name="threshold"
            >
          </label>
          <label class="field">
            <span class="label">{{ t('recommendations.minSatisfaction') }}</span>
            <input
              v-model.number="form.minSatisfaction"
              type="number"
              min="0"
              max="1"
              step="0.05"
              name="minSatisfaction"
            >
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
          :disabled="mixTotal !== 100"
          data-testid="recommendations-save"
        >
          {{ t('recommendations.save') }}
        </button>
        <button
          type="button"
          class="ghost"
          @click="reset"
        >
          {{ t('recommendations.defaults') }}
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
.slider-row {
  display: grid;
  grid-template-columns: minmax(8rem, 1fr) minmax(0, 2fr) 3.5rem;
  gap: 0.15rem 0.75rem;
  align-items: center;
  font-weight: 400;
}
.slider-row input {
  width: 100%;
  accent-color: var(--accent);
}
.slider-row output {
  text-align: right;
  font-variant-numeric: tabular-nums;
}
@media (max-width: 40rem) {
  .slider-row {
    grid-template-columns: minmax(0, 1fr) 3.5rem;
  }
  .slider-row span {
    grid-column: 1 / -1;
  }
}
</style>
