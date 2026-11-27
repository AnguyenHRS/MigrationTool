// The app's shell (phase 20a, decisions.md 2026-11-06; the only layout since 20i): header with the
// environment badge, hotel bar, step bar, the screen with its help card, and the AI assistant as
// a side panel. Steps 1-6 (20c, 20d, 20h), the Post migration tab (20e), Reservation tracking
// (20f) and Availability balance (20g).
import { useEffect, useState } from 'react'
import { App, EventsOn, failure, output } from '../api'
import type { ui } from '../wailsjs/go/models'
import { ScreenBoundary, Splitter, useStoredSize } from '../components'
import Assistant from '../screens/Assistant'
import { HotelBar, Pill, StepBar, StepNav, hotelTabs, type HotelTab, type Step } from './parts'
import { AddHotel, Credentials, Home, SystemBadge } from './Hotels'
import { useMigration } from './steps/migration'
import Connect from './steps/Connect'
import { capital, licenceLock } from './steps/Licence'
import Check from './steps/Check'
import MapStep, { mapNote } from './steps/Map'
import Review from './steps/Review'
import PostStep, { failedBy } from './steps/Post'
import type { Summary } from '../screens/Post'
import Verify, { type VerifyLink } from './steps/Verify'
import { verifyAgain } from './steps/verifyModel'
import Overview from './post/Overview'
import UtilityStep from './post/UtilityStep'
import UpdateScreen, { updateKind } from './post/UpdateScreen'
import MissingDataScreen, { missingKind } from './post/MissingDataScreen'
import ReservationUtilitiesScreen, { reservationKind } from './post/ReservationUtilitiesScreen'
import Tracking, { type Link } from './tracking/Tracking'
import Shares from './tracking/Shares'
import InHouse from './tracking/InHouse'
import Availability from './availability/Availability'
import SettingsTab from './settings/SettingsTab'
import { utilityList } from '../utilities'
import './fonts'
import './next.css'

interface Page {
  title: string
  text: string
  help: string
}

// View is the hotel-level place: Home (hotel cards), Add hotel, one hotel's screens, or the open
// hotel's OHIP credentials (phase 23g: no tab; opened from Edit on Home or on Step 1 Connect).
type View = 'home' | 'add' | 'hotel' | 'credentials'

