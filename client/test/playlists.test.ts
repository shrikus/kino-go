import { test } from 'node:test'
import assert from 'node:assert/strict'
import { joined, parted, type TvPlaylist } from '../src/playlists.ts'

const pl = (url: string, more: Partial<TvPlaylist> = {}): TvPlaylist => ({ id: 'k' + url, name: url, url, epg: '', on: true, ...more })
const names = (l: TvPlaylist[]) => l.map((p) => p.url + (p.all ? '*' : '') + (p.on ? '' : '-'))

test('the account\'s playlists go over the device\'s copies of them, switched off too', () => {
  assert.deepEqual(names(joined([pl('a', { on: false })], [pl('a'), pl('b')])), ['a*-', 'b'])
  assert.deepEqual(names(joined([], [pl('a')])), ['a'])
})
test('a list changed goes back to its parts', () => {
  const was = { account: [pl('a')], device: [pl('a'), pl('b')] }
  const list = joined(was.account, was.device)
  assert.deepEqual(parted(list, was), { account: [pl('a')], device: [pl('b'), pl('a')] }) // the copy is kept
  const gone = parted(list.filter((p) => p.url !== 'a'), was)
  assert.deepEqual(names(joined(gone.account, gone.device)), ['b']) // deleted: its copy does not come back
  const here = parted(list.map((p) => ({ ...p, all: false })), was)
  assert.deepEqual([here.account, names(here.device)], [[], ['a', 'b']]) // this device's alone: once
})
test('a device\'s playlist becomes the account\'s: no copy is left here', () => {
  const was = { account: [], device: [pl('a'), pl('b')] }
  const now = parted(was.device.map((p) => (p.url === 'a' ? { ...p, all: true } : p)), was)
  assert.deepEqual(now, { account: [pl('a')], device: [pl('b')] })
})
