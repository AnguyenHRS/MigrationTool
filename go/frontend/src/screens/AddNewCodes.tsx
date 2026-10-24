import { useState } from 'react'
import { App, errorText } from '../api'
import { ui } from '../wailsjs/go/models'
import { FolderPicker, SubfolderBox } from '../components'

const shownCodes = 40

// Load V5 codes from XML: reads an export's XML files (offline) for the whole Mapping screen
// (sidebar marks, export codes per file, preference pairs), then lists the V5 codes that go
// nowhere today. Adding those as is (under the OPERA Cloud code of the same name) is a
// separate, optional click that saves the files.
export default function AddNewCodes(props: {
  subfolders: boolean
  setSubfolders: (v: boolean) => void
  folder: string
  setFolder: (f: string) => void
  readOnly: boolean
  unsaved: string // the open file with unsaved changes, "" when none: adding waits for it
  onLoad: () => Promise<string> // loads the export for the screen; the problem, "" when loaded
  onClose: () => void
  onDone: (added: ui.NewCodes[]) => void
}) {
  const [preview, setPreview] = useState<ui.NewCodes[]>()
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const total = (preview ?? []).reduce((n, f) => n + f.codes.length, 0)

  const find = async () => {
    setBusy(true)
    setErr('')
    setPreview(undefined)
    try {
      const problem = await props.onLoad()
      if (problem) setErr(problem)
      else setPreview(await App.AddExportCodes(props.folder, props.subfolders, false))
    } catch (e) {
      setErr(errorText(e))
    }
    setBusy(false)
  }
  const add = async () => {
    setBusy(true)
    setErr('')
    try {
      props.onDone(await App.AddExportCodes(props.folder, props.subfolders, true))
    } catch (e) {
      setErr(errorText(e))
    }
    setBusy(false)
  }

  return (
    <div className="modal-back">
      <div className="modal wide">
        <h3>
          Load <span className="tag v5">V5</span> codes from XML
        </h3>
        <p className="sub">
          Reads every XML file of the export (offline, nothing is changed) and marks, for each mapping file, the V5 codes it uses and whether they are mapped. Then it lists the codes that go nowhere
          today. Adding those <b>as is</b> (under the OPERA Cloud code with the same name) is optional; codes that already go through are left alone.
        </p>
        {props.readOnly && <div className="msg warn">This is the shared mapping/ folder, which is never changed. Make a working copy first; you can still preview.</div>}
        <FolderPicker label="Export folder" value={props.folder} onChange={(f) => (props.setFolder(f), setPreview(undefined))} />
        <div className="row" style={{ marginTop: 10 }}>
          <button className="b primary" onClick={find} disabled={busy || !props.folder}>
            {busy && !preview ? 'Reading…' : 'Read the XML files'}
          </button>
          <SubfolderBox screen="mapping" value={props.subfolders} onChange={(v) => (props.setSubfolders(v), setPreview(undefined))} />
        </div>
        {err && <div className="msg err">{err}</div>}
        {preview && <div className="msg ok">V5 codes loaded: the mapping files are marked. Close to map them by hand.</div>}
        {preview && preview.length === 0 && <div className="msg ok">No new codes: every V5 code of the export is in its mapping file or already goes through.</div>}
        {preview && preview.length > 0 && (
          <>
            <div className="msg warn">
              {total} new V5 code{total === 1 ? '' : 's'} in {preview.length} mapping file{preview.length === 1 ? '' : 's'}.
            </div>
            <div className="resetlist">
              {preview.map((f) => (
                <div key={f.file}>
                  <b className="mono">{f.file.replace(/\.json$/, '')}</b> <span className="sub">({f.codes.length})</span>
                  <div className="chips" style={{ marginTop: 4 }}>
                    {f.codes.slice(0, shownCodes).map((c) => (
                      <span key={c} className="code v5">
                        {c}
                      </span>
                    ))}
                    {f.codes.length > shownCodes && <span className="sub">and {f.codes.length - shownCodes} more</span>}
                  </div>
                </div>
              ))}
            </div>
            <p className="sub" style={{ marginTop: 10 }}>
              After adding, codes that do not exist in OPERA Cloud show "Not found" once the cloud lists are loaded, so they are easy to find and fix.
            </p>
            {props.unsaved && <div className="msg warn">Save or discard the changes to {props.unsaved} before adding codes.</div>}
          </>
        )}
        <div className="row" style={{ justifyContent: 'flex-end', marginTop: 14 }}>
          <button className="b" onClick={props.onClose}>
            Close
          </button>
          <button className="b primary" onClick={add} disabled={busy || props.readOnly || !!props.unsaved || !total}>
            Add {total} code{total === 1 ? '' : 's'} as is to {preview?.length ?? 0} file{preview?.length === 1 ? '' : 's'}
          </button>
        </div>
      </div>
    </div>
  )
}
