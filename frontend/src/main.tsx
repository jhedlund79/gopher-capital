import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'

import App from './App.tsx'
import './index.css'
import { registerServiceWorker } from './lib/pwa'
import { initTheme } from './lib/theme'

// Light, dark or follow the OS (monochrome either way); chosen in the header.
initTheme()
registerServiceWorker()

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <App />
  </StrictMode>,
)
