// The end-of-post summary (phase 41b, user 2026-11-27): opens by itself after each post and again
// from "Summary" on the card. The files by the folder they went to, the records of every kind
// (every record inside the files: sharers, guests, older versions) and the updates; Export CSV
// saves the same counts, Close shuts it. Counts only, from summary.json.
import { useState } from 'react'
import { App, errorText } from '../../api'
import { fileRows, folderTiles, recordRows, summaryCsv, updateTotals } from './postProgress'

export default function PostSummary(props: { sum: Record<string, unknown>; sorted: string; onClose: () => void }) {
  const [note, setNote] = useState('')
  const [err, setErr] = useState('')
  const tiles = folderTiles(undefined, props.sum, false)
  const files = fileRows(props.sum)
  const rows = recordRows(props.sum)
  const upd = updateTotals(rows)
  const run = String(props.sum.run ?? '')

  const exportCSV = async () => {
    setErr('')
    setNote('')
    try {
      const path = await App.SaveCSV('Save the post summary', `post-summary-${run || 'run'}.csv`, '')
      if (!path) return
      setNote('Saved ' + (await App.SavePostSummary(path, summaryCsv(props.sum))))
    } catch (e) {
      setErr(errorText(e))
    }
  }

  // Inside the step, not on the body: the window keeps the screen's styles; fixed, it covers all.
  return (
    <div className="modal-back">
      <div className="modal n-summary" role="dialog" aria-modal="true" aria-labelledby="post-summary-title">
        <h3 id="post-summary-title">Post summary{run ? ` · run ${run}` : ''}</h3>

        {tiles ? (
          <>
            <p className="sub">{tiles.processed} files processed. Each file went to one folder: Failed includes Failed_update; Pending includes UPDATE and Ignore.</p>
            <table className="n-table n-sumtable">
              <thead>
                <tr>
                  <th>Files</th>
                  <th>Success</th>
                  <th>Failed</th>
                  <th>Pending</th>
                  <th>Total</th>
                </tr>
              </thead>
              <tbody>
                {files.map((f) => (
                  <tr key={f.label}>
                    <td>{f.label}</td>
                    <td>{f.success}</td>
                    <td className={f.failed ? 'n-bad' : ''}>{f.failed}</td>
                    <td className={f.pending ? 'n-warn' : ''}>{f.pending}</td>
                    <td>{f.success + f.failed + f.pending}</td>
                  </tr>
                ))}
                {files.length > 1 && (
                  <tr className="n-sumtotal">
                    <td>All files</td>
                    <td>{tiles.success}</td>
                    <td>{tiles.failed}</td>
                    <td>{tiles.pending}</td>
                    <td>{tiles.processed}</td>
                  </tr>
                )}
              </tbody>
            </table>
          </>
        ) : (
          <p className="sub">This post was made before the files were counted by folder.</p>
        )}
        {props.sorted && <p className="n-dim">{props.sorted}</p>}

        {rows.length > 0 && (
          <>
            <h4>Records inside the files</h4>
            <table className="n-table n-sumtable">
              <thead>
                <tr>
                  <th>Kind</th>
                  <th title="Created by this post (cancelled, for cancellations)">Created</th>
                  <th title="Found in OPERA Cloud or done by an earlier post: nothing sent">Already in OPERA Cloud</th>
                  <th title="Refused or invalid: not in OPERA Cloud">Failed</th>
                  <th title="Waits for a profile, a block or the business date, or its answer was lost: the next post takes it">Waiting</th>
                  <th title="The stay is over, or cancelled or lost in OPERA Cloud">Nothing to migrate</th>
                  <th title="Kept back by the number of records or a stop">Not sent</th>
                </tr>
              </thead>
              <tbody>
                {rows.map((r) => (
                  <tr key={r.label}>
                    <td>
                      {r.label}
                      {r.note && <div className="n-dim">{r.note}</div>}
                    </td>
                    <td>{r.created}</td>
                    <td>{r.already}</td>
                    <td className={r.failed ? 'n-bad' : ''}>{r.failed}</td>
                    <td className={r.waiting ? 'n-warn' : ''}>{r.waiting}</td>
                    <td>{r.ignored}</td>
                    <td>{r.notSent}</td>
                  </tr>
                ))}
              </tbody>
            </table>
            <h4>Updates (records in OPERA Cloud already, from a newer export)</h4>
            <table className="n-table n-sumtable">
              <thead>
                <tr>
                  <th>Kind</th>
                  <th>Updated</th>
                  <th>Update failed</th>
                </tr>
              </thead>
              <tbody>
                {rows
                  .filter((r) => r.updated + r.updateFailed > 0)
                  .map((r) => (
                    <tr key={r.label}>
                      <td>{r.label}</td>
                      <td>{r.updated}</td>
                      <td className={r.updateFailed ? 'n-bad' : ''}>{r.updateFailed}</td>
                    </tr>
                  ))}
                <tr className="n-sumtotal">
                  <td>All kinds</td>
                  <td>{upd.updated}</td>
                  <td>{upd.failed}</td>
                </tr>
              </tbody>
            </table>
          </>
        )}

        {note && <div className="n-msg ok">{note}</div>}
        {err && <div className="n-msg err">{err}</div>}
        <div className="row" style={{ justifyContent: 'flex-end', marginTop: 14, gap: 8 }}>
          <button type="button" className="n-btn" onClick={exportCSV} title="Save these counts as a CSV file">
            Export CSV
          </button>
          <button type="button" className="n-btn primary" onClick={props.onClose}>
            Close
          </button>
        </div>
      </div>
    </div>
  )
}
