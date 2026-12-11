// Step 3 Map, the simple view (phase 20j, decisions.md 2026-11-10): only what is left to map.
// It reads the mapping files, the export's V5 codes and the OPERA Cloud lists by itself and runs
// the mapping check, so the user presses nothing before seeing the to-do. Each list opens one
// table: V5 code, times used, the OPERA Cloud code to pick. Everything else is in More tools.
import { Fragment, useEffect, useRef, useState } from 'react'
import { App, errorText, EventsOn, failure, output, Result } from '../../api'
import { ui } from '../../wailsjs/go/models'
import { Doc, ExportCode, exportNeed, listTitle, notFound, removeCloud, setCloud } from '../../screens/mappingModel'
import { Pill, whyOff } from '../parts'
import type { Migration } from './migration'

// Row is one line of a list's table: V5 codes that need an OPERA Cloud code.
interface Row {
  key: string
  v5: string[]
  count?: number // times the export uses it
  bad?: string // the file's OPERA Cloud code that is not in the cloud list (its V5 codes move)
  now?: string // what the code goes as today without a mapping
  rule?: string // by which rule: default, asIs
}

// rowsOf splits a list's work: `must` stops the validation (a V5 code of the export that goes
// nowhere, an OPERA Cloud code that is not in the cloud list); `passing` goes through by the
// default value or unchanged, which is easy to miss (SILVER, 2026-10-23).
function rowsOf(d: Doc, cloud: { code: string }[], codes: ExportCode[], excluded: string[]): { must: Row[]; passing: Row[] } {
  const listed = new Set(d.collection.flatMap((e) => e.v5))
  const must: Row[] = []
  const passing: Row[] = []
  for (const c of codes) {
    if (listed.has(c.code) || c.rule === 'sameCode') continue
    ;(c.cloud ? passing : must).push({ key: 'v5:' + c.code, v5: [c.code], count: c.count, now: c.cloud, rule: c.rule })
  }
  // The export's use of a Not found row's V5 codes, so it reads like the other rows (BDB 72×).
  const used = new Map(codes.map((c) => [c.code, c.count]))
  if (cloud.length)
    for (const e of notFound(d, cloud, excluded)) {
      const n = e.v5.reduce((s, c) => s + (used.get(c) ?? 0), 0)
      must.push({ key: 'oc:' + e.cloud, v5: e.v5, bad: e.cloud, count: n || undefined })
    }
  return { must, passing }
}

const plural = (n: number, word: string) => `${n} ${word}${n === 1 ? '' : 's'}`

