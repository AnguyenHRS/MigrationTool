import { useEffect, useRef, useState } from 'react'
import { App, errorText, EventsOn, failure, Issue, output, Result, askAI } from '../api'
import { config, ui } from '../wailsjs/go/models'
import { FolderPicker, Info, IssueTable, Log, ResultFrom, ResultMeta, resultMeta, staleReason } from '../components'
import MovePending from './MovePending'
import { sameFolder } from './Validate'

type Counts = Record<string, number>
export interface Summary {
  problems?: { errors: number; warnings: number }
  run?: string
  out?: string
  [section: string]: unknown
}
// troubleshootPrompt hands a run to the assistant (phase 10c).
export function troubleshootPrompt(run: string, folder: string): string {
  return (
    `Troubleshoot run ${run}` +
    (folder ? ` (export folder ${folder})` : '') +
    `: read its report and problems, read the failing records (read_xml), group the problems by cause, look up OPERA error codes on docs.oracle.com if needed, ` +
    `suggest mappings with propose_mapping where a mapping would fix it, and save a troubleshooting report as troubleshoot_${run}.md with save_file. ` +
    'Then give me a short summary.'
  )
}

interface ReportOut {
  counts: Record<string, Record<string, Record<string, number>>>
  errorClasses: { class: string; count: number; examples: string[] }[]
  csv: string
}

