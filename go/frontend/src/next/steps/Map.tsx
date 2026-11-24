// Step 3 Map (phase 20j, decisions.md 2026-11-10): the simple view on top (MapTodo: only what is
// left to map), and the whole Mapping screen under More tools, so every part still works (by V5,
// by cloud, pairs, new codes, codes from the export, Excel out and back, AI suggestions, reset,
// copy, templates, load cloud lists). The step owns the mapping check; its result feeds the
// step bar.
// The mapping check starts by itself once each time the step opens (user, 2026-11-24, replaces
// 2026-11-18's button-only start), against the OPERA Cloud lists Step 2's Check saved; the button
// Check the mapping runs it again (after a save). No pop-up. A check without an error is kept by Go with the Post gate's
// fingerprint ("Checked before, files unchanged"). It is advisory: Review needs the Step 2 Check.
import { useEffect, useRef, useState } from 'react'
import { App, errorText, failure, output } from '../../api'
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
  // The mapping check: it starts once when the step opens (below) and from the button. It reads the OPERA Cloud lists saved by Step 2's Check (Go loads
  // them once when there are none) and is advisory: Review needs the Step 2 Check, not this.
  const [checking, setChecking] = useState(false)
  const [checkErr, setCheckErr] = useState('')
  useEffect(() => m.setRunning('the mapping check', checking), [checking])
  // Load OC Codes: downloads the OPERA Cloud lists (read-only) and saves them; the age shows how old the saved copy is.
  const [lists, setLists] = useState<{ set: boolean; ageMinutes: number; loadedAt: string; stale: boolean }>()
  const [loadingLists, setLoadingLists] = useState(false)
  const loadAge = () =>
    App.ListsAge()
      .then(setLists)
      .catch(() => undefined)
  useEffect(() => {
    if (props.active && !loadingLists && !checking) loadAge()
  }, [props.active, loadingLists, checking])
  useEffect(() => m.setRunning('loading the OPERA Cloud codes', loadingLists), [loadingLists])
  const loadCodes = async () => {
    setLoadingLists(true)
    setCheckErr('')
    try {
      const r = await App.RefreshCatalogue()
      if (r.exitCode !== 0) setCheckErr('Loading the OPERA Cloud codes failed: ' + (failure(r) || r.log.join(' ')))
      await m.refreshMapHeld()
      setTodoKey((k) => k + 1) // the to-do and More tools read the lists again
      setToolsKey((k) => k + 1)
    } catch (e) {
      setCheckErr(errorText(e))
    } finally {
      setLoadingLists(false)
    }
  }
  const agoText = !lists?.set || !lists.loadedAt ? 'not loaded yet' : `loaded ${lists.ageMinutes < 90 ? lists.ageMinutes + ' min' : Math.round(lists.ageMinutes / 60) + ' h'} ago${lists.stale ? ' (older than 24 h)' : ''}`
  useEffect(() => {
    if (props.active) m.refreshMapHeld()
  }, [props.active])
  const runCheck = async () => {
    setChecking(true)
    setCheckErr('')
    try {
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
  // A save changes the mapping: nothing runs; the pill says Not checked and the button stays.
  const saved = async () => {
    await m.refreshMapHeld()
  }
  const fresh = !!m.mapCheck && !!m.mapHeld && m.mapCheckKey === m.mapHeld.key
  // Opening the step arms one check; it starts once the to-do's read is done (Go runs one command
  // at a time) and is skipped when a check of this mapping state is there or Go holds one for
  // unchanged files. A save does not re-arm it: the pill says Not checked and the button stays.
  // todoReads counts the to-do's finished reads; the check waits for the first one after opening.
  const [todoReads, setTodoReads] = useState(0)
  const armedAt = useRef<number>()
  useEffect(() => {
    armedAt.current = props.active ? todoReads : undefined
  }, [props.active])
  useEffect(() => {
    if (armedAt.current === undefined || todoReads <= armedAt.current || !m.mapHeld || checking || loadingLists || m.running) return
    armedAt.current = undefined
    if (!fresh && !m.mapHeld.held) runCheck()
  }, [todoReads, m.mapHeld, checking, loadingLists, m.running, fresh])
  // Errors first, then warnings; each in the check's order (file, code).
  const list = [...note.problems.filter((p) => !isWarning(p)), ...note.problems.filter(isWarning)]
  const errors = list.filter((p) => !isWarning(p)).length
  const left = [errors ? plural(errors, 'problem') + ' in the mapping check (it does not block Review)' : '', unsaved ? 'codes picked in ' + unsaved + ' are not saved' : '']
    .filter(Boolean)
    .join('; ')
  return (
    <>
      <StepHead
        title="Map the codes"
        hint="The lists below hold the V5 codes of the export that still need an OPERA Cloud code. Open a list, pick the codes, save. Check the mapping (read-only, against the saved OPERA Cloud lists) runs when the step opens and again from its button; it shows problems in the whole mapping and does not block Review. After a save, check the files again in Step 2: Review needs that clean check. An empty mapping file is fine: its codes go by the same code in OPERA Cloud. More tools holds Excel for the hotel, every mapping file and the AI suggestions."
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
        onLoaded={() => setTodoReads((n) => n + 1)}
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
              <button type="button" className="n-btn" onClick={runCheck} disabled={!!m.running} title="Checks every mapping file against the saved OPERA Cloud codes (loaded once when there are none). Read-only.">
                Check the mapping
              </button>
            )}
            {!checking && (
              <>
                <button type="button" className="n-btn" onClick={loadCodes} disabled={!!m.running} title="Downloads the OPERA Cloud codes (read-only) and saves them for the mapping, the checks and the dry run. Closes the Post gate until the files are checked again.">
                  {loadingLists ? 'Loading…' : 'Load OC Codes'}
                </button>
                <span className="n-dim" title="Age of the saved OPERA Cloud codes; Step 2's Check loads them again after 24 h">
                  {agoText}
                </span>
              </>
            )}
          </>
        }
      />
      {checkErr && <div className="n-msg err">{checkErr}</div>}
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
