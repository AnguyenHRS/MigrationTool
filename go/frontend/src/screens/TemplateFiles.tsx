import { useState } from 'react'
import { ui } from '../wailsjs/go/models'
import { Field } from '../components'

// TemplateFiles picks the mapping files to write into an Excel mapping template (all ticked at
// first). HotelPreferencesToGroupMapping is not offered: saving the pair file keeps it in step.
export default function TemplateFiles(props: { files: ui.MappingFile[]; exportFolder: string; onClose: () => void; onCreate: (names: string[]) => void }) {
  const files = props.files.filter((f) => f.name !== 'HotelPreferencesToGroupMapping.json')
  const [picked, setPicked] = useState<Set<string>>(new Set(files.map((f) => f.name)))
  const [q, setQ] = useState('')
  const shown = files.filter((f) => !q || f.name.toLowerCase().includes(q.toLowerCase()))
  const allPicked = files.length > 0 && picked.size === files.length
  const codes = files.filter((f) => picked.has(f.name)).reduce((n, f) => n + f.v5Codes, 0)
  const toggle = (n: string) => {
    const s = new Set(picked)
    s.has(n) ? s.delete(n) : s.add(n)
    setPicked(s)
  }

  return (
    <div className="modal-back">
      <div className="modal wide">
        <h3>Create mapping template</h3>
        <p className="sub">
          Choose the mapping files to put in the Excel template; each becomes one block of the sheet.{' '}
          {props.exportFolder ? (
            <>
              The V5 codes of the loaded export <span className="mono">{props.exportFolder}</span> that a file does not list yet are added (Mapped to empty).
            </>
          ) : (
            "No export is loaded: only the codes already in the files are listed (use Load V5 codes from export first to add the export's codes)."
          )}
        </p>
        <div className="row" style={{ marginBottom: 8 }}>
          <label className="check">
            <input type="checkbox" checked={allPicked} onChange={(e) => setPicked(e.target.checked ? new Set(files.map((f) => f.name)) : new Set())} />
            Select all ({files.length})
          </label>
          <Field label="Find a file" title="Shows only the files whose name contains this text" grow>
            <input className="grow" value={q} onChange={(e) => setQ(e.target.value)} />
          </Field>
        </div>
        <div className="resetlist">
          {shown.map((f) => (
            <label key={f.name} className="check">
              <input type="checkbox" checked={picked.has(f.name)} onChange={() => toggle(f.name)} />
              <span className="mono">{f.name.replace(/\.json$/, '')}</span>
              <span className="sub" style={{ margin: 0 }}>
                {f.missing ? 'new file' : `${f.v5Codes} V5 codes`}
              </span>
            </label>
          ))}
        </div>
        <div className="msg" style={{ marginTop: 12 }}>
          {picked.size} file{picked.size === 1 ? '' : 's'} chosen, {codes} V5 code{codes === 1 ? '' : 's'}.
        </div>
        <div className="row" style={{ justifyContent: 'flex-end', marginTop: 14 }}>
          <button className="b" onClick={props.onClose}>
            Cancel
          </button>
          <button className="b primary" onClick={() => props.onCreate(files.filter((f) => picked.has(f.name)).map((f) => f.name))} disabled={picked.size === 0}>
            Create template with {picked.size} file{picked.size === 1 ? '' : 's'}…
          </button>
        </div>
      </div>
    </div>
  )
}
