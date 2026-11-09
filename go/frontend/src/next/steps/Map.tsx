// Step 3 Map (phase 20c, option A agreed with the user): the current Mapping screen inside the
// new frame, so every part works here unchanged (by V5, by cloud, pairs, new codes, codes from
// the export, Excel out and back, AI suggestions, reset, copy, templates, load cloud lists,
// mapping check). Above it, the result of the last mapping check for the step bar.
import { useState } from 'react'
import { failure, output } from '../../api'
import Mapping from '../../screens/Mapping'
import { Hint, Pill } from '../parts'
import type { Migration } from './migration'

interface Problem {
  code?: string
  file: string
  problem: string
  severity?: string // "error" or "warning" (an empty mapping file); docs/cli-contract.md
}

const isWarning = (p: Problem) => p.severity === 'warning'
const plural = (n: number, word: string) => `${n} ${word}${n === 1 ? '' : 's'}`

// mapNote sums up the last mapping check. Warnings (empty mapping files) stop nothing: the step
// is done when the check ran without an error.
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

export default function MapStep(props: { m: Migration; onBack: () => void; onNext: () => void }) {
  const note = mapNote(props.m)
  const [open, setOpen] = useState(false)
  // Errors first, then warnings; each in the check's order (file, code).
  const list = [...note.problems.filter((p) => !isWarning(p)), ...note.problems.filter(isWarning)]
  return (
    <>
      <h1>Map the codes<Hint text="Pick the OPERA Cloud code for each V5 code. Use Excel to let the hotel fill the codes, then read it back. Validate checks every mapping file against the OPERA Cloud lists. A warning (an empty mapping file) stops nothing: its codes go by the same code in OPERA Cloud or the default value." /></h1>
      <div className="n-row">
        <span className="n-dim">Last mapping check:</span>
        {list.length ? (
          <button type="button" className={'n-pill ' + note.tone} aria-expanded={open} onClick={() => setOpen(!open)} title={open ? 'Hide the list' : 'Show the list'}>
            {note.text} {open ? '▴' : '▾'}
          </button>
        ) : (
          <Pill tone={note.tone}>{note.text}</Pill>
        )}
      </div>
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
      <div className="n-old n-map">
        <Mapping folder={props.m.folder} setFolder={props.m.setFolder} onCheck={props.m.setMapCheck} />
      </div>
      <footer className="n-foot">
        <button type="button" className="n-btn" onClick={props.onBack} title="Step 2: check the files again with the new mapping">
          Back: Check the files again
        </button>
        <button type="button" className="n-btn primary" onClick={props.onNext} title="Step 4: the dry run">
          Next: Review
        </button>
      </footer>
    </>
  )
}
