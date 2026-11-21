import { useEffect, useState } from 'react'
import { App, errorText } from '../api'
import { ui } from '../wailsjs/go/models'

// ExcelImport previews a filled mapping template (decisions.md 2026-10-24) and imports it: per
// mapping file the V5 codes it adds or moves, the default value and Disable; cells it cannot use
// are listed in red. Codes of a block's "List of new codes" that the saved OPERA Cloud list lacks
// are a short amber warning (they import; a row mapped to one is Not found later). Nothing is
// written until "Import".
export default function ExcelImport(props: { path: string; readOnly: boolean; unsaved: string; onClose: () => void; onDone: (r: ui.ImportResult) => void }) {
  const [preview, setPreview] = useState<ui.ImportResult>()
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(true)

  useEffect(() => {
    App.ImportMappingExcel(props.path, false)
      .then(setPreview)
      .catch((e) => setErr(errorText(e)))
      .finally(() => setBusy(false))
  }, [props.path])

  const changes = preview?.changes ?? []
  const codes = changes.reduce((n, c) => n + c.added + c.changed, 0)
  const apply = async () => {
    setBusy(true)
    setErr('')
    try {
      props.onDone(await App.ImportMappingExcel(props.path, true))
    } catch (e) {
      setErr(errorText(e))
    }
    setBusy(false)
  }

  return (
    <div className="modal-back">
      <div className="modal wide">
        <h3>Import mapping Excel</h3>
        <p className="sub">
          <span className="mono">{props.path}</span>
          <br />
          Only the mapping files in the workbook are imported{preview ? ` (${preview.files.length}: ${preview.files.map((f) => f.replace(/\.json$/, '')).join(', ')})` : ''}; other files are not
          touched. Each row maps its V5 code to "Mapped to" (empty: the OPERA Cloud code of the same name). The default value and Disable rows are taken too. Codes the workbook does not list stay as
          they are.
        </p>
        {props.readOnly && <div className="msg warn">This is the shared mapping/ folder, which is never changed. Make a working copy first; you can still preview.</div>}
        {busy && !preview && <div className="sub">Reading the workbook…</div>}
        {err && <div className="msg err">{err}</div>}
        {preview && changes.length === 0 && <div className="msg ok">Nothing to import: the mapping files already hold what the workbook says.</div>}
        {changes.length > 0 && (
          <div className="tablewrap">
            <table>
              <thead>
                <tr>
                  <th>Mapping file</th>
                  <th>new codes</th>
                  <th>mapped to another code</th>
                  <th>unchanged</th>
                  <th>settings</th>
                </tr>
              </thead>
              <tbody>
                {changes.map((c) => (
                  <tr key={c.file}>
                    <td className="mono">{c.file.replace(/\.json$/, '')}</td>
                    <td>{c.added || ''}</td>
                    <td>{c.changed || ''}</td>
                    <td className="sub">{c.same || ''}</td>
                    <td>
                      {c.defaultChanged && <span className="badge warn">default value</span>} {c.disabledChanged && <span className="badge warn">Disable</span>}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        {preview && preview.problems.length > 0 && (
          <div className="msg err" style={{ marginTop: 10 }}>
            <b>
              {preview.problems.length} cell{preview.problems.length === 1 ? '' : 's'} not imported:
            </b>
            <ul style={{ margin: '4px 0 0', paddingLeft: 18 }}>
              {preview.problems.slice(0, 30).map((p, i) => (
                <li key={i}>
                  {p.cell && <span className="mono">{p.cell} </span>}
                  {p.file && <span className="mono">{p.file}: </span>}
                  {p.problem}
                </li>
              ))}
            </ul>
          </div>
        )}
        {(preview?.warnings?.length ?? 0) > 0 && (
          <div className="msg warn" style={{ marginTop: 10 }}>
            <b>Check before posting (imported anyway):</b>
            <ul style={{ margin: '4px 0 0', paddingLeft: 18 }}>
              {preview!.warnings.map((w, i) => (
                <li key={i}>
                  {w.cell && <span className="mono">{w.cell} </span>}
                  {w.file && <span className="mono">{w.file}: </span>}
                  {w.problem}
                </li>
              ))}
            </ul>
          </div>
        )}
        {props.unsaved && changes.length > 0 && <div className="msg warn">Save or discard the changes to {props.unsaved} before importing.</div>}
        <div className="row" style={{ justifyContent: 'flex-end', marginTop: 14 }}>
          <button className="b" onClick={props.onClose}>
            Close
          </button>
          <button className="b primary" onClick={apply} disabled={busy || props.readOnly || !!props.unsaved || changes.length === 0}>
            Import {codes} code{codes === 1 ? '' : 's'} into {changes.length} file{changes.length === 1 ? '' : 's'}
          </button>
        </div>
      </div>
    </div>
  )
}
