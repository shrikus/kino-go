// The user's state: settings, bookmarks, history, resume points. It lives on the server, per user (/api/me), the
// same on every device they log in from; this device keeps a copy in localStorage (the app reads it synchronously)
// and writes changes back a moment later, merged with what other devices wrote meanwhile (docsync.ts, merge.ts).
// A guest's stays on the device only (the server keeps nothing for guests).
// The device's own settings live on the server too, with the device (/api/device), whoever uses it: its TorrServer
// (deviceTS), the IPTV playlists of its own (tvPlaylists), whether it syncs what is watched (deviceSync), and the settings in
// deviceKeys (which player a box opens, the interface size, animation, background pictures) — they depend on the
// screen, the box and the home it stands in, not on the person; a user can change them from another device. With
// syncing off, the history and resume points stay on the device. The TV/desktop view and the volume stay local.
import type { Item, Release } from './api'
import { docSync } from './docsync'
import type { External } from './external'
import { mergeDoc } from './merge'
import { framed } from './shell'
import { joined, parted, type TvPlaylist } from './playlists'
import { reached } from './reached'

// With syncing off, the history and the resume points stay on the device, per user (kg_history@anna): one who
// switches to a child's profile here must not leave their history to it. The plain key is the copy of the account's
// document (syncing on) — always the current user's: it goes away when another user comes (sync).
const perUser = ['history', 'timecodes', 'searches', 'episodes', 'seen', 'started', 'trackpicks']
let me = localStorage.getItem('kg_user') || ''
const scoped = (key: string) => (perUser.includes(key) && me && !deviceSync.on() ? 'kg_' + key + '@' + me : '')

// elsewhere: another tab of this browser is another user's by now — the copies are theirs, this page writes nothing into
// them (and starts over as soon as it learns who it is: main.tsx)
const elsewhere = () => (localStorage.getItem('kg_user') || '') !== me
window.addEventListener('storage', (e) => {
  if (e.key !== 'kg_user' || !elsewhere()) return
  docs.stop()
  window.dispatchEvent(new Event('kg-auth'))
})

// parsed: the last value read per key, with the text it came from — a screen reads the history and the resume points
// for every poster it draws, and parsing them again each time was most of a TV's work on the home screen. Read again
// only when the stored text changed (a write, another tab, a sync).
const parsed = new Map<string, { raw: string; v: unknown }>()

function read<T>(key: string, def: T): T {
  try {
    const sk = scoped(key)
    // not kept here yet: what the device had before (the account's copy, or older builds' shared one) is this user's
    const v = (sk && localStorage.getItem(sk)) || localStorage.getItem('kg_' + key)
    if (!v) return def
    const hit = parsed.get(key)
    if (hit && hit.raw === v) return hit.v as T
    const out = JSON.parse(v) as T
    parsed.set(key, { raw: v, v: out })
    return out
  } catch {
    return def
  }
}

function write(key: string, v: unknown) {
  if (elsewhere()) return
  try {
    localStorage.setItem(scoped(key) || 'kg_' + key, JSON.stringify(v))
  } catch {
    /* storage full or disabled */
  }
  const kind = kindOf[key]
  if (kind) dirty(kind)
  if (deviceParts.includes(key)) deviceDirty()
}

const strip = (i: Item): Item => ({
  id: i.id, type: i.type, title: i.title, original: i.original, year: i.year, poster: i.poster, backdrop: i.backdrop, rating: i.rating,
})
const same = (a: Item, b: Item) => a.id === b.id && a.type === b.type

// searches: the user's recent searches (newest first), the same on their devices — the Search screen offers them
export const searches = {
  list: () => read<string[]>('searches', []),
  add(q: string) {
    q = q.trim().replace(/\s+/g, ' ')
    if (q.length < 2) return
    const low = q.toLowerCase()
    const list = searches.list()
    if (list[0] === q) return
    write('searches', [q, ...list.filter((x) => x.toLowerCase() !== low)].slice(0, 20))
  },
  remove(q: string) {
    write('searches', searches.list().filter((x) => x !== q))
  },
  clear() {
    write('searches', [])
  },
}

// freshen: a stored item's names and year as the card has them now — bookmarks and the history keep the item as it
// was when it was added (a title named in English then, translated later), so an open card brings them up to date.
// Not the pictures (the card's may be another size than a tile's). Written only when something changed
const fresher = (old: Item, now: Item): Item | null => {
  const next = strip(old)
  let changed = false
  for (const k of ['title', 'original', 'year'] as const) {
    const v = now[k]
    if (!v) continue
    if (next[k] !== v) {
      ;(next as any)[k] = v
      changed = true
    }
  }
  return changed ? next : null
}

export function freshen(now: Item) {
  const marks = bookmarks.list()
  const bi = marks.findIndex((b) => same(b, now))
  const b = bi >= 0 ? fresher(marks[bi], now) : null
  if (b) {
    const list = marks.slice()
    list[bi] = b
    write('bookmarks', list)
  }
  const seen = history.list()
  const hi = seen.findIndex((w) => same(w.item, now))
  const h = hi >= 0 ? fresher(seen[hi].item, now) : null
  if (h) {
    const list = seen.slice()
    list[hi] = { ...list[hi], item: h }
    write('history', list)
  }
}

