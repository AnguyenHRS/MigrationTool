import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { AI_DONE, App, askAI, errorText, failure, output, Result } from '../api'
import { mapping, ui } from '../wailsjs/go/models'
import { Log, Splitter, useStoredSize } from '../components'
import ExportCodes, { ExportCode } from './ExportCodes'
import ResetMapping from './ResetMapping'
import AddNewCodes from './AddNewCodes'
import ExcelImport from './ExcelImport'
import TemplateFiles from './TemplateFiles'
import MappingByV5 from './MappingByV5'
import MappingByCloud from './MappingByCloud'
import MappingPairs, { pairFile } from './MappingPairs'
import { conflicts, Doc, rows, setCloud } from './mappingModel'
import AISuggestions from './AISuggestions'
import { tools } from '../wailsjs/go/models'

interface Problem {
  code?: string
  file: string
  problem: string
  severity?: string // "error" or "warning" (an empty mapping file)
}
type View = 'v5' | 'cloud'

function savedView(): View {
  try {
    return localStorage.getItem('mappingView') === 'cloud' ? 'cloud' : 'v5'
  } catch {
    return 'v5'
  }
}

// Screen 3: the mapping files of the folder chosen on the Connection screen. Each line says which
// OPERA Cloud code a V5 code from the export is sent as. Two views of the same file: by V5 code
// (one row per V5 code, bulk changes) and by OPERA Cloud code (one row per cloud code with its
// count). Saving keeps the file's own format; the shared mapping/ folder is read-only.
// onCheck (new layout, phase 20c) gets each mapping check's result, for the Map step's summary.
export default function Mapping(props: { folder: string; setFolder: (f: string) => void; onCheck?: (r: Result) => void }) {
  const [files, setFiles] = useState<ui.MappingFile[]>([])
  const [name, setName] = useState('')
  const [doc, setDoc] = useState<ui.MappingDoc>()
  const [draft, setDraft] = useState<Doc>()
  const [paths, setPaths] = useState<ui.Paths>()
  // shared: the folder is the repository's shared mapping/ (read-only), as Go decides it. A
  // hotel's own hotels/<key>/mapping is not, although its name ends in "mapping" too.
  const [shared, setShared] = useState(false)
  const [view, setViewState] = useState<View>(savedView())
  const [target, setTarget] = useState('')
  const [msg, setMsg] = useState<{ kind: string; text: string }>()
  const [check, setCheck] = useState<Result>()
  const [busy, setBusy] = useState(false)
  const [fileQ, setFileQ] = useState('')
  // The file list shows 10 files at a time and scrolls for the rest (user, 2026-11-09). Rows
  // differ in height (a status line), so the box is cut at the top of the 11th row.
  const listRef = useRef<HTMLDivElement>(null)
  const [listMax, setListMax] = useState<number>()
  const [copyName, setCopyName] = useState('')
  const [subfolders, setSubfolders] = useState(false)
  const [resetOpen, setResetOpen] = useState(false)
  const [addOpen, setAddOpen] = useState(false)
  const [importPath, setImportPath] = useState('')
  const [templateOpen, setTemplateOpen] = useState(false)
  const [hotel, setHotel] = useState('hotel')
  const [exported, setExported] = useState<{
    folder: string
    files: Record<string, ExportCode[]>
  }>()
  const [needOnly, setNeedOnly] = useState(false)
  const [filesW, setFilesW] = useStoredSize('mappingFiles', 260, 180, 640)

  const setView = (v: View) => {
    setViewState(v)
    try {
      localStorage.setItem('mappingView', v)
    } catch {
      /* per-viewer convenience only */
    }
  }
  const loadFiles = async () => {
    setPaths(await App.Paths())
    setFiles(await App.MappingFiles())
  }
  useEffect(() => {
    loadFiles().catch((e) => setMsg({ kind: 'err', text: errorText(e) }))
    App.EnvStatus().then((s) => (setCopyName('uat-' + (s.hotelId || 'hotel')), setHotel(s.hotelId || 'hotel')))
  }, [])
  // makeCopy copies the shared folder into runs/mapping-<name> and continues there.
  const makeCopy = async () => {
    try {
      const p = await App.CopyMapping(copyName)
      setPaths(p)
      setFiles(await App.MappingFiles())
      if (name) {
        const d = await App.ReadMapping(name)
        setDoc(d)
        setDraft(structuredClone(d.doc))
      }
      setMsg({
        kind: 'ok',
        text: 'Working copy made in ' + p.mapping + '. You can edit and save now.',
      })
    } catch (e) {
      setMsg({ kind: 'err', text: errorText(e) })
    }
  }

  const dirty = !!draft && !!doc && JSON.stringify(draft) !== JSON.stringify(doc.doc)
  const open = async (n: string) => {
    if (dirty && !confirm('Discard the unsaved changes to ' + name + '?')) return
    try {
      const d = await App.ReadMapping(n)
      setName(n)
      setDoc(d)
      setDraft(structuredClone(d.doc))
      setTarget('')
      setMsg(undefined)
    } catch (e) {
      setMsg({ kind: 'err', text: errorText(e) })
    }
  }
  const change = (d: Doc, note?: string) => {
    setDraft(d)
    if (note) setMsg({ kind: 'warn', text: note + ' (not saved yet)' })
  }
  const save = async () => {
    if (!draft) return
    try {
      const d = await App.SaveMapping(name, draft as mapping.Doc)
      setDoc(d)
      setDraft(structuredClone(d.doc))
      setFiles(await App.MappingFiles())
      // The export marks hold each code's rule from when the export was read: without a reload,
      // the saved codes count as going nowhere again as soon as another file is opened.
      if (exported) await loadExport()
      setMsg({ kind: 'ok', text: name + ' saved.' + (d.note ? ' ' + d.note + '.' : '') })
    } catch (e) {
      setMsg({ kind: 'err', text: errorText(e) })
    }
  }
  const runCheck = async (offline: boolean) => {
    setBusy(true)
    setCheck(undefined)
    try {
      const r = await App.CheckMapping(offline)
      setCheck(r)
      props.onCheck?.(r)
    } catch (e) {
      setMsg({ kind: 'err', text: errorText(e) })
    }
    setBusy(false)
  }
  const refresh = async () => {
    setBusy(true)
    try {
      const r = await App.RefreshCatalogue()
      setMsg(
        r.exitCode === 0
          ? { kind: 'ok', text: 'Cloud lists loaded.' }
          : {
              kind: 'err',
              text: 'Loading the cloud lists failed: ' + (failure(r) || r.log.join(' ')),
            },
      )
      await loadFiles()
      if (exported) await loadExport() // "same code" depends on the cloud lists
      if (name && !dirty) await open(name)
    } catch (e) {
      setMsg({ kind: 'err', text: errorText(e) })
    }
    setBusy(false)
  }

  // loadExport reads the V5 codes the export folder uses, for every mapping file at once (the
  // sidebar marks, the export list, the pairs). It returns the problem, "" when loaded.
  const loadExport = async (): Promise<string> => {
    setBusy(true)
    let problem = ''
    try {
      const r = await App.ExportCodes(props.folder, subfolders)
      const files = output<Record<string, ExportCode[]>>(r)
      if (r.exitCode !== 0 || !files) problem = 'Reading the XML files failed: ' + (failure(r) || r.log.join(' '))
      else setExported({ folder: props.folder, files })
    } catch (e) {
      problem = errorText(e)
    }
    setBusy(false)
    return problem
  }
  const fileCodes = exported && name ? (exported.files[name] ?? []) : undefined

  // The assistant's mapping suggestions (phase 10b), reloaded after each answer.
  const [proposals, setProposals] = useState<tools.Proposal[]>([])
  useEffect(() => {
    const load = () =>
      App.AIProposals()
        .then(setProposals)
        .catch(() => undefined)
    load()
    window.addEventListener(AI_DONE, load)
    return () => window.removeEventListener(AI_DONE, load)
  }, [paths?.mapping])
  useEffect(() => {
    App.MappingShared()
      .then(setShared)
      .catch(() => setShared(false))
  }, [paths?.mapping])
  const fileProposals = proposals.filter((p) => p.file === name)
  const acceptProposals = async (list: tools.Proposal[]) => {
    if (!draft) return
    let d = draft
    for (const p of list) d = setCloud(d, [p.v5], p.cloud)
    change(d, `${list.length} AI suggestion${list.length === 1 ? '' : 's'} accepted`)
    setProposals(
      await App.AIRemoveProposals(
        name,
        list.map((p) => p.v5),
      ),
    )
  }
  const rejectProposals = async (list: tools.Proposal[]) =>
    setProposals(
      await App.AIRemoveProposals(
        name,
        list.map((p) => p.v5),
      ),
    )
  // suggestWithAI hands the open file to the assistant.
  const suggestWithAI = () =>
    askAI(
      [
        `Suggest OPERA Cloud codes for the mapping file ${name}: the V5 codes that go nowhere or whose OPERA Cloud code is Not found in the cloud list` +
          (exported ? `, using the codes the export ${exported.folder} uses (export_codes)` : '') +
          '.',
        'Read the file (read_mapping) and its cloud list with descriptions (cloud_list), and call propose_mapping once for each code you can match, with a one-line reason. Then list the codes you could not match.',
      ].join(' '),
    )

  // need tells, per mapping file, how many V5 codes of the loaded export it does not list:
  // unresolved ones go nowhere (a validation error), the others pass only as is or by the default.
  // A code with the same name in OPERA Cloud is not counted. A saved file lists a code exactly when it resolves explicitly; the open
  // file uses its draft, so the marks follow unsaved edits.
  const need = useMemo(() => {
    const m = new Map<string, { unlisted: number; unresolved: number; used: boolean }>()
    if (!exported) return m
    for (const f of files) {
      if (f.optional) continue // its codes need no mapping (preference pairs are exceptions)
      const codes = exported.files[f.name] ?? []
      const inDraft = f.name === name && draft ? new Set(draft.collection.flatMap((e) => e.v5)) : undefined
      let unlisted = 0
      let unresolved = 0
      for (const c of codes) {
        // A code that exists in OPERA Cloud under the same name goes through as it is: no mark.
        if (inDraft ? inDraft.has(c.code) : c.rule === 'explicit') continue
        if (c.rule === 'sameCode') continue
        unlisted++
        if (!c.cloud) unresolved++
      }
      m.set(f.name, { unlisted, unresolved, used: codes.length > 0 })
    }
    return m
  }, [exported, files, name, draft])

  // notInCloud counts a file's OPERA Cloud codes that have V5 codes but are missing from the cloud
  // list (validation errors), from the catalogue snapshot; the open file follows its draft.
  const notInCloud = (f: ui.MappingFile) => {
    if (f.name === name && draft && doc?.cloud.length) {
      const known = new Set(doc.cloud.map((c) => c.code))
      return draft.collection.filter((e) => e.cloud.trim() && e.v5.length > 0 && !known.has(e.cloud)).length
    }
    return f.cloudChecked ? f.notInCloud : 0
  }
  // found is the Y of the list's X→Y: the file's OPERA Cloud codes that are in the cloud list (a
  // Not found code is no OPERA Cloud code); the open file follows its draft.
  const found = (f: ui.MappingFile) => {
    if (f.name === name && draft && doc?.cloud.length) {
      const known = new Set(doc.cloud.map((c) => c.code))
      return draft.collection.filter((e) => known.has(e.cloud)).length
    }
    return f.cloudFound ?? f.cloudCodes
  }
  const aiCount = (file: string) => proposals.filter((p) => p.file === file).length
  // toMap is what a file must map before validation passes: its OPERA Cloud codes that are not
  // found plus the export's V5 codes that go nowhere (one status for both).
  const toMap = (f: ui.MappingFile) => notInCloud(f) + (need.get(f.name)?.unresolved ?? 0)
  const errFiles = files.filter((f) => toMap(f) > 0).length
  const warnFiles = files.filter((f) => toMap(f) === 0 && (need.get(f.name)?.unlisted ?? 0) > 0).length
  const listed = files
    .filter((f) => !fileQ || f.name.toLowerCase().includes(fileQ.toLowerCase()))
    .filter((f) => !needOnly || (need.get(f.name)?.unlisted ?? 0) > 0 || notInCloud(f) > 0)
  useLayoutEffect(() => {
    const rows = listRef.current?.children
    setListMax(rows && rows.length > 10 ? (rows[10] as HTMLElement).offsetTop : undefined)
  })

  // afterReset reloads the list and, when it was reset, the open file (its draft is gone).
  const afterReset = async (names: string[], removed: number) => {
    setResetOpen(false)
    setFiles(await App.MappingFiles())
    if (name && names.includes(name)) {
      const d = await App.ReadMapping(name)
      setDoc(d)
      setDraft(structuredClone(d.doc))
    }
    if (exported) await loadExport() // the removed codes go nowhere now
    setMsg({
      kind: 'ok',
      text: `${names.length} file${names.length === 1 ? '' : 's'} reset; ${removed} V5 code mappings removed.`,
    })
  }

  // afterAdd reloads the list and the open file when new export codes were added to it.
  const afterAdd = async (added: ui.NewCodes[]) => {
    setAddOpen(false)
    setFiles(await App.MappingFiles())
    await loadExport() // the added codes resolve now: refresh the marks
    if (name && added.some((f) => f.file === name)) {
      const d = await App.ReadMapping(name)
      setDoc(d)
      setDraft(structuredClone(d.doc))
    }
    const n = added.reduce((s, f) => s + f.codes.length, 0)
    setMsg({
      kind: 'ok',
      text: n
        ? `${n} V5 codes mapped as the same code in ${added.length} file${added.length === 1 ? '' : 's'}: ${added.map((f) => f.file.replace(/\.json$/, '') + ' (' + f.codes.length + ')').join(', ')}.`
        : 'No new codes.',
    })
  }

  // createTemplate writes the mapping files (and the loaded export's codes) into an Excel template.
  const createTemplate = async (names: string[]) => {
    setTemplateOpen(false)
    try {
      const path = await App.SaveFile('Create mapping template', `oxi2ohip-mapping-${hotel}-${new Date().toISOString().slice(0, 10)}.xlsm`)
      if (!path) return
      setBusy(true)
      const written = await App.CreateMappingTemplate(path, names, exported?.folder ?? '', subfolders)
      setMsg({
        kind: 'ok',
        text:
          `Mapping template written: ${written}. In Excel, enable macros, fill "Mapped to" and click Check mapping; then Import mapping Excel here.` +
          (exported ? '' : ' (No export loaded: only the codes already in the mapping files are listed.)'),
      })
    } catch (e) {
      setMsg({ kind: 'err', text: errorText(e) })
    }
    setBusy(false)
  }
  const importExcel = async () => {
    try {
      const path = await App.OpenFile('Import mapping Excel', 'excel')
      if (path) setImportPath(path)
    } catch (e) {
      setMsg({ kind: 'err', text: errorText(e) })
    }
  }
  // afterImport reloads the list, the open file and the export marks.
  const afterImport = async (r: ui.ImportResult) => {
    setImportPath('')
    setFiles(await App.MappingFiles())
    if (name) {
      const d = await App.ReadMapping(name)
      setDoc(d)
      setDraft(structuredClone(d.doc))
    }
    if (exported) await loadExport()
    const n = r.changes.reduce((s, c) => s + c.added + c.changed, 0)
    setMsg({
      kind: 'ok',
      text: `Imported ${n} V5 code${n === 1 ? '' : 's'} into ${r.changes.length} file${r.changes.length === 1 ? '' : 's'}` + (r.problems.length ? `; ${r.problems.length} cells not imported.` : '.'),
    })
  }

  const stats = useMemo(() => {
    if (!draft) return undefined
    const rs = rows(draft)
    const known = new Set(doc?.cloud.map((c) => c.code))
    const unknown = doc?.cloud.length ? draft.collection.filter((e) => !known.has(e.cloud)).length : 0
    return {
      v5: new Set(rs.map((r) => r.v5)).size,
      cloud: draft.collection.length - unknown, // a Not found code is no OPERA Cloud code
      conflicts: conflicts(draft).size,
      unknown,
    }
  }, [draft, doc])
  const problems = (output<Problem[]>(check) ?? []).filter((p) => !name || p.file === name || !p.file)
  // A warning (an empty mapping file) stops nothing; it is listed after the errors, greyed.
  const warnings = problems.filter((p) => p.severity === 'warning')
  const errors = problems.filter((p) => p.severity !== 'warning')
  const readOnly = !!doc?.readOnly
  // Disable (migrateAsIs) greys the file's mapping out; the exception files (pairs, ToGroup) take
  // explicit entries only, so it does not apply to them.
  const canDisable = !files.find((f) => f.name === name)?.optional
  const disabled = canDisable && !!draft?.migrateAsIs

  return (
    <>
      <div className="row" style={{ alignItems: 'center' }}>
        <h2 className="grow">Mapping</h2>
        <button
          className="b"
          onClick={() => setTemplateOpen(true)}
          disabled={busy}
          title="write the chosen mapping files into an Excel template (.xlsm with a Check mapping macro) for the hotel to fill"
        >
          Create mapping template…
        </button>
        <button className="b" onClick={importExcel} disabled={busy} title="read a filled mapping template back into the mapping files (preview first)">
          Import mapping Excel…
        </button>
      </div>
      <p className="sub">
        Folder <span className="mono">{paths?.mapping}</span> (the hotel's mapping folder). {readOnly && <span className="badge warn">shared folder: read-only</span>}
      </p>
      {msg && <div className={'msg ' + msg.kind}>{msg.text}</div>}
      {(readOnly || (!doc && shared)) && (
        <div className="msg warn">
          <div>
            This is the shared <b>mapping/</b> folder, which the tool never changes. Make a working copy to edit (all files are copied as they are).
          </div>
          <div className="row" style={{ marginTop: 8 }}>
            <span className="mono">runs/mapping-</span>
            <input className="mono" value={copyName} onChange={(e) => setCopyName(e.target.value)} style={{ width: 160 }} />
            <button className="b primary" onClick={makeCopy} disabled={!copyName.trim()}>
              Make a working copy
            </button>
          </div>
        </div>
      )}
      <div className="row" style={{ marginBottom: 12 }}>
        <button
          className="b primary"
          onClick={() => setAddOpen(true)}
          disabled={busy}
          title="read the V5 codes of an export's XML files: mark what needs mapping, and optionally map the new ones as is"
        >
          <span className="tag v5">V5</span> Load V5 codes from export…
        </button>
        <button className="b" onClick={() => runCheck(false)} disabled={busy} title="checks every mapping file against the OPERA Cloud lists (live)">
          Validate
        </button>
        <button className="b" onClick={refresh} disabled={busy}>
          Load cloud lists
        </button>
        {busy && (
          <span className="sub" style={{ margin: 0 }}>
            working…
          </span>
        )}
      </div>
      {check && (
        <div className="panel">
          <h3>
            Check {problems.length === 0 && <span className="badge ok">no problems</span>}
            {errors.length > 0 && <span className="badge err">{errors.length} problem{errors.length === 1 ? '' : 's'}</span>}{' '}
            {warnings.length > 0 && <span className="badge warn">{warnings.length} warning{warnings.length === 1 ? '' : 's'}</span>}
            {name && <span className="sub"> (in {name})</span>}
          </h3>
          {failure(check) && <div className="msg err">The check could not run: {failure(check)}</div>}
          {problems.length > 0 && (
            <div className="tablewrap">
              <table>
                <thead>
                  <tr>
                    <th>File</th>
                    <th>Code</th>
                    <th>Problem</th>
                  </tr>
                </thead>
                <tbody>
                  {[...errors, ...warnings].map((p, i) => (
                    <tr key={i} style={p.severity === 'warning' ? { color: 'var(--muted)' } : undefined}>
                      <td className="mono">{p.file}</td>
                      <td className="mono">{p.code}</td>
                      <td>{p.severity === 'warning' ? 'Warning: ' + p.problem : p.problem}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          <Log lines={check.log.filter((l) => !failure(check) || l !== failure(check))} />
        </div>
      )}

      {addOpen && (
        <AddNewCodes
          subfolders={subfolders}
          setSubfolders={setSubfolders}
          folder={props.folder}
          setFolder={props.setFolder}
          readOnly={shared}
          onLoad={loadExport}
          unsaved={dirty ? name : ''}
          onClose={() => setAddOpen(false)}
          onDone={afterAdd}
        />
      )}
      {templateOpen && <TemplateFiles files={files} exportFolder={exported?.folder ?? ''} onClose={() => setTemplateOpen(false)} onCreate={createTemplate} />}
      {importPath && (
        <ExcelImport path={importPath} readOnly={shared} unsaved={dirty ? name : ''} onClose={() => setImportPath('')} onDone={afterImport} />
      )}
      {resetOpen && (
        <ResetMapping files={files.filter((f) => !f.missing)} readOnly={shared} onClose={() => setResetOpen(false)} onDone={afterReset} />
      )}
      <div className="mapping" style={{ gridTemplateColumns: `${filesW}px 6px minmax(0, 1fr)` }}>
        <div className="panel files">
          <div className="row" style={{ marginBottom: 6 }}>
            <input className="grow" placeholder="Find a file" value={fileQ} onChange={(e) => setFileQ(e.target.value)} />
            <button className="b danger" style={{ whiteSpace: 'nowrap' }} onClick={() => setResetOpen(true)} disabled={!files.length} title="clear the mappings of chosen files">
              RESET MAPPING
            </button>
          </div>
          {/* Kept while "Needs mapping only" is ticked: mapping the last file hid this header with the
              box still ticked, which left the list empty with no way to untick it. */}
          {(exported || errFiles > 0 || needOnly) && (
            <div
              className="sub"
              style={{ margin: '0 0 6px' }}
              title={warnFiles ? `+ ${warnFiles} file${warnFiles === 1 ? '' : 's'} with export codes that pass only by the default or because the file is disabled` : undefined}
            >
              {errFiles > 0 ? (
                <b style={{ color: 'var(--error)' }}>
                  {errFiles} file{errFiles === 1 ? '' : 's'} need mapping
                </b>
              ) : (
                <span className="badge ok">every code mapped</span>
              )}
              {exported && (
                <>
                  {' '}
                  · export <span className="mono">{exported.folder}</span>
                </>
              )}
              <label className="check" style={{ marginTop: 4 }} title="files with V5 codes that go nowhere, or with OPERA Cloud codes not found">
                <input type="checkbox" checked={needOnly} onChange={(e) => setNeedOnly(e.target.checked)} />
                Needs mapping only
              </label>
            </div>
          )}
          {listed.length === 0 && files.length > 0 && (
            <p className="sub" style={{ margin: '6px 0' }}>
              {needOnly ? 'No file needs mapping.' : 'No file matches.'}{' '}
              <button className="b" onClick={() => (setNeedOnly(false), setFileQ(''))}>
                Show all files
              </button>
            </p>
          )}
          <div ref={listRef} className="filelist" style={{ maxHeight: listMax }}>
          {listed.map((f) => {
              const n = need.get(f.name)
              const missing = notInCloud(f)
              const errs = toMap(f)
              const mark = errs > 0 ? ' need-err' : !n ? '' : n.unlisted > 0 ? ' need-warn' : !n.used ? ' unused' : ''
              const detail = [
                missing > 0 ? `${missing} OPERA Cloud code${missing === 1 ? '' : 's'} Not found` : '',
                n && n.unresolved > 0 ? `${n.unresolved} V5 code${n.unresolved === 1 ? '' : 's'} of the export go nowhere` : '',
              ]
                .filter(Boolean)
                .join(', ')
              const why =
                (missing > 0 ? `; ${missing} OPERA Cloud codes of this file are not in the OPERA Cloud list (validation errors)` : '') +
                (!n
                  ? ''
                  : n.unresolved > 0
                    ? `; ${n.unresolved} V5 codes of the export go nowhere (validation errors)`
                    : n.unlisted > 0
                      ? `; ${n.unlisted} V5 codes of the export are not in this file (they pass only by the default value or because the file is disabled)`
                      : n.used
                        ? '; every V5 code of the export is mapped'
                        : '; the export uses no code of this file')
              return (
                <button
                  key={f.name}
                  className={'filerow' + (f.name === name ? ' active' : '') + mark}
                  onClick={() => open(f.name)}
                  title={`${f.v5Codes} V5 codes → ${found(f)} OPERA Cloud codes found in the cloud list${why}`}
                >
                  <span className="line">
                    <span>
                      {f.name.replace(/\.json$/, '')} {f.missing && <span className="badge">new</span>}
                    </span>
                    <small>
                      {f.conflicts > 0 && <span className="badge err">{f.conflicts}</span>} {f.v5Codes}→{found(f)}
                    </small>
                  </span>
                  {(errs > 0 || (n && n.unlisted > 0) || aiCount(f.name) > 0) && (
                    <span className="status">
                      {errs > 0 && (
                        <span className="badge err" title={detail}>
                          {errs} need mapping
                        </span>
                      )}{' '}
                      {n && n.unresolved === 0 && n.unlisted > 0 && <span className="badge warn">{n.unlisted} not in file</span>}{' '}
                      {aiCount(f.name) > 0 && <span className="badge ai">✦ {aiCount(f.name)} AI</span>}
                    </span>
                  )}
                </button>
              )
            })}
          </div>
        </div>
        <Splitter value={filesW} onChange={setFilesW} def={260} panel="before" label="Resize the file list" />
        <div style={{ minWidth: 0 }}>
          {!draft && <div className="panel sub">Choose a mapping file. The numbers are V5 codes → OPERA Cloud codes.</div>}
          {draft && doc && stats && (
            <div className="panel">
              <div className="row" style={{ marginBottom: 10 }}>
                <h3 style={{ margin: 0 }}>{name}</h3>
                {canDisable && (
                  <label className="check" title="the mapping of this file is not used in parse: each V5 code is sent to OPERA Cloud unchanged (migrateAsIs)">
                    <input type="checkbox" checked={draft.migrateAsIs} disabled={readOnly} onChange={(e) => change({ ...structuredClone(draft), migrateAsIs: e.target.checked } as Doc)} />
                    Disable
                  </label>
                )}
                {dirty && <span className="badge warn">unsaved</span>}
                <span className="grow" />
                <button className="b" onClick={suggestWithAI} disabled={readOnly} title="ask the AI assistant to suggest OPERA Cloud codes for this file's codes that go nowhere or are Not found">
                  ✦ Suggest with AI
                </button>
                <button className="b" disabled={!dirty} onClick={() => (setDraft(structuredClone(doc.doc)), setMsg(undefined))}>
                  Discard
                </button>
                <button className="b primary" onClick={save} disabled={!dirty || readOnly}>
                  Save
                </button>
              </div>
              <div className="row" style={{ marginBottom: 10 }}>
                <button className="b" onClick={() => setAddOpen(true)} disabled={busy}>
                  <span className="tag v5">V5</span> Load V5 codes from export…
                </button>
                <button className="b" onClick={refresh} disabled={busy}>
                  <span className="tag cloud">OPERA Cloud</span> Load codes from OPERA Cloud
                </button>
                {exported && (
                  <span className="sub" style={{ margin: 0 }}>
                    export loaded: <span className="mono">{exported.folder}</span>
                  </span>
                )}
              </div>
              {disabled && <div className="msg warn">Disabled: the mapping below is not used in parse; each V5 code is sent to OPERA Cloud as it is. Untick Disable to edit it.</div>}
              <div className={disabled ? 'mapdisabled' : undefined}>
                <div className="counts">
                  <div>
                    <b>{stats.v5}</b>V5 codes
                  </div>
                  <div>
                    <b>{stats.cloud}</b>OPERA Cloud codes
                  </div>
                  <div>
                    <b
                      style={{
                        color: stats.conflicts ? 'var(--error)' : undefined,
                      }}
                    >
                      {stats.conflicts}
                    </b>
                    conflicts
                  </div>
                  {doc.cloud.length > 0 && (
                    <div>
                      <b
                        style={{
                          color: stats.unknown ? 'var(--warn)' : undefined,
                        }}
                      >
                        {stats.unknown}
                      </b>
                      Not found
                    </div>
                  )}
                </div>
                {name === pairFile ? (
                  <MappingPairs draft={draft} cloud={doc.cloud} readOnly={readOnly} onChange={change} exported={exported?.files} />
                ) : (
                  <>
                    {['HotelPreferencesMapping.json', 'HotelPreferencesGroupMapping.json', 'HotelPreferencesToGroupMapping.json'].includes(name) && (
                      <div className="msg">
                        A V5 preference that must go to another group than its V5 type gives:{' '}
                        <button className="b" onClick={() => open(pairFile)}>
                          HotelPreferencesPairMapping
                        </button>
                      </div>
                    )}
                    <div className="grid2" style={{ marginBottom: 14 }}>
                      <span>Default value</span>
                      <span className="row">
                        <input
                          className="mono"
                          value={draft.defaultValue}
                          disabled={readOnly}
                          onChange={(e) =>
                            change({
                              ...structuredClone(draft),
                              defaultValue: e.target.value,
                            } as Doc)
                          }
                        />
                      </span>
                    </div>
                    <AISuggestions
                      proposals={fileProposals}
                      current={new Map(draft.collection.flatMap((e) => e.v5.map((v) => [v, e.cloud] as [string, string])))}
                      known={new Set(doc.cloud.map((c) => c.code))}
                      readOnly={readOnly}
                      onAccept={acceptProposals}
                      onReject={rejectProposals}
                    />
                    {fileCodes && exported && (
                      <ExportCodes
                        codes={fileCodes}
                        folder={exported.folder}
                        draft={draft}
                        readOnly={readOnly}
                        target={target}
                        setTarget={setTarget}
                        onChange={change}
                        catalogueLoaded={doc.cloud.length > 0}
                        known={new Set(doc.cloud.map((c) => c.code))}
                      />
                    )}
                    <div className="tabs">
                      <button className={view === 'v5' ? 'active' : ''} onClick={() => setView('v5')}>
                        By V5 code ({stats.v5})
                      </button>
                      <button className={view === 'cloud' ? 'active' : ''} onClick={() => setView('cloud')}>
                        By OPERA Cloud code ({stats.cloud})
                      </button>
                    </div>
                    {view === 'v5' ? (
                      <MappingByV5 draft={draft} cloud={doc.cloud} readOnly={readOnly} target={target} setTarget={setTarget} onChange={change} inExport={fileCodes} />
                    ) : (
                      <MappingByCloud draft={draft} cloud={doc.cloud} readOnly={readOnly} onChange={change} inExport={fileCodes} />
                    )}
                  </>
                )}
              </div>
              <datalist id="cloud-codes">
                {doc.cloud.map((c) => (
                  <option key={c.code + (c.group ?? '')} value={c.code}>
                    {c.description}
                  </option>
                ))}
              </datalist>
            </div>
          )}
        </div>
      </div>
    </>
  )
}
