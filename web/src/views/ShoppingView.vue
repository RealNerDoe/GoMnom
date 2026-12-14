<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { api, ApiError, call, type PriceInput, type ShoppingItem } from '@/api/client'
import { promptDialog } from '@/composables/dialog'
import { useErrorText } from '@/composables/errors'
import { formatMinor, shoppingQuantity } from '@/lib/amount'
import { defaultPlanWeek } from '@/lib/planWeek'
import { addWeeks, weekNumber } from '@/lib/weeks'
import { useCatalogStore } from '@/stores/catalog'
import { useSessionStore } from '@/stores/session'
import { useShoppingStore, type OpConflict } from '@/stores/shopping'
import { recipeWordings } from '@/lib/wording'
import PantryCheck from '@/components/PantryCheck.vue'
import PriceCapture from '@/components/PriceCapture.vue'

const CATEGORIES = ['produce', 'bakery', 'chilled', 'frozen', 'dry', 'canned', 'spices', 'other'] as const

const { t, locale } = useI18n()
const route = useRoute()
const router = useRouter()
const session = useSessionStore()
const catalog = useCatalogStore()
const shop = useShoppingStore()
const errorText = useErrorText()

const week = ref('')
const error = ref('')
const message = ref('')
const newName = ref('')
const newAmount = ref('')
const editing = ref<string | null>(null)
const editAmount = ref('')

const hh = computed(() => session.current?.id ?? '')

async function load(): Promise<void> {
  if (!hh.value) return
  error.value = ''
  try {
    week.value = typeof route.params.week === 'string' ? route.params.week : await defaultPlanWeek(hh.value)
  } catch (e) {
    // Offline without a route week: the cached list of this session.
    if (e instanceof ApiError && e.status === 0 && shop.week) week.value = shop.week
    else {
      error.value = errorText(e)
      return
    }
  }
  try {
    await Promise.all([shop.open(hh.value, week.value), catalog.load(hh.value).catch(() => undefined)])
  } catch (e) {
    error.value = errorText(e)
  }
}
watch([hh, () => route.params.week], () => void load(), { immediate: true })

function onOnline(): void {
  void shop.flush().then(() => shop.open(hh.value, week.value)).catch((e: unknown) => (error.value = errorText(e)))
}
onMounted(() => window.addEventListener('online', onOnline))
onBeforeUnmount(() => {
  window.removeEventListener('online', onOnline)
  shop.close()
})

function name(it: ShoppingItem): string {
  const ing = it.ingredientId ? catalog.byId.get(it.ingredientId) : undefined
  return ing ? catalog.name(ing, locale.value) : it.name
}

function qty(amount: string | undefined, unit: string | undefined): string {
  const q = shoppingQuantity(amount, unit ?? '', locale.value)
  return `${q.amount} ${t(`units.${q.unit}`)}`
}

/** What to buy: packages ("2 × 500 g") or the amount. */
function buyText(it: ShoppingItem): string {
  if (it.manual) return it.amount ?? ''
  if (it.toTaste) return t('units.to_taste')
  if (it.packages.length) return it.packages.map((p) => `${p.count} × ${qty(p.content, p.contentUnit)}`).join(' + ')
  return it.buy ? qty(it.buy, it.unit) : ''
}

/** Need and stock, shown when they differ from what is bought. */
function needText(it: ShoppingItem): string {
  if (it.manual || !it.need || it.toTaste) return ''
  const parts = [t('shopping.need', { q: qty(it.need, it.unit) })]
  if (it.stock && it.stock !== '0') parts.push(t('shopping.stock', { q: qty(it.stock, it.unit) }))
  return parts.join(' · ')
}

function sources(it: ShoppingItem): string {
  return [...new Set(it.sources.map((s) => s.title))].join(', ')
}

