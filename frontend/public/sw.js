// Lets the app open with no signal, so a workout in progress can be picked up
// in a basement gym. It keeps the page and its built files, nothing else: API
// calls always go to the network, so no training data is stored here and
// nothing shown is ever out of date.

const CACHE = 'wt-app'
const BASE = '/workouts/'
const PAGE = BASE + 'index.html'

// keep stores the page and everything it loads, and drops files from builds
// that are gone.
async function keep(response) {
  const html = await response.clone().text()
  const cache = await caches.open(CACHE)
  const files = new Set([...html.matchAll(/(?:src|href)="([^"]*\/assets\/[^"]+)"/g)].map(m => new URL(m[1], self.location.origin + BASE).pathname))
  for (const f of [...files]) {
    if (!await cache.match(f)) {
      const r = await fetch(f)
      if (!r.ok) return // half a build is worse than the old one
      await cache.put(f, r)
    }
    if (f.endsWith('.css')) { // the icon font
      const css = await (await cache.match(f)).text()
      for (const m of css.matchAll(/url\(["']?([^"')?#]+\.woff2)/g)) {
        const font = new URL(m[1], self.location.origin + f).pathname
        files.add(font)
        if (!await cache.match(font)) {
          const r = await fetch(font)
          if (r.ok) await cache.put(font, r)
        }
      }
    }
  }
  await cache.put(PAGE, response)
  for (const req of await cache.keys()) {
    const p = new URL(req.url).pathname
    if (p !== PAGE && !files.has(p)) await cache.delete(req)
  }
}

self.addEventListener('install', (e) => {
  e.waitUntil(fetch(BASE, { cache: 'no-cache' }).then(r => r.ok ? keep(r) : undefined).then(() => self.skipWaiting()))
})
self.addEventListener('activate', (e) => e.waitUntil(self.clients.claim()))

self.addEventListener('fetch', (e) => {
  const url = new URL(e.request.url)
  if (e.request.method !== 'GET' || url.origin !== self.location.origin || !url.pathname.startsWith(BASE)) return
  if (url.pathname.startsWith(BASE + '_api')) return

  if (e.request.mode === 'navigate') {
    // The live page when the network answers promptly, else the kept one.
    const live = fetch(e.request)
    e.waitUntil(live.then(r => r.ok ? keep(r.clone()) : undefined).catch(() => {}))
    const slow = new Promise(resolve => setTimeout(resolve, 4000))
    e.respondWith((async () => {
      const first = await Promise.race([live.catch(() => undefined), slow])
      return first || await caches.match(PAGE) || live
    })())
    return
  }
  if (url.pathname.startsWith(BASE + 'assets/')) { // names change with their content
    e.respondWith(caches.match(e.request, { ignoreSearch: true }).then(hit => hit || fetch(e.request)))
  }
})

// The weekly report is ready (api-go/internal/push.go). The message is empty,
// so what it says is asked for here. Signed out, it still has to say something.
self.addEventListener('push', (e) => {
  const text = fetch(BASE + '_api/report').then(r => r.json()).then(r => r.summary).catch(() => {})
  e.waitUntil(text.then(body => self.registration.showNotification('Your week in training',
    { body: body || 'Your report on last week is ready.', tag: 'report', icon: BASE + 'apple-touch-icon.png' })))
})
self.addEventListener('notificationclick', (e) => {
  e.notification.close()
  const url = BASE + 'report?mine'
  // The window that is open, if it can be steered, else a new one.
  e.waitUntil(self.clients.matchAll({ type: 'window' })
    .then(async ([open]) => (await open.navigate(url)).focus())
    .catch(() => self.clients.openWindow(url)))
})
