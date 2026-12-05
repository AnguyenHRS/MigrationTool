// The state the migration steps share (phase 20c): the export folder, the hotel's Post gate for
// that folder, the last connection test and mapping check, the post options chosen in Review
// (Step 5 posts with the same ones) and the folder's last dry run and post (20d). The step bar
// is drawn from it.
import { useCallback, useEffect, useRef, useState } from 'react'
import { App, errorText, Result } from '../../api'
import { ui } from '../../wailsjs/go/models'
import { gateFor, gateKey, takeAnswer, type Tagged } from './gateModel'

export interface Migration {
  // folder is the export folder Go accepted (phase 20v: inside the hotel folder); every step
  // reads it. folderText is what the field shows (typed or picked); folderError says why Go
  // refused it, and folder stays '' until a folder is accepted.
  folder: string
  folderText: string
  folderError: string
  setFolder: (f: string) => void
  gate?: ui.Gate
  refreshGate: () => Promise<void>
  test?: Result // the last Test connection
  setTest: (r?: Result) => void
  // The connection test of Step 1 (phase 20l) runs by itself once per hotel: testFor is the
  // hotel key of the last attempt (set before it starts, so a failure waits for Test again or
  // a credentials save), testErr a call that was refused (e.g. another task is running).
  testing: boolean
  testErr: string
  testFor: string
  runTest: (hotelKey: string) => Promise<void>
  forgetTest: () => void
  // postings (phase 23f): the last check of the Migration postings settings against OPERA
  // Cloud's lists (read-only), run after a test that passed and after a save of the card.
  postings?: Result
  postingsErr: string
  checkingPostings: boolean
  checkPostings: (hotelKey: string) => Promise<void>
  mapCheck?: Result // the last mapping check of this session
  setMapCheck: (r?: Result) => void
  // mapHeld (phase 23e): whether the last mapping check without an error still holds for the
  // folder (Go keeps it with the Post gate's fingerprint), and the key of the mapping state now.
  mapHeld?: ui.MapState
  refreshMapHeld: () => Promise<ui.MapState | undefined>
  // mapCheckKey: the mapping state (MapState.key) mapCheck ran on; another key = not checked.
  mapCheckKey: string
  setMapCheckKey: (k: string) => void
  choice: ui.PostChoice
  setChoice: React.Dispatch<React.SetStateAction<ui.PostChoice>>
  options?: ui.PostOptionState
  refreshOptions: () => Promise<void>
  dryCancel?: boolean // the Cancel reservations choice of the last dry run
  setDryCancel: (b?: boolean) => void
  // planChange (phase 20x): why the options no longer fit the dry run that holds: Cancel
  // reservations or Combine shares differs from it (both change the planned requests, and Go
  // refuses such a post). '' when they fit. Review and Post then ask for a new dry run.
  planChange: string
  post?: ui.PostState // the folder's last dry run and Step 5 post (saved with the hotel)
  refreshPost: () => Promise<void>
  // round counts the rounds (phase 20u): endRound reads the gate and the post state again, then
  // adds 1. It runs when a post ends and when the folder or hotel changes; the screens drop the
  // results of the round before and the shell reloads the hotel card.
  round: number
  endRound: () => Promise<void>
  // running (phase 20y) names the task a step is running now ("the mapping check"), '' when
  // none: Go runs one command at a time, so no step changes while one runs. Each step reports
  // its own with setRunning; the connection test counts by itself.
  running: string
  setRunning: (task: string, on: boolean) => void
  // checkedFor (20y): the folder and round of the last check that ran to its end in Step 2,
  // clean or not. Step 3 opens after it (the check's codes without mapping are fixed there);
  // Step 4 still needs a clean check.
  checkedFor: string
  setCheckedFor: (key: string) => void
}

// The options a hotel starts with: Create AR accounts on, as the settings default.
// The four operations start on (the settings defaults); settings.json decides after that.
const firstChoice = { checkIn: true, combineShares: true, cancellationSync: true, arAccounts: true } as ui.PostChoice

