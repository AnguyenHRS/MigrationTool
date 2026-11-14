// Step 3 Map (phase 20j, decisions.md 2026-11-10): the simple view on top (MapTodo: only what is
// left to map), and the whole Mapping screen under More tools, so every part still works (by V5,
// by cloud, pairs, new codes, codes from the export, Excel out and back, AI suggestions, reset,
// copy, templates, load cloud lists). The step owns the mapping check; its result feeds the
// step bar.
// Phase 23e (user, 2026-11-13): the check no longer starts by itself. When the step opens and no
// check holds for the mapping as it is, a pop-up asks Start or Ignore, with "Load the lists from
// OPERA Cloud first" (saved per hotel). Ignore leaves "Not checked" and the button Check the
// mapping. A check without an error is kept by Go with the Post gate's fingerprint, so unchanged
// files and mapping keep it ("Checked before, files unchanged") and Review stays open. After a
// save nothing runs and no pop-up shows (user, 2026-11-14).
import { useEffect, useState } from 'react'
import { App, errorText, failure, output, Result } from '../../api'
import Mapping from '../../screens/Mapping'
import type { Problem } from '../../screens/mappingModel'
import { Pill, StepHead } from '../parts'
import MapTodo from './MapTodo'
import type { Migration } from './migration'

const isWarning = (p: Problem) => p.severity === 'warning'
const plural = (n: number, word: string) => `${n} ${word}${n === 1 ? '' : 's'}`

// mapNote sums up the last mapping check. A warning stops nothing (no check gives one today):
// the step is done when the check ran without an error.
// A check of this session counts only for the mapping state it ran on; without one, the check
// Go keeps for unchanged files and mapping (23e).
export function mapNote(m: Migration): { tone: 'ok' | 'warn' | 'bad' | 'idle'; text: string; done: boolean; problems: Problem[] } {
  const r = m.mapCheck && m.mapHeld && m.mapCheckKey === m.mapHeld.key ? m.mapCheck : undefined
  if (!r && m.mapHeld?.held) return { tone: 'ok', text: 'Checked before, files unchanged', done: true, problems: [] }
  if (!r) return { tone: 'idle', text: 'Not checked', done: false, problems: [] }
  if (failure(r)) return { tone: 'bad', text: 'Check failed', done: false, problems: [] }
  const problems = output<Problem[]>(r) ?? []
  const warnings = problems.filter(isWarning).length
  const errors = problems.length - warnings
  if (errors) return { tone: 'bad', text: plural(errors, 'problem') + (warnings ? ', ' + plural(warnings, 'warning') : ''), done: false, problems }
  if (warnings) return { tone: 'warn', text: plural(warnings, 'warning'), done: true, problems }
  return { tone: 'ok', text: 'Mapping OK', done: true, problems }
}

