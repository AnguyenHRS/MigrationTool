// Run with `npm test` (node --test; Node strips the types, no extra package).
// The Settings cards: no key is lost or doubled, a typed value becomes the right JSON, the search.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { draftOf, groups, isChanged, jsonOf, matches, matchesText, parse, readOnly, shown } from './settingsModel.ts'

const defs = groups.flatMap((g) => g.defs)
const def = (key: string) => defs.find((d) => d.key === key)!
const found = (search: string) => groups.flatMap((g) => g.defs.filter((d) => matches(g, d, search)).map((d) => d.key))

test('the cards hold exactly the keys Go serves, each once', () => {
  const go = readFileSync(new URL('../../../../internal/ui/settingstab.go', import.meta.url), 'utf8')
  const list = /var generalKeys = \[\]string\{([\s\S]*?)\n\}/.exec(go)![1]
  const keys = [...list.matchAll(/"(\w+)"/g)].map((m) => m[1])
  assert.ok(keys.length > 0)
  assert.deepEqual(defs.map((d) => d.key).sort(), keys.sort())
})

test('an indented row follows its switch in the same card', () => {
  for (const g of groups)
    g.defs.forEach((d, i) => {
      if (!d.under) return
      const at = g.defs.findIndex((x) => x.key === d.under)
      assert.ok(at >= 0 && at < i, d.key)
      assert.equal(g.defs[at].kind.type, 'bool', d.key)
    })
})

test('card IDs are unique', () => {
  assert.equal(new Set(groups.map((g) => g.id)).size, groups.length)
})

test('a typed value becomes the JSON of its kind', () => {
  assert.equal(jsonOf(def('workers'), ' 8 '), '8')
  assert.equal(jsonOf(def('pseudoRoomTypes'), 'PM, PF,, '), '["PM","PF"]')
  assert.equal(jsonOf(def('cardBrands'), 'VAW=VA\n\n MCX = MC '), '{"VAW":"VA","MCX":"MC"}')
  assert.equal(jsonOf(def('defaultRatePlanCode'), 'RACK'), '"RACK"')
})

test('a value that cannot be read says what to type', () => {
  assert.throws(() => jsonOf(def('workers'), ''), /whole number from 1 to 16/)
  assert.throws(() => jsonOf(def('workers'), '2.5'), /whole number/)
  assert.throws(() => jsonOf(def('cardBrands'), 'VAW'), /TYPE=BRAND/)
  assert.throws(() => jsonOf(def('cardBrands'), 'VAW=VA=MC'), /TYPE=BRAND/)
})

test('edit then save without a change keeps the value', () => {
  for (const [key, value] of [['pseudoRoomTypes', '["PM","PF"]'], ['cardBrands', '{"VAW":"VA"}'], ['profileMatchFields', '["profileType","name"]'], ['workers', '4']])
    assert.equal(jsonOf(def(key), draftOf(def(key), parse(value))), value, key)
})

test('shown: a value not set, a list, a switch', () => {
  assert.equal(shown(def('defaultRatePlanCode'), null), 'Not set')
  assert.equal(shown(def('overwriteCardType'), null), "Not set (the card's brand)")
  assert.equal(shown(def('pseudoRoomTypes'), []), 'None')
  assert.equal(shown(def('profileMatchFields'), ['name', 'email']), 'Name (surname or company), E-mail')
  assert.equal(shown(def('checkIn'), true), 'On')
})

test('changed: set and not the default', () => {
  const row = { key: 'workers', default: '4', value: '8', set: true }
  const d = def('workers')
  assert.equal(isChanged(d, row), true)
  assert.equal(isChanged(d, { ...row, value: '4' }), false)
  assert.equal(isChanged(d, { ...row, set: false }), false)
  assert.equal(isChanged(d, undefined), false)
})

test('always on in the app: never changed, whatever the file says', () => {
  for (const key of ['updateChangedRecords', 'combineShares']) {
    assert.ok(readOnly(def(key)), key)
    assert.equal(isChanged(def(key), { key, default: 'false', value: 'true', set: true }), false, key)
  }
  assert.equal(readOnly(def('checkIn')), '')
})

test('search: label, help, key, choice and card title, every word', () => {
  assert.deepEqual(found('time zone'), ['hotelTimeZone'])
  assert.deepEqual(found('HOTELTIMEZONE'), ['hotelTimeZone'])
  assert.ok(found('birth').includes('profileMatchFields'))
  assert.equal(found('rooms and check-in').length >= 4, true)
  assert.deepEqual(found('zzzz nothing'), [])
  assert.equal(found('').length, defs.length)
  assert.equal(matchesText('  ', 'x'), true)
})
