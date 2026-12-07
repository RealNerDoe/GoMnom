// SPDX-License-Identifier: MPL-2.0
import { ref } from 'vue'

/** True when a new app version took over while the user was working. */
export const updateReady = ref(false)

const startedAt = Date.now()
const SILENT_RELOAD_MS = 8000

/**
 * A new service worker activates right away (skipWaiting, clientsClaim), but
 * the page that is open still runs the old code. Shortly after loading,
 * reload silently so a new route or API change is used at once; later, ask
 * the user, so typed input is never lost.
 */
export function watchForUpdates(): void {
  if (typeof navigator === 'undefined' || !('serviceWorker' in navigator)) return
  const hadController = !!navigator.serviceWorker.controller
  navigator.serviceWorker.addEventListener('controllerchange', () => {
    if (!hadController) return // first install, nothing outdated is running
    if (Date.now() - startedAt < SILENT_RELOAD_MS) window.location.reload()
    else updateReady.value = true
  })
}
