// The operations of a post (phase 20x), one part for Review (first check) and Post
// (second check): a fixed row each (no tick box: settings.json decides), and beside it the
// number of records the dry run found for it. The dry run counts them whatever settings.json
// says, so an option that is off shows what it would do. Combine shares and Block links are
// always made.
import { ui } from '../../wailsjs/go/models'
import { plural } from './checkModel'
import type { Migration } from './migration'

// The dry-run summary's `operations` (orchestrator.Operations).
export interface Operations {
  arAccounts: number
  blockLinks: { atCreate: number; later: number }
  cancels: number
  reinstates?: number // phase 59f: cancelled in OPERA Cloud by the tool, active again in V5
  checkIns: { otherDate: number; planned: number }
  shares: number
}

type Key = 'checkIn' | 'combineShares' | 'cancellationSync' | 'arAccounts'

// What is lost when an option is off in settings.json (shown in the warning).
const consequences: Partial<Record<Key, string>> = {
  checkIn: 'in-house guests are not assigned a room or checked in: they stay Reserved in OPERA Cloud',
  cancellationSync: 'reservations cancelled in V5 are not cancelled in OPERA Cloud and stay active',
  arAccounts: 'AR accounts are not created: profiles with an AR number have no AR account in OPERA Cloud. To migrate only the AR accounts on the hotel list, create them afterwards in Update OPERA Cloud, tab Create AR accounts',
}

const rows: { key: Key; label: string; title: string; count: (o: Operations) => string }[] = [
  {
    key: 'checkIn',
    label: 'Room assignment + check-in',
    title: 'The in-house guests are checked in, in their V5 room. Set in settings.json (checkIn).',
    count: (o) => `${o.checkIns.planned} to check in` + (o.checkIns.otherDate ? ` · ${o.checkIns.otherDate} arrive on another date and stay Reserved` : ''),
  },
  {
    key: 'combineShares',
    label: 'Combine shares',
    title: 'V5 shared reservations are joined into one room share. Always done: there is no switch.',
    count: (o) => `${plural(o.shares, 'share')} to combine`,
  },
  {
    key: 'cancellationSync',
    label: 'Cancel reservations',
    title: 'Reservations cancelled in V5 are cancelled in OPERA Cloud (created first when it lacks them); a reservation the tool cancelled that V5 has active again is reinstated, then updated. Set in settings.json (cancellationSync); a change needs a new dry run.',
    count: (o) => `${plural(o.cancels, 'reservation')} to cancel` + (o.reinstates ? ` · ${plural(o.reinstates, 'reservation')} to reinstate` : ''),
  },
  {
    key: 'arAccounts',
    label: 'Create AR accounts',
    title: 'The AR account of each profile that has an AR number is created right after the profile. Set in settings.json (arAccounts).',
    count: (o) => `${plural(o.arAccounts, 'AR account')} to create`,
  },
]

// The options that are off in settings.json (combine shares is always on).
export function offOptions(o?: ui.PostOptionState): { key: Key; label: string; consequence: string }[] {
  if (!o) return []
  return rows.filter((r) => r.key !== 'combineShares' && !o[r.key]).map((r) => ({ key: r.key, label: r.label, consequence: consequences[r.key] ?? '' }))
}

// OptionsWarning: shown when an option is off. Review passes reset (back to the defaults, which
// writes settings.json); Post passes none and points to Review.
export function OptionsWarning(props: { options?: ui.PostOptionState; reset?: () => void; busy?: boolean }) {
  const off = offOptions(props.options)
  if (off.length === 0) return null
  return (
    <div className="n-msg err" role="alert">
      <strong>Not the default: {off.map((x) => x.label).join(', ')} {off.length > 1 ? 'are' : 'is'} off in settings.json.</strong>
      <ul>
        {off.map((x) => (
          <li key={x.key}>
            {x.label}: {x.consequence}.
          </li>
        ))}
      </ul>
      {props.reset ? (
        <button type="button" className="n-btn" disabled={props.busy} onClick={props.reset} title="Writes checkIn, combineShares, cancellationSync and arAccounts as on into settings.json">
          Reset default
        </button>
      ) : (
        <span>Use Reset default in Review to switch them back on.</span>
      )}
    </div>
  )
}

// PostOptions draws the four operations as fixed rows (settings.json decides, no tick boxes).
// ops: the counts of the last dry run (a list with one line per option); without it the names
// alone, in a row.
export function PostOptions(props: { m: Migration; ops?: Operations }) {
  const { choice, options } = props.m
  const isOn = (k: Key) => (k === 'combineShares' ? true : options ? options[k] : !!choice[k])
  const box = (k: Key, label: string, title: string) => (
    <span className="n-check n-optfixed" title={title}>
      {label}: {isOn(k) ? 'on' : 'off'}
    </span>
  )
  const { ops } = props
  if (!ops) {
    return (
      <div className="n-opts">
        {rows.map((r) => (
          <span key={r.key}>{box(r.key, r.label, r.title)}</span>
        ))}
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
            {isOn(r.key) ? '' : ' (off: not done)'}
          </span>
        </div>
      ))}
      <div className="n-optrow" title="A reservation whose block is in OPERA Cloud or in this export is created with it. One whose block is not there yet is created without it and linked when the block is posted. Linked = linked when the reservation is created. Always done: there is no switch.">
        <span className="n-check n-optfixed">Block links</span>
        <span className="n-dim">
          {ops.blockLinks.atCreate} linked
          {ops.blockLinks.later ? ` · ${ops.blockLinks.later} linked once their block is posted` : ''}
        </span>
      </div>
    </div>
  )
}

// operationsOf reads the counts from a dry-run summary; undefined for a dry run made before
// they were counted.
export function operationsOf(summary: Record<string, unknown> | undefined): Operations | undefined {
  const o = summary?.operations as Operations | undefined
  return o && o.checkIns && o.blockLinks ? o : undefined
}
