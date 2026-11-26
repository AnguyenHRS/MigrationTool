// Run with `npm test` (node --test; Node strips the types, no extra package).
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { fileBar, fileKindLine, fileKindRows, folderLine, planned, progressOf, totalsOf, type PostBatch } from './postProgress.ts'

const dry = { profiles: { planned: 3000, fromReservations: 0 }, reservations: { planned: 10 }, cancels: 0 }

test('live batch: running totals per kind, nothing kept back counted while posting', () => {
  const batch: PostBatch = { counts: { profile: { created: 1, matched: 2, failed: 1, waiting: 1 } }, lines: [] }
  const p = progressOf(batch, undefined, dry, true)
  assert.deepEqual(
    p.map((k) => [k.kind, k.total, k.done, k.created, k.failed, k.waiting, k.kept]),
    [
      ['profile', 3000, 3, 1, 1, 1, 0],
      ['reservation', 10, 0, 0, 0, 0, 0],
    ],
  )
  assert.deepEqual(totalsOf(p), { sent: 1, failed: 1, left: 1, already: 2 })
})

test('a later batch replaces the earlier one (totals, not changes)', () => {
  const first: PostBatch = { counts: { profile: { created: 5 } }, lines: [] }
  const later: PostBatch = { counts: { profile: { created: 9 } }, lines: [] }
  assert.equal(progressOf(first, undefined, dry, true)[0].done, 5)
  assert.equal(progressOf(later, undefined, dry, true)[0].done, 9)
})

test('after the post: the summary decides, with the records not sent', () => {
  const sum = { profiles: { created: 1, skipped: 3, invalid: 1 }, reservations: { waiting: 2, unfinished: 1 }, notSent: { profiles: 2995 } }
  const batch: PostBatch = { counts: { profile: { created: 99 } }, lines: [] }
  const p = progressOf(batch, sum, dry, false)
  const prof = p.find((k) => k.kind === 'profile')!
  assert.deepEqual([prof.done, prof.created, prof.failed, prof.kept], [4, 1, 1, 2995])
  assert.deepEqual(totalsOf(p), { sent: 1, failed: 1, left: 2998, already: 3 })
})

test('no dry run and no post: no tiles', () => {
  assert.deepEqual(progressOf(undefined, undefined, undefined, false), [])
})

test('3,000-record batch is cheap', () => {
  const batch: PostBatch = { counts: { profile: { created: 1 } }, lines: [] }
  const t0 = performance.now()
  for (let i = 0; i < 3000; i++) progressOf(batch, undefined, dry, true)
  assert.ok(performance.now() - t0 < 500)
})

test('planned counts the records whose failed steps are sent again (phase 35c)', () => {
  const d = { profiles: { planned: 0, skipped: 1, retries: 1 }, reservations: { planned: 2, updates: 1, retries: 1 } }
  assert.equal(planned(d, 'profiles'), 1)
  assert.equal(planned(d, 'reservations'), 4)
})

test('phase 39c: the result in files, one kind per file, the kinds add up to the files processed', () => {
  // PDXSIN-UAT run 20261126-115920: 25 reservation files; their guest profiles are not counted.
  const sum = { filesProcessed: 25, fileKinds: { reservation: { created: 9, skipped: 13, failed: 3 } }, profiles: { skipped: 74 } }
  assert.equal(fileKindLine(sum), '25 files processed. Reservations: 9 created · 13 already in OPERA Cloud · 3 failed.')
  const two = { filesProcessed: 4, fileKinds: { block: { created: 1, waiting: 1 }, reservation: { skipped: 2 } } }
  assert.equal(fileKindLine(two), '4 files processed. Blocks: 1 created · 0 already in OPERA Cloud · 0 failed · 1 waiting. Reservations: 0 created · 2 already in OPERA Cloud · 0 failed.')
  assert.equal(fileKindLine({ reservations: { created: 1 } }), '')
})

test('phase 39c: every folder is named with its count', () => {
  const moved = { Failed: Array(16).fill('f'), Pending: Array(9).fill('p') }
  assert.equal(folderLine(moved, 0, 0), 'Files moved (25): Success 0 · Failed 16 · Pending 9 · UPDATE 0 · Ignore 0.')
  assert.equal(folderLine({ Success: ['a'] }, 2, 3), 'Files moved (1): Success 1 · Failed 0 · Pending 0 · UPDATE 0 · Ignore 0; 2 from Failed, UPDATE or Pending to Success (every record done now); 3 left in the folder (not sent: the post was stopped).')
})

test('phase 39c: the bar counts files, never past the total', () => {
  assert.equal(fileBar({ counts: {}, lines: [] }), undefined)
  assert.deepEqual(fileBar({ counts: {}, lines: [], files: 12, filesTotal: 25 }), { done: 12, total: 25 })
  assert.deepEqual(fileBar({ counts: {}, lines: [], files: 27, filesTotal: 25 }), { done: 25, total: 25 })
})

test('the Last post lines: one row per kind, its tone from failed and waiting', () => {
  const sum = { filesProcessed: 400, fileKinds: { reservation: { created: 227, skipped: 94, failed: 75, waiting: 3, setAside: 1 }, profile: { created: 2 } } }
  assert.deepEqual(fileKindRows(sum), {
    processed: 400,
    rows: [
      { label: 'Profiles', text: '2 created · 0 already in OPERA Cloud · 0 failed', tone: 'ok' },
      { label: 'Reservations', text: '227 created · 94 already in OPERA Cloud · 75 failed · 3 waiting · 1 set aside (UPDATE)', tone: 'bad' },
    ],
  })
  assert.equal(fileKindRows({}), undefined)
})
