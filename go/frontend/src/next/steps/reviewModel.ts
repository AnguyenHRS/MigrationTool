// Pure helpers of Step 4 Review (phase 20n): the one outcome line of a dry run and the records
// it does not send, grouped by their reason.
import type { Tone } from '../parts'

// plural as in checkModel, kept here so the node tests load this file on its own.
const plural = (n: number, one: string, many = one + 's') => `${n} ${n === 1 ? one : many}`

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
  create: number // new in OPERA Cloud: created by the post
  update: number // in OPERA Cloud already, the changed export sent as an update
  send: number // create + update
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
      return { name, create: n('planned'), update: n('updates'), send: n('planned') + n('updates'), invalid: n('invalid'), waiting: n('waiting'), title }
    })
    .filter((k) => k.title !== '')
}

// A skipped record the post still sends something for (orchestrator plan.go reasons): the
// changed export as an update, or the failed or unfinished later steps again.
const updateReason = /sent as an update/i
const retryReason = /steps sent again/i

// skippedSplit sorts the skipped records into what the post still sends (an update, or only the
// steps again) and what it does not send at all. A record both updated and with steps again
// counts as an update.
export function skippedSplit(skipped: Skipped[]): { updates: Skipped[]; retries: Skipped[]; notSent: Skipped[] } {
  const out = { updates: [] as Skipped[], retries: [] as Skipped[], notSent: [] as Skipped[] }
  for (const s of skipped) {
    if (updateReason.test(s.reason)) out.updates.push(s)
    else if (retryReason.test(s.reason)) out.retries.push(s)
    else out.notSent.push(s)
  }
  return out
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

// planOutcome is the one line that says what the dry run plans: the records to create and to
// update (user 2026-11-28: "0 to send" beside an update was wrong), the records whose failed
// steps are sent again, the cancels and reinstates, the records not sent (with their reasons),
// those with errors and those waiting. An updated record is not counted as not sent. The cancels
// and reinstates are in the summary's `operations` (a summary from before 20x had `cancels` at
// the top).
export function planOutcome(s: Counts): { line: string; tone: Tone; send: number; errors: number } {
  const kinds = kindCounts(s)
  const create = kinds.reduce((t, k) => t + k.create, 0)
  const update = kinds.reduce((t, k) => t + k.update, 0)
  const invalid = kinds.reduce((t, k) => t + k.invalid, 0)
  const waiting = kinds.reduce((t, k) => t + k.waiting, 0)
  const ops = (s.operations ?? {}) as { cancels?: number; reinstates?: number }
  const cancels = typeof ops.cancels === 'number' ? ops.cancels : typeof s.cancels === 'number' ? s.cancels : 0
  const reinstates = typeof ops.reinstates === 'number' ? ops.reinstates : 0
  const split = skippedSplit((s.skipped as Skipped[] | undefined) ?? [])
  const errors = ((s.problems as { errors?: number } | undefined)?.errors ?? 0) as number
  const parts = [`${create} to create`, `${update} to update`]
  if (split.retries.length) parts.push(`${plural(split.retries.length, 'record')} with failed steps sent again`)
  if (cancels) parts.push(`${plural(cancels, 'reservation')} to cancel`)
  if (reinstates) parts.push(`${plural(reinstates, 'reservation')} to reinstate`)
  if (split.notSent.length) {
    const why = skippedGroups(split.notSent)
      .map((g) => `${g.count} ${g.reason}`)
      .join(', ')
    parts.push(`${split.notSent.length} not sent (${why})`)
  }
  if (invalid) parts.push(`${invalid} with errors`)
  if (waiting) parts.push(`${waiting} waiting`)
  const tone: Tone = errors > 0 || invalid > 0 ? 'bad' : waiting > 0 ? 'warn' : 'ok'
  return { line: parts.join(' · '), tone, send: create + update + split.retries.length, errors }
}
