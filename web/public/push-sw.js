// SPDX-License-Identifier: MPL-2.0
// Web Push handling, imported by the generated service worker. Messages
// carry a title, a short text and an optional link into this app.

self.addEventListener('push', (event) => {
  let data = {}
  try {
    data = event.data ? event.data.json() : {}
  } catch {
    data = { body: event.data ? event.data.text() : '' }
  }
  event.waitUntil(self.registration.showNotification(data.title || 'GoMnom', {
    body: data.body || '',
    tag: data.tag || undefined,
    icon: '/icons/icon-192.png',
    badge: '/icons/icon-192.png',
    data: { url: data.url || '/' },
  }))
})

self.addEventListener('notificationclick', (event) => {
  event.notification.close()
  // Only pages of this app are opened, whatever the message says.
  let target = new URL('/', self.location.origin)
  try {
    const u = new URL(event.notification.data?.url || '/', self.location.origin)
    if (u.origin === self.location.origin) target = u
  } catch {
    // keep the start page
  }
  event.waitUntil((async () => {
    const windows = await self.clients.matchAll({ type: 'window', includeUncontrolled: true })
    for (const w of windows) {
      if (new URL(w.url).origin === self.location.origin) {
        await w.focus()
        return w.navigate(target.href)
      }
    }
    return self.clients.openWindow(target.href)
  })())
})