/** Need, stock, cost and dishes in one line. */
/** "im Rezept: Vollkornreis" when the recipes name the item differently. */
function wordingText(it: ShoppingItem): string {
  const w = recipeWordings(it, it.ingredientId ? catalog.byId.get(it.ingredientId) : undefined)
  return w.length ? t('shopping.inRecipe', { names: w.join(', ') }) : ''
}

function metaText(it: ShoppingItem): string {
  const parts = [wordingText(it), needText(it), it.productNote ?? '']
  if (it.costMinor != null) {
    const kind = it.priceBasis?.kind
    const note = kind && kind !== 'current' ? ` (${t(`prices.kind.${kind}`)})` : ''
    parts.push(money(it.costMinor) + note)
  }
  if (sources(it)) parts.push(t('shopping.for', { dishes: sources(it) }))
  return parts.filter(Boolean).join(' · ')
}

const items = computed(() => shop.list?.items ?? [])
// Covered by the pantry, also seasonings "to taste" that are at home.
const covered = computed(() => items.value.filter((i) => !i.manual && !i.review && i.toBuy === '0' && !i.checked))
const review = computed(() => items.value.filter((i) => i.review && !i.manual))
/** As soon as one item has a store, the list is grouped by store (ADR 0019). */
const byStore = computed(() => items.value.some((i) => !!i.store))

interface Section { key: string; title: string; items: ShoppingItem[] }

/** Items by category in walking order, restock last. */
function sections(list: ShoppingItem[], prefix = ''): Section[] {
  const byName = (a: ShoppingItem, b: ShoppingItem) => name(a).localeCompare(name(b), locale.value)
  const out: Section[] = CATEGORIES.map((c) => ({
    key: prefix + c,
    title: t(`categories.${c}`),
    items: list.filter((i) => !i.restock && i.category === c).sort(byName),
  }))
  out.push({ key: prefix + 'restock', title: t('shopping.restock'), items: list.filter((i) => i.restock).sort(byName) })
  return out.filter((sec) => sec.items.length)
}

/** Groups (stores or categories) folded away on this device, per household and week. */
const collapsed = ref(new Set<string>())
const collapseKey = computed(() => `gomnom.shopping.collapsed.${hh.value}.${week.value}`)
// Until someone folds a group here, a list with several stores starts with
// all of them folded: open the store you are in.
const folded = ref(false)
watch(collapseKey, (k) => {
  let saved: string | null = null
  try {
    saved = localStorage.getItem(k)
  } catch {
    // storage blocked: the default applies
  }
  folded.value = saved !== null
  try {
    collapsed.value = new Set(JSON.parse(saved ?? '[]') as string[])
  } catch {
    collapsed.value = new Set()
  }
}, { immediate: true })
function toggleStore(key: string): void {
  folded.value = true
  const next = new Set(collapsed.value)
  if (next.has(key)) next.delete(key)
  else next.add(key)
  collapsed.value = next
  try {
    localStorage.setItem(collapseKey.value, JSON.stringify([...next]))
  } catch {
    // private mode: folding still works until reload
  }
}
const openIn = (g: { sections: Section[] }) => g.sections.reduce((n, sec) => n + sec.items.filter((i) => !i.checked).length, 0)

/**
 * Cards of the list: one per category, or one per store with the
 * categories inside, so the walk through each store stays structured.
 */
const groups = computed(() => {
  const rest = items.value.filter((i) => !review.value.includes(i) && !covered.value.includes(i))
  if (byStore.value) {
    const stores = [...new Set(rest.map((i) => i.store ?? '').filter(Boolean))].sort((a, b) => a.localeCompare(b, locale.value))
    const out = stores.map((st) => ({ key: `store:${st}`, title: st, sections: sections(rest.filter((i) => i.store === st), `${st}:`) }))
    out.push({ key: 'store:', title: t('shopping.noStore'), sections: sections(rest.filter((i) => !i.store), ':') })
    return out.filter((g) => g.sections.length)
  }
  return sections(rest).map((sec) => ({ key: sec.key, title: sec.title, sections: [{ ...sec, title: '' }] }))
})
watch(groups, (gs) => {
  if (!folded.value && byStore.value && gs.length > 1) collapsed.value = new Set(gs.map((g) => g.key))
}, { immediate: true })
const openCount = computed(() => items.value.filter((i) => !i.checked && !i.obsolete && !covered.value.includes(i)).length)

