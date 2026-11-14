// Manual resolved (phase 23d): the pure part of the screen. A record made by hand in OPERA Cloud
// is told to the job store from a CSV file (`resolve check` / `resolve apply`, phase 23c).
import type { Issue } from '../../api'

export type ResolveKind = 'reservation' | 'block' | 'ar'

export const resolveKinds: { id: ResolveKind; label: string; file: string }[] = [
  { id: 'reservation', label: 'Reservations', file: 'resolve-reservations.csv' },
  { id: 'block', label: 'Blocks', file: 'resolve-blocks.csv' },
  { id: 'ar', label: 'AR accounts', file: 'resolve-ar.csv' },
]

// One checked line (resolve.Result in Go).
export interface ResolveLine {
  cloudId?: string
  cloudValue: string
  line: number
  problem?: string
  status: 'ready' | 'refused' | 'done'
  storeStatus?: string
  v5Id?: string
  v5Value: string
}

// The JSON of `resolve check` and `resolve apply`.
export interface ResolveOut {
  counts: { done: number; ready: number; refused: number }
  kind: ResolveKind
  lines: ResolveLine[]
  written?: number
}

const plural = (n: number, one: string, many = one + 's') => n + ' ' + (n === 1 ? one : many)

// outcome is the one line of a check: the refused first, with the first reason, then the rest.
export function outcome(o: ResolveOut): { text: string; tone: 'ok' | 'warn' | 'bad' } {
  const c = o.counts
  const parts: string[] = []
  if (c.refused > 0) {
    const first = o.lines.find((l) => l.status === 'refused')
    parts.push(plural(c.refused, 'line') + ' refused' + (first ? ' (line ' + first.line + ': ' + first.problem + ')' : ''))
  }
  parts.push(c.ready + ' ready to apply')
  if (c.done > 0) parts.push(plural(c.done, 'line') + ' already in the job store')
  return { text: parts.join('; ') + '.', tone: c.refused > 0 ? (c.ready > 0 ? 'warn' : 'bad') : c.ready > 0 ? 'ok' : 'warn' }
}

// appliedText is the line after an Apply.
export function appliedText(o: ResolveOut): string {
  const w = o.written ?? 0
  const refused = o.counts.refused > 0 ? ' ' + plural(o.counts.refused, 'line') + ' refused, not written: fix them and apply again.' : ''
  return plural(w, 'record') + ' written to the job store as resolved by hand; nothing was sent to OPERA Cloud.' + refused
}

// sortedLines puts the refused lines first, then the ready ones, then the ones already done.
export function sortedLines(lines: ResolveLine[]): ResolveLine[] {
  const rank = { refused: 0, ready: 1, done: 2 }
  return [...lines].sort((a, b) => rank[a.status] - rank[b.status] || a.line - b.line)
}

// isResolved: the Pending list row belongs to a record the job store holds as resolved by hand
// (keys from ResolvedByHand: "reservation|<V5 ID>", "block|<code>", "ar|<V5 AR number>").
export function isResolved(i: Issue, keys: Set<string>): boolean {
  if (i.srcId && keys.has(i.entity + '|' + i.srcId)) return true
  return i.field === 'mfARNumber' && !!i.code && keys.has('ar|' + i.code)
}

// hideResolved leaves out the Pending list rows of records resolved by hand since the post (user,
// 2026-11-14); problems.json itself is not changed.
export function hideResolved(issues: Issue[], keys: string[]): { rows: Issue[]; hidden: number } {
  if (keys.length === 0) return { rows: issues, hidden: 0 }
  const set = new Set(keys)
  const rows = issues.filter((i) => !isResolved(i, set))
  return { rows, hidden: issues.length - rows.length }
}

// arTemplateValues are the account numbers of the AR ledger's waiting lines (key
// "<account number>/<invoice number>"), once each.
export function arTemplateValues(rows: { key: string; status: string }[] | undefined): string[] {
  const out: string[] = []
  for (const r of rows ?? []) {
    if (r.status !== 'Waiting') continue
    const no = r.key.split('/')[0]
    if (no && !out.includes(no)) out.push(no)
  }
  return out
}
