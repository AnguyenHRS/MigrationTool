// Step 5's progress (phase 32a; counted per file by folder since 41b). While a post runs, the Go
// side sends "post-batch" events at most every 200 ms: running totals and the last log lines.
// Pure, so the card only draws, and `npm test` checks it without the app (postProgress.test.ts).
//
// Phase 41b (user, 2026-11-27): the card counts files only, by the folder the sort moves them to,
// folded into three groups: Success; Failed (Failed and Failed_update); Pending (Pending, UPDATE
// and Ignore). Before 41b the Details tiles divided the records done (those already in OPERA Cloud
// included) by the dry run's records to send (713 / 266), and the bar stood still while the
// guests inside reservation files were created.

export type Counts = Record<string, number>

export interface FolderCounts {
  success: number
  failed: number
  pending: number
}

export interface PostBatch {
  counts: Record<string, Counts> // kind -> outcome -> records
  lines: string[] // the last log lines
  pausedReason?: string // why OPERA Cloud's outage paused the post (phase 32f); '' or absent: not
  files?: number // files processed so far (phase 39c)
  filesTotal?: number // files the post takes (the limit applied); 0 or absent: not known yet
  folders?: FolderCounts // the files processed so far by folder group (phase 41b)
  final?: boolean // folders are the post's exact outcomes (files.json), the numbers the sort moves
  stage?: string // the stage running: profiles, packages, rates, blocks, reservations, steps, cancels, stays
  stageDone?: number
  stageTotal?: number // 0: not known (the steps after the reservations)
}

