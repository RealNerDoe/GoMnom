<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { api, call, ApiError, type AIJob, type MealPlan, type PlannedCooking } from '@/api/client'
import PlanNutritionCard from '@/components/PlanNutritionCard.vue'
import { contextNumber, contextString, openSuggestions, resolveSuggestion } from '@/composables/aiSuggestions'
import { useErrorText } from '@/composables/errors'
import { issuesText, splitText } from '@/lib/macros'
import { defaultPlanWeek } from '@/lib/planWeek'
import { addWeeks, weekNumber } from '@/lib/weeks'
import { useSessionStore } from '@/stores/session'

const { t, locale } = useI18n()
const route = useRoute()
const router = useRouter()
const session = useSessionStore()
const errorText = useErrorText()

const plan = ref<MealPlan | null>(null)
const latest = ref(0)
const etag = ref('')
const week = ref('')
const error = ref('')
const message = ref('')
const missing = ref(false)
const busyDay = ref('')
const editing = ref(false)
const assignment = ref<Record<number, string>>({})
const awayNames = ref<Record<string, string[]>>({})

const hh = computed(() => session.current?.id ?? '')
const me = computed(() => session.user?.id ?? '')
const isManager = computed(() => session.current?.role === 'owner' || session.current?.role === 'admin')
const versionParam = computed(() => (route.query.version ? Number(route.query.version) : undefined))

const dayName = (date: string, style: 'long' | 'short' = 'long') =>
  new Intl.DateTimeFormat(locale.value, { weekday: style, day: 'numeric', month: style === 'long' ? 'long' : 'numeric' }).format(new Date(`${date}T12:00:00`))
const weekdayOnly = (date: string) => new Intl.DateTimeFormat(locale.value, { weekday: 'long' }).format(new Date(`${date}T12:00:00`))

/** The week to show: the one in the route, else this week if planned, else the next. */
async function pickWeek(): Promise<string> {
  if (typeof route.params.week === 'string') return route.params.week
  return defaultPlanWeek(hh.value)
}

async function load(): Promise<void> {
  if (!hh.value) return
  error.value = ''
  missing.value = false
  try {
    week.value = await pickWeek()
    const res = await api.GET('/households/{householdId}/plans/{week}', {
      params: { path: { householdId: hh.value, week: week.value }, query: { version: versionParam.value } },
    })
    plan.value = await call(Promise.resolve(res))
    etag.value = res.response.headers.get('ETag') ?? ''
    latest.value = plan.value.versions[0]?.version ?? plan.value.version
    assignment.value = Object.fromEntries(plan.value.cookings.map((c) => [c.slotIndex, c.dishId]))
    const days = plan.value.days
    const absences = (await call(api.GET('/households/{householdId}/absences', {
      params: { path: { householdId: hh.value }, query: { from: days[0]!.date, to: days[days.length - 1]!.date } },
    }))).items
    const names: Record<string, string[]> = {}
    for (const a of absences) (names[a.day] ??= []).push(a.displayName)
    awayNames.value = names
    await loadSuggestion()
  } catch (e) {
    plan.value = null
    if (e instanceof ApiError && e.status === 404) missing.value = true
    else error.value = errorText(e)
  }
}
watch([hh, () => route.params.week, versionParam], () => void load(), { immediate: true })

const dayCheck = (date: string) => plan.value?.nutrition?.days.find((d) => d.date === date)?.check

const titleOf = (dishId: string) => plan.value?.cookings.find((c) => c.dishId === dishId)?.title ?? ''
const isAway = (day: { absent: string[] }) => day.absent.includes(me.value)

type PlanDay = MealPlan['days'][number]
/**
 * Days that eat one batch dish share a card: the cooking day and the days
 * that only eat its leftovers. Every day keeps its own eaters and "away".
 */
const blocks = computed(() => {
  const out: { key: string; days: PlanDay[] }[] = []
  for (const day of plan.value?.days ?? []) {
    const block = out[out.length - 1]
    const first = block?.days[0]
    const cooked = first && first.meals.length > 0 && first.meals.every((m) => !m.leftover)
    const leftovers = day.meals.length > 0 && day.meals.every((m) => m.leftover && m.cookedOn === first?.date &&
      first.meals.some((c) => c.dishId === m.dishId))
    // The days of a skipped batch stay together, like the batch did.
    const sameSkip = !!day.canceled && day.canceled.mode === 'skip' && first?.canceled?.slotIndex === day.canceled.slotIndex
    if (block && ((cooked && leftovers) || sameSkip)) block.days.push(day)
    else out.push({ key: day.date, days: [day] })
  }
  return out
})

