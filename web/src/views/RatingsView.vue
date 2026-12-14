<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, call, type MyPreferences, type MyRatings, type Preference, type RatingTask } from '@/api/client'
import IngredientPicker from '@/components/IngredientPicker.vue'
import { useErrorText } from '@/composables/errors'
import { useCatalogStore } from '@/stores/catalog'
import { useSessionStore } from '@/stores/session'

type Effort = 'easy' | 'normal' | 'too_much'
type Repeat = 'yes' | 'maybe' | 'no'
interface Draft { taste: number; effort: Effort | ''; repeat: Repeat | ''; comment: string }

const { t, locale } = useI18n()
const session = useSessionStore()
const catalog = useCatalogStore()
const errorText = useErrorText()

const ratings = ref<MyRatings | null>(null)
const prefs = ref<MyPreferences | null>(null)
const drafts = ref<Record<string, Draft>>({})
const error = ref('')
const message = ref('')
const newPref = ref({ kind: 'tag' as 'tag' | 'ingredient', key: '', name: '', value: 'like' as 'like' | 'dislike' })

const hh = computed(() => session.current?.id ?? '')
const keyOf = (x: RatingTask) => `${x.week}/${x.slot}`
const EFFORTS: Effort[] = ['easy', 'normal', 'too_much']
const REPEATS: Repeat[] = ['yes', 'maybe', 'no']

async function load(): Promise<void> {
  if (!hh.value) return
  error.value = ''
  try {
    const path = { params: { path: { householdId: hh.value } } }
    const [r, p] = await Promise.all([
      call(api.GET('/households/{householdId}/ratings', path)),
      call(api.GET('/households/{householdId}/preferences', path)),
      catalog.load(hh.value),
    ])
    // Drafts first: the forms render as soon as the list is set.
    for (const x of r.pending) drafts.value[keyOf(x)] ??= { taste: 0, effort: '', repeat: '', comment: '' }
    ratings.value = r
    prefs.value = p
  } catch (e) {
    error.value = errorText(e)
  }
}
watch(hh, () => void load(), { immediate: true })

async function rate(x: RatingTask, skip = false): Promise<void> {
  error.value = ''
  message.value = ''
  const dr = drafts.value[keyOf(x)]!
  try {
    await call(api.PUT('/households/{householdId}/ratings/{week}/{slot}', {
      params: { path: { householdId: hh.value, week: x.week, slot: String(x.slot) } },
      body: skip ? { skip: true } : {
        taste: dr.taste || undefined, effort: dr.effort || undefined, repeat: dr.repeat || undefined, comment: dr.comment.trim() || undefined,
      },
    }))
    message.value = skip ? t('ratings.skipped', { title: x.title }) : t('ratings.saved', { title: x.title })
    await load()
    delete drafts.value[keyOf(x)]
  } catch (e) {
    error.value = errorText(e)
  }
}

function edit(x: RatingTask): void {
  const r = x.rating
  drafts.value[keyOf(x)] = { taste: r?.taste ?? 0, effort: r?.effort ?? '', repeat: r?.repeat ?? '', comment: r?.comment ?? '' }
}

function prefLabel(p: Preference): string {
  if (p.kind === 'ingredient') {
    const ing = catalog.byId.get(p.key)
    return ing ? catalog.name(ing, locale.value) : p.key
  }
  return p.key
}

function affinityLabel(kind: string, key: string): string {
  if (kind === 'ingredient') {
    const ing = catalog.byId.get(key)
    return ing ? catalog.name(ing, locale.value) : key
  }
  if (kind === 'device') return t(`devices.${key}`)
  if (kind === 'effort') return t(`ratings.effort.${key}`)
  return key
}

const notable = computed(() => (prefs.value?.derived ?? []).filter((a) => a.favorite || a.aversion))

async function savePrefs(list: Preference[]): Promise<void> {
  error.value = ''
  try {
    prefs.value = await call(api.PUT('/households/{householdId}/preferences', {
      params: { path: { householdId: hh.value } }, body: { explicit: list },
    }))
  } catch (e) {
    error.value = errorText(e)
  }
}

