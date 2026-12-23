// The guests in house on Step 6 Verify (phase 62g): the in-house comparison behind the check "In
// house matches V5". The extract is chosen in Reservation tracking, In-house reservations; here the
// hotel sees the outcome, the reservations that need attention, accepts them with a reason, or says
// it has no guests in house. Nothing is read from or sent to OPERA Cloud from this card.
import { useState } from 'react'
import { App, errorText } from '../../api'
import type { ui } from '../../wailsjs/go/models'
import { Hint, Pill, type Tone } from '../parts'
import { stateText } from '../tracking/InHouse'
import { inHouseActions } from './verifyModel'

const tones: Record<string, [Tone, string]> = {
  matches: ['ok', 'Matches V5'],
  accepted: ['ok', 'Accepted'],
  noGuests: ['ok', 'No guests'],
  inUse: ['bad', 'In use'],
  noExtract: ['bad', 'No extract'],
  stale: ['bad', 'Read again'],
  differs: ['bad', 'Differences'],
  unknown: ['bad', 'Not known'],
}

function when(s?: string): string {
  const d = new Date(s ?? '')
  return isNaN(d.getTime()) ? '' : d.toLocaleString(undefined, { day: '2-digit', month: 'short', year: 'numeric', hour: '2-digit', minute: '2-digit' })
}

const base = (p: string) => p.split(/[\\/]/).pop() ?? p

export default function InHouseCheck(props: { v: ui.InHouseView; busy: string; onGo: () => void; onChanged: () => void }) {
  const { v } = props
  const can = inHouseActions(v)
  const [accepting, setAccepting] = useState(false)
  const [shown, setShown] = useState(false)
  const [reason, setReason] = useState('')
  const [err, setErr] = useState('')
  const [saving, setSaving] = useState(false)
  const off = !!props.busy || saving
  const [tone, word] = tones[v.situation] ?? ['bad', v.situation]
  const rows = v.rows ?? []

  const save = async (f: () => Promise<void>) => {
    setSaving(true)
    setErr('')
    try {
      await f()
      setAccepting(false)
      setReason('')
      props.onChanged()
    } catch (e) {
      setErr(errorText(e))
    }
    setSaving(false)
  }

  return (
    <section className="n-card n-form" style={{ maxWidth: 'none' }}>
      <h2>
        Guests in house
        <Hint text="The V5 in-house extract is compared with OPERA Cloud's in-house list, read after the last post and the extract: room, dates, room types, rate code, block and share. Nightly amounts are not compared. The tool never changes a guest in house: correct it in OPERA Cloud, or accept it here with a reason." />
      </h2>
      <div className="n-row">
        <Pill tone={tone}>{word}</Pill>
        <span>{v.detail}</span>
      </div>
      <label className="n-row" style={{ flexDirection: 'row', alignItems: 'center' }} title="The hotel has nobody in house at the changeover. The check still fails when the job store has a check-in, the extract lists a guest or OPERA Cloud shows one.">
        <input type="checkbox" checked={v.noGuests} disabled={off} onChange={(e) => save(() => App.SetNoGuestsInHouse(e.target.checked))} />
        <span>No guests in house</span>
      </label>
      <div className="n-row">
        <button type="button" className="n-btn" disabled={off} onClick={props.onGo} title="Reservation tracking: choose the V5 in-house extract and see every guest">
          Go to In-house reservations
        </button>
        {rows.length > 0 && (
          <button type="button" className="n-btn" aria-expanded={shown} onClick={() => setShown(!shown)} title="The reservations that keep this check open">
            {(shown ? 'Hide the ' : 'Show the ') + rows.length + (rows.length === 1 ? ' reservation' : ' reservations')}
          </button>
        )}
        {can.withdraw && (
          <button type="button" className="n-btn" disabled={off} onClick={() => save(() => App.WithdrawInHouse())} title="Take the acceptance back: the differences are open again">
            Withdraw
          </button>
        )}
        {can.accept && !accepting && (
          <button
            type="button"
            className="n-btn"
            disabled={off}
            onClick={() => {
              setShown(true) // nobody accepts guests unseen
              setAccepting(true)
            }}
            title="Accept these differences, with a reason that is kept with the hotel. Any other difference asks again."
          >
            Accept with a reason
          </button>
        )}
      </div>
      <div className="n-dim">
        {[
          v.extract ? 'Extract ' + base(v.extract) : 'No in-house extract chosen',
          v.readAt ? 'OPERA Cloud read ' + when(v.readAt) : 'OPERA Cloud not read',
          v.reason && v.decidedAt ? 'accepted ' + when(v.decidedAt) : '',
        ]
          .filter(Boolean)
          .join(' · ')}
      </div>
      {can.accept && accepting && (
        <>
          <label title="Kept with the hotel and shown in Verify and in the completion mark">
            <span>{'Why are these accepted: ' + v.detail}</span>
            <input value={reason} onChange={(e) => setReason(e.target.value)} disabled={off} />
          </label>
          <div className="n-row">
            <button type="button" className="n-btn primary" disabled={off || !reason.trim()} onClick={() => save(() => App.AcceptInHouse(v.fingerprint ?? '', reason))} title={reason.trim() ? 'Keep the reason with the hotel' : 'Write the reason first'}>
              Accept
            </button>
            <button type="button" className="n-btn" disabled={saving} onClick={() => setAccepting(false)} title="Accept nothing">
              Cancel
            </button>
          </div>
        </>
      )}
      {err && <div className="n-msg err">{err}</div>}
      {shown && rows.length > 0 && (
        <div className="n-tablebox" style={{ width: '100%', maxHeight: 360 }}>
          <table className="n-table">
            <thead>
              <tr>
                <th>State</th>
                <th>V5 confirmation</th>
                <th>OPERA Cloud ID</th>
                <th>Room</th>
                <th>Arrival</th>
                <th>Departure</th>
                <th>Problem</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((r, i) => (
                <tr key={i}>
                  <td>{stateText[r.state as keyof typeof stateText] ?? r.state}</td>
                  <td className="mono">{r.v5Confirmation || r.v5Id || '—'}</td>
                  <td className="mono">{r.ocId || '—'}</td>
                  <td className="mono">{r.room}</td>
                  <td className="mono">{r.arrival}</td>
                  <td className="mono">{r.departure}</td>
                  <td>{r.issue}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  )
}
