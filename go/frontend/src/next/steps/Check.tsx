// Step 2 Check (phase 20c): the export folder, then the offline check (the XML alone, no cloud
// call) and the online check (codes through the mapping and the OPERA Cloud lists, read-only),
// the same App.Validate calls as the current Validate XML and Validate with mapping screens.
// The online check sorts the files (Ready, Failed, Ignore, Update) and opens the first half of
// the Post gate; Failed and Ignore files are moved out, or kept with Post all files. Files the
// last post left Pending can be moved into Pending here.
import { useEffect, useRef, useState } from 'react'
import { App, errorText, EventsOn, failure, Issue, output, Result } from '../../api'
import { FolderPicker, IssueTable, Log, ResultFrom, ResultMeta, resultMeta, staleReason, SubfolderBox } from '../../components'
import { FilesPanel, Outcome, sortFiles } from '../../screens/Validate'
import MoveSorted from '../../screens/MoveSorted'
import MovePending from '../../screens/MovePending'
import { Hint, Pill, StepHead } from '../parts'
import type { Migration } from './migration'

// Next leads to Map, never past it (20s): Map's mapping check runs when that step opens, so
// skipping it left Map codes "Not checked".
export default function Check(props: { m: Migration; active: boolean; onBack: () => void; onNext: () => void }) {
  const { folder, folderText, folderError, setFolder, gate, refreshGate } = props.m
  return (
    <>
      <StepHead
        title="Check the V5 files"
        hint="Read the V5 export and list what would stop a record. First offline (the files alone), then online (with the mapping and the OPERA Cloud lists). Nothing is sent."
        back={{ label: 'Back: Connect', title: 'Step 1: test the link to OPERA Cloud', onClick: props.onBack }}
        next={{ label: 'Next: Map codes', title: 'Step 3: map the codes the check reported', onClick: props.onNext }}
      />
      <section className="n-card n-form" style={{ maxWidth: 'none' }}>
        <div className="n-old" style={{ width: '100%' }}>
          <FolderPicker label="Export folder" value={folderText} error={folderError} onChange={setFolder} browse={App.BrowseExportFolder} />
        </div>
        <div className="n-row">
          <span className="n-dim">Post gate:</span>
          <Pill tone={gate?.validated ? 'ok' : 'idle'}>{gate?.validated ? 'Online check clean' : 'Online check needed'}</Pill>
          {gate?.forced && <Pill tone="warn">Post all files is on</Pill>}
        </div>
      </section>
      <Stage online={false} {...props} />
      <Stage online {...props} onChecked={refreshGate} />
      <PendingCard folder={folder} active={props.active} round={props.m.round} />
    </>
  )
}

