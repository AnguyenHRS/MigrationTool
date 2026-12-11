// The Setting tab (phase 41c, user 2026-11-27): every key of the hotel's settings.json that has no
// other screen, grouped, each with its description as hover text. The keys of Step 1 Connect
// (Migration postings, child ages) stay on Connect and are not shown here. The card-number switch
// and the old tool database moved here from Connect (user, 2026-12-11). A switch
// saves at once; any other value opens with Edit and saves with Save. Default removes the key so
// the tool's default applies. Go reads every save back with the strict loader, so a value the
// commands would refuse is never saved: the reason is shown instead. Nothing here calls OPERA Cloud.
import { useEffect, useState } from 'react'
import { App, errorText } from '../../api'
import type { ui } from '../../wailsjs/go/models'
import { Info } from '../../components'
import { CardNumbers } from '../../screens/Postings'
import OldToolDb from '../../screens/OldToolDb'
import { Pill, StepHead } from '../parts'

type Kind =
  | { type: 'bool'; readOnly?: string }
  | { type: 'int'; min: number; max: number }
  | { type: 'text'; placeholder?: string }
  | { type: 'enum'; options: { value: string | null; label: string }[] }
  | { type: 'list'; placeholder?: string }
  | { type: 'brands' }
  | { type: 'matchFields' }

interface Def {
  key: string
  label: string
  help: string
  kind: Kind
}

const cardTypes = ['AB', 'AM', 'AX', 'CB', 'CP', 'CU', 'DC', 'DS', 'DT', 'EC', 'ER', 'JC', 'JL', 'MC', 'NB', 'SO', 'ST', 'SW', 'VA', 'XY', 'ZZ']
const matchFields = ['profileType', 'name', 'givenName', 'email', 'phone', 'birthDate', 'address', 'membership', 'idNumber', 'udf']
const matchLabels: Record<string, string> = {
  profileType: 'Profile type',
  name: 'Name (surname or company)',
  givenName: 'Given name',
  email: 'E-mail',
  phone: 'Phone',
  birthDate: 'Birth date',
  address: 'Address',
  membership: 'Membership',
  idNumber: 'ID number',
  udf: 'UDFs (character)',
}

