// Step 2 Check (phase 20c; for the casual user, phase 20m): one Check, the files alone (offline
// validate, no cloud call) then with the mapping and the OPERA Cloud lists (online validate,
// read-only), the same App.Validate calls as before, so the Post gate and the file sorting are
// unchanged. It runs by itself when the step opens with a folder and no check holds, once per
// folder and round; a failure waits for Check again. One card follows the situation with one
// outcome line; Needs attention says what to fix first (codes to map, files that cannot be
// read, other errors grouped, then one button to move the Failed, Ignore and Update files out);
// the rarely changed choices are under Options and the file list, problems and logs under
// Details. Files the last post left Pending are one line.
import { useEffect, useRef, useState } from 'react'
import { App, askAI, errorText, EventsOn, failure, Issue, output, Result } from '../../api'
import { FolderPicker, IssueTable, Log, ResultFrom, ResultMeta, resultMeta, staleReason, SubfolderBox } from '../../components'
import { FilesPanel, Outcome, sortFiles } from '../../screens/Validate'
import MoveSorted from '../../screens/MoveSorted'
import MovePending from '../../screens/MovePending'
import { Attention, AttentionItem, Disclose, Pill, StepHead, Tone, useStored } from '../parts'
import type { Migration } from './migration'
import { bucketField } from './ChildBuckets'
import { checkPercent, explainGroup, groupErrors, outcomeLine, plural, unreadableFiles } from './checkModel'
import { countIssues } from '../../issueModel'

// One saved Include subfolders value for the step (it was one per check before 20m).
const subfolderKey = 'validateMapping'

// CheckEvent is one step of a validate's progress (App.Validate's "check" event, Go ui.CheckEvent).
type CheckEvent = { percent: number; part: string; done: number; total: number }

const partText: Record<string, string> = {
  lists: 'Reading the OPERA Cloud lists',
  files: 'Reading the files',
  cloud: 'Checking blocks and availability in OPERA Cloud',
  shifts: 'Checking the blocks that move',
}