const money = (minor: number) => formatMinor(minor, shop.list?.currency ?? 'EUR', locale.value)

const cost = computed(() => {
  const l = shop.list
  if (!l) return ''
  if (l.totalMinor != null) return t('shopping.total', { amount: money(l.totalMinor) })
  if (l.knownMinor > 0) return t('shopping.partial', { amount: money(l.knownMinor), n: l.unpriced })
  return ''
})

// ---- prices while shopping ----------------------------------------------
// Offered after checking an item off; this device remembers the switch.
const CAPTURE_KEY = 'gomnom.priceCapture'
const LAST_STORE_KEY = 'gomnom.shopping.lastStore' // cleared on logout with the lists
/** A store used this recently is where the person stands now. */
const CURRENT_STORE_MS = 60 * 60 * 1000
function stored(key: string): string | null {
  try {
    return localStorage.getItem(key)
  } catch {
    return null
  }
}
function store(key: string, value: string): void {
  try {
    localStorage.setItem(key, value)
  } catch {
    // storage blocked: the setting lasts for this page only
  }
}
const capturePrices = ref(stored(CAPTURE_KEY) !== 'off')
watch(capturePrices, (on) => {
  store(CAPTURE_KEY, on ? 'on' : 'off')
  if (!on) capture.value = null
})
const capture = ref<ShoppingItem | null>(null)
function readLastStore(): { store: string; at: number } {
  try {
    const v = JSON.parse(stored(LAST_STORE_KEY) ?? 'null') as { store?: unknown; at?: unknown } | null
    return { store: typeof v?.store === 'string' ? v.store : '', at: typeof v?.at === 'number' ? v.at : 0 }
  } catch {
    return { store: '', at: 0 }
  }
}
const lastStore = ref(readLastStore())
const currentStore = computed(() => (capture.value && Date.now() - lastStore.value.at < CURRENT_STORE_MS ? lastStore.value.store : ''))
/** The week's stores and the last one used, for one-tap choice. */
const captureStores = computed(() => {
  const names = new Set<string>()
  for (const it of shop.list?.items ?? []) if (it.store) names.add(it.store)
  if (lastStore.value.store) names.add(lastStore.value.store)
  return [...names].sort((a, b) => a.localeCompare(b, locale.value))
})

async function savePrice(body: PriceInput): Promise<void> {
  const it = capture.value
  if (!it?.ingredientId) return
  capture.value = null
  if (body.store) {
    lastStore.value = { store: body.store, at: Date.now() }
    store(LAST_STORE_KEY, JSON.stringify(lastStore.value))
  }
  try {
    await shop.recordPrice(it.ingredientId, name(it), body)
    message.value = shop.offline ? t('priceCapture.queued', { name: name(it) }) : t('priceCapture.saved', { name: name(it) })
  } catch (e) {
    error.value = errorText(e)
  }
}

async function toggle(it: ShoppingItem): Promise<void> {
  const checking = !it.checked
  // Only catalog ingredients have prices; manual items have none.
  if (checking && capturePrices.value && it.ingredientId && !it.manual && !it.obsolete) capture.value = { ...it }
  else if (!checking && capture.value?.id === it.id) capture.value = null
  try {
    await shop.change({ kind: checking ? 'check' : 'uncheck', itemId: it.id })
  } catch (e) {
    error.value = errorText(e)
  }
}

