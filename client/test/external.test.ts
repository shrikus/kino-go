import './browser.ts'
import { test } from 'node:test'
import assert from 'node:assert/strict'

const { externalUrl, infuseName, skipSegments } = await import('../src/external.ts')

test('Infuse gets a name it can look up', () => {
  const film = { id: 27205, type: 'movie', title: 'Начало', original: 'Inception', year: '2010' } as const
  const show = { id: 1396, type: 'tv', title: 'Во все тяжкие', original: 'Breaking Bad', year: '2008' } as const
  assert.equal(infuseName(film, 0, 0, 'Начало.2010.MKV'), 'Inception (2010) {tmdb-27205}.mkv')
  assert.equal(infuseName(show, 1, 5, 's01e05.mkv'), 'Breaking Bad S01E05.mkv')
  assert.equal(infuseName(show, 0, 5, '05.mkv'), '')
  assert.equal(infuseName({ id: 'kp-1', type: 'movie', title: 'Миссия: дом/2' }, 0, 0, 'x'), 'Миссия дом 2')
  assert.equal(infuseName({ id: 0, type: 'movie', title: 'x' }, 0, 0, 'x.mkv'), '')
  assert.ok(externalUrl('infuse', 'http://h/s?a=1&b', infuseName(film, 0, 0, 'a.mkv')).endsWith('&filename=Inception%20(2010)%20%7Btmdb-27205%7D.mkv'))
})

test('mpvNova gets the markers', () => {
  assert.deepEqual(skipSegments({ recap: [0, 40], intro: [84.5, 174.5], credits: [1320, 0] }, true, 1400),
    [{ type: 'recap', start: 0, end: 40 }, { type: 'intro', start: 84.5, end: 174.5 }, { type: 'outro', start: 1320, end: 1400 }])
  assert.deepEqual(skipSegments({ credits: [7000, 0] }, false), [{ type: 'end-credits', start: 7000, end: 86400 }])
  assert.deepEqual(skipSegments({ intro: [5, 5] }, true), [])
})