// Next leads to Map, never past it (20s): Map's mapping check runs when that step opens, so
// skipping it left Map codes "Not checked".
export default function Check(props: { m: Migration; active: boolean; onBack: () => void; onNext: () => void }) {
  const { m } = props
  const { folder, folderText, folderError, setFolder, gate, refreshGate, choice, setChoice } = m
  const [offRes, setOffRes] = useState<Result>() // the files alone
  const [onRes, setOnRes] = useState<Result>() // with OPERA Cloud; holds the offline problems too
  const [meta, setMeta] = useState<ResultMeta>()
  const [subfolders, setSubfolders] = useState(false)
  const [subLoaded, setSubLoaded] = useState(false)
  const [force, setForce] = useState(false)
  const [ranForce, setRanForce] = useState(false)
  const [offlineOnly, setOfflineOnly] = useStored('n-check-offline', false)
  const [stopped, setStopped] = useState(false)
  const [busy, setBusy] = useState(false)
  const [pct, setPct] = useState(0)
  const [event, setEvent] = useState<CheckEvent>()
  const [err, setErr] = useState('')
  const [moving, setMoving] = useState(false)
  const [moved, setMoved] = useState('')
  const [stale, setStale] = useState('')
  const [show, setShow] = useState<'all' | Outcome>('all')
  // autoFor is the folder and round of the last check started by itself (kept before it
  // starts, so a failure is not tried again by itself).
  const [autoFor, setAutoFor] = useState('')
  // The OPERA Cloud lists the checks read: loaded once by the online check (when there are none
  // or they are older than 24 h), saved, and read by Map, the dry run and the post. Reload lists
  // loads them again, then checks again.
  const [lists, setLists] = useState<{ set: boolean; ageMinutes: number; loadedAt: string; stale: boolean }>()
  const [loadingLists, setLoadingLists] = useState(false)
  const running = useRef(false)
  const stopRef = useRef(false)
  // Which run of the Check the "check" events belong to; none while no check of ours runs.
  const phase = useRef<'offline' | 'online' | undefined>(undefined)
  const onlyRef = useRef(false)

  useEffect(
    () =>
      EventsOn('check', (e: CheckEvent) => {
        if (!phase.current) return
        setEvent(e)
        const p = checkPercent(e.percent, phase.current, onlyRef.current)
        setPct((x) => Math.max(x, p))
      }),
    [],
  )
  // The step's Include subfolders, read before the check may start by itself (the box under
  // the closed Options is not mounted).
  useEffect(() => {
    App.Subfolders(subfolderKey)
      .then(setSubfolders)
      .catch(() => undefined)
      .finally(() => setSubLoaded(true))
  }, [])

  const run = async (keepMoved = false) => {
    if (running.current || !folder) return
    running.current = true
    stopRef.current = false
    onlyRef.current = offlineOnly
    setBusy(true)
    setPct(0)
    setEvent(undefined)
    setErr('')
    setStopped(false)
    setOffRes(undefined)
    setOnRes(undefined)
    setMeta(undefined)
    setStale('')
    setShow('all')
    if (!keepMoved) setMoved('')
    try {
      phase.current = 'offline'
      const off = await App.Validate(folder, true, subfolders, false)
      setOffRes(off)
      const offIssues = output<Issue[]>(off) ?? []
      let on: Result | undefined
      // The online part needs every file read; Stop or the option keep it from starting.
      if (!offlineOnly && !stopRef.current && !failure(off) && unreadableFiles(offIssues).length === 0) {
        phase.current = 'online'
        setEvent(undefined)
        on = await App.Validate(folder, false, subfolders, force)
        setOnRes(on)
        setRanForce(force)
      }
      if (stopRef.current) setStopped(true)
      // Online, "clean" is what the Post gate says; offline, no errors.
      const clean = on ? (await App.PostGate(folder)).validated : off.exitCode !== 2 && !offIssues.some((i) => i.severity === 'error')
      setMeta(await resultMeta(folder, clean, subfolders))
      if (!stopRef.current) m.setCheckedFor(folder + '|' + m.round) // Step 3 opens (20y)
    } catch (e) {
      if (stopRef.current) setStopped(true)
      else setErr(errorText(e))
    }
    phase.current = undefined
    running.current = false
    setBusy(false)
    await refreshGate()
  }
  const stop = () => {
    stopRef.current = true
    App.Cancel()
  }
  const loadAge = () =>
    App.ListsAge()
      .then(setLists)
      .catch(() => undefined)
  useEffect(() => {
    if (props.active && !busy) loadAge()
  }, [props.active, busy, m.round])
  const reloadLists = async () => {
    if (running.current || !folder) return
    running.current = true
    setBusy(true)
    setLoadingLists(true)
    setErr('')
    let ok = false
    try {
      const r = await App.RefreshCatalogue()
      ok = r.exitCode === 0
      if (!ok) setErr('Loading the OPERA Cloud lists failed: ' + (failure(r) || r.log.join(' ')))
    } catch (e) {
      setErr(errorText(e))
    }
    running.current = false
    setLoadingLists(false)
    setBusy(false)
    if (ok) run() // the lists changed: every result before is closed, so check again
  }
  const listsText = !lists?.set || !lists.loadedAt ? 'Not loaded yet: the next check loads them.' : `Loaded ${lists.ageMinutes < 90 ? lists.ageMinutes + ' min' : Math.round(lists.ageMinutes / 60) + ' h'} ago${lists.stale ? ' (older than 24 h: the next check loads them again)' : ''}.`

  // A new round (a post ended, another folder or hotel, phase 20u): the result of before is
  // about files that left, so it goes.
  useEffect(() => {
    setOffRes(undefined)
    setOnRes(undefined)
    setMeta(undefined)
    setStale('')
    setMoved('')
    setErr('')
    setStopped(false)
    setShow('all')
  }, [m.round])
  // By itself: the step is open, a folder with XML files, no check holds and none of ours ran
  // for this folder and round. A check that holds (e.g. after a restart) is not run again.
  const autoKey = folder + '|' + m.round
  // Go runs one command at a time: the step tells the shell while its check runs (20y).
  useEffect(() => m.setRunning('the check of the files', busy), [busy])
  useEffect(() => {
    if (!props.active || !folder || !subLoaded || !gate || busy || running.current || m.running) return
    if (gate.validated || gate.files === 0 || autoFor === autoKey) return
    setAutoFor(autoKey)
    run()
  }, [props.active, folder, subLoaded, gate, busy, autoKey, autoFor, m.running])
  // Back on the step: is the result still about this folder?
  useEffect(() => {
    if (!props.active || !meta) return
    const g = onRes && meta.clean ? App.PostGate(folder).then((x) => x.validated) : Promise.resolve(undefined)
    g.then((ok) => staleReason(meta, folder, ok)).then(setStale)
  }, [props.active, folder, meta])

  const res = onRes ?? offRes
  const issues = output<Issue[]>(res) ?? []
  const failed = failure(offRes) || failure(onRes)
  const unread = unreadableFiles(output<Issue[]>(offRes) ?? [])
  const sorting = onRes && !failure(onRes) ? sortFiles(onRes.files, issues, folder) : undefined
  const errors = issues.filter((i) => i.severity === 'error')
  // Pending is not a warning (phase 23b): the outcome line names both apart.
  const sev = countIssues(issues)
  const count = (o: Outcome) => sorting?.top.filter((f) => f.outcome === o).length ?? 0
  const out = count('Failed') + count('Ignore') + count('Update')
  const clean = !!onRes && !!meta?.clean && !stale && !subfolders

  const situation = !folder
    ? 'nofolder'
    : busy
      ? 'checking'
      : stopped
        ? 'stopped'
        : err || failed
          ? 'failed'
          : res
            ? 'checked'
            : gate?.files === 0
              ? 'empty'
              : gate?.validated
                ? 'held'
                : 'waiting'

  // The one outcome line of a finished check, with its tone.
  let tone: Tone = 'idle'
  let line = ''
  if (situation === 'checked') {
    if (sorting) {
      line = outcomeLine(sorting)
      tone = clean ? 'ok' : sorting.unsorted || count('Failed') ? 'bad' : out ? 'warn' : errors.length ? 'bad' : 'ok'
    } else if (unread.length) {
      line = `${plural(unread.length, 'file')} cannot be read, so the check against OPERA Cloud did not start.`
      tone = 'bad'
    } else {
      const files = meta && meta.files >= 0 ? plural(meta.files, 'file') + ' read: ' : ''
      line = `${files}${plural(errors.length, 'error')}, ${sev.pending} pending, ${plural(sev.warnings, 'warning')}. Not checked against OPERA Cloud (Check without OPERA Cloud is on), so the Post gate stays closed.`
      tone = errors.length ? 'bad' : 'warn'
    }
  }

  const checkBtn = (primary: boolean, label = 'Check again') => (
    <button type="button" className={'n-btn' + (primary ? ' primary' : '')} onClick={() => run()} disabled={busy || !folder} title="Reads the files, then checks them with the mapping and the OPERA Cloud lists. Read-only.">
      {label}
    </button>
  )

  // Needs attention: the error groups (fix first), then the move of the sorted files.
  const items: AttentionItem[] = []
  // Saved child buckets that differ from OPERA Cloud's (phase 26a, Step 1's settings check): the
  // ages are checked against them, so they are fixed on the Connection screen first.
  const buckets = bucketField(props.m.postings)
  if (buckets?.status === 'differs') {
    items.push({ key: 'childBuckets', fix: 'Child buckets: open Step 1 Connect; they are saved there by themselves, or the reason is shown under Child ages.', detail: `Child buckets: ${buckets.message}.` })
  }
  if (situation === 'checked' || (situation === 'stopped' && res)) {
    for (const g of groupErrors(issues)) {
      const scope = `${plural(g.files, 'file')}${g.records ? ', ' + plural(g.records, 'record') : ''}`
      if (g.kind === 'map') {
        items.push({
          key: g.key,
          fix: (
            <div className="n-row">
              <span>
                Map codes: {g.codes.length ? plural(g.codes.length, 'code') + ' of ' : ''}
                <span className="mono">{g.title}</span> {g.codes.length ? 'have no OPERA Cloud code' : ''} ({scope})
              </span>
              <button type="button" className="n-btn" onClick={props.onNext} title="Step 3: pick the OPERA Cloud code for each V5 code, then Check again">
                Map codes
              </button>
            </div>
          ),
          detail: g.codes.length ? <span className="mono">{g.codes.slice(0, 12).join(', ') + (g.codes.length > 12 ? ', …' : '')}</span> : g.first.problem,
        })
      } else if (g.kind === 'unread') {
        items.push({
          key: g.key,
          fix: `${g.fix} (${plural(g.files, 'file')})`,
          detail: (
            <span className="mono">
              {unread
                .slice(0, 8)
                .map((f) => f.replace(/^.*[\\/]/, ''))
                .join(', ') + (unread.length > 8 ? ', …' : '')}
            </span>
          ),
        })
      } else {
        items.push({
          key: g.key,
          fix: (
            <div className="n-row">
              <span>
                {g.fix} ({scope})
              </span>
              <button type="button" className="n-btn" onClick={() => askAI(explainGroup(g))} title="Ask the AI assistant what this means and what to fix">
                ✦ Explain
              </button>
            </div>
          ),
          detail: `${g.first.entity ? g.first.entity + ': ' : ''}${g.first.problem}`,
        })
      }
    }
    if (sorting?.unsorted) {
      items.push({
        key: 'unsorted',
        fix: 'Fix the problem that names no file (room availability or the OPERA Cloud lists) in OPERA Cloud or the mapping, then Check again.',
        detail: 'Until then the files cannot be sorted and the Post gate stays closed.',
      })
    }
    if (sorting && !sorting.unsorted && out > 0 && !ranForce && !subfolders && !stale) {
      const what = [count('Failed') && `${count('Failed')} Failed`, count('Ignore') && `${count('Ignore')} Ignore`, count('Update') && `${count('Update')} Update`].filter(Boolean).join(', ')
      items.push({
        key: 'move',
        fix: (
          <div className="n-row">
            <span>Move the files that cannot be posted now out of the folder; the check runs again after the move.</span>
            <button type="button" className="n-btn primary" onClick={() => setMoving(true)} title="Failed and Ignore to their subfolders, Update to UPDATE; you see each file before it moves">
              Move {what} out…
            </button>
          </div>
        ),
        detail: 'Or keep them with Post all files (Options): the post still refuses every record with an error.',
      })
    }
  }

  return (
    <>
      <StepHead
        title="Check the V5 files"
        hint="The check runs by itself: it reads the V5 export, then checks it with the mapping and the OPERA Cloud lists (loaded once and saved; Load OC Codes under Options loads them again). Nothing is sent."
        back={{ label: 'Back: Connect', title: 'Step 1: test the link to OPERA Cloud', onClick: props.onBack, step: 0 }}
        next={{ label: 'Next: Map codes', title: 'Step 3: map the codes the check reported', onClick: props.onNext, primary: !clean, step: 2 }}
      />
      <section className="n-card n-form" style={{ maxWidth: 'none' }} aria-live="polite">
        <div className="n-old" style={{ width: '100%' }}>
          <FolderPicker label="Export folder" value={folderText} error={folderError} onChange={setFolder} browse={App.BrowseExportFolder} />
        </div>
        {situation === 'nofolder' && (
          <div className="n-row">
            <Pill tone="idle">No folder</Pill>
            <span>Choose the folder of the V5 export (inside the hotel folder); the check then runs by itself.</span>
          </div>
        )}
        {situation === 'empty' && (
          <div className="n-row">
            <Pill tone="idle">No files</Pill>
            <span>The folder has no XML file. Put the next V5 export in it, then Check.</span>
            {checkBtn(false, 'Check')}
          </div>
        )}
        {situation === 'waiting' && (
          <div className="n-row">
            <Pill tone="idle">Not checked</Pill>
            {checkBtn(true, 'Check')}
          </div>
        )}
        {situation === 'held' && (
          <div className="n-row">
            <Pill tone={gate?.forced ? 'warn' : 'ok'}>Checked earlier</Pill>
            <span>{gate?.forced ? 'The folder was checked with Post all files; the Post gate is open.' : 'The folder was checked clean and has not changed; the Post gate is open.'}</span>
            {checkBtn(false)}
          </div>
        )}
        {situation === 'checking' && (
          <>
            <div style={{ width: '100%' }}>
              <div className="n-bar" role="progressbar" aria-label="Check progress" aria-valuemin={0} aria-valuemax={100} aria-valuenow={pct}>
                <span style={{ width: pct + '%' }} />
              </div>
            </div>
            <div className="n-row">
              <span className="n-dim">
                {loadingLists ? 'Loading the OPERA Cloud lists' : `${pct}% · ${progressText(event, phase.current)}`}
              </span>
              <button type="button" className="n-btn" onClick={stop} title="Stops the check; nothing was sent">
                Stop
              </button>
            </div>
          </>
        )}
        {situation === 'stopped' && (
          <div className="n-row">
            <Pill tone="warn">Stopped</Pill>
            <span>{offRes && !onRes ? 'The check stopped before OPERA Cloud was checked.' : 'The check was stopped.'}</span>
            {checkBtn(true)}
          </div>
        )}
        {situation === 'failed' && (
          <>
            <div className="n-row">
              <Pill tone="bad">Could not run</Pill>
              <span>{err || failed}</span>
            </div>
            <div className="n-row">{checkBtn(true)}</div>
          </>
        )}
        {situation === 'checked' && (
          <>
            <div className="n-row">
              <Pill tone={tone}>{clean ? (ranForce && out ? 'Checked · all files' : 'Ready') : tone === 'ok' ? 'Checked' : 'Not ready'}</Pill>
              <span>{line}</span>
            </div>
            {ranForce && out > 0 && (
              <div className="n-dim">
                Post all files: {count('Failed')} Failed and {count('Ignore')} Ignore kept for the post; the post refuses every record with an error.
              </div>
            )}
            {subfolders && sorting && <div className="n-dim">With Include subfolders the files are not sorted and the Post gate stays closed: the post reads the folder itself only.</div>}
            {onRes && force !== ranForce && <div className="n-msg err">Post all files changed: Check again to {force ? 'keep' : 'sort'} the Failed and Ignore files.</div>}
            {stale && <div className="n-msg err">{stale}</div>}
            <div className="n-row">
              {clean && (
                <button type="button" className="n-btn primary" onClick={props.onNext} title="Step 3: the mapping check runs there by itself">
                  Next: Map codes
                </button>
              )}
              {checkBtn(!clean)}
            </div>
          </>
        )}
        {moved && <div className="n-msg ok">{moved}</div>}
      </section>

      <Attention items={items} />

      <PendingLine folder={folder} active={props.active} round={m.round} />

      {res && (
        <Disclose label="Details (every file, every problem, the log)" title="Each file with its outcome and reason, each problem with ✦ Explain, and what the check did">
          <ResultFrom label="Checked" meta={meta} stale="" />
          {sorting && <FilesPanel sorting={sorting} show={show} setShow={setShow} subfolders={subfolders} forced={ranForce} stale={!!stale} gateOpen={!!meta?.clean} onMove={() => setMoving(true)} noActions />}
          {issues.length > 0 ? <IssueTable issues={issues} /> : <div className="msg ok">No problems.</div>}
          {offRes && offRes.log.length > 0 && (
            <>
              <h3>The files alone</h3>
              <Log lines={offRes.log} />
            </>
          )}
          {onRes && onRes.log.length > 0 && (
            <>
              <h3>With OPERA Cloud</h3>
              <Log lines={onRes.log} />
            </>
          )}
        </Disclose>
      )}

      <Disclose label="Options (subfolders, Post all files, Update changed records, without OPERA Cloud)" title="Choices that are rarely changed; a change counts from the next check">
        <div className="row">
          <SubfolderBox screen={subfolderKey} value={subfolders} onChange={setSubfolders} />
        </div>
        <div className="row">
          <label className="check" title="Failed and Ignore files stay in the folder for the post. Records with errors are still not sent.">
            <input type="checkbox" checked={force} onChange={(e) => setForce(e.target.checked)} />
            Post all files
          </label>
        </div>
        <div className="row">
          <label className="check" title="On: records already in OPERA Cloud are updated from V5. Off: their files go to UPDATE for later. Same setting in Review (UpdateYN).">
            <input
              type="checkbox"
              checked={choice.updateChangedRecords}
              onChange={(e) => {
                setChoice({ ...choice, updateChangedRecords: e.target.checked } as typeof choice)
                App.SetUpdateChanged(e.target.checked).catch(() => {})
              }}
            />
            Update changed records
          </label>
        </div>
        <div className="row">
          <span className="n-dim">OPERA Cloud codes: {listsText}</span>{' '}
          <button type="button" className="n-btn" onClick={reloadLists} disabled={busy || !folder} title="Downloads the OPERA Cloud lists again (read-only), then checks again. Closes the Post gate until the dry run is made again.">
            Load OC Codes
          </button>
        </div>
        <div className="row">
          <label className="check" title="Reads the files alone, no call to OPERA Cloud (kept on this computer). The files are not sorted and the Post gate stays closed.">
            <input type="checkbox" checked={offlineOnly} onChange={(e) => setOfflineOnly(e.target.checked)} />
            Check without OPERA Cloud
          </label>
        </div>
      </Disclose>

      {moving && sorting && (
        <MoveSorted
          folder={folder}
          failed={sorting.top.filter((f) => f.outcome === 'Failed').map((f) => f.file)}
          ignore={sorting.top.filter((f) => f.outcome === 'Ignore').map((f) => f.file)}
          update={sorting.top.filter((f) => f.outcome === 'Update').map((f) => f.file)}
          onClose={() => setMoving(false)}
          onDone={(msg) => {
            setMoving(false)
            setMoved(msg + ' Checking the files left…')
            // Other files can depend on the moved ones: check what is left before the post.
            run(true).then(() => setMoved(msg))
          }}
        />
      )}
    </>
  )
}

