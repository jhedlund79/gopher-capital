/* Gopher Capital service worker (generated at build time by pwa.ts).
 *
 * It caches only the app shell: index.html, the hashed JS/CSS bundles, the
 * manifest and icons. API responses (/api/...) are never cached or served
 * from cache: they always go to the network, so the dashboard never shows
 * stale trading data as if it were live. When the server is unreachable the
 * cached shell still loads and shows a "server unreachable" state.
 */
const VERSION = '__VERSION__'
const PRECACHE = __PRECACHE__
const CACHE = `gopher-capital-shell-${VERSION}`

self.addEventListener('install', (event) => {
  event.waitUntil(caches.open(CACHE).then((c) => c.addAll(PRECACHE)).then(() => self.skipWaiting()))
})

self.addEventListener('activate', (event) => {
  event.waitUntil(
    caches
      .keys()
      .then((keys) => Promise.all(keys.filter((k) => k !== CACHE && /^(gopher-capital|microtrader)-shell-/.test(k)).map((k) => caches.delete(k))))
      .then(() => self.clients.claim()),
  )
})

// Browsers refuse a redirected response for a navigation; copy it.
const clean = (r) => (r.redirected ? r.blob().then((b) => new Response(b, { status: r.status, statusText: r.statusText, headers: r.headers })) : r)

self.addEventListener('fetch', (event) => {
  const req = event.request
  const url = new URL(req.url)
  // Network only: anything that is not a same-origin GET, and every API call.
  if (req.method !== 'GET' || url.origin !== self.location.origin || url.pathname === '/api' || url.pathname.startsWith('/api/')) return
  if (req.mode === 'navigate') {
    // Fresh HTML when the server is up; the cached shell when it is not.
    event.respondWith(fetch(req).catch(() => caches.match('/', { cacheName: CACHE }).then((r) => (r ? clean(r) : Response.error()))))
    return
  }
  // Shell files only; anything else goes to the network untouched.
  event.respondWith(caches.match(req, { cacheName: CACHE, ignoreSearch: true }).then((hit) => hit || fetch(req)))
})
