// The new layout's shell (phase 20a, decisions.md 2026-11-06), shown while the saved "New layout"
// switch is on: header with the environment badge, hotel bar, step bar, the screen with its help
// card, and the AI assistant as a side panel. Steps 1-5 (20c, 20d), the Post migration tab
// (20e), Reservation tracking (20f), Availability balance (20g) and Step 6 Verify with the
// completion gate (20h) are built. Since 20h the new layout is the default.
import { useEffect, useState } from 'react'
import { App, EventsOn } from '../api'
import type { ui } from '../wailsjs/go/models'
import { ScreenBoundary, Splitter, useStoredSize } from '../components'
import Assistant from '../screens/Assistant'
import type { Screen } from '../AppShell'
import { HotelBar, Pill, StepBar, hotelTabs, type HotelTab, type Step } from './parts'
import { AddHotel, Credentials, Home, SystemBadge } from './Hotels'
import { useMigration } from './steps/migration'
import Connect from './steps/Connect'
import Check from './steps/Check'
import MapStep, { mapNote } from './steps/Map'
import Review from './steps/Review'
import PostStep from './steps/Post'
import Verify, { type VerifyLink } from './steps/Verify'
import Overview from './post/Overview'
import UtilityStep from './post/UtilityStep'
import Tracking, { type Link } from './tracking/Tracking'
import Availability from './availability/Availability'
import { utilityList } from '../utilities'
import './fonts'
import './next.css'

interface Page {
  title: string
  text: string
  help: string
  phase: string // the phase that builds it
  old: Screen // the current screen that does the job meanwhile
}

// View is the hotel-level place: Home (hotel cards), Add hotel, or one hotel's screens.
type View = 'home' | 'add' | 'hotel'

const steps: Page[] = [
  {
    title: 'Connect to OPERA Cloud',
    text: 'Check that the tool can reach the hotel in OPERA Cloud. Nothing is sent yet.',
    help: 'Test the link to the hotel in OPERA Cloud. The green UAT badge means you are on the test system; production shows a red badge. More options holds the posting settings (cashier, payment methods, transaction code, day-use rate), the card-number switch (behind the day code) and the old tool database. Hover a button to see what it does.',
    phase: '20c',
    old: 'Connection',
  },
  {
    title: 'Check the V5 files',
    text: 'Read the V5 export and list what would stop a record.',
    help: 'Check offline first (the files alone, no cloud call), then online (the mapping and the OPERA Cloud lists, read-only). The online check sorts each file: move Failed and Ignore files out, or tick Post all files to keep them. Explain asks the AI assistant about a problem. A clean online check opens the first half of the Post gate.',
    phase: '20c',
    old: 'Validate XML',
  },
  {
    title: 'Map the codes',
    text: 'Pick the OPERA Cloud code for each V5 code.',
    help: 'Pick the OPERA Cloud code for each V5 code: by V5 code, by cloud code or as pairs. Load V5 codes from the export to see what this export needs. Use Excel to let the hotel fill the codes, then read it back. Validate checks every file against the OPERA Cloud lists; check the files again afterwards.',
    phase: '20c',
    old: 'Mapping',
  },
  {
    title: 'Review the dry run',
    text: 'See exactly what will be sent and what will be left out.',
    help: 'Choose the post options, then run the dry run: it shows exactly what will be sent and what will be left out, with the reason. Nothing reaches OPERA Cloud yet. A clean dry run opens the second half of the Post gate; changing the files, the mapping or the settings closes it again.',
    phase: '20c',
    old: 'Post',
  },
  {
    title: 'Post to OPERA Cloud',
    text: 'Send the records to OPERA Cloud.',
    help: 'Posting cannot be undone. Type the hotel code and the number of records (1 the first time), check the record in OPERA Cloud, then post more. Records go in the order of the dry run; each file counts as one record, with its own steps. Pause holds the next records; Stop lets the records being sent finish and starts nothing new. After a post the files are sorted, so Check and Review run again before the next one. The results list each error class with its fix; ✦ AI causes writes an error report.',
    phase: '20d',
    old: 'Post',
  },
  {
    title: 'Verify the migration',
    text: 'Check that OPERA Cloud holds what V5 holds, then mark the migration complete.',
    help: 'Four checks decide whether the migration is complete: every future reservation of the V5 extract is posted; every V5 booking is found in the extract file (needs the Room Type report); OPERA Cloud availability matches V5 on every room type and night; and OPERA Cloud was read after the last post and after the extract was taken. The files are the ones chosen in Reservation tracking and Availability balance. Records left out on purpose (Ignore, superseded messages, shares of 3+ legs, not sent by choice) are listed apart with their reason and do not block. Read back again only reads OPERA Cloud. Mark migration complete needs every check to pass and the hotel code typed; a later post keeps the mark and asks to verify again.',
    phase: '20h',
    old: 'Post',
  },
]
const stepLabels = ['Connect', 'Check files', 'Map codes', 'Review', 'Post', 'Verify']

