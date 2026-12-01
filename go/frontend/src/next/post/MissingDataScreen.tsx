// Update missing data (phase 24b): one screen for every field the migration left empty (Go
// internal/update, the actions with a group). Choose the field, save its CSV template, choose the
// filled CSV: the check runs by itself (read-only) and says what each line would do. Post sends
// the number of lines typed (1 by default) after the hotel code is typed, and reads each record
// back; a failed line stops the run. The lines not sent can be saved as the same template plus
// the reason, to fix and check again. The post gate and the hotel-code confirm are in Go.
import { useEffect, useMemo, useRef, useState } from 'react'
import { App, errorText, failure, output, Result } from '../../api'
import type { config, ui } from '../../wailsjs/go/models'
import { badge, order, Row, RunOut } from '../../utilities'
import { Disclose, Hint, Pill, type Tone } from '../parts'
import { countRows } from './utilityModel'

export const missingKind = 'missing-data'
export const missingTitle = 'Update missing data'
export const missingShort = 'Fills data fields the migration left empty (profile notes, and more fields to come) from a CSV file per field, during the migration.'

const groups = ['Profile', 'Reservation', 'Block', 'AR']
const fileKey = (field: string) => 'missing:' + field

// What each status means on this screen, for the outcome line and the filter.
const statusText: Record<Row['status'], string> = {
  Ready: 'to send',
  Changed: 'sent (accepted by OHIP)',
  Done: 'sent before or already in OPERA Cloud',
  Waiting: 'not migrated yet',
  Differs: 'OPERA Cloud holds another value',
  Error: 'with an error',
  Failed: 'failed',
  Ignore: 'not sent (repeated or over the limit)',
}

const cloudID = (r: Row) => r.profile || r.reservation || r.block || r.account || ''

