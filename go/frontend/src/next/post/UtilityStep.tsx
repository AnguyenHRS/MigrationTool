// One utility of the Post migration tab (phase 20e; for the casual user, phase 20r). One card
// follows the situation: choose the CSV, checking, ready (the lines to send, the hotel code typed
// on the card, Post), posting, everything posted. The check (read-only) runs by itself when the
// screen opens with a file and when the file is chosen or changed, once per file; a post never
// starts by itself. Errors are grouped with the fix first. Ledger lines left Waiting (the
// reservation or AR account not in OPERA Cloud yet) are one line with Check again, then only the
// lines that check finds Ready can be posted. "Check against the V5 report" is a second card. Every
// line (with Post per line for the ledgers), Dry run, the run folder and the log are under
// Details. The App methods, the post gate and the hotel-code confirm in Go are those of 20e.
import { useEffect, useMemo, useRef, useState } from 'react'
import { App, errorText, EventsOn, failure, output, Result } from '../../api'
import type { config, ui } from '../../wailsjs/go/models'
import { badge, CmpOut, cmpBadge, cmpOrder, cmpValue, ledgerKinds, money, order, reportExt, reportTitle, roomReport, Row, RunOut, UtilityInfo } from '../../utilities'
import { Attention, Disclose, Hint, Pill, StoreNotice } from '../parts'
import { changedText, countRows, errorGroups, fixText, isWarningLine, linesText, outcome, shownLines, situation, type LineFilter } from './utilityModel'
import { arTemplateValues } from './resolveModel'

function runText(r: ui.LastRun): string {
  const counts = Object.entries(r.summary ?? {})
    .filter(([, n]) => n > 0)
    .map(([k, n]) => k + ' ' + n)
    .join(', ')
  return r.mode + ' ' + r.run + (counts ? ': ' + counts : '')
}