const tabs: Record<Exclude<HotelTab, 'migration'>, Page> = {
  tracking: {
    title: 'Reservation tracking',
    text: 'Follow every V5 reservation into OPERA Cloud.',
    help: 'Choose the V5 future reservations extract (.xlsx or .csv; the guest columns are not read). Compare puts it next to the job store and the last read-back of OPERA Cloud, offline. Read back again reads OPERA Cloud for the arrival dates of the extract (read-only) and saves it. Each reservation that needs attention says what to do and links to the step that does it: this screen never changes OPERA Cloud. An older extract shows what V5 added, changed and cancelled since; those changes reach OPERA Cloud through a new OXI export.',
    phase: '20f',
    old: 'Post',
  },
  availability: {
    title: 'Availability balance',
    text: 'Compare availability per room type and night between V5 and OPERA Cloud.',
    help: 'Choose the V5 availability report saved as delimited data (detail_avail*.txt). Compare puts it next to the last read of OPERA Cloud availability, offline. Read back again reads the business date and the rooms available per room type from OPERA Cloud (read-only) and saves it. V5 room types go through the room type mapping. OPERA Cloud counts overbooking, so a different overbooking setup shows as a difference. Add the V5 future reservations extract to see why each night differs: hotel causes first (rooms, out of order, overbooking, blocks), then each reservation under its first problem; what is left is Cause not defined. The Room Type and Room Status reports and the V5 block files add the hotel causes. Read the reservations back in Reservation tracking first. This screen never changes OPERA Cloud.',
    phase: '20g',
    old: 'Post',
  },
  post: {
    title: 'Post migration',
    text: 'Ledgers, out of order rooms and room status from the V5 CSV exports.',
    help: 'Each utility checks its V5 CSV export (read-only), runs a dry run, then posts after a confirm and reads back every line. A line already in OPERA Cloud is never sent again. Ledger lines whose reservation or AR account is not in OPERA Cloud yet wait: check them again after the main post, and only the ones ready then are posted. Check against V5 report compares with the printed V5 report (the ledgers, PDF) or the Room Status report saved as delimited data (room status and OO/OS, .txt, taken as printed on the business date). It only reads.',
    phase: '20e',
    old: 'Guest ledger',
  },
  credentials: {
    title: 'OHIP credentials',
    text: "This hotel's OPERA Cloud address and OHIP keys.",
    help: 'The keys stay in the .env file; the screen only shows which ones are set.',
    phase: '20b',
    old: 'Connection',
  },
}

