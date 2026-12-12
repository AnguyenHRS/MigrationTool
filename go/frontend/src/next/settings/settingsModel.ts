// The Settings tab's data and rules, without React (tested in settingsModel.test.ts): the cards
// and their settings, how a value is shown and edited, and the search.
import type { ui } from '../../wailsjs/go/models'

export type Kind =
  | { type: 'bool'; readOnly?: string }
  | { type: 'int'; min: number; max: number }
  | { type: 'text'; placeholder?: string }
  | { type: 'enum'; options: { value: string | null; label: string }[] }
  | { type: 'list'; placeholder?: string }
  | { type: 'brands' }
  | { type: 'matchFields' }

// Def is one row: a key of the hotel's settings.json. help is its hover text. under: the switch
// this row belongs to (it is indented); the row stays editable while that switch is off, because
// the settings loader refuses some switches until the values under them are set. head: a small
// heading above the row.
export interface Def {
  key: string
  under?: string
  head?: string
  label: string
  help: string
  kind: Kind
}

export type Section = 'Posting' | 'Profiles and payments' | 'Tool'

// Group is one card of the screen; its section is the heading above the cards.
export interface Group {
  id: string
  section: Section
  title: string
  desc: string // one line under the title
  defs: Def[]
}

const cardTypes = ['AB', 'AM', 'AX', 'CB', 'CP', 'CU', 'DC', 'DS', 'DT', 'EC', 'ER', 'JC', 'JL', 'MC', 'NB', 'SO', 'ST', 'SW', 'VA', 'XY', 'ZZ']
export const matchFields = ['profileType', 'name', 'givenName', 'email', 'phone', 'birthDate', 'address', 'membership', 'idNumber', 'udf']
export const matchLabels: Record<string, string> = {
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

export const groups: Group[] = [
  {
    id: 'records',
    section: 'Posting',
    title: 'Records and updates',
    desc: 'Which records are sent again, and where profiles are created from.',
    defs: [
      { key: 'updateChangedRecords', label: 'Update changed records', kind: { type: 'bool' }, help: 'A record already in OPERA Cloud whose export changed is updated from V5; an unchanged one sends nothing. Off: a changed record is not sent.' },
      { key: 'resendUnchangedRecords', label: 'Resend unchanged records', kind: { type: 'bool' }, help: 'Every record already in OPERA Cloud is sent again from V5, even unchanged: use it once to complete records posted without some data, then switch it off. In-house and checked-out reservations are never re-sent.' },
      { key: 'createProfileFromReservationXML', label: 'Create profiles from reservation and block files', kind: { type: 'bool' }, help: 'A profile found only inside a reservation or block file is created (or matched) from that copy. Off: the reservation or block waits for the profile\'s own file.' },
    ],
  },
  {
    id: 'reservations',
    section: 'Posting',
    title: 'Reservations',
    desc: 'Cancellations, default codes, discounts and times.',
    defs: [
      { key: 'cancellationSync', label: 'Cancel reservations', kind: { type: 'bool' }, help: 'Reservations cancelled in V5 are cancelled in OPERA Cloud, with the mapped reason. Off: a cancelled reservation is an error. A change needs a new dry run.' },
      { key: 'defaultCancellationReason', under: 'cancellationSync', label: 'Default cancellation reason', kind: { type: 'text', placeholder: 'Not set' }, help: 'The OPERA Cloud reason for a reservation cancelled in V5 without a reason code (warning each). Not set: such a cancellation is an error.' },
      { key: 'defaultRatePlanCode', label: 'Default rate plan', kind: { type: 'text', placeholder: 'Not set' }, help: 'The OPERA Cloud rate plan for a reservation with no rate code in the export. Not set: it is posted without one (warning).' },
      { key: 'sendDiscounts', label: 'Send rate discounts', kind: { type: 'bool' }, help: 'A V5 rate discount is sent with its mapped reason, and OPERA Cloud takes it off the V5 amount: use it only when the V5 amount is before the discount. Off: the V5 amount is sent as is, with a warning.' },
      { key: 'arrivalDepartureToLocalTime', label: 'Arrival and departure times to local time', kind: { type: 'bool' }, help: 'Arrival and departure times are converted to the hotel\'s local time.' },
      { key: 'hotelTimeZone', label: 'Hotel time zone', kind: { type: 'text', placeholder: 'this computer\'s zone' }, help: 'The hotel time zone (for example Asia/Singapore) used to read V5 times. Not set: this computer\'s zone.' },
    ],
  },
  {
    id: 'rooms',
    section: 'Posting',
    title: 'Rooms and check-in',
    desc: 'How in-house guests get their V5 room and are checked in.',
    defs: [
      { key: 'checkIn', label: 'Room assignment + check-in', kind: { type: 'bool' }, help: 'Reservations arriving on the business date get their V5 room and are checked in. Off: in-house guests stay Reserved in OPERA Cloud.' },
      { key: 'checkInIgnoreWarnings', under: 'checkIn', label: 'Check in past OPERA Cloud warnings', kind: { type: 'bool' }, help: 'The check-in goes on past OPERA Cloud warnings (for example a Clean, not Inspected, room); each one is reported. Off: a warning stops the check-in.' },
      { key: 'forceAssignRoom', label: 'Force room assignment', kind: { type: 'bool' }, help: 'Room assignments override OPERA Cloud\'s checks (room status, a room still held, restrictions); each one is reported. For a not-Inspected room the check-in also needs "Check in past OPERA Cloud warnings". Off: such a room fails.' },
      { key: 'pseudoRoomTypes', label: 'Pseudo room types', kind: { type: 'list', placeholder: 'PM, PF' }, help: 'OPERA Cloud room types that are pseudo rooms (for example PM, the posting master), separated by commas.' },
    ],
  },
  {
    id: 'shares',
    section: 'Posting',
    title: 'Shares',
    desc: 'How V5 shared reservations are joined.',
    defs: [
      { key: 'combineShares', label: 'Combine shares', kind: { type: 'bool', readOnly: 'Always on: there is no switch.' }, help: 'V5 shared reservations are joined into one room share once both legs exist. Always on.' },
      { key: 'shareOverrideInventory', head: 'Test switches', label: 'Override inventory on the joining leg', kind: { type: 'bool' }, help: 'The joining leg is created past the inventory check (the share counts as one room). It does not pass a full block. Off: a room shortfall is an error.' },
      { key: 'shareAutoBorrow', label: 'Borrow from house on the joining leg', kind: { type: 'bool' }, help: 'The joining leg in a block may borrow a room from the house.' },
      { key: 'shareWithoutBlock', label: 'Joining leg without its block', kind: { type: 'bool' }, help: 'The joining leg is created without its block and linked to it after the share is joined (warning). The main leg keeps its block.' },
    ],
  },
  {
    id: 'profiles',
    section: 'Profiles and payments',
    title: 'Profiles',
    desc: 'How profiles are matched and written.',
    defs: [
      { key: 'profileMatchFields', label: 'Duplicate search fields', kind: { type: 'matchFields' }, help: 'The fields that must all agree for a V5 profile to match an OPERA Cloud profile instead of creating a new one. Profile type and name are always used.' },
      { key: 'lastNameAllCapitals', label: 'Surnames in capitals', kind: { type: 'bool' }, help: 'Surnames are sent upper-case.' },
      { key: 'skipSystemComments', label: 'Skip SYSTEM comments', kind: { type: 'bool' }, help: 'SYSTEM comments of V5 are not migrated.' },
      { key: 'udfStampPrefix', label: 'UDF stamp prefix', kind: { type: 'text', placeholder: 'the hotel ID' }, help: 'Prefix of the V5 ID stamp in the profile UDFs, written as <prefix>-<id>. Not set: the hotel ID.' },
    ],
  },
  {
    id: 'accounts',
    section: 'Profiles and payments',
    title: 'AR and commission accounts',
    desc: 'Which accounts are created with the profiles.',
    defs: [
      { key: 'arAccounts', label: 'Create AR accounts', kind: { type: 'bool' }, help: 'The AR account of each profile with a V5 AR number is created right after the profile.' },
      { key: 'arAccountType', under: 'arAccounts', label: 'AR account type', kind: { type: 'text', placeholder: 'DFT' }, help: 'The OPERA Cloud account type of the AR accounts created from V5. Needed while Create AR accounts is on.' },
      { key: 'arAddressType', under: 'arAccounts', label: 'AR address type', kind: { type: 'text', placeholder: 'AR ADDRESS' }, help: 'The OPERA Cloud address type the AR accounts point at. Needed while Create AR accounts is on.' },
      { key: 'addMissingARAddress', under: 'arAccounts', label: 'Add missing AR address', kind: { type: 'bool' }, help: 'A profile with no AR address gets its V5 primary address (or the placeholder below) added, so its AR account can be created. Off: such an AR account is not created.' },
      { key: 'missingARAddressText', under: 'arAccounts', label: 'Placeholder AR address', kind: { type: 'text', placeholder: 'Update missing AR address' }, help: 'The one-line AR address given to a profile with no address in V5 (each one is reported; complete it in OPERA Cloud). At most 80 characters. Empty: the default text.' },
      { key: 'commissionBankAccount', label: 'Commission bank account', kind: { type: 'text', placeholder: 'Not set' }, help: 'The hotel\'s OPERA Cloud bank account ID sent with every travel-agent commission account. Not set: commission accounts are not sent (warning).' },
    ],
  },
  {
    id: 'cards',
    section: 'Profiles and payments',
    title: 'Cards',
    desc: 'Whether card numbers from the export are posted, and with which card type.',
    defs: [
      { key: 'cardBrands', label: 'Card brands of hotel card types', kind: { type: 'brands' }, help: 'The brand of the hotel\'s own V5 card types, for example VAW=VA, used when the number gives no brand. One per line as TYPE=BRAND (VA, MC, AX, JC, DC, DS, CU).' },
      { key: 'overwriteCardType', label: 'Overwrite card type', kind: { type: 'enum', options: [{ value: null, label: 'Not set (the card\'s brand)' }, ...cardTypes.map((c) => ({ value: c, label: c }))] }, help: 'Every card from the export is sent with this card type (for example ZZ); one warning per card. Not set: the card\'s brand.' },
    ],
  },
  {
    id: 'mapping',
    section: 'Tool',
    title: 'Mapping',
    desc: 'What happens to a V5 code with no mapping.',
    defs: [
      { key: 'useDefaultMappingValue', label: 'Use mapping default values', kind: { type: 'bool' }, help: 'A V5 code with no mapping and not in OPERA Cloud gets the mapping file\'s default value. Off: such a code is an error, never sent empty.' },
    ],
  },
  {
    id: 'run',
    section: 'Tool',
    title: 'Run',
    desc: 'How hard the tool works OPERA Cloud during a post.',
    defs: [
      { key: 'workers', label: 'Files at the same time', kind: { type: 'int', min: 1, max: 16 }, help: 'Files posted at the same time: 1 for careful first runs, 8 for a batch, at most 12. The result does not depend on it.' },
      { key: 'pauseAfterErrors', label: 'Pause after errors in a row', kind: { type: 'int', min: 0, max: 100 }, help: 'A live post pauses after this many calls in a row that OPERA Cloud does not answer or refuses access to. 0 = never.' },
    ],
  },
]

export function parse(s: string | undefined): unknown {
  try {
    return s === undefined ? undefined : JSON.parse(s)
  } catch {
    return undefined
  }
}

// shown is the value as the row prints it.
export function shown(def: Def, v: unknown): string {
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
export function draftOf(def: Def, v: unknown): string {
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

export function jsonOf(def: Def, text: string): string {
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

// isChanged: the key is in the settings file with a value other than the default.
export function isChanged(row?: ui.SettingRow): boolean {
  return !!row?.set && row.value !== row.default
}

// matchesText: every word of the search is somewhere in the texts; an empty search matches all.
export function matchesText(search: string, ...texts: string[]): boolean {
  const all = texts.join(' ').toLowerCase()
  return search
    .toLowerCase()
    .split(/\s+/)
    .every((w) => all.includes(w))
}

// matches: the search finds the setting by its card, label, help, key or choices.
export function matches(g: Group, def: Def, search: string): boolean {
  const choices = def.kind.type === 'enum' ? def.kind.options.map((o) => o.label) : def.kind.type === 'matchFields' ? Object.values(matchLabels) : []
  return matchesText(search, g.title, def.label, def.help, def.key, ...choices)
}
