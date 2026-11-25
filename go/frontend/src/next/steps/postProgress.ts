// Step 5's progress per kind (phase 32a). While a post runs, the Go side sends "post-batch"
// events at most every 200 ms: the finished records per kind and outcome so far (running
// totals) and the last log lines. After the post, the summary gives the counts. Pure, so the
// card only draws, and `npm test` checks it without the app (postProgress.test.ts).
//
// Before 32a every record was its own event, kept in an array that every draw filtered again
// per kind and outcome: a 1-record post of a folder of 3,000 files drew the card 3,000 times.

export type Counts = Record<string, number>

export interface PostBatch {
  counts: Record<string, Counts> // kind -> outcome -> records
  lines: string[] // the last log lines
  pausedReason?: string // why OPERA Cloud's outage paused the post (phase 32f); '' or absent: not
}

// The kinds of the post's events and their section in the summaries.
export const kinds: { kind: string; section: string; label: string }[] = [
  { kind: 'profile', section: 'profiles', label: 'Profiles' },
  { kind: 'package', section: 'packages', label: 'Packages' },
  { kind: 'packageGroup', section: 'packageGroups', label: 'Package groups' },
  { kind: 'rate', section: 'rates', label: 'Rates' },
  { kind: 'block', section: 'blocks', label: 'Blocks' },
  { kind: 'reservation', section: 'reservations', label: 'Reservations' },
  { kind: 'cancel', section: 'cancels', label: 'Cancels' },
  { kind: 'stay', section: 'stays', label: 'Stays' },
]

// planned is what the dry run will send of one kind: a profile inside a reservation file is not
// a record of its own (with a record limit it is never created, user 2026-11-07). A record in
// OPERA Cloud whose later steps failed or did not finish is sent again (retries, phase 35c).
export function planned(dry: Record<string, unknown> | undefined, section: string): number {
  const v = dry?.[section]
  if (typeof v === 'number') return v // cancels
  const c = v as Counts | undefined
  if (!c) return 0
  return (c.planned ?? 0) + (c.updates ?? 0) + (c.retries ?? 0) - (section === 'profiles' ? c.fromReservations ?? 0 : 0)
}

export interface KindProgress {
  kind: string
  section: string
  label: string
  total: number // the dry run's
  done: number // created, updated, found in OPERA Cloud or skipped
  created: number // sent now
  failed: number
  waiting: number // waiting or unfinished
  kept: number // not sent yet: kept back by the limit or a stop (from the summary only)
}

const sumOf = (c: Counts, keys: string[]) => keys.reduce((t, k) => t + (c[k] ?? 0), 0)

// progressOf gives the tiles: from the live batch while posting, else from the summary shown.
// Kinds with nothing planned or done are left out.
export function progressOf(
  batch: PostBatch | undefined,
  sum: Record<string, unknown> | undefined,
  dry: Record<string, unknown> | undefined,
  busy: boolean,
): KindProgress[] {
  const fromSum = !busy && !!sum
  const notSent = (sum?.notSent as Counts | undefined) ?? {}
  return kinds
    .map((k) => {
      const total = planned(dry, k.section)
      if (fromSum) {
        const c = (sum?.[k.section] as Counts | undefined) ?? {}
        const created = sumOf(c, ['created', 'updated', 'cancelled'])
        return {
          ...k,
          total,
          created,
          done: created + sumOf(c, ['matched', 'skipped']),
          failed: sumOf(c, ['failed', 'invalid']),
          waiting: sumOf(c, ['waiting', 'unfinished']),
          kept: notSent[k.section] ?? 0,
        }
      }
      // Live: every outcome the batch counts that is not failed or waiting is done.
      const c = batch?.counts[k.kind] ?? {}
      const all = sumOf(c, Object.keys(c))
      const failed = sumOf(c, ['failed', 'invalid'])
      const waiting = sumOf(c, ['waiting', 'unfinished'])
      return { ...k, total, created: sumOf(c, ['created', 'updated']), done: all - failed - waiting, failed, waiting, kept: 0 }
    })
    .filter((p) => p.total + p.done + p.failed + p.waiting + p.kept > 0)
}

export interface PostTotals {
  sent: number
  failed: number
  left: number // still to post: waiting, unfinished, not sent yet
  already: number // found in OPERA Cloud, not sent again
}

// totalsOf adds every kind together, for the one line of the main card.
export function totalsOf(progress: KindProgress[]): PostTotals {
  const add = (f: (p: KindProgress) => number) => progress.reduce((t, p) => t + f(p), 0)
  return {
    sent: add((p) => p.created),
    failed: add((p) => p.failed),
    left: add((p) => p.waiting + p.kept),
    already: add((p) => p.done - p.created),
  }
}