async function addPref(): Promise<void> {
  const p = newPref.value
  const key = p.kind === 'tag' ? p.key.trim().toLowerCase() : p.key
  if (!key) return
  await savePrefs([...(prefs.value?.explicit ?? []).filter((x) => !(x.kind === p.kind && x.key === key)), { kind: p.kind, key, value: p.value }])
  newPref.value = { kind: p.kind, key: '', name: '', value: p.value }
}

const removePref = (x: Preference) => savePrefs((prefs.value?.explicit ?? []).filter((y) => y !== x))
const dateText = (s?: string) =>
  s ? new Intl.DateTimeFormat(locale.value, { weekday: 'short', day: 'numeric', month: 'short' }).format(new Date(`${s}T12:00:00`)) : ''
</script>

<template>
  <header class="page-head">
    <h1>{{ t('ratings.title') }}</h1>
    <p>{{ t('ratings.subtitle') }}</p>
  </header>
  <p
    v-if="error"
    class="alert error"
    role="alert"
    style="margin-bottom: 1rem"
  >
    {{ error }}
  </p>
  <p
    v-if="message"
    class="alert success"
    role="status"
    style="margin-bottom: 1rem"
  >
    {{ message }}
  </p>

  <template v-if="ratings">
    <section
      class="card"
      data-testid="pending-ratings"
    >
      <div class="card-head">
        <h2>{{ t('ratings.pending') }}</h2>
        <p>{{ t('ratings.pendingHint') }}</p>
      </div>
      <p
        v-if="!ratings.pending.length"
        class="hint"
      >
        {{ t('ratings.nonePending') }}
      </p>
      <template
        v-for="x in ratings.pending"
        :key="keyOf(x)"
      >
        <form
          v-if="drafts[keyOf(x)]"
          class="rating-form"
          data-testid="rating-form"
          @submit.prevent="rate(x)"
        >
          <h3>
            {{ x.title }}
            <small class="hint">{{ dateText(x.date) }}<template v-if="x.covers > 1"> · {{ t('ratings.leftovers', { n: x.covers }) }}</template></small>
          </h3>
          <div class="rating-q">
            <span class="rating-q-label">{{ t('ratings.taste') }}</span>
            <div class="rating-q-answer">
              <div
                class="stars"
                role="group"
                :aria-label="t('ratings.taste')"
              >
                <button
                  v-for="n in 5"
                  :key="n"
                  type="button"
                  :class="{ on: n <= drafts[keyOf(x)]!.taste }"
                  :aria-pressed="drafts[keyOf(x)]!.taste === n"
                  :aria-label="`${t('ratings.stars', { n })}: ${t(`ratings.tasteLevel.${n}`)}`"
                  :data-testid="`taste-${n}`"
                  @click="drafts[keyOf(x)]!.taste = n"
                >
                  {{ n <= drafts[keyOf(x)]!.taste ? '★' : '☆' }}
                </button>
              </div>
              <span
                class="taste-caption"
                aria-live="polite"
              >{{ drafts[keyOf(x)]!.taste ? t(`ratings.tasteLevel.${drafts[keyOf(x)]!.taste}`) : t('ratings.tasteNone') }}</span>
            </div>
          </div>
          <div class="rating-q">
            <span class="rating-q-label">{{ t('ratings.effortLabel') }}<small class="hint">{{ t('ratings.effortHint') }}</small></span>
            <div class="rating-q-answer">
              <div
                class="segmented choice"
                role="group"
                :aria-label="t('ratings.effortLabel')"
              >
                <button
                  v-for="ef in EFFORTS"
                  :key="ef"
                  type="button"
                  :aria-pressed="drafts[keyOf(x)]!.effort === ef"
                  @click="drafts[keyOf(x)]!.effort = drafts[keyOf(x)]!.effort === ef ? '' : ef"
                >
                  {{ t(`ratings.effort.${ef}`) }}
                </button>
              </div>
            </div>
          </div>
          <div class="rating-q">
            <span class="rating-q-label">{{ t('ratings.repeatLabel') }}<small class="hint">{{ t('ratings.repeatHint') }}</small></span>
            <div class="rating-q-answer">
              <div
                class="segmented choice"
                role="group"
                :aria-label="t('ratings.repeatLabel')"
              >
                <button
                  v-for="r in REPEATS"
                  :key="r"
                  type="button"
                  :aria-pressed="drafts[keyOf(x)]!.repeat === r"
                  :data-testid="`repeat-${r}`"
                  @click="drafts[keyOf(x)]!.repeat = drafts[keyOf(x)]!.repeat === r ? '' : r"
                >
                  {{ t(`ratings.repeat.${r}`) }}
                </button>
              </div>
            </div>
          </div>
          <label class="rating-q">
            <span class="rating-q-label">{{ t('ratings.comment') }}</span>
            <input
              v-model="drafts[keyOf(x)]!.comment"
              maxlength="500"
              :placeholder="t('ratings.commentHint')"
            >
          </label>
          <div class="actions">
            <button
              type="submit"
              data-testid="rating-save"
            >
              {{ t('ratings.save') }}
            </button>
            <button
              type="button"
              class="ghost"
              @click="rate(x, true)"
            >
              {{ t('ratings.skip') }}
            </button>
          </div>
        </form>
      </template>
    </section>

    <section
      class="card"
      data-testid="rating-history"
    >
      <div class="card-head">
        <h2>{{ t('ratings.history') }}</h2>
      </div>
      <ul
        v-if="ratings.history.length"
        class="list"
      >
        <li
          v-for="x in ratings.history"
          :key="keyOf(x)"
          class="list-row"
        >
          <div class="list-main">
            <RouterLink
              class="list-title"
              :to="{ name: 'recipe', params: { id: x.recipeId } }"
            >
              {{ x.title }}
            </RouterLink>
            <span class="list-sub">
              {{ dateText(x.date) || x.week }} ·
              <template v-if="x.rating?.skipped">{{ t('ratings.wasSkipped') }}</template>
              <template v-else>
                <span v-if="x.rating?.taste">{{ '★'.repeat(x.rating.taste) }}</span>
                <span v-if="x.rating?.effort"> · {{ t(`ratings.effort.${x.rating.effort}`) }}</span>
                <span v-if="x.rating?.repeat"> · {{ t(`ratings.repeat.${x.rating.repeat}`) }}</span>
                <span v-if="x.rating?.comment"> · „{{ x.rating.comment }}“</span>
              </template>
            </span>
          </div>
          <div class="list-end">
            <button
              v-if="!drafts[keyOf(x)]"
              type="button"
              class="ghost"
              @click="edit(x)"
            >
              {{ t('ratings.change') }}
            </button>
          </div>
          <form
            v-if="drafts[keyOf(x)]"
            class="rating-form inline"
            @submit.prevent="rate(x)"
          >
            <div class="rating-q">
              <span class="rating-q-label">{{ t('ratings.taste') }}</span>
              <div class="rating-q-answer">
                <div
                  class="stars"
                  role="group"
                  :aria-label="t('ratings.taste')"
                >
                  <button
                    v-for="n in 5"
                    :key="n"
                    type="button"
                    :class="{ on: n <= drafts[keyOf(x)]!.taste }"
                    :aria-pressed="drafts[keyOf(x)]!.taste === n"
                    :aria-label="`${t('ratings.stars', { n })}: ${t(`ratings.tasteLevel.${n}`)}`"
                    @click="drafts[keyOf(x)]!.taste = n"
                  >
                    {{ n <= drafts[keyOf(x)]!.taste ? '★' : '☆' }}
                  </button>
                </div>
                <span
                  class="taste-caption"
                  aria-live="polite"
                >{{ drafts[keyOf(x)]!.taste ? t(`ratings.tasteLevel.${drafts[keyOf(x)]!.taste}`) : t('ratings.tasteNone') }}</span>
              </div>
            </div>
            <div class="rating-q">
              <span class="rating-q-label">{{ t('ratings.effortLabel') }}<small class="hint">{{ t('ratings.effortHint') }}</small></span>
              <div class="rating-q-answer">
                <div
                  class="segmented choice"
                  role="group"
                  :aria-label="t('ratings.effortLabel')"
                >
                  <button
                    v-for="ef in EFFORTS"
                    :key="ef"
                    type="button"
                    :aria-pressed="drafts[keyOf(x)]!.effort === ef"
                    @click="drafts[keyOf(x)]!.effort = drafts[keyOf(x)]!.effort === ef ? '' : ef"
                  >
                    {{ t(`ratings.effort.${ef}`) }}
                  </button>
                </div>
              </div>
            </div>
            <div class="rating-q">
              <span class="rating-q-label">{{ t('ratings.repeatLabel') }}<small class="hint">{{ t('ratings.repeatHint') }}</small></span>
              <div class="rating-q-answer">
                <div
                  class="segmented choice"
                  role="group"
                  :aria-label="t('ratings.repeatLabel')"
                >
                  <button
                    v-for="r in REPEATS"
                    :key="r"
                    type="button"
                    :aria-pressed="drafts[keyOf(x)]!.repeat === r"
                    @click="drafts[keyOf(x)]!.repeat = drafts[keyOf(x)]!.repeat === r ? '' : r"
                  >
                    {{ t(`ratings.repeat.${r}`) }}
                  </button>
                </div>
              </div>
            </div>
            <label class="rating-q">
              <span class="rating-q-label">{{ t('ratings.comment') }}</span>
              <input
                v-model="drafts[keyOf(x)]!.comment"
                maxlength="500"
                :placeholder="t('ratings.commentHint')"
              >
            </label>
            <div class="actions">
              <button type="submit">
                {{ t('ratings.save') }}
              </button>
            </div>
          </form>
        </li>
      </ul>
      <p
        v-else
        class="hint"
      >
        {{ t('ratings.noHistory') }}
      </p>
    </section>

    <section
      v-if="prefs"
      class="card"
      data-testid="preferences"
    >
      <div class="card-head">
        <h2>{{ t('ratings.prefsTitle') }}</h2>
        <p>{{ t('ratings.prefsHint') }}</p>
      </div>
      <ul
        v-if="prefs.explicit.length"
        class="chips"
        style="list-style: none; padding: 0; margin: 0 0 0.75rem"
      >
        <li
          v-for="x in prefs.explicit"
          :key="x.kind + x.key"
          class="badge"
          :class="{ accent: x.value === 'like', danger: x.value === 'dislike' }"
        >
          {{ x.value === 'like' ? '♥' : '✕' }} {{ prefLabel(x) }}
          <button
            type="button"
            class="linklike"
            :aria-label="t('ratings.removePref', { name: prefLabel(x) })"
            @click="removePref(x)"
          >
            ×
          </button>
        </li>
      </ul>
      <form
        class="pref-form"
        data-testid="pref-form"
        @submit.prevent="addPref"
      >
        <select
          v-model="newPref.value"
          :aria-label="t('ratings.prefValue')"
        >
          <option value="like">
            {{ t('ratings.like') }}
          </option>
          <option value="dislike">
            {{ t('ratings.dislike') }}
          </option>
        </select>
        <select
          v-model="newPref.kind"
          :aria-label="t('ratings.prefKind')"
        >
          <option value="tag">
            {{ t('ratings.kindTag') }}
          </option>
          <option value="ingredient">
            {{ t('ratings.kindIngredient') }}
          </option>
        </select>
        <input
          v-if="newPref.kind === 'tag'"
          v-model="newPref.key"
          maxlength="60"
          :placeholder="t('ratings.tagHint')"
          :aria-label="t('ratings.kindTag')"
          data-testid="pref-tag"
        >
        <IngredientPicker
          v-else
          :name="newPref.name"
          :ingredient-id="newPref.key || undefined"
          :label="t('ratings.kindIngredient')"
          @update="(v) => { newPref.name = v.name; newPref.key = v.ingredientId ?? '' }"
        />
        <button type="submit">
          {{ t('ratings.addPref') }}
        </button>
      </form>
      <h3 class="group-title">
        {{ t('ratings.derived') }}
      </h3>
      <p class="hint">
        {{ t('ratings.derivedHint', { n: prefs.ratings }, prefs.ratings) }}
      </p>
      <ul
        v-if="notable.length"
        class="chips"
        style="list-style: none; padding: 0; margin: 0"
        data-testid="derived"
      >
        <li
          v-for="a in notable"
          :key="a.kind + a.key"
          class="badge"
          :class="{ accent: a.favorite, danger: a.aversion }"
        >
          {{ a.favorite ? '↑' : '↓' }} {{ affinityLabel(a.kind, a.key) }} ({{ a.count }})
        </li>
      </ul>
      <p
        v-else
        class="hint"
      >
        {{ t('ratings.derivedNone') }}
      </p>
    </section>
  </template>
