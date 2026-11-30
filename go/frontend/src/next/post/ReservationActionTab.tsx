// Reservation utilities (phases 41a, 52; Go actions reservation-checkin, reservation-cancel and
// reservation-share): one tab
// per action, built like Create AR accounts. Save the template, choose the CSV list of V5
// confirmation numbers: the check runs by itself (read-only). Post sends the number of lines typed
// (1 by default) after the hotel code is typed and reads each reservation back. The post gate and
// the hotel-code confirm are in Go.
import { useEffect, useMemo, useRef, useState } from 'react'
import { App, errorText, failure, output, Result } from '../../api'
import type { config, ui } from '../../wailsjs/go/models'
import { badge, order, Row, RunOut } from '../../utilities'
import { Disclose, Hint, Pill, type Tone } from '../parts'
import { countRows } from './utilityModel'

// Text is what differs between the two tabs.
export type ResActionText = {
  action: string // the Go action
  short: string // the line under the tab
  intro: string // its hint
  verb: string // the post button
  busy: string // the pill while posting
  noun: [string, string] // one / many
  done: string // Done status text
  changed: string // Changed status text
  ready: string // Ready status text
}

export default function ReservationActionTab(props: { text: ResActionText; hotelId: string; active: boolean; running: string; onRunning: (on: boolean) => void }) {
  const t = props.text
  const action = t.action
  const fileKey = 'update:' + action
  const statusText: Record<Row['status'], string> = {
    Ready: t.ready,
    Changed: t.changed,
    Done: t.done,
    Waiting: 'not in OPERA Cloud yet',
    Differs: 'OPERA Cloud holds another value',
    Error: 'with an error',
    Failed: 'failed',
    Ignore: 'not sent',
  }
  const nouns = (k: number) => k + ' ' + (k === 1 ? t.noun[0] : t.noun[1])
  const [def, setDef] = useState<ui.UpdateAction>()
  const [file, setFile] = useState('')
  const [loaded, setLoaded] = useState(false)
  const [rows, setRows] = useState<Row[]>()
  const [last, setLast] = useState<RunOut>()
  const [dry, setDry] = useState<RunOut>()
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState('')
  const [code, setCode] = useState('')
  const [count, setCount] = useState('1')
  const [show, setShow] = useState<'all' | Row['status']>('all')
  const [msg, setMsg] = useState('')
  const [env, setEnv] = useState<config.EnvStatus>()
  const codeOK = code.trim().toUpperCase() === props.hotelId.toUpperCase()
  useEffect(() => props.onRunning(!!busy), [busy])

  useEffect(() => {
    App.UpdateActions().then((a) => setDef((a ?? []).find((x) => x.name === action)))
    // The CSV file is remembered between starts.
    App.UtilityFile(fileKey).then((f) => {
      setFile(f ?? '')
      setLoaded(true)
    })
  }, [])
  useEffect(() => {
    if (props.active) App.EnvStatus().then(setEnv)
  }, [props.active])
  useEffect(() => {
    if (!loaded) return
    const t = setTimeout(() => App.SetUtilityFile(fileKey, file).catch(() => undefined), 500)
    return () => clearTimeout(t)
  }, [file, loaded])

  const step = async (label: string, f: () => Promise<Result>, set: (r: Result) => void) => {
    setBusy(label)
    setErr('')
    setMsg('')
    try {
      const r = await f()
      const stop = failure(r)
      if (stop) setErr(stop)
      else set(r)
    } catch (e) {
      setErr(errorText(e))
    }
    setBusy('')
  }
  const check = () =>
    step('Checking', () => App.UpdateCheck(action, file), (r) => {
      const checked = output<Row[]>(r) ?? []
      setRows(checked)
      setLast(undefined)
      // Lines to send starts at every ready line (a start of 1 left a long list mostly unsent); the
      // button still says "X of Y" and the user can lower it to try one line first.
      setCount(String(countRows(checked).Ready || 1))
    })
  const dryRun = () => step('Dry run', () => App.UpdateDryRun(action, file), (r) => setDry(output<RunOut>(r)))
  const n = Math.max(0, Math.floor(Number(count) || 0))
  const post = () => {
    const typed = code
    setCode('') // every post is confirmed again
    if (!codeOK || n < 1) return
    step(t.busy, () => App.UpdatePost(action, file, typed, n), (r) => {
      const o = output<RunOut>(r)
      setLast(o)
      if (o) setRows(o.rows)
    })
  }

  // The check runs by itself once per file: when the tab opens with a file and half a second after
  // one is chosen or changed; never while a task runs. Another file clears the old results.
  const checkedFor = useRef('')
  useEffect(() => {
    if (!props.active || !loaded || busy || props.running || !/\.csv$/i.test(file.trim()) || checkedFor.current === file) return
    const t = setTimeout(() => {
      checkedFor.current = file
      check()
    }, 500)
    return () => clearTimeout(t)
  }, [props.active, loaded, file, busy, props.running])
  const shownFor = useRef<string>()
  useEffect(() => {
    if (!loaded) return
    if (shownFor.current !== undefined && shownFor.current !== file) {
      setRows(undefined)
      setLast(undefined)
      setDry(undefined)
      setErr('')
    }
    shownFor.current = file
  }, [file, loaded])

  const browse = async () => {
    try {
      const p = await App.OpenCSV('V5 confirmation numbers (CSV)', file)
      if (p) setFile(p)
    } catch (e) {
      setErr(errorText(e))
    }
  }
  const saveTemplate = async () => {
    setMsg('')
    try {
      const path = await App.SaveCSV('Save the ' + t.verb.toLowerCase() + ' template', action + '.csv', file)
      if (!path) return
      const at = await App.UpdateTemplate(action, path)
      setMsg('Template saved to ' + at + ': one line per reservation, then choose it as the CSV file.')
    } catch (e) {
      setMsg(errorText(e))
    }
  }
  const notSent = (rows ?? []).filter((r) => r.status !== 'Changed' && r.status !== 'Done')
  const saveNotSent = async () => {
    setMsg('')
    try {
      const path = await App.SaveCSV('Save the lines not sent', action + '-not-sent.csv', file)
      if (!path) return
      const lines = notSent.map((r) => ({ line: r.line, reason: r.problem || statusText[r.status] }))
      const at = await App.UpdateSaveNotSent(action, file, path, lines)
      setMsg(notSent.length + (notSent.length === 1 ? ' line' : ' lines') + ' saved to ' + at + ' with the reason.')
    } catch (e) {
      setMsg(errorText(e))
    }
  }

  const counts = useMemo(() => countRows(rows), [rows])
  const toSend = counts.Ready ?? 0
  const s = last?.summary
  const canPost = !busy && !!rows && !last && toSend > 0
  const sorted = useMemo(() => [...(rows ?? [])].sort((a, b) => order.indexOf(a.status) - order.indexOf(b.status) || a.line - b.line), [rows])
  const shown = show === 'all' ? sorted : sorted.filter((r) => r.status === show)
  const present = order.filter((st) => (counts[st] ?? 0) > 0)
  const outcome = present.map((st) => counts[st] + ' ' + statusText[st]).join(', ')
  const tone: Tone = (counts.Error ?? 0) + (counts.Failed ?? 0) > 0 ? 'bad' : toSend > 0 ? 'ok' : 'idle'
  const sit = !file.trim() ? 'choose' : busy ? 'busy' : err ? 'failed' : !rows ? 'unchecked' : 'checked'

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
      <p className="n-dim" style={{ margin: 0 }}>
        {t.short}
        <Hint text={t.intro} />
      </p>

      {def && (
        <section className="n-card" style={{ maxWidth: 'none' }} aria-label="CSV template">
          <h2>
            CSV template
            <Hint text="The columns the CSV file must have, by header name (order free). One line per reservation (V5 confirmation number)." />
          </h2>
          <div className="n-tablebox">
            <table className="n-table">
              <thead>
                <tr>
                  <th>Column</th>
                  <th>Required</th>
                  <th>What it holds</th>
                  <th>Example</th>
                </tr>
              </thead>
              <tbody>
                {(def.template ?? []).map((c) => (
                  <tr key={c.name}>
                    <td className="mono" title={c.aliases?.length ? 'Also read as ' + c.aliases.join(', ') : undefined}>
                      {c.name}
                    </td>
                    <td>{c.required ? 'Yes' : 'No'}</td>
                    <td>{c.help}</td>
                    <td className="mono">{c.example}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <div className="n-row">
            <button type="button" className="n-btn" onClick={saveTemplate} disabled={!!busy} title="Saves the header and one example line as a CSV file">
              Save template
            </button>
          </div>
        </section>
      )}

      <section className="n-card n-form" style={{ maxWidth: 'none' }} aria-live="polite">
        <label>
          CSV file
          <span className="n-row" style={{ flexWrap: 'nowrap' }}>
            <input className="mono" style={{ flex: 1, minWidth: 0 }} value={file} onChange={(e) => setFile(e.target.value)} disabled={!!busy} title="The list of V5 confirmation numbers (.csv)" />
            <button type="button" className="n-btn" onClick={browse} disabled={!!busy} title="Pick the CSV file; the check runs by itself">
              Browse…
            </button>
          </span>
        </label>

        {sit === 'choose' && <div className="n-dim">Save the template, fill it with the V5 confirmation numbers, then choose it here. The check runs by itself (read-only).</div>}

        {sit === 'busy' && (
          <div className="n-row">
            <Pill tone="idle">{busy}…</Pill>
            <span className="n-dim">{busy === t.busy ? 'Each reservation is read back from OPERA Cloud' : 'Read-only: nothing is sent'}</span>
            <button type="button" className="n-btn" onClick={() => App.Cancel()} title="Stops after the requests being sent; nothing is sent twice">
              Stop
            </button>
          </div>
        )}

        {sit === 'failed' && (
          <div className="n-row">
            <Pill tone="bad">Stopped</Pill>
            <span>{err}</span>
          </div>
        )}

        {sit === 'unchecked' && (
          <div className="n-row">
            <Pill tone="idle">Not checked</Pill>
          </div>
        )}

        {sit === 'checked' && (
          <div className="n-row">
            <Pill tone={(s?.failed ?? 0) > 0 ? 'bad' : tone}>{s ? 'Posted' : toSend > 0 ? 'Ready' : 'Nothing to send'}</Pill>
            <span>{outcome || 'The file has no lines'}</span>
          </div>
        )}

        {!busy && file.trim() && (
          <div className="n-row">
            <button type="button" className={'n-btn' + (sit === 'failed' || sit === 'unchecked' ? ' primary' : '')} onClick={check} title="Reads the file, the job store and OPERA Cloud and lists what each line would do. Sends nothing.">
              Check again
            </button>
          </div>
        )}

        {/* Always shown; greyed out until a check finds lines to send and the hotel code is typed. */}
        <div className="n-row">
          <label title="How many of the reservations ready this post sends, in file order">
            <span>Lines to send</span>
            <input className="mono" style={{ width: 70 }} type="number" min={1} value={count} onChange={(e) => setCount(e.target.value)} disabled={!canPost} />
          </label>
          <label title={'Type the OPERA Cloud Hotel ID of this hotel to confirm the post' + (env ? ' to ' + env.host : '')}>
            <span>Hotel code ({props.hotelId})</span>
            <input className="mono" style={{ width: 120 }} value={code} onChange={(e) => setCode(e.target.value)} disabled={!canPost} />
          </label>
          {env && (env.uat ? <Pill tone="ok">UAT</Pill> : <Pill tone="bad">not UAT</Pill>)}
          <button
            type="button"
            className="n-btn primary"
            onClick={post}
            disabled={!canPost || !codeOK || n < 1}
            title={!rows ? 'Check first' : !canPost ? 'Nothing to send' : n < 1 ? 'Type how many lines to send' : codeOK ? t.verb + ': ' + Math.min(n, toSend) + ' of ' + toSend + '; each is read back' : 'Type the hotel code first'}
          >
            {t.verb}
          </button>
          <span className={canPost ? '' : 'n-dim'}>{!rows ? 'Check first' : s ? 'Check again to send more' : nouns(toSend) + ' ready'}</span>
        </div>
        {msg && <div className="n-dim">{msg}</div>}
      </section>

      {rows && rows.length > 0 && (
        <section className="n-card" style={{ maxWidth: 'none' }} aria-label="Reservations">
          <div className="n-row">
            <label>
              <span>Show</span>
              <select value={show} onChange={(e) => setShow(e.target.value as typeof show)}>
                <option value="all">All lines ({rows.length})</option>
                {present.map((st) => (
                  <option key={st} value={st}>
                    {st} ({counts[st]})
                  </option>
                ))}
              </select>
            </label>
            <button type="button" className="n-btn" onClick={saveNotSent} disabled={!!busy || notSent.length === 0} title="Saves the lines not sent (the template's columns plus the reason), to fix and check again">
              Save lines not sent ({notSent.length})
            </button>
          </div>
          <div className="n-tablebox" style={{ maxHeight: 420 }}>
            <table className="n-table">
              <thead>
                <tr>
                  <th>Line</th>
                  <th>V5 confirmation</th>
                  <th>OPERA Cloud reservation</th>
                  <th>Room</th>
                  <th>What it does</th>
                  <th>Status</th>
                  <th>Why</th>
                </tr>
              </thead>
              <tbody>
                {shown.map((r) => (
                  <tr key={r.line}>
                    <td>{r.line}</td>
                    <td className="mono">{r.key}</td>
                    <td className="mono">{r.reservation}</td>
                    <td className="mono">{r.room}</td>
                    <td>{r.target}</td>
                    <td>
                      <span className={'badge ' + badge[r.status]}>{r.status}</span>
                    </td>
                    <td>{r.problem}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </section>
      )}

      <Disclose label="Details (Dry run)" title="The planned requests, written to a run folder">
        <div className="n-row">
          <button type="button" className="n-btn" onClick={dryRun} disabled={!!busy || !rows || !file.trim()} title="Writes the planned requests of every reservation ready to a run folder. Sends nothing.">
            Dry run
          </button>
          {dry && (
            <span className="n-dim">
              {dry.summary.changed} planned in <span className="mono">{dry.out}</span>
            </span>
          )}
        </div>
      </Disclose>
    </div>
  )
}