export default function MapTodo(props: {
  m: Migration
  active: boolean
  reloadKey: number // goes up when More tools changed a mapping file
  check: React.ReactNode // the last mapping check, shown in the status row
  onSaved: () => void
  onMore: () => void
  onBack: () => void
  onDirty: (list: string) => void // the list with codes picked but not saved, "" for none
  onLoaded?: () => void // a read finished (Map.tsx starts its mapping check after it)
}) {
  const [files, setFiles] = useState<ui.MappingFile[]>([])
  const [exported, setExported] = useState<Record<string, ExportCode[]>>()
  const [shared, setShared] = useState(false)
  const [busy, setBusy] = useState(false)
  // pct is how far the read of the XML files is (event "codes", 0-100); undefined before the
  // first file or when the read is answered from the kept copy.
  const [pct, setPct] = useState<number>()
  useEffect(() => EventsOn('codes', (p: number) => setPct(p)), [])
  const reading = 'Reading…' + (pct !== undefined ? ' ' + pct + '%' : '')
  // Go runs one command at a time: the step tells the shell while it reads or checks (20y).
  useEffect(() => props.m.setRunning('the reading of the mapping', busy), [busy])
  const [loaded, setLoaded] = useState(false)
  const [errs, setErrs] = useState<string[]>([])
  const [msg, setMsg] = useState('')
  const [open, setOpen] = useState('')
  const [doc, setDoc] = useState<ui.MappingDoc>()
  const [picks, setPicks] = useState<Record<string, string>>({})
  const run = useRef(0)

  // load reads everything the to-do needs. Each part reports its own problem and the rest still
  // loads (no connection: the export's codes are still listed). Phase 23e: no cloud call starts
  // here by itself; the mapping check and the load of the OPERA Cloud lists are the step's
  // (Map.tsx: asked first, or Check the mapping).
  // Loads run one after the other: the app runs one command at a time and refuses a second one
  // ("another task is running"), and two loads can start together (StrictMode in wails dev, a
  // save in More tools). A load still queued when a newer one starts is skipped.
  const queue = useRef<Promise<void>>(Promise.resolve())
  const load = (list = open) => {
    const mine = ++run.current
    setBusy(true)
    setPct(undefined)
    const next = queue.current.then(() => (mine === run.current ? loadNow(mine, list) : undefined))
    queue.current = next.catch(() => undefined)
    return next
  }
  const loadNow = async (mine: number, list: string) => {
    const problems: string[] = []
    const attempt = async <T,>(what: string, f: () => Promise<T>): Promise<T | undefined> => {
      try {
        return await f()
      } catch (e) {
        problems.push(what + ': ' + errorText(e))
        return undefined
      }
    }
    const stopped = (what: string, r: Result | undefined) => {
      if (r && r.exitCode !== 0) problems.push(what + ' failed: ' + (failure(r) || r.log.join(' ')))
    }
    const fs = (await attempt('Reading the mapping files', () => App.MappingFiles())) ?? []
    let codes: Record<string, ExportCode[]> | undefined
    if (props.m.folder) {
      // The folder's top level only, as Step 2's Check and the post (decisions.md 2026-11-24): the
      // subfolder box of More tools' Load codes dialog is that dialog's alone.
      const r = await attempt('Reading the XML files', () => App.ExportCodes(props.m.folder, false))
      if (r?.exitCode === 0) codes = output<Record<string, ExportCode[]>>(r)
      else stopped('Reading the XML files', r)
    }
    const sh = await App.MappingShared().catch(() => false)
    const d = list && fs.some((f) => f.name === list) ? await attempt('Reading ' + list, () => App.ReadMapping(list)) : undefined
    if (mine !== run.current) return // a newer load is on its way
    setFiles(fs)
    setExported(codes)
    setShared(sh)
    setDoc(d)
    if (!d) setOpen('')
    setErrs(problems)
    setLoaded(true)
    setBusy(false)
    props.onLoaded?.()
  }
  useEffect(() => {
    if (props.active) load()
  }, [props.active, props.reloadKey, props.m.round]) // a new round (phase 20u): read again when shown

  const dirty = Object.values(picks).some((v) => v.trim())
  useEffect(() => props.onDirty(dirty ? listTitle(open) : ''), [dirty, open])

  const toggle = async (name: string) => {
    if (dirty && !confirm('Discard the codes picked in ' + listTitle(open) + '?')) return
    setPicks({})
    setMsg('')
    if (open === name) {
      setOpen('')
      setDoc(undefined)
      return
    }
    try {
      setDoc(await App.ReadMapping(name))
      setOpen(name)
    } catch (e) {
      setErrs([errorText(e)])
    }
  }

  const saved = doc?.doc // the open list as it is in its file
  const rows = doc && saved ? rowsOf(saved, doc.cloud, exported?.[open] ?? [], files.find((f) => f.name === open)?.excluded ?? []) : { must: [], passing: [] }
  const known = new Set(doc?.cloud.map((c) => c.code))
  const picked = (r: Row) => (picks[r.key] ?? '').trim()
  // A code outside the OPERA Cloud list is never saved; a list without a cloud list cannot be checked.
  const outside = (r: Row) => !!picked(r) && known.size > 0 && !known.has(picked(r))
  const all = [...rows.must, ...rows.passing]
  const invalid = all.some(outside)

  const save = async () => {
    if (!saved) return
    let d: Doc = saved
    let n = 0
    for (const r of all) {
      const c = picked(r)
      if (!c) continue
      d = r.bad ? removeCloud(d, r.bad, c) : setCloud(d, r.v5, c)
      n += r.v5.length
    }
    setBusy(true)
    try {
      await App.SaveMapping(open, d)
      setPicks({})
      setMsg(`${listTitle(open)}: ${plural(n, 'code')} saved.`)
      props.onSaved()
      await load()
    } catch (e) {
      setErrs([errorText(e)])
      setBusy(false)
    }
  }

  // What a list must still map, as More tools counts it: OPERA Cloud codes not found plus the
  // export's V5 codes that go nowhere. The exception files (optional) take no export codes.
  // A code the file lists is counted by its row (its OPERA Cloud code not found), never twice:
  // such a code does not resolve either (PDXSIN BDB→BDB, BDB not in the cloud: "2 to map", 1 shown).
  const need = (f: ui.MappingFile) => (f.optional || !exported ? undefined : exportNeed(exported[f.name] ?? [], f.listed ? new Set(f.listed) : undefined))
  const left = (f: ui.MappingFile) => (f.cloudChecked ? f.notInCloud : 0) + (need(f)?.unresolved ?? 0)
  const todo = files.filter((f) => left(f) > 0)
  const quiet = files.filter((f) => left(f) === 0 && (need(f)?.unlisted ?? 0) > 0)
  const codes = todo.reduce((s, f) => s + left(f), 0)

  const table = (list: Row[]) => (
    <div className="n-tablebox">
      <table className="n-table n-list">
        <thead>
          <tr>
            <th>V5 code</th>
            <th>Used</th>
            <th>OPERA Cloud code</th>
          </tr>
        </thead>
        <tbody>
          {list.map((r) => (
            <tr key={r.key}>
              <td className="mono">{r.v5.join(', ')}</td>
              <td>{r.count ? r.count + '×' : ''}</td>
              <td>
                <input
                  className={'n-code' + (outside(r) ? ' bad' : '')}
                  list="n-todo-codes"
                  title="Pick or type the OPERA Cloud code"
                  aria-label={'OPERA Cloud code for ' + r.v5.join(', ')}
                  value={picks[r.key] ?? ''}
                  disabled={shared}
                  onChange={(e) => setPicks({ ...picks, [r.key]: e.target.value })}
                />{' '}
                {outside(r) ? (
                  <span className="n-bad-text">{picked(r)} is not in OPERA Cloud</span>
                ) : r.bad ? (
                  <span className="n-dim">now {r.bad}, which is not in OPERA Cloud</span>
                ) : r.now ? (
                  <span className="n-dim">{r.rule === 'default' ? `goes as the default value ${r.now}` : `sent unchanged as ${r.now}`}</span>
                ) : null}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )

  const line = (f: ui.MappingFile, pill: React.ReactNode) => (
    <Fragment key={f.name}>
      <button
        type="button"
        className="n-todo-row"
        aria-expanded={open === f.name}
        title={f.optional ? f.name + ': fix it in More tools' : f.name}
        onClick={() => (f.optional ? props.onMore() : toggle(f.name))}
      >
        <span className="n-part-caret" aria-hidden="true">
          {open === f.name ? '▾' : '▸'}
        </span>
        <span>{listTitle(f.name)}</span>
        {pill}
        {f.optional && <span className="n-dim">in More tools</span>}
      </button>
      {open === f.name && doc && (
        <div className="n-todo-body">
          {rows.must.length > 0 && table(rows.must)}
          {rows.passing.length > 0 && (
            <details open={rows.must.length === 0}>
              <summary>{plural(rows.passing.length, 'code')} of the export go through without a mapping. Pick a code only where OPERA Cloud needs another one.</summary>
              {table(rows.passing)}
            </details>
          )}
          {all.length === 0 && (
            <p>{saved?.migrateAsIs ?'This list is switched off: its codes are sent unchanged. Switch it on in More tools.' : 'Nothing is left to map in this list.'}</p>
          )}
          {all.length > 0 && (
            <div className="n-row">
              <button
                type="button"
                className="n-btn primary"
                onClick={save}
                disabled={!dirty || invalid || busy || shared}
                title={
                  whyOff([
                    [busy, 'Wait: the mapping is being read'],
                    [shared, 'This mapping folder is read-only: make a working copy in More tools'],
                    [!dirty, 'Pick a code first'],
                    [invalid, 'A picked code is not an OPERA Cloud code: correct it first'],
                  ]) || 'Save the picked codes in the mapping'
                }
              >
                Save {listTitle(f.name)}
              </button>
              {dirty && <Pill tone="warn">not saved yet</Pill>}
            </div>
          )}
          <datalist id="n-todo-codes">
            {doc.cloud.map((c) => (
              <option key={c.code + (c.group ?? '')} value={c.code}>
                {c.description}
              </option>
            ))}
          </datalist>
        </div>
      )}
    </Fragment>
  )

  return (
    <>
      <div className="n-row">
        {!loaded ? (
          <Pill tone="idle">{reading}</Pill>
        ) : todo.length > 0 ? (
          <Pill tone="bad">
            {plural(codes, 'code')} in {plural(todo.length, 'list')} still need{codes === 1 ? 's' : ''} an OPERA Cloud code
          </Pill>
        ) : !props.m.folder ? (
          <Pill tone="idle">No export folder</Pill>
        ) : !exported ? (
          <Pill tone="warn">Export not read</Pill>
        ) : (
          <Pill tone="ok">Every code is mapped</Pill>
        )}
        {busy && loaded && <span className="n-dim">{reading}</span>}
        {props.check}
      </div>
      {errs.map((e, i) => (
        <div key={i} className="n-msg err">
          {e}
        </div>
      ))}
      {msg && <div className="n-msg ok">{msg}</div>}
      {loaded && !props.m.folder && (
        <div className="n-row">
          <span className="n-dim">Choose the export folder in Step 2, so this step can list the codes the export uses.</span>
          <button type="button" className="n-btn" onClick={props.onBack}>
            Go to Check files
          </button>
        </div>
      )}
      {shared && <div className="n-msg err">This mapping folder is read-only. Make a working copy in More tools.</div>}
      {todo.length > 0 && <section className="n-card n-todo">{todo.map((f) => line(f, <Pill tone="bad">{left(f)} to map</Pill>))}</section>}
      {quiet.length > 0 && (
        <details className="n-card n-todo">
          <summary className="n-todo-row">{plural(quiet.length, 'list')} with codes that go through without a mapping</summary>
          {quiet.map((f) => line(f, <Pill tone="idle">{need(f)?.unlisted} without a mapping</Pill>))}
        </details>
      )}
    </>
  )
}
