/** Browser notifications for alerts (opt-in, remembered per browser). */
export const BROWSER_NOTIFY_KEY = 'gopher-capital.browserNotify'
export const LAST_ALERT_KEY = 'gopher-capital.lastAlertSeen'

export const browserNotifySupported = () => typeof window !== 'undefined' && 'Notification' in window

export function browserNotifyEnabled(): boolean {
  return browserNotifySupported() && localStorage.getItem(BROWSER_NOTIFY_KEY) === '1' && Notification.permission === 'granted'
}

/** Asks for permission and remembers the choice. Returns whether it is on. */
export async function enableBrowserNotify(on: boolean): Promise<boolean> {
  if (!on) {
    localStorage.removeItem(BROWSER_NOTIFY_KEY)
    return false
  }
  if (!browserNotifySupported()) return false
  const perm = Notification.permission === 'default' ? await Notification.requestPermission() : Notification.permission
  if (perm !== 'granted') return false
  localStorage.setItem(BROWSER_NOTIFY_KEY, '1')
  return true
}
