// A box player's result that came when no player screen was there to take it. A box short of memory may kill
// KinoGo's page (its WebView's renderer, or the whole app) while a heavy video plays in another app (ViMu with a 4K
// remux): the result then reaches a fresh page. What the player screen was waiting for is kept here (away), and the
// fresh page applies the result as the screen would: where it stopped, or watched (AndroidJS.takePlayerResult).

import { api, type Card, type Item, type TorrentFile } from './api'
import { episodes, history, lastMinutes, nearEnd, timecodes } from './store'
import { torr } from './torr'

// PlayerDone: what our Android app says when the box's player closes (AndroidJS.playerResults) — seconds; blind: the
// player had no way to say where it stopped
export type PlayerDone = { ok: boolean; elapsed: number; position?: number; duration?: number; end?: string; error?: string; url?: string; at?: number; blind?: boolean; tracks?: { a?: number; t?: number } }

type Ep = { id: number; s: number; e: number }
// Away: the title, the release's torrent and the file handed to the player, the episodes in its order (season and
// episode of each: the player may go on along them), when
type Away = { item: Item; hash: string; file: number; eps: Ep[]; at: number; runtime?: number }

const KEY = 'kg_box_away'

// playedOut: the player says it played to the end (not within a minute with no position: it failed at once), or it
// stopped in the last minutes or in the end credits (credits: where they start, when known), or (a player that says nothing, as Zidoo's) was open for 90% of the video's length.
// The player's own «to the end» with a position is taken only where that position is near the end, when a length is
// known — the file's (d), else the card's runtime (runtime, seconds: a cut may differ, so 80% of it): VLC says
// «completed» too when it quits early (a stream that ran dry, a decoder it lacks) — at 0:08 that is no watched film
// (blind and open far longer than the video lasts: the box was left on something else — nothing is known)
export function playedOut(r: PlayerDone, d: number, credits?: number, runtime?: number): boolean {
  const pos = r.position || 0
  const end = d > 0 ? d * 0.9 : runtime && runtime > 0 ? runtime * 0.8 : 0
  return (r.end === 'playback_completion' && (pos > 0 ? pos >= end : r.elapsed >= 60))
    || nearEnd(pos, d, credits)
    || (!pos && d > 0 && r.elapsed >= d * 0.9 && !(r.blind && r.elapsed > d * 1.3 + 600))
}

// reallyOver: of what counts as watched, what surely was the end — the next episode starts by itself only then. A stop
// in the last tenth with no credits known (nearEnd) is a viewer leaving: watched, and nothing starts
export const reallyOver = (r: PlayerDone, d: number, credits?: number): boolean =>
  r.end === 'playback_completion' || !r.position || lastMinutes(r.position, d) || (!!credits && nearEnd(r.position, d, credits))

// runtimeOf: a film's runtime from its card, in seconds (a series' episodes differ: none)
export const runtimeOf = (item: Item): number | undefined => {
  const m = item.type === 'movie' ? (item as Card).runtime : undefined
  return m && m > 0 ? m * 60 : undefined
}

// creditsFor: where the end credits start in what an outside player played — it says only where it stopped. Asked when
// that is in the video's last third and not yet its last minutes (nothing to ask otherwise); 5 s at most
export async function creditsFor(item: Item, s: number, e: number, pos: number, d: number): Promise<number | undefined> {
  if (!(d > 0) || pos < d * 0.67 || lastMinutes(pos, d) || (item.type === 'tv' && !e)) return undefined
  const m = await Promise.race([
    api.markers(item, s || undefined, e || undefined, d).catch(() => null),
    new Promise<null>((res) => setTimeout(() => res(null), 5000)),
  ])
  return m && m.credits && m.credits[0] > 0 ? m.credits[0] : undefined
}

export const boxAway = {
  // set: the player screen hands a file to the box's player
  set(item: Item, hash: string, file: TorrentFile, eps: Ep[]) {
    const a: Away = { item: { type: item.type, id: item.id, title: item.title, year: item.year, poster: item.poster, backdrop: item.backdrop }, hash, file: file.id, eps, at: Date.now(),
      runtime: runtimeOf(item) }
    try {
      localStorage.setItem(KEY, JSON.stringify(a))
    } catch { /* full */ }
  },
  // clear: the player screen took the result itself, or left
  clear() {
    localStorage.removeItem(KEY)
  },
}

function takeAway(): Away | null {
  const s = localStorage.getItem(KEY)
  localStorage.removeItem(KEY)
  if (!s) return null
  try {
    return JSON.parse(s) as Away
  } catch {
    return null
  }
}

// applyLate: a result waiting in the app is taken and applied to what was handed away (the user's store is in by now)
async function applyLate() {
  const android = (window as any).AndroidJS
  if (!android || typeof android.takePlayerResult !== 'function') return
  const raw: string = android.takePlayerResult()
  if (!raw) return
  const a = takeAway()
  let r: PlayerDone
  try {
    r = JSON.parse(raw)
  } catch {
    return
  }
  // a hand-off of a day ago or more, or one after the result: not this result's
  if (!a || !a.item || (r.at && (a.at > r.at || r.at - a.at > 24 * 3600e3)) || r.end === 'error' || r.end === 'cancel') return
  const ep = (id: number) => a.eps.find((x) => x.id === id)
  const tv = a.item.type === 'tv'
  // the player went on along the episodes: those before the one it stopped on are watched
  let cur = a.file
  const at = r.url ? /[?&]index=(\d+)/.exec(r.url) : null
  if (at && Number(at[1]) !== a.file) {
    const to = a.eps.findIndex((x) => x.id === Number(at[1])), from = a.eps.findIndex((x) => x.id === a.file)
    if (to >= 0) {
      if (from >= 0 && to > from) for (const x of a.eps.slice(from, to)) {
        timecodes.remove(a.hash, x.id)
        if (tv && x.s && x.e) episodes.done(a.item, x.s, x.e)
      }
      cur = Number(at[1])
    }
  }
  let d = r.duration || 0
  if (!d) d = await Promise.race([
    torr.tracks(a.hash, cur).then((t) => t.duration || 0, () => 0),
    new Promise<number>((res) => setTimeout(() => res(0), 10000)),
  ])
  const pos = r.position || 0
  const e = ep(cur)
  const credits = r.end === 'next' ? undefined : await creditsFor(a.item, e ? e.s : 0, e ? e.e : 0, pos, d)
  if (r.end === 'next' || playedOut(r, d, credits, a.runtime)) {
    timecodes.remove(a.hash, cur)
    if (tv && e && e.s && e.e) episodes.done(a.item, e.s, e.e)
    history.finished(a.item)
  } else if (pos > 30 && (d || a.runtime || 0) > pos) {
    const len = d || a.runtime || 0 // the card's runtime when the file's length is not known
    timecodes.set(a.hash, cur, pos, len)
    if (tv && e && e.s && e.e) episodes.watching(a.item, e.s, e.e, pos, len, credits)
  }
  window.dispatchEvent(new Event('kg-seen')) // the posters and cards shown draw their marks again
}

// initBoxLate: at the start (the user's store synced) and whenever the app says a result is waiting
export function initBoxLate() {
  const w = window as any
  w.kgPlayerLate = () => { applyLate().catch(() => {}) }
  applyLate().catch(() => {})
}