const groups: { title: string; help: string; defs: Def[] }[] = [
  {
    title: 'Post operations',
    help: 'What a post does besides creating the records. Review and Post show these and warn when one is off.',
    defs: [
      { key: 'checkIn', label: 'Room assignment + check-in', kind: { type: 'bool' }, help: 'Reservations arriving on the business date get their V5 room and are checked in. Off: in-house guests stay Reserved in OPERA Cloud.' },
      { key: 'checkInIgnoreWarnings', label: 'Check in past OPERA Cloud warnings', kind: { type: 'bool' }, help: 'The check-in goes on past OPERA Cloud warnings (for example a Clean, not Inspected, room); each one is reported. Off: a warning stops the check-in.' },
      { key: 'forceAssignRoom', label: 'Force room assignment', kind: { type: 'bool' }, help: 'Room assignments override OPERA Cloud\'s checks (room status, a room still held, restrictions); each one is reported. For a not-Inspected room the check-in also needs "Check in past OPERA Cloud warnings". Off: such a room fails.' },
      { key: 'combineShares', label: 'Combine shares', kind: { type: 'bool', readOnly: 'Always on: there is no switch.' }, help: 'V5 shared reservations are joined into one room share once both legs exist. Always on.' },
      { key: 'cancellationSync', label: 'Cancel reservations', kind: { type: 'bool' }, help: 'Reservations cancelled in V5 are cancelled in OPERA Cloud, with the mapped reason. Off: a cancelled reservation is an error. A change needs a new dry run.' },
      { key: 'sendDiscounts', label: 'Send rate discounts', kind: { type: 'bool' }, help: 'A V5 rate discount is sent with its mapped reason, and OPERA Cloud takes it off the V5 amount: use it only when the V5 amount is before the discount. Off: the V5 amount is sent as is, with a warning.' },
      { key: 'arAccounts', label: 'Create AR accounts', kind: { type: 'bool' }, help: 'The AR account of each profile with a V5 AR number is created right after the profile.' },
      { key: 'arAccountType', label: 'AR account type', kind: { type: 'text', placeholder: 'DFT' }, help: 'The OPERA Cloud account type of the AR accounts created from V5. Needed while Create AR accounts is on.' },
      { key: 'arAddressType', label: 'AR address type', kind: { type: 'text', placeholder: 'AR ADDRESS' }, help: 'The OPERA Cloud address type the AR accounts point at. Needed while Create AR accounts is on.' },
      { key: 'addMissingARAddress', label: 'Add missing AR address', kind: { type: 'bool' }, help: 'A profile with no AR address gets its V5 primary address (or the placeholder below) added, so its AR account can be created. Off: such an AR account is not created.' },
      { key: 'missingARAddressText', label: 'Placeholder AR address', kind: { type: 'text', placeholder: 'Update missing AR address' }, help: 'The one-line AR address given to a profile with no address in V5 (each one is reported; complete it in OPERA Cloud). At most 80 characters. Empty: the default text.' },
      { key: 'updateChangedRecords', label: 'Update changed records', kind: { type: 'bool' }, help: 'A record already in OPERA Cloud whose export changed is updated from V5; an unchanged one sends nothing. Off: a changed record is not sent.' },
      { key: 'resendUnchangedRecords', label: 'Resend unchanged records', kind: { type: 'bool' }, help: 'Every record already in OPERA Cloud is sent again from V5, even unchanged: use it once to complete records posted without some data, then switch it off. In-house and checked-out reservations are never re-sent.' },
      { key: 'createProfileFromReservationXML', label: 'Create profiles from reservation and block files', kind: { type: 'bool' }, help: 'A profile found only inside a reservation or block file is created (or matched) from that copy. Off: the reservation or block waits for the profile\'s own file.' },
    ],
  },
  {
    title: 'Shares (test switches)',
    help: 'Test switches for share combining. They act only on the joining leg of a share.',
    defs: [
      { key: 'shareOverrideInventory', label: 'Override inventory on the joining leg', kind: { type: 'bool' }, help: 'The joining leg is created past the inventory check (the share counts as one room). It does not pass a full block. Off: a room shortfall is an error.' },
      { key: 'shareAutoBorrow', label: 'Borrow from house on the joining leg', kind: { type: 'bool' }, help: 'The joining leg in a block may borrow a room from the house.' },
      { key: 'shareWithoutBlock', label: 'Joining leg without its block', kind: { type: 'bool' }, help: 'The joining leg is created without its block and linked to it after the share is joined (warning). The main leg keeps its block.' },
    ],
  },
  {
    title: 'Cards',
    help: 'Whether card numbers from the export are posted, and with which card type.',
    defs: [
      { key: 'cardBrands', label: 'Card brands of hotel card types', kind: { type: 'brands' }, help: 'The brand of the hotel\'s own V5 card types, for example VAW=VA, used when the number gives no brand. One per line as TYPE=BRAND (VA, MC, AX, JC, DC, DS, CU).' },
      { key: 'overwriteCardType', label: 'Overwrite card type', kind: { type: 'enum', options: [{ value: null, label: 'Not set (the card\'s brand)' }, ...cardTypes.map((c) => ({ value: c, label: c }))] }, help: 'Every card from the export is sent with this card type (for example ZZ); one warning per card. Not set: the card\'s brand.' },
    ],
  },
  {
    title: 'Codes and mapping',
    help: 'Codes used when the export has none, and how mapping defaults are used.',
    defs: [
      { key: 'useDefaultMappingValue', label: 'Use mapping default values', kind: { type: 'bool' }, help: 'A V5 code with no mapping and not in OPERA Cloud gets the mapping file\'s default value. Off: such a code is an error, never sent empty.' },
      { key: 'defaultRatePlanCode', label: 'Default rate plan', kind: { type: 'text', placeholder: 'Not set' }, help: 'The OPERA Cloud rate plan for a reservation with no rate code in the export. Not set: it is posted without one (warning).' },
      { key: 'defaultCancellationReason', label: 'Default cancellation reason', kind: { type: 'text', placeholder: 'Not set' }, help: 'The OPERA Cloud reason for a reservation cancelled in V5 without a reason code (warning each). Not set: such a cancellation is an error.' },
      { key: 'pseudoRoomTypes', label: 'Pseudo room types', kind: { type: 'list', placeholder: 'PM, PF' }, help: 'OPERA Cloud room types that are pseudo rooms (for example PM, the posting master), separated by commas.' },
      { key: 'commissionBankAccount', label: 'Commission bank account', kind: { type: 'text', placeholder: 'Not set' }, help: 'The hotel\'s OPERA Cloud bank account ID sent with every travel-agent commission account. Not set: commission accounts are not sent (warning).' },
    ],
  },
  {
    title: 'Profiles',
    help: 'How profiles are matched and written.',
    defs: [
      { key: 'profileMatchFields', label: 'Duplicate search fields', kind: { type: 'matchFields' }, help: 'The fields that must all agree for a V5 profile to match an OPERA Cloud profile instead of creating a new one. Profile type and name are always used.' },
      { key: 'lastNameAllCapitals', label: 'Surnames in capitals', kind: { type: 'bool' }, help: 'Surnames are sent upper-case.' },
      { key: 'skipSystemComments', label: 'Skip SYSTEM comments', kind: { type: 'bool' }, help: 'SYSTEM comments of V5 are not migrated.' },
      { key: 'udfStampPrefix', label: 'UDF stamp prefix', kind: { type: 'text', placeholder: 'the hotel ID' }, help: 'Prefix of the V5 ID stamp in the profile UDFs, written as <prefix>-<id>. Not set: the hotel ID.' },
    ],
  },
  {
    title: 'Time',
    help: 'How V5 times are read.',
    defs: [
      { key: 'arrivalDepartureToLocalTime', label: 'Arrival and departure times to local time', kind: { type: 'bool' }, help: 'Arrival and departure times are converted to the hotel\'s local time.' },
      { key: 'hotelTimeZone', label: 'Hotel time zone', kind: { type: 'text', placeholder: 'this computer\'s zone' }, help: 'The hotel time zone (for example Asia/Singapore) used to read V5 times. Not set: this computer\'s zone.' },
    ],
  },
  {
    title: 'Run',
    help: 'How hard the tool works OPERA Cloud during a post.',
    defs: [
      { key: 'workers', label: 'Files at the same time', kind: { type: 'int', min: 1, max: 16 }, help: 'Files posted at the same time: 1 for careful first runs, 8 for a batch, at most 12. The result does not depend on it.' },
      { key: 'pauseAfterErrors', label: 'Pause after errors in a row', kind: { type: 'int', min: 0, max: 100 }, help: 'A live post pauses after this many calls in a row that OPERA Cloud does not answer or refuses access to. 0 = never.' },
    ],
  },
]

