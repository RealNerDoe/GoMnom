<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import IngredientPicker from '@/components/IngredientPicker.vue'
import { api, call, type Allergen, type Diet } from '@/api/client'
import { useErrorText } from '@/composables/errors'
import { useCatalogStore } from '@/stores/catalog'
import { useSessionStore } from '@/stores/session'

// The member's private hard rules (ADR 0012): allergens and excluded
// ingredients. They belong to the account and apply in every household.
const { t, locale } = useI18n()
const session = useSessionStore()
const catalog = useCatalogStore()
const errorText = useErrorText()

const ALLERGENS: Allergen[] = ['gluten', 'crustaceans', 'eggs', 'fish', 'peanuts', 'soybeans', 'milk', 'nuts', 'celery', 'mustard', 'sesame', 'sulphites', 'lupin', 'molluscs']
const MAX_EXCLUDED = 50

const allergens = ref<Allergen[]>([])
const excluded = ref<{ id: string; name: string }[]>([])
const query = ref('')
const loaded = ref(false)
const error = ref('')
const message = ref('')
const busy = ref(false)

const full = computed(() => excluded.value.length >= MAX_EXCLUDED)

function nameOf(e: Diet['excludedIngredients'][number]): string {
  return (locale.value === 'en' ? e.name.en ?? e.name.de : e.name.de ?? e.name.en) ?? e.id
}

function apply(d: Diet): void {
  allergens.value = [...d.allergens]
  excluded.value = d.excludedIngredients.map((e) => ({ id: e.id, name: nameOf(e) }))
}

async function load(): Promise<void> {
  error.value = ''
  try {
    apply(await call(api.GET('/me/diet')))
    loaded.value = true
  } catch (e) {
    error.value = errorText(e)
  }
}
void load()

// The picker suggests from the selected household's catalog.
watch(() => session.current?.id, (id) => { if (id) void catalog.load(id) }, { immediate: true })

function toggleAllergen(a: Allergen): void {
  const i = allergens.value.indexOf(a)
  if (i >= 0) allergens.value.splice(i, 1)
  else allergens.value.push(a)
}

function pick(v: { name: string; ingredientId?: string }): void {
  query.value = v.name
  if (!v.ingredientId || full.value) return
  if (!excluded.value.some((e) => e.id === v.ingredientId)) excluded.value.push({ id: v.ingredientId, name: v.name })
  query.value = ''
}

function removeExcluded(id: string): void {
  excluded.value = excluded.value.filter((e) => e.id !== id)
}

async function save(): Promise<void> {
  error.value = ''
  message.value = ''
  busy.value = true
  try {
    apply(await call(api.PUT('/me/diet', { body: { allergens: allergens.value, excludedIngredients: excluded.value.map((e) => e.id) } })))
    message.value = t('account.saved')
  } catch (e) {
    error.value = errorText(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <header class="page-head">
    <h1>{{ t('nav.allergies') }}</h1>
    <p>{{ t('allergiesPage.subtitle') }}</p>
  </header>
  <p
    v-if="!loaded && error"
    class="alert error"
    role="alert"
  >
    {{ error }}
  </p>
  <form
    v-if="loaded"
    data-testid="my-diet"
    @submit.prevent="save"
  >
    <section
      class="card"
      data-testid="my-allergens"
    >
      <div class="card-head">
        <h2>{{ t('allergiesPage.allergensTitle') }}</h2>
        <p>{{ t('members.allergensHint') }}</p>
      </div>
      <div
        class="chips"
        role="group"
        :aria-label="t('allergiesPage.allergensTitle')"
      >
        <label
          v-for="a in ALLERGENS"
          :key="a"
          class="chip"
        >
          <input
            type="checkbox"
            name="allergens"
            :value="a"
            :checked="allergens.includes(a)"
            @change="toggleAllergen(a)"
          >
          <span>{{ t(`allergens.${a}`) }}</span>
        </label>
      </div>
    </section>

    <section
      class="card"
      data-testid="my-excluded"
    >
      <div class="card-head">
        <h2>{{ t('allergiesPage.excludedTitle') }}</h2>
        <p>{{ t('allergiesPage.excludedHint') }}</p>
      </div>
      <IngredientPicker
        :name="query"
        :label="t('allergiesPage.addExcluded')"
        @update="pick"
      />
      <p
        v-if="full"
        class="hint"
      >
        {{ t('allergiesPage.full', { n: MAX_EXCLUDED }) }}
      </p>
      <ul
        v-if="excluded.length"
        class="excluded-list"
        :aria-label="t('allergiesPage.excludedTitle')"
      >
        <li
          v-for="e in excluded"
          :key="e.id"
          class="excluded-item"
        >
          <span>{{ e.name }}</span>
          <button
            type="button"
            class="ghost chip-remove"
            :aria-label="t('allergiesPage.remove', { name: e.name })"
            @click="removeExcluded(e.id)"
          >
            ×
          </button>
        </li>
      </ul>
      <p
        v-else
        class="hint"
      >
        {{ t('allergiesPage.noneExcluded') }}
      </p>
    </section>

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
    <div class="actions save-row">
      <button
        type="submit"
        :disabled="busy"
        data-testid="save-allergens"
      >
        {{ t('allergiesPage.save') }}
      </button>
    </div>
  </form>
</template>

<style scoped>
.excluded-list {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem;
  list-style: none;
  margin: 0.75rem 0 0;
  padding: 0;
}
.excluded-item {
  display: inline-flex;
  align-items: center;
  gap: 0.25rem;
  min-height: 2.5rem;
  padding: 0.25rem 0.25rem 0.25rem 0.85rem;
  border: 1px solid var(--border-strong);
  border-radius: 999px;
  background: var(--surface-2);
}
.chip-remove {
  min-height: 0;
  padding: 0 0.4rem;
  line-height: 1;
}
.save-row {
  margin-top: 1rem;
}
</style>