async function add(): Promise<void> {
  const n = newName.value.trim()
  if (!n) return
  try {
    await shop.change({ kind: 'add', name: n, amount: newAmount.value.trim() || undefined })
    newName.value = ''
    newAmount.value = ''
  } catch (e) {
    error.value = errorText(e)
  }
}

function startEdit(it: ShoppingItem): void {
  editing.value = it.id
  editAmount.value = it.amount ?? ''
}

async function saveEdit(it: ShoppingItem): Promise<void> {
  editing.value = null
  if ((it.amount ?? '') === editAmount.value.trim()) return
  try {
    await shop.change({ kind: 'set_amount', itemId: it.id, version: it.version, amount: editAmount.value.trim() })
  } catch (e) {
    error.value = errorText(e)
  }
}

/** Store and note are changed online; the list reloads with the server's answer. */
async function editStore(it: ShoppingItem, field: 'store' | 'productNote'): Promise<void> {
  const label = field === 'store' ? t('shopping.storePrompt', { name: name(it) }) : t('shopping.notePrompt', { name: name(it) })
  const value = await promptDialog(label, (field === 'store' ? it.store : it.productNote) ?? '', t('shopping.save'))
  if (value === null) return
  try {
    await call(api.PATCH('/households/{householdId}/shopping-items/{itemId}', {
      params: { path: { householdId: hh.value, itemId: it.id } },
      body: { [field]: value.trim() },
    }))
    await shop.open(hh.value, week.value)
  } catch (e) {
    error.value = errorText(e)
  }
}

async function remove(it: ShoppingItem): Promise<void> {
  try {
    await shop.change({ kind: 'delete', itemId: it.id })
  } catch (e) {
    error.value = errorText(e)
  }
}

async function acknowledge(it: ShoppingItem): Promise<void> {
  try {
    await shop.acknowledge(it)
  } catch (e) {
    error.value = errorText(e)
  }
}

function conflictText(c: OpConflict): string {
  const what = c.item ? name(c.item) : (c.op.name ?? '')
  if (c.status === 'gone') return t('shopping.conflicts.gone', { name: what })
  if (c.status === 'invalid') return t('shopping.conflicts.invalid', { name: what, error: c.error ?? '' })
  return t('shopping.conflicts.amount', { name: what, theirs: c.item?.amount || '–', mine: c.op.amount || '–' })
}

async function keepMine(c: OpConflict): Promise<void> {
  try {
    await shop.keepMine(c)
  } catch (e) {
    error.value = errorText(e)
  }
}

async function copyText(): Promise<void> {
  message.value = ''
  try {
    const res = await api.GET('/households/{householdId}/shopping/{week}/text', {
      params: { path: { householdId: hh.value, week: week.value }, query: { lang: locale.value === 'en' ? 'en' : 'de' } },
      parseAs: 'text',
    })
    if (!res.response.ok || typeof res.data !== 'string') throw new ApiError(res.response.status, null)
    await navigator.clipboard.writeText(res.data)
    message.value = t('shopping.copied')
  } catch (e) {
    error.value = errorText(e)
  }
}

/** After a pantry change the server recomputes the list. */
async function reloadList(): Promise<void> {
  try {
    await shop.open(hh.value, week.value)
  } catch (e) {
    error.value = errorText(e)
  }
}

function go(delta: number): void {
  void router.push({ name: 'shopping-week', params: { week: addWeeks(week.value, delta) } })
}
</script>

