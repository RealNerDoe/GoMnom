<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, call } from '@/api/client'
import { confirmDialog } from '@/composables/dialog'
import { useErrorText } from '@/composables/errors'
import { useSessionStore } from '@/stores/session'

const { t, d } = useI18n()
const session = useSessionStore()
const errorText = useErrorText()

const feed = ref<{ tokenHint?: string; createdAt?: string; lastUsedAt?: string } | null>(null)
const url = ref('')
const error = ref('')
const message = ref('')

async function load(): Promise<void> {
  const householdId = session.current?.id
  if (!householdId) return
  try {
    const f = await call(api.GET('/households/{householdId}/calendar-feed', { params: { path: { householdId } } }))
    feed.value = f.active ? f : null
  } catch (e) {
    feed.value = null
    error.value = errorText(e)
  }
}
watch(() => session.current?.id, () => {
  url.value = ''
  void load()
}, { immediate: true })

async function create(): Promise<void> {
  error.value = ''
  try {
    const res = await call(api.POST('/households/{householdId}/calendar-feed', { params: { path: { householdId: session.current!.id } } }))
    url.value = res.url
    await load()
  } catch (e) {
    error.value = errorText(e)
  }
}

async function revoke(): Promise<void> {
  if (!(await confirmDialog(t('calendar.revokeConfirm'), { confirmLabel: t('calendar.revoke'), danger: true }))) return
  try {
    await call(api.DELETE('/households/{householdId}/calendar-feed', { params: { path: { householdId: session.current!.id } } }))
    url.value = ''
    feed.value = null
  } catch (e) {
    error.value = errorText(e)
  }
}

async function copy(): Promise<void> {
  await navigator.clipboard.writeText(url.value)
  message.value = t('calendar.copied')
}
</script>

<template>
  <section
    class="card"
    data-testid="calendar-feed"
  >
    <div class="card-head">
      <h2>
        {{ t('calendar.title') }}<template v-if="session.current">
          · {{ session.current.name }}
        </template>
      </h2>
      <p>{{ t('calendar.hint') }}</p>
    </div>
    <p
      v-if="error"
      class="alert error"
      role="alert"
    >
      {{ error }}
    </p>
    <div
      v-if="url"
      class="field"
    >
      <label for="calendar-url">{{ t('calendar.url') }}</label>
      <input
        id="calendar-url"
        class="mono"
        :value="url"
        readonly
        data-testid="calendar-url"
        @focus="($event.target as HTMLInputElement).select()"
      >
    </div>
    <p
      v-if="feed"
      class="hint"
    >
      {{ t('calendar.active', { hint: feed.tokenHint ?? '', date: d(new Date(feed.createdAt ?? ''), 'short') }) }} ·
      {{ feed.lastUsedAt ? t('calendar.lastUsed', { date: d(new Date(feed.lastUsedAt), 'short') }) : t('calendar.neverUsed') }}
    </p>
    <p
      v-else
      class="hint"
    >
      {{ t('calendar.none') }}
    </p>
    <div class="actions">
      <button
        v-if="url"
        type="button"
        @click="copy"
      >
        {{ t('calendar.copy') }}
      </button>
      <button
        type="button"
        :class="{ secondary: !!feed }"
        data-testid="calendar-create"
        @click="create"
      >
        {{ feed ? t('calendar.rotate') : t('calendar.create') }}
      </button>
      <button
        v-if="feed"
        type="button"
        class="ghost danger"
        @click="revoke"
      >
        {{ t('calendar.revoke') }}
      </button>
      <span
        v-if="message"
        class="hint"
        role="status"
      >{{ message }}</span>
    </div>
  </section>
</template>
