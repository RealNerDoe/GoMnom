<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { explain } from '@/lib/explain'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { api, call, ApiError, type CookingClass, type Cycle, type CycleSummary, type Proposal, type RecipeSummary, type Vote } from '@/api/client'
import { confirmDialog, promptDialog } from '@/composables/dialog'
import { useErrorText } from '@/composables/errors'
import { addWeeks, isoWeekMonday, weekNumber } from '@/lib/weeks'
import { useSessionStore } from '@/stores/session'

const VOTES: Vote[] = ['love', 'like', 'neutral', 'dislike', 'veto']
const ICONS: Record<Vote, string> = { love: '♥', like: '👍', neutral: '–', dislike: '👎', veto: '⛔' }
const CLASSES: CookingClass[] = ['single', 'batch']

const { t, locale } = useI18n()
const route = useRoute()
const router = useRouter()
const session = useSessionStore()
const errorText = useErrorText()

const cycle = ref<Cycle | null>(null)
const history = ref<CycleSummary[]>([])
const error = ref('')
const pending = ref<Record<string, Vote | ''>>({})
// "✓ saved" shows briefly where the vote or pick was made, not at the bottom.
const savedFor = ref('')
let savedTimer: ReturnType<typeof setTimeout> | undefined
function flashSaved(key: string): void {
  savedFor.value = key
  clearTimeout(savedTimer)
  savedTimer = setTimeout(() => (savedFor.value = ''), 2500)
}
const picks = ref<Record<string, string[]>>({})

const isManager = computed(() => session.current?.role === 'owner' || session.current?.role === 'admin')
const hh = computed(() => session.current?.id ?? '')
const weekParam = computed(() => (typeof route.params.week === 'string' ? route.params.week : ''))

function setCycle(c: Cycle): void {
  cycle.value = c
  picks.value = Object.fromEntries(c.runoffs.map((r) => [r.class, [...r.myPicks]]))
}

async function load(): Promise<void> {
  if (!hh.value) return
  error.value = ''
  try {
    const c = weekParam.value
      ? await call(api.GET('/households/{householdId}/cycles/{week}', { params: { path: { householdId: hh.value, week: weekParam.value } } }))
      : await call(api.GET('/households/{householdId}/cycles/current', { params: { path: { householdId: hh.value } } }))
    setCycle(c)
    history.value = (await call(api.GET('/households/{householdId}/cycles', { params: { path: { householdId: hh.value } } }))).items
  } catch (e) {
    error.value = errorText(e)
  }
}
watch([hh, weekParam], () => void load(), { immediate: true })

const weekLabel = computed(() => (cycle.value ? t('vote.week', { n: weekNumber(cycle.value.week) }) : ''))
const range = computed(() => {
  if (!cycle.value) return ''
  const monday = isoWeekMonday(cycle.value.week)
  const sunday = new Date(monday)
  sunday.setDate(monday.getDate() + 6)
  const fmt = new Intl.DateTimeFormat(locale.value, { day: 'numeric', month: 'long' })
  return t('vote.range', { from: fmt.format(monday), to: fmt.format(sunday) })
})
const when = (iso?: string) => (iso ? new Intl.DateTimeFormat(locale.value, { weekday: 'long', day: 'numeric', month: 'long', hour: '2-digit', minute: '2-digit' }).format(new Date(iso)) : '')

const byClass = (c: CookingClass) => (cycle.value?.proposals ?? []).filter((p) => p.class === c)
const vetosLeft = computed(() => (cycle.value ? cycle.value.vetoBudget - cycle.value.vetosUsed : 0))
const canVote = computed(() => cycle.value?.status === 'voting' && !cycle.value.submitted)
const decided = computed(() => ['published', 'needs_attention', 'runoff'].includes(cycle.value?.status ?? '') && Object.keys(cycle.value?.decisions ?? {}).length > 0)
const proposalById = computed(() => new Map((cycle.value?.proposals ?? []).map((p) => [p.id, p])))

function currentVote(p: Proposal): Vote | '' {
  return pending.value[p.id] ?? p.myVote ?? ''
}

async function vote(p: Proposal, v: Vote): Promise<void> {
  if (!cycle.value) return
  const next = currentVote(p) === v ? '' : v
  pending.value = { ...pending.value, [p.id]: next }
  error.value = ''
  try {
    setCycle(await call(api.PUT('/households/{householdId}/cycles/{week}/votes', {
      params: { path: { householdId: hh.value, week: cycle.value.week } },
      body: { votes: { [p.id]: next } },
    })))
    flashSaved(p.id)
  } catch (e) {
    error.value = errorText(e)
    if (e instanceof ApiError && e.slug === 'voting-closed') await load()
  } finally {
    const rest = { ...pending.value }
    delete rest[p.id]
    pending.value = rest
  }
}

