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
  files?: number // files processed so far (phase 39c): their own record has a result
  filesTotal?: number // files the post takes (the limit applied); 0 or absent: not known yet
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

// Phase 39c (user, 2026-11-26): the post's result in files. Each file counts once, under the kind
// of its own record (a reservation file under Reservations; the guest profile inside it is not
// counted), so the kinds add up to the files processed. Shares, fixed charges, block links and the
// other steps are in Needs attention, Details and the error report.

export interface FileKindCounts {
  created?: number // its record created by this post
  skipped?: number // already in OPERA Cloud
  failed?: number // its record not in OPERA Cloud: refused, invalid, not readable
  waiting?: number // waits (a profile, a block, the business date) or its answer was lost
  ignored?: number // nothing left to migrate
  setAside?: number // set aside into UPDATE
}

const fileKindLabels: [string, string][] = [
  ['profile', 'Profiles'],
  ['package', 'Packages'],
  ['rate', 'Rates'],
  ['block', 'Blocks'],
  ['restriction', 'Restrictions'],
  ['reservation', 'Reservations'],
  ['stay', 'Stays'],
  ['other', 'Other files'],
]

export interface FileKindRow {
  label: string // Reservations
  text: string // 227 created · 94 already in OPERA Cloud · 75 failed · 3 waiting
  tone: 'ok' | 'warn' | 'bad'
}

// fileKindRows gives the "Last post" lines: one per kind (user, 2026-11-26: one long line ran out
// of the card), with its files created, already in OPERA Cloud and failed (waiting, ignored and
// set aside only when there are some), and the files processed; undefined when the summary has no
// fileKinds (a post before 39c, an interrupted one).
export function fileKindRows(sum: Record<string, unknown> | undefined): { processed?: number; rows: FileKindRow[] } | undefined {
  const kinds = sum?.fileKinds as Record<string, FileKindCounts> | undefined
  if (!kinds) return undefined
  const rows: FileKindRow[] = []
  for (const [kind, label] of fileKindLabels) {
    const c = kinds[kind]
    if (!c) continue
    const bits = [`${c.created ?? 0} created`, `${c.skipped ?? 0} already in OPERA Cloud`, `${c.failed ?? 0} failed`]
    if (c.waiting) bits.push(`${c.waiting} waiting`)
    if (c.ignored) bits.push(`${c.ignored} ignored`)
    if (c.setAside) bits.push(`${c.setAside} set aside (UPDATE)`)
    rows.push({ label, text: bits.join(' · '), tone: c.failed ? 'bad' : c.waiting ? 'warn' : 'ok' })
  }
  return { processed: sum?.filesProcessed as number | undefined, rows }
}

// fileKindLine is the same as one line of text (the run's report, tests); '' without fileKinds.
export function fileKindLine(sum: Record<string, unknown> | undefined): string {
  const r = fileKindRows(sum)
  if (!r) return ''
  const n = r.processed
  return (n !== undefined ? `${n} file${n === 1 ? '' : 's'} processed. ` : '') + r.rows.map((x) => `${x.label}: ${x.text}`).join('. ') + (r.rows.length ? '.' : '')
}

// folderLine is the second line: the files moved into each folder, every folder named, then the
// files the sort moved on to Success and the ones a stop left in the folder.
export function folderLine(moved: Record<string, string[] | undefined> | undefined, settled: number, left: number): string {
  const n = (sub: string) => moved?.[sub]?.length ?? 0
  const subs = ['Success', 'Failed', 'Pending', 'UPDATE', 'Ignore']
  const total = subs.reduce((t, s) => t + n(s), 0)
  return (
    `Files moved (${total}): ` +
    subs.map((s) => `${s} ${n(s)}`).join(' · ') +
    (settled ? `; ${settled} from Failed, UPDATE or Pending to Success (every record done now)` : '') +
    (left ? `; ${left} left in the folder (not sent: the post was stopped)` : '') +
    '.'
  )
}

// fileBar is the progress bar while posting: files processed of the files the post takes;
// undefined until the post said how many it takes.
export function fileBar(batch: PostBatch | undefined): { done: number; total: number } | undefined {
  const total = batch?.filesTotal ?? 0
  if (total <= 0) return undefined
  return { done: Math.min(batch?.files ?? 0, total), total }
}
