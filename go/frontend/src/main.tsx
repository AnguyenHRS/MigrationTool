import React, { useEffect, useState } from 'react'
import { createRoot } from 'react-dom/client'
import AppShell, { type Screen } from './AppShell'
import NextShell from './next/NextShell'
import { App } from './api'
import './styles.css'

// Errors outside a render (event handlers, timers, promises) go to the app log as well.
window.addEventListener('error', (e) => App.LogClientError('window: ' + e.message, String(e.error?.stack ?? '')).catch(() => undefined))
window.addEventListener('unhandledrejection', (e) =>
  App.LogClientError('promise: ' + String(e.reason?.message ?? e.reason), String(e.reason?.stack ?? '')).catch(() => undefined),
)

// Root picks the layout from the saved "New layout" switch (phase 20a). Off, or in the
// assistant's own window, the current shell shows exactly as before.
function Root() {
  const [mode, setMode] = useState<string>()
  const [next, setNext] = useState<boolean>()
  const [open, setOpen] = useState<Screen>() // a current screen asked for from the new layout
  useEffect(() => {
    App.Mode().then(setMode)
    App.NewLayout()
      .then(setNext)
      .catch(() => setNext(false))
  }, [])
  if (mode === undefined || next === undefined) return null
  const choose = (on: boolean, screen?: Screen) => {
    setOpen(screen)
    setNext(on)
    App.SetNewLayout(on).catch((e) => App.LogClientError('layout switch: ' + String(e), '').catch(() => undefined))
  }
  if (mode !== 'assistant' && next) return <NextShell onOldLayout={(s) => choose(false, s)} />
  return <AppShell key={open ?? ''} initial={open} onNewLayout={mode === 'assistant' ? undefined : () => choose(true)} />
}

createRoot(document.getElementById('root')!).render(
  <React.StrictMode>
    <Root />
  </React.StrictMode>,
)
