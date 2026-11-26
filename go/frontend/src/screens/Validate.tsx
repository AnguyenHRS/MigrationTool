// The file sorting of the online check (decisions.md 2026-10-25), shared by Step 2 Check and Step 5 Post.
import { useMemo } from 'react'
import { Issue } from '../api'
import { useRowLimit } from '../components'
import { ignoreReason } from './validateModel'

export type Outcome = 'Ready' | 'Failed' | 'Ignore' | 'Update'

export interface SortedFile {
  file: string
  outcome: Outcome
  reason: string
}
export interface Sorting {
  top: SortedFile[] // directly in the folder: what the post reads, and what can be moved
  below: number // in subfolders: shown in the issues, never moved
  unsorted: boolean // an error names no file (availability, catalogue): nothing is sorted
}

// sortFiles reads the outcome of each file (Result.files) with the reason to show: its first
// error, or the warning that says why nothing is left to migrate.
export function sortFiles(files: Record<string, string> | undefined, issues: Issue[], folder: string): Sorting {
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
        ? (own.find((i) => i.severity === 'error')?.problem ??
          own.find((i) => i.field === 'version')?.problem ?? // validate names the version and its error
          'another version of this record has an error')
        : o === 'Ignore'
          ? (own.find((i) => ignoreReason.test(i.problem))?.problem ?? 'nothing left to migrate')
          : o === 'Update'
            ? (own.find((i) => /moved to UPDATE/.test(i.problem))?.problem ?? 'in OPERA Cloud already, export changed')
            : ''
    top.push({ file, outcome: o as Outcome, reason: why })
  }
  top.sort((a, b) => a.outcome.localeCompare(b.outcome) || a.file.localeCompare(b.file))
  return { top, below, unsorted: !files || Object.keys(files).length === 0 }
}

export function FilesPanel(p: {
  sorting: Sorting
  show: 'all' | Outcome
  setShow: (s: 'all' | Outcome) => void
  subfolders: boolean
  forced: boolean
  stale: boolean
  gateOpen: boolean
  onMove: () => void
  noActions?: boolean // the list only: the screen shows the move and the gate itself (Step 2, 20m)
}) {
  const { top, below, unsorted } = p.sorting
  const count = (o: Outcome) => top.filter((f) => f.outcome === o).length
  const out = count('Failed') + count('Ignore') + count('Update')
  const shown = useMemo(() => top.filter((f) => p.show === 'all' || f.outcome === p.show), [top, p.show])
  const { rows, more } = useRowLimit(shown)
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
      {!p.noActions && !p.subfolders && !p.stale && out > 0 && !p.forced && (
        <div className="row" style={{ marginBottom: 8 }}>
          <button className="b primary" onClick={p.onMove} title="Post opens once only Ready files are left (validate runs again after the move).">
            Move {count('Failed')} to Failed, {count('Ignore')} to Ignore{count('Update') > 0 ? ` and ${count('Update')} to UPDATE` : ''}…
          </button>
        </div>
      )}
      {!p.noActions && !p.subfolders && p.forced && out > 0 && (
        <div className="msg warn">
          Kept for the post: {count('Failed')} Failed and {count('Ignore')} Ignore file{out === 1 ? '' : 's'}. The post refuses every record with an error, and what is over ends in Ignore after the post.
        </div>
      )}
      {!p.noActions && !p.subfolders && !p.stale && p.gateOpen && <div className="msg ok">Post can run on {p.forced ? 'all ' + top.length : count('Ready')} file{(p.forced ? top.length : count('Ready')) === 1 ? '' : 's'} of the folder.</div>}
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
            {rows.map((f) => (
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
        {more}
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
