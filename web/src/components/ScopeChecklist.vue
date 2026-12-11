<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { Scope } from '@/api/client'
import { SCOPES } from '@/lib/scopes'

/** The scopes of a service account as checkboxes, for creating and editing. */
const model = defineModel<Scope[]>({ required: true })
const { t } = useI18n()

function toggle(s: Scope): void {
  model.value = model.value.includes(s) ? model.value.filter((x) => x !== s) : [...model.value, s]
}
</script>

<template>
  <fieldset class="plain field">
    <legend class="label">
      {{ t('integrations.scopes') }}
    </legend>
    <div class="scope-grid">
      <label
        v-for="s in SCOPES"
        :key="s"
        class="check-row"
      >
        <input
          type="checkbox"
          name="scopes"
          :value="s"
          :checked="model.includes(s)"
          @change="toggle(s)"
        >
        <span>{{ t(`scopes.${s}`) }}<code class="hint">{{ s }}</code></span>
      </label>
    </div>
  </fieldset>
</template>

<style scoped>
.scope-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(16rem, 1fr));
  gap: 0.5rem 1.5rem;
}
</style>
