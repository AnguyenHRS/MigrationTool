import { useEffect, useState } from 'react'
import { App, EventsOn } from './api'
import { ScreenBoundary, Splitter, useStoredSize } from './components'
import Connection from './screens/Connection'
import ValidateScreen from './screens/Validate'
import Mapping from './screens/Mapping'
import Post from './screens/Post'
import Assistant from './screens/Assistant'
import Utility from './screens/Utility'

// The menu (docs/utilities-design.md §1): Connection on top, then two tabs. oxi2ohip holds the
// XML migration screens in working order (phase 9), Utilities the CSV tools (phase 16). The AI
// assistant (phase 10) is a side panel on every screen, opened from the top right.
const migration = ['Validate XML', 'Mapping', 'Validate with mapping', 'Post'] as const
const utilities = ['Guest ledger', 'Deposit ledger', 'AR ledger', 'Out of order / service', 'Room status'] as const
export type Screen = 'Connection' | (typeof migration)[number] | (typeof utilities)[number]
type Group = 'oxi2ohip' | 'utilities'
const groups: { id: Group; title: string; screens: readonly Screen[] }[] = [
  { id: 'oxi2ohip', title: 'oxi2ohip', screens: migration },
  { id: 'utilities', title: 'Utilities', screens: utilities },
]
const tags: Partial<Record<Screen, string>> = { 'Out of order / service': 'OO/OS' }

// initial is the screen to open first (the new layout opens a current screen through it);
// onNewLayout turns the saved "New layout" switch on (phase 20a).
export default function AppShell(props: { initial?: Screen; onNewLayout?: () => void }) {
  const initialGroup = groups.find((g) => g.screens.includes(props.initial!))?.id
  const [screen, setScreen] = useState<Screen>(props.initial ?? 'Connection')
  const [group, setGroup] = useState<Group>(initialGroup ?? 'oxi2ohip')
  // The screen last open in each tab: switching tab goes back to it.
  const [lastIn, setLastIn] = useState<Record<Group, Screen>>({
    oxi2ohip: initialGroup === 'oxi2ohip' ? props.initial! : 'Validate XML',
    utilities: initialGroup === 'utilities' ? props.initial! : 'Room status',
  })
  const open = (s: Screen) => {
    setScreen(s)
    if (s !== 'Connection') setLastIn((l) => ({ ...l, [group]: s }))
  }
  const openTab = (g: Group) => {
    setGroup(g)
    setScreen(lastIn[g])
    App.SetGroup(g).catch(() => undefined)
  }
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
    // A screen opened from the new layout picks its own tab.
    if (initialGroup) App.SetGroup(initialGroup).catch(() => undefined)
    else App.Group().then((g) => setGroup(g === 'utilities' ? 'utilities' : 'oxi2ohip'))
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
        <h1>V5OC</h1>
        <button className={screen === 'Connection' ? 'active' : ''} onClick={() => open('Connection')}>
          Connection
        </button>
        <div className="navtabs" role="tablist" aria-label="Screen group">
          {groups.map((g) => (
            <button key={g.id} role="tab" aria-selected={group === g.id} className={group === g.id ? 'on' : ''} onClick={() => openTab(g.id)}>
              {g.title}
            </button>
          ))}
        </div>
        {groups
          .find((g) => g.id === group)!
          .screens.map((s, i) => (
            <button key={s} className={s === screen ? 'active' : ''} onClick={() => open(s)}>
              {group === 'oxi2ohip' && <span className="n">{i + 1}</span>}
              {s}
              {tags[s] && <span className="ntag">{tags[s]}</span>}
            </button>
          ))}
        {props.onNewLayout && (
          <button className="newlayout" onClick={props.onNewLayout} title="Show the new layout (you can come back any time)">
            Try the new layout
          </button>
        )}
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
        <div hidden={screen !== 'Guest ledger'}>
          <ScreenBoundary name="Guest ledger">
            <Utility
              active={screen === 'Guest ledger'}
              kind="guest-ledger"
              title="Guest ledger"
              intro="Balances of in-house guests per folio window, from the V5 guest-ledger export (CONFIRMATION_NO, FOLIO_VIEW, GUEST_BALANCE, CURRENCY, ROOM, and RESV_NAME_ID when the report has it). A positive balance is posted as a charge with the Migration postings transaction code, a negative one as a payment with the Migration postings payment method, under its cashier. The reservation is found by RESV_NAME_ID, else as the one in house in ROOM; it must be in house. Each posting carries MIG-GL <confirmation>/<window> and is read back."
              columns={{ cloud: 'OPERA Cloud reservation', target: 'Posting' }}
            />
          </ScreenBoundary>
        </div>
        <div hidden={screen !== 'Deposit ledger'}>
          <ScreenBoundary name="Deposit ledger">
            <Utility
              active={screen === 'Deposit ledger'}
              kind="deposit-ledger"
              title="Deposit ledger"
              intro="Deposits already paid on future reservations, from the V5 deposit-ledger export (RESV_NAME_ID, ARRIVAL, CURRENCY, TOTAL_PAID_AMT, PAYMENT_METHOD through PaymentTypesMapping). Each reservation is found in the job store or by PMSID; one not migrated yet waits. A deposit OPERA Cloud already holds is not posted again; a partial one is an error to check by hand. One deposit payment per reservation, read back."
              columns={{ cloud: 'OPERA Cloud reservation', target: 'Deposit' }}
            />
          </ScreenBoundary>
        </div>
        <div hidden={screen !== 'AR ledger'}>
          <ScreenBoundary name="AR ledger">
            <Utility
              active={screen === 'AR ledger'}
              kind="ar-ledger"
              title="AR ledger"
              intro="Open AR invoices from the V5 AR-ledger export (ACCOUNT_NO, INVOICE_NO, TRX_DATE, FOLIO_NO, CURRENCY, OPEN). Each invoice is posted as an old balance of its open amount on the AR account with that number, under the Migration postings cashier; the account's profile and name come from OPERA Cloud. An account not in OPERA Cloud yet waits; an open balance of 0 is skipped. Each old balance carries MIG-AR <invoice> and is read back."
              columns={{ cloud: 'OPERA Cloud AR account', target: 'Old balance' }}
            />
          </ScreenBoundary>
        </div>
        <div hidden={screen !== 'Out of order / service'}>
          <ScreenBoundary name="Out of order / service">
            <Utility
              active={screen === 'Out of order / service'}
              kind="ooo-oos"
              title="Out of order / out of service"
              intro="Room repairs from the V5 OOO/OOS export (ROOM_STATUS OO or OS, REASON_CODE through OutOfOrderReasonsMapping, RETURN_STATUS CL, DI, IP, PU). A range completed in V5 or ended before the business date is left out; one starting earlier starts on the business date. Rooms with the same reason, dates, return status and remarks go in one call; each range is read back."
              columns={{ cloud: 'OPERA Cloud room', target: 'Range' }}
            />
          </ScreenBoundary>
        </div>
        <div hidden={screen !== 'Room status'}>
          <ScreenBoundary name="Room status">
            <Utility
              active={screen === 'Room status'}
              kind="room-status"
              title="Room status"
              intro="Housekeeping status per room from the V5 room-status export (RESORT, ROOM, ROOM_STATUS: CL, DI, IP, PU). Rooms go through RoomsMapping; a room already in its status, or out of order or out of service in OPERA Cloud, is left alone. One call per status, each room read back."
              columns={{ cloud: 'OPERA Cloud room', target: 'Status' }}
            />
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
