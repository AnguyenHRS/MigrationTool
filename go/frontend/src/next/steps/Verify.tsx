// Step 6 Verify (phase 20h, decisions.md 2026-11-07): the completion gate. Four checks, each
// with what to do next: every future reservation posted, every V5 booking of the availability
// report found in the extract file, OPERA Cloud's availability matches V5, and the OPERA Cloud read is newer
// than the last post and the extract. Records left out on purpose are listed apart with their
// reason and do not block. "Mark migration complete" is stored with the hotel (hotel.json) and
// confirmed with the hotel code; a later post keeps the mark and asks to verify again.
import { useEffect, useState } from 'react'
import { App, errorText } from '../../api'
import type { monitor, ui } from '../../wailsjs/go/models'
import { Part, Pill, Split, StepHead } from '../parts'

export type VerifyLink = 'tracking' | 'availability'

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

  const completed = props.hotel.completed
  const codeOK = code.trim().toUpperCase() === props.hotel.hotelId.toUpperCase()
  const left = r?.leftOut ?? []

  // The files the checks use, in the side bar: chosen in Reservation tracking and Availability
  // balance (one place for each file), with the checks' buttons.
  const sideBar = (
    <>
      <div className="n-side-file">
        <span className="n-side-label">V5 future reservations extract</span>
        <span className={r?.extract ? 'mono' : 'n-dim'} title={r?.extract}>
          {r?.extract ? base(r.extract) : 'No extract chosen'}
        </span>
        <div className="n-row">
          <button type="button" className="n-btn" onClick={() => props.onGo('tracking')} title="The extract is chosen in Reservation tracking">
            Change in Reservation tracking
          </button>
        </div>
      </div>
      <div className="n-side-file">
        <span className="n-side-label">V5 availability report</span>
        <span className={r?.report ? 'mono' : 'n-dim'} title={r?.report}>
          {r?.report ? base(r.report) : 'No report chosen'}
        </span>
        <div className="n-row">
          <button type="button" className="n-btn" onClick={() => props.onGo('availability')} title="The report and the other V5 reports are chosen in Availability balance">
            Change in Availability balance
          </button>
        </div>
      </div>
      <button type="button" className="n-btn primary" disabled={!!busy} onClick={() => run(false)} title="Check again with the saved OPERA Cloud read (no cloud call)">
        {busy || 'Check again'}
      </button>
      <button type="button" className="n-btn" disabled={!!busy} onClick={() => run(true)} title="Read the reservations and the availability from OPERA Cloud again (read-only, GETs only), then check">
        Read back again
      </button>
      {r && <div className="n-dim n-side-meta">{r.lastPost ? 'Last post ' + when(r.lastPost) : 'No post yet'}</div>}
      {err && <div className="n-msg err">{err}</div>}
    </>
  )

  const openChecks = r ? r.checks.filter((c) => !c.pass).length : 0
  return (
    <>
      <StepHead
        title="Verify the migration"
        hint="Check that OPERA Cloud holds what V5 holds before the hotel goes live on OPERA Cloud. Nothing is sent: Read back again only reads OPERA Cloud."
        back={{ label: 'Back: Post', title: 'Step 5: post to OPERA Cloud', onClick: props.onBack, step: 4 }}
      />

      {completed && (
        <div className={'n-msg ' + (props.hotel.postedSinceComplete ? 'err' : 'ok')}>
          {'Marked complete ' + when(completed.at) + ': ' + completed.summary + '.'}
          {props.hotel.postedSinceComplete && ' A post started after that: read back again and verify again.'}
        </div>
      )}

      <Split
        id="verify"
        title="V5 files"
        hint="The checks use the files chosen in Reservation tracking (the extract) and Availability balance (the availability report, Room Type and Room Status reports, block files)."
        side={sideBar}
      >
        <Part
          id="vf-checks"
          title="Completion checks"
          hint="All four must pass: every future reservation of the extract posted; every V5 booking found in the extract file; OPERA Cloud Max. Available Rooms match V5 Rooms Available; OPERA Cloud read after the last post and the extract."
          summary={r ? r.complete ? <Pill tone="ok">All checks pass</Pill> : <Pill tone="bad">{openChecks + ' of ' + r.checks.length + ' open'}</Pill> : busy || undefined}
        >
          {!r && !busy && <p className="n-dim">Not checked yet.</p>}
          {r && (
            <table style={{ width: '100%' }}>
              <tbody>
                {r.checks.map((c: monitor.GateCheck) => (
                  <tr key={c.id}>
                    <td style={{ width: 90 }}>{c.pass ? <Pill tone="ok">Pass</Pill> : <Pill tone="bad">Open</Pill>}</td>
                    <td>
                      <strong>{c.label}</strong>
                      <div className="n-dim">{c.detail}</div>
                    </td>
                    <td style={{ textAlign: 'right' }}>
                      {!c.pass && c.id === 'posted' && (
                        <button type="button" className="n-btn" onClick={props.onPost} title="Step 5: post the records not sent yet">
                          Go to Post
                        </button>
                      )}
                      {!c.pass && (c.link === 'tracking' || c.link === 'availability') && (
                        <button type="button" className="n-btn" onClick={() => props.onGo(c.link as VerifyLink)} title="See each record or night behind this check">
                          {c.link === 'tracking' ? 'Reservation tracking' : 'Availability balance'}
                        </button>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </Part>

        <Part
          id="vf-left"
          title="Left out on purpose"
          hint="These records do not block the migration: each was left out for the reason shown. The room nights they change are not counted as a mismatch."
          summary={r ? n(left.length) : undefined}
        >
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
        </Part>

        <Part
          id="vf-mark"
          title="Mark migration complete"
          hint="Possible only when all four checks pass. Type the hotel code to confirm. The mark is kept with the hotel and shown on Home; a later post keeps it and asks to verify again."
          summary={
            completed ? (
              props.hotel.postedSinceComplete ? (
                <Pill tone="warn">Verify again</Pill>
              ) : (
                <Pill tone="ok">{'Marked ' + when(completed.at)}</Pill>
              )
            ) : r?.complete ? (
              <Pill tone="ok">Ready</Pill>
            ) : (
              <Pill tone="idle">Not yet</Pill>
            )
          }
        >
          <div className="n-form" style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
            <label title="Type the OPERA Cloud Hotel ID of this hotel to confirm.">
              <span>Type the hotel code {props.hotel.hotelId} to confirm</span>
              <input className="mono" value={code} onChange={(e) => setCode(e.target.value)} disabled={!r?.complete || !!busy} placeholder={props.hotel.hotelId} />
            </label>
            <div className="n-row">
              <button
                type="button"
                className="n-btn primary"
                disabled={!r?.complete || !codeOK || !!busy}
                onClick={mark}
                title={!r?.complete ? 'Every check must pass first' : !codeOK ? 'Type the hotel code first' : 'Store the mark with the hotel'}
              >
                Mark migration complete
              </button>
            </div>
            {marked && <div className="n-msg ok">{marked}</div>}
          </div>
        </Part>
      </Split>
    </>
  )
}
