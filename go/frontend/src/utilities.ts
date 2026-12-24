// What the current Utilities screens and the new layout's Post migration screens share (phase
// 20e): the shapes of `utility check|post|compare` output, the status orders and badges, and the
// five utilities with their texts.

// One CSV line and its outcome (utility.Result in Go).
export interface Row {
  account?: string // the cloud AR account (Update missing data, phase 44)
  block?: string // the cloud block (Update missing data, phase 24c)
  cloud?: string // the value OPERA Cloud holds (Differs, Update missing data, phase 24b)
  code?: string
  key: string
  line: number
  problem?: string
  profile?: string // the cloud profile (V5 ID stamp removal, phase 22c)
  reservation?: string
  room?: string
  severity?: string
  shown?: boolean // an Ignore line shown without asking (room status, phase 62h)
  status: 'Ready' | 'Error' | 'Done' | 'Ignore' | 'Changed' | 'Failed' | 'Waiting' | 'Differs'
  target?: string
}
export interface Summary {
  changed: number
  differs?: number
  done: number
  failed: number
  ignored: number
  invalid: number
  waiting: number
}
// What `utility post` prints, with --dry-run and without.
export interface RunOut {
  mode: 'dry-run' | 'post'
  out: string
  rows: Row[]
  run: string
  summary: Summary
}

// Waiting lines wait for their record (severity pending, phase 23b): the Pending tone.
export const badge: Record<Row['status'], string> = { Ready: 'ok', Changed: 'ok', Done: 'done', Ignore: 'warn', Waiting: 'pending', Error: 'err', Failed: 'err', Differs: 'err' }
export const order: Row['status'][] = ['Error', 'Failed', 'Differs', 'Ready', 'Changed', 'Waiting', 'Done', 'Ignore']

// One line of `utility compare` (utility.CompareRow in Go): a V5 report line, or a CSV line or
// money posted earlier (Only in OPERA Cloud) that is not on the report. Amounts are signed as the report prints them.
export interface CmpRow {
  account?: string
  cloud?: string
  cloudId?: string
  csv?: string
  date?: string
  key: string
  lines?: number[]
  page?: number
  problem?: string
  report?: string
  status: string
}
export interface CmpTotal {
  account?: string
  cloud: string
  csv: string
  label?: string // room status and OO/OS: the status counted
  printed?: string
  report: string
}
export interface CmpOut {
  currencies?: string[]
  out: string
  rows: CmpRow[]
  summary: Record<string, number>
  totals: CmpTotal[]
}
export const cmpOrder = ['Error', 'Missing in CSV', 'CSV differs', 'Cloud differs', 'Only in OPERA Cloud', 'Only in CSV', 'Not in OPERA Cloud', 'Ignored', 'Match']
export const cmpBadge = (s: string) => (s === 'Match' ? 'ok' : s === 'Ignored' || s === 'Not in OPERA Cloud' ? 'warn' : 'err')
// The ledgers: they post line by line and have waiting lines.
export const ledgerKinds = ['ar-ledger', 'deposit-ledger', 'guest-ledger']
// The utilities that have a V5 report to compare with: the ledgers' printed reports (PDF), and
// for room status and OO/OS the Room Status report as delimited data (.txt, phase 20e).
export const reportTitle: Record<string, string> = {
  'ar-ledger': 'AR Detailed Aging',
  'deposit-ledger': 'Deposit Ledger',
  'guest-ledger': 'Guest Ledger',
  'room-status': 'Room Status',
  'ooo-oos': 'Room Status',
}
// roomReport tells whether a kind compares room statuses (not amounts).
export const roomReport = (kind: string) => kind === 'room-status' || kind === 'ooo-oos'
// The report's file type: .txt for the Room Status report, .pdf for the ledgers.
export const reportExt = (kind: string) => (roomReport(kind) ? 'txt' : 'pdf')
// Thousands separators for the amounts ("-1892573.53" -> "-1,892,573.53").
export const money = (s?: string) => (s ? s.replace(/\B(?=(\d{3})+(?!\d))/g, ',') : '')
// cmpValue shows a compared value: an amount with separators, a room status or range as it is.
export const cmpValue = (kind: string, s?: string) => (roomReport(kind) ? s ?? '' : money(s))

export interface UtilityInfo {
  kind: string
  title: string
  short: string // one line for the overview card
  intro: string
  columns: { target: string; cloud: string }
}

// The five utilities, in the order of the Utilities menu (docs/utilities-design.md §1).
export const utilityList: UtilityInfo[] = [
  {
    kind: 'guest-ledger',
    title: 'Guest ledger',
    short: 'Balances of in-house guests per folio window.',
    intro:
      'From the V5 guest-ledger export (CONFIRMATION_NO, FOLIO_VIEW, GUEST_BALANCE, CURRENCY, ROOM). A positive balance is posted as a charge, a negative one as a payment, with the Migration postings codes. The reservation must be in house. Each posting is read back.',
    columns: { cloud: 'OPERA Cloud reservation', target: 'Posting' },
  },
  {
    kind: 'deposit-ledger',
    title: 'Deposit ledger',
    short: 'Deposits already paid on future reservations.',
    intro:
      'From the V5 deposit-ledger export (RESV_NAME_ID, ARRIVAL, CURRENCY, TOTAL_PAID_AMT, PAYMENT_METHOD). A reservation not migrated yet waits; a deposit OPERA Cloud already holds is not posted again. Each deposit is read back.',
    columns: { cloud: 'OPERA Cloud reservation', target: 'Deposit' },
  },
  {
    kind: 'ar-ledger',
    title: 'AR ledger',
    short: 'Open AR invoices as old balances on their AR accounts.',
    intro:
      'From the V5 AR-ledger export (ACCOUNT_NO, INVOICE_NO, TRX_DATE, FOLIO_NO, CURRENCY, OPEN). Each open invoice is posted as an old balance on its AR account; an account not in OPERA Cloud yet waits. Each one is read back.',
    columns: { cloud: 'OPERA Cloud AR account', target: 'Old balance' },
  },
  {
    kind: 'ooo-oos',
    title: 'Out of order / out of service',
    short: 'Room repairs as out of order or out of service ranges.',
    intro:
      'From the V5 OOO/OOS export (ROOM_STATUS OO or OS, REASON_CODE, RETURN_STATUS). A range already over is left out; one that started earlier starts on the business date. Each range is read back.',
    columns: { cloud: 'OPERA Cloud room', target: 'Range' },
  },
  {
    kind: 'room-status',
    title: 'Room status',
    short: 'Housekeeping status per room.',
    intro:
      'From the V5 room-status export (RESORT, ROOM, ROOM_STATUS: CL, DI, IP, PU). A room already in its status, or out of order or out of service, is left alone. Each room is read back.',
    columns: { cloud: 'OPERA Cloud room', target: 'Status' },
  },
]