export default function MapStep(props: { m: Migration; active: boolean; onBack: () => void; onNext: () => void }) {
  const note = mapNote(props.m)
  const [open, setOpen] = useState(false)
  // More tools stays mounted once opened, so its unsaved changes survive closing it.
  const [more, setMore] = useState(false)
  const [moreOpened, setMoreOpened] = useState(false)
  const showMore = (on: boolean) => (setMore(on), on && setMoreOpened(true))
  // Each view tells the other when it changed a mapping file.
  const [todoKey, setTodoKey] = useState(0)
  const [toolsKey, setToolsKey] = useState(0)
  const [unsaved, setUnsaved] = useState('')
  const m = props.m
  // The mapping check (23e): asked by the pop-up, or the button Check the mapping.
  const [loadLists, setLoadLists] = useState(false)
  const [checking, setChecking] = useState(false)
  const [checkErr, setCheckErr] = useState('')
  // The mapping states the pop-up was answered for (Ignore) or must not ask for (a save).
  const [answered, setAnswered] = useState<string[]>([])
  useEffect(() => m.setRunning('the mapping check', checking), [checking])
  useEffect(() => {
    App.MapLoadLists()
      .then(setLoadLists)
      .catch(() => setLoadLists(false))
  }, [m.folder])
  useEffect(() => {
    if (props.active) m.refreshMapHeld()
  }, [props.active])
  const tick = (on: boolean) => {
    setLoadLists(on)
    App.SetMapLoadLists(on).catch(() => undefined)
  }
  const runCheck = async () => {
    setChecking(true)
    setCheckErr('')
    try {
      if (loadLists) {
        const l: Result = await App.RefreshCatalogue()
        if (l.exitCode !== 0) setCheckErr('Loading the OPERA Cloud lists failed: ' + (failure(l) || l.log.join(' ')) + '. The check used the lists read before.')
      }
      const r = await App.CheckMapping(false)
      const st = await m.refreshMapHeld()
      m.setMapCheck(r)
      m.setMapCheckKey(st?.key ?? '')
      setTodoKey((k) => k + 1) // the to-do reads the lists again
    } catch (e) {
      setCheckErr(errorText(e))
    } finally {
      setChecking(false)
    }
  }
  // A save changes the mapping: nothing runs and no pop-up shows for the new state (user,
  // 2026-11-14); the pill says Not checked and the button stays.
  const saved = async () => {
    const st = await m.refreshMapHeld()
    if (st?.key) setAnswered((a) => [...a, st.key])
  }
  const fresh = !!m.mapCheck && !!m.mapHeld && m.mapCheckKey === m.mapHeld.key
  const ask = props.active && !!m.folder && !m.running && !checking && !!m.mapHeld && !!m.mapHeld.key && !m.mapHeld.held && !fresh && !answered.includes(m.mapHeld.key)
  // Errors first, then warnings; each in the check's order (file, code).
  const list = [...note.problems.filter((p) => !isWarning(p)), ...note.problems.filter(isWarning)]
  const errors = list.filter((p) => !isWarning(p)).length
  const left = [errors ? plural(errors, 'problem') + ' left; Review opens when the mapping check has no error' : '', unsaved ? 'codes picked in ' + unsaved + ' are not saved' : '']
    .filter(Boolean)
    .join('; ')
  return (
    <>
      <StepHead
        title="Map the codes"
        hint="The lists below hold the V5 codes of the export that still need an OPERA Cloud code. Open a list, pick the codes, save. The mapping check (read-only) is asked for when the step opens, or started with Check the mapping; a check without an error stays while the files and the mapping do not change. An empty mapping file is fine: its codes go by the same code in OPERA Cloud. More tools holds Excel for the hotel, every mapping file and the AI suggestions."
        note={left}
        back={{ label: 'Back: Check the files again', title: 'Step 2: check the files again with the new mapping', onClick: props.onBack, step: 1 }}
        next={{ label: 'Next: Review', title: 'Step 4: the dry run', onClick: props.onNext, step: 3 }}
      />
      <MapTodo
        m={props.m}
        active={props.active}
        reloadKey={todoKey}
        onSaved={() => (setToolsKey((k) => k + 1), saved())}
        onMore={() => showMore(true)}
        onBack={props.onBack}
        onDirty={setUnsaved}
        check={
          <>
            <span className="n-dim">Mapping check:</span>
            {list.length ? (
              <button type="button" className={'n-pill ' + note.tone} aria-expanded={open} onClick={() => setOpen(!open)} title={open ? 'Hide the list' : 'Show the list'}>
                {note.text} {open ? '▴' : '▾'}
              </button>
            ) : (
              <Pill tone={note.tone}>{checking ? 'Checking…' : note.text}</Pill>
            )}
            {!checking && !fresh && (
              <>
                <button type="button" className="n-btn" onClick={runCheck} disabled={!!m.running} title="Checks every mapping file against OPERA Cloud. Read-only.">
                  Check the mapping
                </button>
                <label className="n-check" title="Reads the OPERA Cloud lists again before the check (read-only); saved for this hotel">
                  <input type="checkbox" checked={loadLists} onChange={(e) => tick(e.target.checked)} /> Load the lists from OPERA Cloud first
                </label>
              </>
            )}
          </>
        }
      />
      {checkErr && <div className="n-msg err">{checkErr}</div>}
      {ask && (
        <div className="n-overlay" role="dialog" aria-modal="true" aria-labelledby="map-ask">
          <div className="n-card n-dialog">
            <h2 id="map-ask">Check the mapping?</h2>
            <p>No mapping check holds for the mapping and the files as they are now. The check reads OPERA Cloud and changes nothing; Review opens when it finds no error.</p>
            <label className="n-check">
              <input type="checkbox" checked={loadLists} onChange={(e) => tick(e.target.checked)} /> Load the lists from OPERA Cloud first
            </label>
            <div className="n-row" style={{ justifyContent: 'flex-end' }}>
              <button type="button" className="n-btn" onClick={() => m.mapHeld && setAnswered((a) => [...a, m.mapHeld!.key])}>
                Ignore
              </button>
              <button type="button" className="n-btn primary" onClick={runCheck}>
                Start
              </button>
            </div>
          </div>
        </div>
      )}
      {open && list.length > 0 && (
        <div className="n-tablebox n-maplist">
          <table className="n-table n-list">
            <thead>
              <tr>
                <th>File</th>
                <th>Code</th>
                <th>Problem</th>
              </tr>
            </thead>
            <tbody>
              {list.map((p, i) => (
                <tr key={i} className={isWarning(p) ? 'n-weak' : ''}>
                  <td className="mono">{p.file}</td>
                  <td className="mono">{p.code}</td>
                  <td>
                    {isWarning(p) && <Pill tone="idle">warning</Pill>} {p.problem}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <section className="n-card n-more">
        <button
          type="button"
          className="n-disclose"
          aria-expanded={more}
          onClick={() => showMore(!more)}
          title="Every mapping file with all its codes, Excel out and back, AI suggestions, default values, preference pairs, reset"
        >
          <span>More tools (Excel for the hotel, every mapping file, AI suggestions, reset)</span>
          <span aria-hidden="true">{more ? '−' : '+'}</span>
        </button>
        {moreOpened && (
          <div className="n-old n-map" hidden={!more}>
            <Mapping folder={props.m.folder} folderText={props.m.folderText} folderError={props.m.folderError} setFolder={props.m.setFolder} version={toolsKey} onSaved={() => (setTodoKey((k) => k + 1), saved())} />
          </div>
        )}
      </section>
    </>
  )
}
