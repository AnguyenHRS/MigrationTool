// Run with `npm test` (node --test; Node strips the types, no extra package).
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { ANSWER_LOST, exportText, historyText, incompleteText, NOT_KEPT, rowTitle, type SentRow } from './sentBodiesModel.ts'

const row = (o: Partial<SentRow>): SentRow => ({
  entity: 'profile', record: '49463', step: 'create', operation: 'postProfile', method: 'POST',
  path: '/crm/v1/profiles', httpStatus: '201', sentAt: 't', run: 'r1', kept: true, bodyFile: 'f.json', truncated: false, ...o,
})

test('export line: bodies and the writes without a kept body', () => {
  const o = { answerLost: 0, bodies: 1, csv: '', dir: '', incompleteRuns: [], notKept: 0, rows: 1, run: 'r1' }
  assert.equal(exportText(o), '1 body exported.')
  assert.equal(exportText({ ...o, bodies: 4, notKept: 2, rows: 6 }), '4 bodies exported, 2 body not kept (posted before the tool kept bodies).')
  assert.equal(exportText({ ...o, bodies: 0, rows: 0 }), 'Nothing was sent in run r1.')
  assert.equal(exportText({ ...o, answerLost: 1, rows: 2 }), '1 body exported, 1 write with the answer lost (may have reached OPERA Cloud).')
})

test('record history: count and not kept', () => {
  assert.equal(historyText([]), 'Nothing was sent for this record.')
  assert.equal(historyText([row({}), row({ kept: false, operation: '', bodyFile: NOT_KEPT })]), '2 accepted writes, 1 body not kept (posted before the tool kept bodies).')
  assert.equal(
    historyText([row({}), row({ kept: false, operation: '', bodyFile: ANSWER_LOST, httpStatus: '0' })]),
    '1 accepted write; 1 write with the answer lost (may have reached OPERA Cloud).',
  )
})

test('row title: operation, or method and path; an update-post job named as such', () => {
  assert.equal(rowTitle(row({})), 'profile 49463 · create · postProfile · HTTP 201')
  assert.equal(rowTitle(row({ operation: '', kept: false, bodyFile: NOT_KEPT })), 'profile 49463 · create · POST /crm/v1/profiles · HTTP 201')
  assert.equal(rowTitle(row({ operation: '', kept: false, bodyFile: ANSWER_LOST, httpStatus: '-1' })), 'profile 49463 · create · POST /crm/v1/profiles · no answer')
  assert.equal(rowTitle(row({ record: '49463|abcdef0123456789', step: 'missingData', operation: 'putProfile', httpStatus: '200' })), 'profile 49463 (update abcdef01) · missingData · putProfile · HTTP 200')
})

test('incomplete runs warning', () => {
  assert.equal(incompleteText(null), '')
  assert.equal(incompleteText(['r2']), 'Not every body was kept in run r2 (the disk refused a write; the post went on).')
})
