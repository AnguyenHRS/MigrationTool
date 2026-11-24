import { Component, ErrorInfo, ReactNode, useEffect, useMemo, useRef, useState } from 'react'
import { App, errorText, Issue, askAI } from './api'
import { countIssues, isWarning, issueView, type SevFilter } from './issueModel'

const clamp = (n: number, min: number, max: number) => Math.min(max, Math.max(min, Math.round(n)))

// useStoredSize is a panel width the user dragged, remembered in this browser only (a viewer
// convenience: it may come back empty, so the default always works).
export function useStoredSize(key: string, def: number, min: number, max: number): [number, (n: number) => void] {
  const [size, setSize] = useState(() => {
    try {
      const v = Number(localStorage.getItem('size.' + key))
      return v ? clamp(v, min, max) : def
    } catch {
      return def
    }
  })
  const set = (n: number) => {
    const v = clamp(n, min, max)
    setSize(v)
    try {
      localStorage.setItem('size.' + key, String(v))
    } catch {
      /* per-viewer convenience only */
    }
  }
  return [size, set]
}

// Splitter is the drag bar between two columns. `panel` says on which side of the bar the
// sized panel is: dragging towards the other side makes it wider. Double-click resets it.
export function Splitter(props: { value: number; onChange: (n: number) => void; def: number; panel: 'before' | 'after'; label: string }) {
  const start = useRef<{ x: number; v: number }>()
  const dir = props.panel === 'before' ? 1 : -1
  return (
    <div
      className="splitter"
      role="separator"
      aria-orientation="vertical"
      aria-label={props.label}
      aria-valuenow={props.value}
      tabIndex={0}
      title={props.label + ' (drag; double-click resets)'}
      onPointerDown={(e) => {
        start.current = { x: e.clientX, v: props.value }
        e.currentTarget.setPointerCapture(e.pointerId)
        document.body.classList.add('resizing')
      }}
      onPointerMove={(e) => start.current && props.onChange(start.current.v + dir * (e.clientX - start.current.x))}
      onPointerUp={() => {
        start.current = undefined
        document.body.classList.remove('resizing')
      }}
      onLostPointerCapture={() => {
        start.current = undefined
        document.body.classList.remove('resizing')
      }}
      onDoubleClick={() => props.onChange(props.def)}
      onKeyDown={(e) => {
        if (e.key === 'ArrowLeft') props.onChange(props.value - dir * 16)
        if (e.key === 'ArrowRight') props.onChange(props.value + dir * 16)
      }}
    />
  )
}

// FolderPicker is a path field with a Browse button (Wails folder dialog). error is shown under
// the field (e.g. why Go refused the folder); browse replaces the plain dialog (the export
// folder's opens in the hotel folder, phase 20v).
// disabled greys out the field and Browse… (e.g. while a check reads the folder).
export function FolderPicker(props: { label: string; value: string; onChange: (v: string) => void; error?: string; browse?: (current: string) => Promise<string>; disabled?: boolean }) {
  const browse = async () => {
    try {
      const p = props.browse ? await props.browse(props.value) : await App.Browse(props.label, props.value)
      if (p) props.onChange(p)
    } catch (e) {
      alert(errorText(e))
    }
  }
  return (
    <div className="row">
      <span style={{ minWidth: 120 }}>{props.label}</span>
      <input className="grow mono" value={props.value} onChange={(e) => props.onChange(e.target.value)} aria-label={props.label} title="A folder; Browse… picks one" disabled={props.disabled} />
      <button className="b" onClick={browse} disabled={props.disabled}>
        Browse…
      </button>
      {props.error && (
        <div className="msg err" style={{ flexBasis: '100%' }}>
          {props.error.charAt(0).toUpperCase() + props.error.slice(1)}
        </div>
      )}
    </div>
  )
}

type Col = keyof Issue

const sevBadge = (sev: string) => (sev === 'error' ? 'err' : sev === 'pending' ? 'pending' : 'warn')
const cols: { key: Col; title: string }[] = [
  { key: 'severity', title: 'Severity' },
  { key: 'entity', title: 'Entity' },
  { key: 'srcId', title: 'V5 ID' },
  { key: 'field', title: 'Field' },
  { key: 'code', title: 'Code' },
  { key: 'problem', title: 'Problem' },
]

// IssueTable lists validate and post problems with a severity filter, a search box and sortable
// columns. Errors and Pending are shown; warnings come with "Show warnings (N)", last and weak
// (phase 23b).
// explainPrompt asks the assistant about one problem row, with what it needs to look it up.
function explainPrompt(i: Issue): string {
  return [
    'Explain this problem and what I should fix, and where in the app:',
    `- severity: ${i.severity}`,
    `- file: ${i.file || '(none)'}`,
    `- record: ${i.entity || ''} ${i.srcId || ''}`.trimEnd(),
    `- field: ${i.field || '(none)'}`,
    `- code: ${i.code || '(none)'}`,
    `- problem: ${i.problem}`,
    'Look at the record with read_xml (masked) and at the mapping or the OHIP specification (search_specs) if that helps. If a mapping would fix it, suggest it with propose_mapping.',
  ].join('\n')
}

