<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { api, call } from '@/api/client'
import { createHousehold } from '@/composables/households'
import { loadVoteBlockers, type BlockedRecipe } from '@/composables/voteBlockers'
import { weekNumber, weekOf } from '@/lib/weeks'
import { useHouseholdStore } from '@/stores/household'
import { useSessionStore } from '@/stores/session'
import { useSystemStore } from '@/stores/system'

const { t } = useI18n()
const session = useSessionStore()
const household = useHouseholdStore()
const system = useSystemStore()
const router = useRouter()

onMounted(() => {
  void system.load()
})
/** The next published plan's shopping list: a reminder to check the pantry. */
const shopping = ref<{ week: string; open: number } | null>(null)

async function loadShopping(id: string): Promise<void> {
  shopping.value = null
  const thisWeek = weekOf(new Date())
  const cycles = (await call(api.GET('/households/{householdId}/cycles', { params: { path: { householdId: id } } }))).items
  const week = cycles
    .filter((c) => c.status === 'published' && c.week >= thisWeek)
    .map((c) => c.week)
    .sort()[0]
  if (!week) return
  const list = await call(api.GET('/households/{householdId}/shopping/{week}', { params: { path: { householdId: id, week } } }))
  if (session.current?.id !== id) return
  shopping.value = { week, open: list.items.filter((i) => !i.checked && !i.obsolete && i.toBuy !== '0').length }
}

/** Recipes that cannot take part in votes until someone adds what is missing. */
const incomplete = ref<BlockedRecipe[]>([])
/** Own ingredients without nutrition values: missing from every estimate. */
const noNutrition = ref<{ id: string; name: string }[]>([])

async function loadIncomplete(id: string): Promise<void> {
  const b = await loadVoteBlockers(id)
  if (session.current?.id !== id) return
  incomplete.value = [...b.byRecipe.values()].filter((r) => r.kind === 'incomplete').sort((x, y) => x.title.localeCompare(y.title))
}

async function loadNoNutrition(id: string): Promise<void> {
  const [ings, nut] = await Promise.all([
    call(api.GET('/households/{householdId}/ingredients', { params: { path: { householdId: id } } })),
    call(api.GET('/households/{householdId}/nutrition', { params: { path: { householdId: id } } })),
  ])
  if (session.current?.id !== id) return
  const known = new Set(nut.items.map((n) => n.ingredientId))
  noNutrition.value = ings.items
    .filter((i) => !i.builtin && i.purchased && !i.retired && !known.has(i.id))
    .map((i) => ({ id: i.id, name: i.name.de ?? i.name.en ?? i.id }))
    .sort((a, b) => a.name.localeCompare(b.name))
}

watch(
  () => session.current?.id,
  (id) => {
    if (!id) return
    void household.load(id).catch(() => undefined)
    void household.loadMembers(id).catch(() => undefined)
    void loadShopping(id).catch(() => undefined)
    incomplete.value = []
    noNutrition.value = []
    void loadIncomplete(id).catch(() => undefined)
    void loadNoNutrition(id).catch(() => undefined)
  },
  { immediate: true },
)
</script>

