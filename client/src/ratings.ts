// Other sites' ratings for a film's card, from the ratings module (Kinopoisk, IMDb, Rotten Tomatoes, Metacritic,
// Letterboxd): asked once when the card opens, kept on the server. No module or no keys: nothing is shown, TMDB's
// rating stays.
import { useEffect, useState } from 'preact/hooks'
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

// useRatings: a film's ratings (null: not yet, or none). lazy (the home screen's hero, passing over titles): what the
// server keeps at once, the sources asked only when the title stays 2 s (their keys have daily limits)
export function useRatings(item: Pick<Item, 'type' | 'id'> | null | undefined, imdb?: string, lazy = false): Ratings | null {
  const [r, setR] = useState<Ratings | null>(null)
  const ok = !!item && !!item.id && (item.type === 'movie' || item.type === 'tv')
  useEffect(() => {
    setR(null)
    if (!ok) return
    let gone = false
    const ask = (cached: boolean) => {
      // v=2: past what a browser kept of the answers before a film's Kinopoisk id came with no ratings yet (an hour)
      const q = ['v=2', imdb ? 'imdb=' + encodeURIComponent(imdb) : '', cached ? 'cached=1' : ''].filter(Boolean).join('&')
      return fetch(`/m/ratings/${item!.type}/${item!.id}` + (q ? '?' + q : ''))
        .then((x) => (x.ok ? x.json() : null)).then((x) => { if (!gone && x) setR(x) }, () => {})
    }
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
