import { test } from 'node:test'
import assert from 'node:assert/strict'
import { browser, loadStore } from './browser.ts'

const off = { kg_device_sync: '"off"', kg_user: 'anna' }
const pick = (at: number) => ({ a: { key: 'k' + at, n: 1 }, at })

test('syncing off: started and the tracks chosen come back with their user', async () => {
  const b = browser({ ...off, kg_started: '{"r:x":1}', kg_trackpicks: JSON.stringify({ h: pick(1) }) }, (c) => (c.url === '/api/device' ? { settings: { device_sync: 'off' } } : null))
  const s = await loadStore()
  await s.sync({ name: 'bob' })
  assert.equal(s.trackPicks.get('h'), undefined)
  s.started.note('y', undefined)
  await s.sync({ name: 'anna' })
  assert.equal(s.started.index()({ ref: 'x' }), 0)
  assert.equal(s.started.index()({ ref: 'y' }), undefined)
  assert.deepEqual(s.trackPicks.get('h'), pick(1))
  assert.ok(b.store.has('kg_started@bob'))
})

test('what an older build left under both keys is made one, once', async () => {
  const b = browser({ ...off, kg_started: '{"r:new":5,"r:both":6}', 'kg_started@anna': '{"r:old":1,"r:both":2}',
    kg_trackpicks: JSON.stringify({ h: pick(9), n: pick(3) }), 'kg_trackpicks@anna': JSON.stringify({ h: pick(1), o: pick(2) }) })
  await loadStore()
  assert.deepEqual(b.json('kg_started@anna'), { 'r:old': 1, 'r:both': 6, 'r:new': 5 })
  assert.deepEqual(b.json('kg_trackpicks@anna'), { h: pick(9), o: pick(2), n: pick(3) })
  b.store.set('kg_started@anna', '{}')
  await loadStore()
  assert.deepEqual(b.json('kg_started@anna'), {})
})