async function setDone(done: boolean): Promise<void> {
  if (!cycle.value) return
  try {
    setCycle(await call(api.PUT('/households/{householdId}/cycles/{week}/submitted', {
      params: { path: { householdId: hh.value, week: cycle.value.week } }, body: { done },
    })))
    // Everyone done closes the vote early; the server needs a moment.
    if (done) setTimeout(() => void load(), 1500)
  } catch (e) {
    error.value = errorText(e)
  }
}

function togglePick(cls: CookingClass, id: string, max: number): void {
  const list = picks.value[cls] ?? []
  picks.value[cls] = list.includes(id) ? list.filter((x) => x !== id) : list.length < max ? [...list, id] : list
}

async function savePicks(cls: CookingClass): Promise<void> {
  if (!cycle.value) return
  try {
    setCycle(await call(api.PUT('/households/{householdId}/cycles/{week}/runoff/{class}', {
      params: { path: { householdId: hh.value, week: cycle.value.week, class: cls } }, body: { picks: picks.value[cls] ?? [] },
    })))
    flashSaved(`runoff:${cls}`)
  } catch (e) {
    error.value = errorText(e)
  }
}

// ---- admin --------------------------------------------------------------
async function admin(fn: () => Promise<Cycle | undefined>): Promise<void> {
  error.value = ''
  try {
    const c = await fn()
    if (c) setCycle(c)
  } catch (e) {
    error.value = errorText(e)
  }
}
const path = () => ({ params: { path: { householdId: hh.value, week: cycle.value!.week } } })

const skip = () =>
  admin(async () => {
    if (!(await confirmDialog(t('vote.skipConfirm', { n: weekNumber(cycle.value!.week) }), { confirmLabel: t('vote.skip'), danger: true }))) return
    return call(api.POST('/households/{householdId}/cycles/{week}/skip', path()))
  })
const cancel = () =>
  admin(async () => {
    if (!(await confirmDialog(t('vote.cancelConfirm'), { confirmLabel: t('vote.cancel'), danger: true }))) return
    return call(api.POST('/households/{householdId}/cycles/{week}/cancel', path()))
  })
const retry = () => admin(() => call(api.POST('/households/{householdId}/cycles/{week}/retry', path())).then((c) => {
  setTimeout(() => void load(), 1500)
  return c
}))
const remove = (p: Proposal) =>
  admin(async () => {
    if (!(await confirmDialog(t('vote.removeConfirm', { title: p.title }), { confirmLabel: t('vote.remove'), danger: true }))) return
    return call(api.POST('/households/{householdId}/cycles/{week}/proposals/{proposalId}/remove', {
      params: { path: { householdId: hh.value, week: cycle.value!.week, proposalId: p.id } }, body: {},
    }))
  })

// Add a recipe: search the archive.
const addClass = ref<CookingClass>('single')
const addQuery = ref('')
const addResults = ref<RecipeSummary[]>([])
let addTimer: ReturnType<typeof setTimeout> | undefined
watch(addQuery, (q) => {
  clearTimeout(addTimer)
  addTimer = setTimeout(async () => {
    if (!q.trim()) {
      addResults.value = []
      return
    }
    addResults.value = (await call(api.GET('/households/{householdId}/recipes', {
      params: { path: { householdId: hh.value }, query: { q, limit: 8, batch: addClass.value === 'batch' || undefined } },
    }))).items
  }, 250)
})
const add = (r: RecipeSummary) =>
  admin(() => call(api.POST('/households/{householdId}/cycles/{week}/proposals', { ...path(), body: { class: addClass.value, recipeId: r.id } })).then((c) => {
    addQuery.value = ''
    return c
  }))

// Override.
const overrideSel = ref<Record<CookingClass, string[]>>({ single: [], batch: [] })
const overrideReason = ref('')
const overrideReady = computed(() =>
  cycle.value !== null && overrideSel.value.single.length === cycle.value.slots.single && overrideSel.value.batch.length === cycle.value.slots.batch && overrideReason.value.trim() !== '',
)
function toggleOverride(cls: CookingClass, id: string): void {
  const list = overrideSel.value[cls]
  overrideSel.value[cls] = list.includes(id) ? list.filter((x) => x !== id) : [...list, id]
}
const override = () =>
  admin(() => call(api.POST('/households/{householdId}/cycles/{week}/override', { ...path(), body: { winners: overrideSel.value, reason: overrideReason.value } })))

