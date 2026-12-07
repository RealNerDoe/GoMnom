<!-- SPDX-License-Identifier: MPL-2.0 -->
<!--
  Household management: the kitchen library (recipes, ingredients, pantry)
  and the household's settings, behind the gear next to the household
  switcher. Every page here belongs to the selected household.
-->
<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { useSessionStore } from '@/stores/session'

const { t } = useI18n()
const session = useSessionStore()
const route = useRoute()
const manager = computed(() => session.current !== null && session.current.role !== 'member')

interface Entry {
  to: string
  label: string
  exact?: boolean
}

const groups = computed<{ title: string; entries: Entry[] }[]>(() => [
  {
    title: t('nav.kitchen'),
    entries: [
      { to: '/recipes', label: t('nav.recipes') },
      { to: '/ingredients', label: t('nav.catalog') },
      { to: '/pantry', label: t('nav.pantry') },
    ],
  },
  {
    title: t('nav.householdGroup'),
    entries: [
      { to: '/household', label: t('nav.settings'), exact: true },
      { to: '/household/members', label: t('nav.members') },
      { to: '/household/nutrition', label: t('nutritionTarget.title') },
      { to: '/household/recommendations', label: t('recommendations.title') },
      { to: '/household/notifications', label: t('householdNotifications.title') },
      { to: '/household/ai', label: t('nav.ai') },
      ...(manager.value
        ? [
            { to: '/household/integrations', label: t('nav.integrations') },
            { to: '/household/activity', label: t('nav.audit') },
          ]
        : []),
    ],
  },
])

/** Sub-pages (a recipe, its editor) keep their section highlighted. */
function active(e: Entry): boolean {
  return route.path === e.to || (!e.exact && route.path.startsWith(`${e.to}/`))
}
</script>

<template>
  <div class="manage">
    <nav
      class="manage-nav"
      :aria-label="t('nav.manage')"
      data-testid="manage-nav"
    >
      <div
        v-for="g in groups"
        :key="g.title"
        class="manage-group"
      >
        <p class="manage-group-title">
          {{ g.title }}
        </p>
        <ul>
          <li
            v-for="e in g.entries"
            :key="e.to"
          >
            <RouterLink
              :to="e.to"
              :class="{ 'is-active': active(e) }"
            >
              {{ e.label }}
            </RouterLink>
          </li>
        </ul>
      </div>
    </nav>
    <div class="manage-content">
      <RouterView />
    </div>
  </div>
</template>