// A table builds at most ROW_STEP rows at a time (phase 29d): a 15,729-file export gave 381k
// problems, and one row each froze the window. Counts and filters still use every row.
export const ROW_STEP = 500

// useRowLimit gives the first rows of list and the "Show more" line under the table; it starts
// again from ROW_STEP when the list changes (another filter, search or sort).
export function useRowLimit<T>(list: T[]): { rows: T[]; more: ReactNode } {
  const [limit, setLimit] = useState(ROW_STEP)
  useEffect(() => setLimit(ROW_STEP), [list])
  const shown = Math.min(limit, list.length)
  const more =
    list.length > shown ? (
      <div className="row" style={{ marginTop: 8 }}>
        <span className="sub" style={{ margin: 0 }}>
          Showing {shown} of {list.length}: narrow the list with Search or the filters.
        </span>
        <button type="button" className="b small" onClick={() => setLimit(limit + ROW_STEP)} title="Adds the next rows to the table">
          Show {Math.min(ROW_STEP, list.length - shown)} more
        </button>
      </div>
    ) : null
  return { rows: list.length > shown ? list.slice(0, shown) : list, more }
}

export function IssueTable({ issues }: { issues: Issue[] }) {
  const [sev, setSev] = useState<SevFilter>('all')
  const [q, setQ] = useState('')
  const [hideUnread, setHideUnread] = useState(true)
  // Warnings are hidden by default and the choice is not saved (phase 23b).
  const [showWarnings, setShowWarnings] = useState(false)
  const [sort, setSort] = useState<Col>('severity')
  const shown = useMemo(() => issueView(issues, { sev, q, hideUnread, showWarnings, sort }), [issues, sev, q, sort, hideUnread, showWarnings])
  const c = useMemo(() => countIssues(issues), [issues])
  const { rows, more } = useRowLimit(shown)
  // Only warnings and they are hidden: one line says so, not an empty table (user, 2026-11-14).
  const onlyWarnings = !showWarnings && c.errors + c.pending === 0 && c.warnings > 0
  const toggleWarnings = () => {
    if (showWarnings && sev === 'warning') setSev('all')
    setShowWarnings(!showWarnings)
  }
  return (
    <div>
      <div className="counts">
        <div>
          <b style={{ color: 'var(--error)' }}>{c.errors}</b>errors
        </div>
        <div>
          <b style={{ color: 'var(--cloud-text)' }}>{c.pending}</b>pending
        </div>
        <div>
          <b style={{ color: 'var(--warn)' }}>{c.warnings}</b>
          {showWarnings ? 'warnings' : 'warnings hidden'}
        </div>
      </div>
      <div className="row" style={{ marginBottom: 10 }}>
        <select value={sev} onChange={(e) => setSev(e.target.value as SevFilter)} aria-label="Severity">
          <option value="all">All</option>
          <option value="error">Errors</option>
          <option value="pending">Pending</option>
          {showWarnings && <option value="warning">Warnings</option>}
        </select>
        <Field label="Search" title="Shows only the problems that contain this text" grow>
          <input className="grow" value={q} onChange={(e) => setQ(e.target.value)} />
        </Field>
        {c.warnings > 0 && (
          <button
            type="button"
            className="b small"
            aria-pressed={showWarnings}
            onClick={toggleWarnings}
            title="Warnings: sent, with something left out or replaced, or left out on purpose. Hidden by default."
          >
            {showWarnings ? 'Hide warnings' : 'Show warnings (' + c.warnings + ')'}
          </button>
        )}
        {showWarnings && (
          <label className="check">
            <input type="checkbox" checked={hideUnread} onChange={(e) => setHideUnread(e.target.checked)} />
            hide "not read by the tool"
          </label>
        )}
        <span className="sub" style={{ margin: 0 }}>
          {shown.length} shown
        </span>
      </div>
      {onlyWarnings ? (
        <div className="msg ok">No errors and nothing pending; {c.warnings === 1 ? '1 warning is' : c.warnings + ' warnings are'} hidden (Show warnings).</div>
      ) : (
        <div className="tablewrap">
          <table>
            <thead>
              <tr>
                {cols.map((c) => (
                  <th key={c.key} onClick={() => setSort(c.key)}>
                    {c.title}
                    {sort === c.key ? ' ▾' : ''}
                  </th>
                ))}
                <th />
              </tr>
            </thead>
            <tbody>
              {rows.map((i, n) => (
                <tr key={n} title={i.file} className={isWarning(i) ? 'weak' : undefined}>
                  <td>
                    <span className={'badge ' + sevBadge(i.severity)}>{i.severity === 'pending' ? 'Pending' : i.severity}</span>
                  </td>
                  <td>{i.entity}</td>
                  <td className="mono">{i.srcId}</td>
                  <td className="mono">{i.field}</td>
                  <td className="mono">{i.code}</td>
                  <td>{i.problem}</td>
                  <td>
                    <button className="b small" title="ask the AI assistant what this means and what to fix" onClick={() => askAI(explainPrompt(i))}>
                      ✦ Explain
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          {more}
        </div>
      )}
    </div>
  )
}

// Field gives a box its visible label (phase 23h: a text box holds only what the user types;
// its name is beside it and its explanation in the hover). grow stretches it in a row.
export function Field(props: { label: string; title?: string; grow?: boolean; children: React.ReactNode }) {
  return (
    <label className={'field' + (props.grow ? ' grow' : '')} title={props.title}>
      <span className="field-label">{props.label}</span>
      {props.children}
    </label>
  )
}

// Info is a hover-only help mark next to a heading: the screens keep one main explanation
// under the title and put every other explanation here, so the page stays short.
export function Info({ text }: { text: string }) {
  return (
    <span className="info" title={text}>
      ⓘ
    </span>
  )
}

// Log shows a command's stderr lines.
export function Log({ lines }: { lines: string[] }) {
  if (!lines.length) return null
  return <pre className="log">{lines.join('\n')}</pre>
}

// ResultMeta says what a validate or dry-run result is from.
export interface ResultMeta {
  time: string
  folder: string
  files: number // XML files read then; -1 when unknown
  clean: boolean // no errors
  subfolders: boolean // the run included subfolders
}

export async function resultMeta(folder: string, clean: boolean, subfolders = false): Promise<ResultMeta> {
  const files = await App.FolderFiles(folder, subfolders).catch(() => -1)
  return { time: new Date().toLocaleTimeString(), folder, files, clean, subfolders }
}

// staleReason tells why a result no longer describes the folder ("" when it still does): the
// folder field changed, files were moved in or out, or (gateOK false for a clean result) the
// files, mapping, settings or .env changed, as the Post gate sees it.
export async function staleReason(meta: ResultMeta | undefined, folder: string, gateOK?: boolean): Promise<string> {
  if (!meta) return ''
  if (meta.folder !== folder) return 'These results are for ' + meta.folder + '; the export folder is now another one. Run it again.'
  const now = await App.FolderFiles(folder, meta.subfolders).catch(() => -1)
  if (now !== meta.files) return `The folder has ${now < 0 ? 'no readable' : now} XML file${now === 1 ? '' : 's'} now, ${meta.files} when this ran. Run it again.`
  if (meta.clean && gateOK === false) return 'The files, the mapping, the settings or .env changed since this ran. Run it again.'
  return ''
}

// ResultFrom is the line above a result, with the out-of-date note when there is one.
export function ResultFrom({ label, meta, stale }: { label: string; meta?: ResultMeta; stale: string }) {
  if (!meta) return null
  return (
    <>
      <p className="sub" style={{ margin: '10px 0 0' }}>
        {label} {meta.time} · <span className="mono">{meta.folder}</span> · {meta.files < 0 ? '?' : meta.files} XML file{meta.files === 1 ? '' : 's'}
        {meta.subfolders ? ' (with subfolders)' : ' (top folder only)'}
      </p>
      {stale && <div className="msg warn">{stale}</div>}
    </>
  )
}

// SubfolderBox is the remembered "Include subfolders" checkbox of a screen. Success, Failed and
// Pending are never read either way.
export function SubfolderBox({ screen, value, onChange }: { screen: string; value: boolean; onChange: (v: boolean) => void }) {
  useEffect(() => {
    App.Subfolders(screen)
      .then(onChange)
      .catch(() => undefined)
  }, [screen])
  return (
    <label className="check" title="Success, Failed, UPDATE, Pending, Ignore and Failed_update are never read">
      <input
        type="checkbox"
        checked={value}
        onChange={(e) => {
          onChange(e.target.checked)
          App.SetSubfolders(screen, e.target.checked).catch(() => undefined)
        }}
      />
      Include subfolders
    </label>
  )
}

// ScreenBoundary keeps a screen's error inside the screen: React drops the whole page when a
// render throws (the window went blank after a post, 2026-10-23). The error goes to the app log.
export class ScreenBoundary extends Component<{ name: string; children: ReactNode }, { error?: Error; key: number }> {
  state: { error?: Error; key: number } = { key: 0 }

  static getDerivedStateFromError(error: Error) {
    return { error }
  }

  componentDidCatch(error: Error, info: ErrorInfo) {
    App.LogClientError(this.props.name + ': ' + error.message, (error.stack ?? '') + '\n' + (info.componentStack ?? '')).catch(() => undefined)
  }

  render() {
    if (!this.state.error) return <div key={this.state.key}>{this.props.children}</div>
    return (
      <div className="panel">
        <h3>This screen hit an error</h3>
        <div className="msg err mono">{this.state.error.message}</div>
        <p className="sub">The other screens still work. The details are in runs/oxi2ohip-ui.log. A post that was running has finished or stopped in the job store.</p>
        <button className="b primary" onClick={() => this.setState({ error: undefined, key: this.state.key + 1 })}>
          Reload screen
        </button>
      </div>
    )
  }
}
