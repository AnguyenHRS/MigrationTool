// The optional operations of a post (phase 20x), one part for Review (first check) and Post
// (second check): a tick box each, and beside it the number of records the dry run found for
// it. The dry run counts them whatever the boxes say, so an option that is off shows what it
// would do. Block links have no box: they are always made.
import { App } from '../../api'
import { ui } from '../../wailsjs/go/models'
import { plural } from './checkModel'
import type { Migration } from './migration'

// The dry-run summary's `operations` (orchestrator.Operations).
export interface Operations {
  arAccounts: number
  blockLinks: { atCreate: number; later: number }
  cancels: number
  checkIns: { otherDate: number; planned: number }
  shares: number
}

type Key = 'checkIn' | 'combineShares' | 'cancellationSync' | 'arAccounts'

const rows: { key: Key; label: string; title: string; count: (o: Operations) => string }[] = [
  {
    key: 'checkIn',
    label: 'Room assignment + check-in',
    title: 'Tick to check in the in-house guests, in their V5 room. Leave off to post them as reserved only. Can be changed here without a new dry run.',
    count: (o) => `${o.checkIns.planned} to check in` + (o.checkIns.otherDate ? ` · ${o.checkIns.otherDate} arrive on another date and stay Reserved` : ''),
  },
  {
    key: 'combineShares',
    label: 'Combine shares',
    title: 'Tick to join V5 shared reservations into one room share. Leave off to post them as separate reservations. It changes how the reservations are created: run the dry run again after changing it.',
    count: (o) => `${plural(o.shares, 'share')} to combine`,
  },
  {
    key: 'cancellationSync',
    label: 'Cancel reservations',
    title: 'Reservations cancelled in V5 are cancelled in OPERA Cloud (created first when it lacks them). Run the dry run again after changing it.',
    count: (o) => `${plural(o.cancels, 'reservation')} to cancel`,
  },
  {
    key: 'arAccounts',
    label: 'Create AR accounts',
    title: 'Tick to create the AR account of each profile that has an AR number, right after the profile. Leave off to post the profiles alone. Can be changed here without a new dry run.',
    count: (o) => `${plural(o.arAccounts, 'AR account')} to create`,
  },
]

// PostOptions draws the tick boxes. ops: the counts of the last dry run (a list with one line
// per option); without it the boxes alone, in a row. update adds Update changed records, the
// value Check and Review share (UpdateYN).
export function PostOptions(props: { m: Migration; ops?: Operations; update?: boolean; disabled?: boolean }) {
  const { choice, setChoice } = props.m
  const set = (k: keyof ui.PostChoice, on: boolean) => setChoice({ ...choice, [k]: on } as ui.PostChoice)
  const box = (k: Key, label: string, title: string) => (
    <label className="n-check" title={title}>
      <input type="checkbox" checked={!!choice[k]} disabled={props.disabled} onChange={(e) => set(k, e.target.checked)} />
      {label}
    </label>
  )
  const update = props.update && (
    <label className="n-check" title="On: records already in OPERA Cloud are updated from V5 (overwrites changes made in OPERA Cloud). Off: they are skipped. Same setting in Check (UpdateYN).">
      <input
        type="checkbox"
        checked={choice.updateChangedRecords}
        disabled={props.disabled}
        onChange={(e) => {
          set('updateChangedRecords', e.target.checked)
          App.SetUpdateChanged(e.target.checked).catch(() => {})
        }}
      />
      Update changed records
    </label>
  )
  const { ops } = props
  if (!ops) {
    return (
      <div className="n-opts">
        {rows.map((r) => (
          <span key={r.key}>{box(r.key, r.label, r.title)}</span>
        ))}
        {update}
      </div>
    )
  }
  return (
    <div className="n-optlist">
      {rows.map((r) => (
        <div key={r.key} className="n-optrow">
          {box(r.key, r.label, r.title)}
          <span className="n-dim">
            {r.count(ops)}
            {choice[r.key] ? '' : ' (off: not done)'}
          </span>
        </div>
      ))}
      <div className="n-optrow" title="A reservation whose block is in OPERA Cloud or in this export is created with it. One whose block is not there yet is created without it and linked when the block is posted. Always done: there is no switch.">
        <span className="n-check n-optfixed">Block links</span>
        <span className="n-dim">
          {ops.blockLinks.atCreate} linked when the reservation is created
          {ops.blockLinks.later ? ` · ${ops.blockLinks.later} linked once their block is posted` : ''} (always done)
        </span>
      </div>
      {update && <div className="n-optrow">{update}</div>}
    </div>
  )
}

// operationsOf reads the counts from a dry-run summary; undefined for a dry run made before
// they were counted.
export function operationsOf(summary: Record<string, unknown> | undefined): Operations | undefined {
  const o = summary?.operations as Operations | undefined
  return o && o.checkIns && o.blockLinks ? o : undefined
}
