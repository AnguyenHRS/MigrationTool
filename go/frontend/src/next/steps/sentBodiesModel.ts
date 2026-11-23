// What Step 5 says about the request bodies OPERA Cloud accepted (phase 33c): the export of a
// run (`audit --run`) and one record's history (`audit --all --id`).

export const NOT_KEPT = 'body not kept'
// A write sent without an answer recorded (timeout, or the tool stopped): OPERA Cloud may have
// saved it; no body was kept. The next post reads OPERA Cloud before sending it again.
export const ANSWER_LOST = 'answer lost (may have reached OPERA Cloud)'

// The kinds the lookup offers; '' = every kind. HttpRequest attributes the writes posted before
// phase 33 only to profiles, reservations and blocks; the kept bodies carry every kind.
export const sentKinds: { value: string; label: string }[] = [
  { value: '', label: 'Any kind' },
  { value: 'profile', label: 'Profile' },
  { value: 'reservation', label: 'Reservation' },
  { value: 'block', label: 'Block' },
]

export interface AuditOut {
  answerLost: number
  bodies: number
  csv: string
  dir: string
  incompleteRuns: string[] | null
  notKept: number
  rows: number
  run: string
}

export interface SentRow {
  entity: string
  record: string
  step: string
  operation: string
  method: string
  path: string
  httpStatus: string
  sentAt: string
  run: string
  kept: boolean
  bodyFile: string
  truncated: boolean
}

// answerLost: no answer recorded for the write (HTTP 0 or -1).
export function answerLost(r: SentRow): boolean {
  return r.bodyFile === ANSWER_LOST
}

function plural(n: number, one: string, many = one + 's'): string {
  return n + ' ' + (n === 1 ? one : many)
}

const notKeptNote = 'posted before the tool kept bodies'

// incompleteText warns that some runs' bodies are not all kept (an audit write failed).
export function incompleteText(runs: string[] | null | undefined): string {
  const r = runs ?? []
  if (r.length === 0) return ''
  return 'Not every body was kept in ' + (r.length === 1 ? 'run ' : 'runs ') + r.join(', ') + ' (the disk refused a write; the post went on).'
}

// exportText is the line after "Export sent bodies".
export function exportText(o: AuditOut): string {
  if (o.rows === 0) return 'Nothing was sent in run ' + o.run + '.'
  let s = plural(o.bodies, 'body', 'bodies') + ' exported'
  if (o.notKept > 0) s += ', ' + o.notKept + ' ' + NOT_KEPT + ' (' + notKeptNote + ')'
  if (o.answerLost > 0) s += ', ' + plural(o.answerLost, 'write') + ' with the ' + ANSWER_LOST
  return s + '.'
}

// historyText sums up one record's sent writes.
export function historyText(rows: SentRow[]): string {
  if (rows.length === 0) return 'Nothing was sent for this record.'
  const lost = rows.filter(answerLost).length
  const notKept = rows.filter((r) => !r.kept && !answerLost(r)).length
  let s = plural(rows.length - lost, 'accepted write')
  if (notKept > 0) s += ', ' + notKept + ' ' + NOT_KEPT + ' (' + notKeptNote + ')'
  if (lost > 0) s += '; ' + plural(lost, 'write') + ' with the ' + ANSWER_LOST
  return s + '.'
}

// rowTitle names a write: step, operation (or method and path when no body was kept), status
// ("no answer" when the answer was lost).
export function rowTitle(r: SentRow): string {
  const what = r.operation || r.method + ' ' + r.path
  const rec = r.record.includes('|') ? ' (update ' + r.record.slice(r.record.indexOf('|') + 1, r.record.indexOf('|') + 9) + ')' : ''
  return [r.entity + ' ' + r.record.split('|')[0] + rec, r.step, what, answerLost(r) ? 'no answer' : 'HTTP ' + r.httpStatus].filter(Boolean).join(' · ')
}
