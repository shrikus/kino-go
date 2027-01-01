import { test } from 'node:test'
import assert from 'node:assert/strict'
import { allOut, caughtUp } from '../src/airing.ts'

const day = '2027-01-01', w = { season: 1, episode: 8 }

test('the next episode airs later: caught up, or one behind', () => {
  assert.equal(allOut(w, { date: '2027-01-08', s: 1, e: 9 }, undefined, day), true)
  assert.equal(allOut(w, { date: '2027-01-08', s: 1, e: 10 }, undefined, day), false)
  assert.equal(caughtUp({ season: 1 }, { date: '2027-01-08', s: 1, e: 9 }, day), false)
})
test('the last episode watched on the day it came out: the schedule still names it', () => {
  const next = { date: day, s: 1, e: 8 }
  assert.equal(allOut(w, next, undefined, day), undefined) // the card is asked
  assert.equal(allOut(w, next, [1, 8], day), true)
  assert.equal(allOut(w, next, [2, 4], day), false) // a season after it
})
test('a new episode out brings the series back, whatever the card known from before says', () => {
  assert.equal(allOut(w, { date: day, s: 1, e: 9 }, [1, 8], day), false)
  assert.equal(allOut(w, { date: '2026-12-30', s: 2, e: 1 }, [1, 8], day), false)
})
test('no date: by the last episode of the card', () => {
  assert.equal(allOut(w, { ended: true }, [1, 8], day), true)
  assert.equal(allOut(w, undefined, [1, 10], day), false)
  assert.equal(allOut(w, undefined, null, day), false) // the card has no seasons: it stays
  assert.equal(allOut(w, undefined, undefined, day), undefined)
})
