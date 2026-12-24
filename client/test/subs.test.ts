import { test } from 'node:test'
import assert from 'node:assert/strict'
import { tvSubs } from '../src/subs.ts'

const eng = { n: 0, lang: 'eng', codec: 'subrip', default: true }
const rus = { n: 1, lang: 'rus', codec: 'subrip' }
const signs = { n: 2, lang: 'rus', codec: 'ass', forced: true }

test("the TV's player starts with the subtitles the settings ask for, never the file's default ones", () => {
  assert.equal(tvSubs([eng, rus, signs], 'off'), -1)
  assert.equal(tvSubs([eng, rus, signs], 'forced'), 2)
  assert.equal(tvSubs([eng, rus, signs], 'rus'), 1)
  assert.equal(tvSubs([eng, rus], 'forced'), -1)
  assert.equal(tvSubs([eng], 'rus'), -1)
  assert.equal(tvSubs([eng], 'any'), 0)
})

test('nothing known of the tracks, or no sure number for them: off, «any» is left to the TV', () => {
  assert.equal(tvSubs(null, 'forced'), -1)
  assert.equal(tvSubs(null, 'any'), undefined)
  assert.equal(tvSubs([{ n: 0, lang: 'eng', codec: 'hdmv_pgs_subtitle' }, rus], 'rus'), -1)
  assert.equal(tvSubs([{ ...rus, n: 0, file: true }, { ...rus, n: 1 }], 'rus'), 0) // a file beside the video is not the TV's
})
