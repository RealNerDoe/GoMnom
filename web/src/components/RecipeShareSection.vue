<!-- SPDX-License-Identifier: MPL-2.0 -->
<!-- Share the current version of a recipe with other households (ADR 0015). -->
<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, call, type RecipeShare } from '@/api/client'
import { confirmDialog } from '@/composables/dialog'
import { useErrorText } from '@/composables/errors'

const props = defineProps<{ householdId: string; recipeId: string; hasSource: boolean }>()
const { t, d } = useI18n()
const errorText = useErrorText()

const shares = ref<RecipeShare[]>([])
const days = ref(14)
const includeSource = ref(true)
const link = ref('')
const message = ref('')
const error = ref('')
const busy = ref(false)
const canShareNatively = typeof navigator !== 'undefined' && 'share' in navigator

const path = () => ({ params: { path: { householdId: props.householdId, recipeId: props.recipeId } } })

async function load(): Promise<void> {
  try {
    shares.value = (await call(api.GET('/households/{householdId}/recipes/{recipeId}/shares', path()))).items
  } catch (e) {
    error.value = errorText(e)
  }
}
onMounted(load)

async function create(): Promise<void> {
  busy.value = true
  error.value = ''
  message.value = ''
  try {
    const res = await call(api.POST('/households/{householdId}/recipes/{recipeId}/shares', {
      ...path(),
      body: { expiresInDays: days.value, includeSource: includeSource.value },
    }))
    link.value = res.url
    await load()
  } catch (e) {
    error.value = errorText(e)
  } finally {
    busy.value = false
  }
}

async function copy(): Promise<void> {
  await navigator.clipboard.writeText(link.value)
  message.value = t('security.copied')
}

async function shareNatively(): Promise<void> {
  try {
    await navigator.share({ title: t('share.linkTitle'), url: link.value })
  } catch {
    // cancelled
  }
}

async function revoke(s: RecipeShare): Promise<void> {
  if (!(await confirmDialog(t('share.revokeConfirm'), { confirmLabel: t('share.revoke'), danger: true }))) return
  error.value = ''
  try {
    await call(api.DELETE('/households/{householdId}/recipes/{recipeId}/shares/{shareId}', {
      params: { path: { householdId: props.householdId, recipeId: props.recipeId, shareId: s.id } },
    }))
    link.value = ''
    await load()
  } catch (e) {
    error.value = errorText(e)
  }
}
</script>

<template>
  <section
    class="card"
    data-testid="recipe-share"
  >
    <div class="card-head">
      <h2>{{ t('share.sectionTitle') }}</h2>
      <p>{{ t('share.sectionHint') }}</p>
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
      v-if="link"
      class="form-grid"
      data-testid="share-link"
    >
      <div class="field">
        <label for="share-link">{{ t('share.linkTitle') }}</label>
        <input
          id="share-link"
          :value="link"
          readonly
          @focus="($event.target as HTMLInputElement).select()"
        >
      </div>
      <div class="actions">
        <button
          type="button"
          @click="copy"
        >
          {{ t('share.copyLink') }}
        </button>
        <button
          v-if="canShareNatively"
          type="button"
          class="secondary"
          @click="shareNatively"
        >
          {{ t('share.shareLink') }}
        </button>
        <button
          type="button"
          class="ghost"
          @click="link = ''"
        >
          {{ t('security.done') }}
        </button>
      </div>
    </div>
    <form
      v-else
      class="form-grid"
      novalidate
      @submit.prevent="create"
    >
      <div class="field">
        <label for="share-days">{{ t('share.validFor') }}</label>
        <select
          id="share-days"
          v-model.number="days"
        >
          <option
            v-for="n in [1, 7, 14, 30]"
            :key="n"
            :value="n"
          >
            {{ t('share.days', n) }}
          </option>
        </select>
      </div>
      <label
        v-if="hasSource"
        class="check-row"
      >
        <input
          v-model="includeSource"
          type="checkbox"
        >
        <span>{{ t('share.includeSource') }}</span>
      </label>
      <p class="hint">
        {{ t('share.privacy') }}
      </p>
      <div class="actions">
        <button
          type="submit"
          data-testid="create-share"
          :disabled="busy"
        >
          {{ t('share.create') }}
        </button>
      </div>
    </form>

    <ul
      v-if="shares.length"
      class="list"
      style="margin-top: 1rem"
      data-testid="share-list"
    >
      <li
        v-for="s in shares"
        :key="s.id"
        class="list-row"
      >
        <div class="list-main">
          <span class="list-title">
            {{ t('share.entry', { version: s.version, name: s.createdBy }) }}
            <span
              class="badge"
              :data-status="s.status"
            >{{ t(`share.status.${s.status}`) }}</span>
          </span>
          <span class="list-sub">
            {{ s.closedAt ? t('share.closed', { time: d(new Date(s.closedAt), 'short') }) : t('share.until', { time: d(new Date(s.expiresAt), 'short') }) }}
          </span>
        </div>
        <div
          v-if="s.status === 'open'"
          class="list-end"
        >
          <button
            type="button"
            class="ghost danger"
            @click="revoke(s)"
          >
            {{ t('share.revoke') }}
          </button>
        </div>
      </li>
    </ul>
  </section>
</template>
