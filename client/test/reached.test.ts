import { test } from 'node:test'
import assert from 'node:assert/strict'
import { reached } from '../src/reached.ts'

const marks = (m: Record<string, number>) => (s: number, e: number) => (m[s + ':' + e] ? { done: true, at: m[s + ':' + e] } : undefined)
const at = (w: { season?: number; episode?: number; done?: boolean }) => [w.season, w.episode, !!w.done]
const sizes = [{ n: 1, episodes: 3 }, { n: 2, episodes: 8 }]

test('an episode started and not watched stays', () => {
  assert.deepEqual(at(reached({ season: 2, episode: 1, at: 10 }, marks({ '1:3': 5 }))), [2, 1, false])
})
test('started by mistake and marked watched: past every watched one in a row', () => {
  assert.deepEqual(at(reached({ season: 2, episode: 1, at: 10 }, marks({ '2:1': 11 }), sizes)), [2, 1, true])
  assert.deepEqual(at(reached({ season: 2, episode: 1, at: 10 }, marks({ '2:1': 11, '2:2': 3, '2:3': 4, '2:5': 4 }), sizes)), [2, 3, true])
})
test('into the next season', () => {
  assert.deepEqual(at(reached({ season: 1, episode: 2, at: 10 }, marks({ '1:2': 1, '1:3': 1, '2:1': 1 }), sizes)), [2, 1, true])
  assert.deepEqual(at(reached({ season: 1, episode: 1, at: 10 }, marks({ '1:1': 1, '2:1': 1 }), sizes)), [1, 1, true]) // a gap: 1:2
})
test('watched again: the next one is offered, not the end of what was watched before', () => {
  assert.deepEqual(at(reached({ season: 1, episode: 1, done: true, at: 10 }, marks({ '1:1': 12, '1:2': 3, '1:3': 4 }), sizes)), [1, 1, true])
  assert.deepEqual(at(reached({ season: 1, episode: 1, done: true, at: 10 }, marks({ '1:1': 12, '1:2': 13 }), sizes)), [1, 2, true])
})
test('no season named, and a film', () => {
  assert.deepEqual(at(reached({ episode: 4, at: 10 }, marks({ '1:4': 11, '1:5': 1 }))), [undefined, 5, true])
  assert.deepEqual(at(reached({ at: 10 }, marks({}))), [undefined, undefined, false])
})