// labelOf is a setting's label for the messages (the key stays in the label's hover text).
function labelOf(key: string): string {
  for (const g of groups) for (const d of g.defs) if (d.key === key) return d.label
  return key
}

function parse(s: string | undefined): unknown {
  try {
    return s === undefined ? undefined : JSON.parse(s)
  } catch {
    return undefined
  }
}

// shown is the value as the row prints it.
function shown(def: Def, v: unknown): string {
  if (v === null || v === undefined) return def.kind.type === 'enum' ? def.kind.options[0].label : 'Not set'
  if (typeof v === 'boolean') return v ? 'On' : 'Off'
  if (Array.isArray(v)) return v.length ? v.map((x) => (def.kind.type === 'matchFields' ? matchLabels[String(x)] ?? x : x)).join(', ') : 'None'
  if (typeof v === 'object') {
    const e = Object.entries(v as Record<string, string>)
    return e.length ? e.map(([k, b]) => `${k} = ${b}`).join(', ') : 'None'
  }
  return String(v) || 'Not set'
}

// draftOf turns the saved value into the edit box's text; jsonOf turns it back.
function draftOf(def: Def, v: unknown): string {
  switch (def.kind.type) {
    case 'list':
      return Array.isArray(v) ? v.join(', ') : ''
    case 'brands':
      return v && typeof v === 'object' ? Object.entries(v as Record<string, string>).map(([k, b]) => `${k}=${b}`).join('\n') : ''
    case 'matchFields':
      return JSON.stringify(Array.isArray(v) ? v : matchFields)
    case 'enum':
      return v === null || v === undefined ? '' : String(v)
    default:
      return v === null || v === undefined ? '' : String(v)
  }
}

