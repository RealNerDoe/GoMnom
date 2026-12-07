<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, call, type AuditEvent } from '@/api/client'
import { useErrorText } from '@/composables/errors'
import { useSessionStore } from '@/stores/session'

const { t, d } = useI18n()
const session = useSessionStore()
const errorText = useErrorText()

const events = ref<AuditEvent[]>([])
const next = ref<string | undefined>()
const error = ref('')

async function load(cursor?: string): Promise<void> {
  if (!session.current) return
  try {
    const page = await call(api.GET('/households/{householdId}/audit-events', {
      params: { path: { householdId: session.current.id }, query: { limit: 50, cursor } },
    }))
    events.value = cursor ? [...events.value, ...page.items] : page.items
    next.value = page.nextCursor
  } catch (e) {
    error.value = errorText(e)
  }
}
watch(() => session.current?.id, () => load(), { immediate: true })
</script>

<template>
  <header class="page-head">
    <h1>{{ t('audit.title') }}</h1>
    <p>{{ t('audit.hint') }}</p>
  </header>
  <p
    v-if="error"
    class="alert error"
    role="alert"
  >
    {{ error }}
  </p>
  <section class="card">
    <p
      v-if="!events.length && !error"
      class="empty"
    >
      {{ t('audit.empty') }}
    </p>
    <ol class="list">
      <li
        v-for="e in events"
        :key="e.id"
        class="list-row audit-row"
      >
        <div class="list-main">
          <code>{{ e.action }}</code>
          <time :datetime="e.createdAt">{{ d(new Date(e.createdAt), 'short') }}</time>
        </div>
        <span
          v-if="e.result === 'failure'"
          class="badge danger"
        >{{ t('audit.failure') }}</span>
      </li>
    </ol>
    <button
      v-if="next"
      type="button"
      class="secondary"
      style="margin-top: 1rem"
      @click="load(next)"
    >
      {{ t('audit.more') }}
    </button>
  </section>
</template>