export default function NextShell(props: { onOldLayout: (open?: Screen) => void }) {
  const [hotel, setHotel] = useState<ui.HotelCard>()
  const [view, setView] = useState<View>()
  const [step, setStep] = useState(0)
  const [tab, setTab] = useState<HotelTab>('migration')
  const [aiOpen, setAiOpen] = useState(false)
  const [aiW, setAiW] = useStoredSize('ai', 520, 320, 1000)
  const m = useMigration(hotel?.key)
  // The last Verify result: Step 5's results show the completion banner from it.
  const [verified, setVerified] = useState<ui.VerifyResult>()
  useEffect(() => setVerified(undefined), [hotel?.key])
  // Post migration: the utility open ('' = the overview), the ones opened so far (kept mounted,
  // so a result survives going back to the overview) and the overview's cards.
  const [util, setUtil] = useState('')
  const [opened, setOpened] = useState<string[]>([])
  const [cards, setCards] = useState<ui.UtilityCard[]>()
  const loadCards = () =>
    App.UtilityOverview()
      .then(setCards)
      .catch(() => setCards([]))
  useEffect(() => {
    if (view === 'hotel' && tab === 'post' && !util) loadCards()
  }, [view, tab, util, hotel?.key])
  // Another hotel has its own files: its utilities start again from the overview.
  useEffect(() => {
    setUtil('')
    setOpened([])
    setCards(undefined)
  }, [hotel?.key])
  // Reservation tracking stays mounted once opened (its result survives a visit elsewhere).
  const [trackOpened, setTrackOpened] = useState(false)
  useEffect(() => {
    if (tab === 'tracking') setTrackOpened(true)
  }, [tab])
  useEffect(() => setTrackOpened(false), [hotel?.key])
  // Availability balance likewise.
  const [availOpened, setAvailOpened] = useState(false)
  useEffect(() => {
    if (tab === 'availability') setAvailOpened(true)
  }, [tab])
  useEffect(() => setAvailOpened(false), [hotel?.key])
  const goStep: Record<Exclude<Link, 'cloud'>, number> = { check: 1, map: 2, review: 3, post: 4 }
  const go = (l: Link) => {
    if (l === 'cloud') return
    setTab('migration')
    setStep(goStep[l])
  }
  const openUtil = (kind: string) => {
    setOpened((o) => (o.includes(kind) ? o : [...o, kind]))
    setUtil(kind)
  }

  // The selected hotel; none (no hotel yet, or its folder gone) opens Home.
  const loadHotel = async (): Promise<ui.HotelCard | undefined> => {
    try {
      const h = await App.Hotel()
      setHotel(h.key ? h : undefined)
      return h.key ? h : undefined
    } catch {
      return undefined
    }
  }
  useEffect(() => {
    loadHotel().then((h) => setView(h ? 'hotel' : 'home'))
  }, [])
  const hotelOpened = async () => {
    await loadHotel()
    setTab('migration')
    setStep(0)
    setView('hotel')
  }
  const env = hotel?.env
  // Same hooks as the current shell: a screen hands a question to the assistant (askAI), and a
  // conversation docked back from the assistant's own window opens the panel.
  useEffect(() => {
    const open = () => setAiOpen(true)
    window.addEventListener('ai-ask', open)
    return () => window.removeEventListener('ai-ask', open)
  }, [])
  useEffect(() => {
    App.AIStartOpen()
      .then((o) => o && setAiOpen(true))
      .catch(() => undefined)
    return EventsOn('ai-handoff', (show: boolean) => show && setAiOpen(true))
  }, [])

  const connectNote = (): React.ReactNode => {
    if (!env) return <Pill tone="idle">Reading…</Pill>
    if (hotel?.problem) return <Pill tone="bad">Refused</Pill>
    if (!env.exists) return <Pill tone="bad">No .env file</Pill>
    if (env.problems.length > 0) return <Pill tone="bad">{env.problems.length === 1 ? '1 problem' : env.problems.length + ' problems'}</Pill>
    if (m.test) return m.test.exitCode === 0 ? <Pill tone="ok">Connected</Pill> : <Pill tone="bad">Test failed</Pill>
    return <Pill tone="idle">Not tested</Pill>
  }
  // Steps 2 and 4 read the hotel's Post gate for the export folder, so they survive a restart.
  const gate = m.gate
  const notes: React.ReactNode[] = [
    connectNote(),
    !m.folder ? <Pill tone="idle">No folder</Pill> : gate?.validated ? <Pill tone="ok">Checked</Pill> : <Pill tone="idle">Check needed</Pill>,
    <Pill tone={mapNote(m).tone}>{mapNote(m).text}</Pill>,
    !m.folder ? <Pill tone="idle">No folder</Pill> : gate?.dryRun ? <Pill tone="ok">Dry run clean</Pill> : <Pill tone="idle">Dry run needed</Pill>,
    m.post?.done ? <Pill tone="ok">Posted</Pill> : gate && !gate.reason ? <Pill tone="ok">Ready to post</Pill> : m.post?.lastPost ? <Pill tone="warn">More to post</Pill> : <Pill tone="idle">Not ready</Pill>,
    hotel?.completed ? (
      hotel.postedSinceComplete ? <Pill tone="warn">Verify again</Pill> : <Pill tone="ok">Complete</Pill>
    ) : verified?.complete ? (
      <Pill tone="ok">Ready to mark</Pill>
    ) : (
      <Pill tone="idle">Not complete</Pill>
    ),
  ]
  // A tick only for a step that is done: Connect after a good test, Check and Review from the
  // two halves of the Post gate (saved per hotel, closed again by any change), Map after a
  // mapping check without problems. Connect and Map are not saved: after a restart they need
  // a new test or check. Post when the folder's last post left nothing failed, waiting,
  // unfinished or not sent (saved with the hotel, phase 20d).
  const done = [
    m.test?.exitCode === 0 && !hotel?.problem,
    !!m.folder && !!gate?.validated,
    mapNote(m).tone === 'ok',
    !!m.folder && !!gate?.dryRun,
    !!m.folder && !!m.post?.done,
    !!hotel?.completed && !hotel.postedSinceComplete, // Verify: marked complete, no post since
  ]
  // Each step's help is the hover text of its step button (user, 2026-11-09: no help column).
  const bar: Step[] = stepLabels.map((label, i) => ({ label, note: notes[i], done: done[i], help: steps[i].help }))
  const page = tab === 'migration' ? steps[step] : tabs[tab]
  const tabLabel = hotelTabs.find((t) => t.id === tab)!.label
  const tabHelp: Record<HotelTab, string> = {
    migration: 'The guided migration in six steps. Hover a step to see what it does.',
    tracking: tabs.tracking.help,
    availability: tabs.availability.help,
    post: tabs.post.help,
    credentials: tabs.credentials.help,
  }

  return (
    <div className="next" style={{ gridTemplateColumns: 'minmax(0, 1fr)' + (aiOpen ? ` 6px min(${aiW}px, 60vw)` : '') }}>
      <div className="n-col">
        <header className="n-head">
          <div className="n-brand">
            <div className="n-logo" aria-hidden="true">
              V5
            </div>
            <div>
              <div className="n-title">OPERA V5 to OPERA Cloud migration</div>
              <div className="n-sub">{view === 'hotel' && hotel ? 'Hotel ' + hotel.key : 'Hotels'}</div>
            </div>
          </div>
          <div className="n-actions">
            {view === 'hotel' && hotel && <SystemBadge production={hotel.production} />}
            <button type="button" className={'n-btn' + (aiOpen ? ' on' : '')} aria-pressed={aiOpen} onClick={() => setAiOpen(!aiOpen)}>
              AI assistant
            </button>
            <button type="button" className="n-btn" onClick={() => props.onOldLayout()} title="Show the current screens (you can come back any time)">
              Back to current layout
            </button>
          </div>
        </header>
        {view === 'hotel' && hotel && (
          <>
            <HotelBar hotel={hotel} tab={tab} onTab={setTab} onSwitch={() => setView('home')} help={tabHelp} />
            {tab === 'migration' && <StepBar steps={bar} current={step} onPick={setStep} />}
          </>
        )}
        {view === 'home' && (
          <HotelPlace
            name="Hotels"
          >
            <Home onOpened={hotelOpened} onAdd={() => setView('add')} />
          </HotelPlace>
        )}
        {view === 'add' && (
          <HotelPlace
            name="Add hotel"
          >
            <AddHotel onDone={hotelOpened} onCancel={() => setView('home')} />
          </HotelPlace>
        )}
        {view === 'hotel' && hotel && (
        <div className="n-body">
          <main className="n-main">
            <ScreenBoundary name={'New layout: ' + (tab === 'migration' ? stepLabels[step] : tabLabel)}>
              {trackOpened && (
                <div className="n-stepbody" hidden={tab !== 'tracking'}>
                  <Tracking key={hotel.key} active={tab === 'tracking'} onGo={go} onAvailability={() => setTab('availability')} />
                </div>
              )}
              {availOpened && (
                <div className="n-stepbody" hidden={tab !== 'availability'}>
                  <Availability key={hotel.key} active={tab === 'availability'} onMap={() => go('map')} onTracking={() => setTab('tracking')} onPost={() => go('post')} />
                </div>
              )}
              {tab === 'tracking' || tab === 'availability' ? null : tab === 'credentials' ? (
                <Credentials onSaved={loadHotel} />
              ) : tab === 'post' ? (
                <>
                  <div className="n-stepbody" hidden={!!util}>
                    <Overview cards={cards} onOpen={openUtil} />
                  </div>
                  {utilityList
                    .filter((u) => opened.includes(u.kind))
                    .map((u) => (
                      <div key={u.kind} className="n-stepbody" hidden={util !== u.kind}>
                        <UtilityStep u={u} hotelId={hotel?.hotelId ?? ''} active={util === u.kind} onBack={() => setUtil('')} onChanged={loadCards} />
                      </div>
                    ))}
                </>
              ) : tab === 'migration' && step < 6 ? (
                // Steps 1-6 stay mounted (hidden when not shown), so a result is still there
                // after a visit to another step, as in the current layout.
                <>
                  <div className="n-stepbody" hidden={step !== 0}>
                    <Connect m={m} hotel={hotel} onCredentials={() => setTab('credentials')} onNext={() => setStep(1)} />
                  </div>
                  <div className="n-stepbody" hidden={step !== 1}>
                    <Check m={m} active={step === 1} onMap={() => setStep(2)} onNext={() => setStep(3)} />
                  </div>
                  <div className="n-stepbody" hidden={step !== 2}>
                    <MapStep m={m} onBack={() => setStep(1)} onNext={() => setStep(3)} />
                  </div>
                  <div className="n-stepbody" hidden={step !== 3}>
                    <Review m={m} active={step === 3} onCheck={() => setStep(1)} onNext={() => setStep(4)} />
                  </div>
                  <div className="n-stepbody" hidden={step !== 4}>
                    <PostStep m={m} hotel={hotel} verified={verified} active={step === 4} onCheck={() => setStep(1)} onReview={() => setStep(3)} onVerify={() => setStep(5)} />
                  </div>
                  <div className="n-stepbody" hidden={step !== 5}>
                    <Verify hotel={hotel} active={step === 5} onGo={(l: VerifyLink) => setTab(l)} onPost={() => setStep(4)} onMarked={loadHotel} onResult={setVerified} />
                  </div>
                </>
              ) : (
              <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
                <h1>{page.title}</h1>
                <p>{page.text}</p>
                <section className="n-card">
                  <Pill tone="warn">Built in phase {page.phase}</Pill>
                  <p>This screen is not in the new layout yet. The current layout does the same job.</p>
                  <button type="button" className="n-btn primary" onClick={() => props.onOldLayout(page.old)}>
                    Open {page.old} in the current layout
                  </button>
                </section>
              </div>
              )}
            </ScreenBoundary>
          </main>
        </div>
        )}
      </div>
      {aiOpen && <Splitter value={aiW} onChange={(n) => setAiW(Math.min(n, window.innerWidth * 0.6))} def={520} panel="after" label="Resize the AI assistant" />}
      {/* Mounted once and only hidden, so the conversation survives closing the panel. */}
      <aside className="n-ai" hidden={!aiOpen} aria-label="AI assistant">
        <ScreenBoundary name="AI assistant">
          <Assistant onClose={() => setAiOpen(false)} onPopOut={() => setAiOpen(false)} />
        </ScreenBoundary>
      </aside>
    </div>
  )
}

// HotelPlace is a hotel-level screen (Home, Add hotel); its help is hover text on the screen.
function HotelPlace(props: { name: string; children: React.ReactNode }) {
  return (
    <div className="n-body">
      <main className="n-main">
        <ScreenBoundary name={'New layout: ' + props.name}>{props.children}</ScreenBoundary>
      </main>
    </div>
  )
}
