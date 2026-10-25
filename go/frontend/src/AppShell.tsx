import { useEffect, useState } from 'react'
import { App, EventsOn } from './api'
import { ScreenBoundary, Splitter, useStoredSize } from './components'
import Connection from './screens/Connection'
import ValidateScreen from './screens/Validate'
import Mapping from './screens/Mapping'
import Post from './screens/Post'
import Assistant from './screens/Assistant'

// The five screens of the migration, in working order (docs/build-plan.md phase 9). The AI
// assistant (phase 10) is a side panel on every screen, opened from the top right.
const screens = ['Connection', 'Validate XML', 'Mapping', 'Validate with mapping', 'Post'] as const
type Screen = (typeof screens)[number]

export default function AppShell() {
  const [screen, setScreen] = useState<Screen>('Connection')
  const [folder, setFolder] = useState('') // the export folder, shared by validate and post
  const [root, setRoot] = useState('')
  const [loaded, setLoaded] = useState(false)
  const [aiOpen, setAiOpen] = useState(false)
  const [navW, setNavW] = useStoredSize('nav', 220, 160, 400)
  const [aiW, setAiW] = useStoredSize('ai', 520, 320, 1000)
  // A screen hands a question to the assistant (askAI): the panel opens, Assistant asks it.
  useEffect(() => {
    const open = () => setAiOpen(true)
    window.addEventListener('ai-ask', open)
    return () => window.removeEventListener('ai-ask', open)
  }, [])
  // The conversation came back from the assistant's own window (⤓): the panel opens with it.
  useEffect(() => {
    App.AIStartOpen()
      .then((o) => o && setAiOpen(true))
      .catch(() => undefined)
    return EventsOn('ai-handoff', (show: boolean) => show && setAiOpen(true))
  }, [])
  const [mode, setMode] = useState<string>()
  useEffect(() => {
    App.Mode().then(setMode)
    App.Root().then(setRoot)
    App.ExportFolder()
      .then((f) => f && setFolder(f))
      .finally(() => setLoaded(true))
  }, [])
  // The export folder is saved as soon as it is chosen (typing: half a second after the last
  // key), so it is there again on the next start.
  useEffect(() => {
    if (!loaded) return
    const t = setTimeout(() => App.SetExportFolder(folder).catch(() => undefined), 500)
    return () => clearTimeout(t)
  }, [folder, loaded])

  if (mode === undefined) return null
  // `oxi2ohip-ui assistant`: this window shows the assistant only.
  if (mode === 'assistant')
    return (
      <div className="ai-window">
        <ScreenBoundary name="AI assistant">
          <Assistant ownWindow />
        </ScreenBoundary>
      </div>
    )

  return (
    // The AI panel is a column of its own next to the screen (it used to float over it), so
    // the screen shrinks instead of being covered. It never takes more than 60% of the window.
    <div className="shell" style={{ gridTemplateColumns: `${navW}px 6px minmax(0, 1fr)` + (aiOpen ? ` 6px min(${aiW}px, 60vw)` : '') }}>
      <nav className="nav">
        <h1>oxi2ohip</h1>
        {screens.map((s, i) => (
          <button key={s} className={s === screen ? 'active' : ''} onClick={() => setScreen(s)}>
            <span className="n">{i + 1}</span>
            {s}
          </button>
        ))}
        <div className="foot" title="Relative paths start here">
          {root}
        </div>
      </nav>
      <Splitter value={navW} onChange={setNavW} def={220} panel="before" label="Resize the menu" />
      {/* Every screen stays mounted (hidden when not shown), so its results, filters and
          unsaved edits are still there after a visit to another screen. */}
      <main>
        <div hidden={screen !== 'Connection'}>
          <ScreenBoundary name="Connection">
            <Connection />
          </ScreenBoundary>
        </div>
        <div hidden={screen !== 'Validate XML'}>
          <ScreenBoundary name="Validate XML">
            <ValidateScreen online={false} active={screen === 'Validate XML'} folder={folder} setFolder={setFolder} />
          </ScreenBoundary>
        </div>
        <div hidden={screen !== 'Mapping'}>
          <ScreenBoundary name="Mapping">
            <Mapping folder={folder} setFolder={setFolder} />
          </ScreenBoundary>
        </div>
        <div hidden={screen !== 'Validate with mapping'}>
          <ScreenBoundary name="Validate with mapping">
            <ValidateScreen online active={screen === 'Validate with mapping'} folder={folder} setFolder={setFolder} />
          </ScreenBoundary>
        </div>
        <div hidden={screen !== 'Post'}>
          <ScreenBoundary name="Post">
            <Post active={screen === 'Post'} folder={folder} setFolder={setFolder} />
          </ScreenBoundary>
        </div>
      </main>
      {aiOpen && <Splitter value={aiW} onChange={(n) => setAiW(Math.min(n, window.innerWidth * 0.6))} def={520} panel="after" label="Resize the AI assistant" />}
      <button className={'ai-fab' + (aiOpen ? ' on' : '')} onClick={() => setAiOpen(!aiOpen)} title="AI assistant">
        ✦ AI
      </button>
      {/* Mounted once and only hidden, so the conversation survives closing the panel. */}
      <aside className="ai-drawer" hidden={!aiOpen}>
        <ScreenBoundary name="AI assistant">
          <Assistant onClose={() => setAiOpen(false)} onPopOut={() => setAiOpen(false)} />
        </ScreenBoundary>
      </aside>
    </div>
  )
}
