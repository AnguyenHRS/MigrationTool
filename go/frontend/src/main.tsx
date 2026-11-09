import React, { useEffect, useState } from 'react'
import { createRoot } from 'react-dom/client'
import NextShell from './next/NextShell'
import Assistant from './screens/Assistant'
import { ScreenBoundary } from './components'
import { App } from './api'
import './styles.css'

// Errors outside a render (event handlers, timers, promises) go to the app log as well.
window.addEventListener('error', (e) => App.LogClientError('window: ' + e.message, String(e.error?.stack ?? '')).catch(() => undefined))
window.addEventListener('unhandledrejection', (e) =>
  App.LogClientError('promise: ' + String(e.reason?.message ?? e.reason), String(e.reason?.stack ?? '')).catch(() => undefined),
)

// Root shows the hotel workspaces and their steps; `oxi2ohip-ui assistant` (the assistant's own
// window) shows the assistant only.
function Root() {
  const [mode, setMode] = useState<string>()
  useEffect(() => {
    App.Mode().then(setMode)
  }, [])
  if (mode === undefined) return null
  if (mode === 'assistant')
    return (
      <div className="ai-window">
        <ScreenBoundary name="AI assistant">
          <Assistant ownWindow />
        </ScreenBoundary>
      </div>
    )
  return <NextShell />
}

createRoot(document.getElementById('root')!).render(
  <React.StrictMode>
    <Root />
  </React.StrictMode>,
)
