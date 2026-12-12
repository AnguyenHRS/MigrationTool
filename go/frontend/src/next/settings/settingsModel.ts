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
    desc: 'What is sent again, and how missing profiles are created.',
    defs: [
      { key: 'updateChangedRecords', label: 'Update changed records', kind: { type: 'bool', readOnly: 'This is always on.' }, help: 'When a record changed in V5 after it was posted, it is updated in OPERA Cloud. A record that did not change is not sent. Always on in the app.' },
      { key: 'resendUnchangedRecords', label: 'Resend unchanged records', kind: { type: 'bool' }, help: 'On: records that did not change in V5 are sent again too. Use it once when some data is missing in OPERA Cloud, then turn it off. Reservations that are in house or checked out are never sent again.' },
      { key: 'createProfileFromReservationXML', label: 'Create profiles from reservation and block files', kind: { type: 'bool' }, help: 'Some profiles are only inside a reservation or block file. On: the tool creates the profile from that file, or uses it if it is already in OPERA Cloud. Off: the reservation or block waits until the profile\'s own file is posted.' },
    ],
  },
  {
    id: 'reservations',
    section: 'Posting',
    title: 'Reservations',
    desc: 'Cancellations, default codes, discounts, times and comments.',
    defs: [
      { key: 'cancellationSync', label: 'Cancel reservations', kind: { type: 'bool' }, help: 'On: reservations cancelled in V5 are also cancelled in OPERA Cloud, with the mapped reason. Off: a cancelled reservation is an error and is not sent. After a change, do the dry run again.' },
      { key: 'defaultCancellationReason', under: 'cancellationSync', label: 'Default cancellation reason', kind: { type: 'text', placeholder: 'Not set' }, help: 'The OPERA Cloud reason code used when V5 gives no reason for the cancellation. You get a warning for each one. Not set: a cancellation without a reason is an error.' },
      { key: 'defaultRatePlanCode', label: 'Default rate plan', kind: { type: 'text', placeholder: 'Not set' }, help: 'The OPERA Cloud rate plan used when the V5 reservation has no rate code. Not set: the reservation is sent without a rate plan, with a warning.' },
      { key: 'sendDiscounts', label: 'Send rate discounts', kind: { type: 'bool' }, help: 'On: the V5 discount is sent, and OPERA Cloud takes it off the V5 rate. Turn it on only when the V5 rate is the price before the discount. Off: the V5 rate is sent without the discount, with a warning.' },
      { key: 'hotelTimeZone', label: 'Hotel time zone', kind: { type: 'text', placeholder: 'this computer\'s zone' }, help: 'The time zone of the hotel, for example Asia/Singapore. V5 files give times without a time zone, so the tool needs it to read them. Not set: the time zone of this computer.' },
      { key: 'skipSystemComments', label: 'Skip SYSTEM comments', kind: { type: 'bool' }, help: 'On: reservation comments of type SYSTEM are not sent. V5 writes them for itself, they are not guest notes. Off: they are sent too.' },
      { key: 'udfStampPrefix', label: 'Text before the V5 ID', kind: { type: 'text', placeholder: 'the hotel ID' }, help: 'Each reservation in OPERA Cloud keeps its V5 numbers: UDFC14 has the V5 reservation ID and UDFC15 the V5 guest profile ID. This text is put in front of them, for example HOTEL1-12345. Not set: the hotel ID.' },
    ],
  },
  {
    id: 'rooms',
    section: 'Posting',
    title: 'Rooms and check-in',
    desc: 'How in-house guests get their room and are checked in.',
    defs: [
      { key: 'checkIn', label: 'Room assignment + check-in', kind: { type: 'bool' }, help: 'On: guests who are in house in V5 get their V5 room and are checked in. Their arrival date in OPERA Cloud must be the business date. Off: they stay as Reserved.' },
      { key: 'checkInIgnoreWarnings', under: 'checkIn', label: 'Check in even with warnings', kind: { type: 'bool' }, help: 'On: the guest is checked in even when OPERA Cloud gives a warning, for example when the room is Clean but not Inspected. The tool lists each one. Off: a warning stops the check-in.' },
      { key: 'forceAssignRoom', label: 'Force room assignment', kind: { type: 'bool' }, help: 'On: the guest gets the V5 room even when OPERA Cloud would refuse it, for example when the room is not Inspected or another guest still has it. The tool lists each one. To check in to a room that is not Inspected, also turn on "Check in even with warnings". Off: such a room is not assigned.' },
      { key: 'pseudoRoomTypes', label: 'Pseudo room types', kind: { type: 'list', placeholder: 'PM, PF' }, help: 'OPERA Cloud room types that are not real rooms, for example PM (posting master). Separate them with commas.' },
    ],
  },
  {
    id: 'shares',
    section: 'Posting',
    title: 'Shares',
    desc: 'How shared reservations are joined. The sharer is the guest who joins the main guest.',
    defs: [
      { key: 'combineShares', label: 'Combine shares', kind: { type: 'bool', readOnly: 'This is always on.' }, help: 'Reservations that share a room in V5 also share it in OPERA Cloud. They are joined after both are created. Always on.' },
      { key: 'shareOverrideInventory', head: 'Test switches', label: 'Sharer: ignore room availability', kind: { type: 'bool' }, help: 'On: the sharer\'s reservation is created even when no room is free, because the share needs only one room. It does not help when the block is full. Off: not enough rooms is an error.' },
      { key: 'shareAutoBorrow', label: 'Sharer: borrow a room from the house', kind: { type: 'bool' }, help: 'On: a sharer in a block may borrow a room from the house. Off: no room is borrowed.' },
      { key: 'shareWithoutBlock', label: 'Sharer: create without the block', kind: { type: 'bool' }, help: 'On: the sharer\'s reservation is created without its block, with a warning. It is added to the block later, after the share is joined. The main guest keeps the block. Off: the sharer is created in the block.' },
    ],
  },
  {
    id: 'profiles',
    section: 'Profiles and payments',
    title: 'Profiles',
    desc: 'How the tool finds profiles that already exist, and how surnames are written.',
    defs: [
      { key: 'profileMatchFields', label: 'Fields to find the same profile', kind: { type: 'matchFields' }, help: 'Before the tool creates a profile, it looks for the same profile in OPERA Cloud. It is the same profile only when all ticked fields are equal. Profile type and name are always checked.' },
      { key: 'lastNameAllCapitals', label: 'Surnames in capital letters', kind: { type: 'bool' }, help: 'On: surnames are sent in capital letters, for example SMITH. Off: they are sent as written in V5.' },
    ],
  },
  {
    id: 'accounts',
    section: 'Profiles and payments',
    title: 'AR and commission accounts',
    desc: 'Which accounts are created together with the profiles.',
    defs: [
      { key: 'arAccounts', label: 'Create AR accounts', kind: { type: 'bool' }, help: 'On: when a V5 profile has an AR number, its AR account is created right after the profile. Off: no AR accounts are created.' },
      { key: 'arAccountType', under: 'arAccounts', label: 'AR account type', kind: { type: 'text', placeholder: 'DFT' }, help: 'The OPERA Cloud account type of the new AR accounts. It must be filled in when "Create AR accounts" is on.' },
      { key: 'arAddressType', under: 'arAccounts', label: 'AR address type', kind: { type: 'text', placeholder: 'AR ADDRESS' }, help: 'The OPERA Cloud address type that the AR accounts use. It must be filled in when "Create AR accounts" is on.' },
      { key: 'addMissingARAddress', under: 'arAccounts', label: 'Add missing AR address', kind: { type: 'bool' }, help: 'An AR account needs a profile with an AR address. On: a profile without one gets a copy of its main V5 address, or the text below when V5 has no address. Off: the AR account of such a profile is not created.' },
      { key: 'missingARAddressText', under: 'arAccounts', label: 'Text when there is no address', kind: { type: 'text', placeholder: 'Update missing AR address' }, help: 'Used as the AR address when the profile has no address in V5. The tool lists each one, so you can enter the real address in OPERA Cloud. At most 80 characters. Empty: the default text is used.' },
      { key: 'commissionBankAccount', label: 'Commission bank account', kind: { type: 'text', placeholder: 'Not set' }, help: 'The ID of the hotel\'s bank account in OPERA Cloud. It is sent with every travel agent commission account. Not set: commission accounts are not sent, with a warning.' },
    ],
  },
  {
    id: 'cards',
    section: 'Profiles and payments',
    title: 'Cards',
    desc: 'How guest cards are sent.',
    defs: [
      { key: 'cardBrands', label: 'Brands of the hotel\'s card types', kind: { type: 'brands' }, help: 'Tells the tool the brand of the hotel\'s own V5 card types, for example VAW=VA. It is used only when the card number does not show the brand. Write one per line as TYPE=BRAND. The brands are VA, MC, AX, JC, DC, DS and CU.' },
      { key: 'overwriteCardType', label: 'Use one card type for all cards', kind: { type: 'enum', options: [{ value: null, label: 'Not set (the card\'s brand)' }, ...cardTypes.map((c) => ({ value: c, label: c }))] }, help: 'Every card that is sent with its number from the V5 file gets this card type, for example ZZ. You get a warning for each card. Not set: the card\'s own brand is sent.' },
    ],
  },
  {
    id: 'mapping',
    section: 'Tool',
    title: 'Mapping',
    desc: 'What to do with a V5 code that has no mapping.',
    defs: [
      { key: 'useDefaultMappingValue', label: 'Use the default value of the mapping', kind: { type: 'bool' }, help: 'For a V5 code that has no mapping and does not exist in OPERA Cloud. On: it gets the default value of its mapping file. Off: it is an error.' },
    ],
  },
  {
    id: 'run',
    section: 'Tool',
    title: 'Run',
    desc: 'How fast the post runs, and when it pauses.',
    defs: [
      { key: 'workers', label: 'Number of threads', kind: { type: 'int', min: 1, max: 16 }, help: 'How many threads run in parallel. Each thread posts one file at a time. Use 1 for the first careful runs, 8 for a big batch, and never more than 12. The result is the same with any number.' },
      { key: 'pauseAfterErrors', label: 'Pause after errors in a row', kind: { type: 'int', min: 0, max: 100 }, help: 'The post pauses when this many calls in a row fail because OPERA Cloud does not answer, has a server error or refuses access. 0 = never pause.' },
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

// isChanged: the key is in the settings file with a value other than the default. A setting that is
// always on does not count: the app runs with it on, whatever the file says.
export function isChanged(def: Def, row?: ui.SettingRow): boolean {
  return !readOnly(def) && !!row?.set && row.value !== row.default
}

// readOnly is why a switch cannot be changed here ('' when it can): the app always has it on
// (decisions.md 2026-11-18).
export function readOnly(def: Def): string {
  return (def.kind.type === 'bool' && def.kind.readOnly) || ''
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
