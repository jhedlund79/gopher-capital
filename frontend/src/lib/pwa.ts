/** Registers the app-shell service worker in production builds only (the
 * Vite dev server must never be cached). Failures are harmless: the app
 * works without it, just not offline. */
export function registerServiceWorker() {
  if (!import.meta.env.PROD || !('serviceWorker' in navigator)) return
  window.addEventListener('load', () => {
    navigator.serviceWorker.register('/sw.js').catch(() => undefined)
  })
}