export const bookmarks = {
  list: () => read<Item[]>('bookmarks', []),
  has: (i: Item) => bookmarks.list().some((b) => same(b, i)),
  toggle(i: Item): boolean {
    const list = bookmarks.list()
    const on = !list.some((b) => same(b, i))
    write('bookmarks', on ? [strip(i), ...list] : list.filter((b) => !same(b, i)))
    return on
  },
}

// WatchedRelease: the release a title was last started from — enough to start it again («Продолжить»)
export interface WatchedRelease {
  source: string
  title: string
  link: string
  magnet?: string
  badges: string[]
  seasons?: [number, number] // what the release holds (a season pack: the next episode is in it too)
  episodes?: [number, number]
}

export interface Watched {
  item: Item
  season?: number
  episode?: number
  at: number
  release?: WatchedRelease
  hash?: string // the torrent and its file: the resume point's key (timecodes)
  file?: number
  done?: boolean // played to the end (a series: the next episode is what comes)
  hidden?: boolean // taken out of «Продолжить просмотр» by the viewer (stays in the history; a new start brings it back)
  outside?: boolean // played in the box's player or an app: no resume point to tell how far
}

// asRelease: a stored release as the player takes it
export const asRelease = (r: WatchedRelease): Release => ({
  source: r.source, title: r.title, link: r.link, magnet: r.magnet, ref: r.source + '|' + r.link, badges: r.badges || [], size: 0, seeders: 0, leechers: 0, score: 0,
  features: { res: 0, seasons: r.seasons || [0, 0], episodes: r.episodes || [0, 0] },
})

export const history = {
  list: () => read<Watched[]>('history', []),
  last: (i: Item) => history.list().find((w) => same(w.item, i)),
  add(i: Item, season?: number, episode?: number, from?: { release: Release; hash: string; file: number; outside?: boolean }) {
    const list = history.list().filter((w) => !same(w.item, i))
    const r = from && from.release
    const release: WatchedRelease | undefined = r && (r.link || r.magnet) ? {
      source: r.source, title: r.title, link: r.link, magnet: r.magnet, badges: r.badges,
      seasons: r.features && r.features.seasons, episodes: r.features && r.features.episodes,
    } : undefined
    write('history', [{ item: strip(i), season, episode, at: Date.now(), release, hash: from && from.hash, file: from && from.file, outside: from && from.outside }, ...list].slice(0, 200))
    if (from) started.note(r && r.ref, from.hash)
  },
  // hide: out of «Продолжить просмотр», kept in the history
  hide(i: Item) {
    const list = history.list()
    const w = list.find((x) => same(x.item, i))
    if (!w) return
    w.hidden = true
    write('history', list)
  },
  // seen: marked watched by the viewer — out of «Продолжить просмотр», kept in the history as watched
  seen(i: Item) {
    const list = history.list()
    const w = list.find((x) => same(x.item, i))
    if (!w) return
    w.done = true
    w.hidden = true
    write('history', list)
    seenMarks.set(i, true)
  },
  // remove: out of the history altogether
  remove(i: Item) {
    write('history', history.list().filter((w) => !same(w.item, i)))
  },
  // finished: the title's last entry was played to the end
  finished(i: Item) {
    const list = history.list()
    const w = list.find((x) => same(x.item, i))
    if (!w || w.done) return
    w.done = true
    write('history', list)
  },
}

// seenMarks: a title marked watched, or its mark taken off, by the viewer (a long OK on its poster) — over what the
// history says (ui/seen.ts) until it is played to the end again; a series marked watched until its next episode airs
// (until: that day, when known — ui/seen.ts markSeen). By the title, the latest 2000
type SeenMark = { on: boolean; at: number; until?: string }
export const seenMarks = {
  get: (i: { type: string; id: number | string }): SeenMark | undefined =>
    read<Record<string, SeenMark>>('seen', {})[i.type + ':' + i.id],
  set(i: { type: string; id: number | string }, on: boolean) {
    const all = { ...read<Record<string, SeenMark>>('seen', {}) }
    all[i.type + ':' + i.id] = { on, at: Date.now() }
    const keys = Object.keys(all)
    if (keys.length > 2000) keys.sort((a, b) => all[a].at - all[b].at).slice(0, keys.length - 2000).forEach((k) => delete all[k])
    write('seen', all)
    window.dispatchEvent(new Event('kg-seen'))
  },
  // until: the day the mark set at at stops holding (the series' next episode); a mark set again since: left alone
  until(i: { type: string; id: number | string }, at: number, day: string) {
    const all = { ...read<Record<string, SeenMark>>('seen', {}) }
    const m = all[i.type + ':' + i.id]
    if (!m || m.at !== at || !m.on) return
    all[i.type + ':' + i.id] = { ...m, until: day }
    write('seen', all)
    window.dispatchEvent(new Event('kg-seen'))
  },
}

