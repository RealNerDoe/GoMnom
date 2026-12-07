<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, call, ApiError, type PantryItem, type PantryUnit } from '@/api/client'
import IngredientPicker from '@/components/IngredientPicker.vue'
import { useErrorText } from '@/composables/errors'
import { editableAmount, formatAmount } from '@/lib/amount'
import { useCatalogStore } from '@/stores/catalog'
import { useSessionStore } from '@/stores/session'

const UNITS: PantryUnit[] = ['g', 'ml', 'piece']

const { t, locale } = useI18n()
const session = useSessionStore()
const catalog = useCatalogStore()
const errorText = useErrorText()

const items = ref<PantryItem[]>([])
const error = ref('')
const fields = ref<Record<string, string>>({})
const message = ref('')
const loaded = ref(false)

const draft = ref({ name: '', ingredientId: undefined as string | undefined, unit: 'g' as PantryUnit, amount: '', minAmount: '' })
const editing = ref<string | null>(null)
const edit = ref({ amount: '', minAmount: '' })

const hh = computed(() => session.current?.id ?? '')
const key = (p: PantryItem) => `${p.ingredientId}/${p.unit}`

function name(p: PantryItem): string {
  const ing = catalog.byId.get(p.ingredientId)
  return ing ? catalog.name(ing, locale.value) : p.ingredientId
}

const sorted = computed(() => [...items.value].sort((a, b) => name(a).localeCompare(name(b), locale.value)))
const low = (p: PantryItem) => p.minAmount != null && Number(ratValue(p.amount)) < Number(ratValue(p.minAmount))

/** Value of an exact "a/b" amount, for comparisons only. */
function ratValue(s: string): number {
  const [n, d] = s.split('/')
  return Number(n) / Number(d ?? '1')
}

async function load(): Promise<void> {
  if (!hh.value) return
  error.value = ''
  try {
    const [list] = await Promise.all([
      call(api.GET('/households/{householdId}/pantry', { params: { path: { householdId: hh.value } } })),
      catalog.load(hh.value),
    ])
    items.value = list.items
  } catch (e) {
    error.value = errorText(e)
  } finally {
    loaded.value = true
  }
}
watch(hh, () => void load(), { immediate: true })

async function put(ingredientId: string, unit: PantryUnit, amount: string, minAmount: string): Promise<boolean> {
  error.value = ''
  fields.value = {}
  message.value = ''
  try {
    const saved = await call(api.PUT('/households/{householdId}/pantry/{ingredientId}/{unit}', {
      params: { path: { householdId: hh.value, ingredientId, unit } },
      body: { amount: amount.trim() || '0', minAmount: minAmount.trim() },
    }))
    const i = items.value.findIndex((p) => key(p) === key(saved))
    if (i >= 0) items.value[i] = saved
    else items.value.push(saved)
    message.value = t('pantry.saved')
    return true
  } catch (e) {
    if (e instanceof ApiError) fields.value = e.fields
    error.value = errorText(e)
    return false
  }
}

async function add(): Promise<void> {
  if (!draft.value.ingredientId) {
    error.value = t('pantry.pickIngredient')
    return
  }
  if (await put(draft.value.ingredientId, draft.value.unit, draft.value.amount, draft.value.minAmount)) {
    draft.value = { name: '', ingredientId: undefined, unit: draft.value.unit, amount: '', minAmount: '' }
  }
}

function startEdit(p: PantryItem): void {
  editing.value = key(p)
  edit.value = { amount: editableAmount(p.amount), minAmount: editableAmount(p.minAmount) }
}

async function save(p: PantryItem): Promise<void> {
  if (await put(p.ingredientId, p.unit, edit.value.amount, edit.value.minAmount)) editing.value = null
}

async function remove(p: PantryItem): Promise<void> {
  error.value = ''
  try {
    await call(api.DELETE('/households/{householdId}/pantry/{ingredientId}/{unit}', {
      params: { path: { householdId: hh.value, ingredientId: p.ingredientId, unit: p.unit } },
    }))
    items.value = items.value.filter((x) => key(x) !== key(p))
  } catch (e) {
    error.value = errorText(e)
  }
}

function amountText(s: string | undefined, unit: string): string {
  return s == null ? '' : `${formatAmount(s, locale.value, unit)} ${t(`units.${unit}`)}`
}
</script>