export default function MissingDataScreen(props: { hotelId: string; active: boolean; running: string; onBack: () => void; onRunning: (title: string, on: boolean) => void }) {
  const [fields, setFields] = useState<ui.UpdateAction[]>([])
  const [field, setField] = useState('')
  const [file, setFile] = useState('')
  const [loadedFor, setLoadedFor] = useState('')
  const [rows, setRows] = useState<Row[]>()
  const [last, setLast] = useState<RunOut>()
  const [dry, setDry] = useState<RunOut>()
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState('')
  const [code, setCode] = useState('')
  const [count, setCount] = useState('') // empty = every line ready
  const [show, setShow] = useState<'all' | Row['status']>('all')
  const [msg, setMsg] = useState('')
  const [env, setEnv] = useState<config.EnvStatus>()
  const codeOK = code.trim().toUpperCase() === props.hotelId.toUpperCase()
  const def = fields.find((f) => f.name === field)
  useEffect(() => props.onRunning(missingTitle + (def ? ': ' + def.title : ''), !!busy), [busy])

  useEffect(() => {
    App.UpdateActions().then((a) => {
      const fs = (a ?? []).filter((x) => !!x.group)
      setFields(fs)
      setField((f) => f || fs[0]?.name || '')
    })
  }, [])
  useEffect(() => {
    if (props.active) App.EnvStatus().then(setEnv)
  }, [props.active])

  // Each field keeps its own CSV file (remembered between starts); another field clears the result.
  useEffect(() => {
    if (!field) return
    setRows(undefined)
    setLast(undefined)
    setDry(undefined)
    setErr('')
    setMsg('')
    setShow('all')
    setLoadedFor('')
    App.UtilityFile(fileKey(field)).then((f) => {
      setFile(f ?? '')
      setLoadedFor(field)
    })
  }, [field])
  useEffect(() => {
    if (loadedFor !== field) return
    const t = setTimeout(() => App.SetUtilityFile(fileKey(field), file).catch(() => undefined), 500)
    return () => clearTimeout(t)
  }, [file, loadedFor, field])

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
    step('Checking', () => App.UpdateCheck(field, file), (r) => {
      setRows(output<Row[]>(r) ?? [])
      setLast(undefined)
    })
  const dryRun = () => step('Dry run', () => App.UpdateDryRun(field, file), (r) => setDry(output<RunOut>(r)))
  const all = count.trim() === ''
  const n = all ? 0 : Math.max(0, Math.floor(Number(count) || 0))
  const post = () => {
    const typed = code
    setCode('') // every post is confirmed again
    if (!codeOK || (!all && n < 1)) return
    step('Posting', () => App.UpdatePost(field, file, typed, n), (r) => {
      const o = output<RunOut>(r)
      setLast(o)
      if (o) setRows(o.rows)
    })
  }

  // The check runs by itself once per field and file: when the screen opens with a file and half
  // a second after one is chosen or changed; never while a task runs.
  const checkedFor = useRef('')
  useEffect(() => {
    const key = field + '|' + file
    if (!props.active || loadedFor !== field || busy || props.running || !/\.csv$/i.test(file.trim()) || checkedFor.current === key) return
    const t = setTimeout(() => {
      checkedFor.current = key
      check()
    }, 500)
    return () => clearTimeout(t)
  }, [props.active, loadedFor, field, file, busy, props.running])
  // Another file: the results of the old one go.
  const shownFor = useRef('')
  useEffect(() => {
    if (loadedFor !== field) return
    if (shownFor.current && shownFor.current !== field + '|' + file && shownFor.current.startsWith(field + '|')) {
      setRows(undefined)
      setLast(undefined)
      setDry(undefined)
      setErr('')
    }
    shownFor.current = field + '|' + file
  }, [file, loadedFor, field])

  const browse = async () => {
    try {
      const p = await App.OpenCSV((def?.title ?? 'Field') + ' (CSV)', file)
      if (p) setFile(p)
    } catch (e) {
      setErr(errorText(e))
    }
  }
  const saveTemplate = async () => {
    setMsg('')
    try {
      const path = await App.SaveCSV('Save the ' + (def?.title ?? '') + ' template', field + '.csv', file)
      if (!path) return
      const at = await App.UpdateTemplate(field, path)
      setMsg('Template saved to ' + at + ': one line per item, then choose it as the CSV file.')
    } catch (e) {
      setMsg(errorText(e))
    }
  }
  const notSent = (rows ?? []).filter((r) => r.status !== 'Changed' && r.status !== 'Done')
  const saveNotSent = async () => {
    setMsg('')
    try {
      const path = await App.SaveCSV('Save the lines not sent', field + '-not-sent.csv', file)
      if (!path) return
      const lines = notSent.map((r) => ({ line: r.line, reason: r.problem || statusText[r.status] }))
      const at = await App.UpdateSaveNotSent(field, file, path, lines)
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
  const differs = (counts.Differs ?? 0) > 0
  const present = order.filter((st) => (counts[st] ?? 0) > 0)
  const outcome = present.map((st) => counts[st] + ' ' + statusText[st]).join(', ')
  const tone: Tone = (counts.Error ?? 0) + (counts.Failed ?? 0) + (counts.Differs ?? 0) > 0 ? 'bad' : toSend > 0 ? 'ok' : 'idle'
  const sit = !file.trim() ? 'choose' : busy ? 'busy' : err ? 'failed' : !rows ? 'unchecked' : s ? 'posted' : toSend > 0 ? 'ready' : 'nothing'

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
      <div className="n-row">
        <button type="button" className="n-btn" onClick={props.onBack} disabled={!!busy} title={busy ? 'Wait for the task to finish, or stop it' : 'Back to the utilities'}>
          ← All utilities
        </button>
      </div>
      <h1>
        {missingTitle}
        <Hint text={missingShort + ' The CSV holds the V5 ID; the OPERA Cloud record is the one the migration posted it to (job store). Codes are V5 codes, mapped as in the migration. A line this tool sent before is never sent again. A field sent with PUT (notes, comments, alerts, UDFs, external references, addresses, phones, AR type) is not read from OPERA Cloud: its value replaces what is there, and an item added there by hand may be added twice. A field sent with POST (fixed charges, links, preferences, relationships, negotiated rates, AR notes) is read once just before sending: what is already there is not sent, and another version of it is never added beside it. The answer of OHIP is the result of each line; a failed line does not stop the post. AR fields name the account by its AR number.'} />
      </h1>

      <section className="n-card n-form" style={{ maxWidth: 'none' }}>
        <label>
          Field
          <select value={field} onChange={(e) => setField(e.target.value)} disabled={!!busy} title="The data field to fill">
            {groups.map((g) => {
              const fs = fields.filter((f) => f.group === g)
              return fs.length === 0 ? null : (
                <optgroup key={g} label={g}>
                  {fs.map((f) => (
                    <option key={f.name} value={f.name}>
                      {f.title}
                    </option>
                  ))}
                </optgroup>
              )
            })}
          </select>
        </label>
      </section>

      {def && (
        <section className="n-card" style={{ maxWidth: 'none' }} aria-label="CSV template">
          <h2>
            CSV template
            <Hint text="The columns the CSV file must have, by header name (order free). The first column is the V5 ID." />
          </h2>
          <div className="n-tablebox">
            <table className="n-table">
              <thead>
                <tr>
                  <th>Column</th>
                  <th>Required</th>
                  <th>What it holds</th>
                  <th>Example</th>
                  <th>Mapping file</th>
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
                    <td className="mono">{c.mapping}</td>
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
            <input className="mono" style={{ flex: 1, minWidth: 0 }} value={file} onChange={(e) => setFile(e.target.value)} disabled={!!busy || !def} title="The filled template of this field (.csv)" />
            <button type="button" className="n-btn" onClick={browse} disabled={!!busy || !def} title="Pick the CSV file; the check runs by itself">
              Browse…
            </button>
          </span>
        </label>

        {sit === 'choose' && <div className="n-dim">Save the template, fill it, then choose it here. The check runs by itself (read-only).</div>}

        {sit === 'busy' && (
          <div className="n-row">
            <Pill tone="idle">{busy}…</Pill>
            <span className="n-dim">{busy === 'Posting' ? "Each line is sent once; OHIP's answer is its result" : 'Read-only: nothing is sent'}</span>
            <button type="button" className="n-btn" onClick={() => App.Cancel()} title="Stops after the request being sent; nothing is sent twice">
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

        {rows && !busy && !err && (
          <div className="n-row">
            <Pill tone={(s?.failed ?? 0) > 0 ? 'bad' : tone}>{s ? 'Posted' : toSend > 0 ? 'Ready' : 'Nothing to send'}</Pill>
            <span>{outcome || 'The file has no lines'}</span>
          </div>
        )}

        {!busy && file.trim() && (
          <div className="n-row">
            <button type="button" className={'n-btn' + (sit === 'failed' || sit === 'unchecked' ? ' primary' : '')} onClick={check} disabled={!def} title="Reads the file and OPERA Cloud and lists what each line would do. Sends nothing.">
              Check again
            </button>
          </div>
        )}

        {/* Always shown; greyed out until a check finds lines to send and the hotel code is typed. */}
        <div className="n-row">
          <label title="How many of the lines ready to send this post sends, in file order; empty = all">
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
            disabled={!canPost || !codeOK || (!all && n < 1)}
            title={!rows ? 'Check first' : !canPost ? 'Nothing to send' : !all && n < 1 ? 'Type how many lines to send, or leave it empty for all' : codeOK ? 'Sends ' + (all ? toSend : Math.min(n, toSend)) + ' of ' + toSend + " lines; OHIP's answer is each line's result and a failed line does not stop the post" : 'Type the hotel code first'}
          >
            Post
          </button>
          <span className={canPost ? '' : 'n-dim'}>{!rows ? 'Check first' : s ? 'Check again to send more' : toSend + (toSend === 1 ? ' line' : ' lines') + ' ready'}</span>
        </div>
        {msg && <div className="n-dim">{msg}</div>}
      </section>

      {rows && rows.length > 0 && (
        <section className="n-card" style={{ maxWidth: 'none' }} aria-label="Lines">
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
                  <th>V5 ID</th>
                  <th>OPERA Cloud ID</th>
                  <th>Item</th>
                  <th>Status</th>
                  {differs && <th>CSV value</th>}
                  {differs && <th>OPERA Cloud value</th>}
                  <th>Why</th>
                </tr>
              </thead>
              <tbody>
                {shown.map((r) => (
                  <tr key={r.line}>
                    <td>{r.line}</td>
                    <td className="mono">{r.key}</td>
                    <td className="mono">{cloudID(r)}</td>
                    <td>{r.target}</td>
                    <td>
                      <span className={'badge ' + badge[r.status]}>{r.status}</span>
                    </td>
                    {differs && <td className="mono">{r.status === 'Differs' ? r.code : ''}</td>}
                    {differs && <td className="mono">{r.cloud}</td>}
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
          <button type="button" className="n-btn" onClick={dryRun} disabled={!!busy || !rows || !file.trim()} title="Writes the planned requests of every line ready to send to a run folder. Sends nothing.">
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
