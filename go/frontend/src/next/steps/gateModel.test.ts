// Run with `npm test` (node --test; Node strips the types, no extra package).
// Phase 56c: the Post gate belongs to its hotel and folder; Check and Review start by themselves
// only on the gate of the folder open now, once per folder and round.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { gateFor, gateKey, shouldAutoCheck, shouldAutoDryRun, takeAnswer, type Tagged } from './gateModel.ts'

type G = { validated: boolean; dryRun: boolean; files: number }
const notChecked: G = { validated: false, dryRun: false, files: 30800 }
const checked: G = { validated: true, dryRun: false, files: 30800 }

const oldKey = gateKey('PDXSIN-PRD', 'hotels/PDXSIN-PRD/small')
const newKey = gateKey('PDXSIN-PRD', 'hotels/PDXSIN-PRD/export')
const oldGate: Tagged<G> = { key: oldKey, gate: notChecked }

test('a folder change clears the gate until the new one arrives', () => {
  assert.equal(gateFor(oldGate, oldKey), notChecked)
  assert.equal(gateFor(oldGate, newKey), undefined)
})

test('a hotel change clears the gate, even for a folder of the same name', () => {
  const a = gateKey('HRSSG-UAT', 'export')
  const b = gateKey('PDXSIN-UAT', 'export')
  assert.equal(gateFor({ key: a, gate: checked }, b), undefined)
  assert.equal(gateFor(undefined, a), undefined)
})

test('a late answer for the old folder is dropped, the answer for the folder open now is taken', () => {
  assert.equal(takeAnswer(oldKey, newKey), false)
  assert.equal(takeAnswer(newKey, newKey), true)
})

// The PDXSIN-PRD case of 2026-12-03: the folder changed while the old folder's gate was held.
// Check starts only once the new gate is there, in the new round, and not again after it ran.
test('Check starts once and only after the new gate', () => {
  const base = { active: true, folder: 'hotels/PDXSIN-PRD/export', busy: false, otherTask: false, autoFor: 'hotels/PDXSIN-PRD/small|3' }
  // Folder changed, PostGate of the new folder still hashing: the old gate is not seen.
  assert.equal(shouldAutoCheck({ ...base, gate: gateFor(oldGate, newKey), autoKey: base.folder + '|3' }), false)
  // The new gate and the new round arrive together: one start.
  const g = gateFor({ key: newKey, gate: notChecked }, newKey)
  assert.equal(shouldAutoCheck({ ...base, gate: g, autoKey: base.folder + '|4' }), true)
  // It ran for this folder and round (not clean): no second start.
  assert.equal(shouldAutoCheck({ ...base, gate: g, autoFor: base.folder + '|4', autoKey: base.folder + '|4' }), false)
  // A check that holds, an empty folder, a busy step or another task: no start.
  assert.equal(shouldAutoCheck({ ...base, gate: checked, autoKey: base.folder + '|4' }), false)
  assert.equal(shouldAutoCheck({ ...base, gate: { ...notChecked, files: 0 }, autoKey: base.folder + '|4' }), false)
  assert.equal(shouldAutoCheck({ ...base, gate: g, busy: true, autoKey: base.folder + '|4' }), false)
  assert.equal(shouldAutoCheck({ ...base, gate: g, otherTask: true, autoKey: base.folder + '|4' }), false)
  assert.equal(shouldAutoCheck({ ...base, gate: g, active: false, autoKey: base.folder + '|4' }), false)
})

test('Review starts its dry run once and only on the new gate', () => {
  const base = { active: true, folder: 'export', busy: false, otherTask: false, autoFor: '', autoKey: 'export|2', planChange: '' }
  const oldChecked: Tagged<G> = { key: gateKey('H', 'old'), gate: checked }
  assert.equal(shouldAutoDryRun({ ...base, gate: gateFor(oldChecked, gateKey('H', 'export')) }), false)
  assert.equal(shouldAutoDryRun({ ...base, gate: checked }), true)
  assert.equal(shouldAutoDryRun({ ...base, gate: checked, autoFor: 'export|2' }), false)
  assert.equal(shouldAutoDryRun({ ...base, gate: notChecked }), false)
  assert.equal(shouldAutoDryRun({ ...base, gate: { ...checked, dryRun: true } }), false)
  assert.equal(shouldAutoDryRun({ ...base, gate: checked, planChange: 'The dry run was made with Cancel reservations on' }), false)
})