// started: the releases this viewer started — by the list's ref and by the torrent's hash, the latest 500 — so a release
// list marks those (an eye); the older starts are known by the history's releases and the resume points' hashes too
export const started = {
  note(ref: string | undefined, hash: string | undefined) {
    const all = read<Record<string, number>>('started', {})
    const now = Date.now()
    if (ref) all['r:' + ref] = now
    if (hash) all['h:' + hash.toLowerCase()] = now
    if (ref && hash) all['x:' + hash.toLowerCase() + ':' + ref] = now // the release ↔ its torrent: the list may not know the hash
    const keys = Object.keys(all)
    if (keys.length > 500) keys.sort((a, b) => all[a] - all[b]).slice(0, keys.length - 500).forEach((k) => delete all[k])
    write('started', all)
  },
  // index: what was started, asked of a release (ref, hash): how far its file last played (0..1; 0 — not known), or
  // undefined — never started
  index(): (r: { ref: string; hash?: string }) => number | undefined {
    const all = read<Record<string, number>>('started', {})
    const refs = new Set<string>(), hashes = new Map<string, number>()
    const refHash = new Map<string, string>() // a release (ref) → its torrent, as the history knows: the list often has no hash
    for (const k of Object.keys(all)) {
      if (k.startsWith('r:')) refs.add(k.slice(2))
      else if (k.startsWith('h:')) hashes.set(k.slice(2), 0)
      else if (k.startsWith('x:')) { const i = k.indexOf(':', 2); refHash.set(k.slice(i + 1), k.slice(2, i)) }
    }
    for (const w of history.list()) {
      if (w.release) refs.add(w.release.source + '|' + w.release.link)
      if (w.hash) hashes.set(w.hash.toLowerCase(), 0)
      if (w.release && w.hash) refHash.set(w.release.source + '|' + w.release.link, w.hash.toLowerCase())
    }
    // a torrent's latest resume point: how far it went
    const last = new Map<string, Timecode>()
    for (const [k, t] of Object.entries(read<Record<string, Timecode>>('timecodes', {}))) {
      const h = k.slice(0, k.lastIndexOf('_')).toLowerCase()
      const was = last.get(h)
      if (!was || t.at > was.at) last.set(h, t)
    }
    for (const [h, t] of last) hashes.set(h, t.d > 0 ? Math.min(1, t.t / t.d) : 0)
    // a film played to the end: its resume point is gone then, the history says it was watched through — unless it was
    // started again since (a newer resume point tells how far). A series' «done» is one episode's: not the release's
    for (const w of history.list()) {
      if (!w.done || w.season || !w.hash) continue
      const h = w.hash.toLowerCase(), t = last.get(h)
      if (!t || t.at <= w.at) hashes.set(h, 1)
    }
    return (r) => {
      const hash = (r.hash && r.hash.toLowerCase()) || refHash.get(r.ref)
      const h = hash ? hashes.get(hash) : undefined
      if (h !== undefined) return h
      return refs.has(r.ref) ? 0 : undefined
    }
  },
}

// episodes: how far each episode of a series was watched — by the series and the episode, whatever release played it
// (the card's episodes and the release's files show it as a bar; a resume point goes away at the end, this stays: a
// watched one is done). The latest 3000; the viewer marks one watched or not by hand (a long press)
export interface EpisodeMark {
  t: number // seconds watched (0: marked by hand)
  d: number // its duration (0: not known)
  done?: boolean
  at: number
}
type Series = { type: string; id: number | string }
const epKey = (i: Series, s: number, e: number) => i.type + ':' + i.id + ':' + s + ':' + e
export const episodes = {
  get: (i: Series, s: number, e: number): EpisodeMark | undefined => read<Record<string, EpisodeMark>>('episodes', {})[epKey(i, s, e)],
  // part: how far, 0..1 (a done one 1; none 0)
  part(i: Series, s: number, e: number): number {
    const m = episodes.get(i, s, e)
    if (!m) return 0
    if (m.done) return 1
    return m.d > 0 ? Math.min(1, m.t / m.d) : 0
  },
  put(i: Series, s: number, e: number, m: Omit<EpisodeMark, 'at'>) {
    if (!s || !e || !i.id) return
    const all = read<Record<string, EpisodeMark>>('episodes', {})
    all[epKey(i, s, e)] = { ...m, at: Date.now() }
    const keys = Object.keys(all)
    if (keys.length > 3000) keys.sort((a, b) => all[a].at - all[b].at).slice(0, keys.length - 3000).forEach((k) => delete all[k])
    write('episodes', all)
  },
  // begun: some episode of the series was watched through
  begun(i: Series): boolean {
    const all = read<Record<string, EpisodeMark>>('episodes', {})
    const p = i.type + ':' + i.id + ':'
    return Object.keys(all).some((k) => k.startsWith(p) && !!all[k].done)
  },
  // watching: the player's position; at its end (nearEnd), done. A watched one started again stays watched for its
  // first 3 minutes: a start by mistake
  watching(i: Series, s: number, e: number, t: number, d: number, credits?: number) {
    const done = nearEnd(t, d, credits)
    const was = episodes.get(i, s, e)
    if (!done && t < 180 && was && was.done) return
    episodes.put(i, s, e, { t, d, done })
  },
  done(i: Series, s: number, e: number) {
    const m = episodes.get(i, s, e)
    episodes.put(i, s, e, { t: m && m.d ? m.d : 0, d: m ? m.d : 0, done: true })
  },
  clear(i: Series, s: number, e: number) {
    const all = read<Record<string, EpisodeMark>>('episodes', {})
    delete all[epKey(i, s, e)]
    write('episodes', all)
  },
}