const steps: Page[] = [
  {
    title: 'Connect to OPERA Cloud',
    text: 'Check that the tool can reach the hotel in OPERA Cloud. Nothing is sent yet.',
    help: 'Test the link to the hotel in OPERA Cloud. The green UAT badge means you are on the test system; production shows a red badge. More options holds the posting settings (cashier, payment methods, transaction code, day-use rate), the card-number switch (behind the day code) and the old tool database. Hover a button to see what it does.',
  },
  {
    title: 'Check the V5 files',
    text: 'Read the V5 export and list what would stop a record.',
    help: 'The check runs by itself when the step opens: the files alone first, then with the mapping and the OPERA Cloud lists (read-only). It sorts each file (Ready, Failed, Ignore, Update). Needs attention says what to fix first; one button moves the Failed, Ignore and Update files out and checks again. Options holds Include subfolders, Post all files, Update changed records and Check without OPERA Cloud; Details every file, every problem with ✦ Explain and the log. A clean check opens the first half of the Post gate.',
  },
  {
    title: 'Map the codes',
    text: 'Pick the OPERA Cloud code for each V5 code.',
    help: 'The step lists the V5 codes of the export that still need an OPERA Cloud code: open a list, pick the codes, save. When the step opens and no mapping check holds for the files and the mapping as they are, a pop-up asks Start or Ignore (read-only, with Load the lists from OPERA Cloud first); after Ignore or a save, Check the mapping starts it. A check without an error stays while nothing changes, and Review opens. More tools holds Excel for the hotel to fill, every mapping file (by V5 code, by cloud code, pairs) and the AI suggestions. Check the files again afterwards.',
  },
  {
    title: 'Review the dry run',
    text: 'See exactly what will be sent and what will be left out.',
    help: 'The dry run runs by itself after a clean Check, with the post options on the card (check-in, shares, cancellations, AR accounts): one line says what will be sent and what will not, and each option shows how many records it touches. Changing Cancel reservations or Combine shares asks for the dry run again with one button. Needs attention lists the problems with their fix first; Details holds the counts per kind, every problem, the records not sent and why, the log and ✦ Troubleshoot run. Nothing reaches OPERA Cloud yet. A clean dry run opens the second half of the Post gate; changing the files, the mapping or the settings closes it again.',
  },
  {
    title: 'Post to OPERA Cloud',
    text: 'Send the records to OPERA Cloud.',
    help: 'Posting cannot be undone. Check the optional operations once more, each with the number of records from the dry run (check-in and AR accounts can still be changed; cancellations and shares need the dry run again). Type the hotel code and the number of records (1 the first time), check the record in OPERA Cloud, then post more. Records go in the order of the dry run; each file counts as one record, with its own steps. Pause holds the next records; Stop lets the records being sent finish and starts nothing new. After a post one line says what was sent, what failed and what is still to post, and the files are sorted; the number of records then offers all the rest, with no new Check or Review as long as no file is added or changed and the mapping and settings stay the same. Needs attention lists each error with its fix. Details holds the counts per kind, the Pending list (what failed or waits for a later run; the warnings with Show warnings), the run files and ✦ AI causes (an error report).',
  },
  {
    title: 'Verify the migration',
    text: 'Check that OPERA Cloud holds what V5 holds, then mark the migration complete.',
    help: 'Four checks decide whether the migration is complete: every future reservation of the V5 extract is posted; every V5 booking is found in the extract file (needs the Room Type report); OPERA Cloud availability matches V5 on every room type and night; and OPERA Cloud was read after the last post and after the extract was taken. The files are the ones chosen in Reservation tracking and Availability balance. Records left out on purpose (Ignore, superseded messages, shares of 3+ legs, not sent by choice) are listed apart with their reason and do not block. The check runs by itself when the step opens (no cloud call); Read OPERA Cloud again only reads OPERA Cloud and is offered first when the read is older than the last post or the extract. Mark migration complete appears once every check passes and needs the hotel code typed; a later post keeps the mark and asks to verify again.',
  },
]
// The sub tabs of Reservation tracking (user, 2026-11-25).
type TrackSub = 'future' | 'shares' | 'inhouse'
const trackSubs: { id: TrackSub; label: string; title: string }[] = [
  { id: 'future', label: 'Future reservations', title: 'Every V5 future reservation followed into OPERA Cloud' },
  { id: 'shares', label: 'Shares reservation', title: 'Each V5 share, its main leg and the legs joined to it' },
  { id: 'inhouse', label: 'In-house reservations', title: 'Every V5 in-house guest followed until in house in OPERA Cloud' },
]
const stepLabels = ['Connect', 'Check files', 'Map codes', 'Review', 'Post', 'Verify']

