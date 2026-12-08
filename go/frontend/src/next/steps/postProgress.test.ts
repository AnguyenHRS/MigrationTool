// Run with `npm test` (node --test; Node strips the types, no extra package).
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { fileBar, fileRows, folderLine, folderTiles, planned, recordRows, stageLine, summaryCsv, updateTotals, type PostBatch } from './postProgress.ts'

// PDXSIN-UAT run 20261127-115833 (user, 2026-11-27: Details showed 713 / 266): 566 reservation
// files, Success 351, Pending 203, Failed 12 in files.json; 914 guests inside them.
const pdxsin = {
  run: '20261127-115833',
  fileFolders: { reservation: { success: 351, pending: 203, failed: 12 } },
  filesProcessed: 566,
  profiles: { created: 150, failed: 0, fromReservations: 150, invalid: 0, matched: 0, skipped: 764, unfinished: 0 },
  reservations: { created: 138, failed: 91, invalid: 0, matched: 0, skipped: 573, superseded: 46, unfinished: 0, updated: 2, waiting: 1 },
}

test('phase 41b: after the post the tiles are the folders of files.json', () => {
  assert.deepEqual(folderTiles(undefined, pdxsin, false), { success: 351, failed: 12, pending: 203, processed: 566, total: 566, final: true })
  assert.equal(folderTiles(undefined, { reservations: { created: 1 } }, false), undefined) // before 41b
})

test('phase 41b: while posting the tiles are the live groups, the total the files the post takes', () => {
  const b: PostBatch = { counts: {}, lines: [], filesTotal: 566, folders: { success: 40, failed: 2, pending: 8 } }
  assert.deepEqual(folderTiles(b, undefined, true), { success: 40, failed: 2, pending: 8, processed: 50, total: 566, final: false })
  assert.deepEqual(folderTiles({ ...b, final: true }, undefined, true)?.final, true)
  assert.deepEqual(folderTiles(undefined, undefined, true), { success: 0, failed: 0, pending: 0, processed: 0, total: 0, final: false })
})

test('the bar counts files, never past the total', () => {
  assert.equal(fileBar({ counts: {}, lines: [] }), undefined)
  assert.deepEqual(fileBar({ counts: {}, lines: [], files: 12, filesTotal: 25 }), { done: 12, total: 25 })
  assert.deepEqual(fileBar({ counts: {}, lines: [], files: 27, filesTotal: 25 }), { done: 25, total: 25 })
  assert.deepEqual(fileBar({ counts: {}, lines: [], filesTotal: 25, folders: { success: 3, failed: 1, pending: 1 } }), { done: 5, total: 25 })
})

test('phase 41b: the stage line moves while the guests inside reservation files are created', () => {
  assert.equal(stageLine({ counts: {}, lines: [] }), '')
  assert.equal(stageLine({ counts: {}, lines: [], stage: 'profiles', stageDone: 120, stageTotal: 914 }), 'Profiles, with the guests inside reservation and block files: 120 of 914')
  assert.equal(stageLine({ counts: {}, lines: [], stage: 'steps', stageDone: 3, stageTotal: 0 }), 'Block links, room routing, shares and check-ins…')
})

test('phase 41b: the summary counts every record inside the files, updates apart', () => {
  const rows = recordRows(pdxsin)
  assert.deepEqual(
    rows.map((r) => [r.label, r.created, r.already, r.updated, r.updateFailed, r.failed, r.waiting, r.note]),
    [
      ['Profiles', 150, 764, 0, 0, 0, 0, '150 from inside reservation or block files'],
      ['Reservations', 138, 573, 2, 0, 91, 1, undefined],
    ],
  )
  // A refused update is counted in failed by Go; the summary shows it as a failed update only.
  const upd = recordRows({ reservations: { created: 0, failed: 3, updateFailed: 2, updated: 5 }, notSent: { reservations: 4 } })
  assert.deepEqual([upd[0].failed, upd[0].updateFailed, upd[0].updated, upd[0].notSent], [1, 2, 5, 4])
  assert.deepEqual(updateTotals(upd), { updated: 5, failed: 2 })
  assert.deepEqual(recordRows(undefined), [])
})

test('phase 41b: Export CSV holds the files per folder and the records per kind', () => {
  const csv = summaryCsv(pdxsin).split('\r\n')
  assert.equal(csv[0], 'Run,20261127-115833')
  assert.equal(csv[2], 'Files,Success,Failed,Pending,Total')
  assert.equal(csv[3], 'Reservations,351,12,203,566')
  assert.equal(csv[4], 'All files,351,12,203,566')
  assert.equal(csv[7], 'Profiles,150,764,0,0,0,0,0,0,150 from inside reservation or block files')
  assert.equal(csv[8], 'Reservations,138,573,2,0,91,1,0,0,')
  assert.deepEqual(fileRows({}), [])
})

test('planned counts the records whose failed steps are sent again (phase 35c)', () => {
  const d = { profiles: { planned: 0, skipped: 1, retries: 1 }, reservations: { planned: 2, updates: 1, retries: 1 } }
  assert.equal(planned(d, 'profiles'), 1)
  assert.equal(planned(d, 'reservations'), 4)
})

test('phase 39c: every folder is named with its count', () => {
  const moved = { Failed: Array(16).fill('f'), Pending: Array(9).fill('p') }
  assert.equal(folderLine(moved, 0, 0), 'Files moved (25): Success 0 · Failed 16 · Pending 9 · UPDATE 0 · Ignore 0.')
  assert.equal(folderLine({ Success: ['a'] }, 2, 3), 'Files moved (1): Success 1 · Failed 0 · Pending 0 · UPDATE 0 · Ignore 0; 2 from Failed, UPDATE or Pending to Success (every record done now); 3 left in the folder (not sent: the post was stopped).')
})

test('phase 59f: the reinstated reservations are noted on the Reservations row', () => {
  // HRSSG-UAT post 20261208-143903 (B v3): reinstated, then updated.
  const rows = recordRows({ reservations: { created: 0, reinstated: 1, updated: 1 } })
  assert.deepEqual([rows[0].label, rows[0].updated, rows[0].note], ['Reservations', 1, '1 reinstated (cancelled in OPERA Cloud, active again in V5)'])
  assert.equal(recordRows({ reservations: { created: 1 } })[0].note, undefined)
})
