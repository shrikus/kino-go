// Whether a series is watched up to its last episode out (ui/seen.ts, «Продолжить просмотр»).
export type Next = { date?: string; s?: number; e?: number; ended?: boolean }
type At = { season?: number; episode?: number }

const today = () => new Date().toISOString().slice(0, 10)

// caughtUp: the series' finished episode is the last one out — the next airs later
export function caughtUp(w: At, next?: Next, day = today()): boolean {
  if (!next || !w.episode) return false
  if (next.date && next.date > day && next.s && next.e) {
    const s = w.season || next.s
    return s > next.s || (s === next.s && w.episode >= next.e - 1)
  }
  return false
}

// allOut: every episode out is watched, by the schedule's next one (next: undefined — it has none), else by the card's
// last (last: undefined — not known; null — the card has none). undefined: last is needed to tell
export function allOut(w: At, next: Next | undefined, last: [number, number] | null | undefined, day = today()): boolean | undefined {
  if (next && next.date) {
    if (next.date > day) return caughtUp(w, next, day)
    // out already, and after the finished one. On its day the schedule may still name the very episode just watched
    if (next.s && next.e && w.episode) {
      const s = w.season || next.s
      if (next.s > s || (next.s === s && next.e > w.episode)) return false
    }
  }
  if (last === undefined) return undefined
  if (!last || !w.episode) return false
  const s = w.season || 1
  return s > last[0] || (s === last[0] && w.episode >= last[1])
}
