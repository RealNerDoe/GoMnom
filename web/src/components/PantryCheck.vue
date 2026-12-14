<!-- SPDX-License-Identifier: MPL-2.0 -->
<!--
  Weekly pantry check before shopping: once the dishes are fixed, go
  through the ingredients of the week and say what is at home. Every
  answer is stored in the pantry, so the shopping list (and later weeks)
  follow right away, and "cooked" later takes the amounts out again.
-->
<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, call, type PantryItem, type PantryUnit, type ShoppingItem } from '@/api/client'
import { useErrorText } from '@/composables/errors'
import { editableAmount, parseRat, shoppingQuantity } from '@/lib/amount'

const props = defineProps<{
  householdId: string
  items: ShoppingItem[]
  name: (it: ShoppingItem) => string
  /** How the recipes name the item, if different ("im Rezept: …"). */
  wording?: (it: ShoppingItem) => string
  offline: boolean
  startOpen?: boolean
}>()
const emit = defineEmits<{ changed: [] }>()

const { t, locale } = useI18n()
const errorText = useErrorText()

const open = ref(props.startOpen ?? false)
const pantry = ref<PantryItem[]>([])
const drafts = ref<Record<string, string>>({})
const saving = ref<string | null>(null)
const done = ref<Record<string, boolean>>({})
const error = ref('')

const UNITS: PantryUnit[] = ['g', 'ml', 'piece']
const key = (ingredientId: string, unit: string): string => `${ingredientId}/${unit}`

/**
 * Ingredients of the plan in a pantry unit: with an exact need, or
 * seasonings "to taste", which only need to be at home.
 */
const rows = computed(() =>
  props.items.filter(
    (i) => !i.manual && !i.restock && !i.review && i.ingredientId && (i.need || i.toTaste) && UNITS.includes(i.unit as PantryUnit),
  ),
)

/** What "at home" stores for a seasoning without stock: a package-free nominal amount. */
const NOMINAL: Record<PantryUnit, string> = { g: '100', ml: '100', piece: '1' }

function stockOf(it: ShoppingItem): PantryItem | undefined {
  return pantry.value.find((p) => key(p.ingredientId, p.unit) === key(it.ingredientId!, it.unit!))
}

function qty(amount: string | undefined, unit: string | undefined): string {
  const q = shoppingQuantity(amount, unit ?? '', locale.value)
  return `${q.amount} ${t(`units.${q.unit}`)}`
}

async function loadPantry(): Promise<void> {
  error.value = ''
  try {
    pantry.value = (await call(api.GET('/households/{householdId}/pantry', { params: { path: { householdId: props.householdId } } }))).items
    drafts.value = Object.fromEntries(rows.value.map((it) => [it.id, editableAmount(stockOf(it)?.amount ?? '0')]))
  } catch (e) {
    error.value = errorText(e)
  }
}
watch(
  open,
  (o) => {
    if (o) void loadPantry()
  },
  { immediate: true },
)

/** The larger of two exact amounts. */
function larger(a: string, b: string): string {
  const x = parseRat(a)
  const y = parseRat(b)
  if (!x || !y) return b
  return x.num * y.den >= y.num * x.den ? a : b
}

async function store(it: ShoppingItem, amount: string): Promise<void> {
  error.value = ''
  saving.value = it.id
  try {
    const saved = await call(
      api.PUT('/households/{householdId}/pantry/{ingredientId}/{unit}', {
        params: { path: { householdId: props.householdId, ingredientId: it.ingredientId!, unit: it.unit as PantryUnit } },
        body: { amount: amount.trim() || '0', minAmount: stockOf(it)?.minAmount ?? '' },
      }),
    )
    pantry.value = [...pantry.value.filter((p) => key(p.ingredientId, p.unit) !== key(saved.ingredientId, saved.unit)), saved]
    drafts.value[it.id] = editableAmount(saved.amount)
    done.value[it.id] = true
    emit('changed')
  } catch (e) {
    error.value = `${props.name(it)}: ${errorText(e)}`
  } finally {
    saving.value = null
  }
}