<template>
  <header class="page-head with-actions">
    <div>
      <h1>
        {{ t('shopping.title') }}<template v-if="week">
          · {{ t('vote.week', { n: weekNumber(week) }) }}
        </template>
      </h1>
      <p v-if="shop.list">
        {{ t('shopping.open', { n: openCount }) }}<template v-if="cost">
          · {{ cost }}
        </template>
      </p>
    </div>
    <div
      v-if="week"
      class="actions"
    >
      <button
        type="button"
        class="secondary"
        :aria-label="t('vote.week', { n: weekNumber(addWeeks(week, -1)) })"
        @click="go(-1)"
      >
        ←
      </button>
      <button
        type="button"
        class="secondary"
        :aria-label="t('vote.week', { n: weekNumber(addWeeks(week, 1)) })"
        @click="go(1)"
      >
        →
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
  <p
    v-if="shop.offline"
    class="alert warn"
    role="status"
    data-testid="shopping-offline"
  >
    {{ shop.pending.length + shop.prices.length ? t('shopping.offlinePending', { n: shop.pending.length + shop.prices.length }) : t('shopping.offline') }}
  </p>
  <div
    v-if="shop.priceErrors.length"
    class="alert error"
    role="alert"
    data-testid="price-errors"
  >
    <p>{{ t('priceCapture.failed') }}</p>
    <ul>
      <li
        v-for="(pe, k) in shop.priceErrors"
        :key="k"
      >
        {{ pe.name }}: {{ pe.error }}
      </li>
    </ul>
    <button
      type="button"
      class="secondary"
      @click="shop.priceErrors.splice(0)"
    >
      {{ t('shopping.conflicts.ok') }}
    </button>
  </div>

  <section
    v-if="shop.conflicts.length"
    class="card conflicts"
    aria-live="polite"
    data-testid="shopping-conflicts"
  >
    <h2>{{ t('shopping.conflicts.title') }}</h2>
    <ul class="plain-list">
      <li
        v-for="(c, i) in shop.conflicts"
        :key="i"
      >
        <span>{{ conflictText(c) }}</span>
        <span class="actions">
          <button
            v-if="c.status === 'conflict' && c.op.kind === 'set_amount'"
            type="button"
            class="secondary"
            @click="keepMine(c)"
          >
            {{ t('shopping.conflicts.keepMine') }}
          </button>
          <button
            type="button"
            class="secondary"
            @click="shop.dismiss(c)"
          >
            {{ t('shopping.conflicts.ok') }}
          </button>
        </span>
      </li>
    </ul>
  </section>

  <PantryCheck
    v-if="shop.list && hh"
    :household-id="hh"
    :items="items"
    :name="name"
    :wording="wordingText"
    :offline="shop.offline"
    :start-open="route.query.check === '1'"
    @changed="reloadList"
  />

  <section
    v-if="shop.missing && !shop.list"
    class="card empty"
  >
    <h2>{{ t('shopping.none') }}</h2>
    <p>{{ t('shopping.noneHint') }}</p>
  </section>

  <form
    v-if="week && (shop.list || shop.missing)"
    class="card add-item"
    @submit.prevent="add"
  >
    <label>
      <span>{{ t('shopping.addName') }}</span>
      <input
        v-model="newName"
        maxlength="120"
        required
        data-testid="shopping-add-name"
      >
    </label>
    <label>
      <span>{{ t('shopping.addAmount') }}</span>
      <input
        v-model="newAmount"
        maxlength="60"
        :placeholder="t('shopping.addAmountHint')"
      >
    </label>
    <button
      type="submit"
      data-testid="shopping-add"
    >
      {{ t('shopping.add') }}
    </button>
  </form>

  <template v-if="shop.list">
    <div class="list-tools">
      <label class="chip">
        <input
          v-model="capturePrices"
          type="checkbox"
          data-testid="capture-toggle"
        >
        <span>{{ t('priceCapture.toggle') }}</span>
      </label>
    </div>
    <section
      v-for="g in groups"
      :key="g.key"
      class="card group"
      :data-testid="byStore ? 'store-group' : undefined"
    >
      <h2 class="group-head">
        <button
          type="button"
          class="band"
          :aria-expanded="!collapsed.has(g.key)"
          :aria-controls="`group-${g.key}`"
          :data-testid="byStore ? 'store-toggle' : 'group-toggle'"
          @click="toggleStore(g.key)"
        >
          <span class="band-title">{{ g.title }}</span>
          <span class="band-meta">{{ t('shopping.openCount', { n: openIn(g) }) }}</span>
          <span
            class="chevron"
            aria-hidden="true"
          />
        </button>
      </h2>
      <div
        v-show="!collapsed.has(g.key)"
        :id="`group-${g.key}`"
      >
        <template
          v-for="sec in g.sections"
          :key="sec.key"
        >
          <h3
            v-if="sec.title"
            class="section-title"
          >
            {{ sec.title }}
          </h3>
          <ul class="items">
            <li
              v-for="it in sec.items"
              :key="it.id"
              :class="{ checked: it.checked, obsolete: it.obsolete }"
              :data-ingredient="it.ingredientId"
              data-testid="shopping-item"
            >
              <label class="check">
                <input
                  type="checkbox"
                  :checked="it.checked"
                  @change="toggle(it)"
                >
                <span class="name">{{ name(it) }}<small
                  v-if="it.optional"
                  class="hint"
                > ({{ t('shopping.optional') }})</small></span>
              </label>
              <span
                v-if="editing !== it.id"
                class="buy"
              >{{ buyText(it) }}</span>
              <input
                v-else
                v-model="editAmount"
                class="edit-amount"
                maxlength="60"
                :aria-label="t('shopping.addAmount')"
                @keydown.enter.prevent="saveEdit(it)"
                @blur="saveEdit(it)"
              >
              <span
                v-if="metaText(it)"
                class="meta hint"
              >{{ metaText(it) }}</span>
              <span
                v-if="it.conflict"
                class="flag"
              >
                <span class="badge warn">{{ t('shopping.moreNeeded') }}</span>
                <button
                  type="button"
                  class="linklike"
                  @click="acknowledge(it)"
                >{{ t('shopping.acknowledge') }}</button>
              </span>
              <span
                v-if="it.obsolete"
                class="flag"
              >
                <span class="badge">{{ t(it.stocked ? 'shopping.stocked' : 'shopping.obsolete') }}</span>
              </span>
              <span
                v-if="(byStore && !it.checked) || it.manual || it.obsolete"
                class="row-actions"
              >
                <template v-if="byStore && !it.checked">
                  <button
                    type="button"
                    class="linklike"
                    :aria-label="`${t('shopping.store')}: ${name(it)}`"
                    @click="editStore(it, 'store')"
                  >{{ t('shopping.store') }}</button>
                  <button
                    v-if="it.productNote"
                    type="button"
                    class="linklike"
                    :aria-label="`${t('shopping.note')}: ${name(it)}`"
                    @click="editStore(it, 'productNote')"
                  >{{ t('shopping.note') }}</button>
                </template>
                <button
                  v-if="it.manual && editing !== it.id"
                  type="button"
                  class="linklike"
                  @click="startEdit(it)"
                >{{ t('shopping.edit') }}</button>
                <button
                  v-if="it.manual || it.obsolete"
                  type="button"
                  class="linklike"
                  :aria-label="`${t('shopping.remove')}: ${name(it)}`"
                  @click="remove(it)"
                >{{ t('shopping.remove') }}</button>
              </span>
            </li>
          </ul>
        </template>
      </div>
    </section>

    <section
      v-if="review.length"
      class="card group review"
    >
      <div class="band">
        <h2 class="band-title">
          {{ t('shopping.review') }}
        </h2>
        <span class="band-meta">{{ review.length }}</span>
      </div>
      <p class="hint">
        {{ t('shopping.reviewHint') }}
      </p>
      <ul class="items">
        <li
          v-for="it in review"
          :key="it.id"
          :class="{ checked: it.checked }"
        >
          <label class="check">
            <input
              type="checkbox"
              :checked="it.checked"
              @change="toggle(it)"
            >
            <span class="name">{{ name(it) }}</span>
          </label>
          <span class="meta hint">{{ it.sources.map((s) => `${s.amount ?? ''} ${s.unit ? t(`units.${s.unit}`) : ''} (${s.title})`.trim()).join(', ') }}</span>
        </li>
      </ul>
    </section>

    <details
      v-if="covered.length"
      class="card"
    >
      <summary class="band">
        <span class="band-title">{{ t('shopping.covered', { n: covered.length }) }}</span>
        <span
          class="chevron"
          aria-hidden="true"
        />
      </summary>
      <ul class="plain-list covered">
        <li
          v-for="it in covered"
          :key="it.id"
        >
          {{ name(it) }} <span class="hint">{{ it.toTaste ? t('units.to_taste') : needText(it) }}</span>
        </li>
      </ul>
    </details>

    <div class="actions footer-actions">
      <button
        type="button"
        class="secondary"
        data-testid="shopping-copy"
        :disabled="shop.offline"
        @click="copyText"
      >
        {{ t('shopping.copy') }}
      </button>
      <RouterLink
        class="button secondary"
        to="/pantry"
      >
        {{ t('shopping.toPantry') }}
      </RouterLink>
      <span
        class="hint live"
        :class="{ polling: !shop.live }"
        data-testid="shopping-live"
        :title="shop.live ? t('shopping.liveHint') : t('shopping.pollingHint')"
      >{{ shop.live ? t('shopping.live') : t('shopping.polling') }}</span>
    </div>

    <div
      v-if="capture"
      class="price-capture-spacer"
      aria-hidden="true"
    />
    <PriceCapture
      v-if="capture"
      :item="capture"
      :name="name(capture)"
      :currency="shop.list.currency"
      :last-store="lastStore.store"
      :current-store="currentStore"
      :stores="captureStores"
      @save="savePrice"
      @skip="capture = null"
      @off="capturePrices = false"
    />
  </template>
