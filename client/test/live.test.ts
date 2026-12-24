import { test } from 'node:test'
import assert from 'node:assert/strict'
import { joinParts, liveParts, mergeLive } from '../src/live.ts'

const rel = (ref: string, seeders = 1) => ({ ref, seeders, leechers: 0, score: 1 }) as any
const part = (id: string, items: any[], found = items.length) => ({ items, found, sources: [{ id, results: items.length }] })
const answer = (chunks: string[], stream = true) => (stream
  ? { body: new ReadableStream({ start(c) { chunks.forEach((x) => c.enqueue(new TextEncoder().encode(x))); c.close() } }) }
  : { text: async () => chunks.join('') }) as any

test('the trackers come in one by one: seeders in place, new releases after, a tracker told of once', () => {
  let shown: any = { items: [rel('a|1'), rel('b|1')], found: 5, took_ms: 9, sources: [{ id: 'a', results: 1 }, { id: 'b', results: 1 }] }
  shown = mergeLive(shown, part('b', [rel('b|2'), rel('b|1', 7)], 2))
  shown = mergeLive(shown, part('a', [], 8))
  assert.deepEqual(shown.items.map((r: any) => [r.ref, r.seeders]), [['a|1', 1], ['b|1', 7], ['b|2', 1]])
  assert.equal(shown.found, 8)
  assert.deepEqual(shown.sources, [{ id: 'b', results: 2 }, { id: 'a', results: 0 }])
})
test('answers of one moment go in together', () => {
  const p = joinParts([part('a', [rel('a|1')], 1), part('b', [rel('b|1')], 4)])
  assert.deepEqual([p.items.length, p.found, p.sources.length], [2, 4, 2])
})
test('the events are read however the answer is cut, and by a browser that gives it whole', async () => {
  const text = `data: ${JSON.stringify(part('a', [rel('a|Ж')]))}\n\ndata: ${JSON.stringify(part('b', []))}\n\ndata: {"done":true}\n\n`
  for (const stream of [true, false]) {
    const got: string[] = []
    await liveParts(answer([text.slice(0, 9), text.slice(9, 60), text.slice(60)], stream), (p) => got.push(p.sources[0].id + p.items.length))
    assert.deepEqual(got, ['a1', 'b0'])
  }
})
test('an answer that broke off is an error, what came before it counts', async () => {
  const got: unknown[] = []
  await assert.rejects(liveParts(answer([`data: ${JSON.stringify(part('a', []))}\n\ndata: {"it`]), (p) => got.push(p)))
  assert.equal(got.length, 1)
})
