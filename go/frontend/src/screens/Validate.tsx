import { useEffect, useMemo, useState } from 'react'
import { App, errorText, failure, Issue, output, Result } from '../api'
import { FolderPicker, IssueTable, Log, ResultFrom, ResultMeta, resultMeta, staleReason, SubfolderBox } from '../components'
import MoveSorted from './MoveSorted'

type Outcome = 'Ready' | 'Failed' | 'Ignore' | 'Update'

// Screens 2 and 4. Offline (screen 2): the XML files alone, no cloud call. Online (screen 4):
// codes resolved with the mapping folder and the cloud catalogue, blocks and availability
// checked (read-only), and each file sorted (decisions.md 2026-10-25): Ready files stay and are
// posted, Failed (errors) and Ignore (nothing left to migrate) files are moved out, unless "Post
// all files anyway" keeps them. The Post gate opens on a validate where every file is Ready, or
// with that box.
export default function ValidateScreen(props: { online: boolean; active: boolean; folder: string; setFolder: (f: string) => void }) {
  const [res, setRes] = useState<Result>()
  const [meta, setMeta] = useState<ResultMeta>()
  const [subfolders, setSubfolders] = useState(false)
  const [force, setForce] = useState(false)
  // UpdateYN, shared with the Post screen: No sets files already in OPERA Cloud whose export
  // changed aside (Update), unvalidated, for a later batch.
  const [updateYN, setUpdateYN] = useState(false)
  useEffect(() => {
    if (props.active && props.online)
      App.UpdateChanged()
        .then(setUpdateYN)
        .catch(() => {})
  }, [props.active, props.online])
  const [ranForce, setRanForce] = useState(false) // the force of the shown result
  const [moving, setMoving] = useState(false)
  const [moved, setMoved] = useState('')
  const [stale, setStale] = useState('')
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const [show, setShow] = useState<'all' | Outcome>('all')
  const run = async (keepMoved = false) => {
    setBusy(true)
    setErr('')
    setRes(undefined)
    if (!keepMoved) setMoved('')
    try {
      const r = await App.Validate(props.folder, !props.online, subfolders, props.online && force)
      setRes(r)
      setRanForce(props.online && force)
      const found = output<Issue[]>(r) ?? []
      // Online, "clean" is what the Post gate says: every file Ready, or kept with force.
      const clean = props.online ? (await App.PostGate(props.folder)).validated : r.exitCode !== 2 && !found.some((i) => i.severity === 'error')
      setMeta(await resultMeta(props.folder, clean, subfolders))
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
  const sorting = props.online && res && !failed ? sortFiles(res.files, issues, props.folder) : undefined
  return (
    <>
      <h2>{props.online ? 'Validate with mapping' : 'Validate XML'}</h2>
      <p className="sub">
        {props.online
          ? 'Every code resolved through the mapping folder and checked against OPERA Cloud; blocks and room availability checked. Read-only. Each file is then Ready, Failed (errors) or Ignore (nothing left to migrate); the post reads only the Ready files left in the folder.'
          : 'Parses every OXI file of the folder and checks names, dates, child ages and cards. No cloud call.'}
      </p>
      <div className="panel">
        <FolderPicker label="Export folder" value={props.folder} onChange={props.setFolder} />
        <div className="row" style={{ marginTop: 12 }}>
          <button className="b primary" onClick={() => run()} disabled={busy || !props.folder}>
            {busy ? 'Validating…' : 'Validate'}
          </button>
          <SubfolderBox screen={props.online ? 'validateMapping' : 'validate'} value={subfolders} onChange={setSubfolders} />
          {props.online && (
            <label className="check" title="The Failed and Ignore files stay in the folder and go to the post. The post still refuses every record with an error (it never sends an unmapped code), and a stay or package that is over ends in Ignore after the post.">
              <input type="checkbox" checked={force} onChange={(e) => setForce(e.target.checked)} />
              Post all files anyway (keep Failed and Ignore files in the folder)
            </label>
          )}
          {props.online && (
            <label className="check" title="Yes: records already in OPERA Cloud whose export changed are validated and updated by the post. No: their files are not validated and go to UPDATE, to be posted later in their own batch with Yes. Shared with the Post screen.">
              <input
                type="checkbox"
                checked={updateYN}
                onChange={(e) => {
                  setUpdateYN(e.target.checked)
                  App.SetUpdateChanged(e.target.checked).catch(() => {})
                }}
              />
              Update changed records (UpdateYN)
            </label>
          )}
        </div>
        {props.online && res && force !== ranForce && <div className="msg warn">Validate again to {force ? 'keep' : 'sort'} the Failed and Ignore files.</div>}
        {moved && <div className="msg ok">{moved}</div>}
        <ResultFrom label="Validated" meta={meta} stale={stale} />
        {err && <div className="msg err">{err}</div>}
        {failed && <div className="msg err">Validate could not run: {failed}</div>}
        {res && !failed && issues.length === 0 && <div className="msg ok">No problems.</div>}
      </div>
      {sorting && (
        <FilesPanel
          sorting={sorting}
          show={show}
          setShow={setShow}
          subfolders={subfolders}
          forced={ranForce}
          stale={!!stale}
          gateOpen={!!meta?.clean}
          onMove={() => setMoving(true)}
        />
      )}
      {res && issues.length > 0 && (
        <div className="panel">
          <IssueTable issues={issues} />
        </div>
      )}
      {res && <Log lines={res.log} />}
      {moving && sorting && (
        <MoveSorted
          folder={props.folder}
          failed={sorting.top.filter((f) => f.outcome === 'Failed').map((f) => f.file)}
          ignore={sorting.top.filter((f) => f.outcome === 'Ignore').map((f) => f.file)}
          update={sorting.top.filter((f) => f.outcome === 'Update').map((f) => f.file)}
          onClose={() => setMoving(false)}
          onDone={(msg) => {
            setMoving(false)
            setMoved(msg + ' Validating the files left…')
            // Other files can depend on the moved ones (a rate on a package, a reservation on a
            // profile): validate what is left before the post.
            run(true).then(() => setMoved(msg))
          }}
        />
      )}
    </>
  )
}

interface SortedFile {
  file: string
  outcome: Outcome
  reason: string
}
interface Sorting {
  top: SortedFile[] // directly in the folder: what the post reads, and what can be moved
  below: number // in subfolders: shown in the issues, never moved
  unsorted: boolean // an error names no file (availability, catalogue): nothing is sorted
}

// sortFiles reads the outcome of each file (Result.files) with the reason to show: its first
// error, or the warning that says why nothing is left to migrate.
function sortFiles(files: Record<string, string> | undefined, issues: Issue[], folder: string): Sorting {
  const norm = (s: string) => s.replace(/\\/g, '/').toLowerCase()
  const byFile = new Map<string, Issue[]>()
  for (const i of issues) {
    if (!i.file) continue
    const k = norm(i.file)
    byFile.set(k, [...(byFile.get(k) ?? []), i])
  }
  const top: SortedFile[] = []
  let below = 0
  for (const [file, o] of Object.entries(files ?? {})) {
    if (!sameFolder(file, folder)) {
      below++
      continue
    }
    const own = byFile.get(norm(file)) ?? []
    const why =
      o === 'Failed'
        ? (own.find((i) => i.severity === 'error')?.problem ?? 'another version of this record has an error')
        : o === 'Ignore'
          ? (own.find((i) => /not migrated/.test(i.problem))?.problem ?? 'nothing left to migrate')
          : o === 'Update'
            ? (own.find((i) => /moved to UPDATE/.test(i.problem))?.problem ?? 'in OPERA Cloud already, export changed')
            : ''
    top.push({ file, outcome: o as Outcome, reason: why })
  }
  top.sort((a, b) => a.outcome.localeCompare(b.outcome) || a.file.localeCompare(b.file))
  return { top, below, unsorted: !files || Object.keys(files).length === 0 }
}

function FilesPanel(p: {
  sorting: Sorting
  show: 'all' | Outcome
  setShow: (s: 'all' | Outcome) => void
  subfolders: boolean
  forced: boolean
  stale: boolean
  gateOpen: boolean
  onMove: () => void
}) {
  const { top, below, unsorted } = p.sorting
  const count = (o: Outcome) => top.filter((f) => f.outcome === o).length
  const out = count('Failed') + count('Ignore') + count('Update')
  const shown = useMemo(() => top.filter((f) => p.show === 'all' || f.outcome === p.show), [top, p.show])
  const name = (f: string) => f.replace(/^.*[\\/]/, '')
  const badge = { Ready: 'ok', Failed: 'err', Ignore: 'warn', Update: 'warn' }
  if (unsorted)
    return (
      <div className="panel">
        <div className="msg err">An error names no file (for example room availability or the catalogue), so the files cannot be sorted and Post stays closed. Fix it in OPERA Cloud or the mapping, then validate again.</div>
      </div>
    )
  return (
    <div className="panel">
      <div className="row" style={{ marginBottom: 8 }}>
        <h3 style={{ margin: 0 }}>Files</h3>
        <span className="badge ok">{count('Ready')} Ready</span>
        <span className="badge err">{count('Failed')} Failed</span>
        <span className="badge warn">{count('Ignore')} Ignore</span>
        {count('Update') > 0 && <span className="badge warn">{count('Update')} Update</span>}
        {below > 0 && <span className="sub" style={{ margin: 0 }}>{below} in subfolders, not sorted</span>}
        <span className="grow" />
        <select value={p.show} onChange={(e) => p.setShow(e.target.value as 'all' | Outcome)}>
          <option value="all">All files</option>
          <option value="Ready">Ready</option>
          <option value="Failed">Failed</option>
          <option value="Ignore">Ignore</option>
          <option value="Update">Update</option>
        </select>
      </div>
      {p.subfolders && <div className="msg warn">With subfolders the files are listed but not sorted, and Post stays closed: the post reads the folder itself only. Validate without subfolders to sort.</div>}
      {!p.subfolders && !p.stale && out > 0 && !p.forced && (
        <div className="row" style={{ marginBottom: 8 }}>
          <button className="b primary" onClick={p.onMove}>
            Move {count('Failed')} to Failed, {count('Ignore')} to Ignore{count('Update') > 0 ? ` and ${count('Update')} to UPDATE` : ''}…
          </button>
          <span className="sub" style={{ margin: 0 }}>
            Post opens once only Ready files are left (validate runs again after the move).
          </span>
        </div>
      )}
      {!p.subfolders && p.forced && out > 0 && (
        <div className="msg warn">
          Kept for the post: {count('Failed')} Failed and {count('Ignore')} Ignore file{out === 1 ? '' : 's'}. The post refuses every record with an error, and what is over ends in Ignore after the post.
        </div>
      )}
      {!p.subfolders && !p.stale && p.gateOpen && <div className="msg ok">Post can run on {p.forced ? 'all ' + top.length : count('Ready')} file{(p.forced ? top.length : count('Ready')) === 1 ? '' : 's'} of the folder.</div>}
      <div className="tablewrap">
        <table>
          <thead>
            <tr>
              <th>File</th>
              <th>Outcome</th>
              <th>Why</th>
            </tr>
          </thead>
          <tbody>
            {shown.map((f) => (
              <tr key={f.file} title={f.file}>
                <td className="mono">{name(f.file)}</td>
                <td>
                  <span className={'badge ' + badge[f.outcome]}>{f.outcome}</span>
                </td>
                <td>{f.reason}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  )
}

// sameFolder tells whether a file sits directly in folder (either slash, any case).
export function sameFolder(file: string, folder: string): boolean {
  const norm = (s: string) => s.replace(/\\/g, '/').replace(/\/+$/, '').toLowerCase()
  const f = norm(file)
  return f.slice(0, f.lastIndexOf('/')) === norm(folder)
}
