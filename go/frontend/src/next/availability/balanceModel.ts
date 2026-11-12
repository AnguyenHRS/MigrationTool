// The Availability balance screen's model (phase 20p): the data of `monitor availability`, the
// outcome line, the rows of Why they differ and the filter of the reservations behind the
// differences. Pure functions, no App call.
import type { Tone } from '../parts'

export interface Cell {
  roomType: string
  v5: number
  oc?: number
  diff?: number
}
export interface RoomType {
  code: string
  v5Types: string[]
  onlyInCloud?: boolean
  nightsDiffer: number
  net: number
  difference: number
}
export interface CellBalance {
  night: string
  roomType: string
  diff: number
  causes: Record<string, number>
  notExplained: number
}
export interface Effect {
  roomType: string
  from: string
  to: string
  delta: number
}
export interface BalanceResv {
  cause: string
  v5Id?: string
  v5Confirmation?: string
  ocId?: string
  ocConfirmation?: string
  arrival: string
  departure: string
  roomType: string
  net: number
  effects: Effect[]
}
export interface V5CheckRow {
  night: string
  roomType: string
  report: number
  rooms: number
  outOfOrder: number
  sold: number
  blocks: number
  computed: number
  remainder: number
}
export interface BlockRow {
  code: string
  v5Status: string
  reservationType?: string
  cloudStatus?: string
  statusType?: string
  deducts: boolean
  decidedBy: string
}
export interface Balance {
  known: { roomTypes: boolean; outOfOrder: boolean; blocks: boolean; details: boolean }
  v5BusinessDate: string
  causes: { cause: string; label: string; net: number; roomNights: number; reservations?: number }[]
  notExplained: number
  cells: CellBalance[]
  reservations: BalanceResv[]
  heldByBlock: number
  blocks?: BlockRow[]
  notReadBack: number
  v5Check?: { cells: number; explained: number; remainder: number; rows: V5CheckRow[] }
}
export interface AvailOut {
  reportFirst: string
  reportLast: string
  from: string
  to: string
  businessDate: string
  dateSource: 'cloud' | 'today'
  summary: { nights: number; roomTypes: number; cells: number; same: number; differ: number; notRead: number; difference: number; unmapped: number; pastNights: number; outsideRange: number }
  roomTypes: RoomType[]
  unmapped: { v5Type: string; problem: string; roomNights: number }[]
  differences: { night: string; roomType: string; v5Types: string; v5: number; oc: number; diff: number }[]
  nights: { night: string; cells: Cell[] }[]
  readback: { from: string; to: string; readAt: string; businessDate?: string }[]
  balance?: Balance
  out: string
  run?: string
}

export const n = (x: number) => x.toLocaleString('en-US')
export const signed = (x: number) => (x > 0 ? '+' : '') + n(x)
const plural = (x: number, one: string, many = one + 's') => n(x) + ' ' + (x === 1 ? one : many)

export const causeLabel: Record<string, string> = {
  rooms: 'Rooms per room type differ',
  outOfOrder: 'Out of order rooms differ',
  overbooking: 'Overbooking in OPERA Cloud',
  blocks: 'Block rooms not picked up differ',
  missing: 'Not posted',
  extra: 'Only in OPERA Cloud',
  cancelled: 'Cancelled in V5, active in OPERA Cloud',
  roomType: 'Room type differs',
  dates: 'Dates differ',
  share: 'Share not joined',
  status: 'Status differs',
  other: 'Other difference',
}
// What to do about each cause; the monitor itself changes nothing.
export const causeNext: Record<string, string> = {
  rooms: 'Set the rooms of the room type in OPERA Cloud (or correct the room type mapping).',
  outOfOrder: 'Put the rooms out of order in OPERA Cloud (Post migration, out of order utility).',
  overbooking: 'Set the room type overbooking in OPERA Cloud like V5.',
  blocks: 'Check the block grid in OPERA Cloud against V5.',
  missing: 'Post it (Step 5 Post).',
  extra: 'Not from V5: cancel it in OPERA Cloud if it is a test booking.',
  cancelled: 'Post the cancellation with Cancellation sync on.',
  roomType: 'Send a new OXI export and post it with Update changed records on.',
  dates: 'Send a new OXI export and post it with Update changed records on.',
  share: 'Post again with Combine shares on.',
  status: 'Check the status in both systems.',
  other: 'Compare the reservation in Reservation tracking.',
}

export interface Outcome {
  tone: Tone
  pill: string
  match: number // room type nights where V5 and OPERA Cloud are equal
  compared: number // room type nights compared (read from OPERA Cloud)
  difference: number // room nights of difference, without the sign
  notDefined?: number // room nights whose cause is not defined (with the extract only)
  notRead: number // room type nights not read from OPERA Cloud
  line: string // the same as one line (hover text, screen readers)
}

// outcome is the summary of the result, shown as the banner (20p): room type nights that match,
// room nights of difference and, with the extract, the room nights whose cause is not defined.
export function outcome(a: AvailOut): Outcome {
  const s = a.summary
  const compared = s.same + s.differ
  const notDefined = a.balance?.notExplained
  const parts = [n(s.same) + ' of ' + plural(compared, 'room type night') + ' match', plural(s.difference, 'room night') + ' of difference']
  if (notDefined !== undefined) parts.push(n(notDefined) + ' cause not defined')
  if (s.notRead) parts.push(n(s.notRead) + ' not read from OPERA Cloud')
  const bad = s.differ > 0 || s.unmapped > 0
  return {
    tone: !s.nights ? 'idle' : bad ? 'bad' : s.notRead ? 'warn' : 'ok',
    pill: !s.nights ? 'No night to compare' : bad ? 'Differences' : s.notRead ? 'Not all read back' : 'V5 and OPERA Cloud match',
    match: s.same,
    compared,
    difference: s.difference,
    notDefined,
    notRead: s.notRead,
    line: s.nights ? parts.join(' · ') : 'The V5 report has no night from the business date on.',
  }
}

