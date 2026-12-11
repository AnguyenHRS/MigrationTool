import { useState } from 'react'
import { App, errorText } from '../api'

// MoveSorted asks before the files of a validate go to the Failed and Ignore subfolders of the
// export folder, naming each one and where it goes. Those folders are never read again (by post,
// or by any command); a file moved back into the folder is validated and posted as any other.
export default function MoveSorted(props: { folder: string; failed: string[]; ignore: string[]; update?: string[]; onClose: () => void; onDone: (msg: string) => void }) {
  const update = props.update ?? []
  const [busy, setBusy] = useState(false)
  const name = (f: string) => f.replace(/^.*[\\/]/, '')
  const base = props.folder.replace(/[\\/]+$/, '')
  const move = async () => {
    setBusy(true)
    let failed = 0
    try {
      failed = (await App.MoveFiles(props.folder, props.failed, 'Failed')).length
      const ignored = (await App.MoveFiles(props.folder, props.ignore, 'Ignore')).length
      const updates = update.length ? (await App.MoveFiles(props.folder, update, 'UPDATE')).length : 0
      props.onDone(`${failed} file${failed === 1 ? '' : 's'} moved to Failed, ${ignored} to Ignore${updates ? `, ${updates} to UPDATE` : ''}.`)
    } catch (e) {
      // Some may have moved already: the screen validates again either way.
      props.onDone(`Moving stopped after ${failed} file${failed === 1 ? '' : 's'}: ${errorText(e)}`)
    }
  }
  const list = (title: string, target: string, files: string[], why: string) =>
    files.length > 0 && (
      <>
        <h3 style={{ marginTop: 14 }}>
          {files.length} to {title}
        </h3>
        <p className="sub">{why}</p>
        <div className="grid2 kv" style={{ marginBottom: 8 }}>
          <span>To</span>
          <span className="mono">
            {base}\{target}
          </span>
        </div>
        <div className="resetlist mono">
          {files.map((f) => (
            <div key={f}>{name(f)}</div>
          ))}
        </div>
      </>
    )
  return (
    <div className="modal-back">
      <div className="modal wide">
        <h3>Move {props.failed.length + props.ignore.length + update.length} files out of the folder?</h3>
        <p className="sub">The post then reads only the files left in the folder (Ready). The check runs again right after the move, as other files may depend on these.</p>
        {list('Failed', 'Failed', props.failed, 'These files have errors in the check. Fix them in V5 or the mapping and move them back to post them.')}
        {list('Ignore', 'Ignore', props.ignore, 'Nothing in these files can be migrated any more: a package whose details all ended, a reservation whose stay is over (departed by the business date, whatever its status), or an older message of a profile, block, reservation, rate plan or package (the newest file of that record is posted instead).')}
        {list('UPDATE', 'UPDATE', update, 'Already in OPERA Cloud and changed in V5. Post them later with Update changed records on.')}
        <div className="row" style={{ justifyContent: 'flex-end', marginTop: 14 }}>
          <button className="b" onClick={props.onClose} disabled={busy}>
            Keep them here
          </button>
          <button className="b primary" onClick={move} disabled={busy || props.failed.length + props.ignore.length + update.length === 0}>
            {busy ? 'Moving…' : 'Move'}
          </button>
        </div>
      </div>
    </div>
  )
}
