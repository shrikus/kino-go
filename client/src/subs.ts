// Which subtitles a video starts with, by the viewer's setting (the browser's player and the Samsung TV's).
import type { TorrentFile, Track } from './api'

// subtitles to start with (Settings: subs): forced — the Russian forced ones only (signs, foreign speech); rus/any —
// full ones first (the forced ones show only signs), Russian, then any. A browser shows subtitle files only.
export function pickSubs(list: Track[], mode: 'off' | 'rus' | 'any' | 'forced'): Track | null {
  if (mode === 'off') return null
  const usable = list.filter((t) => t.file)
  if (mode === 'forced') return usable.find((t) => t.forced && t.lang === 'rus') || usable.find((t) => t.forced && !t.lang) || null
  const full = (t: Track) => !t.forced
  const rus = usable.filter((t) => t.lang === 'rus')
  return rus.find(full) || rus[0] || (mode === 'any' ? usable.find(full) || usable[0] || null : null)
}

// fileSubs: a torrent's subtitle files as tracks, by what their paths say («Rus Sub/…», «….ru.srt», «Надписи/…»):
// the Russian full ones first, the Russian forced, then the rest — some players of a box take one file, the first
export function fileSubs<T extends { path: string }>(list: T[], name: (x: T) => string): { x: T; track: Track }[] {
  const at = (t: Track) => (t.lang === 'rus' ? 0 : t.lang ? 4 : 2) + (t.forced ? 1 : 0)
  return list.map((x, n) => {
    const p = name(x).toLowerCase()
    const w = p.split(/[^a-zа-яё]+/)
    const has = (...l: string[]) => l.some((v) => w.includes(v))
    const lang = has('rus', 'ru', 'russian', 'рус', 'русские', 'русский') || /[а-яё]{3}/.test(p) && !has('англ', 'английские', 'eng', 'en') ? 'rus'
      : has('eng', 'en', 'english', 'англ', 'английские') ? 'eng' : has('ukr', 'uk', 'jpn', 'ja', 'jp', 'ger', 'deu', 'fre', 'fra', 'spa', 'ita', 'por', 'pol', 'chi', 'kor') ? 'und' : ''
    return { x, track: { n, lang, file: true, forced: has('forced', 'signs', 'надписи', 'форсированные', 'форс') } as Track }
  }).sort((a, b) => at(a.track) - at(b.track) || a.track.n - b.track.n)
}

// The torrent's subtitle files of a video: ours and a box's player take them alike
const subExt = /\.(srt|ass|ssa|vtt)$/i
export const fileName = (p: string) => p.replace(/\\/g, '/').split('/').pop() || p
const stem = (p: string) => fileName(p).replace(/\.[^.]+$/, '').toLowerCase()
const episodeIn = (p: string): [number, number] | null => {
  const m = /s(\d{1,2})[ ._-]*e(\d{1,3})/i.exec(p) || /\b(\d{1,2})x(\d{2,3})\b/i.exec(p)
  return m ? [Number(m[1]), Number(m[2])] : null
}

// subsFor: the subtitle files of the video v — named as it is (its name and more: «Film.rus.srt»), else of its episode
// by the name, else every one when the torrent has this video alone
export function subsFor(files: TorrentFile[], v: TorrentFile): TorrentFile[] {
  const subs = files.filter((x) => subExt.test(x.path || x.name))
  if (!subs.length) return []
  const vs = stem(v.path || v.name)
  // the video's name and then a separator or the end («Film.rus.srt», «Film.srt» — not «10.srt» for «1.mkv»)
  let m = subs.filter((x) => {
    const ss = stem(x.path || x.name)
    return ss === vs || (ss.startsWith(vs) && /^[ ._\-\[(]/.test(ss.slice(vs.length)))
  })
  if (!m.length && v.episode) {
    m = subs.filter((x) => {
      const e = episodeIn(x.path || x.name)
      return !!e && e[1] === v.episode && (!v.season || e[0] === v.season)
    })
  }
  if (!m.length && files.filter((x) => x.video).length === 1) m = subs
  return m.slice(0, 30)
}

// subName: a subtitle file as a player lists it — its path past the video's folder and without the video's own name,
// so the same in every episode («Rus Sub · rus»); its name when nothing else is left
export function subName(x: TorrentFile, v: TorrentFile): string {
  const dir = (v.path || '').replace(/\\/g, '/').split('/').slice(0, -1).join('/')
  let p = (x.path || x.name).replace(/\\/g, '/')
  if (dir && p.startsWith(dir + '/')) p = p.slice(dir.length + 1)
  const parts = p.replace(/\.[^.]+$/, '').split('/').filter(Boolean)
  const last = parts.pop() || '', own = stem(v.path || v.name)
  const rest = last.toLowerCase().startsWith(own) ? last.slice(own.length).replace(/^[ ._\-]+/, '') : last
  return [...parts, rest].filter(Boolean).join(' · ') || last
}

// fileTracks: the video's own subtitle files as tracks (n — the file to ask TorrServer for). The server lists every
// subtitle file of the torrent: in a series' pack the first of them is another episode's
export const fileTracks = (files: TorrentFile[], v: TorrentFile): Track[] =>
  fileSubs(subsFor(files, v), (x) => subName(x, v)).map(({ x, track }) =>
    ({ ...track, n: x.id, title: subName(x, v), codec: ((x.path || x.name).split('.').pop() || '').toLowerCase() }))

// tvSubs: the subtitles the TV's player starts with where none were chosen in this release (its own choice is the file's
// default, any language's): the setting's among those inside the file, by their order — -1: off, also when the file has
// none such or is not read. Picture subtitles among them: AVPlay may leave those out of its count, so no number is sure
// — off. «any» with nothing known: the TV's own choice (undefined)
export function tvSubs(subs: Track[] | null, mode: 'off' | 'rus' | 'any' | 'forced'): number | undefined {
  if (mode === 'off') return -1
  const inside = (subs || []).filter((t) => !t.file)
  const sure = inside.every((t) => /subrip|srt|ass|ssa|webvtt|mov_text/i.test(t.codec || ''))
  const t = sure ? pickSubs(inside.map((x) => ({ ...x, file: true })), mode) : null
  if (t) return inside.findIndex((x) => x.n === t.n)
  return mode === 'any' ? undefined : -1
}