const tabs: Record<Exclude<HotelTab, 'migration'>, Page> = {
  tracking: {
    title: 'Reservation tracking',
    text: 'Follow every V5 reservation into OPERA Cloud.',
    help: 'Three tabs: Future reservations, Shares reservation and In-house reservations. In-house reservations: choose the V5 in-house extract (RESERVATION_GENERAL_VIEW with RESV_STATUS CHECKED IN, .csv or .xlsx; the guest columns are not read); each guest is followed until in house in OPERA Cloud in the V5 room with its share joined, and Refresh from OPERA Cloud there reads the in-house list and the business date (read-only). Future reservations: choose the V5 future reservations extract (.xlsx or .csv; the guest columns are not read); Availability balance and Verify use the same file. The comparison with the job store and the last read-back of OPERA Cloud runs by itself when the file is chosen, offline. Read back again reads OPERA Cloud for the arrival dates of the extract (read-only) and saves it. Each reservation that needs attention says what to do and links to the step that does it: this screen never changes OPERA Cloud. An older extract shows what V5 added, changed and cancelled since; those changes reach OPERA Cloud through a new OXI export.',
  },
  availability: {
    title: 'Availability balance',
    text: 'Compare availability per room type and night between V5 and OPERA Cloud.',
    help: 'Choose the V5 availability report saved as delimited data (detail_avail*.txt). The comparison with the last read of OPERA Cloud availability runs by itself, offline. Refresh from OPERA Cloud reads the business date and the rooms available per room type from OPERA Cloud (read-only) and saves it. V5 room types go through the room type mapping. OPERA Cloud counts overbooking, so a different overbooking setup shows as a difference. Add the V5 future reservations extract to see why each night differs: hotel causes first (rooms, out of order, overbooking, blocks), then each reservation under its first problem; what is left is Cause not defined. The Room Type and Room Status reports and the V5 block files add the hotel causes. Read the reservations back in Reservation tracking first. This screen never changes OPERA Cloud.',
  },
  settings: {
    title: 'Setting',
    text: 'The hotel settings that have no other screen.',
    help: 'Every setting of the hotel (settings.json) that has no other screen, grouped, with its description on hover: post operations, share test switches, cards, codes, profiles, time, run and V5 reports. The OPERA Cloud postings, card numbers and child ages stay on Step 1 Connect. A switch saves at once; other values open with Edit; Default removes the key so the default applies. A value the tool would refuse is not saved. This tab never calls OPERA Cloud.',
  },
  post: {
    title: 'Post migration',
    text: 'Ledgers, out of order rooms and room status from the V5 CSV exports.',
    help: 'Each utility checks its V5 CSV export by itself when it is chosen (read-only), then posts the lines ready after the hotel code is typed on the card, and reads back every line. Errors are grouped with the fix first; Dry run, every line and the log are under Details. A line already in OPERA Cloud is never sent again. Ledger lines whose reservation or AR account is not in OPERA Cloud yet wait: check them again after the main post, and only the ones ready then are posted. Check against V5 report compares with the printed V5 report (the ledgers, PDF) or the Room Status report saved as delimited data (room status and OO/OS, .txt, taken as printed on the business date). It only reads.',
  },
}

