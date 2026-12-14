<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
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
    if (block && cooked && leftovers) block.days.push(day)
    else out.push({ key: day.date, days: [day] })
  }
  return out
})

/** Columns of the day grid right now (auto-fill, so it follows the width). */
const columns = ref(1)
let resize: ResizeObserver | null = null
function watchGrid(el: unknown): void {
  resize?.disconnect()
  if (!(el instanceof HTMLElement)) return
  const measure = () => (columns.value = Math.max(1, getComputedStyle(el).gridTemplateColumns.split(' ').filter(Boolean).length))
  resize = new ResizeObserver(measure)
  resize.observe(el)
  measure()
}
onBeforeUnmount(() => resize?.disconnect())

/**
 * Grid cells: a block that does not fit into the rest of a row breaks at
 * the row end and goes on at the start of the next one, like a multi-day
 * event in a calendar. Open ends are flat and fade. One column: no breaks.
 */
const cells = computed(() => {
  const out: { key: string; block: { key: string; days: PlanDay[] }; days: PlanDay[]; first: boolean; last: boolean }[] = []
  const cols = columns.value
  let pos = 0
  for (const block of blocks.value) {
    let rest = block.days
    while (rest.length) {
      const take = cols === 1 ? rest.length : Math.min(rest.length, cols - pos)
      const days = rest.slice(0, take)
      out.push({ key: days[0]!.date, block, days, first: days[0] === block.days[0], last: take === rest.length })
      rest = rest.slice(take)
      pos = cols === 1 ? 0 : (pos + take) % cols
    }
  }
  return out
})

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

    <ol
      :ref="watchGrid"
      class="plan-days"
      data-testid="plan-days"
    >
      <li
        v-for="c in cells"
        :key="c.key"
        class="card plan-day"
        :class="[{ away: c.block.days.length === 1 && isAway(c.block.days[0]!), batch: c.block.days.length > 1,
                   'open-end': !c.last, 'open-start': !c.first }]"
        :style="c.days.length > 1 ? { gridColumn: `span ${c.days.length}` } : undefined"
        :data-testid="c.block.days.length > 1 && c.first ? 'plan-batch' : undefined"
      >
        <template v-if="c.first">
          <div class="band">
            <h2 class="band-title">
              {{ blockTitle(c.block.days) }}
            </h2>
            <span
              v-if="c.block.days.length === 1"
              class="band-meta"
            >{{ c.block.days[0]!.eaters ? t('plan.eaters', c.block.days[0]!.eaters) : t('plan.nobody') }}</span>
            <span
              v-else
              class="band-meta"
            >{{ blockDates(c.block.days) }}</span>
          </div>
          <ul class="plain-list">
            <li
              v-for="m in c.block.days[0]!.meals"
              :key="m.dishId"
              class="plan-meal"
            >
              <RouterLink :to="{ name: 'recipe', params: { id: m.recipeId }, query: { version: m.recipeVersion } }">
                {{ m.title }}
              </RouterLink>
              <template v-if="c.block.days.length === 1">
                <span class="badge">{{ m.leftover ? t('plan.leftover', { day: weekdayOnly(m.cookedOn) }) : t('plan.cook') }}</span>
                <span class="hint">{{ t('plan.portions', m.portions) }}</span>
              </template>
              <span
                v-else
                class="badge"
              >{{ t('plan.batchSpan', { cook: weekdayOnly(c.block.days[0]!.date), rest: c.block.days.slice(1).map((d) => weekdayOnly(d.date)).join(', ') }) }}</span>
            </li>
          </ul>
        </template>
        <p
          v-else
          class="hint plan-continued"
        >
          {{ t('plan.continued', { title: c.block.days[0]!.meals.map((m) => m.title).join(', ') }) }}
        </p>
        <div
          class="plan-day-parts"
          :style="c.days.length > 1 && columns > 1 ? { gridTemplateColumns: `repeat(${c.days.length}, minmax(0, 1fr))` } : undefined"
        >
          <div
            v-for="day in c.days"
            :key="day.date"
            class="plan-day-part"
            :class="{ away: isAway(day), split: c.block.days.length > 1 }"
          >
            <p
              v-if="c.block.days.length > 1"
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
              v-if="plan.version === latest"
              type="button"
              class="ghost"
              :disabled="busyDay === day.date"
              :data-testid="`away-${day.date}`"
              @click="toggleAway(day.date, !isAway(day))"
            >
              {{ isAway(day) ? t('plan.back') : t(c.block.days.length > 1 ? 'plan.awayOn' : 'plan.away', { day: weekdayOnly(day.date) }) }}
            </button>
          </div>
        </div>
      </li>
    </ol>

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