<template>
  <header class="page-head with-actions">
    <div>
      <h1>{{ t('pantry.title') }}</h1>
      <p>{{ t('pantry.intro') }}</p>
    </div>
    <div class="actions">
      <RouterLink
        class="button secondary"
        to="/shopping"
      >
        {{ t('pantry.toShopping') }}
      </RouterLink>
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

  <form
    class="card pantry-add"
    @submit.prevent="add"
  >
    <h2>{{ t('pantry.add') }}</h2>
    <div class="grid">
      <IngredientPicker
        :name="draft.name"
        :ingredient-id="draft.ingredientId"
        :label="t('pantry.ingredient')"
        @update="(v) => { draft.name = v.name; draft.ingredientId = v.ingredientId }"
      />
      <label>
        <span>{{ t('pantry.amount') }}</span>
        <input
          v-model="draft.amount"
          inputmode="decimal"
          maxlength="32"
          required
          :aria-invalid="!!fields['/amount']"
          data-testid="pantry-amount"
        >
      </label>
      <label>
        <span>{{ t('pantry.unit') }}</span>
        <select v-model="draft.unit">
          <option
            v-for="u in UNITS"
            :key="u"
            :value="u"
          >{{ t(`units.${u}`) }}</option>
        </select>
      </label>
      <label>
        <span>{{ t('pantry.min') }}</span>
        <input
          v-model="draft.minAmount"
          inputmode="decimal"
          maxlength="32"
          :placeholder="t('pantry.minHint')"
        >
      </label>
    </div>
    <div class="actions">
      <button
        type="submit"
        data-testid="pantry-save"
      >
        {{ t('pantry.save') }}
      </button>
    </div>
  </form>

  <section class="card">
    <h2>{{ t('pantry.stock') }}</h2>
    <p
      v-if="loaded && !items.length"
      class="hint"
    >
      {{ t('pantry.empty') }}
    </p>
    <ul
      v-else
      class="pantry"
    >
      <li
        v-for="p in sorted"
        :key="key(p)"
        data-testid="pantry-item"
      >
        <span class="name">{{ name(p) }}<span
          v-if="low(p)"
          class="badge warn"
        >{{ t('pantry.low') }}</span></span>
        <template v-if="editing !== key(p)">
          <span class="amount">{{ amountText(p.amount, p.unit) }}<small
            v-if="p.minAmount"
            class="hint"
          > · {{ t('pantry.minShort', { q: amountText(p.minAmount, p.unit) }) }}</small></span>
          <span class="row-actions">
            <button
              type="button"
              class="linklike"
              @click="startEdit(p)"
            >{{ t('pantry.edit') }}</button>
            <button
              type="button"
              class="linklike"
              :aria-label="`${t('pantry.remove')}: ${name(p)}`"
              @click="remove(p)"
            >{{ t('pantry.remove') }}</button>
          </span>
        </template>
        <form
          v-else
          class="row-edit"
          @submit.prevent="save(p)"
        >
          <label>
            <span>{{ t('pantry.amount') }} ({{ t(`units.${p.unit}`) }})</span>
            <input
              v-model="edit.amount"
              inputmode="decimal"
              maxlength="32"
            >
          </label>
          <label>
            <span>{{ t('pantry.min') }}</span>
            <input
              v-model="edit.minAmount"
              inputmode="decimal"
              maxlength="32"
            >
          </label>
          <button type="submit">
            {{ t('pantry.save') }}
          </button>
          <button
            type="button"
            class="secondary"
            @click="editing = null"
          >
            {{ t('pantry.cancel') }}
          </button>
        </form>
      </li>
    </ul>
  </section>
</template>

<style scoped>
.pantry-add h2 {
  margin-bottom: 0.75rem;
}
.pantry-add .actions {
  margin-top: 1rem;
}
.pantry-add .grid {
  display: grid;
  grid-template-columns: minmax(0, 2fr) repeat(3, minmax(0, 1fr));
  gap: 0.75rem;
  align-items: end;
}
.pantry-add label,
.row-edit label {
  display: grid;
  gap: 0.25rem;
  min-width: 0;
}
@media (max-width: 640px) {
  .pantry-add .grid {
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
  }
  .pantry-add .grid > :first-child {
    grid-column: 1 / -1;
  }
}
.pantry {
  list-style: none;
  margin: 0;
  padding: 0;
}
.pantry li {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  gap: 0.25rem 1rem;
  padding: 0.6rem 0;
  border-top: 1px solid var(--border);
}
.pantry li:first-child {
  border-top: 0;
}
.name {
  display: flex;
  gap: 0.5rem;
  align-items: center;
  flex-wrap: wrap;
  overflow-wrap: anywhere;
}
.amount {
  text-align: right;
  font-variant-numeric: tabular-nums;
}
.row-actions {
  grid-column: 1 / -1;
  display: flex;
  gap: 0.75rem;
}
.row-edit {
  grid-column: 1 / -1;
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem 0.75rem;
  align-items: end;
}
.row-edit input {
  width: 8rem;
}
</style>
