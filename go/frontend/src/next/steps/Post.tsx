// Step 5 Post (phase 20d; one card since 20k, decisions.md 2026-11-10). The card follows the
// situation: not ready (the gate's reason and the way to Check or Review), ready (the number of
// records, 1 the first time), posting (one progress line from the
// run's events, Pause, "Stop after the current record"), everything posted. After a post one
// line says what was sent, what failed and what is still to post; Needs attention lists each
// error class with its fix. The counts per kind, the Pending list (errors and what waits; the
// warnings on request, phase 23b), the run files and ✦ AI causes are under Details. A post again is the same card: the files the post sorted out
// of the folder do not close the gate, so the rest is posted without a new Check and Review; a
// file added or changed, or a changed mapping, closes it (user, 2026-11-10). Open steps (N)
// lists the job store's steps that are not done, read again after each post (phase 21d).
import { useEffect, useMemo, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { App, askAI, errorText, EventsOn, failure, Issue, output, Result } from '../../api'
import { IssueTable } from '../../components'
import OpenSteps, { OpenStepsButton, useOpenSteps } from './OpenSteps'
import SentBodies from './SentBodies'
import FailedFiles from './FailedFiles'
import ManualResolve from '../post/ManualResolve'
import { hideResolved } from '../post/resolveModel'
import { verifyAgain, verifyAgainText } from './verifyModel'
import { Summary, troubleshootPrompt } from '../../screens/Post'
import { Hint, Pill, StepHead } from '../parts'
import { operationsOf, OptionsWarning, PostOptions } from './PostOptions'
import type { Migration } from './migration'
import { fileBar, folderLine, folderTiles, kinds, planned, stageLine, type Counts, type FolderTiles as FolderTilesData, type PostBatch } from './postProgress'
import PostSummary from './PostSummary'
import type { ui } from '../../wailsjs/go/models'

interface ReportOut {
  errorClasses: { class: string; count: number; examples: string[] }[]
  csv: string
  byHand?: Record<string, number> // records resolved by hand, whole store (phase 23d)
}

// byHandText names the records resolved by hand per kind: "2 reservations, 1 block".
function byHandText(b: Record<string, number> | undefined): string {
  const names: Record<string, string> = { reservation: 'reservation', block: 'block', arAccount: 'AR account' }
  return Object.entries(b ?? {})
    .filter(([, n]) => n > 0)
    .map(([k, n]) => n + ' ' + (names[k] ?? k) + (n === 1 ? '' : 's'))
    .join(', ')
}

// fixes are the usual fix of each error class seen so far on UAT (job stores and
// docs/decisions.md), the most specific first; a class matches when its text contains one of the
// keys (lower case) or the pattern. Other classes are left to ✦ Ask the AI.
const fixes: { keys: string[]; re?: RegExp; fix: string }[] = [
  { keys: ['gen00041', 'gen09996', 'locked', 'being changed by another user'], fix: 'The record was locked in OPERA Cloud by another user or call. Post again: the tool reads OPERA Cloud first and never sends it twice.' },
  { keys: ['fof01862', 'invalid routing code'], fix: 'The routing code is not set up in OPERA Cloud for this hotel. Map it to a routing code the hotel has in Map codes (or create it in OPERA Cloud), then Check and Review again.' },
  { keys: ['fof00031', 'overlapping instructions'], fix: 'This folio window already has a routing in OPERA Cloud (made by the hotel or an earlier post). Open the reservation’s routing in OPERA Cloud and remove the one that is wrong, then post again.' },
  { keys: ['rsv01630'], fix: 'A routing date is outside the stay. Fix the routing dates in V5, export the reservation again, then Check and Review.' },
  { keys: ['rsv01299', 'codes are not configured'], fix: 'Special request codes are not set up in OPERA Cloud. Map them to configured codes in Map codes (or create them in OPERA Cloud and use Load OC Codes), then Check and Review again.' },
  { keys: ['no more rooms available'], fix: 'The block has no rooms left for that room type and date. Add rooms to the block in OPERA Cloud (the tool never raises a block’s rooms), then post again.' },
  { keys: ['negotiated rate dates overlap'], fix: 'The profile already has this negotiated rate for overlapping dates in OPERA Cloud. Check the rate on the profile there; if it is the same, nothing more is needed. Otherwise end or remove the old one in OPERA Cloud, then post again.' },
  { keys: ['ar account number already belongs'], fix: 'The AR account number is already on another OPERA Cloud profile (often a duplicate profile). Decide which profile keeps it and fix it in OPERA Cloud, then post again.' },
  { keys: ['fof00073', 'authorization'], fix: 'The check-in needs a card authorization. Add the card’s token to tokens.csv (or post the reservation with a payment method that needs none), then post again.' },
  { keys: ['fof00094', 'invalid cashier'], fix: 'The cashier in the posting settings is not valid in OPERA Cloud. Pick a valid one in Step 1, More options.' },
  { keys: ['crm01461', 'invalid phone use type'], fix: 'A phone type is not valid in OPERA Cloud (an email address sent as a phone?). Check the phone and email type mapping in Map codes, then Check and Review again.' },
  { keys: ['par01315'], fix: 'A package needs a Package Wrapper transaction code. Map the V5 package transaction code to the hotel’s wrapper code in Map codes, then Check and Review again.' },
  { keys: ['gen01346', 'json validation error'], fix: 'A field holds a value OPERA Cloud does not accept, often an empty code. Look at the record’s problems in the dry run, fix the mapping or the V5 data, then Check and Review again.' },
  { keys: ['no mapping', 'unmapped', 'not mapped'], fix: 'A V5 code has no OPERA Cloud code. Add it in Map codes, then Check and Review again.' },
  { keys: ['deadline', 'timeout', 'outcome unknown'], re: / 5\d\d\b/, fix: 'OPERA Cloud did not answer in time. The record is checked on the next post and never created twice.' },
  { keys: [], re: /\b40[13]\b/, fix: 'OPERA Cloud refused the credentials. Test the connection in Step 1 and check the hotel’s OHIP keys.' },
  { keys: [], re: /\b(409|429)\b/, fix: 'OPERA Cloud was busy. Post again: the tool reads OPERA Cloud first and never sends a record twice.' },
  { keys: ['not found in the cloud', 'does not exist', 'not configured'], fix: 'A code is missing in OPERA Cloud. Create it there (or map to another code), use Load OC Codes in Map codes, then Check and Review again.' },
]

function fixFor(cls: string): string | undefined {
  const c = cls.toLowerCase()
  return fixes.find((f) => f.keys.some((k) => c.includes(k)) || (f.re && f.re.test(c)))?.fix
}

// CompletionBanner is the completion line on the results (phase 20h): the hotel's mark, or the
// notice that a post came after it. A hotel not marked yet shows nothing here: Next: Verify is
// the way to the completion checks (phase 20k).
// The job store is not safe to post with (phase 32e): in a sync or network folder (confirm or move
// it), or missing or damaged after the hotel has posted (restore the newest backup, or start a
// new store by typing the hotel code: every record posted before is then unknown to the tool).
// Another store posted to this OPERA Cloud hotel last (phase 32m): use this store for the hotel
// from now on, by typing the hotel code.
// The note of what was done goes to the Post card (onDone): the gate opens and this part goes.
function StoreProblem(props: { gate: ui.Gate; hotelId: string; onDone: (note: string) => void }) {
  const { gate } = props
  const [code, setCode] = useState('')
  const [err, setErr] = useState('')
  const run = (f: () => Promise<unknown>, ok: (r: unknown) => string) => {
    setErr('')
    f()
      .then((r) => props.onDone(ok(r)))
      .catch((e) => {
        setErr(errorText(e))
        props.onDone('')
      })
  }
  // The store is still in runs/ and could not be moved to store/ (phase 34a): the reason says
  // why; the move is tried again on the next gate refresh, no button can help.
  if (gate.store === 'move') {
    return null
  }
  if (gate.store === 'sync') {
    return (
      <div className="n-row">
        <button type="button" className="n-btn" onClick={() => run(() => App.AcceptSyncFolder(), () => '')} title="Post with the job store where it is, until the app closes">
          Post from here anyway
        </button>
        {err && <div className="n-msg err">{err}</div>}
      </div>
    )
  }
  const codeOK = code.trim().toUpperCase() === props.hotelId.toUpperCase()
  if (gate.store === 'other') {
    return (
      <>
        <div className="n-row">
          <input className="mono" value={code} onChange={(e) => setCode(e.target.value)} title={`Type the hotel code ${props.hotelId} to use this store`} aria-label="Hotel code to use this store" />
          <button type="button" className="n-btn" disabled={!codeOK} onClick={() => run(() => App.AdoptStore(code), () => 'This job store now posts to the hotel. Records the other store posted are found in OPERA Cloud by the next post, not created again.')} title="Use this hotel folder's store for the hotel from now on. Post from the other store instead if it holds the hotel's posts.">
            Use this store for the hotel
          </button>
        </div>
        {err && <div className="n-msg err">{err}</div>}
      </>
    )
  }
  return (
    <>
      <div className="n-row">
        <button type="button" className="n-btn primary" disabled={!gate.backup} onClick={() => run(() => App.RestoreStore(), (r) => `Restored from ${String(r)}. Records posted after that backup are not in it; the next post reads OPERA Cloud before it creates anything.`)} title={gate.backup ? `Put ${gate.backup} in place of the store` : 'There is no backup'}>
          Restore latest backup{gate.backup ? ` (${gate.backup})` : ''}
        </button>
      </div>
      <div className="n-row">
        <input className="mono" value={code} onChange={(e) => setCode(e.target.value)} title={`Type the hotel code ${props.hotelId} to start a new store`} aria-label="Hotel code to start a new store" />
        <button type="button" className="n-btn" disabled={!codeOK} onClick={() => run(() => App.StartNewStore(code), () => 'A new empty store was started.')} title="Start an empty store. Every record posted before is then unknown to the tool; use it only when no backup helps.">
          Start a new store
        </button>
      </div>
      {err && <div className="n-msg err">{err}</div>}
    </>
  )
}

function CompletionBanner(props: { hotel: ui.HotelCard; onVerify: () => void }) {
  const c = props.hotel.completed
  if (!c) return null
  if (!verifyAgain(props.hotel)) return <div className="n-msg ok">Migration complete: {c.summary}.</div>
  return (
    <section className="n-card" aria-label="Migration complete check">
      <div className="n-row" style={{ width: '100%' }}>
        <strong style={{ flex: '1 1 320px' }}>
          {props.hotel.postedSinceComplete ? 'Posted again after the migration was marked complete' : 'Marked complete, but ' + verifyAgainText(props.hotel)}
          <Hint text="Complete means every future reservation is posted, every V5 booking is found in the extract file, OPERA Cloud availability matches V5, OPERA Cloud was read after the last post, and no step is open in the job store." />
        </strong>
        <button type="button" className="n-btn" onClick={props.onVerify} title="Step 6: the completion checks">
          Open Verify
        </button>
      </div>
    </section>
  )
}

const plural = (n: number, word: string) => `${n} ${word}${n === 1 ? '' : 's'}`

// runTime turns a run ID (yyyyMMdd-HHmmss, maybe -2) into "21 Nov 2026 18:14" for the
// interrupted banner (phase 32d); an ID of another shape is shown as it is.
export function runTime(run: string | undefined): string {
  const m = /^(\d{4})(\d{2})(\d{2})-(\d{2})(\d{2})/.exec(run ?? '')
  if (!m) return run ?? ''
  const months = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec']
  return `${Number(m[3])} ${months[Number(m[2]) - 1] ?? m[2]} ${m[1]} ${m[4]}:${m[5]}`
}

// failedBy counts what a post summary failed or refused as invalid, all kinds (the step bar's
// "N failed" when nothing is left in the folder, phase 20u).
export function failedBy(s: Summary | undefined): number {
  return kinds.reduce((t, k) => {
    const c = (s?.[k.section] as Counts | undefined) ?? {}
    return t + (c.failed ?? 0) + (c.invalid ?? 0)
  }, 0)
}

// leftBy counts what a post summary left to post: waiting, unfinished and not sent records.
function leftBy(s: Summary | undefined): number {
  const kept = Object.values((s?.notSent as Counts | undefined) ?? {}).reduce((t, x) => t + x, 0)
  return kinds.reduce((t, k) => {
    const c = (s?.[k.section] as Counts | undefined) ?? {}
    return t + (c.waiting ?? 0) + (c.unfinished ?? 0)
  }, kept)
}

// FolderTiles: the files of the post by the folder they go to (phase 41b). Failed holds
// Failed_update; Pending holds UPDATE and Ignore (user, 2026-11-27).
function FolderTiles({ t }: { t: FolderTilesData }) {
  const tile = (label: string, n: number, tone: string, title: string) => (
    <div className={'n-tile n-ftile ' + tone} title={title}>
      <span className="n-tile-n">{n}</span>
      <span>{label}</span>
    </div>
  )
  return (
    <div className="n-tiles n-ftiles" aria-label="Files by folder">
      {tile('Success', t.success, 'ok', 'Files whose records are all in OPERA Cloud: moved to Success')}
      {tile('Failed', t.failed, t.failed ? 'bad' : 'ok', 'Files with a record not in OPERA Cloud (refused or invalid): moved to Failed; a refused update of a record in OPERA Cloud goes to Failed_update')}
      {tile('Pending', t.pending, t.pending ? 'warn' : 'ok', 'Files whose records are in OPERA Cloud with a step that waits or was refused: moved to Pending; files set aside go to UPDATE, files with nothing to migrate to Ignore')}
      {!t.final && <span className="n-dim n-ftile-note">So far. A file can still move to Pending in the steps after the reservations (block links, shares, check-ins); the numbers at the end are the folders.</span>}
    </div>
  )
}

export default function Post(props: { m: Migration; hotel: ui.HotelCard; active: boolean; onCheck: () => void; onReview: () => void; onVerify: () => void }) {
  const hotelId = props.hotel.hotelId
  const { folder, choice, gate, refreshGate, post, refreshPost, planChange, endRound } = props.m
  const [count, setCount] = useState('1')
  const [busy, setBusy] = useState(false)
  const [paused, setPaused] = useState(false)
  const [stopping, setStopping] = useState(false)
  // Closing the window during a post (phase 32b): Go holds the close and asks here.
  const [askClose, setAskClose] = useState(false)
  const [closing, setClosing] = useState(false)
  // The live progress (phase 32a): the latest "post-batch", running totals and the last lines.
  const [batch, setBatch] = useState<PostBatch>()
  const [live, setLive] = useState<Result>()
  const [err, setErr] = useState('')
  const [sorted, setSorted] = useState('')
  // What Restore latest backup or Start a new store did (phase 32e), kept once the gate opens.
  const [storeNote, setStoreNote] = useState('')
  const [report, setReport] = useState<ReportOut>()
  const [problems, setProblems] = useState<Issue[]>()
  const [details, setDetails] = useState(false)
  const [showOpen, setShowOpen] = useState(false)
  const [showFailed, setShowFailed] = useState(false) // Post failed files again (phase 35c)
  const [showSummary, setShowSummary] = useState(false) // the end-of-post summary (phase 41b), opens after each post
  const [steps, stepsErr, readSteps] = useOpenSteps(props.hotel.key + '|' + busy + '|' + (post?.lastPost ?? ''), props.active && !busy)
  // Records resolved by hand (phase 23d): their rows leave the Pending list.
  const [byHand, setByHand] = useState<string[]>([])
  const [resolving, setResolving] = useState(false)
  useEffect(() => props.m.setRunning('Manual resolved', resolving), [resolving])
  const readByHand = () =>
    App.ResolvedByHand()
      .then(setByHand)
      .catch(() => setByHand([]))
  useEffect(() => {
    if (props.active && !busy) readByHand()
  }, [props.active, busy, props.hotel.key])
  const listening = useRef(false)

  // The report reads the whole job store (minutes on a large hotel) and no other task can run
  // meanwhile, so an old post's report is read only when asked for.
  const [reporting, setReporting] = useState(false)
  useEffect(() => props.m.setRunning('the report of the last post', reporting), [reporting])
  // The task Go runs now, also one no step started (the start-up check): Post waits for it.
  const [task, setTask] = useState('')
  useEffect(() => {
    if (!props.active || busy) return setTask('')
    let off = false
    const read = () =>
      App.RunningTask()
        .then((t) => !off && setTask(t))
        .catch(() => undefined)
    read()
    const timer = setInterval(read, 1000)
    return () => {
      off = true
      clearInterval(timer)
    }
  }, [props.active, busy])

  // Go runs one command at a time: the step tells the shell while its post runs (20y).
  useEffect(() => props.m.setRunning('the post', busy), [busy])
  useEffect(() => EventsOn('post-batch', (b: PostBatch) => listening.current && setBatch(b)), [])
  useEffect(() => EventsOn('close-requested', () => setAskClose(true)), [])
  useEffect(() => {
    if (!props.active) return
    refreshGate()
    refreshPost()
  }, [props.active, folder])
  // Another folder or hotel: nothing of the other one's post stays on the card (phase 20u).
  useEffect(() => {
    setLive(undefined)
    setSorted('')
    setStoreNote('')
    setReport(undefined)
    setProblems(undefined)
    setErr('')
    setBatch(undefined)
    setCount('1')
  }, [folder, props.hotel.key])

  const n = Number(count)
  const countOK = Number.isInteger(n) && n >= 1
  const ready = !!gate && !gate.reason && !planChange
  const canPost = ready && countOK && !busy && !task && !reporting
  const dry = post?.dryRun as Record<string, unknown> | undefined
  const total = kinds.reduce((t, k) => t + planned(dry, k.section), 0)
  // Shown from the run just made, else from the folder's last post (also after a restart).
  const last = post?.lastPost as Summary | undefined
  const sum: Summary | undefined = output<Summary>(live) ?? last

  // The field offers every record of the folder each time the gate opens (decisions.md
  // 2026-11-24, replaces the one record first of 2026-11-10); the number can still be changed. Each file counts as one record, so the folder's XML
  // files cover all of it, the steps sent again included.
  // What is left: the gate stays open after a post (files that left the folder do not close
  // it), so the last post's own count of waiting, unfinished and not sent records; after a new
  // dry run, that dry run's total.
  // Never more than the XML files in the folder now (each file is one record), so 0 when the
  // folder is empty (phase 20u).
  const files = gate?.files ?? 0
  const empty = !!folder && !!gate && files === 0
  const remaining = Math.min(post?.postAfterDry ? leftBy(last) : total, files)
  useEffect(() => {
    if (ready && !busy) setCount(String(Math.max(files, remaining, 1)))
  }, [ready, remaining, files])
  const all = countOK && n >= Math.max(files, remaining)

  // The records not sent of the folder's last post, also after a restart (the run just made
  // loads its own in start). Its report waits for Show report.
  useEffect(() => {
    if (!props.active || busy || live) return
    setReport(undefined)
    if (last?.out) loadProblems(last.out)
    else setProblems(undefined)
  }, [props.active, last?.run, folder])

  const start = async () => {
    setBusy(true)
    setErr('')
    setBatch(undefined)
    setLive(undefined)
    setReport(undefined)
    setProblems(undefined)
    setSorted('')
    setShowSummary(false)
    setPaused(false)
    setStopping(false)
    listening.current = true
    // Where the time goes after a post (phase 32a), in the console of `wails dev`.
    const t0 = performance.now()
    const mark = (what: string) => console.debug(`step 5: ${what} at ${Math.round(performance.now() - t0)} ms`)
    try {
      const r = await App.PostRecords(folder, choice, n)
      mark('post returned')
      listening.current = false
      setLive(r)
      const s = output<Summary>(r)
      if (s?.out) {
        await sortFiles(s.out)
        mark('files sorted')
        await Promise.all([loadProblems(s.out), loadReport(s.run)])
        mark('problems and report read')
        setShowSummary(true) // user, 2026-11-27: the summary opens by itself after a post
      } else if (failure(r)) {
        setErr('The post could not run: ' + failure(r))
      }
    } catch (e) {
      setErr(errorText(e))
    }
    // Files sorted, problems and report read: a close waiting for this post may go on (32b).
    App.PostFinished().catch(() => undefined)
    listening.current = false
    setBusy(false)
    // The files are sorted: a new round (gate, post state, hotel card and the other steps).
    await endRound()
    mark('round ended')
  }
  // Every file of the run goes to its subfolder at once (decisions.md 2026-11-24): Success,
  // Failed (refused or invalid), UPDATE (in OPERA Cloud, only its update left: refused, phase 37f),
  // Pending (waits, or its answer was lost) and Ignore; only the files the run did not send
  // (a stop) stay in the folder. Files of Failed, UPDATE, Pending and Failed_update whose records are all
  // done by now go to Success. Go marks the run sorted.
  const sortFiles = async (runFolder: string) => {
    try {
      const r = await App.SortPostFiles(folder, runFolder)
      // Every folder with its count (phase 39c, user 2026-11-26).
      setSorted(folderLine(r.moved as Record<string, string[] | undefined> | undefined, r.settled?.length ?? 0, r.left?.length ?? 0))
    } catch (e) {
      setErr('The files were not sorted: ' + errorText(e) + '. Use Sort files to try again.')
    }
  }
  const loadProblems = async (runFolder: string) => {
    try {
      setProblems(JSON.parse(await App.RunProblems(runFolder)) as Issue[])
    } catch {
      setProblems(undefined)
    }
  }
  const loadReport = async (run?: string) => {
    try {
      setReport(output<ReportOut>(await App.Report(run ?? '')))
    } catch {
      setReport(undefined)
    }
  }
  const showReport = async (run: string) => {
    setReporting(true)
    await loadReport(run)
    setReporting(false)
  }
  // After a Manual resolved Apply: the Pending list, the open steps, the gates and the report again.
  const resolved = () => {
    readByHand()
    readSteps()
    refreshGate()
    refreshPost()
    if (report && last?.run) void showReport(last.run)
  }
  const manual = <ManualResolve hotelId={hotelId} active={props.active} onApplied={resolved} onRunning={setResolving} />
  const pending = useMemo(() => hideResolved(problems ?? [], byHand), [problems, byHand])

  // OPERA Cloud stopped answering (phase 32f): Go paused the post and holds the calls under way
  // until Resume or Stop; the app does not try again by itself.
  const outage = busy && !!batch?.pausedReason
  const held = paused || outage
  const pause = () => {
    if (held) {
      App.ResumePost()
      setBatch((b) => b && { ...b, pausedReason: '' })
    } else App.PausePost()
    setPaused(!held)
  }
  const stop = () => {
    App.StopPost()
    setStopping(true)
  }
  const closeAfterPost = () => {
    setAskClose(false)
    setClosing(true)
    setStopping(true)
    App.CloseAfterPost()
  }

  // Phase 41b (user, 2026-11-27): files only, by the folder the sort moves them to, folded into
  // Success, Failed (and Failed_update) and Pending (and UPDATE, Ignore). Live while posting, the
  // exact numbers once the post sent them.
  const tiles = folderTiles(batch, sum as Record<string, unknown> | undefined, busy)
  const open = [tiles?.failed ? `${plural(tiles.failed, 'file')} failed` : '', tiles?.pending ? `${plural(tiles.pending, 'file')} pending` : ''].filter(Boolean).join(', ')
  const bar = fileBar(batch)
  const stage = stageLine(batch)
  // Done only when no XML file is left; a new export in the folder needs Check and Review.
  const allPosted = empty && !!post?.done
  const nothingLeft = empty && !!last && !post?.done
  const classes = report?.errorClasses ?? []

  // The second check (phase 20x): the operations with the dry run's counts. settings.json
  // decides them; Review offers the reset.
  const ops = operationsOf(dry)
  const options = (
    <div className="n-optbox">
      <h3 title="The numbers are from the dry run. The options come from settings.json and cannot be changed here; a changed Cancel reservations needs the dry run again.">Operations</h3>
      <OptionsWarning options={props.m.options} />
      <PostOptions m={props.m} ops={ops} />
      {!ops && <span className="n-dim">The dry run of this folder was made before these were counted: run it again in Review to see the numbers.</span>}
    </div>
  )

  // On the body, so it shows on whichever step is open.
  const closeDialog =
    askClose &&
    createPortal(
      <div className="modal-back">
        <div className="modal" role="dialog" aria-modal="true" aria-labelledby="close-post-title">
          <h3 id="close-post-title">A post is running</h3>
          <p className="sub">
            Closing now would cut off the records being sent. The app can stop after the records being sent, sort the files and then close. The rest stays in the folder for the next post.
          </p>
          <div className="row" style={{ justifyContent: 'flex-end', marginTop: 14 }}>
            <button className="b" onClick={() => setAskClose(false)}>
              Keep posting
            </button>
            <button className="b primary" onClick={closeAfterPost}>
              Stop after the current records, then close
            </button>
          </div>
        </div>
      </div>,
      document.body,
    )

  return (
    <>
      {closeDialog}
      <StepHead
        title="Post to OPERA Cloud"
        hint="Send the records to OPERA Cloud. Posting cannot be undone. After the post every file goes to its subfolder: Success, Failed, UPDATE (in OPERA Cloud, only the update is left), Pending (waits) or Ignore. What failed or waits is in the Pending list under Details."
        note={!busy && sum && open ? open : undefined}
        back={{ label: 'Back: Review', title: 'Step 4: the dry run', onClick: props.onReview, step: 3 }}
        next={{ label: 'Next: Verify', title: 'Step 6: check that the migration is complete', onClick: props.onVerify, primary: !allPosted, step: 5 }}
      />

      <section className="n-card n-form">
        {!busy && sum && tiles && (
          <div className="n-lastpost">
            <div className="n-row">
              <span className="n-dim">Last post: {plural(tiles.processed, 'file')} processed</span>
              <button type="button" className="n-btn" onClick={() => setShowSummary(true)} title="Files per folder and records per kind of the last post, with Export CSV">
                Summary
              </button>
            </div>
            <FolderTiles t={tiles} />
          </div>
        )}
        {!busy && sum && !tiles && !sum.interrupted && (
          <div className="n-row">
            <span className="n-dim">Last post: made before the files were counted by folder; the next post shows them.</span>
            <button type="button" className="n-btn" onClick={() => setShowSummary(true)} title="Records per kind of the last post, with Export CSV">
              Summary
            </button>
          </div>
        )}
        {busy ? (
          <>
            <h2>{closing ? 'Closing after the current records…' : stopping ? 'Stopping…' : outage ? 'Paused: OPERA Cloud is not answering' : paused ? 'Paused' : 'Posting'}</h2>
            {outage && !stopping && (
              <p>
                {batch?.pausedReason}. The records under way wait and nothing new starts. When OPERA Cloud answers again, Resume; or Stop, and the records left stay in the folder for the next post.
              </p>
            )}
            <div className="n-bar n-bar-big" role="progressbar" aria-label="Files processed" aria-valuemin={0} aria-valuemax={bar?.total ?? 0} aria-valuenow={bar?.done ?? 0}>
              <span style={{ width: bar ? Math.min(100, (100 * bar.done) / bar.total) + '%' : '0%' }} />
            </div>
            <div className="n-row n-postcount">
              <b>{bar ? `${bar.done} of ${plural(bar.total, 'file')} processed` : 'Starting…'}</b>
              {stage && <span className="n-dim">{stage}</span>}
            </div>
            {tiles && <FolderTiles t={tiles} />}
            <div className="n-row">
              <button type="button" className="n-btn" onClick={pause} disabled={stopping} title={held ? 'Go on with the next records' : 'Hold the next records; the ones being sent finish'}>
                {held ? 'Resume' : 'Pause'}
              </button>
              <button type="button" className="n-btn" onClick={stop} disabled={stopping} title="The records being sent finish with their own steps; nothing new starts. Block links, shares and check-ins wait for the next post.">
                {stopping ? 'Stopping after the current record…' : 'Stop after the current record'}
              </button>
            </div>
          </>
        ) : allPosted ? (
          <div className="n-row">
            <Pill tone="ok">Everything is posted</Pill>
            <button type="button" className="n-btn primary" onClick={props.onVerify} title="Step 6: check that the migration is complete">
              Next: Verify
            </button>
          </div>
        ) : nothingLeft ? (
          <>
            <h2>Nothing left to post</h2>
            <p>No XML file is left in the folder; the failed files are in its Failed folder (UPDATE when the record is in OPERA Cloud and only its update was refused) and the waiting ones in Pending. Fix what Needs attention lists, then use Post failed files again (or put the next export in the folder) and Check.</p>
          </>
        ) : ready ? (
          <>
            <h2>Ready to post</h2>
            <p>
              {post?.postAfterDry ? `${plural(remaining, 'record')} left to post. ` : total > 0 ? `The dry run plans ${plural(total, 'record')}. ` : ''}
            </p>
            {options}
            <label title="How many records to send now, in the order of the dry run (profiles, packages, rates, blocks, reservations, stays). Each file counts as one record, with its own extra steps. The next post goes on with the rest.">
              <span>Number of records</span>
              <input className="mono" type="number" min={1} step={1} value={count} onChange={(e) => setCount(e.target.value)} style={{ maxWidth: 140 }} />
            </label>
            {task && <div className="n-dim">Please wait: {task} is running.</div>}
            <div className="n-row">
              <button type="button" className="n-btn primary" onClick={start} disabled={!canPost} title={task ? `Wait: ${task} is running` : !countOK ? 'A whole number of at least 1' : 'Sends the records to OPERA Cloud. This cannot be undone.'}>
                {all ? `Post all (${n})` : `Post ${countOK ? n : 'X'} record${n === 1 ? '' : 's'}`}
              </button>
            </div>
          </>
        ) : (
          <>
            <h2>Not ready to post</h2>
            {planChange ? (
              <>
                <div className="n-msg err">{planChange}: run the dry run again in Review, or set the option back.</div>
                {options}
              </>
            ) : (
              <p>{gate?.reason || (folder ? 'Check and Review run first.' : 'Choose the export folder in Step 2 first.')}</p>
            )}
            {gate?.store ? (
              <StoreProblem
                gate={gate}
                hotelId={hotelId}
                onDone={(note) => {
                  setStoreNote(note)
                  refreshGate()
                }}
              />
            ) : (
              <div className="n-row">
                <button type="button" className="n-btn primary" onClick={gate?.validated || planChange ? props.onReview : props.onCheck} title="Check and Review run again after a file, the mapping or the settings changed">
                  {gate?.validated || planChange ? 'Go to Review' : 'Go to Check'}
                </button>
              </div>
            )}
          </>
        )}
        {storeNote && <div className="n-msg ok">{storeNote}</div>}
        {err && <div className="n-msg err">{err}</div>}
        {!busy && (steps?.open ?? 0) > 0 && (
          <div className="n-row">
            <span className="n-dim">Steps not done in the job store:</span>
            <OpenStepsButton result={steps} open={showOpen} onToggle={() => setShowOpen(!showOpen)} />
          </div>
        )}
        {!busy && !live && last?.interrupted !== true && (post?.unsorted ?? 0) > 0 && !!last?.out && (
          <div className="n-row">
            <span>
              {plural(post?.unsorted ?? 0, 'file')} of the last post {post?.unsorted === 1 ? 'is' : 'are'} still in the folder.
            </span>
            <button type="button" className="n-btn primary" onClick={() => sortFiles(last.out ?? '').then(endRound)} title="Move each file of the last post to Success, Failed, UPDATE, Pending or Ignore; files of Failed, UPDATE and Pending whose records are all done now go to Success">
              Sort files
            </button>
          </div>
        )}
        {!busy && !!folder && (
          <div className="n-row">
            <button type="button" className="n-btn" aria-expanded={showFailed} onClick={() => setShowFailed(!showFailed)} title="List the files of the Failed, UPDATE and Pending folders and move them back, to post their failed or waiting steps again without a new export">
              Post failed files again…
            </button>
          </div>
        )}
      </section>

      {!busy && showSummary && sum && <PostSummary sum={sum as Record<string, unknown>} sorted={sorted} onClose={() => setShowSummary(false)} />}
      {!busy && showOpen && <OpenSteps result={steps} error={stepsErr} onClose={() => setShowOpen(false)} onRefresh={readSteps} action={manual} />}
      {!busy && showFailed && !!folder && <FailedFiles folder={folder} onRestored={() => void endRound()} onClose={() => setShowFailed(false)} />}

      {!busy && !live && last?.interrupted === true && (
        <section className="n-card" aria-label="Interrupted post">
          <div className="n-msg err">
            The post of {runTime(last.run)} was interrupted: the app or the PC stopped while it ran. What it sent is in the job store, and the next post checks the records it left
            unfinished before sending anything.
          </div>
          <div className="n-row">
            <button type="button" className="n-btn primary" onClick={() => sortFiles(last.out ?? '').then(endRound)} title="Move each file to Success, Failed, UPDATE, Pending or Ignore; only the files the post did not send stay">
              Sort files
            </button>
            <button type="button" className="n-btn" onClick={() => App.OpenRunFolder(last.out ?? '').catch((e) => setErr(errorText(e)))} title="Open the run folder: summary, problems, post.log and the file outcomes">
              Open run folder
            </button>
          </div>
          {sorted && <div className="n-msg ok">{sorted}</div>}
        </section>
      )}

      {!busy && sum && <CompletionBanner hotel={props.hotel} onVerify={props.onVerify} />}

      {!busy && !report && !!sum?.run && (
        <section className="n-card">
          <div className="n-row">
            <button type="button" className="n-btn" onClick={() => showReport(sum.run ?? '')} disabled={reporting || !!task} title="What failed in the last post and how to fix it. On a large hotel this takes minutes, and nothing else can run meanwhile.">
              {reporting ? 'Reading the report…' : 'Show report of the last post'}
            </button>
            <span className="n-dim">On a large hotel this can take minutes.</span>
          </div>
        </section>
      )}

      {!busy && classes.length > 0 && (
        <section className="n-card">
          <h2>Needs attention ({classes.reduce((t, c) => t + c.count, 0)})</h2>
          <div className="n-tablebox">
            <table className="n-table n-list">
              <thead>
                <tr>
                  <th>Records</th>
                  <th>What to do</th>
                  <th>Examples</th>
                </tr>
              </thead>
              <tbody>
                {classes.map((c) => (
                  <tr key={c.class}>
                    <td>{c.count}</td>
                    <td>
                      {fixFor(c.class) ?? (
                        <button type="button" className="n-btn" onClick={() => askAI(`Explain error class "${c.class}" of the last post (examples ${c.examples.join(', ')}) and how to fix it.`)}>
                          ✦ Ask the AI
                        </button>
                      )}
                      <div className="n-dim mono">{c.class}</div>
                    </td>
                    <td className="mono">{c.examples.join(', ')}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </section>
      )}

      {(busy || sum) && (
        <section className="n-card n-more">
          <button type="button" className="n-disclose" aria-expanded={details} onClick={() => setDetails(!details)} title="The Pending list (what failed or waits, and why; warnings on request), the run files and the AI's error report">
            <span>Details (Pending list, run files, AI causes, sent bodies)</span>
            <span aria-hidden="true">{details ? '−' : '+'}</span>
          </button>
          {details && (
            <div className="n-old n-details">
              {!busy && sum && (
                <div className="n-row">
                  {sum.run && <span className="n-dim mono">run {sum.run}</span>}
                  {sum.out && (
                    <button type="button" className="n-btn" onClick={() => App.OpenRunFolder(sum.out ?? '').catch((e) => setErr(errorText(e)))} title="Open the run folder: summary, problems, file outcomes, report.csv and the requests sent">
                      Run files
                    </button>
                  )}
                  {sum.run && (
                    <button type="button" className="n-btn" onClick={() => askAI(troubleshootPrompt(sum.run ?? '', folder))} title="Ask the AI assistant to find the causes and write an error report for this run">
                      ✦ AI causes
                    </button>
                  )}
                </div>
              )}
              {!busy && sorted && <div className="n-msg ok">{sorted}</div>}
              {!busy && report && <div className="n-dim mono">Error report: {report.csv}</div>}
              {!busy && byHandText(report?.byHand) && <div className="n-dim">Resolved by hand (in the job store): {byHandText(report?.byHand)}</div>}
              {busy && (batch?.lines.length ?? 0) > 0 && <pre className="log" style={{ maxHeight: 180, overflow: 'auto' }}>{batch?.lines.join('\n')}</pre>}
              {!busy && (
                <>
                  <div className="n-row" style={{ alignItems: 'center', gap: 12, flexWrap: 'wrap' }}>
                    <h3 style={{ margin: 0 }}>Pending list</h3>
                    {!showOpen && manual}
                  </div>
                  {pending.hidden > 0 && (
                    <div className="n-dim">
                      {pending.hidden} {pending.hidden === 1 ? 'row' : 'rows'} resolved by hand since this post {pending.hidden === 1 ? 'is' : 'are'} left out.
                    </div>
                  )}
                  {pending.rows.length > 0 ? <IssueTable issues={pending.rows} /> : <div className="n-dim">Nothing pending from this post.</div>}
                  <SentBodies run={sum?.run} />
                </>
              )}
            </div>
          )}
        </section>
      )}
    </>
  )
}