</template>

<style scoped>
.rating-form {
  display: grid;
  gap: 0.9rem;
  padding: 1rem;
  margin-top: 0.75rem;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--surface-2);
}
.rating-form h3 {
  margin: 0;
  display: flex;
  flex-wrap: wrap;
  gap: 0.25rem 0.6rem;
  align-items: baseline;
}
/* The row is a flex row: the edit form takes a line of its own below. */
.rating-form.inline {
  flex: 1 0 100%;
  margin-top: 0;
}
.rating-q {
  display: grid;
  grid-template-columns: minmax(9rem, 14rem) 1fr;
  gap: 0.25rem 1rem;
  align-items: center;
}
.rating-q-label {
  display: grid;
  font-weight: 650;
  font-size: 0.95rem;
}
.rating-q-label .hint {
  font-weight: 400;
  font-size: 0.8rem;
}
.rating-q-answer {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.25rem 0.75rem;
}
.stars {
  display: inline-flex;
  gap: 0.1rem;
}
.stars button {
  border: 0;
  background: none;
  padding: 0 0.15rem;
  font-size: 1.7rem;
  line-height: 1;
  min-width: 2.2rem;
  min-height: 2.4rem;
  color: var(--muted);
  cursor: pointer;
  /* the star glyph sits low in its line box; lift it to the text's middle */
  position: relative;
  top: -0.12em;
}
.stars button.on {
  color: var(--accent);
}
.taste-caption {
  white-space: nowrap;
  color: var(--muted);
  font-size: 0.9rem;
}
.rating-form .segmented {
  background: var(--surface);
}
/* Both questions get the same width; the answers sit left, centered and
   right in it. */
