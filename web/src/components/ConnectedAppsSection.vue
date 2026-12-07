<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, call, type ConnectedApp } from '@/api/client'
import { confirmDialog } from '@/composables/dialog'
import { useErrorText } from '@/composables/errors'
import { useSessionStore } from '@/stores/session'

// Apps (ChatGPT, Claude, …) connected through the remote MCP endpoint
// (ADR 0013): the person's own in all households, or all of the current
// household for owners and admins.
const props = defineProps<{ scope: 'me' | 'household' }>()

const { t, d } = useI18n()
const session = useSessionStore()
const errorText = useErrorText()

const apps = ref<ConnectedApp[]>([])
const error = ref('')

function householdName(id: string): string {
  return session.households.find((h) => h.id === id)?.name ?? ''
}

async function load(): Promise<void> {
  error.value = ''
  try {
    if (props.scope === 'me') {
      apps.value = (await call(api.GET('/me/connected-apps'))).items
    } else if (session.current) {
      apps.value = (await call(api.GET('/households/{householdId}/connected-apps', { params: { path: { householdId: session.current.id } } }))).items
    }
  } catch (e) {
    error.value = errorText(e)
  }
}
watch(() => (props.scope === 'household' ? session.current?.id : 'me'), () => void load(), { immediate: true })

async function disconnect(a: ConnectedApp): Promise<void> {
  if (!(await confirmDialog(t('connectedApps.disconnectConfirm', { name: a.clientName }), { confirmLabel: t('connectedApps.disconnect'), danger: true }))) return
  error.value = ''
  try {
    if (props.scope === 'me') {
      await call(api.DELETE('/me/connected-apps/{grantId}', { params: { path: { grantId: a.id } } }))
    } else {
      await call(api.DELETE('/households/{householdId}/connected-apps/{grantId}', {
        params: { path: { householdId: session.current!.id, grantId: a.id } },
      }))
    }
  } catch (e) {
    error.value = errorText(e)
  }
  await load()
}
</script>

<template>
  <section
    class="card"
    data-testid="connected-apps"
  >
    <div class="card-head">
      <h2>{{ t('connectedApps.title') }}</h2>
      <p>{{ scope === 'me' ? t('connectedApps.hintMe') : t('connectedApps.hintHousehold') }}</p>
    </div>
    <p
      v-if="error"
      class="alert error"
      role="alert"
    >
      {{ error }}
    </p>
    <ul
      v-if="apps.length"
      class="list"
    >
      <li
        v-for="a in apps"
        :key="a.id"
        class="list-row"
      >
        <div class="list-main">
          <span class="list-title">{{ a.clientName }}</span>
          <span class="list-sub">
            {{ scope === 'me' ? householdName(a.householdId) : t('connectedApps.forPerson', { name: a.userName }) }}
            · {{ t('connectedApps.since', { time: d(new Date(a.createdAt), 'short') }) }}
            · {{ a.lastUsedAt ? t('integrations.lastUsed', { time: d(new Date(a.lastUsedAt), 'short') }) : t('integrations.neverUsed') }}
          </span>
          <span
            class="chips"
            style="margin-top: 0.4rem"
          >
            <span
              v-for="s in a.scopes"
              :key="s"
              class="badge"
            >{{ t(`scopes.${s}`) }}</span>
          </span>
        </div>
        <div class="list-end">
          <button
            type="button"
            class="ghost danger"
            @click="disconnect(a)"
          >
            {{ t('connectedApps.disconnect') }}
          </button>
        </div>
      </li>
    </ul>
    <p
      v-else
      class="hint"
    >
      {{ t('connectedApps.none') }}
    </p>
  </section>
</template>