// Stage is one check, offline or online: the logic of the current Validate screen, with its
// file sorting, moves, staleness note and problem list.
function Stage(props: { m: Migration; online: boolean; active: boolean; onChecked?: () => Promise<void> }) {
  const { folder, choice, setChoice } = props.m
  const [res, setRes] = useState<Result>()
  const [meta, setMeta] = useState<ResultMeta>()
  const [subfolders, setSubfolders] = useState(false)
  const [force, setForce] = useState(false)
  const [ranForce, setRanForce] = useState(false)
  const [moving, setMoving] = useState(false)
  const [moved, setMoved] = useState('')
  const [stale, setStale] = useState('')
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const [show, setShow] = useState<'all' | Outcome>('all')
  const [progress, setProgress] = useState<CheckEvent>()
  // Only this stage's own check moves its bar: the other stage's events are not ours (20w).
  const listening = useRef(false)
  useEffect(() => EventsOn('check', (e: CheckEvent) => listening.current && setProgress(e)), [])

  const run = async (keepMoved = false) => {
    setBusy(true)
    setProgress(undefined)
    listening.current = true
    setErr('')
    setRes(undefined)
    if (!keepMoved) setMoved('')
    try {
      const r = await App.Validate(folder, !props.online, subfolders, props.online && force)
      setRes(r)
      setRanForce(props.online && force)
      const found = output<Issue[]>(r) ?? []
      // Online, "clean" is what the Post gate says: every file Ready, or kept with force.
      const clean = props.online ? (await App.PostGate(folder)).validated : r.exitCode !== 2 && !found.some((i) => i.severity === 'error')
      setMeta(await resultMeta(folder, clean, subfolders))
      setStale('')
    } catch (e) {
      setErr(errorText(e))
    }
    listening.current = false
    setProgress(undefined)
    setBusy(false)
    await props.onChecked?.()
  }
  // A new round (a post ended, another folder or hotel, phase 20u): the result of before is
  // about files that left, so it goes.
  useEffect(() => {
    setRes(undefined)
    setMeta(undefined)
    setStale('')
    setMoved('')
    setErr('')
    setShow('all')
  }, [props.m.round])
  // Back on the step (or another folder chosen): is the result still about this folder?
  useEffect(() => {
    if (!props.active || !meta) return
    const g = props.online && meta.clean ? App.PostGate(folder).then((x) => x.validated) : Promise.resolve(undefined)
    g.then((ok) => staleReason(meta, folder, ok)).then(setStale)
  }, [props.active, folder, meta])

  const issues = output<Issue[]>(res) ?? []
  const failed = failure(res)
  const sorting = props.online && res && !failed ? sortFiles(res.files, issues, folder) : undefined
  const errors = issues.filter((i) => i.severity === 'error').length
  const tone = !res ? 'idle' : failed || errors ? 'bad' : issues.length ? 'warn' : 'ok'
  const note = !res ? 'Not run' : failed ? 'Could not run' : errors ? `${errors} error${errors === 1 ? '' : 's'}` : issues.length ? `${issues.length} warning${issues.length === 1 ? '' : 's'}` : 'No problems'
  const count = (o: Outcome) => sorting?.top.filter((f) => f.outcome === o).length ?? 0

  return (
    <section className="n-card n-stage">
      <div className="n-row" style={{ width: '100%' }}>
        <h2>
          {props.online ? '2. Online check (mapping and OPERA Cloud)' : '1. Offline check (the files alone)'}
          <Hint
            text={
              props.online
                ? 'Every code resolved through the mapping and checked against the OPERA Cloud lists; blocks and room availability checked. Read-only. Each file is then Ready, Failed, Ignore or Update.'
                : 'Parses every OXI file of the folder and checks names, dates, child ages and cards. No cloud call.'
            }
          />
        </h2>
        <Pill tone={tone}>{note}</Pill>
      </div>
      <div className="n-row n-old">
        <button
          type="button"
          className="n-btn primary"
          onClick={() => run()}
          disabled={busy || !folder}
          title={props.online ? 'Validate with mapping: read-only calls to OPERA Cloud' : 'Validate XML: no cloud call'}
        >
          {busy ? 'Checking…' : props.online ? 'Check online' : 'Check offline'}
        </button>
        <SubfolderBox screen={props.online ? 'validateMapping' : 'validate'} value={subfolders} onChange={setSubfolders} />
        {props.online && (
          <label className="check" title="Failed and Ignore files stay in the folder for the post. Records with errors are still not sent.">
            <input type="checkbox" checked={force} onChange={(e) => setForce(e.target.checked)} />
            Post all files
          </label>
        )}
        {props.online && (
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
        )}
      </div>
      {busy && <CheckBar e={progress} />}
      <div className="n-old" style={{ width: '100%' }}>
        {props.online && res && force !== ranForce && <div className="msg warn">Check again to {force ? 'keep' : 'sort'} the Failed and Ignore files.</div>}
        {moved && <div className="msg ok">{moved}</div>}
        <ResultFrom label="Checked" meta={meta} stale={stale} />
        {err && <div className="msg err">{err}</div>}
        {failed && <div className="msg err">The check could not run: {failed}</div>}
        {res && !failed && issues.length === 0 && <div className="msg ok">No problems.</div>}
      </div>
      {sorting && !sorting.unsorted && (
        <div className="n-tiles" aria-label="File outcomes">
          <Tile label="Ready" n={count('Ready')} tone="ok" hint="Posted from the folder" />
          <Tile label="Failed" n={count('Failed')} tone="bad" hint="An error stops the file" />
          <Tile label="Ignore" n={count('Ignore')} tone="warn" hint="Nothing left to migrate" />
          {count('Update') > 0 && <Tile label="Update" n={count('Update')} tone="warn" hint="In OPERA Cloud already, export changed" />}
        </div>
      )}
      {sorting && (
        <div className="n-old" style={{ width: '100%' }}>
          <FilesPanel sorting={sorting} show={show} setShow={setShow} subfolders={subfolders} forced={ranForce} stale={!!stale} gateOpen={!!meta?.clean} onMove={() => setMoving(true)} />
        </div>
      )}
      {res && issues.length > 0 && (
        <div className="n-old" style={{ width: '100%' }}>
          <IssueTable issues={issues} />
        </div>
      )}
      {res && (
        <div className="n-old" style={{ width: '100%' }}>
          <Log lines={res.log} />
        </div>
      )}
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
    </section>
  )
}