async function skipAhead(): Promise<void> {
  const week = await promptDialog(t('vote.skipAhead'), addWeeks(cycle.value!.week, 1), t('vote.skip'))
  if (!week) return
  await admin(() => call(api.POST('/households/{householdId}/cycles/{week}/skip', { params: { path: { householdId: hh.value, week: week.trim() } } })))
  await router.push({ name: 'vote-week', params: { week: week.trim() } })
}
</script>

<template>
  <p
    v-if="error"
    class="alert error"
    role="alert"
  >
    {{ error }}
  </p>

  <template v-if="cycle">
    <header class="page-head with-actions">
      <div>
        <h1>{{ t('vote.title') }} · {{ weekLabel }}</h1>
        <p>
          {{ range }} ·
          <span
            class="badge"
            :class="`status-${cycle.status}`"
            data-testid="cycle-status"
          >{{ t(`vote.status.${cycle.status}`) }}</span>
        </p>
      </div>
      <select
        v-if="history.length > 1"
        class="compact"
        :value="cycle.week"
        :aria-label="t('vote.history')"
        @change="router.push({ name: 'vote-week', params: { week: ($event.target as HTMLSelectElement).value } })"
      >
        <option
          v-for="h in history"
          :key="h.week"
          :value="h.week"
        >
          {{ t('vote.week', { n: weekNumber(h.week) }) }} · {{ t(`vote.status.${h.status}`) }}
        </option>
      </select>
    </header>

    <p
      v-if="cycle.status === 'scheduled' || cycle.status === 'generating'"
      class="alert info"
    >
      {{ t('vote.opensAt', { time: when(cycle.votingOpensAt) }) }}
    </p>
    <p
      v-else-if="cycle.status === 'voting'"
      class="alert info"
    >
      {{ t('vote.closesAt', { time: when(cycle.votingClosesAt) }) }} {{ t('vote.privacy') }}
    </p>
    <p
      v-else-if="cycle.status === 'runoff'"
      class="alert info"
    >
      {{ t('vote.runoffClosesAt', { time: when(cycle.runoffClosesAt) }) }}
    </p>
    <p
      v-else-if="cycle.status === 'skipped'"
      class="alert info"
    >
      {{ t('vote.skippedHint') }}
    </p>
    <p
      v-else-if="cycle.status === 'canceled'"
      class="alert info"
    >
      {{ t('vote.canceledHint') }}
    </p>
    <div
      v-else-if="cycle.status === 'needs_attention'"
      class="alert warn"
      role="status"
      data-testid="attention"
    >
      {{ t(`vote.attention.${cycle.attention}`) }}
      <span v-if="!isManager"> {{ t('vote.attentionMember') }}</span>
    </div>
    <p
      v-if="cycle.fallback"
      class="alert warn"
    >
      {{ t(`vote.fallback.${cycle.fallback}`) }}
    </p>
    <p
      v-if="cycle.closedEarly && cycle.status === 'published'"
      class="hint"
    >
      {{ t('vote.closedEarly') }}
    </p>

    <!-- Runoff -->
    <section
      v-for="r in cycle.runoffs"
      :key="r.class"
      class="card"
      data-testid="runoff"
    >
      <div class="card-head">
        <h2>{{ t('vote.runoffTitle') }}: {{ r.class === 'single' ? t('vote.classSingle') : t('vote.classBatch') }}</h2>
        <p>{{ t('vote.runoffHint', r.pick) }}</p>
      </div>
      <ul class="list">
        <li
          v-for="id in r.fixed"
          :key="id"
          class="list-row"
        >
          <span class="list-main"><span class="list-title">{{ proposalById.get(id)?.title }}</span></span>
          <span class="badge">{{ t('vote.runoffFixed') }}</span>
        </li>
        <li
          v-for="id in r.candidates"
          :key="id"
          class="list-row"
        >
          <label class="check-row">
            <input
              type="checkbox"
              :checked="(picks[r.class] ?? []).includes(id)"
              :disabled="cycle.submitted"
              @change="togglePick(r.class, id, r.pick)"
            >
            <span>{{ proposalById.get(id)?.title }}</span>
          </label>
        </li>
      </ul>
      <div class="actions">
        <button
          type="button"
          class="secondary"
          :disabled="cycle.submitted"
          @click="savePicks(r.class)"
        >
          {{ t('vote.savePicks') }}
        </button>
        <span
          class="saved-flash"
          role="status"
        >{{ savedFor === `runoff:${r.class}` ? `✓ ${t('vote.saved')}` : '' }}</span>
      </div>
    </section>

    <!-- Proposals and results -->
    <section
      v-for="cls in CLASSES"
      v-show="byClass(cls).length"
      :key="cls"
      class="card"
      :data-testid="`class-${cls}`"
    >
      <div class="band">
        <h2 class="band-title">
          {{ cls === 'single' ? t('vote.classSingle') : t('vote.classBatch') }}
        </h2>
        <span class="band-meta">{{ t('vote.classHint', cycle.slots[cls]) }}</span>
      </div>
      <p
        v-if="decided && cycle.decisions[cls]"
        class="hint"
      >
        {{ t(`vote.stage.${cycle.decisions[cls].stage}`) }}
      </p>
      <ul class="proposal-list">
        <li
          v-for="p in byClass(cls)"
          :key="p.id"
          class="proposal"
          :class="{ removed: p.removed, winner: p.winner }"
          data-testid="proposal"
        >
          <div class="proposal-head">
            <RouterLink
              :to="{ name: 'recipe', params: { id: p.recipeId }, query: { version: p.recipeVersion } }"
              class="proposal-title"
            >
              {{ p.title }}
            </RouterLink>
            <span class="chips">
              <span
                v-if="p.marked"
                class="badge"
              >★ {{ t('vote.marked') }}</span>
              <span
                v-if="p.source === 'replacement' || p.source === 'manual'"
                class="badge"
              >{{ t(`vote.${p.source}`) }}</span>
              <span
                v-if="p.removed"
                class="badge warn"
              >{{ t('vote.removed') }}</span>
              <span
                v-if="p.winner"
                class="badge win"
              >✓ {{ t('vote.winner') }}</span>
              <span
                v-if="p.filler"
                class="badge warn"
              >{{ t('vote.filler') }}</span>
              <span
                v-if="cycle.decisions[cls]?.drawn?.includes(p.id)"
                class="badge"
              >🎲 {{ t('vote.drawn') }}</span>
            </span>
            <small
              v-if="p.explanation"
              class="hint explanation"
              data-testid="explanation"
            >{{ t('explain.because', { why: explain(p.explanation, t) }) }}</small>
          </div>

          <div
            v-if="cycle.status === 'voting' && !p.removed"
            class="vote-buttons"
            role="group"
            :aria-label="p.title"
          >
            <button
              v-for="v in VOTES"
              :key="v"
              type="button"
              class="vote-button"
              :class="`v-${v}`"
              :aria-pressed="currentVote(p) === v"
              :disabled="!canVote || (v === 'veto' && vetosLeft <= 0 && currentVote(p) !== 'veto') || pending[p.id] !== undefined"
              :data-vote="v"
              @click="vote(p, v)"
            >
              <span aria-hidden="true">{{ ICONS[v] }}</span>
              {{ t(`vote.votes.${v}`) }}
            </button>
            <button
              v-if="isManager"
              type="button"
              class="ghost icon danger"
              :aria-label="t('vote.remove')"
              @click="remove(p)"
            >
              ×
            </button>
            <span
              class="saved-flash"
              role="status"
              :data-testid="savedFor === p.id ? 'vote-saved' : undefined"
            >{{ savedFor === p.id ? `✓ ${t('vote.saved')}` : '' }}</span>
          </div>

          <div
            v-if="p.score"
            class="score"
          >
            <span>{{ t('vote.sum', { n: p.score.sum }) }}</span>
            <span v-if="p.score.loves">{{ t('vote.loves', p.score.loves) }}</span>
            <span v-if="p.score.dislikes">{{ t('vote.dislikes', { n: p.score.dislikes }) }}</span>
            <span v-if="p.score.missing">{{ t('vote.missing', { n: p.score.missing }) }}</span>
            <span
              v-if="p.score.vetoed"
              class="field-error"
            >⛔ {{ t('vote.vetoed') }}</span>
            <label
              v-if="cycle.status === 'needs_attention' && isManager && !p.removed"
              class="check-row compact-check"
            >
              <input
                type="checkbox"
                :checked="overrideSel[cls].includes(p.id)"
                @change="toggleOverride(cls, p.id)"
              >
              <span>{{ t('vote.winner') }}</span>
            </label>
          </div>
          <label
            v-else-if="cycle.status === 'needs_attention' && isManager && !p.removed"
            class="check-row compact-check"
          >
            <input
              type="checkbox"
              :checked="overrideSel[cls].includes(p.id)"
              @change="toggleOverride(cls, p.id)"
            >
            <span>{{ t('vote.winner') }}</span>
          </label>
        </li>
      </ul>
    </section>
    <p
      v-if="!cycle.proposals.length && cycle.status !== 'skipped' && cycle.status !== 'canceled'"
      class="hint vote-empty"
    >
      {{ t('vote.noProposals') }}
    </p>

    <!-- Done and participation -->
    <section
      v-if="cycle.status === 'voting' || cycle.status === 'runoff'"
      class="card"
      data-testid="participation"
    >
      <div class="card-head row">
        <h2>{{ t('vote.participation') }}</h2>
        <span
          v-if="cycle.status === 'voting'"
          class="hint"
        >{{ t('vote.vetosLeft', vetosLeft) }}</span>
      </div>
      <ul class="facts-list">
        <li
          v-for="m in cycle.participation"
          :key="m.userId"
        >
          <span>{{ m.displayName }}</span>
          <span :class="`part-${m.state}`">
            {{ m.state === 'done' ? '✓ ' + t('vote.stateDone') : m.state === 'voting' ? t('vote.stateVoting') : t('vote.stateNotStarted') }}
          </span>
        </li>
      </ul>
      <p
        v-if="cycle.submitted"
        class="hint"
      >
        {{ t('vote.doneHint') }}
      </p>
      <div class="actions">
        <button
          v-if="!cycle.submitted"
          type="button"
          data-testid="done"
          @click="setDone(true)"
        >
          {{ t('vote.doneButton') }}
        </button>
        <button
          v-else
          type="button"
          class="secondary"
          data-testid="undo-done"
          @click="setDone(false)"
        >
          {{ t('vote.undoDone') }}
        </button>
      </div>
    </section>

    <!-- Admin -->
    <section
      v-if="isManager && ['scheduled', 'generating', 'voting', 'runoff', 'needs_attention'].includes(cycle.status)"
      class="card"
      data-testid="cycle-admin"
    >
      <div class="card-head">
        <h2>{{ t('vote.admin') }}</h2>
      </div>
      <div
        v-if="cycle.status === 'needs_attention' && cycle.attention === 'too-few-recipes'"
        class="actions"
      >
        <button
          type="button"
          @click="retry"
        >
          {{ t('vote.retry') }}
        </button>
        <RouterLink
          class="button secondary"
          to="/recipes"
        >
          {{ t('nav.recipes') }}
        </RouterLink>
      </div>
      <div
        v-if="cycle.status === 'voting' || cycle.status === 'needs_attention'"
        class="stack"
      >
        <h3>{{ t('vote.addProposal') }}</h3>
        <div class="inline-form">
          <select
            v-model="addClass"
            class="compact"
            :aria-label="t('vote.addProposal')"
          >
            <option value="single">
              {{ t('vote.classSingle') }}
            </option>
            <option value="batch">
              {{ t('vote.classBatch') }}
            </option>
          </select>
          <input
            v-model="addQuery"
            type="search"
            :placeholder="t('vote.addHint')"
            data-testid="add-proposal-search"
          >
        </div>
        <ul
          v-if="addResults.length"
          class="list compact-list"
        >
          <li
            v-for="r in addResults"
            :key="r.id"
            class="list-row"
          >
            <span class="list-main">
              {{ r.title }}
              <span
                v-if="!r.inVotes"
                class="badge accent"
              >{{ t('recipes.notInVotes') }}</span>
            </span>
            <button
              type="button"
              class="secondary"
              @click="add(r)"
            >
              {{ t('vote.addProposal') }}
            </button>
          </li>
        </ul>
      </div>
      <div
        v-if="cycle.status === 'needs_attention'"
        class="stack"
        data-testid="override"
      >
        <h3>{{ t('vote.override') }}</h3>
        <p class="hint">
          {{ t('vote.overrideHint', { single: cycle.slots.single, batch: cycle.slots.batch }) }}
        </p>
        <div class="inline-form">
          <input
            v-model="overrideReason"
            maxlength="200"
            :placeholder="t('vote.overrideReason')"
          >
          <button
            type="button"
            :disabled="!overrideReady"
            @click="override"
          >
            {{ t('vote.overrideSubmit') }}
          </button>
        </div>
      </div>
      <div class="actions">
        <button
          v-if="cycle.status === 'voting' || cycle.status === 'runoff'"
          type="button"
          class="ghost danger"
          @click="cancel"
        >
          {{ t('vote.cancel') }}
        </button>
        <button
          type="button"
          class="ghost danger"
          data-testid="skip-week"
          @click="skip"
        >
          {{ t('vote.skip') }}
        </button>
        <button
          type="button"
          class="ghost"
          @click="skipAhead"
        >
          {{ t('vote.skipAhead') }}
        </button>
      </div>
    </section>
  </template>
</template>
