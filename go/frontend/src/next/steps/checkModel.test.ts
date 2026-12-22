// Run with `npm test` (node --test; Node strips the types, no extra package).
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { groupErrors } from './checkModel.ts'

const issue = (srcId: string, entity: string, code: string, problem: string, severity = 'error') => ({
  code, entity, field: 'rateCode', file: `${srcId}.xml`, problem, severity, srcId,
})

// Phase 61a: a rate that OPERA Cloud has but does not sell on the business date. The message is
// the resolver's (go/internal/transform/resolve.go). A mapping does not solve it, so the check
// must not send the user to the Map step; a reservation only gets a warning.
test('a rate not on sale is no mapping problem', () => {
  const notOnSale = (rate: string, period: string) =>
    `RatePlanMapping.json: V5 code "${rate}": the rate exists in OPERA Cloud but is not on sale (sell period ${period})`
  const groups = groupErrors([
    issue('B1', 'block', 'PROMO', notOnSale('PROMO', '2025-03-01 to 2025-03-31')),
    issue('B2', 'block', 'OLD', notOnSale('OLD', '2024-01-01 to 2024-12-31')),
    issue('B3', 'block', 'NOSUCH', 'RatePlanMapping.json: V5 code "NOSUCH": no mapping and not in the cloud catalogue'),
    issue('R1', 'reservation', 'PROMO', 'rate "PROMO": the rate exists in OPERA Cloud but is not on sale; the reservation is posted with it', 'warning'),
  ])
  assert.deepEqual(groups.map((g) => [g.kind, g.records, g.codes]), [
    ['map', 1, ['NOSUCH']],
    ['other', 2, []],
  ])
})