export function useMigration(hotelKey: string | undefined): Migration {
  const [folder, setAccepted] = useState('')
  const [folderText, setFolder] = useState('')
  const [folderError, setFolderError] = useState('')
  const [loaded, setLoaded] = useState(false)
  // The gate is kept with the hotel and folder it was asked for (phase 56c); the steps see it only
  // while both are still open (gateFor), so after a change they wait for the new one.
  const [tagged, setTagged] = useState<Tagged<ui.Gate>>()
  const nowKey = gateKey(hotelKey, folder)
  // gateNow is the hotel and folder open now, readable when a late answer comes back.
  const gateNow = useRef(nowKey)
  gateNow.current = nowKey
  const gate = gateFor(tagged, nowKey)
  const [test, setTest] = useState<Result>()
  const [testing, setTesting] = useState(false)
  const [testErr, setTestErr] = useState('')
  const [testFor, setTestFor] = useState('')
  const [mapCheck, setMapCheck] = useState<Result>()
  const [mapHeld, setMapHeld] = useState<ui.MapState>()
  const [mapCheckKey, setMapCheckKey] = useState('')
  const [choice, setChoice] = useState<ui.PostChoice>(firstChoice)
  // The folder whose saved dry-run options were put on the tick boxes (once, when it is first
  // read: after a restart or a change of folder), so a later tick of the user stays.
  const restored = useRef('')
  const [dryCancel, setDryCancel] = useState<boolean>()
  // The four operations as settings.json holds them; the screens have no switch for them.
  const [options, setOptions] = useState<ui.PostOptionState>()
  const refreshOptions = useCallback(
    () =>
      App.PostOptions()
        .then(setOptions)
        .catch(() => undefined),
    [],
  )
  const [post, setPost] = useState<ui.PostState>()
  const [round, setRound] = useState(0)
  const [checkedFor, setCheckedFor] = useState('')
  const [tasks, setTasks] = useState<Record<string, boolean>>({})
  // testKey is the hotel of the last connection test started (testFor, but readable at once).
  const testKey = useRef('')
  const setRunning = useCallback((task: string, on: boolean) => setTasks((t) => (!!t[task] === on ? t : { ...t, [task]: on })), [])

  // Another hotel: its own saved folder, and nothing of the last hotel's results.
  useEffect(() => {
    setLoaded(false)
    // Step 1's effect runs before this one (a child's effects run first) and may already have
    // started the test of this hotel: clearing it then made Step 1 test again when it ended, and
    // that second ping was refused by the first test's settings check ("another task is running").
    if (testKey.current !== hotelKey) {
      setTest(undefined)
      setTestErr('')
      setTestFor('')
    }
    setMapCheck(undefined)
    setMapHeld(undefined)
    setDryCancel(undefined)
    setTagged(undefined)
    setPost(undefined)
    setAccepted('')
    setFolderError('')
    setChoice(firstChoice)
    setOptions(undefined)
    restored.current = ''
    if (!hotelKey) return
    refreshOptions()
    App.ExportFolder()
      .then((f) => setFolder(f ?? ''))
      .catch(() => setFolder(''))
      .finally(() => setLoaded(true))
  }, [hotelKey])
  // Saved as soon as it is chosen (typing: half a second after the last key), as in the
  // current layout, so the folder is there again on the next start. Go refuses a folder outside
  // the hotel folder and does not save it; the steps then read "No folder". A reply that comes
  // after the field changed again is dropped.
  useEffect(() => {
    if (!loaded) return
    let stale = false
    const t = setTimeout(() => {
      App.SetExportFolder(folderText)
        .then(() => {
          if (stale) return
          setAccepted(folderText.trim())
          setFolderError('')
        })
        .catch((e) => {
          if (stale) return
          setAccepted('')
          setFolderError(errorText(e))
        })
    }, 500)
    return () => {
      stale = true
      clearTimeout(t)
    }
  }, [folderText, loaded])

  // readGate asks Go for the gate of the folder open now and tags it with the hotel and folder
  // (phase 56c). Go's own live post still asks PostGate itself, never this answer.
  const readGate = async (): Promise<Tagged<ui.Gate>> => {
    const key = nowKey
    if (!folder) return { key }
    try {
      return { key, gate: await App.PostGate(folder) }
    } catch {
      return { key }
    }
  }
  // An answer for a hotel or folder that is no longer open is dropped (phase 56c).
  const refreshGate = async () => {
    const t = await readGate()
    if (takeAnswer(t.key, gateNow.current)) setTagged(t)
  }
  const readPost = async (): Promise<ui.PostState | undefined> => {
    if (!folder) return undefined
    try {
      return await App.PostState(folder)
    } catch {
      return undefined
    }
  }
  const refreshPost = async () => setPost(await readPost())
  const refreshMapHeld = async (): Promise<ui.MapState | undefined> => {
    let s: ui.MapState | undefined
    if (folder) s = await App.MapCheckState(folder).catch(() => undefined)
    setMapHeld(s)
    return s
  }
  // A gate that holds no dry run any more (the round ended in Go, or another folder) leaves no
  // Cancel reservations choice behind to block Review's Next.
  // Phase 56c: the gate, the post state and the new round are set together, after both answers
  // came, so a step that starts by itself starts once, in the new round, on the new gate (before,
  // a Check started between the gate and the round was followed by a second one). A round ended
  // for a hotel or folder that is no longer open sets nothing: the change's own round follows.
  const endRound = async () => {
    const t = await readGate()
    const p = await readPost()
    if (!takeAnswer(t.key, gateNow.current)) return
    setTagged(t)
    if (!t.gate?.dryRun) setDryCancel(undefined)
    setPost(p)
    const key = hotelKey + '|' + folder
    if (folder && restored.current !== key) {
      restored.current = key
      const d = p?.dryChoice
      if (d) setChoice(d as ui.PostChoice)
    }
    setRound((r) => r + 1)
    await refreshMapHeld()
  }
  useEffect(() => {
    if (loaded) endRound()
  }, [folder, loaded])
  // The choice follows settings.json for the four operations (after the dry run's saved choice
  // was restored, which is why round is a dependency).
  useEffect(() => {
    if (!options) return
    setChoice((c) => ({ ...c, checkIn: options.checkIn, combineShares: options.combineShares, cancellationSync: options.cancellationSync, arAccounts: options.arAccounts }) as ui.PostChoice)
  }, [options, round])

  // runTest is read-only (a token and the business date). A second call while one runs does
  // nothing; the ref holds across the renders in between.
  // A reply that comes after another hotel was opened is dropped.
  const runningTest = useRef(false)
  const hotelNow = useRef(hotelKey)
  hotelNow.current = hotelKey
  const runTest = async (key: string) => {
    if (runningTest.current) return
    runningTest.current = true
    testKey.current = key
    setTestFor(key)
    setTesting(true)
    setTestErr('')
    setTest(undefined)
    setPostings(undefined)
    setPostingsErr('')
    let ok = false
    try {
      const r = await App.TestConnection()
      if (hotelNow.current === key) setTest(r)
      ok = r.exitCode === 0
    } catch (e) {
      if (hotelNow.current === key) setTestErr(errorText(e))
    }
    setTesting(false)
    runningTest.current = false
    // The lists are read with the connection: once per hotel, again on Test again.
    if (ok && hotelNow.current === key) await checkPostings(key)
  }
  const forgetTest = () => {
    testKey.current = ''
    setTest(undefined)
    setTestErr('')
    setTestFor('')
    setPostings(undefined)
    setPostingsErr('')
  }

  // checkPostings reads OPERA Cloud's lists for the posting settings (read-only); it blocks
  // nothing. A reply that comes after another hotel was opened is dropped.
  const [postings, setPostings] = useState<Result>()
  const [postingsErr, setPostingsErr] = useState('')
  const [checkingPostings, setCheckingPostings] = useState(false)
  const checkPostings = async (key: string) => {
    setCheckingPostings(true)
    setPostingsErr('')
    try {
      const r = await App.CheckPostingSettings()
      if (hotelNow.current === key) setPostings(r)
    } catch (e) {
      if (hotelNow.current === key) setPostingsErr(errorText(e))
    }
    setCheckingPostings(false)
  }

  // The dry run's own choice when Go has it (also after a restart), else the one of this session.
  const dryOf = post?.dryChoice
  const cancelOf = dryOf ? dryOf.cancellationSync : dryCancel
  const onOff = (b: boolean) => (b ? 'on' : 'off')
  const planChange = !gate?.dryRun
    ? ''
    : cancelOf !== undefined && cancelOf !== choice.cancellationSync
      ? `The dry run was made with Cancel reservations ${onOff(cancelOf)}`
      : dryOf && dryOf.combineShares !== choice.combineShares
        ? `The dry run was made with Combine shares ${onOff(dryOf.combineShares)}`
        : ''

  const running = testing ? 'the connection test' : checkingPostings ? 'the posting settings check' : (Object.keys(tasks).find((k) => tasks[k]) ?? '')

  return { checkedFor, setCheckedFor, running, setRunning, planChange, folder, folderText, folderError, setFolder, gate, refreshGate, test, setTest, testing, testErr, testFor, runTest, forgetTest, postings, postingsErr, checkingPostings, checkPostings, mapCheck, setMapCheck, mapHeld, refreshMapHeld, mapCheckKey, setMapCheckKey, choice, setChoice, options, refreshOptions, dryCancel, setDryCancel, post, refreshPost, round, endRound }
}
