// Manual resolved (phase 23d): tells the job store about records the user made by hand in OPERA
// Cloud (reservations, blocks, AR accounts) from a CSV file, with `resolve check` and `resolve
// apply` (23c). Always shown, no switch: the button asks for the day code (the code of the
// card-number switch on Connect) and the right code opens it for one import; after an Apply, or
// when the screen is left, the code is asked again. The check runs by itself (read-only); Apply
// writes the job store after the hotel code is typed and sends nothing to OPERA Cloud.
import { useEffect, useState } from 'react'
import { App, errorText, failure, output, Result } from '../../api'
import { Hint, Pill } from '../parts'
import { appliedText, outcome, resolveKinds, sortedLines, type ResolveKind, type ResolveOut } from './resolveModel'

const baseName = (p: string) => p.split(/[\\/]/).pop() ?? p

export default function ManualResolve(props: { hotelId: string; active: boolean; onApplied: () => void; onRunning?: (busy: boolean) => void }) {
  const [stage, setStage] = useState<'closed' | 'code' | 'open'>('closed')
  const [dayCode, setDayCode] = useState('')
  const [kind, setKind] = useState<ResolveKind>('reservation')
  const [csv, setCsv] = useState('')
  const [extract, setExtract] = useState('')
  const [check, setCheck] = useState<Result>()
  const [hotelCode, setHotelCode] = useState('')
  const [busy, setBusy] = useState('')
  const [err, setErr] = useState('')
  const [done, setDone] = useState('')
  const [showLines, setShowLines] = useState(false)

  useEffect(() => props.onRunning?.(!!busy), [busy])
  // Leaving the screen closes the import: the code is asked again next time.
  useEffect(() => {
    if (!props.active) close()
  }, [props.active])
  useEffect(() => () => props.onRunning?.(false), [])

  function close() {
    setStage('closed')
    setDayCode('')
    setCsv('')
    setCheck(undefined)
    setHotelCode('')
    setErr('')
    setShowLines(false)
  }

  const unlock = async () => {
    setErr('')
    try {
      await App.ResolveUnlock(dayCode)
      setStage('open')
      setDone('')
      setExtract((await App.TrackingFiles())[0] ?? '')
    } catch (e) {
      setErr(errorText(e))
    }
  }

  // The check runs by itself once the kind and the file are chosen (read-only).
  const runCheck = async () => {
    setErr('')
    setCheck(undefined)
    setBusy('Checking the file against the job store and OPERA Cloud (read-only)…')
    try {
      setCheck(await App.ResolveCheck(kind, csv))
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy('')
    }
  }
  useEffect(() => {
    if (stage === 'open' && csv) runCheck()
  }, [stage, kind, csv])

  const pick = async () => {
    try {
      const p = await App.OpenCSV('Choose the CSV of the records made by hand', csv)
      if (p) setCsv(p)
    } catch (e) {
      setErr(errorText(e))
    }
  }

  const res = output<ResolveOut>(check)
  const stopped = failure(check)
  const ready = res?.counts.ready ?? 0
  const codeOK = hotelCode.trim().toUpperCase() === props.hotelId.toUpperCase()

  const apply = async () => {
    setErr('')
    setBusy('Writing the job store…')
    try {
      const r = await App.ResolveApply(kind, csv, dayCode, hotelCode)
      const o = output<ResolveOut>(r)
      if (failure(r) || !o) {
        setErr(failure(r) || 'the apply stopped (see the log)')
        return
      }
      setDone(appliedText(o))
      close() // one import per code: the code is asked again
      props.onApplied()
    } catch (e) {
      setErr(errorText(e))
    } finally {
      setBusy('')
    }
  }

  if (stage === 'closed') {
    return (
      <span className="n-row" style={{ display: 'inline-flex', gap: 8, alignItems: 'center' }}>
        <button
          type="button"
          className="n-btn"
          onClick={() => setStage('code')}
          title="Tell the job store about reservations, blocks or AR accounts made by hand in OPERA Cloud (a CSV file, checked first). Asks for the day code."
        >
          Manual resolved
        </button>
        {done && <span className="n-dim">{done}</span>}
      </span>
    )
  }

  if (stage === 'code') {
    return (
      <span className="n-row" role="group" aria-label="Day code" style={{ display: 'inline-flex', gap: 8, alignItems: 'center' }}>
        <label title="The day code, the same code as the card-number switch on Connect">
          Day code{' '}
          <input
            className="mono"
            type="password"
            inputMode="numeric"
            autoComplete="off"
            value={dayCode}
            onChange={(e) => setDayCode(e.target.value)}
            onKeyDown={(e) => e.key === 'Enter' && unlock()}
            style={{ width: 90 }}
          />
        </label>
        <button type="button" className="n-btn primary" onClick={unlock} disabled={!dayCode.trim()}>
          Open
        </button>
        <button type="button" className="n-btn" onClick={close}>
          Cancel
        </button>
        {err && <span className="n-msg err">{err}</span>}
      </span>
    )
  }

  return (
    <section className="n-card" aria-labelledby="manual-resolved" style={{ width: '100%' }}>
      <h2 id="manual-resolved">
        Manual resolved
        <Hint text="A record made by hand in OPERA Cloud is told to the job store: name each pair (V5 value, OPERA Cloud value) in a CSV file; the tool reads OPERA Cloud to prove it, then Apply writes the job store. Nothing is sent to OPERA Cloud. The CSV templates are in Reservation tracking (reservations, blocks) and in Post migration → AR ledger." />
      </h2>
      <div className="n-row n-form" style={{ maxWidth: 'none', alignItems: 'flex-end' }}>
        <label>
          Kind
          <select value={kind} onChange={(e) => setKind(e.target.value as ResolveKind)} disabled={!!busy}>
            {resolveKinds.map((k) => (
              <option key={k.id} value={k.id}>
                {k.label}
              </option>
            ))}
          </select>
        </label>
        <button type="button" className="n-btn" onClick={pick} disabled={!!busy} title="The CSV file: one record per line, the V5 value and the OPERA Cloud value">
          {csv ? 'Change CSV' : 'Choose CSV'}
        </button>
        {csv && <span className="mono">{baseName(csv)}</span>}
        <span style={{ flex: 1 }} />
        <button type="button" className="n-btn" onClick={close} disabled={!!busy}>
          Close
        </button>
      </div>
      {kind === 'reservation' && (
        <div className="n-dim">
          {extract ? 'V5 confirmation numbers are looked up in the extract of Reservation tracking: ' + baseName(extract) : 'Choose the V5 future reservations extract in Reservation tracking first: it turns the V5 confirmation number into the reservation.'}
        </div>
      )}
      {busy && <div className="n-dim">{busy}</div>}
      {err && <div className="n-msg err">{err}</div>}
      {stopped && <div className="n-msg err">{stopped}</div>}
      {res && !busy && (
        <>
          <div className="n-row" style={{ alignItems: 'center', gap: 8 }}>
            <Pill tone={outcome(res).tone}>{res.counts.refused > 0 ? 'Refused lines' : ready > 0 ? 'Ready' : 'Nothing to apply'}</Pill>
            <span>{outcome(res).text}</span>
            <button type="button" className="n-btn" onClick={runCheck}>
              Check again
            </button>
          </div>
          <button type="button" className="n-disclose" aria-expanded={showLines} onClick={() => setShowLines(!showLines)}>
            <span>Lines ({res.lines.length})</span>
            <span aria-hidden="true">{showLines ? '−' : '+'}</span>
          </button>
          {showLines && (
            <div className="n-tablebox" style={{ maxHeight: 320 }}>
              <table className="n-table">
                <thead>
                  <tr>
                    <th>Line</th>
                    <th>V5</th>
                    <th>OPERA Cloud</th>
                    <th>Cloud ID</th>
                    <th>Status</th>
                    <th>Why</th>
                  </tr>
                </thead>
                <tbody>
                  {sortedLines(res.lines).map((l) => (
                    <tr key={l.line}>
                      <td>{l.line}</td>
                      <td className="mono">
                        {l.v5Value}
                        {l.v5Id && l.v5Id !== l.v5Value ? ' (' + l.v5Id + ')' : ''}
                      </td>
                      <td className="mono">{l.cloudValue}</td>
                      <td className="mono">{l.cloudId}</td>
                      <td>
                        <Pill tone={l.status === 'refused' ? 'bad' : l.status === 'ready' ? 'ok' : 'idle'}>{l.status === 'done' ? 'already done' : l.status}</Pill>
                      </td>
                      <td>{l.problem ?? (l.storeStatus ? 'job store: ' + l.storeStatus : '')}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          {ready > 0 && (
            <div className="n-row n-form" style={{ maxWidth: 'none', alignItems: 'flex-end' }}>
              <label title={'Type ' + props.hotelId + ' to confirm the write to the job store'}>
                Hotel code
                <input className="mono" value={hotelCode} onChange={(e) => setHotelCode(e.target.value)} autoComplete="off" style={{ width: 120 }} />
              </label>
              <button
                type="button"
                className="n-btn primary"
                onClick={apply}
                disabled={!codeOK || !!busy}
                title={codeOK ? 'Writes the ready lines to the job store as resolved by hand; nothing is sent to OPERA Cloud' : 'Type the hotel code first'}
              >
                Apply {ready}
              </button>
            </div>
          )}
        </>
      )}
    </section>
  )
}
