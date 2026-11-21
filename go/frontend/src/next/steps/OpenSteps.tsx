// Open steps (phase 21d): every job of the hotel's job store that is not done, as `report --open`
// lists it, for Step 5 Post and Step 6 Verify. Read-only: each row names its next step, nothing
// is posted from here. Save as Excel writes the rows shown.
import { useEffect, useMemo, useState, type ReactNode } from 'react'
import { App, errorText } from '../../api'
import type { ui } from '../../wailsjs/go/models'
import { Hint } from '../parts'
import { facet, filterRows, isFiltered, noOpenFilter, openLimit, statusOrder, type OpenFilter } from './openStepsModel'

const n = (x: number) => x.toLocaleString('en-US')

function when(s: string): string {
  if (!s) return ''
  const d = new Date(s)
  return isNaN(d.getTime()) ? s : d.toLocaleString(undefined, { day: '2-digit', month: 'short', hour: '2-digit', minute: '2-digit' })
}

// useOpenSteps reads the open steps of the hotel's store each time again changes (and on
// refresh); not while the step is inactive.
export function useOpenSteps(again: unknown, active = true): [ui.OpenStepsResult | undefined, string, () => void] {
  const [r, setR] = useState<ui.OpenStepsResult>()
  const [err, setErr] = useState('')
  const [tick, setTick] = useState(0)
  useEffect(() => {
    if (!active) return
    let live = true
    App.OpenSteps()
      .then((v) => {
        if (live) {
          setR(v)
          setErr('')
        }
      })
      .catch((e) => {
        if (live) setErr(errorText(e))
      })
    return () => {
      live = false
    }
  }, [again, active, tick])
  return [r, err, () => setTick((t) => t + 1)]
}

// OpenStepsButton is the button "Open steps (N)"; hidden when nothing is open.
export function OpenStepsButton(props: { result?: ui.OpenStepsResult; open: boolean; onToggle: () => void; disabled?: boolean }) {
  const count = props.result?.open ?? 0
  if (count === 0) return null
  return (
    <button
      type="button"
      className="n-btn"
      aria-expanded={props.open}
      disabled={props.disabled}
      onClick={props.onToggle}
      title="The steps not done in the job store (waiting, failed, unfinished, not started) and what clears each one; nothing is posted from the list"
    >
      Open steps ({n(count)})
    </button>
  )
}

