// The weekly report's notification on this phone or browser. The server side is
// api-go/internal/push.go, and public/sw.js shows what arrives.
import { api } from './api'

// iPhones and iPads allow it only for an app opened from the Home Screen.
export const canNotify = 'serviceWorker' in navigator && 'PushManager' in window && 'Notification' in window

export async function subscription() {
  const reg = canNotify && await navigator.serviceWorker.getRegistration()
  return reg ? reg.pushManager.getSubscription() : null
}

// turnOn has to run from a tap, and asks before anything else: Safari forgets
// the tap if other work comes first.
export async function turnOn(publicKey) {
  if (await Notification.requestPermission() !== 'granted') {
    throw new Error("Notifications are blocked. Allow them for this app in your phone's or browser's settings.")
  }
  await turnOff() // one for another key would be refused
  const reg = await navigator.serviceWorker.ready
  const sub = await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: publicKey })
  await api.pushSubscribe(sub.endpoint, Intl.DateTimeFormat().resolvedOptions().timeZone)
    .catch(async (e) => { await turnOff(); throw e })
}

// The server is not told: the push service is, and says so at the next message.
export async function turnOff() {
  try { await (await subscription())?.unsubscribe() } catch { /* nothing to turn off */ }
}
