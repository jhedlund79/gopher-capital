import { defineConfig, devices } from '@playwright/test'

// UI smoke tests against the Vite dev server with a mocked API (e2e/mockApi.ts).
export default defineConfig({
  testDir: 'e2e',
  timeout: 30_000,
  use: { baseURL: 'http://127.0.0.1:5199', trace: 'off' },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'] } }],
  webServer: { command: 'pnpm dev --port 5199 --strictPort', url: 'http://127.0.0.1:5199', reuseExistingServer: true, timeout: 60_000 },
})
