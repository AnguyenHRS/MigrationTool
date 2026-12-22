// The ledgers on Step 6 Verify (phase 62c): the guest, deposit and AR ledger behind the check
// "Ledgers match V5". Each one is compared with its V5 report on its own screen (Post migration);
// here the hotel sees the outcome of the newest comparison, marks a ledger it does not have as not
// used, or accepts the differences with a reason. The lines that differ are listed before they can
// be accepted. Nothing is read from or sent to OPERA Cloud.
import { useState } from 'react'
import { App, errorText } from '../../api'
import type { ui } from '../../wailsjs/go/models'
import { cmpBadge, money } from '../../utilities'
import { Hint, Pill, type Tone } from '../parts'
import { ledgerActions, ledgerDecision } from './verifyModel'

const tones: Record<string, [Tone, string]> = {
  matches: ['ok', 'Matches V5'],
  accepted: ['ok', 'Accepted'],
  notUsed: ['idle', 'Not used'],
  inUse: ['bad', 'In use'],
  notCompared: ['bad', 'Not compared'],
  outdated: ['bad', 'Compare again'],
  differs: ['bad', 'Differences'],
  unknown: ['bad', 'Not known'],
}

function when(s?: string): string {
  const d = new Date(s ?? '')
  return isNaN(d.getTime()) ? '' : d.toLocaleString(undefined, { day: '2-digit', month: 'short', year: 'numeric', hour: '2-digit', minute: '2-digit' })
}

export default function Ledgers(props: { ledgers: ui.LedgerView[]; busy: string; onGo: (kind: string) => void; onChanged: () => void }) {
  return (
    <section className="n-card n-form" style={{ maxWidth: 'none' }}>
      <h2>
        Ledgers
        <Hint text="Each ledger is compared with its V5 report on its own screen (Post migration), after its last posting. The tool never posts a missing difference: correct it in OPERA Cloud, or accept it here with a reason." />
      </h2>
      {props.ledgers.map((l) => (
        <Ledger key={l.kind} l={l} busy={props.busy} onGo={() => props.onGo(l.kind)} onChanged={props.onChanged} />
      ))}
    </section>
  )
}

function Ledger(props: { l: ui.LedgerView; busy: string; onGo: () => void; onChanged: () => void }) {
  const { l } = props
  const can = ledgerActions(l)
  const [accepting, setAccepting] = useState(false)
  const [shown, setShown] = useState(false)
  const [reason, setReason] = useState('')
  const [err, setErr] = useState('')
  const [saving, setSaving] = useState(false)
  const off = !!props.busy || saving
  const [tone, word] = tones[l.situation] ?? ['bad', l.situation]
  const rows = l.rows ?? []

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
    <div style={{ display: 'flex', flexDirection: 'column', gap: 8, width: '100%' }}>
      <div className="n-row">
        <Pill tone={tone}>{word}</Pill>
        <strong>{l.label}</strong>
        <span>{l.detail}</span>
      </div>
      <div className="n-row">
        <button type="button" className="n-btn" disabled={off} onClick={props.onGo} title="Post migration: the CSV file, the postings and the check against the V5 report of this ledger">
          Go to the ledger
        </button>
        {rows.length > 0 && (
          <button type="button" className="n-btn" aria-expanded={shown} onClick={() => setShown(!shown)} title="The lines of the newest comparison that do not match, with the ones left out on purpose">
            {(shown ? 'Hide the ' : 'Show the ') + rows.length + (rows.length === 1 ? ' line' : ' lines')}
          </button>
        )}
        {can.notUsed && (
          <button type="button" className="n-btn" disabled={off} onClick={() => save(() => App.SetLedgerNotUsed(l.kind, true))} title="The hotel does not have this ledger in V5. The check still fails when lines were posted or V5 has amounts.">
            Not used
          </button>
        )}
        {can.takeOff && (
          <button type="button" className="n-btn" disabled={off} onClick={() => save(() => App.SetLedgerNotUsed(l.kind, false))} title="The hotel uses this ledger: it is checked again">
            Take off “not used”
          </button>
        )}
        {can.withdraw && (
          <button type="button" className="n-btn" disabled={off} onClick={() => save(() => App.WithdrawLedger(l.kind))} title="Take the acceptance back: the differences are open again">
            Withdraw
          </button>
        )}
        {can.accept && !accepting && (
          <button
            type="button"
            className="n-btn"
            disabled={off}
            onClick={() => {
              setShown(true) // nobody accepts lines unseen
              setAccepting(true)
            }}
            title="Accept these differences, with a reason that is kept with the hotel. Any other difference asks again."
          >
            Accept with a reason
          </button>
        )}
      </div>
      {(l.decidedAt || l.readAt) && (
        <div className="n-dim">
          {[ledgerDecision(l, when(l.decidedAt)), l.readAt && 'compared ' + when(l.readAt) + ' (run ' + l.run + ')'].filter(Boolean).join(' · ')}
        </div>
      )}
      {can.accept && accepting && (
        <>
          <label title="Kept with the hotel and shown in Verify and in the completion mark">
            <span>
              {'Why are these accepted: ' + l.detail + '?'}
            </span>
            <input value={reason} onChange={(e) => setReason(e.target.value)} disabled={off} />
          </label>
          <div className="n-row">
            <button type="button" className="n-btn primary" disabled={off || !reason.trim()} onClick={() => save(() => App.AcceptLedger(l.kind, l.run ?? '', reason))} title={reason.trim() ? 'Keep the reason with the hotel' : 'Write the reason first'}>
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
        <div className="tablewrap n-old" style={{ width: '100%', maxHeight: 360, overflow: 'auto' }}>
          <table>
            <thead>
              <tr>
                <th>Status</th>
                {l.kind === 'ar-ledger' && <th>Account</th>}
                <th>{l.kind === 'ar-ledger' ? 'Invoice' : 'Confirmation'}</th>
                <th className="num">Report</th>
                <th className="num">CSV</th>
                <th className="num">OPERA Cloud</th>
                <th>Problem</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((r, i) => (
                <tr key={i}>
                  <td>
                    <span className={'badge ' + cmpBadge(r.status)}>{r.status}</span>
                  </td>
                  {l.kind === 'ar-ledger' && <td className="mono">{r.account}</td>}
                  <td className="mono">{r.key || r.date}</td>
                  <td className="mono num">{money(r.report)}</td>
                  <td className="mono num">{money(r.csv)}</td>
                  <td className="mono num">{money(r.cloud)}</td>
                  <td>{r.problem ?? ''}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  )
}