// whereIn: a title's history entry with the episodes marked watched since counted in (reached.ts)
export const whereIn = (w: Watched, seasons?: { n: number; episodes: number }[]): Watched =>
  w.item.type === 'tv' ? reached(w, (s, e) => episodes.get(w.item, s, e), seasons) : w

// lastMinutes: the last 4% of a video (90 s at least): its end, whatever is known of the credits
export const lastMinutes = (t: number, d: number): boolean => t > 0 && d > 0 && t >= d - Math.max(90, d * 0.04)

// nearEnd: a position that counts as watched through — the last minutes, or in the end credits (KinoDB's marker: where
// they start; only one in the last third, a marker of another cut would be anywhere). Nobody knows where they start
// (a new series, mostly): the last 10%, 10 minutes at most — a viewer leaves as the credits begin
export function nearEnd(t: number, d: number, credits?: number): boolean {
  if (!(t > 0 && d > 0)) return false
  const known = !!credits && credits >= d * 0.67 && credits < d
  return lastMinutes(t, d) || t >= (known ? credits! : d - Math.min(600, d * 0.1))
}

// Resume points: where a file was stopped (by torrent hash and file), the latest 500
export interface Timecode {
  t: number // seconds
  d: number // the duration
  at: number
}

export const timecodes = {
  get: (hash: string, file: number): Timecode | undefined => read<Record<string, Timecode>>('timecodes', {})[hash + '_' + file],
  set(hash: string, file: number, t: number, d: number) {
    const all = read<Record<string, Timecode>>('timecodes', {})
    all[hash + '_' + file] = { t, d, at: Date.now() }
    const keys = Object.keys(all)
    if (keys.length > 500) {
      keys.sort((a, b) => all[a].at - all[b].at).slice(0, keys.length - 500).forEach((k) => delete all[k])
    }
    write('timecodes', all)
  },
  remove(hash: string, file: number) {
    const all = read<Record<string, Timecode>>('timecodes', {})
    delete all[hash + '_' + file]
    write('timecodes', all)
  },
}

// TrackPick: the sound and subtitles a viewer chose in a release (a series' pack: every episode the same), taken again
// for its next file. Browser: a track by its language, title and kind (key), its number when the key is not found;
// subs null — turned off. tv: what our Samsung TV app's player chose, by its own order of each kind (AVPlay's), t -1 —
// subtitles off. Kept with the resume points (the same document, synced as they are).
export interface TrackPick {
  a?: { key: string; n: number }
  s?: { key: string; n: number; file: boolean } | null
  tv?: { a?: number; t?: number }
  at: number
}

export const trackPicks = {
  get: (hash: string): TrackPick | undefined => read<Record<string, TrackPick>>('trackpicks', {})[hash],
  set(hash: string, change: Partial<TrackPick>) {
    const all = read<Record<string, TrackPick>>('trackpicks', {})
    const cur = all[hash] || { at: 0 }
    all[hash] = { ...cur, ...change, tv: change.tv ? { ...cur.tv, ...change.tv } : cur.tv, at: Date.now() }
    const keys = Object.keys(all)
    if (keys.length > 200) keys.sort((x, y) => all[x].at - all[y].at).slice(0, keys.length - 200).forEach((k) => delete all[k])
    write('trackpicks', all)
  },
}

// Settings (the Settings screen). The shared TorrServer's are on the server: api.tsSettings.
// TvState: live TV — favourite channels, the last channel and group
export interface TvState {
  fav: string[]
  last?: string
  group?: string
  playlists?: TvPlaylist[] // the account's (tvPlaylists)
}

export const tv = {
  get: () => read<TvState>('tv', { fav: [] }),
  set(patch: Partial<TvState>) {
    write('tv', { ...tv.get(), ...patch })
  },
  toggleFav(id: string) {
    const fav = tv.get().fav || []
    tv.set({ fav: fav.includes(id) ? fav.filter((x) => x !== id) : [...fav, id] })
  },
}

