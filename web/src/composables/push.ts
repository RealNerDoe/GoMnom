// SPDX-License-Identifier: MPL-2.0
/**
 * Web Push on this device: subscribe with the instance's VAPID key and
 * register the subscription; forget it on logout so a shared browser
 * does not keep receiving someone else's notifications.
 */
import { api, call, type PushDevice } from '@/api/client'

const DEVICE_KEY = 'gomnom.push.device'

export function pushSupported(): boolean {
  return typeof window !== 'undefined' && 'serviceWorker' in navigator && 'PushManager' in window && 'Notification' in window
}

function keyBytes(base64url: string): Uint8Array<ArrayBuffer> {
  const pad = '='.repeat((4 - (base64url.length % 4)) % 4)
  const raw = atob((base64url + pad).replace(/-/g, '+').replace(/_/g, '/'))
  const out = new Uint8Array(new ArrayBuffer(raw.length))
  for (let i = 0; i < raw.length; i++) out[i] = raw.charCodeAt(i)
  return out
}

/** The ID of this browser's registered device, if any. */
export function thisDeviceId(): string {
  try {
    return localStorage.getItem(DEVICE_KEY) ?? ''
  } catch {
    return ''
  }
}

function remember(id: string): void {
  try {
    if (id) localStorage.setItem(DEVICE_KEY, id)
    else localStorage.removeItem(DEVICE_KEY)
  } catch {
    // only for this page
  }
}

/** A readable name such as "Firefox · Linux". */
export function deviceLabel(ua = navigator.userAgent): string {
  const browser = /Edg\//.test(ua) ? 'Edge' : /Firefox\//.test(ua) ? 'Firefox' : /Chrome\//.test(ua) ? 'Chrome' : /Safari\//.test(ua) ? 'Safari' : 'Browser'
  const os = /Android/.test(ua) ? 'Android' : /iPhone|iPad/.test(ua) ? 'iOS' : /Mac OS X/.test(ua) ? 'macOS' : /Windows/.test(ua) ? 'Windows' : /Linux/.test(ua) ? 'Linux' : ''
  return os ? `${browser} · ${os}` : browser
}

/** Asks for permission, subscribes and registers this device. */
export async function enablePush(vapidKey: string): Promise<PushDevice> {
  if (!pushSupported()) throw new Error('unsupported')
  if ((await Notification.requestPermission()) !== 'granted') throw new Error('denied')
  const reg = await navigator.serviceWorker.ready
  const sub = (await reg.pushManager.getSubscription())
    ?? await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: keyBytes(vapidKey) })
  const json = sub.toJSON()
  const device = await call(api.POST('/me/push-devices', {
    body: { endpoint: sub.endpoint, keys: { p256dh: json.keys?.p256dh ?? '', auth: json.keys?.auth ?? '' }, label: deviceLabel() },
  }))
  remember(device.id)
  return device
}

/** Removes a device; for this browser also the local subscription. */
export async function removeDevice(id: string): Promise<void> {
  await call(api.DELETE('/me/push-devices/{deviceId}', { params: { path: { deviceId: id } } }))
  if (id === thisDeviceId()) await unsubscribeLocal()
}

async function unsubscribeLocal(): Promise<void> {
  remember('')
  if (!pushSupported()) return
  try {
    const reg = await navigator.serviceWorker.getRegistration()
    await (await reg?.pushManager.getSubscription())?.unsubscribe()
  } catch {
    // nothing to undo
  }
}

/** Called before logout: this browser stops receiving the member's messages. */
export async function forgetPush(): Promise<void> {
  const id = thisDeviceId()
  if (!id) return
  try {
    await call(api.DELETE('/me/push-devices/{deviceId}', { params: { path: { deviceId: id } } }))
  } catch {
    // the server forgets expired devices by itself
  }
  await unsubscribeLocal()
}