function jsonOf(def: Def, text: string): string {
  switch (def.kind.type) {
    case 'int': {
      const n = Number(text.trim())
      if (text.trim() === '' || !Number.isInteger(n)) throw new Error(`${def.label} is a whole number from ${def.kind.min} to ${def.kind.max}.`)
      return String(n)
    }
    case 'list':
      return JSON.stringify(
        text
          .split(',')
          .map((x) => x.trim())
          .filter(Boolean),
      )
    case 'brands': {
      const m: Record<string, string> = {}
      for (const line of text.split(/\r?\n/)) {
        if (!line.trim()) continue
        const [k, b, extra] = line.split('=')
        if (b === undefined || extra !== undefined || !k.trim()) throw new Error(`"${line.trim()}": write one V5 card type per line as TYPE=BRAND, for example VAW=VA.`)
        m[k.trim()] = b.trim()
      }
      return JSON.stringify(m)
    }
    case 'matchFields':
      return text
    default:
      return JSON.stringify(text)
  }
}

function Line(props: { def: Def; row?: ui.SettingRow; busy: string; onSave: (key: string, json: string, remove: boolean) => Promise<boolean> }) {
  const { def, row } = props
  const [draft, setDraft] = useState<string>()
  const [err, setErr] = useState('')
  const value = parse(row?.value)
  const changed = !!row?.set && row.value !== row.default
  const ro = def.kind.type === 'bool' ? def.kind.readOnly : undefined
  const disabled = !row || !!props.busy
  const save = async () => {
    if (draft === undefined) return
    let json: string
    try {
      json = jsonOf(def, draft)
    } catch (e) {
      setErr(errorText(e))
      return
    }
    setErr('')
    if (await props.onSave(def.key, json, false)) setDraft(undefined)
  }
  const box = () => {
    if (draft === undefined) return null
    const k = def.kind
    switch (k.type) {
      case 'enum':
        return (
          <select value={draft} onChange={(e) => setDraft(e.target.value)} aria-label={def.label}>
            {k.options.map((o) => (
              <option key={o.label} value={o.value ?? ''}>
                {o.label}
              </option>
            ))}
          </select>
        )
      case 'brands':
        return <textarea className="mono" rows={4} value={draft} title="One V5 card type per line as TYPE=BRAND, for example VAW=VA" onChange={(e) => setDraft(e.target.value)} aria-label={def.label} style={{ width: 260 }} />
      case 'matchFields': {
        const on: string[] = (parse(draft) as string[]) ?? []
        return (
          <span className="n-row">
            {matchFields.map((f) => {
              const must = f === 'profileType' || f === 'name'
              return (
                <label key={f} className="n-check" title={must ? 'Always used: a match never rests on other fields alone' : undefined}>
                  <input
                    type="checkbox"
                    checked={must || on.includes(f)}
                    disabled={must}
                    onChange={(e) => setDraft(JSON.stringify(matchFields.filter((x) => (x === f ? e.target.checked : x === 'profileType' || x === 'name' || on.includes(x)))))}
                  />
                  {matchLabels[f]}
                </label>
              )
            })}
          </span>
        )
      }
      default:
        return (
          <input
            className="mono"
            inputMode={k.type === 'int' ? 'numeric' : undefined}
            value={draft}
            title={(k.type === 'text' || k.type === 'list') && k.placeholder ? 'Empty: ' + k.placeholder : undefined}
            onChange={(e) => setDraft(e.target.value)}
            onKeyDown={(e) => e.key === 'Enter' && void save()}
            aria-label={def.label}
            style={{ width: k.type === 'int' ? 90 : 240 }}
          />
        )
    }
  }
  return (
    <div className="n-setrow">
      <div className="n-setlabel" title={def.help + ' (' + def.key + ')'}>
        {def.label} <Info text={def.help} />
      </div>
      <div className="n-setvalue">
        {draft === undefined ? (
          <span className="n-row">
            <span className={def.kind.type === 'bool' ? '' : 'mono'}>{row ? shown(def, value) : '…'}</span>
            {row && (changed ? <Pill tone="warn">changed</Pill> : <Pill tone="idle">default</Pill>)}
          </span>
        ) : (
          box()
        )}
        {err && <div className="n-msg err">{err}</div>}
      </div>
      <div className="n-row n-setbtns">
        {def.kind.type === 'bool' ? (
          <button type="button" className="n-btn" disabled={disabled || !!ro} title={ro || props.busy || 'Saved at once'} onClick={() => void props.onSave(def.key, JSON.stringify(!value), false)}>
            {value ? 'Turn off' : 'Turn on'}
          </button>
        ) : draft === undefined ? (
          <button type="button" className="n-btn" disabled={disabled} title={props.busy || 'Change this setting'} onClick={() => { setErr(''); setDraft(draftOf(def, value)) }}>
            Edit
          </button>
        ) : (
          <>
            <button type="button" className="n-btn primary" onClick={() => void save()} title="Save; an empty value brings back the default">
              Save
            </button>
            <button type="button" className="n-btn" onClick={() => { setErr(''); setDraft(undefined) }}>
              Cancel
            </button>
          </>
        )}
        {row?.set && !ro && draft === undefined && (
          <button type="button" className="n-btn" disabled={disabled} title={props.busy || `Back to the default (${shown(def, parse(row.default))})`} onClick={() => void props.onSave(def.key, '', true)}>
            Default
          </button>
        )}
      </div>
    </div>
  )
}

