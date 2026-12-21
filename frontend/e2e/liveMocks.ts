import type { Page } from '@playwright/test'

import { leaderboardFixture } from '../src/test/leaderboard'

/** Fixtures for the live-events and AI leaderboard endpoints, or undefined. */
export function liveFixture(p: string): unknown {
  if (p === '/ai/leaderboard') return leaderboardFixture()
  return undefined
}

/** Replaces EventSource with one that connects and says hello, so the
 * header shows the Live indicator without a real stream. */
export async function mockLiveEvents(page: Page) {
  await page.addInitScript(() => {
    class MockEventSource extends EventTarget {
      onerror: (() => void) | null = null
      readyState = 1
      constructor(public url: string) {
        super()
        setTimeout(() => this.dispatchEvent(new MessageEvent('hello', { data: '{}' })), 50)
      }
      close() {
        this.readyState = 2
      }
    }
    Object.defineProperty(window, 'EventSource', { value: MockEventSource, configurable: true })
  })
}
