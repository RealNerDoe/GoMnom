<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, call, type Allergen } from '@/api/client'
import { useErrorText } from '@/composables/errors'
import { useHouseholdStore } from '@/stores/household'
import { useSessionStore } from '@/stores/session'

const { t } = useI18n()
const session = useSessionStore()
const store = useHouseholdStore()
const errorText = useErrorText()

const ALLERGENS: Allergen[] = ['gluten', 'crustaceans', 'eggs', 'fish', 'peanuts', 'soybeans', 'milk', 'nuts', 'celery', 'mustard', 'sesame', 'sulphites', 'lupin', 'molluscs']

const mine = ref<Allergen[]>([])
const error = ref('')
const message = ref('')
const busy = ref(false)

const me = computed(() => store.members.find((m) => m.userId === session.user?.id))

async function load(): Promise<void> {
  if (!session.current) return
  error.value = ''
  try {
    await store.loadMembers(session.current.id)
    mine.value = [...(me.value?.allergens ?? [])]
  } catch (e) {
    error.value = errorText(e)
  }
}
watch(() => session.current?.id, () => void load(), { immediate: true })

function toggle(a: Allergen): void {
  const i = mine.value.indexOf(a)
  if (i >= 0) mine.value.splice(i, 1)
  else mine.value.push(a)
}

async function save(): Promise<void> {
  if (!session.current || !me.value) return
  error.value = ''
  message.value = ''
  busy.value = true
  try {
    await call(api.PATCH('/households/{householdId}/members/{userId}', {
      params: { path: { householdId: session.current.id, userId: me.value.userId } },
      body: { allergens: mine.value },
    }))
    message.value = t('account.saved')
    await load()
  } catch (e) {
    error.value = errorText(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <header class="page-head">
    <h1>{{ t('members.allergens') }}</h1>
    <p>{{ t('allergiesPage.subtitle', { household: session.current?.name ?? '' }) }}</p>
  </header>
  <p
    v-if="!me && error"
    class="alert error"
    role="alert"
  >
    {{ error }}
  </p>
  <section
    v-if="me"
    class="card"
    data-testid="my-allergens"
  >
    <div class="card-head">
      <p>{{ t('members.allergensHint') }}</p>
    </div>
    <div
      class="chips"
      role="group"
      :aria-label="t('members.allergens')"
    >
      <label
        v-for="a in ALLERGENS"
        :key="a"
        class="chip"
      >
        <input
          type="checkbox"
          name="allergens"
          :value="a"
          :checked="mine.includes(a)"
          @change="toggle(a)"
        >
        <span>{{ t(`allergens.${a}`) }}</span>
      </label>
    </div>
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
    <div
      class="actions"
      style="margin-top: 1rem"
    >
      <button
        type="button"
        :disabled="busy"
        data-testid="save-allergens"
        @click="save"
      >
        {{ t('members.saveAllergens') }}
      </button>
    </div>
  </section>
</template>
