// Step 3 Map (phase 20j, decisions.md 2026-11-10): the simple view on top (MapTodo: only what is
// left to map), and the whole Mapping screen under More tools, so every part still works (by V5,
// by cloud, pairs, new codes, codes from the export, Excel out and back, AI suggestions, reset,
// copy, templates, load cloud lists). The step owns the mapping check; its result feeds the
// step bar.
import { useState } from 'react'
import { failure, output } from '../../api'
import Mapping from '../../screens/Mapping'
import type { Problem } from '../../screens/mappingModel'
import { Hint, Pill } from '../parts'
import MapTodo from './MapTodo'
import type { Migration } from './migration'

const isWarning = (p: Problem) => p.severity === 'warning'
const plural = (n: number, word: string) => `${n} ${word}${n === 1 ? '' : 's'}`

// mapNote sums up the last mapping check. A warning stops nothing (no check gives one today):
// the step is done when the check ran without an error.
export function mapNote(m: Migration): { tone: 'ok' | 'warn' | 'bad' | 'idle'; text: string; done: boolean; problems: Problem[] } {
  const r = m.mapCheck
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
  // Errors first, then warnings; each in the check's order (file, code).
  const list = [...note.problems.filter((p) => !isWarning(p)), ...note.problems.filter(isWarning)]
  const errors = list.filter((p) => !isWarning(p)).length
  const left = [errors ? plural(errors, 'problem') + ' left; Review reports ' + (errors === 1 ? 'it' : 'them') : '', unsaved ? 'codes picked in ' + unsaved + ' are not saved' : '']
    .filter(Boolean)
    .join('; ')
  return (
    <>
      <h1>Map the codes<Hint text="The lists below hold the V5 codes of the export that still need an OPERA Cloud code. Open a list, pick the codes, save. The check runs by itself (read-only). An empty mapping file is fine: its codes go by the same code in OPERA Cloud. More tools holds Excel for the hotel, every mapping file and the AI suggestions." /></h1>
      <MapTodo
        m={props.m}
        active={props.active}
        reloadKey={todoKey}
        onSaved={() => setToolsKey((k) => k + 1)}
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
              <Pill tone={note.tone}>{note.text}</Pill>
            )}
          </>
        }
      />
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
            <Mapping folder={props.m.folder} setFolder={props.m.setFolder} version={toolsKey} onSaved={() => setTodoKey((k) => k + 1)} />
          </div>
        )}
      </section>
      <footer className="n-foot">
        <button type="button" className="n-btn" onClick={props.onBack} title="Step 2: check the files again with the new mapping">
          Back: Check the files again
        </button>
        <span className="n-row">
          {left && <span className="n-dim">{left}</span>}
          <button type="button" className="n-btn primary" onClick={props.onNext} title="Step 4: the dry run">
            Next: Review
          </button>
        </span>
      </footer>
    </>
  )
}