<template>
  <header class="page-head">
    <h1>{{ t('home.title', { name: session.user?.displayName ?? '' }) }}</h1>
    <p>{{ t('home.subtitle') }}</p>
  </header>

  <div class="layout-split">
    <div>
      <section
        v-if="incomplete.length || noNutrition.length"
        class="card action-needed"
        data-testid="home-action"
      >
        <div class="card-head">
          <h2>{{ t('home.action.title') }}</h2>
          <p v-if="incomplete.length">
            {{ t('home.action.hint') }}
          </p>
        </div>
        <ul
          v-if="incomplete.length"
          class="action-list"
        >
          <li
            v-for="r in incomplete"
            :key="r.recipeId"
          >
            <RouterLink :to="{ name: 'recipe', params: { id: r.recipeId } }">
              {{ r.title }}
            </RouterLink>
            <span class="badge warn">{{ t('home.action.unmapped', { n: r.unmappedCount }, r.unmappedCount) }}</span>
          </li>
        </ul>
        <template v-if="noNutrition.length">
          <p
            class="hint action-sub"
            data-testid="home-no-nutrition"
          >
            {{ t('home.action.noNutrition') }}
          </p>
          <ul class="action-list">
            <li
              v-for="ing in noNutrition"
              :key="ing.id"
            >
              <RouterLink :to="{ path: '/ingredients', query: { open: ing.id } }">
                {{ ing.name }}
              </RouterLink>
              <span class="badge warn">{{ t('home.action.addNutrition') }}</span>
            </li>
          </ul>
        </template>
      </section>
      <section
        v-if="shopping"
        class="card"
        data-testid="home-shopping"
      >
        <div class="card-head">
          <h2>{{ t('home.shoppingTitle', { n: weekNumber(shopping.week) }) }}</h2>
          <p>{{ t('home.shoppingOpen', { n: shopping.open }) }}</p>
        </div>
        <p>{{ t('home.shoppingHint') }}</p>
        <p class="actions">
          <RouterLink
            class="button"
            :to="{ name: 'shopping-week', params: { week: shopping.week }, query: { check: '1' } }"
          >
            {{ t('pantryCheck.title') }}
          </RouterLink>
          <RouterLink
            class="button secondary"
            :to="{ name: 'shopping-week', params: { week: shopping.week } }"
          >
            {{ t('home.toShopping') }}
          </RouterLink>
        </p>
      </section>
      <section class="card">
        <template v-if="session.current">
          <div class="card-head">
            <h2>{{ session.current.name }}</h2>
            <p>{{ t('home.yourRole', { role: t(`roles.${session.current.role}`) }) }}</p>
          </div>
          <dl
            v-if="household.household?.id === session.current.id"
            class="facts"
          >
            <dt>{{ t('home.members') }}</dt>
            <dd>{{ household.members.length }}</dd>
            <dt>{{ t('home.slots') }}</dt>
            <dd>{{ household.household.profile.slotTemplate.length }}</dd>
            <dt>{{ t('household.timezone') }}</dt>
            <dd>{{ household.household.timezone }}</dd>
          </dl>
          <p style="margin-top: 1rem">
            <RouterLink
              class="button secondary"
              to="/household"
            >
              {{ t('home.open') }}
            </RouterLink>
          </p>
        </template>
        <template v-else>
          <p>{{ t('home.noHousehold') }}</p>
          <p style="margin-top: 1rem">
            <button
              type="button"
              @click="createHousehold(t, session, router)"
            >
              {{ t('home.createHousehold') }}
            </button>
          </p>
        </template>
      </section>
    </div>

    <section
      class="card"
      aria-labelledby="status-heading"
    >
      <div class="card-head">
        <h2 id="status-heading">
          {{ t('home.statusHeading') }}
        </h2>
      </div>
      <p
        v-if="system.loading"
        class="hint"
        aria-live="polite"
      >
        {{ t('home.loading') }}
      </p>
      <div
        v-else-if="system.failed"
        role="alert"
      >
        <p class="hint">
          {{ t('home.error') }}
        </p>
        <button
          type="button"
          class="secondary"
          @click="system.load()"
        >
          {{ t('home.retry') }}
        </button>
      </div>
      <dl
        v-else-if="system.info"
        class="facts"
        data-testid="system-info"
      >
        <dt>{{ t('home.version') }}</dt>
        <dd>{{ system.info.version }}</dd>
        <dt>{{ t('home.apiVersion') }}</dt>
        <dd>{{ system.info.apiVersion }}</dd>
        <dt>{{ t('home.schemaVersion') }}</dt>
        <dd>{{ system.info.schemaVersion }}</dd>
      </dl>
    </section>
  </div>
</template>
