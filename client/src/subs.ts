// Which subtitles a video starts with, by the viewer's setting (the browser's player and the Samsung TV's).
import type { Track } from './api'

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
