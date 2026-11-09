// One utility of the Post migration tab (phase 20e), in the new layout: the same steps as the
// current Utilities screen (screens/Utility.tsx), through the same App methods, so the results
// are the same: pick the V5 CSV export, Check (read-only), Dry run (planned requests), Post after
// a confirm, and for the ledgers "Check against V5 report" (`utility compare`, read-only).
// New here: the ledger lines left Waiting (reservation or AR account not in OPERA Cloud yet) are
// remembered per hotel, checked again on request and posted only once that check finds them Ready.
import { useEffect, useMemo, useRef, useState } from 'react'
import { App, errorText, EventsOn, failure, output, Result } from '../../api'
import type { config, ui } from '../../wailsjs/go/models'
import { badge, CmpOut, cmpBadge, cmpOrder, cmpValue, ledgerKinds, money, order, reportExt, reportTitle, roomReport, Row, RunOut, UtilityInfo } from '../../utilities'
import { Hint, Pill } from '../parts'

// What the confirm is for: every Ready line, one line, or the waiting lines now ready.
type Ask = { what: 'all' } | { what: 'line'; row: Row } | { what: 'waiting'; lines: number[] }

export default function UtilityStep(props: { u: UtilityInfo; hotelId: string; active: boolean; onBack: () => void; onChanged: () => void }) {
  const { kind, title, columns } = props.u
  const ledger = ledgerKinds.includes(kind)
  const hasReport = kind in reportTitle
  const rooms = roomReport(kind)
  const [file, setFile] = useState('')
  const [report, setReport] = useState('')
  const [loaded, setLoaded] = useState(false)
  const [rows, setRows] = useState<Row[]>()
  const [last, setLast] = useState<RunOut>()
  const [lastLabel, setLastLabel] = useState('')
  const [cmp, setCmp] = useState<CmpOut>()
  const [ready, setReady] = useState(false)
  const [waiting, setWaiting] = useState<ui.WaitingLine[]>([])
  const [recheck, setRecheck] = useState<ui.Recheck>()
  const [env, setEnv] = useState<config.EnvStatus>()
  const [ask, setAsk] = useState<Ask>()
  // The hotel code typed in the confirm, as in Step 5 (user 2026-11-08); checked again in Go.
  const [code, setCode] = useState('')
  const codeOK = code.trim().toUpperCase() === props.hotelId.toUpperCase()
  const [filter, setFilter] = useState<'all' | 'problems' | 'send'>('all')
  const [cmpFilter, setCmpFilter] = useState<'all' | 'diff'>('diff')
  const [busy, setBusy] = useState('')
  const [err, setErr] = useState('')
  const [lines, setLines] = useState<string[]>([])
  const logEnd = useRef<HTMLDivElement>(null)

  const listening = useRef(false)
  useEffect(() => EventsOn('log', (l: string) => listening.current && setLines((ls) => [...ls, l])), [])
  // In braces: newer browsers return a Promise from scrollIntoView, which React would take as
  // the effect's cleanup ("destroy is not a function").
  useEffect(() => {
    logEnd.current?.scrollIntoView({ block: 'nearest' })
  }, [lines])
  useEffect(() => {
    Promise.all([App.UtilityFile(kind).then((f) => f && setFile(f)), hasReport ? App.UtilityReport(kind).then((f) => f && setReport(f)) : undefined]).finally(() => setLoaded(true))
  }, [kind])
  // The files are remembered half a second after the last change, as on the current screen.
  useEffect(() => {
    if (!loaded) return
    const t = setTimeout(() => App.SetUtilityFile(kind, file).catch(() => undefined), 500)
    return () => clearTimeout(t)
  }, [file, loaded, kind])
  useEffect(() => {
    if (!loaded || !hasReport) return
    const t = setTimeout(() => App.SetUtilityReport(kind, report).catch(() => undefined), 500)
    return () => clearTimeout(t)
  }, [report, loaded, kind])
  const refresh = async () => {
    setReady(file ? await App.UtilityPostReady(kind, file).catch(() => false) : false)
    setWaiting(file && ledger ? await App.UtilityWaiting(kind, file).catch(() => []) : [])
  }
  useEffect(() => {
    if (!props.active) return
    refresh()
    App.EnvStatus().then(setEnv)
  }, [props.active, file])

  // step runs one command with its log; a failure is shown, else set gets the result.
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
    await refresh()
    props.onChanged()
  }
  const showCheck = (label: string) => (r: Result) => {
    setRows(output<Row[]>(r) ?? [])
    setLast(undefined)
    setLastLabel(label)
    setCmp(undefined)
  }
  const check = () => {
    setRecheck(undefined)
    step('Checking', () => App.UtilityCheck(kind, file), showCheck('Check'))
  }
  const run = (label: string, f: () => Promise<Result>) => {
    setRecheck(undefined)
    step(label, f, (r) => {
      const o = output<RunOut>(r)
      setRows(o?.rows ?? [])
      setLast(o)
      setLastLabel(label)
      setCmp(undefined)
    })
  }
  const compare = () =>
    step('Comparing', () => App.UtilityCompare(kind, file, report), (r) => {
      setCmp(output<CmpOut>(r))
      setRows(undefined)
    })
  // The recheck is a whole check (it also refreshes the post gate); its result fills the table.
  const checkWaiting = async () => {
    setBusy('Checking the waiting lines')
    setErr('')
    setLines([])
    listening.current = true
    try {
      const r = await App.UtilityRecheckWaiting(kind, file)
      setRecheck(r)
      showCheck('Check of the waiting lines')(r.result)
    } catch (e) {
      setErr(errorText(e))
      setRecheck(undefined)
    }
    listening.current = false
    setBusy('')
    await refresh()
    props.onChanged()
  }
  const post = () => {
    const a = ask
    const typed = code
    setAsk(undefined)
    setCode('') // the next post is confirmed again
    if (!a || !codeOK) return
    if (a.what === 'waiting') run('Post of the waiting lines now ready', () => App.UtilityPostWaiting(kind, file, a.lines, typed))
    else if (a.what === 'line') run('Post line ' + a.row.line, () => App.UtilityPostConfirmed(kind, file, [a.row.line], typed))
    else run('Post', () => App.UtilityPostConfirmed(kind, file, [], typed))
  }
  const browse = async () => {
    try {
      const p = await App.OpenCSV(title + ' export (CSV)', file)
      if (p) setFile(p)
    } catch (e) {
      setErr(errorText(e))
    }
  }
  const browseReport = async () => {
    try {
      const p = await App.OpenReport(kind, reportTitle[kind] + ' report (' + reportExt(kind).toUpperCase() + ')', report, file)
      if (p) setReport(p)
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
    () => (rows ?? []).filter((r) => filter === 'all' || (filter === 'problems' ? ['Error', 'Failed', 'Ignore', 'Waiting'].includes(r.status) : r.status === 'Ready')),
    [rows, filter],
  )
  const toSend = counts.Ready ?? 0
  const cmpShown = (cmp?.rows ?? []).filter((r) => cmpFilter === 'all' || (r.status !== 'Match' && r.status !== 'Ignored'))
  const keyName = rooms ? 'Room' : kind === 'ar-ledger' ? 'Invoice' : 'Confirmation'
  const nowReady = recheck?.nowReady.map((l) => l.line) ?? []
  const whatWaits = kind === 'ar-ledger' ? 'AR account' : 'reservation'

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
      <div className="n-row">
        <button type="button" className="n-btn" onClick={props.onBack} title="Back to the five utilities">
          ← All utilities
        </button>
      </div>
      <h1>
        {title}
        <Hint text={props.u.intro} />
      </h1>

      <section className="n-card n-form" style={{ maxWidth: 'none' }}>
        <label>
          V5 export (CSV)
          <span className="n-row" style={{ flexWrap: 'nowrap' }}>
            <input className="mono" style={{ flex: 1, minWidth: 0 }} value={file} onChange={(e) => setFile(e.target.value)} placeholder="V5 export (.csv)" />
            <button type="button" className="n-btn" onClick={browse} title="Pick the CSV file the V5 report exported">
              Browse…
            </button>
          </span>
        </label>
        {hasReport && (
          <label>
            V5 report ({reportExt(kind).toUpperCase()}), to check against
            <span className="n-row" style={{ flexWrap: 'nowrap' }}>
              <input className="mono" style={{ flex: 1, minWidth: 0 }} value={report} onChange={(e) => setReport(e.target.value)} placeholder={reportTitle[kind] + ' report (.' + reportExt(kind) + ')'} />
              <button type="button" className="n-btn" onClick={browseReport} title={rooms ? 'Pick the Room Status report saved as delimited data (.txt) in V5' : 'Pick the ' + reportTitle[kind] + ' report printed to PDF in V5'}>
                Browse…
              </button>
            </span>
          </label>
        )}
        <div className="n-row">
          <button type="button" className="n-btn primary" onClick={check} disabled={!!busy || !file} title="Reads the file and OPERA Cloud and lists what each line would do. Sends nothing.">
            Check
          </button>
          <button type="button" className="n-btn" onClick={() => run('Dry run', () => App.UtilityDryRun(kind, file))} disabled={!!busy || !file} title="Writes the requests a post would send into a run folder. Sends nothing.">
            Dry run
          </button>
          {ledger ? (
            <button
              type="button"
              className="n-btn"
              onClick={() => setAsk({ what: 'all' })}
              disabled={!!busy || !ready || !toSend}
              title="Posts every Ready line of the last check; lines in error or waiting are not sent. Opens after a check of this file."
            >
              Post all ready{toSend ? ' (' + toSend + ')' : ''}…
            </button>
          ) : (
            <button type="button" className="n-btn" onClick={() => setAsk({ what: 'all' })} disabled={!!busy || !ready} title="Post opens after a check of this file with no error.">
              Post to OPERA Cloud…
            </button>
          )}
          {hasReport && (
            <button type="button" className="n-btn" onClick={compare} disabled={!!busy || !file || !report} title={rooms ? 'Compares each room of the Room Status report (.txt, taken as printed on the business date) with the CSV file and with OPERA Cloud. Reads only.' : 'Compares each line of the V5 report with the CSV file and with OPERA Cloud. Reads only.'}>
              Check against V5 report
            </button>
          )}
          {busy && (
            <>
              <span className="n-dim">{busy}…</span>
              <button type="button" className="n-btn" onClick={() => App.Cancel()} title="Stops after the request being sent; nothing is sent twice">
                Stop
              </button>
            </>
          )}
        </div>
        <div className="n-row">
          <span className="n-dim">Post:</span>
          {!file ? <Pill tone="idle">Pick the CSV file</Pill> : ready ? <Pill tone="ok">Open for this file</Pill> : <Pill tone="idle">Check the file first</Pill>}
        </div>
        {err && <div className="n-msg err">{err}</div>}
      </section>

      {ledger && file && (waiting.length > 0 || recheck) && (
        <section className="n-card">
          <h2>
            Waiting lines
            <Hint text={`The ${whatWaits} is not in OPERA Cloud yet. Once it is (after the main post), check the lines again; only the lines that are ready then can be posted.`} />
          </h2>
          {waiting.length > 0 ? (
            <p>
              {waiting.length === 1 ? '1 line waits' : waiting.length + ' lines wait'} for the {whatWaits}.
            </p>
          ) : (
            <p>No line waits any more.</p>
          )}
          <div className="n-row">
            <button type="button" className="n-btn primary" onClick={checkWaiting} disabled={!!busy || waiting.length === 0} title="Checks the whole file again (read-only) and shows what became of the waiting lines">
              Check the waiting lines again
            </button>
            {recheck && (
              <button
                type="button"
                className="n-btn"
                onClick={() => setAsk({ what: 'waiting', lines: nowReady })}
                disabled={!!busy || nowReady.length === 0}
                title="Posts only the waiting lines that this check found Ready. Lines still waiting are never sent."
              >
                Post the {nowReady.length} {nowReady.length === 1 ? 'line' : 'lines'} now ready…
              </button>
            )}
          </div>
          {recheck && (
            <>
              <div className="n-tiles" style={{ width: '100%' }} aria-label="The waiting lines now">
                <div className={'n-tile' + (recheck.nowReady.length ? ' ok' : '')}>
                  <span className="n-tile-n">{recheck.nowReady.length}</span>Ready now
                </div>
                <div className={'n-tile' + (recheck.stillWaiting.length ? ' warn' : '')}>
                  <span className="n-tile-n">{recheck.stillWaiting.length}</span>Still waiting
                </div>
                <div className={'n-tile' + (recheck.other.length ? ' bad' : '')}>
                  <span className="n-tile-n">{recheck.other.length}</span>Something else now
                </div>
              </div>
              {recheck.other.length > 0 && (
                <div className="n-old" style={{ width: '100%' }}>
                  <table style={{ width: '100%' }}>
                    <thead>
                      <tr>
                        <th>Line</th>
                        <th>V5</th>
                        <th>Now</th>
                        <th>Problem</th>
                      </tr>
                    </thead>
                    <tbody>
                      {recheck.other.map((l) => (
                        <tr key={l.line}>
                          <td>{l.line}</td>
                          <td className="mono">{l.key}</td>
                          <td>{l.status}</td>
                          <td>{l.problem ?? ''}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </>
          )}
        </section>
      )}

      {(busy || lines.length > 0) && (
        <section className="n-card n-old">
          <h2>Log</h2>
          <pre className="log" style={{ width: '100%', boxSizing: 'border-box' }}>
            {lines.join('\n')}
            <div ref={logEnd} />
          </pre>
        </section>
      )}

      {rows && (
        <section className="n-card n-old">
          <div className="n-row" style={{ width: '100%' }}>
            <h2>{lastLabel}</h2>
            {order
              .filter((s) => counts[s])
              .map((s) => (
                <span key={s} className={'badge ' + badge[s]}>
                  {s} {counts[s]}
                </span>
              ))}
            {last && <span className="n-dim mono">run {last.run}</span>}
            <span style={{ flex: 1 }} />
            <select value={filter} onChange={(e) => setFilter(e.target.value as typeof filter)} aria-label="Show">
              <option value="all">All lines</option>
              <option value="problems">Errors, waiting and ignored</option>
              <option value="send">To send</option>
            </select>
          </div>
          <div className="tablewrap" style={{ width: '100%' }}>
            <table>
              <thead>
                <tr>
                  <th>Status</th>
                  <th>Line</th>
                  <th>V5</th>
                  <th>{columns.cloud}</th>
                  <th>{columns.target}</th>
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
                          <button className="b small" onClick={() => setAsk({ what: 'line', row: r })} disabled={!!busy || !ready} title="Posts only this line, then reads it back.">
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
        </section>
      )}

      {cmp && (
        <section className="n-card n-old">
          <div className="n-row" style={{ width: '100%' }}>
            <h2>Check against the {reportTitle[kind]} report</h2>
            {cmpOrder
              .filter((s) => cmp.summary[s])
              .map((s) => (
                <span key={s} className={'badge ' + cmpBadge(s)}>
                  {s} {cmp.summary[s]}
                </span>
              ))}
            <span className="n-dim mono">
              {cmp.currencies?.join(' ')} · {cmp.out}
            </span>
          </div>
          <div className="tablewrap" style={{ width: '100%' }}>
            <table>
              <thead>
                <tr>
                  <th>Total</th>
                  {!rooms && <th className="num">Printed on report</th>}
                  <th className="num">{rooms ? 'Report' : 'Report lines'}</th>
                  <th className="num">CSV</th>
                  <th className="num">OPERA Cloud</th>
                </tr>
              </thead>
              <tbody>
                {cmp.totals.map((t) => (
                  <tr key={t.label ?? t.account ?? ''}>
                    <td className="mono">{t.label ? t.label : t.account ? 'Account ' + t.account : <b>All</b>}</td>
                    {!rooms && <td className="mono num">{money(t.printed)}</td>}
                    <td className={'mono num' + (t.printed && t.printed !== t.report ? ' bad' : '')}>{cmpValue(kind, t.report)}</td>
                    <td className={'mono num' + (t.csv !== t.report ? ' bad' : '')}>{cmpValue(kind, t.csv)}</td>
                    <td className={'mono num' + (t.cloud !== t.report ? ' bad' : '')}>{cmpValue(kind, t.cloud)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <div className="n-row" style={{ width: '100%' }}>
            <span className="n-dim">{rooms ? 'Room statuses as V5 codes on all three sides; the report is taken as printed on the business date.' : 'Amounts as the report prints them.'} Results also in compare.json and compare.csv in the run folder.</span>
            <span style={{ flex: 1 }} />
            <select value={cmpFilter} onChange={(e) => setCmpFilter(e.target.value as typeof cmpFilter)} aria-label="Show">
              <option value="diff">Differences</option>
              <option value="all">All lines</option>
            </select>
          </div>
          <div className="tablewrap" style={{ width: '100%' }}>
            <table>
              <thead>
                <tr>
                  <th>Status</th>
                  {kind === 'ar-ledger' && <th>Account</th>}
                  <th>{keyName}</th>
                  {!rooms && <th>Page</th>}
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
                    {kind === 'ar-ledger' && <td className="mono">{r.account}</td>}
                    <td className="mono">{r.key || r.date}</td>
                    {!rooms && <td>{r.page ?? ''}</td>}
                    <td className="mono num">{cmpValue(kind, r.report)}</td>
                    <td className="mono num">{cmpValue(kind, r.csv)}</td>
                    <td className="mono num">{cmpValue(kind, r.cloud)}</td>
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
        </section>
      )}

      {ask && (
        <div className="modal-back">
          <div className="modal wide">
            <h3>{ask.what === 'line' ? 'Post line ' + ask.row.line + ' to OPERA Cloud?' : ask.what === 'waiting' ? 'Post the waiting lines now ready?' : 'Post to OPERA Cloud?'}</h3>
            <div className="grid2 kv">
              <span>Host</span>
              <span className="mono">
                {env?.host} {env?.uat ? <span className="badge ok">UAT</span> : <span className="badge err">not UAT</span>}
              </span>
              <span>Hotel</span>
              <span className="mono">{env?.hotelId}</span>
              <span>File</span>
              <span className="mono">{file}</span>
              {ask.what === 'line' && (
                <>
                  <span>Line</span>
                  <span>
                    <b>{ask.row.line}</b> <span className="mono">{ask.row.key}</span>
                  </span>
                  <span>Posting</span>
                  <span>{ask.row.target ?? ''}</span>
                  <span>{columns.cloud}</span>
                  <span className="mono">{ask.row.room ?? ask.row.reservation ?? ''}</span>
                </>
              )}
              {ask.what === 'waiting' && (
                <>
                  <span>To send</span>
                  <span>
                    <b>{ask.lines.length}</b> {ask.lines.length === 1 ? 'line' : 'lines'} (CSV {ask.lines.length === 1 ? 'line' : 'lines'} {ask.lines.join(', ')}); {recheck?.stillWaiting.length ?? 0} still
                    waiting, not sent
                  </span>
                </>
              )}
              {ask.what === 'all' && (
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
            <label style={{ display: 'flex', flexDirection: 'column', gap: 4, marginTop: 14 }}>
              <span>Type the hotel code {props.hotelId} to confirm</span>
              <input className="mono" value={code} onChange={(e) => setCode(e.target.value)} placeholder={props.hotelId} autoFocus />
            </label>
            <div className="row" style={{ justifyContent: 'flex-end', marginTop: 14 }}>
              <button
                className="b"
                onClick={() => {
                  setAsk(undefined)
                  setCode('')
                }}
              >
                Cancel
              </button>
              <button
                className="b danger"
                onClick={post}
                disabled={!codeOK}
                title={codeOK ? 'Each change is read back from OPERA Cloud. A line set by an earlier run is not sent again.' : 'Type the hotel code first'}
              >
                Post now
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  )
}