// The kinds of the post and their section in the summaries.
export const kinds: { kind: string; section: string; label: string }[] = [
  { kind: 'profile', section: 'profiles', label: 'Profiles' },
  { kind: 'package', section: 'packages', label: 'Packages' },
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

const n = (c: Counts | undefined, ...keys: string[]) => keys.reduce((t, k) => t + (c?.[k] ?? 0), 0)

// fileFolders is a summary's files per kind and folder group (phase 41b); undefined for a summary
// from before 41b or an interrupted post.
function fileFolders(sum: Record<string, unknown> | undefined): Record<string, Counts> | undefined {
  return sum?.fileFolders as Record<string, Counts> | undefined
}

export interface FolderTiles extends FolderCounts {
  processed: number // the three groups together
  total: number // the files the post takes (live), else processed
  final: boolean // the exact numbers the sort moves (after the post, or once Go sent them)
}

// folderTiles gives the Posting card's three tiles: from the live batch while posting, else from
// the summary shown; undefined when neither has file counts.
export function folderTiles(batch: PostBatch | undefined, sum: Record<string, unknown> | undefined, busy: boolean): FolderTiles | undefined {
  if (busy) {
    const f = batch?.folders ?? { success: 0, failed: 0, pending: 0 }
    const processed = f.success + f.failed + f.pending
    return { ...f, processed, total: Math.max(batch?.filesTotal ?? 0, processed), final: !!batch?.final }
  }
  const ff = fileFolders(sum)
  if (!ff) return undefined
  const t = { success: 0, failed: 0, pending: 0 }
  for (const c of Object.values(ff)) {
    t.success += c.success ?? 0
    t.failed += c.failed ?? 0
    t.pending += c.pending ?? 0
  }
  const processed = t.success + t.failed + t.pending
  return { ...t, processed, total: processed, final: true }
}

// fileBar is the progress bar while posting: files processed of the files the post takes;
// undefined until the post said how many it takes.
export function fileBar(batch: PostBatch | undefined): { done: number; total: number } | undefined {
  const total = batch?.filesTotal ?? 0
  if (total <= 0) return undefined
  const done = batch?.folders ? batch.folders.success + batch.folders.failed + batch.folders.pending : batch?.files ?? 0
  return { done: Math.min(done, total), total }
}

const stageNames: Record<string, string> = {
  cards: 'Reading the card numbers, nothing sent yet',
  files: 'Reading the files, nothing sent yet',
  profiles: 'Profiles, with the guests inside reservation and block files',
  packages: 'Packages',
  rates: 'Rates',
  blocks: 'Blocks',
  reservations: 'Reservations',
  steps: 'Block links, room routing, shares and check-ins',
  cancels: 'Cancellations',
  stays: 'Stay history',
}

// stageLine names the stage running and its progress: "Reservations: 120 of 566"; '' before the
// first stage. The steps after the reservations have no total: their files are counted at the end.
export function stageLine(batch: PostBatch | undefined): string {
  const s = batch?.stage
  if (!s) return ''
  const name = stageNames[s] ?? s
  const total = batch?.stageTotal ?? 0
  return total > 0 ? `${name}: ${Math.min(batch?.stageDone ?? 0, total)} of ${total}` : `${name}…`
}

// One row of the end-of-post summary: the records of one kind (every record inside the files,
// user 2026-11-27: sharers, guests and older versions included).
export interface RecordRow {
  label: string
  created: number // created by this post (cancelled, for cancels)
  already: number // in OPERA Cloud already: found, done before, or set aside
  updated: number // in OPERA Cloud already, updated from a newer export
  updateFailed: number // in OPERA Cloud already, the update refused
  failed: number // not in OPERA Cloud: refused or invalid
  waiting: number // waits (a profile, a block, the business date) or its answer was lost
  ignored: number // nothing to migrate: the stay is over, cancelled or lost in OPERA Cloud
  notSent: number // kept back by the limit or a stop
  note?: string // profiles: how many came from inside reservation and block files; reservations: how many were reinstated
}

// recordRows gives the summary's rows, one per kind the post had; [] without a summary.
export function recordRows(sum: Record<string, unknown> | undefined): RecordRow[] {
  if (!sum) return []
  const notSent = (sum.notSent as Counts | undefined) ?? {}
  const rows: RecordRow[] = []
  for (const k of kinds) {
    const c = sum[k.section] as Counts | undefined
    if (!c || typeof c !== 'object') continue
    const updateFailed = n(c, 'updateFailed')
    const row: RecordRow = {
      label: k.label,
      created: n(c, 'created', 'cancelled'),
      already: n(c, 'matched', 'skipped', 'existing'),
      updated: n(c, 'updated'),
      updateFailed,
      failed: Math.max(0, n(c, 'failed', 'invalid') - updateFailed),
      waiting: n(c, 'waiting', 'unfinished'),
      ignored: n(c, 'past', 'ignored', 'notInCloud'),
      notSent: notSent[k.section] ?? 0,
    }
    if (k.section === 'profiles' && n(c, 'fromReservations') > 0) row.note = `${n(c, 'fromReservations')} from inside reservation or block files`
    // Phase 59f: reinstated in OPERA Cloud (the tool had cancelled them, V5 has them active again);
    // each is also counted in Updated or Already.
    if (k.section === 'reservations' && n(c, 'reinstated') > 0) row.note = `${n(c, 'reinstated')} reinstated (cancelled in OPERA Cloud, active again in V5)`
    const all = row.created + row.already + row.updated + row.updateFailed + row.failed + row.waiting + row.ignored + row.notSent
    if (all > 0) rows.push(row)
  }
  return rows
}

// updateTotals adds the updates of every kind: the summary's "Updates" line.
export function updateTotals(rows: RecordRow[]): { updated: number; failed: number } {
  return rows.reduce((t, r) => ({ updated: t.updated + r.updated, failed: t.failed + r.updateFailed }), { updated: 0, failed: 0 })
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

// fileRows gives the files per kind of the summary, by folder group; [] before 41b.
export function fileRows(sum: Record<string, unknown> | undefined): { label: string; success: number; failed: number; pending: number }[] {
  const ff = fileFolders(sum)
  if (!ff) return []
  return fileKindLabels.filter(([k]) => ff[k]).map(([k, label]) => ({ label, success: ff[k].success ?? 0, failed: ff[k].failed ?? 0, pending: ff[k].pending ?? 0 }))
}

const csvCell = (v: string | number) => {
  const s = String(v)
  return /[",\r\n]/.test(s) ? '"' + s.replace(/"/g, '""') + '"' : s
}

// summaryCsv is the summary window's Export CSV: the files per kind and folder, then the records
// per kind. No card data, no bodies: counts only.
export function summaryCsv(sum: Record<string, unknown> | undefined): string {
  const lines: (string | number)[][] = [['Run', String(sum?.run ?? '')], [], ['Files', 'Success', 'Failed', 'Pending', 'Total']]
  const files = fileRows(sum)
  for (const f of files) lines.push([f.label, f.success, f.failed, f.pending, f.success + f.failed + f.pending])
  const t = folderTiles(undefined, sum, false)
  if (t) lines.push(['All files', t.success, t.failed, t.pending, t.processed])
  lines.push([], ['Records', 'Created', 'Already in OPERA Cloud', 'Updated', 'Update failed', 'Failed', 'Waiting', 'Nothing to migrate', 'Not sent', 'Note'])
  for (const r of recordRows(sum)) lines.push([r.label, r.created, r.already, r.updated, r.updateFailed, r.failed, r.waiting, r.ignored, r.notSent, r.note ?? ''])
  return lines.map((l) => l.map(csvCell).join(',')).join('\r\n') + '\r\n'
}

// folderLine is the line under the summary: the files moved into each real folder, then the files
// the sort moved on to Success and the ones a stop left in the folder.
export function folderLine(moved: Record<string, string[] | undefined> | undefined, settled: number, left: number): string {
  const c = (sub: string) => moved?.[sub]?.length ?? 0
  const subs = ['Success', 'Failed', 'Pending', 'UPDATE', 'Ignore']
  const total = subs.reduce((t, s) => t + c(s), 0)
  return (
    `Files moved (${total}): ` +
    subs.map((s) => `${s} ${c(s)}`).join(' · ') +
    (settled ? `; ${settled} from Failed, UPDATE or Pending to Success (every record done now)` : '') +
    (left ? `; ${left} left in the folder (not sent: the post was stopped)` : '') +
    '.'
  )
}
