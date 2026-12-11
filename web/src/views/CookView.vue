<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { api, ApiError, call, type PlannedCooking, type Recipe } from '@/api/client'
import { useErrorText } from '@/composables/errors'
import { formatAmount } from '@/lib/amount'
import { useSessionStore } from '@/stores/session'

const { t, locale } = useI18n()
const route = useRoute()
const session = useSessionStore()
const errorText = useErrorText()

const cooking = ref<PlannedCooking | null>(null)
const recipe = ref<Recipe | null>(null)
const step = ref(0)
const error = ref('')
const awake = ref(false)
const cooked = ref(false)
let lock: { release: () => Promise<void> } | null = null

const week = computed(() => String(route.params.week))
const slot = computed(() => Number(route.params.slot))
const steps = computed(() => recipe.value?.content.steps ?? [])
const current = computed(() => steps.value[step.value])

async function load(): Promise<void> {
  const householdId = session.current?.id
  if (!householdId) return
  try {
    const plan = await call(api.GET('/households/{householdId}/plans/{week}', { params: { path: { householdId, week: week.value } } }))
    cooking.value = plan.cookings.find((c) => c.slotIndex === slot.value) ?? null
    if (!cooking.value) return
    // The recipe version that was voted on, scaled to the planned portions.
    recipe.value = await call(api.GET('/households/{householdId}/recipes/{recipeId}/versions/{version}', {
      params: {
        path: { householdId, recipeId: cooking.value.recipeId, version: cooking.value.recipeVersion },
        query: { servings: Math.max(cooking.value.servings, 1) },
      },
    }))
  } catch (e) {
    error.value = errorText(e)
  }
}
watch(() => session.current?.id, () => void load(), { immediate: true })

// Keep the screen on while cooking, where the browser allows it.
onMounted(async () => {
  try {
    const nav = navigator as Navigator & { wakeLock?: { request: (type: 'screen') => Promise<{ release: () => Promise<void> }> } }
    if (nav.wakeLock) {
      lock = await nav.wakeLock.request('screen')
      awake.value = true
    }
  } catch {
    awake.value = false
  }
})
onBeforeUnmount(() => {
  void lock?.release().catch(() => undefined)
})

/** Books the used ingredients out of the pantry; counts once per dish. */
async function markCooked(): Promise<void> {
  const householdId = session.current?.id
  if (!householdId) return
  error.value = ''
  try {
    await call(api.POST('/households/{householdId}/plans/{week}/cookings/{slot}/cooked', {
      params: { path: { householdId, week: week.value, slot: String(slot.value) } },
    }))
    cooked.value = true
  } catch (e) {
    if (e instanceof ApiError && e.status === 409) cooked.value = true
    else error.value = errorText(e)
  }
}

function amount(a: string | undefined, unit: string): string {
  return unit === 'to_taste' ? t('units.to_taste') : `${formatAmount(a, locale.value, unit)} ${t(`units.${unit}`)}`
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
  <article
    v-if="recipe && cooking"
    class="cook"
    data-testid="cook-mode"
  >
    <header class="page-head with-actions">
      <div>
        <h1>{{ recipe.content.title }}</h1>
        <p>
          {{ t('cookmode.for', { n: cooking.servings }) }}<template v-if="awake">
            · {{ t('cookmode.awake') }}
          </template>
        </p>
      </div>
      <RouterLink
        class="button secondary"
        :to="{ name: 'plan-week', params: { week } }"
      >
        {{ t('cookmode.back') }}
      </RouterLink>
    </header>

    <details
      class="card"
      open
    >
      <summary>{{ t('cookmode.ingredients') }}</summary>
      <ul class="ingredients">
        <li
          v-for="(l, i) in recipe.content.ingredients"
          :key="i"
        >
          <span class="amount">{{ amount(l.amount, l.unit) }}</span>
          <!-- The comma sticks to the name, so a wrapped note never starts with it. -->
          <span>{{ l.name }}<span
            v-if="l.note"
            class="hint sep"
          >, </span><small
            v-if="l.note"
            class="hint note"
          >{{ l.note }}</small></span>
        </li>
      </ul>
    </details>

    <section
      v-if="current"
      class="card cook-step"
      aria-live="polite"
    >
      <p class="hint">
        {{ t('cookmode.step', { n: step + 1, total: steps.length }) }}
      </p>
      <p
        class="cook-text"
        data-testid="cook-step"
      >
        {{ current.text }}
      </p>
      <p
        v-if="current.device"
        class="badge device"
      >
        {{ t(`devices.${current.device.kind}`) }}<template v-if="current.device.temperatureC">
          · {{ current.device.temperatureC }} °C
        </template><template v-if="current.device.speed">
          · {{ t('editor.speed') }} {{ current.device.speed }}
        </template><template v-if="current.device.mode">
          · {{ t(`modes.${current.device.mode}`) }}
        </template><template v-if="current.device.seconds">
          · {{ current.device.seconds < 60 ? `${current.device.seconds} s` : `${Math.round(current.device.seconds / 60)} min` }}
        </template>
      </p>
      <div class="actions cook-nav">
        <button
          type="button"
          class="secondary"
          :disabled="step === 0"
          @click="step--"
        >
          {{ t('cookmode.prev') }}
        </button>
        <button
          v-if="step < steps.length - 1"
          type="button"
          data-testid="next-step"
          @click="step++"
        >
          {{ t('cookmode.next') }}
        </button>
        <template v-else>
          <button
            v-if="!cooked"
            type="button"
            data-testid="mark-cooked"
            @click="markCooked"
          >
            {{ t('cookmode.cooked') }}
          </button>
          <RouterLink
            class="button"
            :class="{ secondary: !cooked }"
            :to="{ name: 'plan-week', params: { week } }"
          >
            {{ t('cookmode.done') }}
          </RouterLink>
        </template>
      </div>
      <p
        v-if="cooked"
        class="hint"
        role="status"
      >
        {{ t('cookmode.cookedDone') }}
        <RouterLink
          to="/ratings"
          data-testid="rate-now"
        >
          {{ t('cookmode.rateLater') }}
        </RouterLink>
      </p>
    </section>
  </article>
</template>
