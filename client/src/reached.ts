// reached: a series' history entry carried on over the episodes marked watched since. The history knows only what was
// started last; an episode marked watched by hand is in the episodes' marks alone, and the card and the home screen
// went on offering it.
export interface EpEntry {
  season?: number
  episode?: number
  done?: boolean
  at: number
}

// mark: an episode's mark (episodes.get). seasons: how many episodes each has, when known. The entry comes back as it
// is while its episode is not watched through; else done, at the last watched episode in a row after it. Played to its
// end — only the ones marked after that start are passed over: whoever watches a series again goes on to its next one.
export function reached<T extends EpEntry>(w: T, mark: (s: number, e: number) => { done?: boolean; at: number } | undefined,
  seasons?: { n: number; episodes: number }[]): T {
  if (!w.episode) return w
  let s = w.season || 1, e = w.episode
  const own = mark(s, e)
  if (!w.done && !(own && own.done)) return w
  const since = w.done ? w.at : 0
  const seen = (s: number, e: number) => {
    const m = mark(s, e)
    return !!m && !!m.done && m.at >= since
  }
  for (;;) {
    const cur = seasons && seasons.find((x) => x.n === s)
    const size = cur ? cur.episodes : 0
    if ((!size || e < size) && seen(s, e + 1)) e++
    else if ((!size || e >= size) && seen(s + 1, 1)) { s++; e = 1 }
    else break
  }
  return { ...w, done: true, season: w.season || s > 1 ? s : w.season, episode: e }
}
