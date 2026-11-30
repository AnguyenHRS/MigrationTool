// The Setting tab (phase 41c, user 2026-11-27): every key of the hotel's settings.json that has no
// other screen, grouped, each with its description as hover text. The keys of Step 1 Connect
// (Migration postings, card numbers, child ages) stay on Connect and are not shown here. A switch
// saves at once; any other value opens with Edit and saves with Save. Default removes the key so
// the tool's default applies. Go reads every save back with the strict loader, so a value the
// commands would refuse is never saved: the reason is shown instead. Nothing here calls OPERA Cloud.
import { useEffect, useState } from 'react'
import { App, errorText } from '../../api'
import type { ui } from '../../wailsjs/go/models'
import { Info } from '../../components'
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
      { key: 'checkIn', label: 'Room assignment + check-in', kind: { type: 'bool' }, help: 'After the post, the in-house reservations whose arrival is the business date are given their V5 room (when OPERA Cloud has none) and checked in. Others arriving on another date stay Reserved (warning). Off: in-house guests stay Reserved in OPERA Cloud.' },
      { key: 'checkInIgnoreWarnings', label: 'Check in past OPERA Cloud warnings', kind: { type: 'bool' }, help: 'The check-in is sent with ignoreWarnings, as the Oracle samples do: OPERA Cloud then checks in past its warnings (for example a Clean, not Inspected, room). Each check-in made this way is reported. Off: a warning stops the check-in.' },
      { key: 'forceAssignRoom', label: 'Force room assignment', kind: { type: 'bool' }, help: 'Every room assignment (check-in, share room, Reservation utilities) is sent with all override flags: a Clean, not Inspected, or dirty or out-of-service room, a room an earlier guest still holds (departure, sleep discrepancy), occupancy, rate and inventory restrictions, hold and lock. Each room assigned this way is reported. It covers the assignment only: the check-in itself still refuses a room that is not Inspected or Clean unless "Check in past OPERA Cloud warnings" is on too (HRSSG-UAT 2026-11-28). Off: OPERA Cloud refuses such a room and the line fails.' },
      { key: 'combineShares', label: 'Combine shares', kind: { type: 'bool', readOnly: 'Always on in the app (decisions 2026-11-18): there is no switch.' }, help: 'V5 shared reservations are joined into one room share once both legs exist; the leg with a rate is the main one. Always on in the app.' },
      { key: 'cancellationSync', label: 'Cancel reservations', kind: { type: 'bool' }, help: 'Last step of a post: reservations cancelled in V5 are cancelled in OPERA Cloud (created first when OPERA Cloud lacks them), with the reason from the cancellation reason mapping. Off: a cancelled reservation is a validation error. A change needs a new dry run.' },
      { key: 'sendDiscounts', label: 'Send rate discounts', kind: { type: 'bool' }, help: 'A V5 rate discount is sent to OPERA Cloud as a percent or an amount with its discount reason (discount reason mapping; an unmapped reason is an error), and OPERA Cloud takes it off the V5 amount. Use it only when the V5 amount is the price before the discount. Off: the V5 amount is sent as it is, without a discount, and each discounted reservation gets a warning naming the V5 discount. Needs Reservation Discounts on in OPERA Cloud and discount-eligible rate codes.' },
      { key: 'arAccounts', label: 'Create AR accounts', kind: { type: 'bool' }, help: 'The AR account of each profile that has an AR number (mfARNumber) is created right after the profile.' },
      { key: 'arAccountType', label: 'AR account type', kind: { type: 'text', placeholder: 'DFT' }, help: 'The OPERA Cloud account type of the AR accounts created from V5. Needed while Create AR accounts is on.' },
      { key: 'arAddressType', label: 'AR address type', kind: { type: 'text', placeholder: 'AR ADDRESS' }, help: 'The OPERA Cloud address type the AR accounts point at. Needed while Create AR accounts is on.' },
      { key: 'addMissingARAddress', label: 'Add missing AR address', kind: { type: 'bool' }, help: 'A cloud profile without an address of the AR address type (one the tool matched instead of creating it, or one posted before) gets the V5 primary address added with that type, then its AR account is created. Profiles whose AR account failed for this reason get it on the next post. A V5 profile without any address gets the placeholder below instead. Off: such an AR account is not created.' },
      { key: 'missingARAddressText', label: 'Placeholder AR address', kind: { type: 'text', placeholder: 'Update missing AR address' }, help: 'With Add missing AR address on: a profile that has no address at all in V5 gets an AR address with only this line, so its AR account can be created. Each one is reported; complete the address in OPERA Cloud. At most 80 characters. Clearing the field brings back the default text; to send no placeholder, set "missingARAddressText": "" in settings.json (such an AR account is then not created).' },
      { key: 'updateChangedRecords', label: 'Update changed records', kind: { type: 'bool' }, help: 'A record already in OPERA Cloud whose export changed is updated with the whole record from V5. The version sent last is kept, so a cosmetic change or a re-run sends nothing. Off: a changed record is not sent, so a re-run of an old folder never overwrites what the hotel changed in OPERA Cloud.' },
      { key: 'resendUnchangedRecords', label: 'Resend unchanged records', kind: { type: 'bool' }, help: 'Every record already in OPERA Cloud (profile, reservation, rate plan, block, package) is sent again with its whole record from V5, also when its export is unchanged and the version sent last is in OPERA Cloud. Use it once to complete records posted without some of their data (UDFs, notes). It stays on until you switch it off: every post re-sends all records already done, with a warning. Not sent again: a reservation in house or checked out, a profile inside a reservation or block file, a cloud profile that holds more than one V5 profile, and the steps done already (keywords, preferences, negotiated rates, routing, fixed charges). Needs Update changed records on when posting from the command line.' },
      { key: 'createProfileFromReservationXML', label: 'Create profiles from reservation and block files', kind: { type: 'bool' }, help: 'A profile found only inside a reservation file or a block file is created from that copy (searched first by the V5 ID keyword, then by identity, and matched when found). Off: such a profile is never created, and its reservation or block waits for the profile\'s own file.' },
    ],
  },
  {
    title: 'Shares (test switches)',
    help: 'Switches made for UAT tests of share combining. They only act while Combine shares is on, and only on the joining leg of a share that will be combined.',
    defs: [
      { key: 'shareOverrideInventory', label: 'Override inventory on the joining leg', kind: { type: 'bool' }, help: 'The joining leg is created with overrideInventoryCheck, and the check counts the share as one room (the main leg). It does not pass a full block (UAT 2026-11-26). Off: a room shortfall is an error.' },
      { key: 'shareAutoBorrow', label: 'Borrow from house on the joining leg', kind: { type: 'bool' }, help: 'The joining leg, when its body carries a block, is created with autoBorrowFromHouse. Nothing else changes.' },
      { key: 'shareWithoutBlock', label: 'Joining leg without its block', kind: { type: 'bool' }, help: 'The joining leg is created without its block (warning) and linked to the block by the run after the share is joined. The main leg keeps its block.' },
    ],
  },
  {
    title: 'Cards',
    help: 'How the card type is sent when card numbers from the export are posted (switched on in Step 1 Connect).',
    defs: [
      { key: 'cardBrands', label: 'Card brands of hotel card types', kind: { type: 'brands' }, help: 'The brand of the hotel\'s own V5 card types, for example VAW = VA. Used for cardType when the number gives no brand (a masked export value) and the V5 type is no brand itself. Brands: VA, MC, AX, JC, DC, DS, CU. One per line as TYPE=BRAND.' },
      { key: 'overwriteCardType', label: 'Overwrite card type', kind: { type: 'enum', options: [{ value: null, label: 'Not set (the card\'s brand)' }, ...cardTypes.map((c) => ({ value: c, label: c }))] }, help: 'When set, every card sent from the export goes with this cardType (for example ZZ) on every folio window, in creates and updates; the brand lookup is skipped. One warning per card. Not set: the card\'s brand.' },
    ],
  },
  {
    title: 'Codes and mapping',
    help: 'Codes used when the export has none, and how mapping defaults are used.',
    defs: [
      { key: 'useDefaultMappingValue', label: 'Use mapping default values', kind: { type: 'bool' }, help: 'A V5 code with no mapping and not in the OPERA Cloud list gets the mapping file\'s defaultValue. Off: such a code is a validation error, never sent empty.' },
      { key: 'defaultRatePlanCode', label: 'Default rate plan', kind: { type: 'text', placeholder: 'Not set' }, help: 'OPERA Cloud rate plan used when the reservation has no rate code in the export; it must exist in OPERA Cloud. Not set: such a reservation is posted without a rate code (warning; OPERA Cloud must allow it).' },
      { key: 'defaultCancellationReason', label: 'Default cancellation reason', kind: { type: 'text', placeholder: 'Not set' }, help: 'OPERA Cloud cancellation reason sent for a reservation cancelled in V5 without a cancellation code (warning per reservation). A V5 code still goes through the cancellation reason mapping; an unmapped code stays an error. It must exist in OPERA Cloud. Not set: such a cancellation is an error.' },
      { key: 'pseudoRoomTypes', label: 'Pseudo room types', kind: { type: 'list', placeholder: 'PM, PF' }, help: 'OPERA Cloud room types that are pseudo rooms (for example PM, the posting master): they are sent flagged pseudoRoom. Separate them with commas.' },
      { key: 'commissionBankAccount', label: 'Commission bank account', kind: { type: 'text', placeholder: 'Not set' }, help: 'The hotel\'s OPERA Cloud bank account ID (for example 44331) sent with every travel-agent commission account; V5 has no bank account. Not set: commission accounts are not sent (warning per agent).' },
    ],
  },
  {
    title: 'Profiles',
    help: 'How profiles are matched and written.',
    defs: [
      { key: 'profileMatchFields', label: 'Duplicate search fields', kind: { type: 'matchFields' }, help: 'The identity fields that must all agree for a V5 profile to be matched to an OPERA Cloud profile instead of creating a new one. UDFs are compared by name and value, never searched. Profile type and name are always used, so a match never rests on a phone number alone.' },
      { key: 'lastNameAllCapitals', label: 'Surnames in capitals', kind: { type: 'bool' }, help: 'Surnames are sent upper-case.' },
      { key: 'skipSystemComments', label: 'Skip SYSTEM comments', kind: { type: 'bool' }, help: 'SYSTEM comments of V5 are not migrated.' },
      { key: 'udfStampPrefix', label: 'UDF stamp prefix', kind: { type: 'text', placeholder: 'the hotel ID' }, help: 'Prefix of the UDFC14/UDFC15 stamps, written as <prefix>-<id>. Not set: the hotel ID.' },
    ],
  },
  {
    title: 'Time',
    help: 'How V5 times are read.',
    defs: [
      { key: 'arrivalDepartureToLocalTime', label: 'Arrival and departure times to local time', kind: { type: 'bool' }, help: 'Arrival and departure times are converted to the hotel\'s local time.' },
      { key: 'hotelTimeZone', label: 'Hotel time zone', kind: { type: 'text', placeholder: 'this computer\'s zone' }, help: 'The hotel time zone (an IANA name such as Asia/Bangkok or Asia/Singapore) used to read V5 timestamps, which carry no offset. Not set: the time zone of this computer.' },
    ],
  },
  {
    title: 'Run',
    help: 'How hard the tool works OPERA Cloud during a post.',
    defs: [
      { key: 'workers', label: 'Files at the same time', kind: { type: 'int', min: 1, max: 16 }, help: 'Files posted at the same time (also the calls at once of Update OPERA Cloud and the online Check\'s block lookups). 1 for careful first runs, 8 for a batch, at most 12 for a cut-over while watching 429s; never more. The result does not depend on it.' },
      { key: 'pauseAfterErrors', label: 'Pause after errors in a row', kind: { type: 'int', min: 0, max: 100 }, help: 'Calls in a row with no answer, a 5xx, 401 or 403 that pause a live post ("Paused: OPERA Cloud is not answering", with Resume and Stop). Any other answer, a 429 included, starts the count again. 0 = off.' },
    ],
  },
  {
    title: 'V5 reports',
    help: 'How the V5 report files are read.',
    defs: [
      {
        key: 'extractIdColumn',
        label: 'Reservation ID column',
        kind: { type: 'enum', options: [{ value: null, label: 'Auto (CONFIRMATION_NO)' }, { value: 'CONFIRMATION_NO', label: 'CONFIRMATION_NO' }, { value: 'RESV_NAME_ID', label: 'RESV_NAME_ID' }] },
        help: 'The column of V5 reports whose ID finds a reservation: Reservation tracking, the availability balance and the deposit and guest ledgers. Auto = CONFIRMATION_NO, the PMSID; RESV_NAME_ID only for an export that breaks that rule. Same as Match by in Reservation tracking (reopen that tab after a change).',
      },
    ],
  },
]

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
      <div className="n-setlabel" title={def.help}>
        {def.label} <Info text={def.help} />
        <div className="n-dim mono">{def.key}</div>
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
          <button type="button" className="n-btn" disabled={disabled || !!ro} title={ro || props.busy || `Saved at once in settings.json (${def.key})`} onClick={() => void props.onSave(def.key, JSON.stringify(!value), false)}>
            {value ? 'Turn off' : 'Turn on'}
          </button>
        ) : draft === undefined ? (
          <button type="button" className="n-btn" disabled={disabled} title={props.busy || 'Change this setting'} onClick={() => { setErr(''); setDraft(draftOf(def, value)) }}>
            Edit
          </button>
        ) : (
          <>
            <button type="button" className="n-btn primary" onClick={() => void save()} title={`Save in settings.json (${def.key}); an empty value removes the key`}>
              Save
            </button>
            <button type="button" className="n-btn" onClick={() => { setErr(''); setDraft(undefined) }}>
              Cancel
            </button>
          </>
        )}
        {row?.set && !ro && draft === undefined && (
          <button type="button" className="n-btn" disabled={disabled} title={props.busy || `Removes ${def.key} from settings.json: the default (${shown(def, parse(row.default))}) applies`} onClick={() => void props.onSave(def.key, '', true)}>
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
      setMsg({ kind: 'ok', text: remove ? `${key}: back to the default.` : `${key}: saved in settings.json.` })
      return true
    } catch (e) {
      setMsg({ kind: 'err', text: `${key}: ${errorText(e)}` })
      return false
    } finally {
      setSaving(false)
    }
  }
  const busy = props.running ? `Wait for ${props.running} to finish, or stop it` : saving ? 'Saving…' : ''
  const byKey = new Map((rows ?? []).map((r) => [r.key, r]))
  return (
    <>
      <StepHead title="Setting" hint="The hotel's settings (settings.json) that have no other screen. The OPERA Cloud postings, card numbers and child ages are on Step 1 Connect. Hover a setting to see what it does. A change applies from the next Check, dry run or post." />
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
          {g.defs.map((d) => (
            <Line key={d.key} def={d} row={byKey.get(d.key)} busy={busy} onSave={onSave} />
          ))}
        </section>
      ))}
    </>
  )
}