export interface Settings {
  // interface
  theme: 'dark' | 'light' | 'auto' // auto: as the system says
  scale: number // the interface size: 0.9 | 1 | 1.1 (this device's)
  animation: boolean // (this device's)
  backdrops: boolean // background pictures, off on a weak box (this device's)
  cardPoster?: boolean // the poster at the left of a card, OK — full screen (this device's; off on a weak box)
  episodesNewFirst?: boolean // a series' episodes from the newest (unset: from the first)
  seasonsNewFirst?: boolean // a series' seasons from the newest, the newest open (unset: from the first)
  cardPlot?: boolean | 'button' // a card's plot: under its buttons (unset, true), behind a button «Описание» of its own, or not at all
  cardPeople?: boolean // a card's «Персоны» (unset: yes)
  cardFacts?: boolean // a card's «Знаете ли вы, что…» and «Ошибки в фильме» (unset: yes)
  cardRelated?: boolean // a card's «Похожие» (unset: yes)
  cardStills?: boolean // a card's «Кадры» (unset: yes)
  cardAwards?: boolean // a card's «Награды» (unset: yes)
  cardDetails?: boolean // a card's «Подробности»: money, premieres, critics (unset: yes)
  cardTrailer?: boolean // was: the trailer behind a card on/off — false still means off where cardTrailerDelay is unset
  cardTrailerDelay?: number // the trailer behind a card left open this many seconds (5 — the default, 10, 15, 30), 0 — none (this device's; off on a weak box)
  cardTrailerSound?: boolean // the trailer with its sound (the default: silent) (this device's)
  cardTrailerHidePoster?: boolean // the card's poster fades out while its trailer plays (the default: it stays) (this device's)
  cardTrailerVoice?: 'ru' | 'orig' // TMDB's Russian-voiced trailers first when there are some (the default), or the original's order (this device's)
  beauty?: boolean // «Красота»: shades and see-through (the backdrop under the top bar, the card's buttons, the home gradient); off: plain (this device's)
  ratingsHidden?: string[] // the rating sites not shown on a card: kp, imdb, tmdb, rt, mc, lb (this device's)
  cardDim?: number // how dark the frame and the trailer behind a card are, % of the full shade (the default 100; this device's)
  bgDim?: number // how dark the frame behind the rows is, % of the full shade (the default 100) — its blur stays (this device's)
  bg?: 'blur' | 'poster' | 'gradient' | 'dark' // behind the home screen and the sections: the focused title's frame blurred (the default), its poster blurred, a still warm gradient, or plain dark (this device's)
  imgQuality?: 'low' | 'mid' | 'high' // TMDB's pictures a size smaller than the screen asks, its own, or bigger (the default) (this device's)
  // player
  player: 'box' | 'inner' // in our Android app: the box's own player or ours (this device's)
  tsClient?: 'inner' | 'app' // in our Android app: KinoGo talks to TorrServer itself, or hands a release to the TorrServe app (its window, its player; this device's)
  external: External // in a browser: an app to play in, or the link copied (this device's)
  preload: boolean // fill TorrServer's preload buffer before playback starts
  resume: boolean // continue where stopped
  afterEpisode?: 'next' | 'now' | 'stop' // a series' episode played to its end: the next after 10 s (unset), at once, or none
  rewind: number // seconds per Left/Right
  browserAudio: 'auto' | 'remux' | 'direct' // ours in a browser: remux to AAC when needed / always / never
  audio: 'rus' | 'orig' // the track to start with
  subs: 'off' | 'rus' | 'any' | 'forced' // turn subtitles on by themselves (forced: only the signs and foreign speech)
  // releases ("Watch")
  watchFrom?: 'index' | 'live' // where «Смотреть» takes releases: the index at once (unset) or every tracker live
  maxRes: number // 2160 | 1080 | 720
  minSeeders: number
  original: boolean // original audio is fine too
  threeD: boolean // a 3D projector: 3D releases first
  sideBg?: 'dark' | 'glass' | 'blur' // a TV's side menu: solid dark (unset), see-through, or see-through and blurred (this device's)
  releaseInfo?: 'both' | 'left' // a release's numbers and quality: either side of its name (unset), or both before it
  titles?: 1 | 2 | 3 | 4 // how release titles show (titles.ts): as on the tracker … the names only; 2 when unset
  trackerHush?: Record<string, string> // the trackers' lines closed on the releases' screen: why each was shown (calls.ts)
  releaseFilter?: Record<string, string> // «Смотреть» → Фильтр: a value per group (watch.tsx), the season left out
  // live TV
  tvPreviews: boolean // tiles show a frame of what is on
  // «Узнать озвучки» on a private tracker downloads each release's .torrent — a tracker with a daily limit (Kinozal:
  // 30) would spend it: the trackers where that is on or off ("probe" overrides the default, probeDefault)
  probe?: Record<string, boolean>
  // CUB: this user's id there and the reactions they sent, by "movie_550" (ui/reactions.tsx)
  cubUid?: string
  reacted?: Record<string, string>
  // the side menu: the sections' order and the hidden ones (the user's; menu.ts)
  menuOrder?: string[]
  menuHidden?: string[]
  // TorrServer addresses where the client turned its «быстрый режим чтения» off (torr.ts fastOff): not again. (An
  // earlier build's tsFastOff noted one found off already as well — left unread.)
  tsFastDone?: string[]
  // the home screen's rows: their order and the hidden ones (the user's; menu.ts homeRows)
  homeOrder?: string[]
  homeHidden?: string[]
}

export const defaults: Settings = {
  theme: 'dark', scale: 1, animation: true, backdrops: true,
  player: 'box', external: 'none', preload: true, resume: true, rewind: 10, browserAudio: 'auto', audio: 'rus', subs: 'off',
  maxRes: 2160, minSeeders: 3, original: false, threeD: false, tvPreviews: false,
}

