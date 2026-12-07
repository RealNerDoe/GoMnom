// SPDX-License-Identifier: MPL-2.0
import { ref } from 'vue'
import { ApiError } from '@/api/client'

/** Open state of the confirmation dialog (rendered once in App.vue). */
export const reauthOpen = ref(false)
let resolver: ((ok: boolean) => void) | null = null

/** Asks the user to confirm; resolves true after a successful confirmation. */
export function requestReauth(): Promise<boolean> {
  reauthOpen.value = true
  return new Promise((resolve) => {
    resolver = resolve
  })
}

export function finishReauth(ok: boolean): void {
  reauthOpen.value = false
  resolver?.(ok)
  resolver = null
}

/**
 * Runs a sensitive action. If the server asks for a recent sign-in, the
 * confirmation dialog opens and the action is retried once afterwards.
 * Returns undefined when the user cancels.
 */
export async function withReauth<T>(action: () => Promise<T>): Promise<T | undefined> {
  try {
    return await action()
  } catch (e) {
    if (!(e instanceof ApiError) || e.slug !== 'reauthentication-required') throw e
    if (!(await requestReauth())) return undefined
    return await action()
  }
}
