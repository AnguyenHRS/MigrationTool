import { useMemo, useState } from 'react'
import { App, errorText } from '../api'
import { Field } from '../components'
import { ui } from '../wailsjs/go/models'

// question is a small sum the user must answer before files are cleared, so a reset is never
// one stray click.
function question(): { a: number; b: number } {
  const n = () => 3 + Math.floor(Math.random() * 10)
  return { a: n(), b: n() }
}

// ResetMapping clears the chosen files of the working mapping folder (each keeps its default
// value and "Disable", and loses every mapping). Pick files or all, then answer the sum.
export default function ResetMapping(props: { files: ui.MappingFile[]; readOnly: boolean; onClose: () => void; onDone: (names: string[], removed: number) => void }) {
  const [picked, setPicked] = useState<Set<string>>(new Set())
  const [q, setQ] = useState('')
  const [answer, setAnswer] = useState('')
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const sum = useMemo(question, [])
  const shown = props.files.filter((f) => !q || f.name.toLowerCase().includes(q.toLowerCase()))
  const allPicked = props.files.length > 0 && picked.size === props.files.length
  const codes = props.files.filter((f) => picked.has(f.name)).reduce((n, f) => n + f.v5Codes, 0)
  const right = answer.trim() !== '' && Number(answer) === sum.a + sum.b

  const toggle = (n: string) => {
    const s = new Set(picked)
    s.has(n) ? s.delete(n) : s.add(n)
    setPicked(s)
  }
  const reset = async () => {
    setBusy(true)
    setErr('')
    try {
      const names = [...picked]
      const removed = await App.ResetMapping(names)
      props.onDone(names, removed)
    } catch (e) {
      setErr(errorText(e))
    }
    setBusy(false)
  }

  return (
    <div className="modal-back">
      <div className="modal wide">
        <h3>Reset mapping files</h3>
        {props.readOnly ? (
          <div className="msg warn">This is the shared mapping/ folder, which is never changed. Make a working copy first.</div>
        ) : (
          <>
            <p className="sub">
              Each chosen file is cleared: all its V5 → OPERA Cloud mappings are removed; its default value and "Disable" stay. This is saved to the file at once and cannot be undone in the app.
            </p>
            <div className="row" style={{ marginBottom: 8 }}>
              <label className="check">
                <input type="checkbox" checked={allPicked} onChange={(e) => setPicked(e.target.checked ? new Set(props.files.map((f) => f.name)) : new Set())} />
                Select all ({props.files.length})
              </label>
              <Field label="Find a file" title="Shows only the files whose name contains this text" grow>
                <input className="grow" value={q} onChange={(e) => setQ(e.target.value)} />
              </Field>
            </div>
            <div className="resetlist">
              {shown.map((f) => (
                <label key={f.name} className="check">
                  <input type="checkbox" checked={picked.has(f.name)} onChange={() => toggle(f.name)} />
                  <span className="mono">{f.name.replace(/\.json$/, '')}</span>
                  <span className="sub" style={{ margin: 0 }}>
                    {f.v5Codes} V5 codes
                  </span>
                </label>
              ))}
            </div>
            <div className="msg warn" style={{ marginTop: 12 }}>
              {picked.size} file{picked.size === 1 ? '' : 's'} chosen; {codes} V5 code mapping{codes === 1 ? '' : 's'} will be removed.
            </div>
            <div className="row">
              <span>
                To confirm, what is{' '}
                <b>
                  {sum.a} + {sum.b}
                </b>
                ?
              </span>
              <input value={answer} onChange={(e) => setAnswer(e.target.value)} style={{ width: 70 }} inputMode="numeric" autoFocus />
              {answer.trim() !== '' && !right && <span className="badge err">not right</span>}
              {right && <span className="badge ok">right</span>}
            </div>
          </>
        )}
        {err && <div className="msg err">{err}</div>}
        <div className="row" style={{ justifyContent: 'flex-end', marginTop: 14 }}>
          <button className="b" onClick={props.onClose}>
            Cancel
          </button>
          {!props.readOnly && (
            <button className="b danger" onClick={reset} disabled={busy || !right || picked.size === 0}>
              Reset {picked.size} file{picked.size === 1 ? '' : 's'}
            </button>
          )}
        </div>
      </div>
    </div>
  )
}
