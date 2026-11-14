// Update OPERA Cloud, tab "Remove keywords" (phase 22c): after the migration, the V5 ID stamp
// (Keyword Type on the Migration postings card, setting v5IdKeywordType) is taken off every
// profile of the job store. No file: the job store is the input. Check (read-only) lists the
// profiles still holding their stamp; Remove keyword (always shown, greyed out until a check finds
// profiles and the hotel code is typed) removes them and reads each profile back. Every profile
// and the Dry run are under Details. The post gate and the hotel-code confirm are in Go.
import { useEffect, useMemo, useState } from 'react'
import { App, errorText, failure, output, Result } from '../../api'
import type { config } from '../../wailsjs/go/models'
import { badge, order, Row, RunOut } from '../../utilities'
import { Disclose, Hint, Pill } from '../parts'
import { countRows } from './utilityModel'

const action = 'remove-stamp'
const intro =
  'Removes the V5 ID stamp (the keyword of the Keyword Type set on the Migration postings card, with the V5 profile ID as value) from every profile the job store created or matched. Other keywords are never touched. Check reads each profile in OPERA Cloud and sends nothing; Remove keyword removes the stamps after the hotel code is typed and reads each profile back.'

export default function RemoveKeywordsTab(props: { hotelId: string; active: boolean; onRunning: (on: boolean) => void }) {
  const [rows, setRows] = useState<Row[]>()
  const [last, setLast] = useState<RunOut>()
  const [dry, setDry] = useState<RunOut>()
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState('')
  const [code, setCode] = useState('')
  const [env, setEnv] = useState<config.EnvStatus>()
  const codeOK = code.trim().toUpperCase() === props.hotelId.toUpperCase()
  useEffect(() => props.onRunning(!!busy), [busy])
  useEffect(() => {
    if (props.active) App.EnvStatus().then(setEnv)
  }, [props.active])

  const step = async (label: string, f: () => Promise<Result>, set: (r: Result) => void) => {
    setBusy(label)
    setErr('')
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
    step('Checking', () => App.UpdateCheck(action, ''), (r) => {
      setRows(output<Row[]>(r) ?? [])
      setLast(undefined)
    })
  const dryRun = () => step('Dry run', () => App.UpdateDryRun(action, ''), (r) => setDry(output<RunOut>(r)))
  const post = () => {
    const typed = code
    setCode('')
    step('Removing the stamps', () => App.UpdatePost(action, '', typed, 0), (r) => {
      const o = output<RunOut>(r)
      setLast(o)
      if (o) setRows(o.rows)
    })
  }

  const counts = countRows(rows)
  const toSend = counts.Ready ?? 0
  const canPost = !busy && !!rows && !last && toSend > 0
  const sorted = useMemo(() => [...(rows ?? [])].sort((a, b) => order.indexOf(a.status) - order.indexOf(b.status) || a.line - b.line), [rows])
  const s = last?.summary
  const outcome = s
    ? 'Removed from ' + s.changed + ' profiles' + (s.done ? ', ' + s.done + ' had none' : '') + (s.failed ? ', ' + s.failed + ' failed' : '')
    : rows
      ? toSend + ' profiles hold their stamp' + (counts.Done ? ', ' + counts.Done + ' have none' : '') + (counts.Error ? ', ' + counts.Error + ' could not be read' : '')
      : ''

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
      <p className="n-dim" style={{ margin: 0 }}>
        Takes the V5 profile ID keyword off the migrated profiles.
        <Hint text={intro} />
      </p>

      <section className="n-card n-form" style={{ maxWidth: 'none' }} aria-live="polite">
        {busy && (
          <div className="n-row">
            <Pill tone="idle">{busy}…</Pill>
            <span className="n-dim">{busy.startsWith('Removing') ? 'Each profile is read back from OPERA Cloud' : 'Read-only: nothing is sent'}</span>
            <button type="button" className="n-btn" onClick={() => App.Cancel()} title="Stops after the requests being sent; nothing is sent twice">
              Stop
            </button>
          </div>
        )}
        {!busy && err && (
          <div className="n-row">
            <Pill tone="bad">Stopped</Pill>
            <span>{err}</span>
          </div>
        )}
        {!busy && rows && (
          <div className="n-row">
            <Pill tone={(s?.failed ?? 0) > 0 || (!s && (counts.Error ?? 0) > 0) ? 'bad' : 'ok'}>{s ? 'Posted' : toSend > 0 ? 'Ready' : 'Done'}</Pill>
            <span>{outcome}</span>
          </div>
        )}
        {!busy && (
          <div className="n-row">
            <button type="button" className={'n-btn' + (rows && !(toSend > 0 && !s) ? '' : ' primary')} onClick={check} title="Reads the keywords of every profile in the job store. Sends nothing.">
              {rows ? 'Check again' : 'Check'}
            </button>
          </div>
        )}
        {/* Always shown; greyed out until a check finds profiles to update and the hotel code is typed. */}
        <div className="n-row">
          <button
            type="button"
            className="n-btn primary"
            onClick={post}
            disabled={!canPost || !codeOK}
            title={!rows ? 'Check first' : !canPost ? 'Nothing to remove: check again after the next migration run' : codeOK ? 'One request per profile; each profile is read back. Other keywords are never sent.' : 'Type the hotel code first'}
          >
            Remove keyword
          </button>
          <span className={canPost ? '' : 'n-dim'}>{!rows ? 'Check first' : s ? 'Nothing left to send' : toSend + (toSend === 1 ? ' profile' : ' profiles')}</span>
          <span title={'Type the OPERA Cloud Hotel ID of this hotel to confirm the post' + (env ? ' to ' + env.host : '')}>Hotel code ({props.hotelId})</span>
          <input className="mono" style={{ width: 120 }} value={code} onChange={(e) => setCode(e.target.value)} title={'Type ' + props.hotelId + ' to confirm the post'} disabled={!canPost} aria-label="Hotel code" />
          {env && (env.uat ? <Pill tone="ok">UAT</Pill> : <Pill tone="bad">not UAT</Pill>)}
        </div>
      </section>

      <Disclose label="Details (every profile, Dry run)" title="Every profile with its status and the dry run">
        <div className="n-row">
          <button type="button" className="n-btn" onClick={dryRun} disabled={!!busy} title="Writes the planned requests to a run folder. Sends nothing.">
            Dry run
          </button>
          {dry && (
            <span className="n-dim">
              {dry.summary.changed} planned in <span className="mono">{dry.out}</span>
            </span>
          )}
        </div>
        {sorted.length > 0 && (
          <table>
            <thead>
              <tr>
                <th>V5 profile</th>
                <th>OPERA Cloud profile</th>
                <th>Stamp</th>
                <th>Status</th>
                <th>Problem</th>
              </tr>
            </thead>
            <tbody>
              {sorted.map((r) => (
                <tr key={r.line}>
                  <td className="mono">{r.key}</td>
                  <td className="mono">{r.profile}</td>
                  <td className="mono">{r.target}</td>
                  <td>
                    <span className={'badge ' + badge[r.status]}>{r.status}</span>
                  </td>
                  <td>{r.problem}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </Disclose>
    </div>
  )
}
