<!-- SPDX-License-Identifier: MPL-2.0 -->
<script setup lang="ts">
import { nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { closeDialog, dialogRequest } from '@/composables/dialog'

const { t } = useI18n()
const dialog = ref<HTMLDialogElement | null>(null)
const input = ref<HTMLInputElement | null>(null)
const value = ref('')

watch(dialogRequest, async (req) => {
  if (req) {
    value.value = req.value ?? ''
    if (!dialog.value?.open) dialog.value?.showModal()
    await nextTick()
    if (req.kind === 'prompt') input.value?.select()
  } else {
    dialog.value?.close()
  }
})

function submit(): void {
  if (dialogRequest.value?.kind === 'prompt') closeDialog(value.value.trim() || null)
  else closeDialog('ok')
}
</script>

<template>
  <dialog
    ref="dialog"
    class="dialog"
    data-testid="app-dialog"
    @cancel.prevent="closeDialog(null)"
  >
    <form
      v-if="dialogRequest"
      class="form-grid"
      @submit.prevent="submit"
    >
      <label
        v-if="dialogRequest.kind === 'prompt'"
        class="field"
      >
        <span class="label">{{ dialogRequest.message }}</span>
        <input
          ref="input"
          v-model="value"
          name="dialog-value"
          maxlength="60"
        >
      </label>
      <p v-else>
        {{ dialogRequest.message }}
      </p>
      <div class="actions">
        <button
          type="submit"
          :class="{ 'danger-solid': dialogRequest.danger }"
          :disabled="dialogRequest.kind === 'prompt' && !value.trim()"
        >
          {{ dialogRequest.confirmLabel ?? t('dialog.ok') }}
        </button>
        <button
          type="button"
          class="secondary"
          @click="closeDialog(null)"
        >
          {{ t('dialog.cancel') }}
        </button>
      </div>
    </form>
  </dialog>
</template>
