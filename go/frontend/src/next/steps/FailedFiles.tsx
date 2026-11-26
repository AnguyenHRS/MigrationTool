// Post failed files again (phase 35c). Step 5 moves the files whose records failed into the
// export folder's Failed subfolder (UPDATE when the record is in OPERA Cloud and only its
// update was refused, phase 37f; Failed_update before), and the ones that wait into Pending (decisions.md 2026-11-24);
// Check and Post never read them. A record already in OPERA
// Cloud whose later step failed (preferences, negotiated rates, ...) is retried by posting the
// same file again: the job store sends only the steps that are not done. This panel lists the
// Failed, UPDATE, Pending and (from before 37f) Failed_update files with why they failed and moves the chosen ones back; the gate then asks for
// Check and Review as for any file added, and a mapping fixed meanwhile is used.
import { useEffect, useState } from 'react'
import { App, errorText } from '../../api'
import type { ui } from '../../wailsjs/go/models'

export default function FailedFiles(props: { folder: string; onRestored: () => void; onClose: () => void }) {
  const [files, setFiles] = useState<ui.FailedFile[]>()
  const [picked, setPicked] = useState<Set<string>>(new Set())
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const [done, setDone] = useState('')

  const load = async () => {
    setErr('')
    try {
      const list = (await App.FailedFiles(props.folder)) ?? []
      setFiles(list)
      setPicked(new Set(list.map((f) => f.path)))
    } catch (e) {
      setErr(errorText(e))
    }
  }
  useEffect(() => {
    load()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [props.folder])

  const toggle = (path: string) => {
    const next = new Set(picked)
    if (next.has(path)) next.delete(path)
    else next.add(path)
    setPicked(next)
  }
  const restore = async () => {
    setBusy(true)
    setErr('')
    try {
      const moved = (await App.RestoreFailedFiles(props.folder, [...picked])) ?? []
      setDone(`${moved.length} file${moved.length === 1 ? '' : 's'} moved back to the folder. Run Check and Review, then post: only the steps that are not done are sent.`)
      await load()
      props.onRestored()
    } catch (e) {
      setErr(errorText(e))
    }
    setBusy(false)
  }

  return (
    <section className="n-card" aria-label="Failed files">
      <h2>Post failed files again</h2>
      <p className="n-dim">
        Fix the cause first (the mapping, or the record in OPERA Cloud), then move the files back. A record already in OPERA Cloud is not created again: the post sends only its
        failed or unfinished steps, after reading OPERA Cloud. UPDATE files are in OPERA Cloud already: only their update is left, and their newer version is sent as an update again. Pending files wait for something (a block, a profile, the business date); a later post finishes them where they are.
      </p>
      {files === undefined && !err && <p className="n-dim">Reading the Failed, UPDATE and Pending folders…</p>}
      {files?.length === 0 && <p>No XML file in the Failed, UPDATE or Pending folder.</p>}
      {!!files?.length && (
        <div className="n-tablebox">
          <table className="n-table n-list">
            <thead>
              <tr>
                <th />
                <th>File</th>
                <th>Folder</th>
                <th>Why (open steps in the job store)</th>
              </tr>
            </thead>
            <tbody>
              {files.map((f) => (
                <tr key={f.path}>
                  <td>
                    <input type="checkbox" checked={picked.has(f.path)} onChange={() => toggle(f.path)} aria-label={'Move back ' + f.name} />
                  </td>
                  <td className="mono">{f.name}</td>
                  <td>{f.folder}</td>
                  <td>{f.steps.length ? f.steps.map((s) => <div key={s}>{s}</div>) : <span className="n-dim">Nothing open: the record failed before its create, see Needs attention</span>}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <div className="n-row">
        <button type="button" className="n-btn primary" disabled={busy || picked.size === 0} onClick={restore} title="Move the ticked files from Failed, UPDATE or Pending back into the export folder">
          Move back to the folder ({picked.size})
        </button>
        <button type="button" className="n-btn" onClick={props.onClose}>
          Close
        </button>
      </div>
      {done && <div className="n-msg ok">{done}</div>}
      {err && <div className="n-msg err">{err}</div>}
    </section>
  )
}