export default function NextShell() {
  const [hotel, setHotel] = useState<ui.HotelCard>()
  const [view, setView] = useState<View>()
  const [step, setStep] = useState(0)
  const [tab, setTab] = useState<HotelTab>('migration')
  const [aiOpen, setAiOpen] = useState(false)
  const [aiW, setAiW] = useStoredSize('ai', 520, 320, 1000)
  const m = useMigration(hotel?.key)
  // The selected hotel's licence (phase 30c): without a valid one only Step 1 Connect (with the
  // licence block), Home, Add hotel and the credentials open; Go refuses every other call too.
  // Kept with the hotel it was read for, so a switch never shows the last hotel's licence (and
  // never starts Connect's test on it) before the new one is read.
  const [lic, setLic] = useState<{ key: string; state: ui.LicenceState }>()
  const licence = lic && lic.key === hotel?.key ? lic.state : undefined
  const setLicence = (l: ui.LicenceState) => hotel && setLic({ key: hotel.key, state: l })
  const loadLicence = () => {
    const key = hotel?.key
    if (!key) return
    App.Licence()
      .then((state) => setLic({ key, state }))
      .catch(() => setLic(undefined))
  }
  useEffect(() => loadLicence(), [hotel?.key, hotel?.hotelId])
  const lock = licenceLock(licence)
  useEffect(() => {
    if (!lock) return
    setTab('migration')
    setStep(0)
    setAiOpen(false)
  }, [lock])
  // A licence entered on Connect: when it opens a locked app, the window loads again so every
  // screen reads its state with the licence (the calls made while locked were refused).
  const licenceChanged = (l: ui.LicenceState) => {
    if (l.open && !licence?.open) window.location.reload()
    else setLicence(l)
  }
  // The last Verify result, for the Verify step's pill in the step bar.
  const [verified, setVerified] = useState<ui.VerifyResult>()
  useEffect(() => setVerified(undefined), [hotel?.key])
  // A new round (a post ended, another folder or hotel, phase 20u): the hotel card (posted since
  // complete) and the Verify pill are read again, with nothing pressed.
  useEffect(() => {
    if (m.round === 0) return
    loadHotel()
    setVerified(undefined)
  }, [m.round])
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
  // Reservation tracking has two sub tabs (user, 2026-11-25): Future reservations (20f) and
  // Shares reservation (37i). Shares reservation stays mounted once opened, like the others.
  const [trackSub, setTrackSub] = useState<TrackSub>('future')
  const [sharesOpened, setSharesOpened] = useState(false)
  const [inHouseOpened, setInHouseOpened] = useState(false) // In-house reservations (37j), likewise
  useEffect(() => {
    if (tab === 'tracking' && trackSub === 'shares') setSharesOpened(true)
    if (tab === 'tracking' && trackSub === 'inhouse') setInHouseOpened(true)
  }, [tab, trackSub])
  useEffect(() => {
    setSharesOpened(false)
    setInHouseOpened(false)
    setTrackSub('future')
  }, [hotel?.key])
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
    toStep(goStep[l])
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
  // The OHIP credentials (phase 23g) open from Edit on Home or on Step 1, and go back there.
  // credFrom: where they were opened; savedFrom: the hotel whose save Home reports the test of.
  const [credFrom, setCredFrom] = useState<'home' | 'hotel'>('hotel')
  const [savedFor, setSavedFor] = useState('')
  const editCredentials = async (from: 'home' | 'hotel') => {
    if (from === 'home') await loadHotel() // Edit on a card opened that hotel
    setCredFrom(from)
    setView('credentials')
  }
  const credentialsBack = () => setView(credFrom)
  // A credentials save (phase 20l) reads the hotel card again, goes back and runs the connection
  // test at once, unless the new keys still have a problem found without a call (Step 1 and
  // Home show it).
  const credentialsSaved = async () => {
    const h = await loadHotel()
    m.forgetTest()
    setSavedFor(credFrom === 'home' && h ? h.key : '')
    setView(credFrom)
    loadLicence() // the hotel ID in the .env is the one the licence must name
    if (h && !h.problem && h.env.exists && (h.env.problems ?? []).length === 0 && licence?.open) m.runTest(h.key)
  }
  // homeNote is Home's line of the test after a save there.
  const homeNote = (): { kind: 'ok' | 'err' | 'idle'; text: string } | undefined => {
    if (!savedFor || !hotel || hotel.key !== savedFor) return undefined
    const keysProblem = hotel.problem || (!hotel.env.exists ? 'no .env file' : (hotel.env.problems ?? [])[0])
    if (keysProblem) return { kind: 'err', text: `${hotel.key}: saved; not tested: ${keysProblem}` }
    if (m.testing || m.testFor !== hotel.key) return { kind: 'idle', text: `${hotel.key}: saved; testing the connection…` }
    if (m.testErr) return { kind: 'err', text: `${hotel.key}: saved; the test did not run: ${m.testErr}` }
    if (m.test?.exitCode === 0) {
      const d = output<{ businessDate?: string }>(m.test)?.businessDate
      return { kind: 'ok', text: `${hotel.key}: saved and connected${d ? ', business date ' + d : ''}` }
    }
    if (m.test) return { kind: 'err', text: `${hotel.key}: saved; not connected: ${failure(m.test) || 'the test failed (see Step 1)'}` }
    return undefined
  }
  useEffect(() => {
    if (view !== 'home') setSavedFor('')
  }, [view])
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
    if (!licence) return <Pill tone="idle">Reading…</Pill>
    if (!licence.open) return <Pill tone="bad">No licence</Pill>
    if (hotel?.problem) return <Pill tone="bad">Refused</Pill>
    if (!env.exists) return <Pill tone="bad">No .env file</Pill>
    if (env.problems.length > 0) return <Pill tone="bad">{env.problems.length === 1 ? '1 problem' : env.problems.length + ' problems'}</Pill>
    if (m.testing) return <Pill tone="idle">Testing…</Pill>
    if (m.testErr) return <Pill tone="bad">Test failed</Pill>
    if (m.test) return m.test.exitCode === 0 ? <Pill tone="ok">Connected</Pill> : <Pill tone="bad">Test failed</Pill>
    return <Pill tone="idle">Not tested</Pill>
  }
  // Steps 2 and 4 read the hotel's Post gate for the export folder, so they survive a restart.
  const gate = m.gate
  // An empty folder (phase 20u): Post is ticked only when the last post left nothing to do.
  const empty = !!m.folder && !!gate && gate.files === 0
  const lastFailed = failedBy(m.post?.lastPost as Summary | undefined)
  const notes: React.ReactNode[] = [
    connectNote(),
    !m.folder ? <Pill tone="idle">No folder</Pill> : empty ? <Pill tone="idle">No files</Pill> : gate?.validated ? <Pill tone="ok">{gate.forced ? 'Checked · all files' : 'Checked'}</Pill> : <Pill tone="idle">Check needed</Pill>,
    <Pill tone={mapNote(m).tone}>{mapNote(m).text}</Pill>,
    !m.folder ? <Pill tone="idle">No folder</Pill> : gate?.dryRun ? <Pill tone="ok">Dry run clean</Pill> : <Pill tone="idle">Dry run needed</Pill>,
    empty && m.post?.done ? (
      <Pill tone="ok">Posted</Pill>
    ) : empty && m.post?.lastPost ? (
      <Pill tone="bad">{lastFailed > 0 ? lastFailed + ' failed' : 'Not finished'}</Pill>
    ) : gate && !gate.reason ? <Pill tone="ok">Ready to post</Pill> : m.post?.lastPost ? <Pill tone="warn">More to post</Pill> : <Pill tone="idle">Not ready</Pill>,
    hotel?.completed ? (
      verifyAgain(hotel) ? <Pill tone="warn">Verify again</Pill> : <Pill tone="ok">Complete</Pill>
    ) : verified?.complete ? (
      <Pill tone="ok">Ready to mark</Pill>
    ) : (
      <Pill tone="idle">Not complete</Pill>
    ),
  ]
  // A tick only for a step that is done: Connect after a good test, Check and Review from the
  // two halves of the Post gate (saved per hotel, closed again by any change), Map after a
  // mapping check without errors (warnings do not count). Connect is not saved, and Map only as the check Go keeps for unchanged files and mapping (23e): after a restart they need
  // a new test or check. Post when the folder's last post left nothing failed, waiting,
  // unfinished or not sent (saved with the hotel, phase 20d).
  const done = [
    m.test?.exitCode === 0 && !hotel?.problem,
    !!m.folder && !!gate?.validated,
    mapNote(m).done,
    !!m.folder && !!gate?.dryRun,
    empty && !!m.post?.done,
    !!hotel?.completed && !verifyAgain(hotel), // Verify: marked complete, no post since, no open step
  ]
  // Steps in order (phase 20y, user 2026-11-12): a step opens when every step before it is
  // complete, and no step changes while a task runs (Go runs one command at a time). Post is
  // complete once a post was made from it, so Verify opens after the first one; Post and Verify
  // stay open after the last file is posted (the round ends and Check is no longer clean).
  const mapState = mapNote(m)
  const finished = !!m.post?.lastPost || !!hotel?.completed
  // Map (done[2]) is advisory since 2026-11-18: Review needs the Step 2 Check, which a mapping
  // save closes and which checks every code the export uses; the mapping check is not required.
  const complete = [done[0], done[1], done[1], done[3] && !m.planChange, finished]
  const why = [
    'the connection test is not good yet',
    !m.folder ? 'no export folder is chosen' : 'the check of the files is not clean',
    mapState.text === 'Not checked' ? 'the mapping check has not run' : 'the mapping check has errors',
    m.planChange ? m.planChange.toLowerCase() : 'the dry run is not clean',
    'nothing is posted yet',
  ]
  // Map codes opens once a check of the folder ran to its end, clean or not: the codes the
  // check reports without mapping are fixed there. Review and later need a clean check.
  const checkRan = !!m.folder && (!!gate?.validated || m.checkedFor === m.folder + '|' + m.round)
  const blocked = (i: number): string => {
    if (i === step) return ''
    if (lock && i > 0) return lock
    if (m.running) return `Wait for ${m.running} to finish, or stop it`
    if (i < step || (i >= 4 && finished)) return ''
    const j = complete.findIndex((c, k) => k < i && !(k === 1 && i === 2 ? checkRan : c))
    if (j === 1 && i === 2) return `Finish Step 2 ${stepLabels[1]} first: ${m.folder ? 'the check has not run to its end' : 'no export folder is chosen'}`
    return j < 0 ? '' : `Finish Step ${j + 1} ${stepLabels[j]} first: ${why[j]}`
  }
  const toStep = (i: number) => {
    if (!blocked(i)) setStep(i)
  }
  // Each step's help is the hover text of its step button (user, 2026-11-09: no help column).
  const bar: Step[] = stepLabels.map((label, i) => ({ label, note: notes[i], done: done[i], help: steps[i].help }))
  const tabLabel = hotelTabs.find((t) => t.id === tab)!.label
  const tabHelp: Record<HotelTab, string> = {
    migration: 'The guided migration in six steps. Hover a step to see what it does.',
    tracking: tabs.tracking.help,
    availability: tabs.availability.help,
    post: tabs.post.help,
    settings: tabs.settings.help,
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
            <button
              type="button"
              className={'n-btn' + (aiOpen ? ' on' : '')}
              aria-pressed={aiOpen}
              onClick={() => setAiOpen(!aiOpen)}
              disabled={view === 'hotel' && !!lock}
              title={view === 'hotel' && lock ? lock : undefined}
            >
              AI assistant
            </button>
          </div>
        </header>
        {view === 'hotel' && licence?.open && licence.warning && (
          <div className="n-licence-banner" role="status">
            {capital(licence.warning)}. Ask for a new licence and enter it on Step 1 Connect (Replace licence).
          </div>
        )}
        {view === 'hotel' && hotel && (
          <>
            <HotelBar hotel={hotel} tab={tab} onTab={setTab} onSwitch={() => setView('home')} help={tabHelp} locked={m.running ? `Wait for ${m.running} to finish, or stop it` : ''} tabsLocked={lock} />
            {tab === 'migration' && <StepBar steps={bar} current={step} onPick={toStep} blocked={blocked} />}
          </>
        )}
        {view === 'home' && (
          <HotelPlace
            name="Hotels"
          >
            <Home onOpened={hotelOpened} onAdd={() => setView('add')} onEdit={() => editCredentials('home')} locked={m.running ? `Wait for ${m.running} to finish, or stop it` : ''} note={homeNote()} />
          </HotelPlace>
        )}
        {view === 'credentials' && hotel && (
          <HotelPlace name="OHIP credentials">
            <Credentials key={hotel.key} onSaved={credentialsSaved} onCancel={credentialsBack} />
          </HotelPlace>
        )}
        {view === 'add' && (
          <HotelPlace
            name="Add hotel"
          >
            <AddHotel onDone={hotelOpened} onCancel={() => setView('home')} />
          </HotelPlace>
        )}
        {/* Kept mounted (hidden) while the credentials opened from Step 1 are shown, so the steps
            are as they were when the screen goes back (phase 23g). */}
        {(view === 'hotel' || (view === 'credentials' && credFrom === 'hotel')) && hotel && (
        <div className="n-body" hidden={view !== 'hotel'}>
          <main className="n-main">
            <ScreenBoundary name={(tab === 'migration' ? stepLabels[step] : tabLabel)}>
              {trackOpened && (
                <div className="n-stepbody" hidden={tab !== 'tracking'}>
                  <nav className="n-tabs" role="tablist" aria-label="Reservation tracking">
                    {trackSubs.map((t) => (
                      <button
                        key={t.id}
                        type="button"
                        role="tab"
                        className="n-tab"
                        aria-selected={trackSub === t.id}
                        aria-current={trackSub === t.id ? 'page' : undefined}
                        onClick={() => setTrackSub(t.id)}
                        title={t.title}
                      >
                        {t.label}
                      </button>
                    ))}
                  </nav>
                  <div role="tabpanel" hidden={trackSub !== 'future'}>
                    <Tracking key={hotel.key} round={m.round} active={tab === 'tracking' && trackSub === 'future'} onGo={go} onAvailability={() => setTab('availability')} />
                  </div>
                  {sharesOpened && (
                    <div role="tabpanel" hidden={trackSub !== 'shares'}>
                      <Shares key={hotel.key} round={m.round} active={tab === 'tracking' && trackSub === 'shares'} onGo={go} onTracking={() => setTrackSub('future')} />
                    </div>
                  )}
                  {inHouseOpened && (
                    <div role="tabpanel" hidden={trackSub !== 'inhouse'}>
                      <InHouse key={hotel.key} round={m.round} active={tab === 'tracking' && trackSub === 'inhouse'} onGo={go} onShares={() => setTrackSub('shares')} />
                    </div>
                  )}
                </div>
              )}
              {availOpened && (
                <div className="n-stepbody" hidden={tab !== 'availability'}>
                  <Availability key={hotel.key} round={m.round} active={tab === 'availability'} onMap={() => go('map')} onTracking={() => setTab('tracking')} onPost={() => go('post')} />
                </div>
              )}
              {tab === 'settings' && (
                <div className="n-stepbody">
                  <SettingsTab key={hotel.key} running={m.running} />
                </div>
              )}
              {tab === 'tracking' || tab === 'availability' || tab === 'settings' ? null : tab === 'post' ? (
                <>
                  <div className="n-stepbody" hidden={!!util}>
                    <Overview cards={cards} onOpen={openUtil} />
                  </div>
                  {utilityList
                    .filter((u) => opened.includes(u.kind))
                    .map((u) => (
                      <div key={u.kind} className="n-stepbody" hidden={util !== u.kind}>
                        <UtilityStep
                          u={u}
                          hotelId={hotel?.hotelId ?? ''}
                          active={util === u.kind}
                          card={cards?.find((c) => c.kind === u.kind)}
                          running={m.running}
                          onBack={() => setUtil('')}
                          onChanged={loadCards}
                          onMap={() => go('map')}
                          onConnect={() => {
                            setTab('migration')
                            toStep(0)
                          }}
                          onRunning={(on) => m.setRunning(u.title, on)}
                        />
                      </div>
                    ))}
                  {opened.includes(updateKind) && (
                    <div className="n-stepbody" hidden={util !== updateKind}>
                      <UpdateScreen hotelId={hotel?.hotelId ?? ''} active={util === updateKind} running={m.running} onBack={() => setUtil('')} onRunning={(title, on) => m.setRunning(title, on)} />
                    </div>
                  )}
                  {opened.includes(missingKind) && (
                    <div className="n-stepbody" hidden={util !== missingKind}>
                      <MissingDataScreen hotelId={hotel?.hotelId ?? ''} active={util === missingKind} running={m.running} onBack={() => setUtil('')} onRunning={(title, on) => m.setRunning(title, on)} />
                    </div>
                  )}
                  {opened.includes(reservationKind) && (
                    <div className="n-stepbody" hidden={util !== reservationKind}>
                      <ReservationUtilitiesScreen hotelId={hotel?.hotelId ?? ''} active={util === reservationKind} running={m.running} onBack={() => setUtil('')} onRunning={(title, on) => m.setRunning(title, on)} />
                    </div>
                  )}
                </>
              ) : (
                // Steps 1-6 stay mounted (hidden when not shown), so a result is still there
                // after a visit to another step.
                <StepNav.Provider value={{ blocked }}>
                  <div className="n-stepbody" hidden={step !== 0}>
                    <Connect m={m} hotel={hotel} active={step === 0} licence={licence} onLicence={licenceChanged} onCredentials={() => editCredentials('hotel')} onNext={() => toStep(1)} />
                  </div>
                  <div className="n-stepbody" hidden={step !== 1}>
                    <Check m={m} active={step === 1} onBack={() => toStep(0)} onNext={() => toStep(2)} />
                  </div>
                  <div className="n-stepbody" hidden={step !== 2}>
                    <MapStep m={m} active={step === 2} onBack={() => toStep(1)} onNext={() => toStep(3)} />
                  </div>
                  <div className="n-stepbody" hidden={step !== 3}>
                    <Review m={m} active={step === 3} onBack={() => toStep(2)} onNext={() => toStep(4)} onCheck={() => toStep(1)} />
                  </div>
                  <div className="n-stepbody" hidden={step !== 4}>
                    <PostStep m={m} hotel={hotel} active={step === 4} onCheck={() => toStep(1)} onReview={() => toStep(3)} onVerify={() => toStep(5)} />
                  </div>
                  <div className="n-stepbody" hidden={step !== 5}>
                    <Verify hotel={hotel} active={step === 5} onGo={(l: VerifyLink) => setTab(l)} onPost={() => toStep(4)} onBack={() => toStep(4)} onMarked={loadHotel} onResult={setVerified} onRunning={(on) => m.setRunning('the check of the migration', on)} />
                  </div>
                </StepNav.Provider>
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
        <ScreenBoundary name={props.name}>{props.children}</ScreenBoundary>
      </main>
    </div>
  )
}
