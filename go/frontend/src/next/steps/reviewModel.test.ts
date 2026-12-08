// Run with `npm test` (node --test; Node strips the types, no extra package).
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { kindCounts, planOutcome, skippedSplit } from './reviewModel.ts'

// HRSSG-UAT dry run 20261128-150255 (user, 2026-11-28: Review read "0 sent" while one update
// went out): one reservation in OPERA Cloud whose changed export is sent as an update, with a
// failed check-in sent again; its profile already there.
const hrssg = {
  mode: 'dry-run',
  operations: { arAccounts: 0, cancels: 0, shares: 0 },
  profiles: { invalid: 0, planned: 0, skipped: 1, waiting: 0 },
  reservations: { invalid: 0, planned: 0, retries: 1, skipped: 1, updates: 1, waiting: 0 },
  problems: { errors: 0, warnings: 1 },
  skipped: [
    { entity: 'profile', srcId: '9480401', dstId: '8158249', file: 'a.xml', reason: 'already in OPERA Cloud as 8158249, posted 2026-11-27; not sent again' },
    {
      entity: 'reservation',
      srcId: '8480461',
      dstId: '1034390',
      file: 'b.xml',
      reason: 'already in OPERA Cloud as 1034390, posted 2026-11-28; the changed export is sent as an update; failed or unfinished steps sent again: check-in (failed: …)',
    },
  ],
}

test('an update is counted as an update, not as not sent', () => {
  const o = planOutcome(hrssg)
  assert.equal(o.line, '0 to create · 1 to update · 1 not sent (1 already in OPERA Cloud)')
  assert.equal(o.send, 1)
  assert.equal(o.tone, 'ok')
})

test('kindCounts splits create and update', () => {
  const r = kindCounts(hrssg).find((k) => k.name === 'reservations')
  assert.deepEqual([r?.create, r?.update, r?.send], [0, 1, 1])
})

test('a record with only its failed steps sent again is not "not sent"', () => {
  const sum = {
    reservations: { invalid: 0, planned: 2, retries: 1, skipped: 1, waiting: 0 },
    skipped: [{ entity: 'reservation', srcId: '1', file: 'c.xml', reason: 'already in OPERA Cloud as 9, posted 2026-11-27; not created again; failed or unfinished steps sent again: keywords' }],
  }
  const split = skippedSplit(sum.skipped)
  assert.deepEqual([split.updates.length, split.retries.length, split.notSent.length], [0, 1, 0])
  assert.equal(planOutcome(sum).line, '2 to create · 0 to update · 1 record with failed steps sent again')
})

// HRSSG-UAT dry run 20261208-143847 (phase 59f, B v3): reservation 1061692 cancelled by the tool,
// active again in V5 with a new rate: reinstated, then updated. The cancels and reinstates come
// from `operations`.
test('phase 59f: the reinstates and cancels of operations are in the plan line', () => {
  const sum = {
    operations: { arAccounts: 0, cancels: 2, reinstates: 1, shares: 0 },
    reservations: { invalid: 0, planned: 0, skipped: 1, updates: 1, waiting: 0 },
    skipped: [
      {
        entity: 'reservation',
        srcId: '8480621',
        dstId: '1061692',
        file: 'b3.xml',
        reason: 'already in OPERA Cloud as 1061692, posted 2026-12-08; the changed export is sent as an update',
      },
    ],
  }
  assert.equal(planOutcome(sum).line, '0 to create · 1 to update · 2 reservations to cancel · 1 reservation to reinstate')
  assert.equal(planOutcome({ cancels: 1 }).line, '0 to create · 0 to update · 1 reservation to cancel')
})
