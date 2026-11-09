// Step 5 Post (phase 20d): confirm (type the hotel code, "Post X records", 1 by default), then
// the progress of the run from its own events (done and failed per kind, the totals from the
// dry run), Pause and "Stop after the current record", then the results: counts, the files
// sorted as in the current Post screen, the report with its error classes and a fix for each,
// the run files, ✦ AI causes, and Retry. Retry is a post again: the post itself moves files,
// so the gate sends the user through Check and Review first (user, 2026-11-07).
import { useEffect, useRef, useState } from 'react'
import { App, askAI, errorText, EventsOn, failure, Issue, output, Result } from '../../api'
import { IssueTable } from '../../components'
import { Summary, SummaryPanel, troubleshootPrompt } from '../../screens/Post'
import { sameFolder } from '../../screens/Validate'
import { Hint, Pill } from '../parts'
import type { Migration } from './migration'
import type { ui } from '../../wailsjs/go/models'

type Counts = Record<string, number>
interface PostEvent {
  kind: string
  outcome: string
  file: string
  srcId: string
}
interface ReportOut {
  errorClasses: { class: string; count: number; examples: string[] }[]
  csv: string
}

// The kinds of the post's events and their section in the summaries.
const kinds: { kind: string; section: string; label: string }[] = [
  { kind: 'profile', section: 'profiles', label: 'Profiles' },
  { kind: 'package', section: 'packages', label: 'Packages' },
  { kind: 'rate', section: 'rates', label: 'Rates' },
  { kind: 'block', section: 'blocks', label: 'Blocks' },
  { kind: 'reservation', section: 'reservations', label: 'Reservations' },
  { kind: 'cancel', section: 'cancels', label: 'Cancels' },
  { kind: 'stay', section: 'stays', label: 'Stays' },
]
const failedOutcomes = ['failed', 'invalid']
const waitingOutcomes = ['waiting', 'unfinished']

// planned is what the dry run will send of one kind: a profile inside a reservation file is not
// a record of its own (with a record limit it is never created, user 2026-11-07).
function planned(dry: Record<string, unknown> | undefined, section: string): number {
  const v = dry?.[section]
  if (typeof v === 'number') return v // cancels
  const c = v as Counts | undefined
  if (!c) return 0
  return (c.planned ?? 0) + (c.updates ?? 0) - (section === 'profiles' ? c.fromReservations ?? 0 : 0)
}

// fixes are the usual fix of each error class seen so far on UAT (job stores and
// docs/decisions.md), the most specific first; a class matches when its text contains one of the
// keys (lower case) or the pattern. Other classes are left to ✦ Ask the AI.
const fixes: { keys: string[]; re?: RegExp; fix: string }[] = [
  { keys: ['gen00041', 'gen09996', 'locked', 'being changed by another user'], fix: 'The record was locked in OPERA Cloud by another user or call. Post again: the tool reads OPERA Cloud first and never sends it twice.' },
  { keys: ['fof01862', 'invalid routing code'], fix: 'The routing code is not set up in OPERA Cloud for this hotel. Map it to a routing code the hotel has in Map codes (or create it in OPERA Cloud), then Check and Review again.' },
  { keys: ['fof00031', 'overlapping instructions'], fix: 'This folio window already has a routing in OPERA Cloud (made by the hotel or an earlier post). Open the reservation’s routing in OPERA Cloud and remove the one that is wrong, then post again.' },
  { keys: ['rsv01630'], fix: 'A routing date is outside the stay. Fix the routing dates in V5, export the reservation again, then Check and Review.' },
  { keys: ['rsv01299', 'codes are not configured'], fix: 'Special request codes are not set up in OPERA Cloud. Map them to configured codes in Map codes (or create them in OPERA Cloud and load the cloud lists), then Check and Review again.' },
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
  { keys: ['not found in the cloud', 'does not exist', 'not configured'], fix: 'A code is missing in OPERA Cloud. Create it there (or map to another code), load the cloud lists in Map codes, then Check and Review again.' },
]

export function fixFor(cls: string): string | undefined {
  const c = cls.toLowerCase()
  return fixes.find((f) => f.keys.some((k) => c.includes(k)) || (f.re && f.re.test(c)))?.fix
}