</template>

<style scoped>
.add-item {
  display: grid;
  grid-template-columns: minmax(0, 2fr) minmax(0, 1fr) auto;
  gap: 0.75rem;
  align-items: end;
}
.add-item label {
  display: grid;
  gap: 0.25rem;
  min-width: 0;
}
@media (max-width: 560px) {
  .add-item {
    grid-template-columns: minmax(0, 1fr);
  }
}
.items {
  list-style: none;
  margin: 0;
  padding: 0;
}
.group-head {
  margin: 0 0 0.35rem;
}
/* Categories inside a store: just bold. */
.section-title {
  margin: 1rem 0 0.15rem;
  font-size: 0.95rem;
  font-weight: 700;
}
/* Items are set apart by space alone; categories and stores structure the list. */
.items li {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  gap: 0.15rem 0.75rem;
  padding: 0.55rem 0;
}
.check {
  display: flex;
  gap: 0.6rem;
  align-items: center;
  min-width: 0;
  cursor: pointer;
}
.check input {
  width: 1.25rem;
  height: 1.25rem;
  flex: none;
}
.name {
  overflow-wrap: anywhere;
}
.buy {
  font-variant-numeric: tabular-nums;
  text-align: right;
}
.edit-amount {
  width: 8rem;
}
.meta,
.flag,
.row-actions {
  grid-column: 1 / -1;
  padding-left: 1.85rem;
}
.flag,
.row-actions {
  display: flex;
  gap: 0.75rem;
  align-items: center;
  flex-wrap: wrap;
}
li.checked .name,
li.checked .buy,
li.obsolete .name {
  text-decoration: line-through;
  color: var(--muted);
}
.conflicts li {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem 1rem;
  align-items: center;
  justify-content: space-between;
  padding: 0.4rem 0;
}
.footer-actions {
  align-items: center;
  flex-wrap: wrap;
  margin-top: 1rem;
}
.live {
  margin-left: auto;
}
.live::before {
  content: "● ";
  color: var(--success-text);
}
.live.polling::before {
  color: var(--muted);
}
</style>
