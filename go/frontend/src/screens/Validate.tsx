import { useEffect, useState } from 'react'
import { App, errorText, failure, Issue, output, Result } from '../api'
import { FolderPicker, IssueTable, Log, ResultFrom, ResultMeta, resultMeta, staleReason, SubfolderBox } from '../components'
import MovePending from './MovePending'

// Screens 2 and 4. Offline (screen 2): the XML files alone, no cloud call. Online (screen 4):
// codes resolved with the mapping folder and the cloud catalogue, blocks and availability
// checked (read-only). A clean online validate opens the first half of the Post gate.
export default function ValidateScreen(props: { online: boolean; active: boolean; folder: string; setFolder: (f: string) => void }) {
  const [res, setRes] = useState<Result>()
  const [meta, setMeta] = useState<ResultMeta>()
  const [subfolders, setSubfolders] = useState(false)
  const [moving, setMoving] = useState(false)
  const [moved, setMoved] = useState('')
  const [stale, setStale] = useState('')
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const run = async () => {
    setBusy(true)
    setErr('')
    setRes(undefined)
    try {
      const r = await App.Validate(props.folder, !props.online, subfolders)
      setRes(r)
      setMoved('')
      const found = output<Issue[]>(r) ?? []
      setMeta(await resultMeta(props.folder, r.exitCode !== 2 && !found.some((i) => i.severity === 'error'), subfolders))
      setStale('')
    } catch (e) {
      setErr(errorText(e))
    }
    setBusy(false)
  }
  // Back on the screen (or another folder chosen): is the result still about this folder?
  useEffect(() => {
    if (!props.active || !meta) return
    const gate = props.online && meta.clean ? App.PostGate(props.folder).then((g) => g.validated) : Promise.resolve(undefined)
    gate.then((ok) => staleReason(meta, props.folder, ok)).then(setStale)
  }, [props.active, props.folder, meta])
  const issues = output<Issue[]>(res) ?? []
  const failed = failure(res)
  // Files with an error that sit directly in the folder can go to Pending (asked first).
  const errorFiles = [...new Set(issues.filter((i) => i.severity === 'error' && i.file).map((i) => i.file as string))].filter((f) => sameFolder(f, props.folder))
  return (
    <>
      <h2>{props.online ? 'Validate with mapping' : 'Validate XML'}</h2>
      <p className="sub">
        {props.online
          ? 'Every code resolved through the mapping folder and checked against OPERA Cloud; blocks and room availability checked. Read-only.'
          : 'Parses every OXI file of the folder and checks names, dates, child ages and cards. No cloud call.'}
      </p>
      <div className="panel">
        <FolderPicker label="Export folder" value={props.folder} onChange={props.setFolder} />
        <div className="row" style={{ marginTop: 12 }}>
          <button className="b primary" onClick={run} disabled={busy || !props.folder}>
            {busy ? 'Validating…' : 'Validate'}
          </button>
          <SubfolderBox screen={props.online ? 'validateMapping' : 'validate'} value={subfolders} onChange={setSubfolders} />
          {props.online && meta && !stale && errorFiles.length > 0 && (
            <button className="b" onClick={() => setMoving(true)}>
              Move {errorFiles.length} file{errorFiles.length === 1 ? '' : 's'} with errors to Pending…
            </button>
          )}
        </div>
        {moved && <div className="msg ok">{moved}</div>}
        <ResultFrom label="Validated" meta={meta} stale={stale} />
        {err && <div className="msg err">{err}</div>}
        {failed && <div className="msg err">Validate could not run: {failed}</div>}
        {res && !failed && issues.length === 0 && <div className="msg ok">No problems.</div>}
      </div>
      {res && issues.length > 0 && (
        <div className="panel">
          <IssueTable issues={issues} />
        </div>
      )}
      {res && <Log lines={res.log} />}
      {moving && (
        <MovePending
          folder={props.folder}
          files={errorFiles}
          why="These files have validation errors. In Pending they are not posted; fix them and move them back to post them."
          onClose={() => setMoving(false)}
          onDone={(n) => {
            setMoving(false)
            setMoved(`${n} file${n === 1 ? '' : 's'} moved to Pending.`)
            setStale('Files were moved to Pending since this ran. Run it again.')
          }}
        />
      )}
    </>
  )
}

// sameFolder tells whether a file sits directly in folder (either slash, any case).
export function sameFolder(file: string, folder: string): boolean {
  const norm = (s: string) => s.replace(/\\/g, '/').replace(/\/+$/, '').toLowerCase()
  const f = norm(file)
  return f.slice(0, f.lastIndexOf('/')) === norm(folder)
}
