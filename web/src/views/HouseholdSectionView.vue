<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { computed, type Component } from 'vue'
import { useI18n } from 'vue-i18n'
import HouseholdNotificationsSection from '@/components/HouseholdNotificationsSection.vue'
import NutritionTargetSection from '@/components/NutritionTargetSection.vue'
import RecommendationsSection from '@/components/RecommendationsSection.vue'
import { useSessionStore } from '@/stores/session'

type Section = 'nutrition' | 'recommendations' | 'notifications'

const props = defineProps<{ section: Section }>()
const { t } = useI18n()
const session = useSessionStore()

const SECTIONS: Record<Section, { component: Component; key: string }> = {
  nutrition: { component: NutritionTargetSection, key: 'nutritionTarget' },
  recommendations: { component: RecommendationsSection, key: 'recommendations' },
  notifications: { component: HouseholdNotificationsSection, key: 'householdNotifications' },
}

const current = computed(() => SECTIONS[props.section])
const canEdit = computed(() => session.current?.role === 'owner' || session.current?.role === 'admin')
</script>

<template>
  <header class="page-head">
    <h1>{{ t(`${current.key}.title`) }}</h1>
    <p>{{ t(`${current.key}.hint`) }}</p>
  </header>
  <p
    v-if="session.current && !canEdit"
    class="alert info"
    style="margin-bottom: 1rem"
  >
    {{ t('household.readOnly') }}
  </p>
  <component
    :is="current.component"
    v-if="session.current"
    :household-id="session.current.id"
    :can-edit="canEdit"
    standalone
  />
</template>
