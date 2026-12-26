import { test } from 'node:test'
import assert from 'node:assert/strict'
import { browser } from './browser.ts'

test('an outside player left in the end credits: their start is asked, and the episode is watched', async () => {
  browser({})
  const asked: string[] = []
  const answer = (body: unknown) => {
    globalThis.fetch = (async (u: unknown) => {
      asked.push(String(u))
      return new Response(JSON.stringify(body), { headers: { 'content-type': 'application/json' } })
    }) as typeof fetch
  }
  const { creditsFor, playedOut, reallyOver } = await import('../src/boxlate.ts')
  const show = { type: 'tv', id: 1399, title: 'x' } as never
  const d = 3000, stop = { ok: true, elapsed: 2000, position: 2650, duration: d }
  answer({ credits: [2640, 0] })
  assert.equal(playedOut(stop, d), false) // before the last tenth, nothing known of the credits
  const at = await creditsFor(show, 1, 2, 2650, d)
  assert.equal(at, 2640)
  assert.equal(playedOut(stop, d, at), true)
  assert.equal(playedOut({ ...stop, position: 2600 }, d, at), false) // before them
  assert.equal(asked.length, 1)
  assert.match(asked[0], /season=1&episode=2&duration=3000/)
  assert.equal(await creditsFor(show, 1, 2, 1000, d), undefined) // the middle: not asked
  assert.equal(await creditsFor(show, 1, 2, 2950, d), undefined) // the last minutes: watched anyway
  assert.equal(asked.length, 1)
  answer({})
  assert.equal(await creditsFor(show, 1, 2, 2710, d), undefined)
  // left 4 minutes before the end, the credits unknown: watched, but the next one does not start by itself
  const left = { ok: true, elapsed: 2900, position: 2964, duration: 3220, end: 'stop' }
  assert.equal(playedOut(left, 3220), true)
  assert.equal(reallyOver(left, 3220), false)
  assert.equal(playedOut(left, 3220, 3100), false) // known to start later: not yet
  assert.equal(reallyOver({ ...left, position: 3150 }, 3220, 3100), true)
  assert.equal(playedOut({ ...left, position: 7000 }, 8000), false) // a long film: its last 10 minutes at most
  assert.equal(playedOut({ ...left, position: 7450 }, 8000), true)
})