/**
 * "Enough at home": the stock covers at least this week's need. For a
 * seasoning to taste any stock will do; without one a nominal amount is
 * stored, which the pantry page can correct.
 */
function enough(it: ShoppingItem): Promise<void> {
  const have = stockOf(it)?.amount ?? '0'
  if (it.toTaste) return store(it, have !== '0' ? have : NOMINAL[it.unit as PantryUnit])
  return store(it, larger(have, it.need!))
}
const none = (it: ShoppingItem) => store(it, '0')
const checkedCount = computed(() => rows.value.filter((it) => done.value[it.id]).length)
</script>

<template>
  <section
    v-if="rows.length"
    class="card pantry-check"
    data-testid="pantry-check"
  >
    <div class="card-head row">
      <h2 id="pantry-check-title">
        {{ t('pantryCheck.title') }}
      </h2>
      <button
        type="button"
        class="secondary"
        :aria-expanded="open"
        aria-controls="pantry-check-body"
        @click="open = !open"
      >
        {{ open ? t('pantryCheck.close') : t('pantryCheck.open', { n: rows.length }) }}
      </button>
    </div>
    <p class="muted">
      {{ t('pantryCheck.hint') }}
    </p>
    <div
      v-show="open"
      id="pantry-check-body"
    >
      <p
        v-if="offline"
        class="alert warn"
        role="status"
      >
        {{ t('pantryCheck.offline') }}
      </p>
      <p
        v-if="error"
        class="alert error"
        role="alert"
      >
        {{ error }}
      </p>
      <p
        class="muted pantry-check-progress"
        aria-live="polite"
      >
        {{ t('pantryCheck.progress', { n: checkedCount, total: rows.length }) }}
      </p>
      <ul class="pantry-check-list">
        <li
          v-for="it in rows"
          :key="it.id"
          :class="{ done: done[it.id], taste: it.toTaste }"
        >
          <div class="pantry-check-what">
            <strong>
              {{ name(it) }}
              <span
                v-if="done[it.id]"
                class="badge accent"
              >{{ t('pantryCheck.done') }}</span>
            </strong>
            <small
              v-if="wording?.(it)"
              data-testid="pantry-wording"
            >{{ wording(it) }}</small>
            <small>{{ it.toTaste ? t('pantryCheck.toTaste') : t('shopping.need', { q: qty(it.need, it.unit) }) }}</small>
          </div>
          <form
            v-if="!it.toTaste"
            class="pantry-check-form"
            @submit.prevent="store(it, drafts[it.id] ?? '')"
          >
            <label :for="`pc-${it.id}`">{{ t('pantryCheck.have', { unit: t(`units.${it.unit}`) }) }}</label>
            <input
              :id="`pc-${it.id}`"
              v-model="drafts[it.id]"
              inputmode="decimal"
              maxlength="20"
              :disabled="offline"
            >
            <button
              type="submit"
              class="secondary"
              :disabled="offline || saving === it.id"
              :aria-label="t('pantryCheck.saveFor', { name: name(it) })"
            >
              {{ t('pantryCheck.save') }}
            </button>
          </form>
          <div class="actions">
            <button
              type="button"
              class="secondary"
              :disabled="offline || saving === it.id"
              :aria-label="t(it.toTaste ? 'pantryCheck.atHomeFor' : 'pantryCheck.enoughFor', { name: name(it) })"
              @click="enough(it)"
            >
              {{ it.toTaste ? t('pantryCheck.atHome') : t('pantryCheck.enough') }}
            </button>
            <button
              type="button"
              class="ghost"
              :disabled="offline || saving === it.id"
              :aria-label="t('pantryCheck.noneFor', { name: name(it) })"
              @click="none(it)"
            >
              {{ t('pantryCheck.none') }}
            </button>
          </div>
        </li>
      </ul>
    </div>
  </section>
</template>
