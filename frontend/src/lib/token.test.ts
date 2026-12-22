import { afterEach, expect, it, vi } from 'vitest'

import { primeSession, resetTokenCache } from './token'

afterEach(() => {
  vi.unstubAllGlobals()
  resetTokenCache()
})

// `make rollback` restores only the server; one from before the rename accepts only the old header.
it('asks for the local token with the new and the old header', async () => {
  const fetch = vi.fn((_url: string, _init?: RequestInit) => Promise.resolve(new Response(JSON.stringify({ token: 't', configured: true }))))
  vi.stubGlobal('fetch', fetch)
  await primeSession()
  expect(fetch.mock.calls[0]?.[1]?.headers).toEqual({ 'X-Gopher-Capital-Dashboard': '1', 'X-MicroTrader-Dashboard': '1' })
})
