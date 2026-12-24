import { test } from 'node:test'
import assert from 'node:assert/strict'
import { browser, loadStore } from './browser.ts'

const old = { url: 'http://192.168.1.5:8090', user: 'anna', password: 'pw', player: 'http://10.0.0.5:8090' }

test('another TorrServer gets neither the old login nor the old address for players', async () => {
  const b = browser({ kg_device_ts: JSON.stringify(old) })
  const { deviceTS } = await loadStore()
  deviceTS.set({ password: 'new' })
  assert.deepEqual(deviceTS.get(), { ...old, password: 'new' })
  deviceTS.set({ url: '192.168.1.5:8090/' }) // the same one
  assert.deepEqual(deviceTS.get(), { ...old, password: 'new' })
  deviceTS.set({ url: 'http://192.168.1.9:8090' })
  assert.deepEqual(b.json('kg_device_ts'), { url: 'http://192.168.1.9:8090', user: '', password: '', player: '' })
  deviceTS.set({ url: 'https://ts.test', user: 'u', password: 'p' }) // named with it: kept
  assert.deepEqual(deviceTS.get(), { url: 'https://ts.test', user: 'u', password: 'p', player: '' })
})

test("a device's change goes to the server as the page closes", async () => {
  const b = browser({ kg_user: 'anna' }, (c) => (c.url === '/api/device' && c.method === 'GET' ? { settings: { device_sync: 'on' } } : null))
  const { sync, deviceTS } = await loadStore()
  await sync({ name: 'anna' })
  const puts = () => b.calls.filter((c) => c.url === '/api/device' && c.method === 'PUT')
  deviceTS.set({ url: 'http://ts.test' })
  b.window.dispatchEvent(new Event('pagehide'))
  assert.equal(puts().length, 1)
  assert.equal(puts()[0].keepalive, true)
  assert.equal(puts()[0].body.settings.device_ts.url, 'http://ts.test')
  deviceTS.set({ url: 'http://ts2.test' })
  b.document.hidden = true
  b.document.dispatchEvent(new Event('visibilitychange'))
  b.window.dispatchEvent(new Event('pagehide')) // both come: sent once
  assert.equal(puts().length, 2)
})

test("a device edited from another one keeps what was changed on it meanwhile", async () => {
  const now = { id: 'tv', settings: { device_sync: 'on', device: { scale: 1.2 } } }
  const b = browser({}, (c) => (c.method === 'GET' ? [now] : now))
  const { api } = await import('../src/api.ts')
  await api.editDevice('tv', false, (s) => { s.device_sync = 'off' })
  assert.deepEqual(b.calls.at(-1)!.body, { settings: { device_sync: 'off', device: { scale: 1.2 } } })
  await assert.rejects(api.editDevice('gone', false, () => {}))
  assert.equal(b.calls.filter((c) => c.method === 'POST').length, 1)
})

test('a device new to the server takes the look of the last one like it, a set up one keeps its own', async () => {
  const answer = (c: { url: string; method: string }) => (c.url === '/api/device' && c.method === 'GET' ? { settings: null, look: { cardTrailerSound: true } } : null)
  const b = browser({}, answer)
  const { sync } = await loadStore()
  await sync({ name: 'anna' })
  assert.deepEqual(b.json('kg_device'), { cardTrailerSound: true })
  assert.equal(b.calls.filter((c) => c.url === '/api/device' && c.method === 'PUT').length, 1)
  const own = browser({ kg_device: JSON.stringify({ scale: 1.1 }) }, answer)
  await (await loadStore()).sync({ name: 'anna' })
  assert.deepEqual(own.json('kg_device'), { scale: 1.1 })
})