/** Today in the device's time zone, as YYYY-MM-DD. */
function today(): string {
  const d = new Date()
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
}
// ---- calling a cooking off (owners and admins) ----------------------------
/** The slot whose "call off" choice is open. */
const cancelling = ref<number | null>(null)
const cancelBusy = ref(false)

/**
 * The cooking that starts a block, if it can change: not cooked yet. Days
 * that are over count too, e.g. nobody cooked because someone was ill.
 */
function cookingOf(b: { days: PlanDay[] }) {
  const first = b.days[0]!
  if (!isManager.value || versionParam.value || plan.value?.version !== latest.value) return undefined
  if (!first.meals.length || first.meals.some((m) => m.leftover)) return undefined
  const ck = plan.value?.cookings.find((c) => c.date === first.date)
  return ck?.cooked ? undefined : ck
}

/** The server explains in English; people get the reason in their words. */
function cancelError(e: unknown): string {
  if (e instanceof ApiError && e.status === 422) {
    if (e.fields.mode) return t('plan.cancel.cannotMove')
    if (e.fields.slot) return t('plan.cancel.cannotChange')
  }
  if (e instanceof ApiError && e.status === 412) return t('plan.cancel.stale')
  return errorText(e)
}

async function cancelCooking(slot: number, mode: 'skip' | 'next_day'): Promise<void> {
  cancelBusy.value = true
  error.value = ''
  try {
    const res = await api.PUT('/households/{householdId}/plans/{week}/cookings/{slot}/cancellation', {
      params: { path: { householdId: hh.value, week: week.value, slot: String(slot) }, header: { 'If-Match': etag.value } }, body: { mode },
    })
    await call(Promise.resolve(res))
    message.value = t(mode === 'skip' ? 'plan.cancel.done' : 'plan.cancel.moved')
    cancelling.value = null
    await load()
  } catch (e) {
    error.value = cancelError(e)
  } finally {
    cancelBusy.value = false
  }
}

async function restoreCooking(slot: number): Promise<void> {
  cancelBusy.value = true
  error.value = ''
  try {
    const res = await api.DELETE('/households/{householdId}/plans/{week}/cookings/{slot}/cancellation', {
      params: { path: { householdId: hh.value, week: week.value, slot: String(slot) }, header: { 'If-Match': etag.value } },
    })
    await call(Promise.resolve(res))
    message.value = t('plan.cancel.restored')
    await load()
  } catch (e) {
    error.value = cancelError(e)
  } finally {
    cancelBusy.value = false
  }
}

/** Portions the remaining days of a batch need when it is cooked a day later. */
const nextDayPortions = (b: { days: PlanDay[] }) => b.days.slice(1).reduce((n, d) => n + (d.meals[0]?.portions ?? 0), 0)

/** Cookings planned for a date, for "cook now" on today's row. */
const cookingsOn = (date: string) => plan.value?.cookings.filter((c) => c.date === date) ?? []

/** Blocks whose last day is over fold away above the coming ones. */
const pastBlocks = computed(() => blocks.value.filter((b) => b.days[b.days.length - 1]!.date < today()))
const comingBlocks = computed(() => blocks.value.filter((b) => b.days[b.days.length - 1]!.date >= today()))
/** Past days fold away only when some are still to come. */
const sections = computed(() => pastBlocks.value.length && comingBlocks.value.length
  ? [{ key: 'past', past: true, blocks: pastBlocks.value }, { key: 'coming', past: false, blocks: comingBlocks.value }]
  : [{ key: 'all', past: false, blocks: blocks.value }])

