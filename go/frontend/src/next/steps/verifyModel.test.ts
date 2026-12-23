// Run with `npm test` (node --test; Node strips the types, no extra package).
// Phase 62c: the check "Ledgers match V5" and what can be done with each ledger on Step 6.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { inHouseActions, ledgerActions, ledgerDecision, openChecks, outcome } from './verifyModel.ts'

const check = (id: string, pass: boolean, link = '') => ({ id, label: id, pass, detail: '', link })
const ledger = (kind: string, label: string, situation: string, pass: boolean) =>
  ({ kind, label, situation, pass, detail: '', notUsed: situation === 'notUsed' || situation === 'inUse', differences: 0, errors: 0, leftOut: 0, rows: [] })
const result = (checks: unknown[], ledgers: unknown[]) => ({ checks, ledgers, extract: 'x.csv' }) as unknown as Parameters<typeof openChecks>[0]

const passing = ['posted', 'explains', 'matches', 'fresh', 'open'].map((id) => check(id, true))
const guest = ledger('guest-ledger', 'Guest ledger', 'matches', true)
const deposit = ledger('deposit-ledger', 'Deposit ledger', 'differs', false)
const ar = ledger('ar-ledger', 'AR ledger', 'notCompared', false)

test('the ledger check opens the first ledger that fails, not Availability balance', () => {
  const r = result([...passing, check('ledgers', false, 'ledgers')], [guest, deposit, ar])
  const [o, ...rest] = openChecks(r)
  assert.equal(rest.length, 0)
  assert.deepEqual([o.fix, o.ledger, o.label], ['ledger', 'deposit-ledger', 'Go to Deposit ledger'])
  assert.equal(outcome(r), '1 of 6 checks open')
})

test('the read of OPERA Cloud still comes first, and the other checks keep their fix', () => {
  const checks = [check('posted', false), check('matches', false, 'availability'), check('fresh', false), check('ledgers', false, 'ledgers')]
  assert.deepEqual(
    openChecks(result(checks, [guest, deposit, ar])).map((o) => o.fix),
    ['read', 'post', 'availability', 'ledger'],
  )
})

test('no ledger in the result: the check does not lead to a wrong screen', () => {
  const [o] = openChecks(result([check('ledgers', false, 'ledgers')], []))
  assert.deepEqual([o.fix, o.ledger], ['ledger', 'guest-ledger'])
})

test('what each situation offers', () => {
  const offers = (situation: string, pass: boolean) => {
    const a = ledgerActions(ledger('ar-ledger', 'AR ledger', situation, pass) as never)
    return Object.entries(a).filter(([, on]) => on).map(([k]) => k).sort().join(' ')
  }
  assert.equal(offers('notCompared', false), 'go notUsed')
  assert.equal(offers('outdated', false), 'go notUsed')
  assert.equal(offers('differs', false), 'accept go notUsed')
  assert.equal(offers('accepted', true), 'go withdraw')
  assert.equal(offers('notUsed', true), 'go takeOff')
  assert.equal(offers('inUse', false), 'go takeOff')
  assert.equal(offers('matches', true), 'go')
  assert.equal(offers('unknown', false), 'go') // nothing is known: nothing may be decided
})

test('an acceptance that does not count now says so, and can be withdrawn', () => {
  const l = (situation: string, more: object) => ({ ...ledger('deposit-ledger', 'Deposit ledger', situation, situation === 'accepted'), decidedAt: 'x', ...more }) as never
  assert.equal(ledgerDecision(l('accepted', { reason: 'checked' }), 'today'), 'Accepted today')
  assert.equal(ledgerDecision(l('outdated', { reason: 'checked' }), 'today'), 'The acceptance of today does not count now')
  assert.equal(ledgerActions(l('outdated', { reason: 'checked' })).withdraw, true)
  assert.equal(ledgerDecision(l('inUse', { notUsed: true }), 'today'), 'Marked as not used today')
  assert.equal(ledgerDecision(l('differs', { decidedAt: undefined }), ''), '')
})

test('the in-house check: read again when the read is old, else In-house reservations', () => {
  const fix = (situation: string) => {
    const r = { ...result([check('inHouse', false, 'inhouse')], []), inHouse: { situation } } as never
    const [o] = openChecks(r)
    return [o.fix, o.label]
  }
  assert.deepEqual(fix('stale'), ['read', 'Read OPERA Cloud again'])
  for (const s of ['noExtract', 'differs', 'inUse', 'unknown']) assert.deepEqual(fix(s), ['inhouse', 'In-house reservations'], s)
})

test('only differences on a fresh read can be accepted', () => {
  for (const s of ['noExtract', 'stale', 'inUse', 'unknown', 'matches', 'noGuests']) assert.equal(inHouseActions({ situation: s } as never).accept, false, s)
  assert.deepEqual(inHouseActions({ situation: 'differs' } as never), { accept: true, withdraw: false })
  assert.deepEqual(inHouseActions({ situation: 'accepted', reason: 'seen' } as never), { accept: false, withdraw: true })
})