// downloadLimit: the trackers that count an account's .torrent downloads per day, and what the limit is
export const downloadLimit: Record<string, string> = {
  kinozal: '30 скачиваний в сутки',
  pornolab: 'скачивания .torrent ограничены в сутки',
}

// probeDefault: whether «Узнать озвучки» reads a tracker's releases unless the user said otherwise — not where
// downloads are counted per day (each check would spend one)
export const probeDefault = (tracker: string) => !(tracker in downloadLimit)
export const probeOn = (tracker: string) => {
  const p = settings.get().probe || {}
  return tracker in p ? !!p[tracker] : probeDefault(tracker)
}

// the settings that belong to this device, not to the user
const deviceKeys = ['player', 'tsClient', 'external', 'scale', 'animation', 'backdrops', 'cardPoster', 'cardTrailer', 'cardTrailerDelay', 'cardTrailerSound', 'cardTrailerHidePoster', 'cardTrailerVoice', 'beauty', 'ratingsHidden', 'bg', 'bgDim', 'cardDim', 'imgQuality', 'releaseInfo', 'sideBg'] as const
type DeviceKey = (typeof deviceKeys)[number]

export const settings = {
  get: (): Settings => ({ ...defaults, ...read<Partial<Settings>>('settings', {}), ...read<Partial<Settings>>('device', {}) }),
  set(patch: Partial<Settings>) {
    const all = { ...settings.get(), ...patch }
    const dev: Partial<Record<DeviceKey, unknown>> = {}
    const user: Record<string, unknown> = { ...all }
    for (const k of deviceKeys) {
      dev[k] = all[k]
      delete user[k]
    }
    write('device', dev)
    write('settings', user)
    window.dispatchEvent(new Event('kg-settings')) // screens kept open under Settings redraw (watch.tsx…)
  },
  // both halves back to the defaults
  reset() {
    write('device', {})
    write('settings', {})
  },
}

// This device's own TorrServer (Settings → TorrServer → "Свой TorrServer"): a device in another home adds and plays
// on the TorrServer there, not on the shared one. It belongs to the device (where it stands), not to the user. The
// client talks to it itself (torr.ts); the server never does — it is often reachable only from that home network.
export interface DeviceTS {
  url: string // its API, as this device reaches it
  user: string
  password: string
  player: string // where the players reach it (its home address); "" = url
}

const emptyTS: DeviceTS = { url: '', user: '', password: '', player: '' }

const originOf = (url: string) => {
  try { return new URL(url).origin } catch { return url }
}