// CompletionBanner is the mock-up's completion line on the results (phase 20h): the hotel's
// mark, or what Step 6 Verify found open the last time it ran.
function CompletionBanner(props: { hotel: ui.HotelCard; verified?: ui.VerifyResult; onVerify: () => void }) {
  const c = props.hotel.completed
  if (c && !props.hotel.postedSinceComplete) return <div className="n-msg ok">Migration complete: {c.summary}.</div>
  const open = props.verified?.checks.filter((x) => !x.pass).map((x) => x.label)
  return (
    <section className="n-card" aria-label="Migration complete check">
      <div className="n-row" style={{ width: '100%' }}>
        <div style={{ flex: '1 1 320px' }}>
          <strong>
            {c ? 'Posted again after the migration was marked complete' : 'Migration not complete yet'}
            <Hint text="Complete means every future reservation is posted, every V5 booking is found in the extract file, OPERA Cloud availability matches V5, and OPERA Cloud was read after the last post." />
          </strong>
          {open && open.length > 0 && <div className="n-dim">Open: {open.join('; ')}</div>}
        </div>
        <button type="button" className="n-btn" onClick={props.onVerify} title="Step 6: the completion checks">
          Open Verify
        </button>
      </div>
    </section>
  )
}

export default function Post(props: {
  m: Migration
  hotel: ui.HotelCard
  verified?: ui.VerifyResult
  active: boolean
  onCheck: () => void
  onReview: () => void
  onVerify: () => void
}) {
  const hotelId = props.hotel.hotelId
  const { folder, choice, gate, refreshGate, post, refreshPost, dryCancel } = props.m
  const [code, setCode] = useState('')
  const [count, setCount] = useState('1')
  const [busy, setBusy] = useState(false)
  const [paused, setPaused] = useState(false)
  const [stopping, setStopping] = useState(false)
  const [events, setEvents] = useState<PostEvent[]>([])
  const [live, setLive] = useState<Result>()
  const [err, setErr] = useState('')
  const [sorted, setSorted] = useState('')
  const [report, setReport] = useState<ReportOut>()
  const [problems, setProblems] = useState<Issue[]>()
  const [lines, setLines] = useState<string[]>([])
  const listening = useRef(false)

  useEffect(() => EventsOn('post', (e: PostEvent) => listening.current && setEvents((es) => [...es, e])), [])
  useEffect(() => EventsOn('log', (l: string) => listening.current && setLines((ls) => [...ls.slice(-300), l])), [])
  useEffect(() => {
    if (!props.active) return
    refreshGate()
    refreshPost()
  }, [props.active, folder])

  const n = Number(count)
  const countOK = Number.isInteger(n) && n >= 1
  const codeOK = code.trim().toUpperCase() === hotelId.toUpperCase()
  const cancelDiffers = dryCancel !== undefined && dryCancel !== choice.cancellationSync
  const canPost = !!gate && !gate.reason && countOK && codeOK && !busy && !cancelDiffers
  const dry = post?.dryRun as Record<string, unknown> | undefined
  const total = kinds.reduce((t, k) => t + planned(dry, k.section), 0)
  // Shown from the run just made, else from the folder's last post (also after a restart).
  const sum: Summary | undefined = output<Summary>(live) ?? (post?.lastPost as Summary | undefined)
  const notSent = (sum?.notSent as Counts | undefined) ?? {}
  const notSentTotal = Object.values(notSent).reduce((t, x) => t + x, 0)

  const start = async () => {
    setBusy(true)
    setErr('')
    setEvents([])
    setLines([])
    setLive(undefined)
    setReport(undefined)
    setProblems(undefined)
    setSorted('')
    setPaused(false)
    setStopping(false)
    listening.current = true
    try {
      const r = await App.PostRecords(folder, choice, n, code)
      listening.current = false
      setLive(r)
      const s = output<Summary>(r)
      if (s?.out) {
        await sortFiles(s.out)
        await loadProblems(s.out)
        await loadReport(s.run)
      } else if (failure(r)) {
        setErr('The post could not run: ' + failure(r))
      }
    } catch (e) {
      setErr(errorText(e))
    }
    listening.current = false
    setBusy(false)
    setCode('') // the next post is confirmed again
    await refreshGate()
    await refreshPost()
  }
  // Success, Failed, Ignore and UPDATE files are moved at once, as in the current Post screen;
  // Pending files (not sent, waiting, unfinished) stay in the folder for the next post.
  const sortFiles = async (runFolder: string) => {
    try {
      const outcome = (await App.RunFiles(runFolder)) ?? {}
      const of = (o: string) => Object.keys(outcome).filter((f) => outcome[f] === o && sameFolder(f, folder))
      const done = (await App.MoveFiles(folder, of('Success'), 'Success')) ?? []
      const failed = (await App.MoveFiles(folder, of('Failed'), 'Failed')) ?? []
      const ignored = (await App.MoveFiles(folder, of('Ignore'), 'Ignore')) ?? []
      const updates = (await App.MoveFiles(folder, of('Update'), 'UPDATE')) ?? []
      const waiting = of('Pending')
      setSorted(
        `${done.length} file${done.length === 1 ? '' : 's'} moved to Success, ${failed.length} to Failed` +
          (ignored.length ? `, ${ignored.length} to Ignore` : '') +
          (updates.length ? `, ${updates.length} to UPDATE` : '') +
          (waiting.length ? `; ${waiting.length} left in the folder (not sent yet, waiting or unfinished)` : '') +
          '.',
      )
    } catch (e) {
      setErr('The files were not sorted: ' + errorText(e))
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
  const pause = () => {
    if (paused) App.ResumePost()
    else App.PausePost()
    setPaused(!paused)
  }
  const stop = () => {
    App.StopPost()
    setStopping(true)
  }
  // Retry is a post again; after a post the folder changed, so the gate sends the user back.
  const retry = () => {
    if (gate && !gate.reason) {
      setLive(undefined)
      return
    }
    props.onCheck()
  }

  // Progress per kind: from the events while posting, else from the summary shown.
  const progress = kinds
    .map((k) => {
      const of = events.filter((e) => e.kind === k.kind)
      const c = (sum?.[k.section] as Counts | undefined) ?? {}
      const fromSum = !busy && !!sum
      const failed = fromSum ? (c.failed ?? 0) + (c.invalid ?? 0) : of.filter((e) => failedOutcomes.includes(e.outcome)).length
      const waiting = fromSum ? (c.waiting ?? 0) + (c.unfinished ?? 0) : of.filter((e) => waitingOutcomes.includes(e.outcome)).length
      const kept = fromSum ? notSent[k.section] ?? 0 : of.filter((e) => e.outcome === 'notSent').length
      const created = fromSum ? (c.created ?? 0) + (c.updated ?? 0) + (c.cancelled ?? 0) : of.filter((e) => ['created', 'updated'].includes(e.outcome)).length
      const done = fromSum ? created + (c.matched ?? 0) + (c.skipped ?? 0) : of.length - failed - waiting - kept
      return { ...k, total: planned(dry, k.section), done, created, failed, waiting, kept }
    })
    .filter((p) => p.total + p.done + p.failed + p.waiting + p.kept > 0)
  const sentNow = events.filter((e) => ['created', 'updated'].includes(e.outcome)).length

  return (
    <>
      <h1>Post to OPERA Cloud<Hint text="Send the records to OPERA Cloud. Posting cannot be undone: post one record first, check it in OPERA Cloud, then post the rest." /></h1>

      <section className="n-card n-form">
        <h2>Confirm</h2>
        <div className="n-row">
          <span className="n-dim">Post gate:</span>
          <Pill tone={gate?.validated ? 'ok' : 'bad'}>{gate?.validated ? 'Online check clean' : 'Online check needed'}</Pill>
          <Pill tone={gate?.dryRun ? 'ok' : 'bad'}>{gate?.dryRun ? 'Dry run clean' : 'Dry run needed'}</Pill>
          {total > 0 && <span className="n-dim">The dry run plans {total} records.</span>}
        </div>
        {gate?.reason && (
          <div className="n-row">
            <span className="n-dim">{gate.reason}</span>
            <button type="button" className="n-btn" onClick={gate.validated ? props.onReview : props.onCheck} title="Check and Review run again before a post">
              {gate.validated ? 'Go to Review' : 'Go to Check'}
            </button>
          </div>
        )}
        {cancelDiffers && <div className="n-msg err">The dry run was made with Cancel reservations {dryCancel ? 'on' : 'off'}: run the dry run again in Review.</div>}
        <label title="How many records to send now, in the order of the dry run (profiles, packages, rates, blocks, reservations, stays). Each file counts as one record, with its own extra steps. The next post goes on with the rest.">
          <span>Number of records</span>
          <input className="mono" type="number" min={1} step={1} value={count} onChange={(e) => setCount(e.target.value)} disabled={busy} style={{ maxWidth: 140 }} />
        </label>
        <label title="Type the OPERA Cloud Hotel ID of this hotel to confirm the post.">
          <span>Type the hotel code {hotelId} to confirm</span>
          <input className="mono" value={code} onChange={(e) => setCode(e.target.value)} disabled={busy} placeholder={hotelId} />
        </label>
        <div className="n-row">
          <button type="button" className="n-btn primary" onClick={start} disabled={!canPost} title={gate?.reason || (!codeOK ? 'Type the hotel code first' : !countOK ? 'A whole number of at least 1' : 'Sends the records to OPERA Cloud')}>
            {busy ? 'Posting…' : `Post ${countOK ? n : 'X'} record${n === 1 ? '' : 's'}`}
          </button>
          {busy && (
            <>
              <button type="button" className="n-btn" onClick={pause} disabled={stopping} title={paused ? 'Go on with the next records' : 'Hold the next records; the ones being sent finish'}>
                {paused ? 'Resume' : 'Pause'}
              </button>
              <button type="button" className="n-btn" onClick={stop} disabled={stopping} title="The records being sent finish with their own steps; nothing new starts. Block links, shares and check-ins wait for the next post.">
                {stopping ? 'Stopping after the current record…' : 'Stop after the current record'}
              </button>
            </>
          )}
        </div>
        {err && <div className="n-msg err">{err}</div>}
      </section>

      {(busy || sum) && progress.length > 0 && (
        <section className="n-card">
          <div className="n-row" style={{ width: '100%' }}>
            <h2>{busy ? (paused ? 'Paused' : stopping ? 'Stopping…' : 'Posting') : 'Last post'}</h2>
            {busy && (
              <span className="n-dim">
                {sentNow} of {Math.min(n, total || n)} records sent
              </span>
            )}
            {!busy && sum?.run && <span className="n-dim mono">run {sum.run}</span>}
            {!busy && post?.done && !live && <Pill tone="ok">Posted</Pill>}
          </div>
          <div className="n-tiles" aria-label="Progress per kind">
            {progress.map((p) => (
              <div key={p.kind} className={'n-tile ' + (p.failed || p.waiting ? 'bad' : 'ok')} title={`dry run ${p.total}; done ${p.done} (sent now ${p.created}); failed ${p.failed}; waiting or unfinished ${p.waiting}; not sent yet ${p.kept}`}>
                <span className="n-tile-n">
                  {p.done}
                  {p.total > 0 && <span className="n-dim"> / {p.total}</span>}
                </span>
                <span>{p.label}</span>
                {p.failed > 0 && <span className="n-dim">{p.failed} failed</span>}
                {p.waiting > 0 && <span className="n-dim">{p.waiting} waiting</span>}
                {p.kept > 0 && <span className="n-dim">{p.kept} not sent yet</span>}
              </div>
            ))}
          </div>
          {!busy && notSentTotal > 0 && (
            <p className="n-dim">
              {notSentTotal} record{notSentTotal === 1 ? '' : 's'} not sent yet{sum?.stopped ? ' (stopped)' : ''}
              <Hint text="The next post goes on with them. Check and Review run again first." />
            </p>
          )}
          {busy && lines.length > 0 && <pre className="log n-old" style={{ width: '100%', maxHeight: 180, overflow: 'auto' }}>{lines.slice(-12).join('\n')}</pre>}
        </section>
      )}

      {!busy && sum && (
        <>
          <CompletionBanner hotel={props.hotel} verified={props.verified} onVerify={props.onVerify} />
          {sorted && <div className="n-msg ok">{sorted}</div>}
          <section className="n-card">
            <div className="n-row" style={{ width: '100%' }}>
              <h2>Results</h2>
              <span style={{ flex: 1 }} />
              {sum.run && (
                <button type="button" className="n-btn" onClick={() => loadReport(sum.run)} title="Counts per status and the error classes of this run; writes report.csv into the run folder">
                  Report
                </button>
              )}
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
              <button type="button" className="n-btn primary" onClick={retry} title="Post again: Check and Review run first when the folder or the mapping changed">
                Retry
              </button>
            </div>
            <div className="n-old" style={{ width: '100%' }}>
              <SummaryPanel title={'Post ' + (sum.run ?? '')} s={sum} />
            </div>
          </section>
        </>
      )}

      {!busy && report && (
        <section className="n-card n-old">
          <h2>Errors and how to fix them</h2>
          <p className="sub mono">Error report: {report.csv}</p>
          {report.errorClasses.length === 0 ? (
            <div className="n-msg ok">No failed or unfinished records.</div>
          ) : (
            <table style={{ width: '100%' }}>
              <thead>
                <tr>
                  <th>Count</th>
                  <th>Error class</th>
                  <th>Fix</th>
                  <th>Examples</th>
                </tr>
              </thead>
              <tbody>
                {report.errorClasses.map((c) => (
                  <tr key={c.class}>
                    <td>{c.count}</td>
                    <td className="mono">{c.class}</td>
                    <td>
                      {fixFor(c.class) ?? (
                        <button type="button" className="b" onClick={() => askAI(`Explain error class "${c.class}" of the last post (examples ${c.examples.join(', ')}) and how to fix it.`)}>
                          ✦ Ask the AI
                        </button>
                      )}
                    </td>
                    <td className="mono">{c.examples.join(', ')}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </section>
      )}

      {!busy && problems && problems.length > 0 && (
        <section className="n-card n-old">
          <h2>Not sent, and why</h2>
          <div style={{ width: '100%' }}>
            <IssueTable issues={problems} />
          </div>
        </section>
      )}

      <footer className="n-foot">
        <button type="button" className="n-btn" onClick={props.onReview} title="Step 4: the dry run">
          Back: Review
        </button>
        <button type="button" className="n-btn primary" onClick={props.onVerify} title="Step 6: check that the migration is complete">
          Next: Verify
        </button>
      </footer>
    </>
  )
}