export default function OpenSteps(props: { result?: ui.OpenStepsResult; error?: string; onClose: () => void; onRefresh: () => void; action?: ReactNode }) {
  const [f, setF] = useState<OpenFilter>(noOpenFilter)
  const [msg, setMsg] = useState('')
  const all = props.result?.rows ?? []
  const rows = useMemo(() => filterRows(all, f), [all, f])
  // A store with thousands of open steps drew them all and the window lagged (phase 32a): the
  // first openLimit rows are drawn until "Show all"; Save as Excel still writes every row.
  const [showAll, setShowAll] = useState(false)
  const shown = showAll ? rows : rows.slice(0, openLimit)
  const set = (k: keyof OpenFilter, v: string) => setF({ ...f, [k]: v })

  const save = async () => {
    setMsg('')
    try {
      const path = await App.SaveFile('Save the open steps', 'open-steps.xlsx')
      if (!path) return
      const written = await App.SaveOpenSteps(path, rows)
      setMsg('Saved ' + n(rows.length) + ' rows to ' + written)
    } catch (e) {
      setMsg(errorText(e))
    }
  }

  const drop = (key: 'kind' | 'status', label: string) => {
    const counts = facet(all, f, key)
    const values = [...counts.keys()]
    if (f[key] && !counts.has(f[key])) values.push(f[key]) // kept, with 0
    if (key === 'status') values.sort((a, b) => statusOrder.indexOf(a) - statusOrder.indexOf(b))
    return (
      <label>
        {label}
        <select value={f[key]} onChange={(e) => set(key, e.target.value)}>
          <option value="">All ({n([...counts.values()].reduce((a, b) => a + b, 0))})</option>
          {values.map((v) => (
            <option key={v} value={v}>
              {v} ({n(counts.get(v) ?? 0)})
            </option>
          ))}
        </select>
      </label>
    )
  }

  return (
    <section className="n-card" aria-labelledby="open-steps">
      <h2 id="open-steps">
        Open steps
        <Hint text="Every step of the job store that is not done. A post takes the waiting and not started steps again by itself once what they wait for is done; a failed step needs its cause fixed first. Nothing is posted from this list." />
      </h2>
      {/* Manual resolved (phase 23d): records made by hand in OPERA Cloud. */}
      {props.action && <div className="n-row">{props.action}</div>}
      {props.error ? (
        <div className="n-msg err">{props.error}</div>
      ) : all.length === 0 ? (
        <p>{props.result && !props.result.store ? 'No job store yet: nothing has been posted.' : 'No open steps: every step in the job store is done.'}</p>
      ) : (
        <>
          <div className="n-row n-form" role="group" aria-label="Filter" style={{ maxWidth: 'none', alignItems: 'flex-end' }}>
            {drop('kind', 'Kind')}
            {drop('status', 'Status')}
            <label>
              V5 or OPERA Cloud ID
              <input type="search" value={f.text} title="Rows whose V5 or OPERA Cloud ID contains this text" onChange={(e) => set('text', e.target.value)} />
            </label>
            <span className="n-dim" style={{ alignSelf: 'center' }}>
              Showing {n(rows.length)} of {n(all.length)}
            </span>
            {isFiltered(f) && (
              <button type="button" className="n-btn" onClick={() => setF(noOpenFilter)}>
                Clear filters
              </button>
            )}
          </div>
          {rows.length === 0 ? (
            <p>Nothing here.</p>
          ) : (
            <div className="n-tablebox" style={{ maxHeight: 420 }}>
              <table className="n-table">
                <thead>
                  <tr>
                    <th>Kind</th>
                    <th>Record</th>
                    <th>V5 ID</th>
                    <th>OPERA Cloud ID</th>
                    <th>Status</th>
                    <th>Waiting on / reason</th>
                    <th>File</th>
                    <th>Last tried</th>
                    <th>Next step</th>
                  </tr>
                </thead>
                <tbody>
                  {shown.map((r, i) => (
                    <tr key={r.kind + r.record + r.v5Id + i}>
                      <td>{r.kind}</td>
                      <td>{r.record}</td>
                      <td className="mono">{r.v5Id || '—'}</td>
                      <td className="mono">{r.cloudId || '—'}</td>
                      <td>{r.status}</td>
                      <td>
                        {r.waitingOn && <span className="mono">{r.waitingOn}</span>}
                        {r.waitingOn && r.reason && ' · '}
                        {r.reason}
                      </td>
                      <td className="mono" title={r.file + (r.folder ? ' (' + r.folder + ')' : '')}>
                        {r.file ? r.file + (r.folder ? ' · ' + r.folder : '') : ''}
                      </td>
                      <td title={r.attempt ? n(r.attempt) + ' attempts' : 'not tried'}>{when(r.lastTried)}</td>
                      <td>{r.nextStep}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
              {shown.length < rows.length && (
                <div className="n-row" style={{ padding: 8 }}>
                  <span className="n-dim">
                    The first {n(shown.length)} of {n(rows.length)} rows are drawn.
                  </span>
                  <button type="button" className="n-btn" onClick={() => setShowAll(true)} title="Draw every row (may be slow with thousands); Save as Excel writes them all either way">
                    Show all ({n(rows.length)})
                  </button>
                </div>
              )}
            </div>
          )}
        </>
      )}
      <div className="n-row">
        {rows.length > 0 && (
          <button type="button" className="n-btn" onClick={save} title="Write the rows shown (with the filters) to an Excel workbook">
            Save as Excel
          </button>
        )}
        <button type="button" className="n-btn" onClick={props.onRefresh} title="Read the job store again (no cloud call)">
          Read again
        </button>
        <button type="button" className="n-btn" onClick={props.onClose}>
          Close
        </button>
      </div>
      {msg && <div className="n-dim">{msg}</div>}
    </section>
  )
}
