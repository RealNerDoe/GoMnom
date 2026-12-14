<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { PlanNutrition } from '@/api/client'
import { MACROS, issuesText } from '@/lib/macros'

const props = defineProps<{ nutrition: PlanNutrition }>()
const { t, locale } = useI18n()

const target = computed(() => props.nutrition.target)
const week = computed(() => props.nutrition.week)
const offDays = computed(() => props.nutrition.days.filter((d) => d.check && !d.check.within).length)

/** Fiber, salt and sugar per portion; checks set to 0 are off and hidden. */
const portionRows = computed(() => {
  const w = week.value
  const tg = target.value
  return [
    { key: 'fiber', actual: w?.fiberPerPortion, limit: tg.fiberPerPortion, bound: '≥' },
    { key: 'salt', actual: w?.saltPerPortion, limit: tg.saltMaxPerPortion, bound: '≤' },
    { key: 'sugar', actual: w?.sugarPerPortion, limit: tg.sugarMaxPerPortion, bound: '≤' },
  ].filter((x) => x.limit > 0)
})

function groupGoal(g: { minDays: number; maxDays: number }): string {
  if (g.minDays > 0 && g.maxDays > 0) return t('nutritionTarget.goalRange', { min: g.minDays, max: g.maxDays })
  return g.minDays > 0 ? t('nutritionTarget.goalMin', { n: g.minDays }) : t('nutritionTarget.goalMax', { n: g.maxDays })
}
</script>

<template>
  <section
    class="card"
    data-testid="plan-nutrition"
  >
    <div class="card-head">
      <h2>{{ t('nutritionTarget.planTitle') }}</h2>
      <p class="hint">
        {{ t('nutritionTarget.coverage', { known: nutrition.knownMeals, all: nutrition.meals }) }}
      </p>
    </div>
    <p
      v-if="!week"
      class="hint"
    >
      {{ t('nutritionTarget.unknownWeek') }}
    </p>
    <template v-else>
      <table class="macro-table">
        <thead>
          <tr>
            <th scope="col" />
            <th scope="col">
              {{ t('nutritionTarget.actual') }}
            </th>
            <th scope="col">
              {{ t('nutritionTarget.target') }}
            </th>
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="m in MACROS"
            :key="m"
          >
            <th scope="row">
              {{ t(`nutritionTarget.macro.${m}`) }}
            </th>
            <td>{{ Math.round(week[m]) }} %</td>
            <td>{{ target[m] }} ± {{ target.weekTolerance }} %</td>
          </tr>
          <tr
            v-for="x in portionRows"
            :key="x.key"
          >
            <th scope="row">
              {{ t(`nutritionTarget.row.${x.key}`) }}
            </th>
            <td>{{ x.actual !== undefined ? `${x.actual.toLocaleString(locale, { maximumFractionDigits: 1 })} g` : '–' }}</td>
            <td>{{ x.bound }} {{ x.limit }} g</td>
          </tr>
        </tbody>
      </table>
      <p
        class="alert"
        :class="week.within ? 'success' : 'warn'"
        data-testid="plan-nutrition-week"
      >
        {{ week.within ? t('nutritionTarget.weekWithin') : t('nutritionTarget.weekOff', { issues: issuesText(week, t) }) }}
      </p>
    </template>
    <template v-if="nutrition.groups.length">
      <h3>{{ t('nutritionTarget.groupsTitle') }}</h3>
      <ul
        class="plain-list"
        data-testid="plan-groups"
      >
        <li
          v-for="g in nutrition.groups"
          :key="g.group"
          :class="{ 'field-error': !g.within }"
        >
          {{ t(`nutritionTarget.groups.${g.group}`) }}: {{ t('nutritionTarget.groupDays', g.days) }} ({{ groupGoal(g) }})<template v-if="!g.within">
            · {{ t('nutritionTarget.notMet') }}
          </template>
        </li>
      </ul>
    </template>
    <p
      v-if="offDays"
      class="hint"
    >
      {{ t('nutritionTarget.daysOff', { n: offDays, tolerance: target.dayTolerance }) }}
    </p>
    <p class="hint">
      {{ t('nutritionTarget.estimate') }}
    </p>
  </section>
</template>

<style scoped>
.macro-table {
  border-collapse: collapse;
  width: 100%;
  font-variant-numeric: tabular-nums;
}
.macro-table th,
.macro-table td {
  text-align: left;
  padding: 0.25rem 0.5rem 0.25rem 0;
}
.macro-table th[scope='row'] {
  font-weight: 400;
}
/* Values never break; on narrow screens the row label wraps instead. */
.macro-table td,
.macro-table th[scope='col'] {
  white-space: nowrap;
  width: 1%;
}
</style>