// CheckEvent is one step of the check's progress (App.Validate's "check" event, Go ui.CheckEvent).
type CheckEvent = { percent: number; part: string; done: number; total: number }

const partText: Record<string, string> = {
  lists: 'Reading the OPERA Cloud lists',
  files: 'Reading the files',
  cloud: 'Checking blocks and availability in OPERA Cloud',
  shifts: 'Checking the blocks that move',
}

// CheckBar is the bar of Step 5 with what the check is doing; the percent follows the work
// done, not the time left.
function CheckBar(props: { e?: CheckEvent }) {
  const pct = props.e?.percent ?? 0
  const part = props.e?.part ? partText[props.e.part] ?? '' : ''
  const count = props.e?.part === 'files' ? ` (${props.e.done} of ${props.e.total})` : ''
  return (
    <div style={{ width: '100%' }}>
      <div className="n-bar" role="progressbar" aria-label="Check progress" aria-valuemin={0} aria-valuemax={100} aria-valuenow={pct}>
        <span style={{ width: pct + '%' }} />
      </div>
      <div className="n-dim">
        {pct}% · {part ? part + count : 'Starting'}
      </div>
    </div>
  )
}

function Tile(props: { label: string; n: number; tone: 'ok' | 'warn' | 'bad'; hint: string }) {
  return (
    <div className={'n-tile ' + props.tone} title={props.hint}>
      <span className="n-tile-n">{props.n}</span>
      <span>{props.label}</span>
    </div>
  )
}

// PendingCard offers the files the last post of this folder left Pending (App.PendingFiles).
function PendingCard(props: { folder: string; active: boolean; round: number }) {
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
      <h2>
        Files waiting from the last post
        <Hint text="A record failed validation, waits for a profile, block or block link, or its answer is still checked. In Pending they are not read again; move them back to post them." />
      </h2>
      {files.length > 0 && (
        <>
          <p>
            {files.length} file{files.length === 1 ? '' : 's'} not finished by the last post.
          </p>
          <button type="button" className="n-btn" onClick={() => setMoving(true)} title="Moves them into the Pending subfolder of the export folder">
            Move {files.length} file{files.length === 1 ? '' : 's'} to Pending…
          </button>
        </>
      )}
      {msg && <div className="n-msg ok">{msg}</div>}
      {moving && (
        <div className="n-old">
          <MovePending
            folder={props.folder}
            files={files}
            why="These files were not posted completely: a record failed validation, waits for a profile, block or block link, or its answer is still checked. In Pending they are not read again; move them back to post them."
            onClose={() => setMoving(false)}
            onDone={(n) => {
              setMoving(false)
              setMsg(`${n} file${n === 1 ? '' : 's'} moved to Pending.`)
              load()
            }}
          />
        </div>
      )}
    </section>
  )
}
