import { useEffect, useMemo, useState } from 'react'
import { App, errorText, failure, output, Result } from '../api'
import { mapping, ui } from '../wailsjs/go/models'
import { FolderPicker, Log, SubfolderBox } from '../components'
import ExportCodes, { ExportCode } from './ExportCodes'
import ResetMapping from './ResetMapping'
import AddNewCodes from './AddNewCodes'
import MappingByV5 from './MappingByV5'
import MappingByCloud from './MappingByCloud'
import { addMissingCloud, conflicts, Doc, rows } from './mappingModel'

interface Problem {
  code?: string
  file: string
  problem: string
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
export default function Mapping(props: { folder: string; setFolder: (f: string) => void }) {
  const [files, setFiles] = useState<ui.MappingFile[]>([])
  const [name, setName] = useState('')
  const [doc, setDoc] = useState<ui.MappingDoc>()
  const [draft, setDraft] = useState<Doc>()
  const [paths, setPaths] = useState<ui.Paths>()
  const [view, setViewState] = useState<View>(savedView())
  const [target, setTarget] = useState('')
  const [msg, setMsg] = useState<{ kind: string; text: string }>()
  const [check, setCheck] = useState<Result>()
  const [busy, setBusy] = useState(false)
  const [fileQ, setFileQ] = useState('')
  const [copyName, setCopyName] = useState('')
  const [cloudQ, setCloudQ] = useState('')
  const [exportOpen, setExportOpen] = useState(false)
  const [subfolders, setSubfolders] = useState(false)
  const [resetOpen, setResetOpen] = useState(false)
  const [addOpen, setAddOpen] = useState(false)
  const [exported, setExported] = useState<{
    folder: string
    files: Record<string, ExportCode[]>
  }>()
  const [needOnly, setNeedOnly] = useState(false)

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
    App.EnvStatus().then((s) => setCopyName('uat-' + (s.hotelId || 'hotel')))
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
      setMsg({ kind: 'ok', text: name + ' saved.' })
    } catch (e) {
      setMsg({ kind: 'err', text: errorText(e) })
    }
  }
  const runCheck = async (offline: boolean) => {
    setBusy(true)
    setCheck(undefined)
    try {
      setCheck(await App.CheckMapping(offline))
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
      if (name && !dirty) await open(name)
    } catch (e) {
      setMsg({ kind: 'err', text: errorText(e) })
    }
    setBusy(false)
  }

  // loadExport reads the V5 codes the export folder uses, for every mapping file at once.
  const loadExport = async () => {
    setBusy(true)
    try {
      const r = await App.ExportCodes(props.folder, subfolders)
      const files = output<Record<string, ExportCode[]>>(r)
      if (r.exitCode !== 0 || !files)
        setMsg({
          kind: 'err',
          text: 'Reading the export failed: ' + (failure(r) || r.log.join(' ')),
        })
      else {
        setExported({ folder: props.folder, files })
        setExportOpen(false)
      }
    } catch (e) {
      setMsg({ kind: 'err', text: errorText(e) })
    }
    setBusy(false)
  }
  const fileCodes = exported && name ? (exported.files[name] ?? []) : undefined

  // need tells, per mapping file, how many V5 codes of the loaded export it does not list:
  // unresolved ones go nowhere (a validation error), the others pass by the same code, as is or
  // the default only. A saved file lists a code exactly when it resolves explicitly; the open
  // file uses its draft, so the marks follow unsaved edits.
  const need = useMemo(() => {
    const m = new Map<string, { unlisted: number; unresolved: number; used: boolean }>()
    if (!exported) return m
    for (const f of files) {
      const codes = exported.files[f.name] ?? []
      const inDraft = f.name === name && draft ? new Set(draft.collection.flatMap((e) => e.v5)) : undefined
      let unlisted = 0
      let unresolved = 0
      for (const c of codes) {
        if (inDraft ? inDraft.has(c.code) : c.rule === 'explicit') continue
        unlisted++
        if (!c.cloud) unresolved++
      }
      m.set(f.name, { unlisted, unresolved, used: codes.length > 0 })
    }
    return m
  }, [exported, files, name, draft])
  const needCount = [...need.values()].filter((n) => n.unlisted > 0).length

  // afterReset reloads the list and, when it was reset, the open file (its draft is gone).
  const afterReset = async (names: string[], removed: number) => {
    setResetOpen(false)
    setFiles(await App.MappingFiles())
    if (name && names.includes(name)) {
      const d = await App.ReadMapping(name)
      setDoc(d)
      setDraft(structuredClone(d.doc))
    }
    setMsg({
      kind: 'ok',
      text: `${names.length} file${names.length === 1 ? '' : 's'} reset; ${removed} V5 code mappings removed.`,
    })
  }

  // afterAdd reloads the list and the open file when new export codes were added to it.
  const afterAdd = async (added: ui.NewCodes[]) => {
    setAddOpen(false)
    setFiles(await App.MappingFiles())
    if (name && added.some((f) => f.file === name)) {
      const d = await App.ReadMapping(name)
      setDoc(d)
      setDraft(structuredClone(d.doc))
    }
    const n = added.reduce((s, f) => s + f.codes.length, 0)
    setMsg({
      kind: 'ok',
      text: n
        ? `${n} new V5 codes added as is to ${added.length} file${added.length === 1 ? '' : 's'}: ${added.map((f) => f.file.replace(/\.json$/, '') + ' (' + f.codes.length + ')').join(', ')}.`
        : 'No new codes.',
    })
  }
  const openAdd = () => {
    if (dirty) {
      setMsg({
        kind: 'warn',
        text: `Save or discard the changes to ${name} first.`,
      })
      return
    }
    setAddOpen(true)
  }

  const stats = useMemo(() => {
    if (!draft) return undefined
    const rs = rows(draft)
    const known = new Set(doc?.cloud.map((c) => c.code))
    return {
      v5: new Set(rs.map((r) => r.v5)).size,
      cloud: draft.collection.length,
      conflicts: conflicts(draft).size,
      unknown: doc?.cloud.length ? draft.collection.filter((e) => !known.has(e.cloud)).length : 0,
    }
  }, [draft, doc])
  const used = useMemo(() => new Set(draft?.collection.map((e) => e.cloud)), [draft])
  const problems = (output<Problem[]>(check) ?? []).filter((p) => !name || p.file === name || !p.file)
  const readOnly = !!doc?.readOnly

  return (
    <>
      <h2>Mapping</h2>
      <p className="sub">
        Folder <span className="mono">{paths?.mapping}</span> (change it on the Connection screen). {readOnly && <span className="badge warn">shared folder: read-only</span>}
      </p>
      <div className="legend">
        <span className="code v5">V5</span> the code as it is in the OPERA V5 export
        <span className="arrow">→</span>
        <span className="code cloud">OPERA Cloud</span> the code it is sent as to OPERA Cloud. Many V5 codes may go to one OPERA Cloud code; a V5 code may go to only one.
      </div>
      {msg && <div className={'msg ' + msg.kind}>{msg.text}</div>}
      {(readOnly || (!doc && paths && /(^|[\\/])mapping[\\/]?$/.test(paths.mapping))) && (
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
        <button className="b primary" onClick={openAdd} disabled={busy} title="add every V5 code of an export that a mapping file lacks, as is">
          <span className="tag v5">V5</span> Add new codes from export…
        </button>
        <button className="b" onClick={() => runCheck(true)} disabled={busy}>
          Check offline
        </button>
        <button className="b" onClick={() => runCheck(false)} disabled={busy}>
          Check against the cloud
        </button>
        <button className="b" onClick={refresh} disabled={busy}>
          Load cloud lists
        </button>
        <button className="b" onClick={() => setExportOpen(!exportOpen)} disabled={busy} title="mark the mapping files that do not map every V5 code of an export">
          <span className="tag v5">V5</span> Load codes from export…
        </button>
        {busy && (
          <span className="sub" style={{ margin: 0 }}>
            working…
          </span>
        )}
      </div>
      {exportOpen && (
        <div className="bulk" style={{ marginBottom: 10 }}>
          <FolderPicker label="Export folder" value={props.folder} onChange={props.setFolder} />
          <div className="row" style={{ marginTop: 8 }}>
            <button className="b primary" onClick={loadExport} disabled={busy || !props.folder}>
              Read the V5 codes
            </button>
            <SubfolderBox screen="mapping" value={subfolders} onChange={setSubfolders} />
            <span className="sub" style={{ margin: 0 }}>
              Reads every XML file offline and lists, for each mapping file, the V5 codes it uses. Nothing is changed.
            </span>
          </div>
        </div>
      )}
      {check && (
        <div className="panel">
          <h3>
            Check {problems.length === 0 ? <span className="badge ok">no problems</span> : <span className="badge err">{problems.length} problems</span>}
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
                  {problems.map((p, i) => (
                    <tr key={i}>
                      <td className="mono">{p.file}</td>
                      <td className="mono">{p.code}</td>
                      <td>{p.problem}</td>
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
          readOnly={!!paths && /(^|[\\/])mapping[\\/]?$/.test(paths.mapping)}
          onClose={() => setAddOpen(false)}
          onDone={afterAdd}
        />
      )}
      {resetOpen && <ResetMapping files={files} readOnly={!!paths && /(^|[\\/])mapping[\\/]?$/.test(paths.mapping)} onClose={() => setResetOpen(false)} onDone={afterReset} />}
      <div className="mapping">
        <div className="panel files">
          <div className="row" style={{ marginBottom: 6 }}>
            <input className="grow" placeholder="Find a file" value={fileQ} onChange={(e) => setFileQ(e.target.value)} />
            <button className="b" style={{ whiteSpace: 'nowrap' }} onClick={() => setResetOpen(true)} disabled={!files.length} title="clear the mappings of chosen files">
              RESET MAPPING
            </button>
          </div>
          {exported && (
            <div className="sub" style={{ margin: '0 0 6px' }}>
              Export <span className="mono">{exported.folder}</span>:{' '}
              {needCount ? <b style={{ color: 'var(--warn)' }}>{needCount} files need mapping</b> : <span className="badge ok">every code mapped</span>}
              <label className="check" style={{ marginTop: 4 }}>
                <input type="checkbox" checked={needOnly} onChange={(e) => setNeedOnly(e.target.checked)} />
                only files with codes to map
              </label>
            </div>
          )}
          {files
            .filter((f) => !fileQ || f.name.toLowerCase().includes(fileQ.toLowerCase()))
            .filter((f) => !needOnly || (need.get(f.name)?.unlisted ?? 0) > 0)
            .map((f) => {
              const n = need.get(f.name)
              const mark = !n ? '' : n.unresolved > 0 ? ' need-err' : n.unlisted > 0 ? ' need-warn' : !n.used ? ' unused' : ''
              const why = !n
                ? ''
                : n.unresolved > 0
                  ? `; ${n.unresolved} V5 codes of the export go nowhere (validation errors)`
                  : n.unlisted > 0
                    ? `; ${n.unlisted} V5 codes of the export are not in this file (they pass by the same code, as is or the default only)`
                    : n.used
                      ? '; every V5 code of the export is mapped'
                      : '; the export uses no code of this file'
              return (
                <button key={f.name} className={(f.name === name ? 'active' : '') + mark} onClick={() => open(f.name)} title={`${f.v5Codes} V5 codes → ${f.cloudCodes} OPERA Cloud codes${why}`}>
                  <span>{f.name.replace(/\.json$/, '')}</span>
                  <small>
                    {n && n.unresolved > 0 && <span className="badge err">{n.unresolved} not mapped</span>}
                    {n && n.unresolved === 0 && n.unlisted > 0 && <span className="badge warn">{n.unlisted} not in file</span>} {f.conflicts > 0 && <span className="badge err">{f.conflicts}</span>}{' '}
                    {f.v5Codes}→{f.cloudCodes}
                  </small>
                </button>
              )
            })}
        </div>
        <div>
          {!draft && <div className="panel sub">Choose a mapping file. The numbers are V5 codes → OPERA Cloud codes.</div>}
          {draft && doc && stats && (
            <div className="panel">
              <div className="row" style={{ marginBottom: 10 }}>
                <h3 style={{ margin: 0 }}>{name}</h3>
                {dirty && <span className="badge warn">unsaved</span>}
                <span className="grow" />
                <button className="b" disabled={!dirty} onClick={() => (setDraft(structuredClone(doc.doc)), setMsg(undefined))}>
                  Discard
                </button>
                <button className="b primary" onClick={save} disabled={!dirty || readOnly}>
                  Save
                </button>
              </div>
              <div className="row" style={{ marginBottom: 10 }}>
                <button className="b" onClick={() => setExportOpen(!exportOpen)} disabled={busy}>
                  <span className="tag v5">V5</span> Load codes from export…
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
                    not in cloud list
                  </div>
                )}
              </div>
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
                  <span className="sub" style={{ margin: 0 }}>
                    OPERA Cloud code for an unmapped V5 code, used only when the setting useDefaultMappingValue is on
                  </span>
                </span>
                <span>Migrate as is</span>
                <label className="check">
                  <input
                    type="checkbox"
                    checked={draft.migrateAsIs}
                    disabled={readOnly}
                    onChange={(e) =>
                      change({
                        ...structuredClone(draft),
                        migrateAsIs: e.target.checked,
                      } as Doc)
                    }
                  />
                  <span className="sub" style={{ margin: 0 }}>
                    send an unmapped V5 code unchanged (as a cloud code with the same name)
                  </span>
                </label>
              </div>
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
              <datalist id="cloud-codes">
                {doc.cloud.map((c) => (
                  <option key={c.code + (c.group ?? '')} value={c.code}>
                    {c.description}
                  </option>
                ))}
              </datalist>
            </div>
          )}
          {draft && doc && (
            <div className="panel">
              <h3>OPERA Cloud list for this file {doc.cloud.length > 0 && <span className="sub">({doc.cloud.length} codes)</span>}</h3>
              {doc.cloud.length === 0 ? (
                <p className="sub" style={{ margin: 0 }}>
                  Not loaded. Press <b>Load codes from OPERA Cloud</b> to see the OPERA Cloud codes this file may use (some files have no cloud list).
                </p>
              ) : (
                <>
                  <input placeholder="Search the cloud list" value={cloudQ} onChange={(e) => setCloudQ(e.target.value)} style={{ marginBottom: 6 }} />
                  <span className="sub"> click a code to use it in "By V5 code"</span>
                  {(() => {
                    const missing = doc.cloud.filter((c) => !used.has(c.code)).length
                    return (
                      <button
                        className="b"
                        style={{ marginLeft: 10 }}
                        disabled={readOnly || missing === 0}
                        title="adds every OPERA Cloud code of the list that this file does not have yet, without V5 codes, to fill in By OPERA Cloud code"
                        onClick={() => {
                          const r = addMissingCloud(
                            draft,
                            doc.cloud.map((c) => c.code),
                          )
                          change(r.doc, `${r.added} OPERA Cloud codes added without V5 codes`)
                        }}
                      >
                        Add {missing} missing cloud codes
                      </button>
                    )
                  })()}
                  <div className="cloudlist mono">
                    {doc.cloud
                      .filter((c) => !cloudQ || (c.code + ' ' + c.description).toLowerCase().includes(cloudQ.toLowerCase()))
                      .map((c) => (
                        <div key={c.code + (c.group ?? '')} className={'pick' + (used.has(c.code) ? ' used' : '')} onClick={() => (setTarget(c.code), setView('v5'))}>
                          <span className="code cloud">{c.code}</span> {c.group ? '[' + c.group + '] ' : ''}
                          <span className="sub">{c.description}</span> {used.has(c.code) ? '✓ used' : ''}
                        </div>
                      ))}
                  </div>
                </>
              )}
            </div>
          )}
        </div>
      </div>
    </>
  )
}
