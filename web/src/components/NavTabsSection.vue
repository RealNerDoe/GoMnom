<!-- SPDX-License-Identifier: MPL-2.0 -->
<!--
  Each member arranges the main tabs: order with up/down buttons (works
  with the keyboard and screen readers, unlike drag and drop), hide the
  ones they do not need. The first tab is the start page.
-->
<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, call, type NavTab } from '@/api/client'
import { useErrorText } from '@/composables/errors'
import { DEFAULT_TABS, NAV_TABS } from '@/lib/navTabs'
import { useSessionStore } from '@/stores/session'

const { t } = useI18n()
const errorText = useErrorText()
const session = useSessionStore()

interface Row {
  key: NavTab
  visible: boolean
}

const rows = ref<Row[]>([])
const msg = ref('')
const err = ref('')
const busy = ref(false)

function load(): void {
  const chosen = session.user?.navTabs ?? DEFAULT_TABS
  rows.value = [
    ...chosen.map((key) => ({ key, visible: true })),
    ...DEFAULT_TABS.filter((k) => !chosen.includes(k)).map((key) => ({ key, visible: false })),
  ]
}
watch(() => session.user?.navTabs, load, { immediate: true })

const visibleCount = computed(() => rows.value.filter((r) => r.visible).length)
const label = (key: NavTab): string => t(NAV_TABS[key].label)

function move(i: number, by: -1 | 1): void {
  const j = i + by
  if (j < 0 || j >= rows.value.length) return
  const next = [...rows.value]
  const [moved] = next.splice(i, 1)
  if (moved) next.splice(j, 0, moved)
  rows.value = next
  msg.value = ''
}

function reset(): void {
  rows.value = DEFAULT_TABS.map((key) => ({ key, visible: true }))
  msg.value = ''
}

async function save(): Promise<void> {
  msg.value = ''
  err.value = ''
  busy.value = true
  try {
    const navTabs = rows.value.filter((r) => r.visible).map((r) => r.key)
    await call(api.PATCH('/me', { body: { navTabs } }))
    await session.refresh()
    msg.value = t('navTabs.saved', { start: label(navTabs[0] ?? 'overview') })
  } catch (e) {
    err.value = errorText(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <section
    class="card"
    data-testid="nav-tabs"
  >
    <div class="card-head">
      <h2>{{ t('navTabs.title') }}</h2>
    </div>
    <p class="muted">
      {{ t('navTabs.hint') }}
    </p>
    <ol class="tab-order">
      <li
        v-for="(r, i) in rows"
        :key="r.key"
        :class="{ hidden: !r.visible }"
      >
        <label class="check-row">
          <input
            v-model="r.visible"
            type="checkbox"
            :disabled="r.visible && visibleCount === 1"
            @change="msg = ''"
          >
          <span>{{ label(r.key) }}</span>
        </label>
        <small
          v-if="i === 0 && r.visible"
          class="badge"
        >{{ t('navTabs.start') }}</small>
        <span class="tab-order-moves">
          <button
            type="button"
            class="ghost"
            :disabled="i === 0"
            :aria-label="t('navTabs.up', { tab: label(r.key) })"
            @click="move(i, -1)"
          >↑</button>
          <button
            type="button"
            class="ghost"
            :disabled="i === rows.length - 1"
            :aria-label="t('navTabs.down', { tab: label(r.key) })"
            @click="move(i, 1)"
          >↓</button>
        </span>
      </li>
    </ol>
    <p
      v-if="err"
      class="alert error"
      role="alert"
    >
      {{ err }}
    </p>
    <p
      v-if="msg"
      class="alert success"
      role="status"
    >
      {{ msg }}
    </p>
    <div class="actions">
      <button
        type="button"
        :disabled="busy"
        @click="save"
      >
        {{ t('account.save') }}
      </button>
      <button
        type="button"
        class="secondary"
        @click="reset"
      >
        {{ t('navTabs.reset') }}
      </button>
    </div>
  </section>
</template>
