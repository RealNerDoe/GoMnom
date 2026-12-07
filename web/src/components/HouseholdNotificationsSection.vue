<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, call, type EventSetting, type HouseholdNotifications } from '@/api/client'
import { useErrorText } from '@/composables/errors'

// standalone: the page shows title and hint, so the card leaves them out.
const props = defineProps<{ householdId: string; canEdit: boolean; standalone?: boolean }>()
const { t } = useI18n()
const errorText = useErrorText()

const EVENTS = ['voting.opened', 'voting.reminder', 'runoff.opened', 'plan.published', 'plan.needs_attention', 'generation.failed', 'rating.requested']

const settings = ref<HouseholdNotifications | null>(null)
const events = ref<Record<string, EventSetting>>({})
const etag = ref('')
const error = ref('')
const message = ref('')

async function load(): Promise<void> {
  if (!props.householdId) return
  try {
    const res = await api.GET('/households/{householdId}/notifications', { params: { path: { householdId: props.householdId } } })
    const loaded = await call(Promise.resolve(res))
    etag.value = res.response.headers.get('ETag') ?? ''
    // A plain copy to edit; the loaded state stays untouched until saved.
    events.value = JSON.parse(JSON.stringify(loaded.events)) as Record<string, EventSetting>
    settings.value = loaded
  } catch (e) {
    error.value = errorText(e)
  }
}
watch(() => props.householdId, () => void load(), { immediate: true })

const label = (ev: string) => t(`householdNotifications.events.${ev.replace('.', '_')}`)

async function save(): Promise<void> {
  error.value = ''
  message.value = ''
  try {
    const res = await api.PUT('/households/{householdId}/notifications', {
      params: { path: { householdId: props.householdId }, header: { 'If-Match': etag.value } },
      body: { events: events.value },
    })
    await call(Promise.resolve(res))
    message.value = t('householdNotifications.saved')
    await load()
  } catch (e) {
    error.value = errorText(e)
  }
}
</script>

<template>
  <p
    v-if="!settings && error"
    class="alert error"
    role="alert"
  >
    {{ error }}
  </p>
  <section
    v-if="settings"
    class="card"
    data-testid="household-notifications"
  >
    <div
      v-if="!standalone"
      class="card-head"
    >
      <h2>{{ t('householdNotifications.title') }}</h2>
      <p>{{ t('householdNotifications.hint') }}</p>
    </div>
    <p
      v-if="!settings.linksAvailable"
      class="alert info"
    >
      {{ t('householdNotifications.noLinks') }}
    </p>
    <form @submit.prevent="save">
      <ul class="event-list">
        <li
          v-for="ev in EVENTS"
          :key="ev"
          class="event-row"
          :data-testid="`event-${ev}`"
        >
          <span class="event-name">{{ label(ev) }}</span>
          <label class="event-check">
            <input
              v-model="events[ev]!.push"
              type="checkbox"
              :disabled="!canEdit"
            >
            <span>{{ t('householdNotifications.push') }}</span>
          </label>
          <label class="event-check">
            <input
              v-model="events[ev]!.email"
              type="checkbox"
              :disabled="!canEdit"
            >
            <span>{{ t('householdNotifications.email') }}</span>
          </label>
          <select
            v-model="events[ev]!.audience"
            :disabled="!canEdit"
            :aria-label="`${label(ev)}: ${t('householdNotifications.audience')}`"
          >
            <option value="all">
              {{ t('householdNotifications.all') }}
            </option>
            <option value="managers">
              {{ t('householdNotifications.managers') }}
            </option>
          </select>
        </li>
      </ul>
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
        v-if="canEdit"
        class="actions"
        style="margin-top: 0.75rem"
      >
        <button
          type="submit"
          data-testid="household-notifications-save"
        >
          {{ t('householdNotifications.save') }}
        </button>
      </div>
    </form>
  </section>
</template>

<style scoped>
/* All rows share one column grid (subgrid), so the check boxes line up
   across rows and the audience selects get the same width, right-aligned. */
.event-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto auto auto;
  column-gap: 1.25rem;
}
.event-row {
  display: grid;
  grid-column: 1 / -1;
  grid-template-columns: subgrid;
  row-gap: 0.5rem;
  align-items: center;
  padding: 0.55rem 0;
  border-top: 1px solid var(--border);
}
.event-row:first-child {
  border-top: 0;
}
.event-name {
  padding-right: 1rem; /* keeps the check boxes clear of long event names */
}
.event-row select {
  width: 100%;
}
.event-check {
  display: inline-flex;
  gap: 0.4rem;
  align-items: center;
  font-weight: 400;
}
.event-check input {
  width: 1.1rem;
  height: 1.1rem;
  accent-color: var(--accent);
}
/* Phones: the name, then the two check boxes, then the select in full width
   ("Owner und Admins" does not fit beside the check boxes). */
@media (max-width: 40rem) {
  .event-list {
    grid-template-columns: auto minmax(0, 1fr);
  }
  .event-name,
  .event-row select {
    grid-column: 1 / -1;
  }
  .event-name {
    padding-right: 0;
    font-weight: 600;
  }
}
</style>
