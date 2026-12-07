<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { updateReady } from '@/composables/updates'

const { t } = useI18n()
const online = ref(typeof navigator === 'undefined' ? true : navigator.onLine)

function update(): void {
  online.value = navigator.onLine
}

function reload(): void {
  window.location.reload()
}

onMounted(() => {
  window.addEventListener('online', update)
  window.addEventListener('offline', update)
})
onBeforeUnmount(() => {
  window.removeEventListener('online', update)
  window.removeEventListener('offline', update)
})
</script>

<template>
  <p
    v-if="updateReady"
    class="offline-banner"
    role="status"
  >
    {{ t('update.available') }}
    <button
      type="button"
      class="linklike"
      @click="reload"
    >
      {{ t('update.reload') }}
    </button>
  </p>
  <p
    v-if="!online"
    class="offline-banner"
    role="status"
  >
    {{ t('offline.message') }}
  </p>
</template>
