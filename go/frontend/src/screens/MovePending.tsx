import { useState } from 'react'
import { App, errorText } from '../api'

// MovePending asks before files go to the Pending subfolder of the export folder, naming each
// one. Pending files are not read again (by post, or by any command).
export default function MovePending(props: { folder: string; files: string[]; why: string; onClose: () => void; onDone: (moved: number) => void }) {
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const name = (f: string) => f.replace(/^.*[\\/]/, '')
  const move = async () => {
    setBusy(true)
    setErr('')
    try {
      const moved = await App.MoveFiles(props.folder, props.files, 'Pending')
      props.onDone(moved.length)
    } catch (e) {
      setErr(errorText(e))
    }
    setBusy(false)
  }
  return (
    <div className="modal-back">
      <div className="modal wide">
        <h3>
          Move {props.files.length} file{props.files.length === 1 ? '' : 's'} to Pending?
        </h3>
        <p className="sub">{props.why}</p>
        <div className="grid2 kv" style={{ marginBottom: 8 }}>
          <span>To</span>
          <span className="mono">{props.folder.replace(/[\\/]+$/, '')}\Pending</span>
        </div>
        <div className="resetlist mono">
          {props.files.map((f) => (
            <div key={f}>{name(f)}</div>
          ))}
        </div>
        {err && <div className="msg err">{err}</div>}
        <div className="row" style={{ justifyContent: 'flex-end', marginTop: 14 }}>
          <button className="b" onClick={props.onClose}>
            Keep them here
          </button>
          <button className="b primary" onClick={move} disabled={busy || props.files.length === 0}>
            Move to Pending
          </button>
        </div>
      </div>
    </div>
  )
}
