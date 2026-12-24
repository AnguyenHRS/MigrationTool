// Post migration for the casual user (phase 20r): the card's situation, its outcome line and the
// errors grouped with the fix first. Pure, so the screen only draws.
import type { Row, RunOut } from '../../utilities'

export type UtilitySituation = 'choose' | 'busy' | 'failed' | 'unchecked' | 'stale' | 'ready' | 'posted' | 'errors' | 'nothing'

export type Counts = Partial<Record<Row['status'], number>>

export type LineFilter = 'all' | 'problems' | 'send'

// isWarningLine: an Ignore line is left out on purpose (severity warning). It is hidden until
// "Show warnings (N)", then shown last in the weak style (phase 23b). A Ready line with a note
// is sent, so it is never hidden; neither is a room changed in OPERA Cloud since (phase 62h).
export const isWarningLine = (r: Row) => r.status === 'Ignore' && !r.shown

// changedText counts the rooms an earlier run set that OPERA Cloud now shows otherwise.
export function changedText(rows: Row[] | undefined): string {
  const n = (rows ?? []).filter((r) => r.shown).length
  return n ? '; ' + (n === 1 ? '1 room' : n + ' rooms') + ' changed in OPERA Cloud since an earlier run, not sent (see Details)' : ''
}

// shownLines filters the lines table: errors, waiting (Pending) and the rest in line order,
// the warning lines only with showWarnings and after the others.
export function shownLines(rows: Row[] | undefined, filter: LineFilter, showWarnings: boolean): Row[] {
  const out = (rows ?? [])
    .filter((r) => showWarnings || !isWarningLine(r))
    .filter((r) => filter === 'all' || (filter === 'problems' ? ['Error', 'Failed', 'Ignore', 'Waiting'].includes(r.status) : r.status === 'Ready'))
  return out.sort((a, b) => Number(isWarningLine(a)) - Number(isWarningLine(b)) || a.line - b.line)
}

export function countRows(rows: Row[] | undefined): Counts {
  const c: Counts = {}
  for (const r of rows ?? []) c[r.status] = (c[r.status] ?? 0) + 1
  return c
}

export function situation(s: { file: string; busy: string; err: string; rows?: Row[]; last?: RunOut; ready: boolean; ledger: boolean }): UtilitySituation {
  if (!s.file.trim()) return 'choose'
  if (s.busy) return 'busy'
  if (s.err) return 'failed'
  if (!s.rows) return 'unchecked'
  if (s.last?.mode === 'post') return 'posted'
  const c = countRows(s.rows)
  const toSend = c.Ready ?? 0
  // A ledger posts its Ready lines whatever the others are; another utility only without errors.
  if (s.ready && toSend > 0) return 'ready'
  if ((c.Error ?? 0) > 0 && (!s.ledger || toSend === 0)) return 'errors'
  // Lines to send but the post is closed: the file changed since the check.
  if (toSend > 0) return 'stale'
  return 'nothing'
}

const plural = (n: number, one: string, other: string) => (n === 1 ? '1 ' + one : n + ' ' + other)

export function outcome(sit: UtilitySituation, c: Counts, last: RunOut | undefined, whatWaits: string): string {
  const waiting = c.Waiting ? '; ' + plural(c.Waiting, 'line waits', 'lines wait') + ' for the ' + whatWaits : ''
  switch (sit) {
    case 'ready': {
      const notSent = [c.Error ? c.Error + ' in error' : '', c.Waiting ? c.Waiting + ' waiting' : ''].filter(Boolean).join(', ')
      return plural(c.Ready ?? 0, 'line to send', 'lines to send') + (notSent ? ' (not sent: ' + notSent + ')' : '')
    }
    case 'posted': {
      const s = last?.summary
      const parts = [s?.changed ? s.changed + ' posted' : '', s?.done ? s.done + ' already in OPERA Cloud' : '', s?.failed ? s.failed + ' failed' : '', s?.waiting ? s.waiting + ' waiting' : '']
      return 'Posted: ' + (parts.filter(Boolean).join(', ') || 'nothing to send')
    }
    case 'errors':
      return plural(c.Error ?? 0, 'line in error', 'lines in error') + ': the post stays closed' + waiting
    case 'stale':
      return 'The file changed since the check: check it again'
    case 'nothing':
      return 'Nothing to send: every line is in OPERA Cloud or left out' + waiting
    default:
      return ''
  }
}

export type UtilityFix = 'map' | 'postings' | 'duplicate' | 'export' | 'hand' | 'failed' | 'other'

export const fixText: Record<UtilityFix, string> = {
  map: 'Map the V5 code in Map codes (or create it in OPERA Cloud), then Check again.',
  postings: 'Set the Migration postings on Step 1 Connect, then Check again.',
  duplicate: 'Remove the duplicate line from the V5 export, then Check again.',
  export: 'Correct the column in the V5 export, then Check again.',
  hand: 'Check it in OPERA Cloud by hand: the line is not sent.',
  failed: 'The post of these lines failed: see the log under Details, then Check again and post again.',
  other: 'Correct the line in V5 or OPERA Cloud, then Check again.',
}

export function fixOf(r: Row): UtilityFix {
  const p = r.problem ?? ''
  if (r.status === 'Failed') return 'failed'
  if (/not in OPERA Cloud and not in \S+\.json|is mapped to .*which is not in OPERA Cloud/.test(p)) return 'map'
  if (/cashiers:|payment methods:|transaction code/i.test(p)) return 'postings'
  if (/is also on line/.test(p)) return 'duplicate'
  if (/add RESV_NAME_ID|^[A-Z][A-Z_]+[ :]/.test(p)) return 'export'
  if (/by hand|already .* in OPERA Cloud|^currency |not in house|AR accounts in OPERA Cloud/.test(p)) return 'hand'
  return 'other'
}

// The kind of a problem: its text with the values (quoted, or with a digit) taken out, so the
// same error on many lines is one group.
function shape(p: string): string {
  if (/^currency /.test(p)) return 'currency'
  return p.replace(/"[^"]*"/g, '…').replace(/\S*\d\S*/g, '…')
}

export interface ErrorGroup {
  key: string
  fix: UtilityFix
  example: string // the problem of the first line
  lines: number[]
}

// errorGroups groups the Error and Failed lines, the groups with the most lines first.
export function errorGroups(rows: Row[] | undefined): ErrorGroup[] {
  const m = new Map<string, ErrorGroup>()
  for (const r of rows ?? []) {
    if (r.status !== 'Error' && r.status !== 'Failed') continue
    const fix = fixOf(r)
    const key = fix + '\x00' + shape(r.problem ?? '')
    const g = m.get(key) ?? { key, fix, example: r.problem ?? '', lines: [] }
    g.lines.push(r.line)
    m.set(key, g)
  }
  return [...m.values()].sort((a, b) => b.lines.length - a.lines.length)
}

export function linesText(lines: number[]): string {
  const head = lines.slice(0, 8).join(', ')
  return (lines.length === 1 ? 'line ' : 'lines ') + head + (lines.length > 8 ? ' and ' + (lines.length - 8) + ' more' : '')
}
