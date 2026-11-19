import { useState } from 'react'
import { App, errorText } from '../api'
import { ui } from '../wailsjs/go/models'
import { FolderPicker, SubfolderBox } from '../components'

const shownCodes = 40

// Load V5 codes from export: reads an export's XML files and utility CSVs (offline) for the whole Mapping screen
// (sidebar marks, export codes per file, preference pairs), then lists the V5 codes that go
// nowhere today. Adding those as is (under the OPERA Cloud code of the same name) is a
// separate, optional click that saves the files.
export default function AddNewCodes(props: {
  subfolders: boolean
  setSubfolders: (v: boolean) => void
  folder: string // the export folder Go accepted (phase 20v)
  folderText?: string // what the field shows, and why Go refused it
  folderError?: string
  setFolder: (f: string) => void
  readOnly: boolean
  unsaved: string // the open file with unsaved changes, "" when none: adding waits for it
  onLoad: () => Promise<string> // loads the export for the screen; the problem, "" when loaded
  onClose: () => void
  onDone: (added: ui.NewCodes[]) => void | Promise<void>
}) {
  const [preview, setPreview] = useState<ui.NewCodes[]>()
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const [mapping, setMapping] = useState(false)
  const total = (preview ?? []).reduce((n, f) => n + f.codes.length, 0)

  const find = async () => {
    setBusy(true)
    setErr('')
    setPreview(undefined)
    try {
      // An explicit read always reads the files; the calls after it (the preview, Map, the
      // screen's refresh) reuse that read while the files are unchanged.
      await App.ForgetExportCodes()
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
    setMapping(true)
    setErr('')
    try {
      await props.onDone(await App.AddExportCodes(props.folder, props.subfolders, true))
    } catch (e) {
      setErr(errorText(e))
    }
    setMapping(false)
    setBusy(false)
  }

  return (
    <div className="modal-back">
      <div className="modal wide">
        <h3>
          Load <span className="tag v5">V5</span> codes from export
        </h3>
        <p className="sub">
          Reads every XML file of the export and its utility CSV files (room status, OOO/OOS) (offline, nothing is changed yet) and marks, for each mapping file, the V5 codes it uses and whether they are mapped. Then every V5 code that its mapping
          file does not list yet can be mapped <b>to the OPERA Cloud code of the same name</b>, so the mapping table shows all of them; change any of them there.
        </p>
        {props.readOnly && <div className="msg warn">This is the shared mapping/ folder, which is never changed. Make a working copy first; you can still preview.</div>}
        <FolderPicker
          label="Export folder"
          value={props.folderText ?? props.folder}
          error={props.folderError}
          onChange={(f) => (props.setFolder(f), setPreview(undefined))}
          browse={App.BrowseExportFolder}
        />
        <div className="row" style={{ marginTop: 10 }}>
          <button className="b primary" onClick={find} disabled={busy || !props.folder}>
            {busy && !preview ? 'Reading…' : 'Read the XML files'}
          </button>
          <SubfolderBox screen="mapping" value={props.subfolders} onChange={(v) => (props.setSubfolders(v), setPreview(undefined))} />
        </div>
        {err && <div className="msg err">{err}</div>}
        {preview && <div className="msg ok">V5 codes loaded: the mapping files are marked. Close to map them by hand.</div>}
        {preview && preview.length === 0 && <div className="msg ok">No new codes: every V5 code of the export is already in its mapping file.</div>}
        {preview && preview.length > 0 && (
          <>
            <div className="msg warn">
              {total} V5 code{total === 1 ? '' : 's'} not in their mapping file yet, in {preview.length} file{preview.length === 1 ? '' : 's'}:{' '}
              <span className="code v5 nowhere">go nowhere today</span> <span className="code v5 defaulted">took the default value</span> <span className="code v5">same code in OPERA Cloud</span>
            </div>
            <div className="resetlist">
              {preview.map((f) => (
                <div key={f.file}>
                  <b className="mono">{f.file.replace(/\.json$/, '')}</b> <span className="sub">({f.codes.length})</span>
                  <div className="chips" style={{ marginTop: 4 }}>
                    {f.codes.slice(0, shownCodes).map((c) => (
                      <span
                        key={c}
                        className={'code v5' + (f.unresolved.includes(c) ? ' nowhere' : f.defaulted.includes(c) ? ' defaulted' : '')}
                        title={
                          f.unresolved.includes(c) ? 'goes nowhere today' : f.defaulted.includes(c) ? 'took the default value until now; mapped as is it posts as itself' : 'same code in OPERA Cloud'
                        }
                      >
                        {c}
                      </span>
                    ))}
                    {f.codes.length > shownCodes && <span className="sub">and {f.codes.length - shownCodes} more</span>}
                  </div>
                </div>
              ))}
            </div>
            {props.unsaved && <div className="msg warn">Save or discard the changes to {props.unsaved} before mapping codes.</div>}
          </>
        )}
        <div className="row" style={{ justifyContent: 'flex-end', marginTop: 14 }}>
          <button className="b" onClick={props.onClose}>
            Close
          </button>
          <button
            className="b primary"
            onClick={add}
            disabled={busy || props.readOnly || !!props.unsaved || !total}
            title='After mapping, codes that do not exist in OPERA Cloud (and those that took the default value, if the cloud lacks them) are marked "Not found" (yellow, next to the code), so they are easy to find and change.'
          >
            {mapping ? 'Mapping…' : `Map ${total} code${total === 1 ? '' : 's'} in ${preview?.length ?? 0} file${preview?.length === 1 ? '' : 's'}`}
          </button>
        </div>
      </div>
    </div>
  )
}
