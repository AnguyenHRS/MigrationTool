import { useState } from 'react'
import { App, errorText } from '../api'
import { ui } from '../wailsjs/go/models'
import { FolderPicker, SubfolderBox } from '../components'

const shownCodes = 40

// AddNewCodes reads an export and adds every V5 code it uses that a mapping file lacks (and that
// resolves to nothing today) to that file, as is: under the OPERA Cloud code of the same name.
// First a preview per file, then one click adds them all and saves the files.
export default function AddNewCodes(props: {
  subfolders: boolean
  setSubfolders: (v: boolean) => void
  folder: string
  setFolder: (f: string) => void
  readOnly: boolean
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
      setPreview(await App.AddExportCodes(props.folder, props.subfolders, false))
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
          Add new <span className="tag v5">V5</span> codes from the export
        </h3>
        <p className="sub">
          Reads every XML file of the export (offline) and finds, for each mapping file, the V5 codes it uses that the file does not have and that do not go through
          today. Each is added <b>as is</b>: under the OPERA Cloud code with the same name. Codes that already go through are left alone.
        </p>
        {props.readOnly && <div className="msg warn">This is the shared mapping/ folder, which is never changed. Make a working copy first; you can still preview.</div>}
        <FolderPicker label="Export folder" value={props.folder} onChange={(f) => (props.setFolder(f), setPreview(undefined))} />
        <div className="row" style={{ marginTop: 10 }}>
          <button className="b primary" onClick={find} disabled={busy || !props.folder}>
            {busy && !preview ? 'Reading…' : 'Find new codes'}
          </button>
          <SubfolderBox screen="mapping" value={props.subfolders} onChange={(v) => (props.setSubfolders(v), setPreview(undefined))} />
        </div>
        {err && <div className="msg err">{err}</div>}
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
              After adding, codes that do not exist in OPERA Cloud show "not in cloud list" once the cloud lists are loaded, so they are easy to find and fix.
            </p>
          </>
        )}
        <div className="row" style={{ justifyContent: 'flex-end', marginTop: 14 }}>
          <button className="b" onClick={props.onClose}>
            Close
          </button>
          <button className="b primary" onClick={add} disabled={busy || props.readOnly || !total}>
            Add {total} code{total === 1 ? '' : 's'} to {preview?.length ?? 0} file{preview?.length === 1 ? '' : 's'}
          </button>
        </div>
      </div>
    </div>
  )
}