// Screen 5: dry run, then the live post. The live post is enabled only after a clean online
// validate and a clean dry run of the same files (checked again in Go), and after a confirm
// that names the host and hotel. Cancel reservations (cancellationSync, decisions.md 2026-10-24)
// goes with the dry run: a post whose choice differs from the dry run's is refused in Go.
export default function Post(props: { active: boolean; folder: string; setFolder: (f: string) => void }) {
  const [dryMeta, setDryMeta] = useState<ResultMeta>()
  const [dryStale, setDryStale] = useState('')
  const [choice, setChoice] = useState<ui.PostChoice>({ checkIn: false, combineShares: false, cancellationSync: false, updateChangedRecords: false } as ui.PostChoice)
  const [dryCancel, setDryCancel] = useState<boolean>() // the cancel choice of the last dry run
  const [gate, setGate] = useState<ui.Gate>()
  const [dry, setDry] = useState<Result>()
  const [live, setLive] = useState<Result>()
  const [report, setReport] = useState<Result>()
  const [env, setEnv] = useState<config.EnvStatus>()
  const [confirming, setConfirming] = useState(false)
  const [fileCount, setFileCount] = useState<number>()
  const [problems, setProblems] = useState<{ of: string; run: string; list: Issue[] }>() // the last run's problems
  const [sorted, setSorted] = useState('') // what was moved after the post
  const [pending, setPending] = useState<string[]>([]) // files to offer for Pending
  const [movingPending, setMovingPending] = useState(false)
  const [busy, setBusy] = useState('')
  const [err, setErr] = useState('')
  const [lines, setLines] = useState<string[]>([])
  const logEnd = useRef<HTMLDivElement>(null)

  // Log lines come from every command of the app; this screen keeps only those of its own runs.
  const listening = useRef(false)
  useEffect(() => EventsOn('log', (l: string) => listening.current && setLines((ls) => [...ls, l])), [])
  // UpdateYN is shared with the Validate screen: read it each time this screen is shown.
  useEffect(() => {
    if (props.active)
      App.UpdateChanged()
        .then((v) => setChoice((c) => ({ ...c, updateChangedRecords: v }) as ui.PostChoice))
        .catch(() => {})
  }, [props.active])
  // A block body: newer WebView2 returns a Promise from scrollIntoView, which React would take
  // for the effect's cleanup and call ("n is not a function" after every post, 2026-10-23).
  useEffect(() => {
    logEnd.current?.scrollIntoView({ block: 'nearest' })
  }, [lines])
  const refreshGate = async () => props.folder && setGate(await App.PostGate(props.folder))
  // Coming back to the screen re-reads the gate and the connection, and checks the dry run is
  // still about this folder (files moved in or out close the gate).
  useEffect(() => {
    if (!props.active) return
    refreshGate()
    App.EnvStatus().then(setEnv)
    if (dryMeta) {
      const gate = dryMeta.clean ? App.PostGate(props.folder).then((g) => g.dryRun) : Promise.resolve(undefined)
      gate.then((ok) => staleReason(dryMeta, props.folder, ok)).then(setDryStale)
    }
  }, [props.active, props.folder, dryMeta])

  const step = async (label: string, f: () => Promise<Result>, set: (r: Result) => void | Promise<void>) => {
    setBusy(label)
    setErr('')
    setLines([])
    listening.current = true
    try {
      const r = await f()
      listening.current = false
      await set(r)
    } catch (e) {
      setErr(errorText(e))
    }
    listening.current = false
    setBusy('')
    await refreshGate()
  }
  const dryRun = () =>
    step(
      'Dry run',
      () => App.DryRun(props.folder, choice),
      async (r) => {
        setDry(r)
        setDryCancel(choice.cancellationSync)
        const s = output<Summary>(r)
        await loadProblems('Dry run', s?.out)
        setDryMeta(await resultMeta(props.folder, r.exitCode !== 2 && (s?.problems?.errors ?? 1) === 0))
        setDryStale('')
      },
    )
  // loadProblems shows why records failed, wait or were left out (problems.json of the run).
  const loadProblems = async (of: string, runFolder?: string) => {
    if (!runFolder) {
      setProblems(undefined)
      return
    }
    try {
      setProblems({ of, run: runFolder.split(/[\\/]/).filter(Boolean).pop() ?? '', list: JSON.parse(await App.RunProblems(runFolder)) as Issue[] })
    } catch {
      setProblems(undefined)
    }
  }
  const post = () => {
    setConfirming(false)
    setSorted('')
    setPending([])
    step(
      'Posting',
      () => App.Post(props.folder, choice),
      async (r) => {
        setLive(r)
        const out = output<Summary>(r)?.out
        await loadProblems('Live post', out)
        if (out) await sortFiles(out)
      },
    )
  }
  // sortFiles moves the posted files at once: Success, Failed and Ignore (packages that ended
  // before the business date, never posted). Pending ones (a record failed validation, waits or
  // is unfinished) are only offered, after asking.
  const sortFiles = async (runFolder: string) => {
    try {
      const outcome = (await App.RunFiles(runFolder)) ?? {}
      const of = (o: string) => Object.keys(outcome).filter((f) => outcome[f] === o && sameFolder(f, props.folder))
      const done = (await App.MoveFiles(props.folder, of('Success'), 'Success')) ?? []
      const failed = (await App.MoveFiles(props.folder, of('Failed'), 'Failed')) ?? []
      const ignored = (await App.MoveFiles(props.folder, of('Ignore'), 'Ignore')) ?? []
      // UpdateYN = No: files already in OPERA Cloud whose export changed, for a later batch.
      const updates = (await App.MoveFiles(props.folder, of('Update'), 'UPDATE')) ?? []
      const waiting = of('Pending')
      setSorted(
        `${done.length} file${done.length === 1 ? '' : 's'} moved to Success, ${failed.length} to Failed` +
          (ignored.length ? `, ${ignored.length} to Ignore` : '') +
          (updates.length ? `, ${updates.length} to UPDATE (post later with Update changed records on)` : '') +
          (waiting.length ? `; ${waiting.length} not posted (Pending)` : '') +
          '.',
      )
      setPending(waiting)
    } catch (e) {
      setErr('The files were not sorted: ' + errorText(e))
    }
  }
  const loadReport = () => step('Report', () => App.Report(output<Summary>(live)?.run ?? ''), setReport)

  const drySum = output<Summary>(dry)
  const liveSum = output<Summary>(live)
  const rep = output<ReportOut>(report)

  return (
    <>
      <h2>Post</h2>
      <p className="sub">
        Reads the XML files directly in the folder (not its subfolders). A dry run plans every request without a cloud call. The live post writes to OPERA Cloud and cannot be undone; afterwards the
        files are moved into Success, Failed and Ignore (and, if you agree, Pending) under the folder.
      </p>
      <div className="panel">
        <FolderPicker label="Export folder" value={props.folder} onChange={props.setFolder} />
        <div className="row" style={{ marginTop: 14 }}>
          <label className="check" title="Tick to check in the in-house guests, in their V5 room. Leave off to post them as reserved only.">
            <input type="checkbox" checked={choice.checkIn} onChange={(e) => setChoice({ ...choice, checkIn: e.target.checked } as ui.PostChoice)} />
            Room assignment + check-in
          </label>
          <label className="check" title="Tick to join V5 shared reservations into one room share. Leave off to post them as separate reservations.">
            <input type="checkbox" checked={choice.combineShares} onChange={(e) => setChoice({ ...choice, combineShares: e.target.checked } as ui.PostChoice)} />
            Combine shares
          </label>
          <label className="check" title="Reservations cancelled in V5 are cancelled in OPERA Cloud (created first when it lacks them). Run the dry run again after changing it.">
            <input type="checkbox" checked={choice.cancellationSync} onChange={(e) => setChoice({ ...choice, cancellationSync: e.target.checked } as ui.PostChoice)} />
            Cancel reservations
          </label>
          <label className="check" title="On: records already in OPERA Cloud are updated from V5 (overwrites changes made in OPERA Cloud). Off: they are skipped. Same setting on the Validate screen (UpdateYN).">
            <input
              type="checkbox"
              checked={choice.updateChangedRecords}
              onChange={(e) => {
                setChoice({ ...choice, updateChangedRecords: e.target.checked } as ui.PostChoice)
                App.SetUpdateChanged(e.target.checked).catch(() => {}) // shared with Validate
              }}
            />
            Update changed records
          </label>
        </div>
        <div className="row" style={{ marginTop: 14 }}>
          <button className="b" onClick={dryRun} disabled={!!busy || !props.folder}>
            Dry run
          </button>
          <button
            className="b danger"
            onClick={async () => {
              setFileCount(await App.FolderFiles(props.folder, false).catch(() => undefined))
              setConfirming(true)
            }}
            disabled={!!busy || !gate || !!gate.reason || (dryCancel !== undefined && dryCancel !== choice.cancellationSync)}
          >
            Post to OPERA Cloud…
          </button>
          {busy && (
            <>
              <span className="sub" style={{ margin: 0 }}>
                {busy}…
              </span>
              <button className="b" onClick={() => App.Cancel()}>
                Stop
              </button>
            </>
          )}
        </div>
        {dryCancel !== undefined && dryCancel !== choice.cancellationSync && (
          <div className="msg warn">The dry run was made with Cancel reservations {dryCancel ? 'on' : 'off'}: run the dry run again.</div>
        )}
        {gate && (
          <div className="row" style={{ marginTop: 10 }}>
            <span className={'badge ' + (gate.validated ? 'ok' : 'err')}>validate {gate.validated ? 'clean' : 'needed'}</span>
            <span className={'badge ' + (gate.dryRun ? 'ok' : 'err')}>dry run {gate.dryRun ? 'clean' : 'needed'}</span>
            {gate.reason && (
              <span className="sub" style={{ margin: 0 }}>
                {gate.reason}
              </span>
            )}
          </div>
        )}
        {gate?.forced && (
          <div className="msg warn">
            Post all files is on: Failed and Ignore files are still in the folder. Records with errors are not sent.
          </div>
        )}
        {err && <div className="msg err">{err}</div>}
        {failure(dry) && <div className="msg err">Dry run could not run: {failure(dry)}</div>}
        {failure(live) && <div className="msg err">Post stopped: {failure(live)}</div>}
        {sorted && (
          <div className="msg ok">
            {sorted}{' '}
            {pending.length > 0 && (
              <button className="b" style={{ marginLeft: 8 }} onClick={() => setMovingPending(true)}>
                Move {pending.length} file{pending.length === 1 ? '' : 's'} to Pending…
              </button>
            )}
          </div>
        )}
      </div>

      {(busy === 'Posting' || lines.length > 0) && (
        <div className="panel">
          <h3>Log</h3>
          <pre className="log">
            {lines.join('\n')}
            <div ref={logEnd} />
          </pre>
        </div>
      )}

      {drySum && <ResultFrom label="Dry run" meta={dryMeta} stale={dryStale} />}
      {drySum && <SummaryPanel title={'Dry run (' + (dry?.exitCode === 0 ? 'clean' : 'see problems') + ')'} s={drySum} />}
      {problems && problems.list.length > 0 && (
        <div className="panel">
          <div className="row" style={{ marginBottom: 8 }}>
            <h3 style={{ margin: 0 }}>
              Problems of the {problems.of.toLowerCase()}
              <Info text="Why a record failed, waits or was left out." />
            </h3>
            <span className="grow" />
            {problems.run && (
              <button className="b" onClick={() => askAI(troubleshootPrompt(problems.run, props.folder))} title="ask the AI assistant to find the causes and write a troubleshooting report">
                ✦ Troubleshoot run
              </button>
            )}
          </div>
          <IssueTable issues={problems.list} />
        </div>
      )}
      {liveSum && (
        <>
          <SummaryPanel title={'Live post ' + (liveSum.run ?? '')} s={liveSum} />
          <div className="row" style={{ marginBottom: 16 }}>
            <button className="b" onClick={loadReport} disabled={!!busy}>
              Report for this run
            </button>
            {liveSum.run && (
              <button className="b" onClick={() => askAI(troubleshootPrompt(liveSum.run ?? '', props.folder))} title="ask the AI assistant to find the causes and write a troubleshooting report">
                ✦ Troubleshoot run
              </button>
            )}
          </div>
        </>
      )}
      {live && !liveSum && <Log lines={live.log} />}
      {rep && (
        <div className="panel">
          <h3>Report</h3>
          <p className="sub mono">{rep.csv}</p>
          {rep.errorClasses.length === 0 ? (
            <div className="msg ok">No failed or unfinished jobs.</div>
          ) : (
            <table>
              <thead>
                <tr>
                  <th>Count</th>
                  <th>Error class</th>
                  <th>Examples</th>
                </tr>
              </thead>
              <tbody>
                {rep.errorClasses.map((c) => (
                  <tr key={c.class}>
                    <td>{c.count}</td>
                    <td className="mono">{c.class}</td>
                    <td className="mono">{c.examples.join(', ')}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </div>
      )}

      {movingPending && (
        <MovePending
          folder={props.folder}
          files={pending}
          why="These files were not posted completely: a record failed validation, waits for a profile, block or block link, or its answer is still checked. In Pending they are not read again; move them back to post them."
          onClose={() => setMovingPending(false)}
          onDone={(n) => {
            setMovingPending(false)
            setPending([])
            setSorted((s) => s + ` ${n} moved to Pending.`)
          }}
        />
      )}
      {confirming && (
        <div className="modal-back">
          <div className="modal wide">
            <h3>Post to OPERA Cloud?</h3>
            <div className="grid2 kv">
              <span>Host</span>
              <span className="mono">
                {env?.host} {env?.uat ? <span className="badge ok">UAT</span> : <span className="badge err">not UAT</span>}
              </span>
              <span>Hotel</span>
              <span className="mono">{env?.hotelId}</span>
              <span>Folder</span>
              <span className="mono">{props.folder}</span>
              <span>Files</span>
              <span>
                <b>{fileCount ?? '?'}</b> XML file{fileCount === 1 ? '' : 's'} in the folder itself (<b>subfolders are not read</b>)
              </span>
              <span>Options</span>
              <span>{[choice.checkIn && 'check-in', choice.combineShares && 'combine shares', choice.cancellationSync && 'cancel reservations', choice.updateChangedRecords && 'update changed records'].filter(Boolean).join(', ') || 'none'}</span>
              <span>Dry run</span>
              <span>{countsLine(drySum)}</span>
              {choice.cancellationSync && (
                <>
                  <span>Cancel</span>
                  <span>
                    <b>{(drySum?.cancels as number | undefined) ?? 0}</b> reservation{drySum?.cancels === 1 ? '' : 's'} will be cancelled in OPERA Cloud
                  </span>
                </>
              )}
            </div>
            <p className="sub" style={{ marginTop: 14 }}>
              Profiles, blocks, reservations and stay records are created in OPERA Cloud. They cannot be deleted by this tool.
            </p>
            <div className="row" style={{ justifyContent: 'flex-end' }}>
              <button className="b" onClick={() => setConfirming(false)}>
                Cancel
              </button>
              <button className="b danger" onClick={post}>
                Post now
              </button>
            </div>
          </div>
        </div>
      )}
    </>
  )
}

export function countsLine(s?: Summary): string {
  if (!s) return '—'
  const part = (k: string) => {
    const c = s[k] as Counts | undefined
    return c ? `${k} ${c.planned ?? c.created ?? 0}` : ''
  }
  return [part('profiles'), part('rates'), part('blocks'), part('reservations'), part('stays')].filter(Boolean).join(', ')
}

// SummaryPanel shows each count section of a dry-run or post summary as a small table.
export function SummaryPanel({ title, s }: { title: string; s: Summary }) {
  const sections = Object.entries(s).filter(([, v]) => v && typeof v === 'object' && !Array.isArray(v)) as [string, Counts][]
  return (
    <div className="panel">
      <h3>{title}</h3>
      {s.out && <p className="sub mono">{s.out}</p>}
      <div className="row" style={{ alignItems: 'flex-start', gap: 22 }}>
        {sections.map(([name, c]) => (
          <div key={name}>
            <b>{name}</b>
            <table>
              <tbody>
                {Object.entries(c)
                  .filter(([, n]) => typeof n === 'number')
                  .map(([k, n]) => (
                    <tr key={k}>
                      <td>{k}</td>
                      <td style={{ textAlign: 'right', color: n && ['failed', 'invalid', 'errors', 'unfinished'].includes(k) ? 'var(--error)' : undefined }}>{n}</td>
                    </tr>
                  ))}
              </tbody>
            </table>
          </div>
        ))}
      </div>
    </div>
  )
}
