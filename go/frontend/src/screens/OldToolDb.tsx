import { useState } from 'react'
import { App, errorText, failure, output, Result } from '../api'

interface Counts {
  conflicts: number
  failed: number
  kept: number
  same: number
  skipped: number
  taken: number
  unknown: number
}
interface Report {
  backup?: string
  blocks: number
  conflicts: { entity: string; oldTool: string; srcId: string; store: string }[]
  profiles: Counts
  reservations: Counts
}

// oldToolHelp is the hover text of the card (Settings tab), which gives the box and the title.
export const oldToolHelp =
  "The old tool keeps the list of what it migrated in its file data.db. Import this list, so V5OC does not create the same profiles and reservations again. Export writes V5OC's list into the old file, so the old tool does not create them again. Only IDs, statuses and confirmation numbers are shared, never card data. Blocks are not shared. Close the old tool first."

// OldToolDb shares migration state with the old tool's data.db (decisions.md 2026-10-24):
// import takes over what the old tool already created, so nothing is created twice; export
// writes oxi2ohip's records into the old file (after a backup) so the old tool skips them.
export default function OldToolDb() {
  const [busy, setBusy] = useState(false)
  const [confirmExport, setConfirmExport] = useState('')
  const [done, setDone] = useState<{ what: 'import' | 'export'; path: string; r: Result }>()
  const [err, setErr] = useState('')

  const pick = async (title: string) => {
    setErr('')
    try {
      return await App.OpenFile(title, 'db')
    } catch (e) {
      setErr(errorText(e))
      return ''
    }
  }
  const go = async (what: 'import' | 'export', path: string) => {
    setBusy(true)
    setErr('')
    setDone(undefined)
    try {
      setDone({ what, path, r: what === 'import' ? await App.ImportLegacy(path) : await App.ExportLegacy(path) })
    } catch (e) {
      setErr(errorText(e))
    }
    setBusy(false)
  }
  const rep = done ? output<Report>(done.r) : undefined

  return (
    <div className="n-old">
      <div className="row">
        <button
          className="b"
          disabled={busy}
          onClick={async () => {
            const p = await pick('Import from the old tool: choose its data.db')
            if (p) go('import', p)
          }}
          title="Reads the profiles and reservations the old tool already created. Its file is not changed."
        >
          Import from old tool…
        </button>
        <button
          className="b"
          disabled={busy}
          onClick={async () => {
            const p = await pick('Export to the old tool: choose its data.db')
            if (p) setConfirmExport(p)
          }}
          title="Writes V5OC's list into the old tool's data.db. A backup is made first."
        >
          Export to old tool…
        </button>
        {busy && <span className="sub">working…</span>}
      </div>
      {confirmExport && (
        <div className="msg warn" style={{ marginTop: 10 }}>
          This writes into the old tool's database <span className="mono">{confirmExport}</span>. A backup copy is made next to it first. The old tool must be closed.
          <div className="row" style={{ marginTop: 8 }}>
            <button className="b primary" onClick={() => (go('export', confirmExport), setConfirmExport(''))}>
              Export now
            </button>
            <button className="b" onClick={() => setConfirmExport('')}>
              Cancel
            </button>
          </div>
        </div>
      )}
      {err && <div className="msg err">{err}</div>}
      {done && !rep && <div className="msg err">{failure(done.r) || done.r.log.join(' ') || 'failed'}</div>}
      {done && rep && (
        <div style={{ marginTop: 10 }}>
          <div className={'msg ' + (rep.conflicts.length ? 'warn' : 'ok')}>
            {done.what === 'import' ? 'Imported from' : 'Exported to'} <span className="mono">{done.path}</span>
            {rep.backup && (
              <>
                {' '}
                (backup: <span className="mono">{rep.backup}</span>)
              </>
            )}
            .
          </div>
          <div className="tablewrap">
            <table>
              <thead>
                <tr>
                  <th />
                  <th>{done.what === 'import' ? 'taken over' : 'written'}</th>
                  <th>failed</th>
                  <th>unknown</th>
                  <th>already the same</th>
                  <th>kept</th>
                  <th>skipped</th>
                  <th>conflicts</th>
                </tr>
              </thead>
              <tbody>
                {(
                  [
                    ['Profiles', rep.profiles],
                    ['Reservations', rep.reservations],
                  ] as [string, Counts][]
                ).map(([label, c]) => (
                  <tr key={label}>
                    <td>{label}</td>
                    <td>{c.taken}</td>
                    <td>{c.failed}</td>
                    <td>{c.unknown}</td>
                    <td>{c.same}</td>
                    <td>{c.kept}</td>
                    <td>{c.skipped}</td>
                    <td>{c.conflicts ? <span className="badge err">{c.conflicts}</span> : 0}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          {rep.blocks > 0 && <p className="sub">{rep.blocks} blocks not shared.</p>}
          {rep.conflicts.length > 0 && (
            <div className="msg err">
              Created on both sides with different OPERA Cloud IDs; check them in OPERA Cloud (nothing was changed for them):
              <ul style={{ margin: '4px 0 0', paddingLeft: 18 }}>
                {rep.conflicts.slice(0, 50).map((c) => (
                  <li key={c.entity + c.srcId} className="mono">
                    {c.entity} {c.srcId}: old tool {c.oldTool}, V5OC {c.store}
                  </li>
                ))}
              </ul>
            </div>
          )}
        </div>
      )}
    </div>
  )
}
