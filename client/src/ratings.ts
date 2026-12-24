// Other sites' ratings for a film's card, from the ratings module (Kinopoisk, IMDb, Rotten Tomatoes,
// Metacritic): asked once when the card opens, kept on the server. No module or no keys: nothing is shown, TMDB's
// rating stays.
import { useEffect, useRef, useState } from 'preact/hooks'
import type { Item } from './api'

export interface Ratings {
  kp?: number
  kp_votes?: number
  kp_id?: number
  imdb?: number
  imdb_votes?: number
  rt?: number // Rotten Tomatoes, critics, %
  rt_fresh?: boolean
  rt_audience?: number
  mc?: number // Metacritic, critics, of 100
  mc_user?: number
  letterboxd?: number // of 5
  trakt?: number
}

// known: the answers of the last half an hour (100 at most) — a card opened again, or whose poster was dwelt on
// (ahead.ts), shows its ratings at once
// imdb: the IMDb id they were asked with ('' — without)
const known = new Map<string, { r: Ratings; at: number; imdb: string }>()
const keyOf = (item: Pick<Item, 'type' | 'id'>) => item.type + ':' + item.id
const kept = (item: Pick<Item, 'type' | 'id'>): Ratings | null => {
  const k = known.get(keyOf(item))
  return k && Date.now() - k.at < 30 * 60_000 ? k.r : null
}

// ratingsHere: a title's ratings, asked with this IMDb id, are here already
export function ratingsHere(item: Pick<Item, 'type' | 'id'>, imdb?: string): boolean {
  const k = known.get(keyOf(item))
  return !!k && Date.now() - k.at < 30 * 60_000 && (!imdb || k.imdb === imdb)
}

// askRatings: a title's ratings from the server. cached: only what it has already; v=2: past what a browser kept of the
// answers before a film's Kinopoisk id came with no ratings yet (an hour)
export async function askRatings(item: Pick<Item, 'type' | 'id'>, imdb?: string, cached = false): Promise<Ratings | null> {
  const q = ['v=2', imdb ? 'imdb=' + encodeURIComponent(imdb) : '', cached ? 'cached=1' : ''].filter(Boolean).join('&')
  const x = await fetch(`/m/ratings/${item.type}/${item.id}?${q}`)
  const r: Ratings | null = x.ok ? await x.json() : null
  if (r && !cached) {
    known.delete(keyOf(item))
    known.set(keyOf(item), { r, at: Date.now(), imdb: imdb || '' })
    if (known.size > 100) known.delete(known.keys().next().value as string)
  }
  return r
}

// useRatings: a film's ratings (null: not yet, or none). lazy (the home screen's hero, passing over titles): what the
// server keeps at once, the sources asked only when the title stays 2 s (their keys have daily limits). done: the
// answer asked with that IMDb id is in, or failed
export function useRatings(item: Pick<Item, 'type' | 'id'> | null | undefined, imdb?: string, lazy = false, done?: (imdb: string) => void): Ratings | null {
  const ok = !!item && !!item.id && (item.type === 'movie' || item.type === 'tv')
  const [r, setR] = useState<Ratings | null>(() => (ok ? kept(item!) : null))
  const of = useRef('')
  useEffect(() => {
    // asked again with the IMDb id (the card is in): the same title's ratings stay on the screen meanwhile
    const key = ok ? keyOf(item!) : ''
    if (of.current !== key || !ok) setR(ok ? kept(item!) : null)
    of.current = key
    if (!ok) return
    let gone = false
    const ask = (cached: boolean) => { askRatings(item!, imdb, cached).then((x) => { if (!gone && x) setR(x) }, () => {}).then(() => { if (!gone && done) done(imdb || '') }) }
    let t = 0
    if (lazy) {
      ask(true)
      t = window.setTimeout(() => ask(false), 2000)
    } else ask(false)
    return () => { gone = true; clearTimeout(t) }
  }, [ok && item!.type, ok && item!.id, imdb, lazy])
  return r
}

// votes: "1,3 млн", "31 тыс.", "540"
export function votes(n?: number) {
  if (!n) return ''
  if (n >= 1e6) return (n / 1e6).toFixed(1).replace('.', ',').replace(',0', '') + ' млн'
  if (n >= 1000) return Math.round(n / 1000) + ' тыс.'
  return String(n)
}
