import { test } from 'node:test'
import assert from 'node:assert/strict'
import { mergeDoc } from '../src/merge.ts'

const b = (id: number, title = 't' + id) => ({ id, type: 'movie', title })
const w = (id: number, at: number, more = {}) => ({ item: b(id), at, ...more })

test('settings go key by key, defaults never touched here stay out of the way', () => {
  const out = mergeDoc(['settings'], { settings: { menuHidden: ['radio'] } },
    { settings: { menuHidden: ['radio'], maxRes: 2160, cardPeople: false } },
    { settings: { menuHidden: ['radio', 'persons'], maxRes: 720 } }, { maxRes: 2160 })
  assert.deepEqual(out, { settings: { menuHidden: ['radio', 'persons'], maxRes: 720, cardPeople: false } })
})
test('settings: reactions sent from two devices are both kept', () => {
  const out = mergeDoc(['settings'], { settings: { reacted: { a: '1' } } }, { settings: { reacted: { a: '1', b: '2' } } }, { settings: { reacted: { a: '1', c: '3' } } })
  assert.deepEqual(out, { settings: { reacted: { a: '1', b: '2', c: '3' } } })
})
test('bookmarks: added on both sides are kept, removed on either do not come back', () => {
  const out = mergeDoc(['bookmarks'], { bookmarks: [b(1), b(2), b(3)] }, { bookmarks: [b(4), b(2, 'renamed'), b(3)] }, { bookmarks: [b(5), b(1), b(3)] })
  assert.deepEqual(out, { bookmarks: [b(4), b(5), b(3)] }) // 1 removed here, 2 there (a title brought up to date is no reason to return)
})
test('history: the later watch wins, flags of both sides are kept, the order is by time', () => {
  const base = { history: [w(3, 30), w(2, 20), w(1, 10)] }
  const mine = { history: [w(1, 50), w(3, 30, { hidden: true }), w(2, 20)] }
  const theirs = { history: [w(2, 60), w(1, 40), w(3, 30, { done: true })] }
  assert.deepEqual(mergeDoc(['history'], base, mine, theirs), { history: [w(2, 60), w(1, 50), w(3, 30, { done: true, hidden: true })] })
})
test('resume points and marks: by entry, a removed one stays removed', () => {
  const t = (n: number, at: number) => ({ t: n, d: 100, at })
  const out = mergeDoc(['timecodes', 'started'], { timecodes: { a: t(1, 1), b: t(1, 1) }, started: { x: 1 } },
    { timecodes: { a: t(5, 5) }, started: { x: 3 } }, { timecodes: { a: t(9, 9), b: t(2, 2), c: t(3, 3) }, started: { x: 2, y: 2 } })
  assert.deepEqual(out, { timecodes: { a: t(9, 9), c: t(3, 3) }, started: { x: 3, y: 2 } })
})
test('live TV: favourites as a set, searches without doubles', () => {
  const out = mergeDoc(['tv', 'searches'], { tv: { fav: ['a', 'b'], last: 'a' }, searches: ['x'] },
    { tv: { fav: ['b', 'c'], last: 'a' }, searches: ['Dune', 'x'] }, { tv: { fav: ['a', 'b', 'd'], last: 'd' }, searches: ['dune', 'x'] })
  assert.deepEqual(out, { tv: { fav: ['c', 'b', 'd'], last: 'd' }, searches: ['Dune', 'x'] })
})
test('a broken document breaks nothing', () => {
  assert.deepEqual(mergeDoc(['bookmarks'], {}, { bookmarks: [b(1)] }, { bookmarks: 'x' }), { bookmarks: [b(1)] })
})

test('playlists of the account added on two devices are both kept, a deleted one stays deleted', () => {
  const p = (url: string) => ({ id: url, name: url, url, epg: '', on: true })
  const out = mergeDoc(['tv'], { tv: { fav: [], playlists: [p('a')] } }, { tv: { fav: [], playlists: [p('a'), p('b')] } }, { tv: { fav: [], playlists: [p('c')] } })
  assert.deepEqual((out.tv as { playlists: { url: string }[] }).playlists.map((x) => x.url), ['b', 'c'])
})