/** "Mittwoch – Donnerstag" with "23.–24. Dezember" below. */
function blockTitle(days: PlanDay[]): string {
  return days.length === 1 ? dayName(days[0]!.date) : `${weekdayOnly(days[0]!.date)} – ${weekdayOnly(days[days.length - 1]!.date)}`
}
function blockDates(days: PlanDay[]): string {
  const f = (o: Intl.DateTimeFormatOptions) => new Intl.DateTimeFormat(locale.value, o)
  const from = new Date(`${days[0]!.date}T12:00:00`)
  const to = new Date(`${days[days.length - 1]!.date}T12:00:00`)
  return f({ day: 'numeric', month: 'long' }).formatRange(from, to)
}

async function toggleAway(date: string, away: boolean): Promise<void> {
  busyDay.value = date
  error.value = ''
  try {
    const params = { params: { path: { householdId: hh.value, day: date } } }
    if (away) await call(api.PUT('/households/{householdId}/absences/{day}', params))
    else await call(api.DELETE('/households/{householdId}/absences/{day}', params))
    await load()
  } catch (e) {
    error.value = errorText(e)
  } finally {
    busyDay.value = ''
  }
}

function warningText(w: { code: string; date: string; dishId: string }): string {
  return t(`plan.warnings.${w.code}`, { dish: titleOf(w.dishId), day: weekdayOnly(w.date) })
}

// An AI suggestion for a better order of the latest version.
const suggestion = ref<AIJob | null>(null)

async function loadSuggestion(): Promise<void> {
  suggestion.value = null
  const p = plan.value
  if (!p || p.version !== latest.value) return
  try {
    const open = await openSuggestions(hh.value, 'mealplan.suggest_order')
    suggestion.value = open.find((j) => contextString(j, 'week') === p.week && contextNumber(j, 'planVersion') === p.version) ?? null
  } catch {
    // suggestions are optional
  }
}

const suggestedMoves = computed(() => {
  const a = suggestion.value?.result?.assignment as Record<string, string> | undefined
  if (!a || !plan.value) return []
  return plan.value.cookings
    .filter((c) => a[String(c.slotIndex)] && a[String(c.slotIndex)] !== c.dishId)
    .map((c) => ({ date: c.date, from: c.title, to: titleOf(a[String(c.slotIndex)]!) }))
})

async function resolveOrder(action: 'apply' | 'dismiss'): Promise<void> {
  if (!suggestion.value) return
  error.value = ''
  message.value = ''
  try {
    await resolveSuggestion(hh.value, suggestion.value.id, action)
    message.value = t(action === 'apply' ? 'ai.applied' : 'ai.dismissed')
  } catch (e) {
    error.value = e instanceof ApiError && e.status === 412 ? t('ai.stale') : errorText(e)
  }
  await load()
}

const optionsFor = (c: PlannedCooking) => (plan.value?.cookings ?? []).filter((x) => x.class === c.class)

async function saveChange(): Promise<void> {
  error.value = ''
  try {
    const body = { assignments: Object.fromEntries(Object.entries(assignment.value).map(([k, v]) => [k, v])) }
    const res = await api.PUT('/households/{householdId}/plans/{week}', {
      params: { path: { householdId: hh.value, week: week.value }, header: { 'If-Match': etag.value } }, body,
    })
    const p = await call(Promise.resolve(res))
    message.value = t('plan.saved', { n: p.version })
    editing.value = false
    await load()
  } catch (e) {
    error.value = errorText(e)
  }
}

function go(delta: number): void {
  void router.push({ name: 'plan-week', params: { week: addWeeks(week.value, delta) } })
}
</script>

