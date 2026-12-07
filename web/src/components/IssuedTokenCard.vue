<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'

const props = defineProps<{ name: string; token: string }>()
const emit = defineEmits<{ done: []; copied: [] }>()
const { t } = useI18n()

const exampleCurl = computed(() => `curl -H "Authorization: Bearer ${props.token}" ${location.origin}/api/v1/service-accounts/me`)

async function copyToken(): Promise<void> {
  await navigator.clipboard.writeText(props.token)
  emit('copied')
}
</script>

<template>
  <section
    class="card"
    data-testid="issued-token"
  >
    <div class="card-head">
      <h2>{{ t('integrations.tokenTitle', { name }) }}</h2>
      <p>{{ t('integrations.tokenHint') }}</p>
    </div>
    <input
      class="mono"
      name="token"
      :value="token"
      readonly
      :aria-label="t('integrations.tokenTitle', { name })"
      @focus="($event.target as HTMLInputElement).select()"
    >
    <p
      class="hint"
      style="margin: 0.75rem 0 0.35rem"
    >
      {{ t('integrations.example') }}
    </p>
    <pre class="code-block">{{ exampleCurl }}</pre>
    <div
      class="actions"
      style="margin-top: 0.75rem"
    >
      <button
        type="button"
        @click="copyToken"
      >
        {{ t('integrations.copy') }}
      </button>
      <button
        type="button"
        class="secondary"
        data-testid="token-done"
        @click="emit('done')"
      >
        {{ t('integrations.done') }}
      </button>
    </div>
  </section>
</template>