// How each cause is found (the "How it is found" column of Why it does not balance, 20p).
export const causeHow: Record<string, string> = {
  unmapped: 'A V5 room type of the report with no cloud room type in the room type mapping',
  rooms: 'Room count of the type in OPERA Cloud against the V5 Room Type report',
  outOfOrder: 'Out of order rooms in OPERA Cloud against the V5 Room Status report',
  overbooking: 'Overbooking set on the room type in OPERA Cloud',
  blocks: 'Block grid per night in OPERA Cloud against the V5 block files',
  missing: 'In the V5 extract, not posted to OPERA Cloud',
  extra: 'Active in OPERA Cloud, not in the V5 extract',
  cancelled: 'Cancelled in the V5 extract, still active in OPERA Cloud',
  roomType: 'Posted, the room type differs from the V5 extract',
  dates: 'Posted, the dates differ from the V5 extract',
  share: 'One room in V5, one room per sharer in OPERA Cloud',
  status: 'Posted, the status differs from the V5 extract',
  other: 'Posted, another field differs from the V5 extract',
  notDefined: 'Left after all causes above',
  extract: 'Needs the V5 future reservations extract',
}

export type WhyAction = 'map' | 'extract' | 'filter'
export interface WhyRow {
  key: string
  label: string
  how: string
  roomNights?: number
  net?: number
  reservations?: number
  todo: string
  action?: WhyAction
  strong?: boolean
}

// missingInputs names what would let more of the difference be explained.
export function missingInputs(b: Balance): string[] {
  const m: string[] = []
  if (!b.known.details) m.push('OPERA Cloud figures behind its availability (read back again)')
  if (!b.known.roomTypes) m.push('rooms per room type (Room Type report)')
  if (!b.known.outOfOrder) m.push('out of order rooms (Room Status report)')
  if (!b.known.blocks) m.push('block grids (V5 block files)')
  return m
}

// whyRows lists the causes of the differences, the fix first: V5 room types without a cloud
// room type (their rooms are in no column), then every cause with its room nights (0 shows
// that the cause was checked), then Cause not defined. Without the extract one row asks for it.
export function whyRows(a: AvailOut): WhyRow[] {
  const rows: WhyRow[] = []
  if (a.unmapped.length) {
    rows.push({
      key: 'unmapped',
      label: plural(a.unmapped.length, 'V5 room type') + ' without a cloud room type: ' + a.unmapped.map((u) => u.v5Type).join(', '),
      how: causeHow.unmapped,
      roomNights: a.unmapped.reduce((t, u) => t + u.roomNights, 0),
      todo: 'Map them in Step 3, then compare again: their rooms are in no column.',
      action: 'map',
      strong: true,
    })
  }
  const b = a.balance
  if (!b) {
    if (a.summary.differ > 0)
      rows.push({ key: 'extract', label: 'Cause unknown', how: causeHow.extract, todo: 'Choose the V5 future reservations extract: it shows the cause of each difference.', action: 'extract' })
    return rows
  }
  for (const c of b.causes) {
    rows.push({
      key: c.cause,
      label: c.label || causeLabel[c.cause] || c.cause,
      how: causeHow[c.cause] ?? '',
      roomNights: c.roomNights,
      net: c.net,
      reservations: c.reservations,
      todo: c.roomNights || c.reservations ? (causeNext[c.cause] ?? '') : '',
      action: c.reservations ? 'filter' : undefined,
    })
  }
  const missing = missingInputs(b)
  rows.push({
    key: 'notDefined',
    label: 'Cause not defined',
    how: causeHow.notDefined,
    roomNights: b.notExplained,
    todo: b.notExplained ? 'None of the causes above accounts for these room nights' + (missing.length ? ': add ' + missing.join(', ') + '.' : '.') : 'Every difference has a cause.',
    strong: true,
  })
  return rows
}

export function covers(e: Effect, roomType: string, night: string): boolean {
  return e.roomType === roomType && night >= e.from && night <= e.to
}

// reservationsFor filters the reservations behind the differences by cause ('all' = every one)
// and by a room type night picked in Per night.
export function reservationsFor(b: Balance | undefined, cause: string, cell?: { roomType: string; night: string }): BalanceResv[] {
  return (b?.reservations ?? []).filter((r) => (cause === 'all' || r.cause === cause) && (!cell || r.effects.some((e) => covers(e, cell.roomType, cell.night))))
}

// extractGap says how the extract and the V5 report differ: a negative remainder is a booking V5
// counts that the extract does not have, a positive one a booking only the extract has.
export function extractGap(rows: V5CheckRow[]): string {
  const missing = rows.reduce((t, r) => t + (r.remainder < 0 ? -r.remainder : 0), 0)
  const more = rows.reduce((t, r) => t + (r.remainder > 0 ? r.remainder : 0), 0)
  const parts: string[] = []
  if (missing) parts.push(plural(missing, 'room night') + ' not found in the extract file')
  if (more) parts.push(n(more) + ' more in the extract file than in the V5 report')
  return parts.join(' · ')
}