.segmented.choice {
  display: grid;
  grid-template-columns: 1fr auto 1fr;
  width: min(24rem, 100%);
}
.segmented.choice button {
  padding: 0.35rem 0.9rem;
  white-space: nowrap;
}
.segmented.choice button:first-child {
  justify-self: start;
}
.segmented.choice button:last-child {
  justify-self: end;
}
.segmented.choice button[aria-pressed='true'] {
  background: var(--accent);
  color: var(--accent-contrast);
}
@media (max-width: 34rem) {
  .rating-q {
    grid-template-columns: 1fr;
  }
  .rating-form {
    padding: 0.85rem;
  }
  /* Too narrow to center the middle answer exactly: three equal fields. */
  .segmented.choice {
    width: 100%;
    grid-template-columns: repeat(3, minmax(0, 1fr));
  }
  .segmented.choice button,
  .segmented.choice button:first-child,
  .segmented.choice button:last-child {
    justify-self: stretch;
    padding: 0.35rem 0.25rem;
    font-size: 0.8rem;
  }
  .stars button {
    min-width: 2rem;
  }
}
.pref-form {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem;
  align-items: end;
  margin-bottom: 1rem;
}
.pref-form > :deep(*) {
  min-width: 0;
}
.segmented {
  flex-wrap: wrap;
  justify-self: start;
}
</style>
