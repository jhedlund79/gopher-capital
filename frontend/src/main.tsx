import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'

import App from './App.tsx'
import './index.css'
import { registerServiceWorker } from './lib/pwa'
import { initTheme } from './lib/theme'
import { primeSession } from './lib/token'

// Light, dark or follow the OS (monochrome either way); chosen in the header.
initTheme()
registerServiceWorker()

// With API_READ_AUTH=true reads need the session cookie the token handshake
// sets, so do that first (a few ms on this computer; never blocks on errors).
void primeSession()
  .catch(() => undefined)
  .finally(() =>
    createRoot(document.getElementById('root')!).render(
      <StrictMode>
        <App />
      </StrictMode>,
    ),
  )