export default function UtilityStep(props: {
  u: UtilityInfo
  hotelId: string
  active: boolean
  card?: ui.UtilityCard // the overview's card: the newest runs of the kind
  running: string // a task running in the hotel (20y); the check does not start meanwhile
  onBack: () => void
  onChanged: () => void
  onMap: () => void
  onConnect: () => void
  onRunning: (on: boolean) => void
}) {
  const { kind, title, columns } = props.u
  const ledger = ledgerKinds.includes(kind)
  const hasReport = kind in reportTitle
  const rooms = roomReport(kind)
  const [file, setFile] = useState('')
  const [report, setReport] = useState('')
  const [loaded, setLoaded] = useState(false)
  const [rows, setRows] = useState<Row[]>()
  const [last, setLast] = useState<RunOut>()
  const [dry, setDry] = useState<RunOut>()
  const [cmp, setCmp] = useState<CmpOut>()
  const [cmpErr, setCmpErr] = useState('')
  const [ready, setReady] = useState(false)
  const [waiting, setWaiting] = useState<ui.WaitingLine[]>([])
  const [recheck, setRecheck] = useState<ui.Recheck>()
  const [env, setEnv] = useState<config.EnvStatus>()
  // The hotel code typed on the card, as in Step 5 (user 2026-11-08); checked again in Go and
  // cleared after each post, so every post is confirmed again.
  const [code, setCode] = useState('')
  const codeOK = code.trim().toUpperCase() === props.hotelId.toUpperCase()
  const [filter, setFilter] = useState<LineFilter>('all')
  // Ignore lines (warnings) hidden until asked for; the choice is not saved (phase 23b).
  const [showWarnings, setShowWarnings] = useState(false)
  const [cmpFilter, setCmpFilter] = useState<'all' | 'diff'>('diff')
  const [busy, setBusy] = useState('')
  useEffect(() => props.onRunning(!!busy), [busy])
  const [err, setErr] = useState('')
  const [templateMsg, setTemplateMsg] = useState('')
  const [lines, setLines] = useState<string[]>([])
  const listening = useRef(false)
  useEffect(() => EventsOn('log', (l: string) => listening.current && setLines((ls) => [...ls, l])), [])

  useEffect(() => {
    Promise.all([App.UtilityFile(kind).then((f) => f && setFile(f)), hasReport ? App.UtilityReport(kind).then((f) => f && setReport(f)) : undefined]).finally(() => setLoaded(true))
  }, [kind])
  // The files are remembered half a second after the last change.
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
  const step = async (label: string, f: () => Promise<Result>, set: (r: Result) => void, onErr: (e: string) => void = setErr) => {
    setBusy(label)
    setErr('')
    onErr('')
    setLines([])
    listening.current = true
    try {
      const r = await f()
      listening.current = false
      const stop = failure(r)
      if (stop) onErr(stop)
      else set(r)
    } catch (e) {
      onErr(errorText(e))
    }
    listening.current = false
    setBusy('')
    await refresh()
    props.onChanged()
  }
  const showCheck = (r: Result) => {
    setRows(output<Row[]>(r) ?? [])
    setLast(undefined)
  }
  const check = () => {
    setRecheck(undefined)
    step('Checking', () => App.UtilityCheck(kind, file), showCheck)
  }
  const dryRun = () => step('Dry run', () => App.UtilityDryRun(kind, file), (r) => setDry(output<RunOut>(r)))
  const posted = (r: Result) => {
    const o = output<RunOut>(r)
    setRows(o?.rows ?? [])
    setLast(o)
  }
  const compare = () =>
    step('Comparing with the V5 report', () => App.UtilityCompare(kind, file, report), (r) => setCmp(output<CmpOut>(r)), setCmpErr)
  // The recheck is a whole check (it also refreshes the post gate); its result fills the lines.
  const checkWaiting = async () => {
    setBusy('Checking the waiting lines')
    setErr('')
    setLines([])
    listening.current = true
    try {
      const r = await App.UtilityRecheckWaiting(kind, file)
      setRecheck(r)
      showCheck(r.result)
    } catch (e) {
      setErr(errorText(e))
      setRecheck(undefined)
    }
    listening.current = false
    setBusy('')
    await refresh()
    props.onChanged()
  }
  const post = (what: 'all' | 'waiting' | number) => {
    const typed = code
    setCode('') // the next post is confirmed again
    if (!codeOK) return
    setRecheck(undefined)
    if (what === 'waiting') step('Posting the waiting lines now ready', () => App.UtilityPostWaiting(kind, file, nowReady, typed), posted)
    else if (typeof what === 'number') step('Posting line ' + what, () => App.UtilityPostConfirmed(kind, file, [what], typed), posted)
    else step('Posting', () => App.UtilityPostConfirmed(kind, file, [], typed), posted)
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
      setCmpErr(errorText(e))
    }
  }

  // The check runs by itself once per file: when the screen opens with one and half a second
  // after it is chosen or changed; never while a task runs (it waits for it to end).
  const checkedFor = useRef('')
  useEffect(() => {
    if (!props.active || !loaded || busy || props.running || !/\.csv$/i.test(file.trim()) || checkedFor.current === file) return
    const t = setTimeout(() => {
      checkedFor.current = file
      check()
    }, 500)
    return () => clearTimeout(t)
  }, [props.active, loaded, file, busy, props.running])
  // Another file: the results of the old one go.
  const shownFor = useRef('')
  useEffect(() => {
    if (!loaded) return
    if (shownFor.current && shownFor.current !== file) {
      setRows(undefined)
      setLast(undefined)
      setDry(undefined)
      setCmp(undefined)
      setRecheck(undefined)
      setErr('')
    }
    shownFor.current = file
  }, [file, loaded])

  const counts = useMemo(() => countRows(rows), [rows])
  // The AR template of Manual resolved (phase 23d): the waiting lines' account numbers, the
  // OPERA Cloud AR number left to fill.
  const saveARTemplate = async () => {
    setTemplateMsg('')
    try {
      const path = await App.SaveCSV('Save the AR template', 'resolve-ar.csv', file)
      if (!path) return
      const n = await App.ResolveTemplate('ar', path, arTemplateValues(rows))
      setTemplateMsg('Saved with ' + n + (n === 1 ? ' account' : ' accounts') + ' to fill: put the OPERA Cloud AR number beside each, then use Resolved by hand on Step 5 Post.')
    } catch (e) {
      setTemplateMsg(errorText(e))
    }
  }
  const shown = useMemo(() => shownLines(rows, filter, showWarnings), [rows, filter, showWarnings])
  const warningLines = (rows ?? []).filter(isWarningLine).length
  const groups = useMemo(() => errorGroups(rows), [rows])
  const toSend = counts.Ready ?? 0
  const cmpDiff = (cmp?.rows ?? []).filter((r) => r.status !== 'Match' && r.status !== 'Ignored')
  const cmpShown = cmpFilter === 'all' ? cmp?.rows ?? [] : cmpDiff
  const keyName = rooms ? 'Room' : kind === 'ar-ledger' ? 'Invoice' : 'Confirmation'
  const nowReady = recheck?.nowReady.map((l) => l.line) ?? []
  const whatWaits = kind === 'ar-ledger' ? 'AR account' : 'reservation'
  const sit = situation({ file, busy, err, rows, last, ready, ledger })
  const canPost = (sit === 'ready' || nowReady.length > 0) && !busy

  const checkBtn = (primary: boolean) => (
    <button type="button" className={'n-btn' + (primary ? ' primary' : '')} onClick={check} disabled={!!busy || !file.trim()} title="Reads the file and OPERA Cloud and lists what each line would do. Sends nothing.">
      Check again
    </button>
  )
  const codeBox = (
    <label title="Type the OPERA Cloud Hotel ID of this hotel to confirm the post.">
      <span>
        Type the hotel code {props.hotelId} to post to <span className="mono">{env?.host}</span> {env && (env.uat ? <Pill tone="ok">UAT</Pill> : <Pill tone="bad">not UAT</Pill>)}
      </span>
      <input className="mono" value={code} onChange={(e) => setCode(e.target.value)} />
    </label>
  )

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
      <div className="n-row">
        <button type="button" className="n-btn" onClick={props.onBack} disabled={!!busy} title={busy ? 'Wait for the task to finish, or stop it' : 'Back to all utilities'}>
          ← All utilities
        </button>
      </div>
      <h1>
        {title}
        <Hint text={props.u.intro} />
      </h1>
      <StoreNotice active={props.active} recheck={busy} />

      <section className="n-card n-form" style={{ maxWidth: 'none' }} aria-live="polite">
        <label>
          V5 export (CSV)
          <span className="n-row" style={{ flexWrap: 'nowrap' }}>
            <input className="mono" style={{ flex: 1, minWidth: 0 }} value={file} onChange={(e) => setFile(e.target.value)} disabled={!!busy} title="The V5 export of this utility (.csv)" />
            <button type="button" className="n-btn" onClick={browse} disabled={!!busy} title="Pick the CSV file the V5 report exported; the check runs by itself">
              Browse…
            </button>
          </span>
        </label>

        {sit === 'choose' && <div className="n-dim">Choose the CSV file the V5 report exported. The check runs by itself (read-only).</div>}

        {sit === 'busy' && (
          <div className="n-row">
            <Pill tone="idle">{busy}…</Pill>
            <span className="n-dim">{busy.startsWith('Posting') ? 'Each line is read back from OPERA Cloud' : 'Read-only: nothing is sent'}</span>
            <button type="button" className="n-btn" onClick={() => App.Cancel()} title="Stops after the request being sent; nothing is sent twice">
              Stop
            </button>
          </div>
        )}

        {sit === 'failed' && (
          <>
            <div className="n-row">
              <Pill tone="bad">Stopped</Pill>
              <span>{err}</span>
            </div>
            <div className="n-row">{checkBtn(true)}</div>
          </>
        )}

        {sit === 'unchecked' && (
          <div className="n-row">
            <Pill tone="idle">Not checked</Pill>
            <button type="button" className="n-btn primary" onClick={check} disabled={!!busy} title="Reads the file and OPERA Cloud and lists what each line would do. Sends nothing.">
              Check
            </button>
          </div>
        )}

        {(sit === 'ready' || sit === 'posted' || sit === 'errors' || sit === 'stale' || sit === 'nothing') && (
          <>
            <div className="n-row">
              <Pill tone={sit === 'ready' ? 'ok' : sit === 'errors' || (sit === 'posted' && (last?.summary.failed ?? 0) > 0) ? 'bad' : sit === 'stale' ? 'warn' : 'ok'}>
                {sit === 'ready' ? 'Ready' : sit === 'posted' ? 'Posted' : sit === 'errors' ? 'Errors' : sit === 'stale' ? 'Changed' : 'Done'}
              </Pill>
              <span>{outcome(sit, counts, last, whatWaits) + (sit === 'posted' ? '' : changedText(rows))}</span>
            </div>
            {sit === 'ready' && (
              <>
                {codeBox}
                <div className="n-row">
                  <button type="button" className="n-btn primary" onClick={() => post('all')} disabled={!codeOK || !canPost} title={codeOK ? (kind === 'room-status' ? '' : 'Each line is read back from OPERA Cloud. ') + 'A line set by an earlier run is not sent again.' : 'Type the hotel code first'}>
                    {'Post ' + toSend + (toSend === 1 ? ' line' : ' lines')}
                  </button>
                  {checkBtn(false)}
                </div>
              </>
            )}
            {sit !== 'ready' && <div className="n-row">{checkBtn(sit === 'stale' || sit === 'errors')}</div>}
          </>
        )}

        {/* Waiting lines (ledgers): one line, Check again, then only the lines ready now. */}
        {ledger && file && !busy && (waiting.length > 0 || recheck) && (
          <div className="n-row">
            <Pill tone="warn">Waiting</Pill>
            <span>
              {recheck
                ? `${recheck.nowReady.length} ready now, ${recheck.stillWaiting.length} still waiting${recheck.other.length ? ', ' + recheck.other.length + ' something else (' + recheck.other.map((l) => 'line ' + l.line + ' ' + l.status).join(', ') + ')' : ''}`
                : `${waiting.length === 1 ? '1 line waits' : waiting.length + ' lines wait'} for the ${whatWaits} to be in OPERA Cloud`}
            </span>
            <Hint text={`The ${whatWaits} is not in OPERA Cloud yet. Once it is (after the main post), check the lines again; only the lines that are ready then can be posted.`} />
            {waiting.length > 0 && (
              <button type="button" className="n-btn" onClick={checkWaiting} disabled={!!busy} title="Checks the whole file again (read-only) and shows what became of the waiting lines">
                Check the waiting lines again
              </button>
            )}
          </div>
        )}
        {nowReady.length > 0 && !busy && (
          <>
            {sit !== 'ready' && codeBox}
            <div className="n-row">
              <button type="button" className="n-btn primary" onClick={() => post('waiting')} disabled={!codeOK || !canPost} title={codeOK ? 'Posts only the waiting lines that this check found Ready. Lines still waiting are never sent.' : 'Type the hotel code first'}>
                Post the {nowReady.length} {nowReady.length === 1 ? 'line' : 'lines'} now ready
              </button>
            </div>
          </>
        )}
      </section>

      <Attention
        count={(counts.Error ?? 0) + (counts.Failed ?? 0)}
        items={groups.map((g) => ({
          key: g.key,
          fix: (
            <div className="n-row">
              <span>{fixText[g.fix]}</span>
              {g.fix === 'map' && (
                <button type="button" className="n-btn" onClick={props.onMap} title="Step 3: map the V5 codes">
                  Map codes
                </button>
              )}
              {g.fix === 'postings' && (
                <button type="button" className="n-btn" onClick={props.onConnect} title="Step 1 Connect: the Migration postings">
                  Connect
                </button>
              )}
            </div>
          ),
          detail: linesText(g.lines) + ': ' + g.example,
        }))}
      />

      {hasReport && (
        <section className="n-card n-form" style={{ maxWidth: 'none' }}>
          <h2>
            Check against the V5 report
            <Hint text={rooms ? 'Compares each room of the Room Status report (.txt, taken as printed on the business date) with the CSV file and with OPERA Cloud. Reads only.' : 'Compares each line of the ' + reportTitle[kind] + ' report (PDF) with the CSV file and with OPERA Cloud. Also lists money posted earlier that V5 no longer has. Reads only.'} />
          </h2>
          <label>
            V5 report ({reportExt(kind).toUpperCase()})
            <span className="n-row" style={{ flexWrap: 'nowrap' }}>
              <input className="mono" style={{ flex: 1, minWidth: 0 }} value={report} onChange={(e) => setReport(e.target.value)} disabled={!!busy} title={'The V5 ' + reportTitle[kind] + ' report (.' + reportExt(kind) + ')'} />
              <button type="button" className="n-btn" onClick={browseReport} disabled={!!busy} title={rooms ? 'Pick the Room Status report saved as delimited data (.txt) in V5' : 'Pick the ' + reportTitle[kind] + ' report printed to PDF in V5'}>
                Browse…
              </button>
            </span>
          </label>
          <div className="n-row">
            {cmp && (cmpDiff.length === 0 ? <Pill tone="ok">Matches the report</Pill> : <Pill tone="bad">{cmpDiff.length + (cmpDiff.length === 1 ? ' difference' : ' differences')}</Pill>)}
            {cmp && (
              <span className="n-dim">
                {cmpOrder
                  .filter((s) => cmp.summary[s])
                  .map((s) => s + ' ' + cmp.summary[s])
                  .join(' · ')}
              </span>
            )}
            <button type="button" className={'n-btn' + (cmp ? '' : ' primary')} onClick={compare} disabled={!!busy || !file.trim() || !report.trim()} title="Reads the report, the CSV file and OPERA Cloud. Sends nothing.">
              {cmp ? 'Check against the report again' : 'Check against the V5 report'}
            </button>
          </div>
          {cmpErr && <div className="n-msg err">{cmpErr}</div>}
          {cmp && (
            <>
              <div className="n-row" style={{ width: '100%' }}>
                <span className="n-dim">{rooms ? 'Room statuses as V5 codes on all three sides; the report is taken as printed on the business date.' : 'Amounts as the report prints them.'}</span>
                <span style={{ flex: 1 }} />
                <select value={cmpFilter} onChange={(e) => setCmpFilter(e.target.value as typeof cmpFilter)} aria-label="Show">
                  <option value="diff">Differences</option>
                  <option value="all">All lines</option>
                </select>
              </div>
              {cmpShown.length > 0 && (
                <div className="tablewrap n-old" style={{ width: '100%' }}>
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
                    </tbody>
                  </table>
                </div>
              )}
              <Disclose label="Totals and the result files" title="The totals of the report, the CSV file and OPERA Cloud; compare.json and compare.csv">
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
                <div className="n-dim mono">
                  {cmp.currencies?.join(' ')} · compare.json and compare.csv in {cmp.out}
                </div>
              </Disclose>
            </>
          )}
        </section>
      )}

      <Disclose label="Details (every line, Dry run, the run folder, the log)" title="Every line with its status, Post per line for the ledgers, the dry run, the run folders and the log">
        <div className="n-row">
          <button type="button" className="n-btn" onClick={dryRun} disabled={!!busy || !file.trim()} title="Writes the requests a post would send into a run folder. Sends nothing.">
            Dry run
          </button>
          {dry && <span className="n-dim mono">dry run {dry.run}: {dry.out}</span>}
        </div>
        {last && <div className="n-dim mono">Last post: run {last.run}, {last.out}</div>}
        {props.card?.last && <div className="n-dim">Newest run of this utility: {runText(props.card.last)}</div>}
        {hasReport && props.card?.compare && <div className="n-dim">Newest check against the V5 report: {runText(props.card.compare)}</div>}

        {rows && (
          <>
            <div className="n-row" style={{ width: '100%' }}>
              <h3>{last ? 'The post' : 'The check'}</h3>
              {order
                .filter((s) => counts[s])
                .map((s) => (
                  <span key={s} className={'badge ' + badge[s]}>
                    {s} {counts[s]}
                  </span>
                ))}
              <span style={{ flex: 1 }} />
              <select value={filter} onChange={(e) => setFilter(e.target.value as typeof filter)} aria-label="Show">
                <option value="all">All lines</option>
                <option value="problems">{showWarnings ? 'Errors, waiting and ignored' : 'Errors and waiting'}</option>
                <option value="send">To send</option>
              </select>
              {warningLines > 0 && (
                <button
                  type="button"
                  className="b small"
                  aria-pressed={showWarnings}
                  onClick={() => setShowWarnings(!showWarnings)}
                  title="Ignore lines: left out on purpose (warnings). Hidden by default."
                >
                  {showWarnings ? 'Hide warnings' : 'Show warnings (' + warningLines + ')'}
                </button>
              )}
              {kind === 'ar-ledger' && arTemplateValues(rows).length > 0 && (
                <button
                  type="button"
                  className="b small"
                  onClick={saveARTemplate}
                  title="A CSV for Resolved by hand (Step 5 Post): the waiting accounts, for AR accounts made by hand in OPERA Cloud"
                >
                  AR template ({arTemplateValues(rows).length})
                </button>
              )}
            </div>
            {templateMsg && <div className="n-dim">{templateMsg}</div>}
            {ledger && sit === 'ready' && !codeOK && <div className="n-dim">Post per line uses the hotel code typed on the card above.</div>}
            {shown.length === 0 && !showWarnings && warningLines > 0 ? (
              <div className="msg ok">No line to show here; {warningLines === 1 ? '1 ignored line (warning) is' : warningLines + ' ignored lines (warnings) are'} hidden (Show warnings).</div>
            ) : (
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
                      <tr key={r.line} className={isWarningLine(r) ? 'weak' : undefined}>
                        <td>
                          <span className={'badge ' + badge[r.status]} title={r.status === 'Waiting' ? 'Pending: waits for its record in OPERA Cloud; a later check or post takes it' : undefined}>{r.status}</span>
                        </td>
                        <td>{r.line}</td>
                        <td className="mono">{r.key}</td>
                        <td className="mono">{r.room ?? r.reservation ?? ''}</td>
                        <td>{r.target ?? ''}</td>
                        <td>{r.problem ?? ''}</td>
                        {ledger && (
                          <td>
                            {r.status === 'Ready' && (
                              <button
                                className="b small"
                                onClick={() => post(r.line)}
                                disabled={!!busy || !ready || !codeOK}
                                title={!codeOK ? 'Type the hotel code on the card first' : 'Posts only line ' + r.line + ' (' + r.key + '), then reads it back.'}
                              >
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
            )}
          </>
        )}

        <h3>Log</h3>
        {lines.length > 0 ? <pre className="log">{lines.join('\n')}</pre> : <span className="n-dim">No log lines.</span>}
      </Disclose>
    </div>
  )
}
