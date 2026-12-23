// Step 6 Verify (phase 20h; for the casual user, phase 20q): the completion gate. Seven checks:
// every future reservation posted, every V5 booking of the availability report found in the
// extract file, OPERA Cloud's availability matches V5, the OPERA Cloud read is newer than the
// last post and the extract, no open steps in the job store (phase 21d; its list opens from
// the button Open steps (N)), the ledgers match V5 (phase 62c; Ledgers.tsx), and the guests in
// house match V5 (phase 62g; InHouseCheck.tsx). One card follows
// the situation (checking, failed, checks open, every check passes, marked); the open checks are
// listed with one fix each, the read of OPERA Cloud first. The offline check runs by itself when
// the step opens; reading OPERA Cloud (GETs only) never starts by itself. "Mark migration
// complete" shows only when every check passes and is confirmed with the hotel code; a later post
// keeps the mark and asks to verify again. Left out on purpose, the files used and the log are
// under Details; the child ages adjusted or assumed (phase 26b) have their own list.
import { useEffect, useState } from 'react'
import { App, errorText } from '../../api'
import type { ui } from '../../wailsjs/go/models'
import { Log } from '../../components'
import { Attention, Disclose, Pill, StepHead, savedAt, useFileTimes } from '../parts'
import InHouseCheck from './InHouseCheck'
import Ledgers from './Ledgers'
import OpenSteps, { OpenStepsButton, useOpenSteps } from './OpenSteps'
import ManualResolve from '../post/ManualResolve'
import { openChecks, outcome, situation, verifyAgain, verifyAgainText, type VerifyFix } from './verifyModel'

export type VerifyLink = 'tracking' | 'availability' | 'inhouse'

const leftKinds: Record<string, string> = {
  ignore: 'Ignore',
  superseded: 'Superseded',
  share3: 'Share of 3+ legs',
  byChoice: 'Not sent by choice',
}

const n = (x: number) => x.toLocaleString('en-US')

function base(p: string): string {
  return p.split(/[\\/]/).pop() ?? p
}

function when(s?: string): string {
  if (!s) return ''
  const d = new Date(s)
  return isNaN(d.getTime()) ? s : d.toLocaleString(undefined, { day: '2-digit', month: 'short', year: 'numeric', hour: '2-digit', minute: '2-digit' })
}

