import React from 'react'
import { createRoot } from 'react-dom/client'
import AppShell from './AppShell'
import { App } from './api'
import './styles.css'

// Errors outside a render (event handlers, timers, promises) go to the app log as well.
window.addEventListener('error', (e) => App.LogClientError('window: ' + e.message, String(e.error?.stack ?? '')).catch(() => undefined))
window.addEventListener('unhandledrejection', (e) =>
  App.LogClientError('promise: ' + String(e.reason?.message ?? e.reason), String(e.reason?.stack ?? '')).catch(() => undefined),
)

createRoot(document.getElementById('root')!).render(
  <React.StrictMode>
    <AppShell />
  </React.StrictMode>,
)
