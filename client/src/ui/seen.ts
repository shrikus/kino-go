// What a poster marks watched (a check in its corner): a film played to the end, a series whose last episode out was
// played to the end, and what the viewer marked watched by hand. A series' last episode out: its next one airs later
// (KinoDB's schedule), else — no date known, or the series is over — the last one of its card's last season. A new
// episode out takes the check away again.
import { useEffect, useRef, useState } from 'preact/hooks'
import { api, type Item } from '../api'
import { readKept, writeKept } from '../kept'
import { quiet } from '../quiet'
import { history, seenMarks, whereIn, type Watched } from '../store'

type Next = { date?: string; s?: number; e?: number; ended?: boolean }

// caughtUp: the series' finished episode is the last one out — the next airs later
export function caughtUp(w: { season?: number; episode?: number }, next?: Next): boolean {
  if (!next || !w.episode) return false
  const today = new Date().toISOString().slice(0, 10)
  if (next.date && next.date > today && next.s && next.e) {
    const s = w.season || next.s
    return s > next.s || (s === next.s && w.episode >= next.e - 1)
  }
  return false
}

// what was asked of the series: the next episode, kept for an hour; the card's last episode, for a day (a card is a
// large answer, and a series with a date ahead is told by the date)
const HOUR = 3600 * 1000
const DAY = 24 * HOUR
const nexts = new Map<string, { v?: Next; at: number }>()
const lasts = new Map<string, { v?: [number, number]; at: number }>()
const fresh = (x?: { at: number }, life = HOUR) => !!x && Date.now() - x.at < life
let asking = false

// at the app's start: what was known at its last run, good for two minutes (then asked again)
let kept = 0 // when that was read
type Known = { nexts: [string, Next | undefined][]; lasts: [string, [number, number] | undefined, number?][] }
function recall() {
  if (kept) return
  kept = Date.now() - HOUR + 2 * 60 * 1000
  const k = readKept<Known>('series')
  if (!k) return
  for (const [id, v] of k.nexts || []) nexts.set(id, { v: v || undefined, at: kept })
  for (const [id, v, at] of k.lasts || []) lasts.set(id, { v: v || undefined, at: at || Date.now() - DAY + 2 * 60 * 1000 })
}
const remember = () => writeKept('series', { nexts: [...nexts].map(([id, x]) => [id, x.v]), lasts: [...lasts].map(([id, x]) => [id, x.v, x.at]) })

const key = (i: { type: string; id: number | string }) => i.type + ':' + i.id

// seriesDone: every episode out is watched (undefined — not known yet: isSeen asks)
export function seriesDone(w: Watched): boolean | undefined {
  recall()
  const id = String(w.item.id)
  const n = nexts.get(id)
  if (!fresh(n)) return undefined
  if (n!.v && n!.v.date && caughtUp(w, n!.v)) return true
  const today = new Date().toISOString().slice(0, 10)
  if (n!.v && n!.v.date && n!.v.date > today) return false // the next one airs later and this is not the one before
  const l = lasts.get(id)
  if (!fresh(l, DAY)) return undefined
  if (!l!.v || !w.episode) return false
  const s = w.season || 1
  return s > l!.v[0] || (s === l!.v[0] && w.episode >= l!.v[1])
}

// ask: the series not known yet — their next episodes in one request, then the cards of those with no date ahead
async function ask(list: Watched[]) {
  if (asking) return
  asking = true
  let failed = false
  try {
    const need = list.filter((w) => !fresh(nexts.get(String(w.item.id))))
    if (need.length) {
      const r = await api.nextEpisodes(need.map((w) => w.item.id)).catch(() => { failed = true; return {} as Record<string, Next> })
      const at = Date.now()
      for (const w of need) nexts.set(String(w.item.id), { v: r[String(w.item.id)], at })
    }
    const today = new Date().toISOString().slice(0, 10)
    for (const w of list) {
      const id = String(w.item.id)
      const n = nexts.get(id)
      if (n && n.v && n.v.date && n.v.date > today) continue // decided by the schedule
      if (fresh(lasts.get(id), DAY)) continue
      await quiet()
      const c = await api.card('tv', w.item.id).catch(() => { failed = true; return null })
      const ss = ((c && c.seasons) || []).filter((x) => x.n > 0 && x.episodes > 0)
      const last = ss.length ? ss.reduce((a, b) => (b.n > a.n ? b : a)) : null
      lasts.set(id, { v: last ? [last.n, last.episodes] : undefined, at: Date.now() })
    }
    if (!failed) remember()
  } finally {
    asking = false
  }
  window.dispatchEvent(new Event('kg-seen'))
}

// the index of what is marked, made again when the history changes (read() hands the same array back until then)
let made: { from: Watched[]; set: Set<string>; at: number } | null = null
function index(): Set<string> {
  const from = history.list()
  if (made && made.from === from && Date.now() - made.at < HOUR) return made.set
  const set = new Set<string>()
  const series: Watched[] = []
  for (const x of from) {
    const w = whereIn(x)
    if (!w.done) continue
    else if (w.item.type !== 'tv') set.add(key(w.item))
    else if (typeof w.item.id === 'number' || String(w.item.id).startsWith('kp-')) series.push(w)
  }
  let unknown: Watched[] = []
  for (const w of series.slice(0, 30)) {
    const d = seriesDone(w)
    if (d) set.add(key(w.item))
    else if (d === undefined) unknown.push(w)
  }
  if (unknown.length) ask(unknown) // answered: 'kg-seen' makes it again
  else made = { from, set, at: series.some((w) => (nexts.get(String(w.item.id)) || { at: 0 }).at === kept) ? kept : Date.now() } // of the last run: as long as that is good
  return set
}

window.addEventListener('kg-seen', () => { made = null })

// isSeen: the viewer's own mark first (unless the title was started again after it, or — a series marked watched —
// its next episode is out since), else what the history says
export function isSeen(i: Item): boolean {
  const m = seenMarks.get(i)
  if (m) {
    const w = history.last(i)
    const aired = m.on && !!m.until && new Date().toISOString().slice(0, 10) >= m.until
    if ((!w || w.at < m.at) && !aired) return m.on
  }
  return index().has(key(i))
}

// markSeen: the viewer marks a title watched or takes the mark off; a series marked watched keeps the mark until its
// next episode airs (KinoDB's schedule asked now: an ended series, or none known — for good)
export function markSeen(i: Item, on: boolean) {
  seenMarks.set(i, on)
  const id = i.id
  if (!on || i.type !== 'tv' || !((typeof id === 'number' && id > 0) || String(id).startsWith('kp-'))) return
  const at = seenMarks.get(i)!.at
  api.nextEpisodes([id]).then((r) => {
    const n = r[String(id)]
    if (n && n.date) seenMarks.until(i, at, n.date)
  }, () => {})
}

// useSeen: whether a poster's title is marked watched; redrawn when the series' answers come
export function useSeen(i: Item): boolean {
  const [, redraw] = useState(0)
  const seen = isSeen(i)
  const was = useRef(seen)
  was.current = seen
  useEffect(() => {
    const f = () => { if (isSeen(i) !== was.current) redraw((n) => n + 1) } // the ones it changes alone: hundreds on the home screen
    window.addEventListener('kg-seen', f)
    return () => window.removeEventListener('kg-seen', f)
  }, [i])
  return seen
}