export default function Verify(props: {
  hotel: ui.HotelCard
  active: boolean
  onGo: (l: VerifyLink) => void
  onLedger: (kind: string) => void // a ledger's screen on Post migration (phase 62c)
  onPost: () => void
  onBack: () => void
  onMarked: () => void
  onResult: (r?: ui.VerifyResult) => void
  onRunning?: (on: boolean) => void // the step's read or mark runs (20y)
}) {
  const [r, setR] = useState<ui.VerifyResult>()
  const [busy, setBusy] = useState('')
  useEffect(() => props.onRunning?.(!!busy), [busy])
  const [err, setErr] = useState('')
  const [code, setCode] = useState('')
  const [marked, setMarked] = useState('')
  const [showOpen, setShowOpen] = useState(false)
  // Read again with each check, so the count matches the check "No open steps".
  const [steps, stepsErr, readSteps] = useOpenSteps(r, props.active)

  const run = async (refresh: boolean) => {
    setBusy(refresh ? 'Reading OPERA Cloud…' : 'Checking…')
    setErr('')
    setMarked('')
    try {
      const v = refresh ? await App.VerifyRefresh() : await App.Verify()
      setR(v)
      props.onResult(v)
    } catch (e) {
      setErr(errorText(e))
    }
    setBusy('')
  }
  // Offline, so it is cheap to run each time the step opens.
  useEffect(() => {
    if (props.active) run(false)
  }, [props.active, props.hotel.key])

  const mark = async () => {
    setBusy('Marking…')
    setErr('')
    try {
      await App.MarkComplete(code)
      setMarked('The migration of ' + props.hotel.hotelId + ' is marked complete.')
      setCode('')
      props.onMarked()
    } catch (e) {
      setErr(errorText(e))
    }
    setBusy('')
  }

  const times = useFileTimes([r?.extract ?? '', r?.report ?? ''], r)
  const completed = props.hotel.completed
  const codeOK = code.trim().toUpperCase() === props.hotel.hotelId.toUpperCase()
  const left = r?.leftOut ?? []
  const sit = situation(r, busy, err, props.hotel)
  // Kept on screen while the offline check runs again (a decision on a ledger starts it), so the
  // page does not jump away from the ledger; a read of OPERA Cloud takes longer and hides them.
  const open = r && !r.complete && (sit === 'open' || busy === 'Checking…') ? openChecks(r) : []

  const doFix = (f: VerifyFix, ledger?: string) => {
    if (f === 'read') run(true)
    else if (f === 'open') setShowOpen(true)
    else if (f === 'post') props.onPost()
    else if (f === 'ledger') props.onLedger(ledger ?? '')
    else props.onGo(f)
  }
  const fixBtn = (f: VerifyFix, label: string, primary: boolean, ledger?: string) => (
    <button
      type="button"
      className={'n-btn' + (primary ? ' primary' : '')}
      disabled={!!busy}
      onClick={() => doFix(f, ledger)}
      title={
        busy
          ? `Wait: ${busy}`
          : f === 'read'
          ? 'Read the reservations, the availability and the guests in house from OPERA Cloud again (read-only), then check'
          : f === 'post'
            ? 'Step 5: post the records not sent yet'
            : f === 'open'
              ? 'The steps not done yet and what clears each one'
              : f === 'ledger'
                ? 'Post migration: check this ledger against its V5 report'
                : 'See each record or night behind this check'
      }
    >
      {label}
    </button>
  )
  const checkAgain = (
    <button type="button" className="n-btn" disabled={!!busy} onClick={() => run(false)} title="Check again with the saved OPERA Cloud read (no cloud call)">
      Check again
    </button>
  )
  const readAgain = fixBtn('read', 'Read OPERA Cloud again', false)
  const openBtn = <OpenStepsButton result={steps} open={showOpen} onToggle={() => setShowOpen(!showOpen)} disabled={!!busy} />
  const lastPost = r ? (r.lastPost ? 'last post ' + when(r.lastPost) : 'no post yet') : ''

  return (
    <>
      <StepHead
        title="Verify the migration"
        hint="Check that OPERA Cloud holds what V5 holds before the hotel goes live on OPERA Cloud. Nothing is sent: Read OPERA Cloud again only reads."
        back={{ label: 'Back: Post', title: 'Step 5: post to OPERA Cloud', onClick: props.onBack, step: 4 }}
      />

      <section className="n-card n-form" aria-live="polite">
        {(sit === 'checking' || sit === 'waiting') && (
          <div className="n-row">
            <Pill tone="idle">{busy || 'Checking…'}</Pill>
            <span>{busy === 'Reading OPERA Cloud…' ? 'Reading the reservations, the availability and the guests in house from OPERA Cloud (read-only)' : busy === 'Marking…' ? 'Storing the mark with the hotel' : 'Checking the seven completion checks (no cloud call)'}</span>
            {busy && busy !== 'Marking…' && (
              <button type="button" className="n-btn" onClick={() => App.Cancel()} title="Stop the check; nothing is changed">
                Stop
              </button>
            )}
          </div>
        )}

        {sit === 'failed' && (
          <>
            <div className="n-row">
              <Pill tone="bad">Not checked</Pill>
              <span>{err}</span>
            </div>
            <div className="n-row">
              <button type="button" className="n-btn primary" onClick={() => run(false)} title="Check again with the saved OPERA Cloud read (no cloud call)">
                Check again
              </button>
            </div>
          </>
        )}

        {sit === 'open' && r && (
          <>
            <div className="n-row">
              <Pill tone="bad">Not complete</Pill>
              <span>
                {outcome(r)} · {lastPost}
              </span>
            </div>
            <div className="n-row">
              {open[0] && fixBtn(open[0].fix, open[0].label, true, open[0].ledger)}
              {open[0]?.fix !== 'read' && readAgain}
              {open[0]?.fix !== 'open' && openBtn}
              {checkAgain}
            </div>
          </>
        )}

        {sit === 'ready' && r && (
          <>
            <div className="n-row">
              <Pill tone="ok">Every check passes</Pill>
              <span>
                {n(r.posted)} future reservations in OPERA Cloud · {lastPost}
              </span>
            </div>
            {completed && verifyAgain(props.hotel) && (
              <div className="n-msg err">{'Marked complete ' + when(completed.at) + '; ' + verifyAgainText(props.hotel) + ': mark it again.'}</div>
            )}
            <label title="Type the OPERA Cloud Hotel ID of this hotel to confirm.">
              <span>Type the hotel code {props.hotel.hotelId} to confirm</span>
              <input className="mono" value={code} onChange={(e) => setCode(e.target.value)} />
            </label>
            <div className="n-row">
              <button type="button" className="n-btn primary" disabled={!codeOK} onClick={mark} title={!codeOK ? 'Type the hotel code first' : 'Store the mark with the hotel'}>
                Mark migration complete
              </button>
              {readAgain}
              {checkAgain}
            </div>
          </>
        )}

        {sit === 'marked' && completed && (
          <>
            <div className="n-row">
              <Pill tone="ok">Complete</Pill>
              <span>{'Marked complete ' + when(completed.at) + ': ' + completed.summary + '.'}</span>
            </div>
            <div className="n-row">
              {readAgain}
              {checkAgain}
            </div>
          </>
        )}

        {marked && <div className="n-msg ok">{marked}</div>}
      </section>

      {sit === 'open' && completed && verifyAgain(props.hotel) && (
        <div className="n-msg err">
          {'Marked complete ' + when(completed.at) + '; ' + verifyAgainText(props.hotel) + (props.hotel.postedSinceComplete ? ': read OPERA Cloud again and verify again.' : ': verify again.')}
        </div>
      )}

      {showOpen && (
        <OpenSteps
          result={steps}
          error={stepsErr}
          onClose={() => setShowOpen(false)}
          onRefresh={readSteps}
          action={<ManualResolve hotelId={props.hotel.hotelId} active={props.active} onApplied={() => run(false)} />}
        />
      )}

      <Attention
        items={open.map((o) => ({
          key: o.check.id,
          fix: (
            <div className="n-row">
              <strong>{o.check.label}</strong>
              {fixBtn(o.fix, o.label, false, o.ledger)}
            </div>
          ),
          detail: o.check.detail,
        }))}
      />

      {r && <Ledgers ledgers={r.ledgers ?? []} busy={busy} onGo={props.onLedger} onChanged={() => run(false)} />}

      {r?.inHouse && <InHouseCheck v={r.inHouse} busy={busy} onGo={() => props.onGo('inhouse')} onChanged={() => run(false)} />}

      {r && (r.childAges ?? []).length > 0 && (
        <Disclose
          label={'Child ages adjusted or assumed (' + n(r.childAges.length) + ')'}
          title="Reservations whose child age was fitted to the OPERA Cloud child buckets, assumed, or sent without an age: send the list to the hotel to check before arrival"
        >
          <p className="n-dim">These do not block the migration. Send the list to the hotel so the front office can check the children's ages before arrival.</p>
          <div className="n-tablebox" style={{ maxHeight: 360 }}>
            <table className="n-table">
              <thead>
                <tr>
                  <th>V5 ID</th>
                  <th>Child age</th>
                  <th>File</th>
                </tr>
              </thead>
              <tbody>
                {r.childAges.map((c, i) => (
                  <tr key={c.v5Id + c.file + i}>
                    <td className="mono">{c.v5Id || '—'}</td>
                    <td>{c.note}</td>
                    <td className="mono" title={c.file}>
                      {c.file ? base(c.file) : ''}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Disclose>
      )}

      {r && (
        <Disclose label={'Details (left out on purpose: ' + n(left.length) + ', the files used, the log)'} title="The records left out on purpose, the V5 files the checks use and the log">
          <h3>Left out on purpose</h3>
          <p className="n-dim">These records do not block the migration: each was left out for the reason shown. The room nights they change are not counted as a mismatch.</p>
          {left.length === 0 ? (
            <p className="n-dim">No record was left out on purpose.</p>
          ) : (
            <div className="n-tablebox" style={{ maxHeight: 360 }}>
              <table className="n-table">
                <thead>
                  <tr>
                    <th>Kind</th>
                    <th>V5 ID</th>
                    <th>Reason</th>
                    <th>File</th>
                  </tr>
                </thead>
                <tbody>
                  {left.map((l, i) => (
                    <tr key={l.kind + l.v5Id + l.file + i}>
                      <td>{leftKinds[l.kind] ?? l.kind}</td>
                      <td className="mono">{l.v5Id || '—'}</td>
                      <td>{l.reason}</td>
                      <td className="mono" title={l.file}>
                        {l.file ? base(l.file) : ''}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}

          <h3>The files used</h3>
          <div className="n-row">
            <span>V5 future reservations extract:</span>
            <span className={r.extract ? 'mono' : 'n-dim'} title={r.extract}>
              {r.extract ? base(r.extract) : 'No extract chosen'}
            </span>
            {times[0] && <span className="n-dim">{savedAt(times[0])}</span>}
            <button type="button" className="n-btn" onClick={() => props.onGo('tracking')} title="The extract is chosen in Reservation tracking">
              Change in Reservation tracking
            </button>
          </div>
          <div className="n-row">
            <span>V5 availability report:</span>
            <span className={r.report ? 'mono' : 'n-dim'} title={r.report}>
              {r.report ? base(r.report) : 'No report chosen'}
            </span>
            {times[1] && <span className="n-dim">{savedAt(times[1])}</span>}
            <button type="button" className="n-btn" onClick={() => props.onGo('availability')} title="The report and the other V5 reports are chosen in Availability balance">
              Change in Availability balance
            </button>
          </div>
          <div className="n-dim">{r.lastPost ? 'Last post ' + when(r.lastPost) : 'No post yet'}</div>

          <h3>Log</h3>
          {r.log.length > 0 ? <Log lines={r.log} /> : <span className="n-dim">No log lines.</span>}
        </Disclose>
      )}
    </>
  )
}