<template>
  <header class="page-head with-actions">
    <div>
      <h1>
        {{ t('plan.title') }}<template v-if="week">
          · {{ t('vote.week', { n: weekNumber(week) }) }}
        </template>
      </h1>
      <p v-if="plan">
        {{ t('plan.version', { n: plan.version }) }} · {{ t(`plan.reasons.${plan.reason}`) }}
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

  <section
    v-if="missing"
    class="card empty"
  >
    <h2>{{ t('plan.none') }}</h2>
    <p>{{ t('plan.noneHint') }}</p>
    <RouterLink
      class="button secondary"
      to="/vote"
    >
      {{ t('plan.toVote') }}
    </RouterLink>
  </section>

  <template v-if="plan">
    <section
      v-if="suggestion"
      class="card"
      data-testid="order-suggestion"
    >
      <div class="card-head">
        <h2>{{ t('ai.orderTitle') }}</h2>
        <p v-if="typeof suggestion.result?.reason === 'string' && suggestion.result.reason">
          {{ suggestion.result.reason }}
        </p>
      </div>
      <ul
        v-if="suggestedMoves.length"
        class="plain-list"
      >
        <li
          v-for="m in suggestedMoves"
          :key="m.date"
        >
          {{ t('ai.orderMove', { day: dayName(m.date), to: m.to, from: m.from }) }}
        </li>
      </ul>
      <p
        v-else
        class="hint"
      >
        {{ t('ai.orderSame') }}
      </p>
      <div
        v-if="isManager"
        class="actions"
        style="margin-top: 0.75rem"
      >
        <button
          v-if="suggestedMoves.length"
          type="button"
          data-testid="apply-order"
          @click="resolveOrder('apply')"
        >
          {{ t('ai.apply') }}
        </button>
        <button
          type="button"
          class="ghost"
          @click="resolveOrder('dismiss')"
        >
          {{ t('ai.dismiss') }}
        </button>
      </div>
    </section>
    <p
      v-if="plan.version !== latest"
      class="alert info"
    >
      {{ t('plan.shownVersion', { n: plan.version, latest }) }}
      <RouterLink :to="{ name: 'plan-week', params: { week } }">
        {{ t('recipes.showCurrent') }}
      </RouterLink>
    </p>
    <ul
      v-if="plan.warnings.length"
      class="alert warn plain-list"
    >
      <li
        v-for="(w, i) in plan.warnings"
        :key="i"
      >
        {{ warningText(w) }}
      </li>
    </ul>

    <PlanNutritionCard
      v-if="plan.nutrition"
      :nutrition="plan.nutrition"
    />

    <component
      :is="sec.past ? 'details' : 'div'"
      v-for="sec in sections"
      :key="sec.key"
      :class="sec.past ? 'plan-past' : undefined"
      :data-testid="sec.past ? 'plan-past' : undefined"
    >
      <summary
        v-if="sec.past"
        class="band"
      >
        <span class="band-title">{{ t('plan.pastDays', { n: sec.blocks.reduce((n, b) => n + b.days.length, 0) }) }}</span>
        <span
          class="chevron"
          aria-hidden="true"
        />
      </summary>
      <ol
        class="plan-days"
        :data-testid="sec.past ? undefined : 'plan-days'"
      >
        <li
          v-for="b in sec.blocks"
          :key="b.key"
          class="card plan-row"
          :class="{ away: b.days.length === 1 && isAway(b.days[0]!), batch: b.days.length > 1, canceled: !!b.days[0]!.canceled }"
          :data-testid="b.days.length > 1 ? 'plan-batch' : 'plan-day'"
        >
          <div class="band">
            <h2 class="band-title">
              {{ blockTitle(b.days) }}
            </h2>
            <span class="band-meta">{{ b.days.length > 1 ? blockDates(b.days) : (b.days[0]!.eaters ? t('plan.eaters', b.days[0]!.eaters) : t('plan.nobody')) }}</span>
          </div>
          <div class="plan-row-body">
            <div class="plan-row-what-col">
              <ul class="plain-list plan-row-what">
                <li
                  v-for="m in b.days[0]!.meals"
                  :key="m.dishId"
                  class="plan-meal"
                >
                  <RouterLink :to="{ name: 'recipe', params: { id: m.recipeId }, query: { version: m.recipeVersion } }">
                    {{ m.title }}
                  </RouterLink>
                  <span
                    v-if="b.days.length > 1"
                    class="badge"
                  >{{ t('plan.batchSpan', { cook: weekdayOnly(b.days[0]!.date), rest: b.days.slice(1).map((d) => weekdayOnly(d.date)).join(', ') }) }}</span>
                  <template v-else>
                    <span class="badge">{{ m.leftover ? t('plan.leftover', { day: weekdayOnly(m.cookedOn) }) : t('plan.cook') }}</span>
                    <span class="hint">{{ t('plan.portions', m.portions) }}</span>
                  </template>
                </li>
                <li
                  v-if="b.days[0]!.canceled"
                  class="plan-canceled"
                  data-testid="plan-canceled"
                >
                  <s>{{ b.days[0]!.canceled.title }}</s>
                  <span class="badge danger">{{ b.days[0]!.canceled.mode === 'next_day'
                    ? t('plan.cancel.movedTo', { day: weekdayOnly(b.days[0]!.canceled.nextDate ?? '') })
                    : t('plan.cancel.canceled') }}</span>
                </li>
                <li
                  v-else-if="!b.days[0]!.meals.length"
                  class="hint"
                >
                  {{ t('plan.noMeal') }}
                </li>
              </ul>
              <div
                v-if="b.days[0]!.canceled?.cookingDay && isManager && !versionParam && plan.version === latest"
                class="actions plan-cook-now"
              >
                <button
                  type="button"
                  class="secondary"
                  :disabled="cancelBusy"
                  :data-testid="`restore-${b.days[0]!.canceled.slotIndex}`"
                  @click="restoreCooking(b.days[0]!.canceled.slotIndex)"
                >
                  {{ t('plan.cancel.undo') }}
                </button>
              </div>
              <!-- Only on the day the dish is cooked, never on leftover days. -->
              <div
                v-if="!versionParam && b.days[0]!.date === today() && cookingsOn(today()).length"
                class="actions plan-cook-now"
              >
                <RouterLink
                  v-for="ck in cookingsOn(today())"
                  :key="ck.slotIndex"
                  class="button"
                  :to="{ name: 'cook', params: { week, slot: ck.slotIndex } }"
                  :data-testid="`cook-now-${ck.slotIndex}`"
                >
                  {{ t('plan.cookNow') }}
                </RouterLink>
              </div>
              <template v-if="cookingOf(b)">
                <button
                  v-if="cancelling !== cookingOf(b)!.slotIndex"
                  type="button"
                  class="ghost danger plan-cancel-open"
                  :data-testid="`cancel-${cookingOf(b)!.slotIndex}`"
                  @click="cancelling = cookingOf(b)!.slotIndex"
                >
                  {{ t('plan.cancel.open') }}
                </button>
                <div
                  v-else
                  class="plan-cancel-box"
                  role="group"
                  :aria-label="t('plan.cancel.open')"
                >
                  <p>
                    {{ b.days.length > 1 && b.days[1]!.date >= today()
                      ? t('plan.cancel.askBatch', { day: weekdayOnly(b.days[0]!.date), title: cookingOf(b)!.title })
                      : t('plan.cancel.ask', { day: weekdayOnly(b.days[0]!.date), title: cookingOf(b)!.title }) }}
                  </p>
                  <p class="hint">
                    {{ t('plan.cancel.hint') }}
                  </p>
                  <div class="actions">
                    <button
                      v-if="b.days.length > 1 && b.days[1]!.date >= today()"
                      type="button"
                      :disabled="cancelBusy"
                      :data-testid="`cancel-next-${cookingOf(b)!.slotIndex}`"
                      @click="cancelCooking(cookingOf(b)!.slotIndex, 'next_day')"
                    >
                      {{ t('plan.cancel.nextDay', { day: weekdayOnly(b.days[1]!.date), n: nextDayPortions(b) }, nextDayPortions(b)) }}
                    </button>
                    <button
                      type="button"
                      class="danger-solid"
                      :disabled="cancelBusy"
                      :data-testid="`cancel-skip-${cookingOf(b)!.slotIndex}`"
                      @click="cancelCooking(cookingOf(b)!.slotIndex, 'skip')"
                    >
                      {{ t(b.days.length > 1 ? 'plan.cancel.skipAll' : 'plan.cancel.skip') }}
                    </button>
                    <button
                      type="button"
                      class="ghost"
                      @click="cancelling = null"
                    >
                      {{ t('plan.cancel.keep') }}
                    </button>
                  </div>
                </div>
              </template>
            </div>
            <div class="plan-row-days">
              <div
                v-for="day in b.days"
                :key="day.date"
                class="plan-day-part"
                :class="{ away: isAway(day) }"
              >
                <p
                  v-if="b.days.length > 1"
                  class="plan-day-head"
                >
                  <strong>{{ weekdayOnly(day.date) }}</strong>
                  <span class="hint">{{ day.eaters ? t('plan.eaters', day.eaters) : t('plan.nobody') }}<template v-if="day.meals[0]"> · {{ t('plan.portions', day.meals[0].portions) }}</template></span>
                </p>
                <p
                  v-if="dayCheck(day.date)"
                  class="hint macro-day"
                  :class="{ 'field-error': !dayCheck(day.date)!.within }"
                  :data-testid="`macro-${day.date}`"
                >
                  {{ splitText(dayCheck(day.date)!, t) }}<template v-if="!dayCheck(day.date)!.within">
                    · {{ issuesText(dayCheck(day.date)!, t) }}
                  </template>
                </p>
                <p
                  v-if="awayNames[day.date]?.length"
                  class="hint"
                >
                  {{ t('plan.awayList', { names: awayNames[day.date]!.join(', ') }) }}
                </p>
                <button
                  v-if="plan.version === latest && day.date >= today() && !day.canceled"
                  type="button"
                  class="ghost"
                  :disabled="busyDay === day.date"
                  :data-testid="`away-${day.date}`"
                  @click="toggleAway(day.date, !isAway(day))"
                >
                  {{ isAway(day) ? t('plan.back') : t('plan.away') }}
                </button>
              </div>
            </div>
          </div>
        </li>
      </ol>
    </component>

    <section
      class="card"
      data-testid="cookings"
    >
      <div class="card-head row">
        <h2>{{ t('plan.cookings') }}</h2>
        <button
          v-if="isManager && plan.version === latest"
          type="button"
          class="secondary"
          data-testid="change-plan"
          @click="editing = !editing"
        >
          {{ t('plan.change') }}
        </button>
      </div>
      <p
        v-if="editing"
        class="hint"
      >
        {{ t('plan.changeHint') }}
      </p>
      <ul class="list">
        <li
          v-for="c in plan.cookings"
          :key="c.slotIndex"
          class="list-row column"
        >
          <div class="cooking-row">
            <div class="list-main">
              <span class="list-title">{{ dayName(c.date) }} · {{ c.title }}</span>
              <span class="list-sub">
                {{ t('plan.servings', c.servings) }}<template v-if="c.covers.length > 1"> · {{ t('plan.covers', { day: weekdayOnly(c.covers[c.covers.length - 1]!) }) }}</template>
                <template v-if="c.devices.length"> · {{ c.devices.map((d) => t(`devices.${d}`)).join(', ') }}</template>
              </span>
            </div>
            <RouterLink
              v-if="!editing"
              class="button secondary"
              :to="{ name: 'cook', params: { week, slot: c.slotIndex } }"
              :data-testid="`cook-${c.slotIndex}`"
            >
              {{ t('plan.cookMode') }}
            </RouterLink>
            <select
              v-else
              v-model="assignment[c.slotIndex]"
              class="compact"
              :aria-label="dayName(c.date)"
            >
              <option
                v-for="o in optionsFor(c)"
                :key="o.dishId"
                :value="o.dishId"
              >
                {{ o.title }}
              </option>
            </select>
          </div>
          <ul
            v-if="c.hints.length && !editing"
            class="hints"
          >
            <li
              v-for="h in c.hints"
              :key="h"
            >
              {{ t(`plan.hints.${h}`) }}
            </li>
          </ul>
        </li>
      </ul>
      <div
        v-if="editing"
        class="actions"
      >
        <button
          type="button"
          data-testid="save-plan"
          @click="saveChange"
        >
          {{ t('plan.save') }}
        </button>
        <button
          type="button"
          class="secondary"
          @click="editing = false; void load()"
        >
          {{ t('editor.cancel') }}
        </button>
      </div>
    </section>

    <section
      v-if="plan.versions.length > 1"
      class="card"
    >
      <div class="card-head">
        <h2>{{ t('plan.versions') }}</h2>
      </div>
      <ul class="list compact-list">
        <li
          v-for="v in plan.versions"
          :key="v.version"
          class="list-row"
        >
          <RouterLink :to="{ name: 'plan-week', params: { week }, query: v.version === latest ? {} : { version: v.version } }">
            {{ t('plan.version', { n: v.version }) }}
          </RouterLink>
          <span class="hint">{{ t(`plan.reasons.${v.reason}`) }} · {{ new Date(v.createdAt).toLocaleString(locale) }}</span>
        </li>
      </ul>
    </section>
  </template>
</template>
