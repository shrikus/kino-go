import { test } from 'node:test'
import assert from 'node:assert/strict'
import { docSync } from '../src/docsync.ts'

// Chromium 66-68: without flat and flatMap the user's documents never synced, and a change of user lost them
test('no flat, no flatMap: the polyfill brings them, the documents work', async () => {
  const el = () => ({ style: {}, scrollHeight: 1, appendChild() {}, remove() {} })
  Object.assign(globalThis, { window: globalThis, document: { createElement: el, documentElement: { appendChild() {}, classList: { add() {} } } } })
  const { flat, flatMap } = Array.prototype
  delete (Array.prototype as any).flat
  delete (Array.prototype as any).flatMap
  try {
    await import('../src/polyfills.ts')
    assert.notEqual(Array.prototype.flat, flat)
    assert.deepEqual([[1, [2]], 3].flat(), [1, [2], 3])
    assert.deepEqual([[1, [2, [3]]]].flat(Infinity), [1, 2, 3])
    assert.deepEqual([1, 2].flatMap((v, i) => (i ? [] : [v, [v]])), [1, [1]])
    for (const k in []) assert.fail(k) // not seen by for…in
    const kept = new Map([['kg_bookmarks', '[1]']])
    const docs = docSync({
      storage: { getItem: (k) => kept.get(k) ?? null, setItem: (k, v) => { kept.set(k, v) }, removeItem: (k) => { kept.delete(k) } },
      fetch: async () => new Response('null'), headers: () => ({}), off: () => false, merge: (_k, _b, mine) => mine, changed() {}, stranger() {},
    }, { bookmarks: ['bookmarks'] })
    docs.prepare('anna')
    kept.set('kg_bookmarks', '[1,2]')
    docs.leave('anna')
    assert.match(kept.get('kg_unsent@anna') || '', /\[1,2\]/)
  } finally {
    Object.defineProperty(Array.prototype, 'flat', { value: flat, configurable: true, writable: true })
    Object.defineProperty(Array.prototype, 'flatMap', { value: flatMap, configurable: true, writable: true })
  }
})
