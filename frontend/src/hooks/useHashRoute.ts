import { useEffect, useState } from 'react'

const readHash = () => window.location.hash.replace(/^#/, '') || '/'

function useHash(): string {
  const [hash, setHash] = useState(readHash)
  useEffect(() => {
    const on = () => setHash(readHash())
    window.addEventListener('hashchange', on)
    return () => window.removeEventListener('hashchange', on)
  }, [])
  return hash
}

/** Current hash route without its query ("/" when empty), e.g. "#/journal?trade=3" → "/journal". */
export function useHashRoute(): string {
  return useHash().split('?')[0] || '/'
}

/** Query parameters of the hash route, e.g. "#/journal?trade=3" → {trade: "3"}. */
export function useHashParams(): URLSearchParams {
  const hash = useHash()
  const i = hash.indexOf('?')
  return new URLSearchParams(i >= 0 ? hash.slice(i + 1) : '')
}

/** Navigates within the dashboard. */
export function navigate(path: string) {
  window.location.hash = path
}