// movedTS: the device's TorrServer record with a new address. Another server (origin) gets neither the old one's
// login nor its address for players, unless the change names them too
export function movedTS(old: Partial<DeviceTS>, patch: Partial<DeviceTS>): DeviceTS {
  const t = { ...emptyTS, ...old, ...patch }
  for (const k of ['url', 'player'] as const) t[k] = t[k].trim().replace(/\/+$/, '')
  if (t.url && !/^https?:\/\//.test(t.url)) t.url = 'http://' + t.url
  if (t.player && !/^https?:\/\//.test(t.player)) t.player = 'http://' + t.player
  if (!t.url) return { ...emptyTS }
  if (old.url && originOf(t.url) !== originOf(old.url)) for (const k of ['user', 'password', 'player'] as const) if (patch[k] === undefined) t[k] = ''
  return t
}

export const deviceTS = {
  get: (): DeviceTS => ({ ...emptyTS, ...read<Partial<DeviceTS>>('device_ts', {}) }),
  set(patch: Partial<DeviceTS>) {
    write('device_ts', movedTS(deviceTS.get(), patch))
  },
}

// IPTV playlists: the account's (on all the user's devices, in the tv document) and this device's own (a subscription
// may go with the home and the box), as one list (playlists.ts). The server loads them when the TV opens (keyed by the
// address); the channels' ids start with that key.
export const tvPlaylists = {
  list: () => joined(tv.get().playlists || [], read<TvPlaylist[]>('tv_playlists', [])),
  set(list: TvPlaylist[]) {
    const was = { account: tv.get().playlists || [], device: read<TvPlaylist[]>('tv_playlists', []) }
    const now = parted(list, was)
    if (JSON.stringify(now.account) !== JSON.stringify(was.account)) tv.set({ playlists: now.account })
    if (JSON.stringify(now.device) !== JSON.stringify(was.device)) write('tv_playlists', now.device)
    window.dispatchEvent(new Event('kg-tv'))
  },
}

// deviceSync: whether this device's history and resume points go to the user's account ('on') or stay here
export const deviceSync = {
  on: () => read<string>('device_sync', 'on') !== 'off',
  set(on: boolean) {
    write('device_sync', on ? 'on' : 'off')
  },
}

// --- the server's copy of the device's settings

const deviceParts = ['device', 'device_ts', 'tv_playlists', 'device_sync']
let deviceSyncing = false
let deviceTimer: ReturnType<typeof setTimeout> | undefined

// deviceDoc: the device's settings as the server keeps them
export function deviceDoc(): Record<string, unknown> {
  const out: Record<string, unknown> = {}
  for (const key of deviceParts) {
    const v = localStorage.getItem('kg_' + key)
    if (v !== null) out[key] = JSON.parse(v)
  }
  return out
}

// applyDevice: the device's settings as changed elsewhere (Settings → Профиль → Мои устройства), taken here now
export function applyDevice(settings: Record<string, unknown>) {
  for (const key of deviceParts) {
    if (key in settings) localStorage.setItem('kg_' + key, JSON.stringify(settings[key]))
    else localStorage.removeItem('kg_' + key)
  }
  window.dispatchEvent(new Event('kg-tv'))
}

// a PUT's headers: JSON, our page's own mark (api.ts, request), and in our Samsung TV app's frame that said too
const putHeaders = (): Record<string, string> => ({ 'Content-Type': 'application/json', 'X-KinoGo': '1', ...(framed ? { 'X-KinoGo-Frame': '1' } : {}) })

// deviceSaveError: why the server did not keep this device's settings («слишком много устройств»…), '' — it did;
// Settings shows it (kg-device-error)
export let deviceSaveError = ''

async function putDevice(keepalive = false) {
  const r = await fetch('/api/device', { method: 'PUT', headers: putHeaders(), body: JSON.stringify({ settings: deviceDoc() }), ...(keepalive ? { keepalive } : {}) })
  const was = deviceSaveError
  deviceSaveError = r.ok ? '' : r.status >= 400 && r.status < 500 ? ((await r.json().catch(() => null))?.error || 'HTTP ' + r.status) : was
  if (deviceSaveError !== was) window.dispatchEvent(new Event('kg-device-error'))
  return r
}

function deviceDirty() {
  if (!deviceSyncing) return
  clearTimeout(deviceTimer)
  deviceTimer = setTimeout(() => {
    deviceTimer = undefined
    putDevice().catch(() => deviceDirty())
  }, 1000)
}

// flushDevice: a change still waiting to be sent goes now — the page may be closing (keepalive), or the server's copy
// is about to be read
export async function flushDevice(keepalive = false) {
  if (!deviceSyncing || !deviceTimer) return
  clearTimeout(deviceTimer)
  deviceTimer = undefined
  await putDevice(keepalive).catch(() => deviceDirty())
}
window.addEventListener('pagehide', () => { flushDevice(true) })

// the device's settings changed elsewhere (an admin set this box up from a laptop) come in while it runs: every two
// minutes and when the app comes back on screen, unless a change of its own is still on the way
let deviceSeen = ''
async function pullDevice() {
  if (!deviceSyncing || deviceTimer) return
  const r = await fetch('/api/device', { cache: 'no-store' }).catch(() => null)
  const d = r && r.ok ? await r.json().catch(() => null) : null
  if (!d || !d.settings || typeof d.settings !== 'object' || deviceTimer) return
  const s = JSON.stringify(d.settings)
  if (s === deviceSeen || s === JSON.stringify(deviceDoc())) { deviceSeen = s; return }
  deviceSeen = s
  applyDevice(d.settings)
  window.dispatchEvent(new Event('kg-device'))
}
setInterval(pullDevice, 120_000)
document.addEventListener('visibilitychange', () => { if (document.hidden) flushDevice(true); else pullDevice() })

// syncDevice: the server's copy of the device's settings comes in (it may have been changed from another device);
// a device the server has none for yet sends what it has
async function syncDevice() {
  const r = await fetch('/api/device', { cache: 'no-store' }).catch(() => null)
  const d = r && r.ok ? await r.json().catch(() => null) : null
  if (d && d.settings && typeof d.settings === 'object') {
    for (const key of deviceParts) {
      if (key in d.settings) localStorage.setItem('kg_' + key, JSON.stringify(d.settings[key]))
      else localStorage.removeItem('kg_' + key)
    }
  } else if (d && d.look && typeof d.look === 'object' && localStorage.getItem('kg_device') === null) {
    // new to the server and nothing chosen here: as the user set up their last device like this one (a TV that came
    // back as a new one keeps its trailers' sound, its size…)
    localStorage.setItem('kg_device', JSON.stringify(d.look))
    await putDevice().catch(() => {})
  } else if (d && deviceParts.some((key) => localStorage.getItem('kg_' + key) !== null)) {
    await putDevice().catch(() => {})
  }
  deviceSyncing = true
}

// --- the server's copy of the user's state

type Kind = 'settings' | 'bookmarks' | 'history' | 'timecodes' | 'tv'

// which local keys make up each of the user's documents on the server
const parts: Record<Kind, string[]> = {
  settings: ['settings'],
  bookmarks: ['bookmarks'],
  history: ['history', 'searches', 'started', 'episodes', 'seen'], // what they watched, started and looked for: syncing off keeps them on the device
  timecodes: ['timecodes', 'trackpicks'],
  tv: ['tv'],
}
const kindOf: Record<string, Kind> = {}
for (const [k, keys] of Object.entries(parts) as [Kind, string[]][]) for (const key of keys) kindOf[key] = k

// local: a document this device keeps to itself (syncing off: what is watched here stays here)
const local = (kind: string) => (kind === 'history' || kind === 'timecodes') && !deviceSync.on()

// started and trackpicks were not per user before (perUser): with syncing off one who came back here has an older copy
// under their own key and the newer one under the plain key — made one, once
if (me && !localStorage.getItem('kg_peruser')) {
  for (const key of ['started', 'trackpicks']) {
    const sk = 'kg_' + key + '@' + me
    try {
      const own = localStorage.getItem(sk), plain = localStorage.getItem('kg_' + key)
      if (own && plain) localStorage.setItem(sk, JSON.stringify(mergeDoc([key], {}, { [key]: JSON.parse(plain) }, { [key]: JSON.parse(own) })[key]))
    } catch { /* a broken one, or no room */ }
  }
  try { localStorage.setItem('kg_peruser', '1') } catch { /* no room */ }
}

const docs = docSync({
  storage: localStorage,
  // a request nobody answers must not hold the next ones for ever
  fetch: (url, init) => {
    const ctl = new AbortController()
    const t = setTimeout(() => ctl.abort(), 30_000)
    return fetch(url, { ...init, signal: init.keepalive ? undefined : ctl.signal }).finally(() => clearTimeout(t))
  },
  headers: putHeaders,
  off: local,
  merge: (kind, base, mine, theirs) => mergeDoc(parts[kind as Kind], base, mine, theirs, defaults as unknown as Record<string, unknown>),
  // the screens draw what came from another device
  changed: (kind) => {
    if (!ready) return // not drawn yet (sync)
    if (kind === 'settings') {
      window.dispatchEvent(new Event('kg-look'))
      window.dispatchEvent(new Event('kg-settings'))
      window.dispatchEvent(new Event('kg-menu'))
    } else window.dispatchEvent(new Event(kind === 'tv' ? 'kg-tv' : 'kg-seen'))
  },
  stranger: () => window.dispatchEvent(new Event('kg-auth')),
}, parts)
let ready = false

const dirty = (kind: Kind) => docs.dirty(kind)

// settle: before another user comes on this device — what is not on the server yet goes there now (3 s at most)
export const settle = () => docs.settle()

// stillHere: the server says the session is this user's (main.tsx): syncing goes on where a refusal had stopped it
export const stillHere = (name: string) => { if (ready) docs.resume(name) }

window.addEventListener('pagehide', () => docs.unload())
window.addEventListener('online', () => docs.refresh(true))
document.addEventListener('visibilitychange', () => { if (document.hidden) docs.settle(); else docs.refresh(true) })
setInterval(() => { if (!document.hidden) docs.refresh() }, 120_000)

// sync makes this device's copy the user's: another user's copy goes away, the server's comes in; what this device
// had from before users (the first one to log in) goes up to the server.
export async function sync(user: { name: string; guest?: boolean }) {
  // a guest's device settings stay on the device: the server keeps none for a guest (and hands a user's left on the
  // box to nobody else)
  if (user.guest) deviceSyncing = false
  else await syncDevice()
  ready = false
  docs.stop()
  const prev = localStorage.getItem('kg_user')
  if (prev !== null && prev !== user.name) {
    docs.leave(prev)
    for (const [kind, keys] of Object.entries(parts) as [Kind, string[]][]) {
      for (const key of keys) {
        // syncing off: what the device kept under the plain key (older builds) was the previous user's — theirs now
        const own = 'kg_' + key + '@' + prev
        const v = localStorage.getItem('kg_' + key)
        if (local(kind) && prev && v !== null && localStorage.getItem(own) === null) localStorage.setItem(own, v)
        localStorage.removeItem('kg_' + key)
      }
    }
  }
  me = user.name
  localStorage.setItem('kg_user', me) // with the copies: the previous user's are gone
  if (!user.guest) docs.prepare(me)
  // resume points from before they were a document: kg_pos_<hash>_<file>
  for (let i = localStorage.length - 1; i >= 0; i--) {
    const key = localStorage.key(i) || ''
    const m = /^kg_pos_([0-9a-f]+)_(\d+)$/i.exec(key)
    if (!m) continue
    try {
      const v = JSON.parse(localStorage.getItem(key) || 'null')
      if (v && v.t && (prev === null || prev === user.name)) {
        const all = read<Record<string, Timecode>>('timecodes', {})
        all[m[1] + '_' + m[2]] = { t: v.t, d: v.d, at: Date.now() }
        localStorage.setItem('kg_timecodes', JSON.stringify(all))
      }
    } catch { /* a broken one */ }
    localStorage.removeItem(key)
  }
  if (!user.guest) await docs.start()
  ready = true
  window.dispatchEvent(new Event('kg-menu')) // the user's menu came with their settings
  window.dispatchEvent(new Event('kg-tv')) // and their playlists
}

// the server no longer reads the device's TorrServer from a cookie: drop the one older builds set
document.cookie = 'kino_ts=; path=/; max-age=0; samesite=lax' + (location.protocol === 'https:' ? '; secure' : '')

// trailerDelay: after how many seconds of a card left alone its trailer starts behind it (5 unless set), 0 — never
// (the old switch's «off» kept)
export const trailerDelay = (s: Settings): number => (s.cardTrailerDelay !== undefined ? s.cardTrailerDelay : s.cardTrailer === false ? 0 : 5)
