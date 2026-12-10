// Run with `npm test` (node --test; Node strips the types, no extra package).
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { ignoreReason } from './validateModel.ts'

test('Ignore reason: the past-stay warning, not the first "not migrated" one (psmcq 27939203)', () => {
  const problems = [
    'not read by the tool: this data is not migrated',
    'reservation departs 2026-11-24, on or before the business date 2026-11-25: the stay is over, not migrated (Ignore)',
  ]
  assert.equal(problems.find((p) => ignoreReason.test(p)), problems[1])
})

test('Ignore reason: a package with no detail left', () => {
  assert.ok(ignoreReason.test('no package detail left to migrate; package not migrated'))
  assert.ok(!ignoreReason.test('trace dated 2026-10-11, before the business date 2026-11-25: not migrated'))
})

test('Ignore reason: an older message of a profile or block (phase 59a)', () => {
  const problems = [
    'not read by the tool: this data is not migrated',
    'older message (OXI label 100) of the profile: not posted (Ignore); the newest message is C:/x/ajm.profile.200.xml (label 200)',
  ]
  assert.equal(problems.find((p) => ignoreReason.test(p)), problems[1])
})

test('Ignore reason: an older message of a reservation, rate plan or package (phase 59i)', () => {
  for (const what of ['reservation', 'rate plan', 'package']) {
    const p = `older message (OXI label 4) of the ${what}: not posted (Ignore); the newest message is C:/x/new.xml (label 7)`
    assert.ok(ignoreReason.test(p), p)
  }
  assert.ok(ignoreReason.test('share action message (share link only) (OXI label 9) of the reservation: not posted (Ignore); the newest message is C:/x/new.xml (label 7)'))
})
