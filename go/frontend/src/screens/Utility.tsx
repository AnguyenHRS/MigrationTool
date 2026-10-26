import { ReactNode, useEffect, useMemo, useRef, useState } from 'react'
import { App, errorText, EventsOn, failure, output, Result } from '../api'
import { config } from '../wailsjs/go/models'

// One CSV line and its outcome (utility.Result in Go).
interface Row {
  code?: string
  key: string
  line: number
  problem?: string
  reservation?: string
  room?: string
  severity?: string
  status: 'Ready' | 'Error' | 'Done' | 'Ignore' | 'Changed' | 'Failed' | 'Waiting'
  target?: string
}
interface Summary {
  changed: number
  done: number
  failed: number
  ignored: number
  invalid: number
  waiting: number
}
// What `utility post` prints, with --dry-run and without.
interface RunOut {
  mode: 'dry-run' | 'post'
  out: string
  rows: Row[]
  run: string
  summary: Summary
}

const badge: Record<Row['status'], string> = { Ready: 'ok', Changed: 'ok', Done: 'done', Ignore: 'warn', Waiting: 'warn', Error: 'err', Failed: 'err' }
const order: Row['status'][] = ['Error', 'Failed', 'Ready', 'Changed', 'Waiting', 'Done', 'Ignore']

