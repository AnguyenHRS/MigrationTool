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

// One line of `utility compare` (utility.CompareRow in Go): a V5 report line, or a CSV line not on
// the report. Amounts are signed as the report prints them.
interface CmpRow {
  account?: string
  cloud?: string
  cloudId?: string
  csv?: string
  date?: string
  key: string
  lines?: number[]
  page?: number
  problem?: string
  report?: string
  status: string
}
interface CmpTotal {
  account?: string
  cloud: string
  csv: string
  printed?: string
  report: string
}
interface CmpOut {
  currencies?: string[]
  out: string
  rows: CmpRow[]
  summary: Record<string, number>
  totals: CmpTotal[]
}
const cmpOrder = ['Error', 'Missing in CSV', 'CSV differs', 'Cloud differs', 'Only in CSV', 'Not in OPERA Cloud', 'Ignored', 'Match']
const cmpBadge = (s: string) => (s === 'Match' ? 'ok' : s === 'Ignored' || s === 'Not in OPERA Cloud' ? 'warn' : 'err')
// The ledgers that have a V5 report to compare with.
const reportTitle: Record<string, string> = { 'ar-ledger': 'AR Detailed Aging', 'deposit-ledger': 'Deposit Ledger', 'guest-ledger': 'Guest Ledger' }
// Thousands separators for the amounts ("-1892573.53" -> "-1,892,573.53").
const money = (s?: string) => (s ? s.replace(/\B(?=(\d{3})+(?!\d))/g, ',') : '')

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
  const ledger = props.kind in reportTitle
  const [report, setReport] = useState('')
  const [cmp, setCmp] = useState<CmpOut>()
  const [cmpFilter, setCmpFilter] = useState<'all' | 'diff'>('diff')

  const listening = useRef(false)
  useEffect(() => EventsOn('log', (l: string) => listening.current && setLines((ls) => [...ls, l])), [])
  useEffect(() => {
    logEnd.current?.scrollIntoView({ block: 'nearest' })
  }, [lines])
  useEffect(() => {
    Promise.all([App.UtilityFile(props.kind).then((f) => f && setFile(f)), ledger ? App.UtilityReport(props.kind).then((f) => f && setReport(f)) : undefined]).finally(() =>
      setLoaded(true),
    )
  }, [props.kind])
  // The files are remembered half a second after the last change, as the export folder is.
  useEffect(() => {
    if (!loaded) return
    const t = setTimeout(() => App.SetUtilityFile(props.kind, file).catch(() => undefined), 500)
    return () => clearTimeout(t)
  }, [file, loaded, props.kind])
  useEffect(() => {
    if (!loaded || !ledger) return
    const t = setTimeout(() => App.SetUtilityReport(props.kind, report).catch(() => undefined), 500)
    return () => clearTimeout(t)
  }, [report, loaded, props.kind])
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
      setCmp(undefined)
    })
  const run = (label: string, f: () => Promise<Result>) =>
    step(label, f, (r) => {
      const o = output<RunOut>(r)
      setRows(o?.rows ?? [])
      setLast(o)
      setLastLabel(label)
      setCmp(undefined)
    })
  const compare = () =>
    step('Comparing', () => App.UtilityCompare(props.kind, file, report), (r) => {
      setCmp(output<CmpOut>(r))
      setRows(undefined)
    })
  const browseReport = async () => {
    try {
      const p = await App.OpenPDF(reportTitle[props.kind] + ' report (PDF)', report, file)
      if (p) setReport(p)
    } catch (e) {
      setErr(errorText(e))
    }
  }
  // oneLine is the line a row's Post button chose (ledgers); undefined = every Ready line.
  const [oneLine, setOneLine] = useState<Row>()
  const post = () => {
    setConfirming(false)
    const lines = oneLine ? [oneLine.line] : []
    run(oneLine ? 'Post line ' + oneLine.line : 'Post', () => App.UtilityPost(props.kind, file, lines))
  }
  const askPost = (r?: Row) => {
    setOneLine(r)
    setConfirming(true)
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
  const cmpShown = (cmp?.rows ?? []).filter((r) => cmpFilter === 'all' || (r.status !== 'Match' && r.status !== 'Ignored'))
  const keyName = props.kind === 'ar-ledger' ? 'Invoice' : 'Confirmation'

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
        {ledger && (
          <div className="row" style={{ marginTop: 8 }}>
            <span style={{ minWidth: 120 }}>V5 report</span>
            <input className="grow mono" value={report} onChange={(e) => setReport(e.target.value)} placeholder={reportTitle[props.kind] + ' report (.pdf)'} />
            <button className="b" onClick={browseReport}>
              Browse…
            </button>
          </div>
        )}
        <div className="row" style={{ marginTop: 14 }}>
          <button className="b primary" onClick={check} disabled={!!busy || !file}>
            Check
          </button>
          <button className="b" onClick={() => run('Dry run', () => App.UtilityDryRun(props.kind, file))} disabled={!!busy || !file}>
            Dry run
          </button>
          {ledger ? (
            <button
              className="b danger"
              onClick={() => askPost()}
              disabled={!!busy || !ready || !toSend}
              title="Posts every Ready line of the last check; lines in error or waiting are not sent. Opens after a check of this file."
            >
              Post all ready{toSend ? ' (' + toSend + ')' : ''}…
            </button>
          ) : (
            <button className="b danger" onClick={() => askPost()} disabled={!!busy || !ready} title="Post opens after a check of this file with no error.">
              Post to OPERA Cloud…
            </button>
          )}
          {ledger && (
            <button className="b" onClick={compare} disabled={!!busy || !file || !report} title="Compares each line of the V5 report with the CSV file and with OPERA Cloud. Reads only.">
              Compare with V5 report
            </button>
          )}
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
                  {ledger && <th />}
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
                    {ledger && (
                      <td>
                        {r.status === 'Ready' && (
                          <button className="b small" onClick={() => askPost(r)} disabled={!!busy || !ready} title="Posts only this line, then reads it back.">
                            Post
                          </button>
                        )}
                      </td>
                    )}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      )}

      {cmp && (
        <div className="panel">
          <div className="row" style={{ marginBottom: 10 }}>
            <h3 style={{ margin: 0 }}>Compare with {reportTitle[props.kind]}</h3>
            {cmpOrder
              .filter((s) => cmp.summary[s])
              .map((s) => (
                <span key={s} className={'badge ' + cmpBadge(s)}>
                  {s} {cmp.summary[s]}
                </span>
              ))}
            <span className="sub mono" style={{ margin: 0 }}>
              {cmp.currencies?.join(' ')} · {cmp.out}
            </span>
          </div>
          <div className="tablewrap" style={{ marginBottom: 12 }}>
            <table>
              <thead>
                <tr>
                  <th>Total</th>
                  <th className="num">Printed on report</th>
                  <th className="num">Report lines</th>
                  <th className="num">CSV</th>
                  <th className="num">OPERA Cloud</th>
                </tr>
              </thead>
              <tbody>
                {cmp.totals.map((t) => (
                  <tr key={t.account ?? ''}>
                    <td className="mono">{t.account ? 'Account ' + t.account : <b>All</b>}</td>
                    <td className="mono num">{money(t.printed)}</td>
                    <td className={'mono num' + (t.printed && t.printed !== t.report ? ' bad' : '')}>{money(t.report)}</td>
                    <td className={'mono num' + (t.csv !== t.report ? ' bad' : '')}>{money(t.csv)}</td>
                    <td className={'mono num' + (t.cloud !== t.report ? ' bad' : '')}>{money(t.cloud)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <div className="row" style={{ marginBottom: 10 }}>
            <span className="sub" style={{ margin: 0 }}>
              Amounts as the report prints them. Results also in compare.csv in the run folder.
            </span>
            <span className="grow" />
            <label className="check" style={{ marginRight: 0 }}>
              <select value={cmpFilter} onChange={(e) => setCmpFilter(e.target.value as typeof cmpFilter)} aria-label="Show">
                <option value="diff">Differences</option>
                <option value="all">All lines</option>
              </select>
            </label>
          </div>
          <div className="tablewrap">
            <table>
              <thead>
                <tr>
                  <th>Status</th>
                  {props.kind === 'ar-ledger' && <th>Account</th>}
                  <th>{keyName}</th>
                  <th>Page</th>
                  <th className="num">Report</th>
                  <th className="num">CSV</th>
                  <th className="num">OPERA Cloud</th>
                  <th>CSV line</th>
                  <th>Problem</th>
                </tr>
              </thead>
              <tbody>
                {cmpShown.map((r, i) => (
                  <tr key={i}>
                    <td>
                      <span className={'badge ' + cmpBadge(r.status)}>{r.status}</span>
                    </td>
                    {props.kind === 'ar-ledger' && <td className="mono">{r.account}</td>}
                    <td className="mono">{r.key || r.date}</td>
                    <td>{r.page ?? ''}</td>
                    <td className="mono num">{money(r.report)}</td>
                    <td className="mono num">{money(r.csv)}</td>
                    <td className="mono num">{money(r.cloud)}</td>
                    <td>{r.lines?.join(', ')}</td>
                    <td>{r.problem ?? ''}</td>
                  </tr>
                ))}
                {cmpShown.length === 0 && (
                  <tr>
                    <td colSpan={9} className="sub">
                      No differences.
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>
        </div>
      )}

      {confirming && (
        <div className="modal-back">
          <div className="modal wide">
            <h3>{oneLine ? 'Post line ' + oneLine.line + ' to OPERA Cloud?' : 'Post to OPERA Cloud?'}</h3>
            <div className="grid2 kv">
              <span>Host</span>
              <span className="mono">
                {env?.host} {env?.uat ? <span className="badge ok">UAT</span> : <span className="badge err">not UAT</span>}
              </span>
              <span>Hotel</span>
              <span className="mono">{env?.hotelId}</span>
              <span>File</span>
              <span className="mono">{file}</span>
              {oneLine ? (
                <>
                  <span>Line</span>
                  <span>
                    <b>{oneLine.line}</b> <span className="mono">{oneLine.key}</span>
                  </span>
                  <span>Posting</span>
                  <span>{oneLine.target ?? ''}</span>
                  <span>{props.columns.cloud}</span>
                  <span className="mono">{oneLine.room ?? oneLine.reservation ?? ''}</span>
                </>
              ) : (
                <>
                  <span>To send</span>
                  <span>
                    <b>{toSend}</b> line{toSend === 1 ? '' : 's'} (from the last {lastLabel.toLowerCase() || 'check'}); lines already right are not sent
                    {ledger && (counts.Error || counts.Waiting) ? (
                      <>
                        ; not sent: {counts.Error ?? 0} in error, {counts.Waiting ?? 0} waiting
                      </>
                    ) : null}
                  </span>
                </>
              )}
            </div>
            <div className="row" style={{ justifyContent: 'flex-end', marginTop: 14 }}>
              <button className="b" onClick={() => setConfirming(false)}>
                Cancel
              </button>
              <button className="b danger" onClick={post} title="Each change is read back from OPERA Cloud. A line set by an earlier run is not sent again.">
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