export default function SettingsTab(props: { running?: string }) {
  const [rows, setRows] = useState<ui.SettingRow[]>()
  const [msg, setMsg] = useState<{ kind: 'ok' | 'err'; text: string }>()
  const [saving, setSaving] = useState(false)
  // Read when the tab opens: other screens change settings.json too.
  useEffect(() => {
    App.GeneralSettings()
      .then(setRows)
      .catch((e) => setMsg({ kind: 'err', text: errorText(e) }))
  }, [])
  const onSave = async (key: string, json: string, remove: boolean) => {
    setSaving(true)
    try {
      setRows(await App.SetGeneralSetting(key, json, remove))
      setMsg({ kind: 'ok', text: `${labelOf(key)}: ${remove ? 'back to the default' : 'saved'}.` })
      return true
    } catch (e) {
      setMsg({ kind: 'err', text: `${labelOf(key)}: ${errorText(e)}` })
      return false
    } finally {
      setSaving(false)
    }
  }
  const busy = props.running ? `Wait for ${props.running} to finish, or stop it` : saving ? 'Saving…' : ''
  const byKey = new Map((rows ?? []).map((r) => [r.key, r]))
  return (
    <>
      <StepHead title="Settings" hint="The hotel settings that have no other screen; Migration postings and child ages are on Step 1 Connect. A change applies from the next Check, dry run or post." />
      {msg && (
        <div className={'n-msg ' + msg.kind} role={msg.kind === 'err' ? 'alert' : 'status'}>
          {msg.text}
        </div>
      )}
      {groups.map((g) => (
        <section key={g.title} className="n-card n-setcard">
          <h2 title={g.help}>
            {g.title} <Info text={g.help} />
          </h2>
          {g.title === 'Cards' && <CardNumbers />}
          {g.defs.map((d) => (
            <Line key={d.key} def={d} row={byKey.get(d.key)} busy={busy} onSave={onSave} />
          ))}
        </section>
      ))}
      <section className="n-card n-setcard">
        <OldToolDb />
      </section>
    </>
  )
}