// The shared screen of the Utilities tab (docs/utilities-design.md): pick the V5 CSV export,
// Check (read-only), Dry run (planned requests), then Post after a confirm. Post opens only when
// the last check of the same file found no error (checked again in Go).
export default function Utility(props: { active: boolean; kind: string; title: string; intro: ReactNode; columns: { target: string; cloud: string } }) {
  const [file, setFile] = useState('')
  const [loaded, setLoaded] = useState(false)
  const [rows, setRows] = useState<Row[]>()
  const [last, setLast] = useState<RunOut>()
  const [lastLabel, setLastLabel] = useState('')
  const [ready, setReady] = useState(false)
  const [env, setEnv] = useState<config.EnvStatus>()
  const [confirming, setConfirming] = useState(false)
  const [filter, setFilter] = useState<'all' | 'problems' | 'send'>('all')
  const [busy, setBusy] = useState('')
  const [err, setErr] = useState('')
  const [lines, setLines] = useState<string[]>([])
  const logEnd = useRef<HTMLDivElement>(null)

  const listening = useRef(false)
  useEffect(() => EventsOn('log', (l: string) => listening.current && setLines((ls) => [...ls, l])), [])
  useEffect(() => {
    logEnd.current?.scrollIntoView({ block: 'nearest' })
  }, [lines])
  useEffect(() => {
    App.UtilityFile(props.kind)
      .then((f) => f && setFile(f))
      .finally(() => setLoaded(true))
  }, [props.kind])
  // The file is remembered half a second after the last change, as the export folder is.
  useEffect(() => {
    if (!loaded) return
    const t = setTimeout(() => App.SetUtilityFile(props.kind, file).catch(() => undefined), 500)
    return () => clearTimeout(t)
  }, [file, loaded, props.kind])
  const refreshReady = async () => setReady(file ? await App.UtilityPostReady(props.kind, file).catch(() => false) : false)
  useEffect(() => {
    if (!props.active) return
    refreshReady()
    App.EnvStatus().then(setEnv)
  }, [props.active, file])

  const step = async (label: string, f: () => Promise<Result>, set: (r: Result) => void) => {
    setBusy(label)
    setErr('')
    setLines([])
    listening.current = true
    try {
      const r = await f()
      listening.current = false
      const stop = failure(r)
      if (stop) setErr(stop)
      else set(r)
    } catch (e) {
      setErr(errorText(e))
    }
    listening.current = false
    setBusy('')
    await refreshReady()
  }
  const check = () =>
    step('Checking', () => App.UtilityCheck(props.kind, file), (r) => {
      setRows(output<Row[]>(r) ?? [])
      setLast(undefined)
      setLastLabel('Check')
    })
  const run = (label: string, f: () => Promise<Result>) =>
    step(label, f, (r) => {
      const o = output<RunOut>(r)
      setRows(o?.rows ?? [])
      setLast(o)
      setLastLabel(label)
    })
  const post = () => {
    setConfirming(false)
    run('Post', () => App.UtilityPost(props.kind, file))
  }
  const browse = async () => {
    try {
      const p = await App.OpenCSV(props.title + ' export (CSV)', file)
      if (p) setFile(p)
    } catch (e) {
      setErr(errorText(e))
    }
  }

  const counts = useMemo(() => {
    const c: Partial<Record<Row['status'], number>> = {}
    for (const r of rows ?? []) c[r.status] = (c[r.status] ?? 0) + 1
    return c
  }, [rows])
  const shown = useMemo(
    () =>
      (rows ?? []).filter((r) => filter === 'all' || (filter === 'problems' ? r.status === 'Error' || r.status === 'Failed' || r.status === 'Ignore' || r.status === 'Waiting' : r.status === 'Ready')),
    [rows, filter],
  )
  const toSend = counts.Ready ?? 0

  return (
    <>
      <h2>{props.title}</h2>
      <p className="sub">{props.intro}</p>
      <div className="panel">
        <div className="row">
          <span style={{ minWidth: 120 }}>CSV file</span>
          <input className="grow mono" value={file} onChange={(e) => setFile(e.target.value)} placeholder="V5 export (.csv)" />
          <button className="b" onClick={browse}>
            Browse…
          </button>
        </div>
        <div className="row" style={{ marginTop: 14 }}>
          <button className="b primary" onClick={check} disabled={!!busy || !file}>
            Check
          </button>
          <button className="b" onClick={() => run('Dry run', () => App.UtilityDryRun(props.kind, file))} disabled={!!busy || !file}>
            Dry run
          </button>
          <button className="b danger" onClick={() => setConfirming(true)} disabled={!!busy || !ready}>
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
          {!busy && file && !ready && (
            <span className="sub" style={{ margin: 0 }}>
              Post opens after a check of this file with no error.
            </span>
          )}
        </div>
        {err && <div className="msg err">{err}</div>}
      </div>

      {(busy || lines.length > 0) && (
        <div className="panel">
          <h3>Log</h3>
          <pre className="log">
            {lines.join('\n')}
            <div ref={logEnd} />
          </pre>
        </div>
      )}

      {rows && (
        <div className="panel">
          <div className="row" style={{ marginBottom: 10 }}>
            <h3 style={{ margin: 0 }}>{lastLabel}</h3>
            {order.filter((s) => counts[s]).map((s) => (
              <span key={s} className={'badge ' + badge[s]}>
                {s} {counts[s]}
              </span>
            ))}
            {last && (
              <span className="sub mono" style={{ margin: 0 }}>
                run {last.run}
              </span>
            )}
            <span className="grow" />
            <label className="check" style={{ marginRight: 0 }}>
              <select value={filter} onChange={(e) => setFilter(e.target.value as typeof filter)} aria-label="Show">
                <option value="all">All lines</option>
                <option value="problems">Errors, waiting and ignored</option>
                <option value="send">To send</option>
              </select>
            </label>
          </div>
          <div className="tablewrap">
            <table>
              <thead>
                <tr>
                  <th>Status</th>
                  <th>Line</th>
                  <th>V5</th>
                  <th>{props.columns.cloud}</th>
                  <th>{props.columns.target}</th>
                  <th>Problem</th>
                </tr>
              </thead>
              <tbody>
                {shown.map((r) => (
                  <tr key={r.line}>
                    <td>
                      <span className={'badge ' + badge[r.status]}>{r.status}</span>
                    </td>
                    <td>{r.line}</td>
                    <td className="mono">{r.key}</td>
                    <td className="mono">{r.room ?? r.reservation ?? ''}</td>
                    <td>{r.target ?? ''}</td>
                    <td>{r.problem ?? ''}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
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
              <span>File</span>
              <span className="mono">{file}</span>
              <span>To send</span>
              <span>
                <b>{toSend}</b> line{toSend === 1 ? '' : 's'} (from the last {lastLabel.toLowerCase() || 'check'}); lines already right are not sent
              </span>
            </div>
            <p className="sub" style={{ marginTop: 14 }}>
              Each change is read back from OPERA Cloud. A line set by an earlier run is not sent again.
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

// Planned is the screen of a utility that a later phase builds.
export function Planned(props: { title: string; phase: string; what: string }) {
  return (
    <>
      <h2>{props.title}</h2>
      <p className="sub">{props.what}</p>
      <div className="panel">
        <div className="msg warn" style={{ margin: 0 }}>
          Not built yet: phase {props.phase} of the build plan (docs/utilities-design.md).
        </div>
      </div>
    </>
  )
}
