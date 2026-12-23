import { test } from 'node:test'
import assert from 'node:assert/strict'
import { docSync } from '../src/docsync.ts'
import { mergeDoc } from '../src/merge.ts'

const parts = { settings: ['settings'], bookmarks: ['bookmarks'] }

// server: /api/me as core/users.go keeps it; fail: 'GET settings' → a status, or 0 — no network
function server() {
  const s = {
    user: 'anna', docs: {} as Record<string, string>, fail: {} as Record<string, number>, log: [] as string[], before: undefined as undefined | (() => void),
    version: (k: string) => (s.docs[k] === undefined ? '-' : 'v:' + s.docs[k]),
    async fetch(url: string, init: RequestInit): Promise<Response> {
      const kind = url.slice('/api/me/'.length), m = init.method || 'GET', h = init.headers as Record<string, string>
      s.log.push(m + ' ' + kind)
      const hook = s.before
      s.before = undefined
      hook?.()
      const f = s.fail[m + ' ' + kind]
      if (f === 0) throw new TypeError('offline')
      if (f) return new Response('{}', { status: f })
      if (decodeURIComponent(h['X-KinoGo-User']) !== s.user) return new Response('{}', { status: 409 })
      const k = s.user + '/' + kind, have = h['X-KinoGo-Version']
      if (m === 'PUT') {
        if (have !== s.version(k)) return new Response('{}', { status: 412 })
        s.docs[k] = String(init.body)
        return new Response('{}', { headers: { 'X-KinoGo-Version': s.version(k) } })
      }
      if (have === s.version(k)) return new Response(null, { status: 204 })
      return new Response(s.docs[k] ?? 'null', { headers: { 'X-KinoGo-Version': s.version(k) } })
    },
  }
  return s
}
function device(srv: ReturnType<typeof server>, kept = new Map<string, string>()) {
  const d = { kept, strangers: 0, changed: [] as string[] }
  const storage = {
    getItem: (k: string) => kept.get(k) ?? null,
    setItem: (k: string, v: string) => { kept.set(k, v) },
    removeItem: (k: string) => { kept.delete(k) },
  }
  const sync = docSync({
    storage, fetch: srv.fetch, headers: () => ({}), off: () => false, wait: () => 5,
    merge: (kind, b, m, t) => mergeDoc(parts[kind as 'settings'], b, m, t, { maxRes: 2160 }),
    changed: (k) => d.changed.push(k), stranger: () => { d.strangers++ },
  }, parts)
  const set = (part: string, v: unknown) => { kept.set('kg_' + part, JSON.stringify(v)); sync.dirty(part) }
  const get = (part: string) => JSON.parse(kept.get('kg_' + part) ?? 'null')
  return { ...d, d, sync, set, get }
}
const doc = (srv: ReturnType<typeof server>, k: string) => JSON.parse(srv.docs[k] ?? 'null')
const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms))
const bm = (id: number) => ({ id, type: 'movie' })

