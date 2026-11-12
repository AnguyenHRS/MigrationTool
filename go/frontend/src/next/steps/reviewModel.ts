// Pure helpers of Step 4 Review (phase 20n): the one outcome line of a dry run and the records
// it does not send, grouped by their reason.
import type { Tone } from '../parts'
import { plural } from './checkModel'

type Counts = Record<string, unknown>

// One record the dry run does not send, with the reason (orchestrator.SkippedItem, phase 20t).
export interface Skipped {
  dstId?: string
  entity: string
  file: string
  reason: string
  srcId: string
}

// The summary sections that are not record kinds: `operations` holds the optional operations
// (20x) and `problems` the error and warning counts.
const notKinds = new Set(['operations', 'problems'])

export interface KindCount {
  name: string
  send: number // created or updated by the post
  invalid: number // not sent: errors
  waiting: number // not sent: a profile or block it needs is not there
  title: string // every count of the section, for the hover text
}

// kindCounts reads each record kind of a dry-run summary (profiles, reservations, blocks, …).
export function kindCounts(s: Counts): KindCount[] {
  return Object.entries(s)
    .filter(([name, v]) => !notKinds.has(name) && v && typeof v === 'object' && !Array.isArray(v))
    .map(([name, v]) => {
      const c = v as Record<string, unknown>
      const n = (k: string) => (typeof c[k] === 'number' ? (c[k] as number) : 0)
      const title = Object.entries(c)
        .filter(([, x]) => typeof x === 'number')
        .map(([k, x]) => `${k} ${x}`)
        .join(', ')
      return { name, send: n('planned') + n('updates'), invalid: n('invalid'), waiting: n('waiting'), title }
    })
    .filter((k) => k.title !== '')
}

// The reasons of the records not sent, as the planner writes them (orchestrator plan.go).
const reasonKinds: [RegExp, string][] = [
  [/already in OPERA Cloud/i, 'already in OPERA Cloud'],
  [/set aside to UPDATE/i, 'set aside to UPDATE'],
  [/cancelled in V5/i, 'cancelled before the business date'],
  [/stay is over/i, 'stay over'],
]

export interface SkippedGroup {
  reason: string
  count: number
}

// skippedGroups counts the records not sent per kind of reason, largest first.
export function skippedGroups(skipped: Skipped[]): SkippedGroup[] {
  const m = new Map<string, number>()
  for (const s of skipped) {
    const r = reasonKinds.find(([re]) => re.test(s.reason))?.[1] ?? 'other reasons'
    m.set(r, (m.get(r) ?? 0) + 1)
  }
  return [...m.entries()].map(([reason, count]) => ({ reason, count })).sort((a, b) => b.count - a.count || a.reason.localeCompare(b.reason))
}

// planOutcome is the one line that says what the dry run plans: the records to send, the
// cancels, the records not sent (with their reasons), those with errors and those waiting.
export function planOutcome(s: Counts): { line: string; tone: Tone; send: number; errors: number } {
  const kinds = kindCounts(s)
  const send = kinds.reduce((t, k) => t + k.send, 0)
  const invalid = kinds.reduce((t, k) => t + k.invalid, 0)
  const waiting = kinds.reduce((t, k) => t + k.waiting, 0)
  const cancels = typeof s.cancels === 'number' ? s.cancels : 0
  const skipped = (s.skipped as Skipped[] | undefined) ?? []
  const errors = ((s.problems as { errors?: number } | undefined)?.errors ?? 0) as number
  const parts = [`${plural(send, 'record')} to send`]
  if (cancels) parts.push(`${plural(cancels, 'reservation')} to cancel`)
  if (skipped.length) {
    const why = skippedGroups(skipped)
      .map((g) => `${g.count} ${g.reason}`)
      .join(', ')
    parts.push(`${skipped.length} not sent (${why})`)
  }
  if (invalid) parts.push(`${invalid} with errors`)
  if (waiting) parts.push(`${waiting} waiting`)
  const tone: Tone = errors > 0 || invalid > 0 ? 'bad' : waiting > 0 ? 'warn' : 'ok'
  return { line: parts.join(' · '), tone, send, errors }
}
