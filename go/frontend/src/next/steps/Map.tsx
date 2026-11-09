// Step 3 Map (phase 20c, option A agreed with the user): the current Mapping screen inside the
// new frame, so every part works here unchanged (by V5, by cloud, pairs, new codes, codes from
// the export, Excel out and back, AI suggestions, reset, copy, templates, load cloud lists,
// mapping check). Above it, the result of the last mapping check for the step bar.
import { failure, output } from '../../api'
import Mapping from '../../screens/Mapping'
import { Hint, Pill } from '../parts'
import type { Migration } from './migration'

interface Problem {
  file: string
}

// mapNote sums up a mapping check: undefined when none ran yet.
export function mapNote(m: Migration): { tone: 'ok' | 'bad' | 'idle'; text: string } {
  const r = m.mapCheck
  if (!r) return { tone: 'idle', text: 'Not checked' }
  if (failure(r)) return { tone: 'bad', text: 'Check failed' }
  const n = (output<Problem[]>(r) ?? []).length
  return n ? { tone: 'bad', text: `${n} problem${n === 1 ? '' : 's'}` } : { tone: 'ok', text: 'Mapping OK' }
}

export default function MapStep(props: { m: Migration; onBack: () => void; onNext: () => void }) {
  const note = mapNote(props.m)
  return (
    <>
      <h1>Map the codes<Hint text="Pick the OPERA Cloud code for each V5 code. Use Excel to let the hotel fill the codes, then read it back. Validate checks every mapping file against the OPERA Cloud lists." /></h1>
      <div className="n-row">
        <span className="n-dim">Last mapping check:</span>
        <Pill tone={note.tone}>{note.text}</Pill>
      </div>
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