// progressText says what the check is doing; the percent follows the work done, not the time left.
function progressText(e: CheckEvent | undefined, phase: 'offline' | 'online' | undefined): string {
  const part = e?.part ? (partText[e.part] ?? '') : ''
  if (!part) return phase === 'online' ? 'Checking with OPERA Cloud' : 'Starting'
  const count = e?.part === 'files' ? ` (${e.done} of ${e.total})` : ''
  return part + count + (phase === 'online' && e?.part === 'files' ? ' with the mapping' : '')
}

// PendingLine offers the files the last post of this folder left Pending (App.PendingFiles), in one line.
function PendingLine(props: { folder: string; active: boolean; round: number }) {
  const [files, setFiles] = useState<string[]>([])
  const [moving, setMoving] = useState(false)
  const [msg, setMsg] = useState('')
  const load = () =>
    props.folder
      ? App.PendingFiles(props.folder)
          .then((f) => setFiles(f ?? []))
          .catch(() => setFiles([]))
      : setFiles([])
  useEffect(() => {
    if (props.active) load()
  }, [props.active, props.folder, props.round])
  if (!files.length && !msg) return null
  return (
    <section className="n-card">
      <div className="n-row">
        {files.length > 0 && (
          <>
            <span title="A record failed validation, waits for a profile, block or block link, or its answer is still checked. In Pending they are not read again; move them back to post them.">
              {plural(files.length, 'file')} not finished by the last post.
            </span>
            <button type="button" className="n-btn" onClick={() => setMoving(true)} title="Moves them into the Pending subfolder of the export folder">
              Move to Pending…
            </button>
          </>
        )}
        {msg && <span className="n-msg ok">{msg}</span>}
      </div>
      {moving && (
        <div className="n-old">
          <MovePending
            folder={props.folder}
            files={files}
            why="These files were not posted completely: a record failed validation, waits for a profile, block or block link, or its answer is still checked. In Pending they are not read again; move them back to post them."
            onClose={() => setMoving(false)}
            onDone={(n) => {
              setMoving(false)
              setMsg(`${plural(n, 'file')} moved to Pending.`)
              load()
            }}
          />
        </div>
      )}
    </section>
  )
}
