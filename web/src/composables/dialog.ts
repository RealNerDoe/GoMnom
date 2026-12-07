// SPDX-License-Identifier: MPL-2.0
/**
 * In-page replacements for window.confirm/prompt, rendered by AppDialog.vue.
 * Native dialogs are avoided: they look foreign and can be misplaced by
 * some window systems.
 */
import { ref } from 'vue'

export interface DialogRequest {
  kind: 'confirm' | 'prompt'
  message: string
  confirmLabel?: string
  danger?: boolean
  value?: string
}

export const dialogRequest = ref<DialogRequest | null>(null)
let resolver: ((value: string | null) => void) | null = null

function open(req: DialogRequest): Promise<string | null> {
  resolver?.(null)
  dialogRequest.value = req
  return new Promise((resolve) => {
    resolver = resolve
  })
}

export function closeDialog(value: string | null): void {
  dialogRequest.value = null
  resolver?.(value)
  resolver = null
}

export async function confirmDialog(message: string, opts: { confirmLabel?: string; danger?: boolean } = {}): Promise<boolean> {
  return (await open({ kind: 'confirm', message, ...opts })) !== null
}

export function promptDialog(message: string, value = '', confirmLabel?: string): Promise<string | null> {
  return open({ kind: 'prompt', message, value, confirmLabel })
}
