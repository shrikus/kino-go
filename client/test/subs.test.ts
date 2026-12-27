import { test } from 'node:test'
import assert from 'node:assert/strict'
import { fileTracks, pickSubs, tvSubs } from '../src/subs.ts'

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

const file = (id: number, path: string) => ({ id, path, name: path.split('/').pop()!, size: 1, video: path.endsWith('.mkv'), ...(/E(\d+)/.exec(path) ? { season: 1, episode: +/E(\d+)/.exec(path)![1] } : {}) })

test("a series' pack: each episode has its own subtitle files, the Russian ones first, named the same in every episode", () => {
  const files = ['Show.S01E01.mkv', 'Show.S01E02.mkv', 'Eng Sub/Show.S01E01.eng.srt', 'Eng Sub/Show.S01E02.eng.srt', 'Rus Sub/Show.S01E01.rus.srt', 'Rus Sub/Show.S01E02.rus.srt', 'Надписи/Show.S01E02.ass']
    .map((x, i) => file(i + 1, 'Сериал S01/' + x))
  const one = fileTracks(files, files[0]), two = fileTracks(files, files[1])
  assert.deepEqual(one.map((t) => [t.n, t.lang, t.title]), [[5, 'rus', 'Rus Sub · rus'], [3, 'eng', 'Eng Sub · eng']])
  assert.deepEqual(two.map((t) => [t.n, t.lang, !!t.forced, t.codec]), [[6, 'rus', false, 'srt'], [7, 'rus', true, 'ass'], [4, 'eng', false, 'srt']])
  assert.equal(two[0].title, one[0].title)
  assert.equal(pickSubs(two, 'rus')!.n, 6)
  assert.equal(pickSubs(two, 'forced')!.n, 7)
  assert.equal(pickSubs(two, 'off'), null)
})

test("a film's subtitles beside it, of no said language: listed by the file's name", () => {
  const files = [file(1, 'Film.mkv'), file(2, 'Film.srt')]
  assert.deepEqual(fileTracks(files, files[0]).map((t) => [t.n, t.lang, t.title]), [[2, '', 'Film']])
})