test('a document whose read failed is not written before a good read, then both sides are merged', async () => {
  const srv = server()
  srv.docs['anna/settings'] = '{"settings":{"menuHidden":["radio"],"maxRes":1080}}'
  srv.fail['GET settings'] = 502
  const a = device(srv)
  a.sync.prepare('anna')
  await a.sync.start()
  a.set('settings', { maxRes: 2160, cardPeople: false })
  await sleep(40)
  assert.ok(!srv.log.includes('PUT settings'))
  srv.fail = {}
  await sleep(40)
  await a.sync.settle()
  assert.deepEqual(doc(srv, 'anna/settings').settings, { menuHidden: ['radio'], maxRes: 1080, cardPeople: false })
  a.sync.stop()
})
test('a failed write is tried again by itself, a refused one is not', async () => {
  const srv = server()
  const a = device(srv)
  a.sync.prepare('anna')
  await a.sync.start()
  srv.fail['PUT settings'] = 502
  a.set('settings', { x: 1 })
  await a.sync.settle()
  srv.fail = {}
  await sleep(40)
  assert.deepEqual(doc(srv, 'anna/settings'), { settings: { x: 1 } })
  srv.fail['PUT settings'] = 400
  srv.log = []
  a.set('settings', { x: 2 })
  await a.sync.settle()
  await sleep(40)
  await a.sync.settle()
  assert.equal(srv.log.filter((x) => x === 'PUT settings').length, 1)
  srv.fail = {}
  a.set('settings', { x: 3 }) // changed since: worth another try
  await a.sync.settle()
  assert.deepEqual(doc(srv, 'anna/settings'), { settings: { x: 3 } })
  a.sync.stop()
})
test('two devices: neither undoes the other, a removed bookmark stays removed', async () => {
  const srv = server()
  srv.docs['anna/bookmarks'] = JSON.stringify({ bookmarks: [bm(1), bm(2)] })
  const a = device(srv), b = device(srv)
  for (const x of [a, b]) { x.sync.prepare('anna'); await x.sync.start() }
  b.set('bookmarks', [bm(3), bm(2)]) // 1 removed, 3 added
  await b.sync.settle()
  a.set('bookmarks', [bm(4), bm(1), bm(2)])
  await a.sync.settle()
  assert.deepEqual(doc(srv, 'anna/bookmarks').bookmarks, [bm(4), bm(3), bm(2)])
  assert.deepEqual(a.d.changed.includes('bookmarks'), true)
  await b.sync.refresh()
  assert.deepEqual(b.get('bookmarks'), [bm(4), bm(3), bm(2)])
  a.sync.stop(); b.sync.stop()
})
test("another user's session gets nothing of this page's", async () => {
  const srv = server()
  srv.docs['kid/bookmarks'] = JSON.stringify({ bookmarks: [bm(5)] })
  const a = device(srv)
  a.sync.prepare('anna')
  await a.sync.start()
  srv.user = 'kid'
  a.set('bookmarks', [bm(9)])
  await a.sync.settle()
  assert.deepEqual(doc(srv, 'kid/bookmarks').bookmarks, [bm(5)])
  assert.equal(a.d.strangers, 1)
  // the kid's turn, then hers again: what was not sent goes to her document
  a.sync.leave('anna')
  a.kept.delete('kg_bookmarks')
  a.sync.prepare('kid')
  await a.sync.start()
  assert.deepEqual(a.get('bookmarks'), [bm(5)])
  a.sync.leave('kid')
  a.kept.delete('kg_bookmarks')
  srv.user = 'anna'
  a.sync.prepare('anna')
  await a.sync.start()
  await a.sync.settle()
  assert.deepEqual(doc(srv, 'anna/bookmarks').bookmarks, [bm(9)])
  assert.deepEqual(doc(srv, 'kid/bookmarks').bookmarks, [bm(5)])
  a.sync.stop()
})
test('a change made offline survives a reload', async () => {
  const srv = server()
  srv.docs['anna/bookmarks'] = JSON.stringify({ bookmarks: [bm(1)] })
  const a = device(srv)
  a.sync.prepare('anna')
  await a.sync.start()
  srv.fail['PUT bookmarks'] = 0
  a.set('bookmarks', [])
  await a.sync.settle()
  a.sync.stop()
  srv.fail = {}
  srv.docs['anna/bookmarks'] = JSON.stringify({ bookmarks: [bm(2), bm(1)] })
  const again = device(srv, a.kept)
  again.sync.prepare('anna')
  await again.sync.start()
  await again.sync.settle()
  assert.deepEqual(doc(srv, 'anna/bookmarks').bookmarks, [bm(2)])
  again.sync.stop()
})
test('written by another device between our read and our write; changed here while the write was on its way', async () => {
  const srv = server()
  const a = device(srv)
  a.sync.prepare('anna')
  await a.sync.start()
  a.set('settings', { x: 1 })
  srv.before = () => { srv.docs['anna/settings'] = '{"settings":{"y":1}}'; a.set('settings', { x: 2 }) }
  await a.sync.settle()
  await a.sync.settle()
  assert.deepEqual(doc(srv, 'anna/settings').settings, { y: 1, x: 2 })
  a.sync.stop()
})
test('an answer that is not our server’s is no document', async () => {
  const srv = server()
  const real = srv.fetch
  srv.fetch = async () => new Response('null') // no version
  const a = device(srv, new Map([['kg_settings', '{"x":1}']]))
  a.sync.prepare('anna')
  await a.sync.start()
  await a.sync.settle()
  assert.equal(srv.docs['anna/settings'], undefined)
  a.sync.stop()
  srv.fetch = real
})
test('a closing page: small documents outlive it, big ones go plainly', async () => {
  const srv = server()
  const sent: boolean[] = []
  const real = srv.fetch
  srv.fetch = (u, i) => { if (i.method === 'PUT') sent.push(!!i.keepalive); return real(u, i) }
  const a = device(srv)
  a.sync.prepare('anna')
  await a.sync.start()
  a.set('settings', { x: 'я'.repeat(40_000) })
  a.set('bookmarks', [bm(1)])
  a.sync.unload()
  assert.deepEqual(sent, [false, true])
  a.sync.stop()
})
