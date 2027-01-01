// KinoGo server API: one small answer per screen (the server trims TMDB and caches everything).
import { framed } from './shell'
import type { Settings } from './store'
import type { Brand } from './brand'
import { liveParts, type LivePart } from './live'

// a route's or an outgoing call's times (ms): /api/timings
export type Timing = { name: string; n: number; avg: number; p50: number; p95: number; max: number; slow: number }

export type Kind = 'movie' | 'tv'

export interface Item {
  id: ItemId
  type: Kind
  title: string
  original?: string
  year?: string
  poster?: string
  backdrop?: string
  rating?: number
  role?: string // a person's filmography: whom they played, what they did there
  adult?: string[] // «Клубничка»: what the adult trackers are searched by (an item with no id: no history, no card)
  adultWho?: string[] // who is in it, the studio too: a release of the title names one of them
}

// ItemId: a title's id — TMDB's a number; another catalog's a string with its prefix ("kp-123": Kinopoisk, a title
// TMDB does not know)
export type ItemId = number | string

// catalogs: where a prefixed id's card and seasons come from (the prefix → the server's path)
const catalogs: Record<string, string> = { kp: '/m/ratings/kp' }
// catalogOf: the catalog's path and its own id of a prefixed id (null: TMDB's)
export function catalogOf(id: ItemId): { base: string; id: string } | null {
  if (typeof id === 'number') return null
  const m = /^([a-z]+)-(.+)$/.exec(id)
  return m && catalogs[m[1]] ? { base: catalogs[m[1]], id: m[2] } : null
}

export interface Row {
  id: string
  title: string
  icon?: 'fire' | 'top' | 'star' // a round icon before the title
  photo?: string // a person's row: their photo
  wide?: boolean // wide cards
  items: Item[]
  more?: boolean // it has more than these: «Ещё» opens it whole (api.row)
}

export interface Season {
  n: number
  name: string
  episodes: number
  year?: string
  poster?: string
}

export interface Card extends Item {
  overview?: string
  tagline?: string
  genres?: string[]
  countries?: string[]
  runtime?: number
  votes?: number
  imdb?: string
  status?: string
  seasons?: Season[]
  trailers?: { key: string; name: string; lang?: string }[] // lang: the trailer's (ru, en)
  cast?: string[]
  // kp: Kinopoisk's person ("kp-…") on a Kinopoisk-only card, whose people have no TMDB id
  actors?: { id: number; kp?: string; name: string; photo?: string; role?: string }[] // with photos and roles
  makers?: { id: number; kp?: string; name: string; photo?: string; role?: string }[] // directors, a series' creators
  directors?: string[]
  logo?: string
  related?: Item[]
  shots?: string[] // KinoDB: the release's screenshots (an episode without a frame of its own takes one)
  kp?: KPInfo // Kinopoisk's part (KinoDB's): the age, the frames, the money, the awards, the relations, the people
  more?: boolean // KinoDB's card, TMDB's not in the server's cache yet: api.cardMore brings what it lacks
}

// KPInfo: Kinopoisk's part of a card (the server's tmdb.KPInfo); the pictures are the server's addresses
export interface KPInfo {
  age?: number // 18 for «18+»
  mpaa?: string
  imax?: boolean
  three_d?: boolean
  year_end?: number // a series' last year
  critics?: number // the Russian critics, of 10
  critics_votes?: number
  good?: number // the good reviews' share, %
  good_votes?: number
  reviews?: number
  stills?: { small: string; big: string }[]
  budget?: Money
  gross_world?: Money
  gross_us?: Money
  gross_ru?: Money
  premieres?: { world?: string; ru?: string; digital?: string; dvd?: string; bluray?: string }
  distributors?: { name: string; role?: string }[]
  awards?: { name: string; nomination?: string; year?: number; win?: boolean; image?: string; people?: string[] }[]
  relations?: (Item & { rel: string })[] // rel: SEQUEL, PREQUEL, REMAKE, SPIN_OFF, SIMILAR…
  staff?: { id: string; name: string; photo?: string; job: string; role?: string }[] // id "kp-…"; job: DIRECTOR, ACTOR, VOICE_MALE…
}

export interface Money {
  amount: number
  currency?: string
}

// KPPerson: a person as Kinopoisk knows them (the master's: /m/ratings/kp/person/{id})
export interface KPPerson {
  kp: number
  ru?: string
  en?: string
  photo?: string
  sex?: string // MALE | FEMALE
  birthday?: string
  death?: string
  birth_place?: string
  death_place?: string
  growth?: number // cm
  profession?: string
  awards?: number
  facts?: string[]
  spouses?: { kp?: number; name?: string; relation?: string; children?: number; divorced?: boolean; reason?: string }[]
  films?: { kp: number; uid?: string; ru?: string; en?: string; year?: number; rating?: number; job?: string; role?: string
    general?: boolean; poster?: string; type?: Kind; tmdb?: number }[]
}

// fillCard: what KinoDB's card lacks, from TMDB's (as the server's Card.fill)
export function fillCard(c: Card, t: Card): Card {
  const out: Card = { ...c, related: t.related, more: false }
  if (t.trailers && t.trailers.length) out.trailers = t.trailers
  if (!out.logo) out.logo = t.logo
  if (!out.runtime) out.runtime = t.runtime
  if (!out.backdrop) out.backdrop = t.backdrop
  if (!out.poster) out.poster = t.poster
  if (!out.overview) out.overview = t.overview
  if (!(out.actors && out.actors.length) && !(out.makers && out.makers.length)) {
    Object.assign(out, { cast: t.cast, actors: t.actors, makers: t.makers, directors: t.directors })
  }
  return out
}

// Markers: a film's or an episode's parts in seconds (credits' end 0: to the end)
// Fact: one of Kinopoisk's facts of a title, plain text
export interface Fact {
  text: string
  blooper?: boolean // «Ошибки в фильме»
  spoiler?: boolean
}

export interface Markers {
  intro?: [number, number]
  recap?: [number, number]
  credits?: [number, number]
}

export interface Episode {
  n: number
  name: string
  overview?: string
  still?: string
  date?: string
  runtime?: number
  rating?: number
}

export interface Features {
  res: number
  hdr?: string
  audio?: string
  source?: string
  voice?: string
  '3d'?: string
  seasons: [number, number]
  episodes: [number, number]
  ep_total?: number
  name?: string // the names alone ("Гангстерленд / MobLand"): what the list shows
  editions?: string[] // IMAX, Режиссёрская, Open Matte…
  tracks?: TitleTrack[] // every voice-over the title lists
  voices?: string[] // who voiced it: studios and authors the title names
}

// TitleTrack: an audio kind the release's title lists (rank's parse): dub | mvo | dvo | avo | vo | orig | sub
export interface TitleTrack {
  kind: string
  lang?: string
  n: number
}

// Probe: a release's real tracks, read from a TorrServer by some client and kept on the server for everybody
export interface Probe {
  hash: string
  file?: string
  duration?: number
  video?: string
  audio: Track[]
  subs: Track[]
  at: number
  // from the release's file list: video files, seasons and episodes in their names
  videos?: number
  seasons?: [number, number]
  episodes?: [number, number]
  ep_count?: number
}

export interface Release {
  match?: { ok: boolean; reason?: string }
  freeleech?: 'gold' | 'silver' // the tracker does not count the download (gold) or counts half (silver)
  source: string
  title: string
  link: string
  magnet?: string
  hash?: string // the info hash when the tracker lists it
  ref: string // "<source>|<path>": the same release for everybody
  details?: string
  size: number
  seeders: number
  leechers: number
  date?: string
  score: number
  badges: string[]
  features: Features
}

// AdultItem: a scene, a film or a JAV title of ThePornDB («Клубничка»); its pictures are the server's addresses
export interface AdultItem {
  id: string
  kind: 'scenes' | 'movies' | 'jav'
  title: string
  poster?: string
  backdrop?: string
  date?: string
  site?: string
  performers?: string[]
  duration?: number
  release?: string // its newest release on the adult tracker
}

// AdultFilter: only what has a release — of a section of the adult tracker (its forum's id), of a ThePornDB's tag
export interface AdultFilter {
  cat?: string
  tag?: string
}
export interface AdultChoice {
  id: string
  title: string
  items: number
}

export interface AdultCard extends AdultItem {
  overview?: string
  tags?: string[]
  directors?: string[]
  site_id?: number
  trailer?: string // a video file's address (mp4)
  cast?: { id: string; name: string; photo?: string }[]
  search: string[]
  code?: string
}

export interface WatchResult {
  items: Release[]
  found: number
  took_ms: number
  sources: { id: string; results: number; error?: string }[]
}

export interface TorrentFile {
  id: number
  name: string
  path: string
  size: number
  video: boolean
  season?: number
  episode?: number
}

export interface PlayResult {
  hash: string
  files: TorrentFile[]
  file: number
  stream: string
  alt?: string // the same at the home address (torr.ts Target.alt)
  peers: number
  seeders: number
}

export interface Track {
  n: number
  lang?: string
  title?: string
  voice?: string // the studio or author the title stands for ("Jaskier", "Дубляж")
  codec?: string
  channels?: number
  kbps?: number // the bit rate, when the file says it
  profile?: string
  default?: boolean
  file?: boolean
  forced?: boolean // forced subtitles: only the signs and foreign speech
}

export interface Tracks {
  duration: number
  video?: string
  audio: Track[]
  subs: Track[]
  browser: boolean
  remux: boolean
}

export interface TorrentStat {
  status: string
  peers: number
  total_peers: number
  seeders: number
  speed: number
  upload: number
  preloaded: number
  preload_size: number
  loaded: number
  size: number
}

export interface Person {
  id: number
  name: string
  photo?: string
  known?: string
}

export interface PersonPage {
  id: number
  name: string
  original?: string // the name in Latin letters, under the Russian one
  photo?: string
  bio?: string
  born?: string
  died?: string
  place?: string
  gender?: number // 1 a woman, 2 a man
  rows: Row[]
  roles?: { id: string; title: string; items: Item[] }[] // the filmography by role: Актёр, Режиссёр, Сценарист…
}

export interface Genre {
  id: string
  title: string
  backdrop?: string
}

// TrackerAccount: a tracker's account as the server shows it (the password never comes back)
// RadioStation: a station of the server's radio (modules/radio): logo and stream as this page asks for them
export interface RadioStation {
  id: string
  title: string
  tooltip?: string
  genres?: string[]
  logo?: string
  stream: string
}

export interface TrackerAccount {
  id: string
  name: string
  private: boolean
  login: boolean // KinoGo logs in itself; else a session cookie from a browser
  enabled: boolean
  adult?: boolean
  username?: string
  password_set: boolean
  cookie_set: boolean
  user_agent?: string // the browser's the cookie goes with
  captcha?: boolean // the site may ask the server for a code from a picture: an admin types it in the server's browser
  captcha_now?: boolean // it does now
  browser?: boolean // the server has a browser to log in with by hand (BrowserLogin)
  freeleech?: boolean // the site marks freeleech releases
  fl_only?: boolean // this user takes only those
  healthy: boolean
  error?: string
  own?: boolean // a private tracker an admin has not opened to this user: their account alone, live searches, no shared cache
  login_lost?: boolean // there is a login, and the site takes it no more
  lent?: boolean // worked with the server's account an admin lent (none of the user's own)
  site: string // the address it is asked at now
  mirrors?: string[] // the addresses it is known to answer at
}

// TsTorrent: a torrent TorrServer holds
export interface TsTorrent {
  hash: string
  title: string
  poster?: string
  size: number
  status: string
  active: boolean
  peers: number
  seeders: number
  speed: number
}

// FoundTS: a TorrServer found in a network (by the browser, or the box's through AndroidJS)
export interface FoundTS {
  url: string
  version: string
  login: boolean
}

// TsSettings: the shared TorrServer as the server keeps it (where it is, its login); TorrServer's own settings the
// client reads from TorrServer itself (torr.ts)
export interface TsSettings {
  url: string
  default_url: string
  public_url?: string
  default_public_url?: string
  backup_url?: string // the backup TorrServer, taken when the first does not answer
  backup_public_url?: string
  away?: boolean // the server sees this device from the internet: an empty address for "outside" is not offered
  backup_user?: string
  backup_has_password?: boolean
  user?: string
  has_password?: boolean
  save_db: boolean
  rented?: string // the rented server in use instead of the address above (its name)
  rented_until?: number // they rent until then, whether it is in use now or not
  rented_trial?: boolean // a free try, not a rental
  error?: string
}

// RentMe: the TorrServer this user rents (modules/rent); active false — none (until: when it ended)
export interface RentMe {
  active: boolean
  trial?: boolean // the free try
  until?: number
  streams?: number
  ips?: number
  use?: boolean
  servers?: { id: number; name: string; up: boolean; url?: string }[] // url: to measure the way to it (not for a child)
  server?: number // the one they are on
  auto?: boolean // chosen by the server
  url?: string // for other programs
  login?: string
  password?: string
  card_soon?: boolean // the prices in roubles are shown (RentPlan.roubles), SBP and crypto are to come
  card?: boolean // they work already
  stars_off?: boolean // no Stars: switched off, or the server's bot does not work now
  sale?: { plans: RentPlan[]; try_days?: number; rub: number; full: string } // while it is sold; full: why not now
}
export interface RentPlan { days: number; stars: number; roubles?: number }
export interface RentServer {
  id: number; name: string; url: string; on: boolean; up: boolean; seen: number
  report?: { version: string; up: boolean; videos: number; users: number; mbps: number }
  cert?: { until?: number; error?: string; soon?: boolean } // its https certificate, checked every 6 hours
}
export interface RentSale { on: boolean; plans: RentPlan[]; try_days: number; seats: number; rub: number; ahead: number; card_soon?: boolean; no_stars?: boolean; word?: string }
// what anybody may see of the rental (the login page)
export interface RentOffer { on: boolean; price?: string; plans?: { days: number; period: string; price: string; streams: number; ips: number }[]; try?: string; bot?: string; word?: string }
export interface RentPayment { charge: string; user: string; days: number; stars: number; roubles?: number; name: string; at: number; refunded?: number }
export interface RentTerm { user: string; until: number; streams: number; ips: number; use: boolean; server: number; trial?: boolean }
// RollyPay (SBP, crypto): the keys are never shown again, only whether there are any
export interface RentRolly { on: boolean; key: boolean; secret: boolean; tested: number }
export interface RentAdmin {
  servers: RentServer[]; terms: RentTerm[]; sale: RentSale; payments: RentPayment[]
  month: number // Stars of the last 30 days
  month_roubles: number
  rolly: RentRolly
  bot: boolean // the server's bot works: without it there are no Stars
}

export class ApiError extends Error {
  status: number
  body: any
  constructor(message: string, status: number, body: any) {
    super(message)
    this.status = status
    this.body = body
  }
}

// memo: answers kept for screens that come back (a card, a row, the home page) — a while (memoLife), at most memoMax
// of them (the oldest used go first), and dropped all when the user changes (clearMemo: what a children's profile
// is shown is not an adult's)
// v: the answer once it is in (peek: a card drawn whole at once)
const memo = new Map<string, { p: Promise<unknown>; at: number; v?: unknown }>()
const memoLife = 30 * 60_000
const memoMax = 400

let memoOf = 0 // whose answers: another number after each clearMemo
export function clearMemo() { memo.clear(); memoOf++ }

async function request<T>(url: string, init?: RequestInit): Promise<T> {
  // a state change says it is our page's own (the server takes an old browser's Origin null by it)
  if (init && init.method) init = { ...init, headers: { ...(init.headers as Record<string, string>), 'X-KinoGo': '1' } }
  // in our Samsung TV app's frame: said, so the server sets its cookies for a frame (SameSite=None)
  if (framed) init = { ...init, headers: { ...(init?.headers as Record<string, string>), 'X-KinoGo-Frame': '1' } }
  const r = await fetch(url, init)
  const body = await r.json().catch(() => ({}))
  // the session is gone (or never was): the app shows the login
  if (r.status === 401 && !url.startsWith('/api/auth')) window.dispatchEvent(new Event('kg-auth'))
  if (!r.ok) throw new ApiError((body && body.error) || r.statusText, r.status, body)
  return body as T
}

const post = <T,>(url: string, body: unknown) =>
  request<T>(url, { method: 'POST', body: JSON.stringify(body), headers: { 'Content-Type': 'application/json' } })

// get caches successful answers for the session (screens come back instantly)
function get<T>(url: string, cache = true): Promise<T> {
  const hit = cache ? memo.get(url) : undefined
  if (hit && Date.now() - hit.at < memoLife) {
    memo.delete(url) // to the end: the latest used
    memo.set(url, hit)
    return hit.p as Promise<T>
  }
  const p = request<T>(url)
  if (cache) {
    const e: { p: Promise<unknown>; at: number; v?: unknown } = { p, at: Date.now() }
    p.then((v) => { e.v = v }, () => {})
    memo.delete(url)
    memo.set(url, e)
    while (memo.size > memoMax) memo.delete(memo.keys().next().value as string)
    p.catch(() => { if (memo.get(url) === e) memo.delete(url) })
  }
  return p
}

// peek: an answer that is in already (undefined: not here)
function peek<T>(url: string): T | undefined {
  const hit = memo.get(url)
  return hit && Date.now() - hit.at < memoLife ? hit.v as T | undefined : undefined
}

// getAhead: an answer asked before the viewer does (ahead.ts), kept for get() once it is in — a busy server refuses
// such a request, and a refusal must not reach the screen that asks in earnest meanwhile
async function getAhead<T>(url: string): Promise<T> {
  const hit = memo.get(url)
  if (hit && Date.now() - hit.at < memoLife) return hit.p as Promise<T>
  const user = memoOf
  const r = await request<T>(url, { headers: { 'X-KinoGo-Ahead': '1' } })
  if (user === memoOf && !memo.has(url)) memo.set(url, { p: Promise.resolve(r), at: Date.now(), v: r })
  return r
}

function watchURL(item: Item, season?: number, episode?: number, prefs?: Settings, all = false, from?: 'live' | 'index'): string {
  const p = item.adult
    ? [`title=${q(item.adult[0] || item.title)}`, `original_title=${q(item.adult[1] || '')}`, 'adult=1', 'serial=0',
      `who=${q((item.adultWho || []).slice(0, 30).join('|'))}`]
    : [`title=${q(item.title)}`, `original_title=${q(item.original || '')}`, `year=${item.year || ''}`,
      `serial=${item.type === 'tv' ? 1 : 0}`]
  if (season) p.push(`season=${season}`)
  if (episode) p.push(`episode=${episode}`)
  // the card's ids: KinoDB's names of it count as the card's (a release named in English, say)
  if (typeof item.id === 'number') p.push(`tmdb=${item.id}`)
  else if (item.id.startsWith('kp-')) p.push(`kp=${item.id.slice(3)}`)
  const imdb = (item as Card).imdb
  if (imdb) p.push(`imdb=${q(imdb)}`)
  if (from || (prefs && prefs.watchFrom === 'live')) p.push('from=' + (from || 'live'))
  if (prefs) {
    p.push(`max_res=${prefs.maxRes}`, `min_seeders=${prefs.minSeeders}`)
    if (prefs.original) p.push('original=1')
    if (prefs.threeD) p.push('3d=1')
  }
  if (all) p.push('all=1')
  return '/m/watch/search?' + p.join('&')
}

function cardURL(type: Kind, id: ItemId) {
  const c = catalogOf(id)
  // ?v: another catalog's card changes its shape now and then (v2: people with photos) — a browser keeps the old an hour
  return c ? `${c.base}/card/${c.id}?v=2` : `/m/tmdb/card/${type}/${id}`
}

const q = encodeURIComponent

// Telegram: a one-time link to the bot, how it goes, a person on Telegram, the admin's view
export interface TgCode { token: string; url: string; check?: string /* 4 digits the bot's question repeats */; expires: number }
// wait — not opened in Telegram yet; pending — a request waits for an admin; ok — done; rejected; taken — that Telegram
// is another user's; gone — the link is stale
export type TgState = 'wait' | 'pending' | 'confirm' | 'ok' | 'rejected' | 'denied' | 'taken' | 'gone'
export interface TgPerson { id: number; username: string; name: string }
export interface TgAdmin {
  enabled: boolean
  token: boolean // a token is saved (the token itself never comes back)
  auto: boolean // new people are let in without an admin
  bot: string // the bot's @username, once Telegram answered
  error: string
  requests: (TgPerson & { at: number })[]
  rejected: (TgPerson & { at: number; by?: string })[]
  linked: (TgPerson & { user: string })[]
  pre: { user: string; username: string; by: string; at: number; expires: number; expired: boolean }[] // usernames an admin gave, waiting for their first Start (a week)
}

// AuthState: what the server says about this device's access
export interface AuthState {
  setup: boolean // no user yet
  ip?: string // this device's address as the server sees it (a home one tells the network to look for TorrServer in)
  setup_allowed: boolean // and this device may set it (home network)
  authed: boolean // the API is open to this device
  session: boolean // logged in with the password (not only let in as the home network)
  lan: boolean // at home: a home address, by a name of the server's own
  lan_trusted: boolean
  lan_foreign_host?: boolean // a home address, but by a name not counted as the server's (no home pass by it)
  host?: string // the name this device reaches the server by
  hosts?: string[] // the server's names an admin listed (an admin's session only)
  guest: boolean // the guest login is on
  signup?: boolean // anybody may make an account: a name and a password
  accounts: string[] // the users logged in on this device: switching needs no password
  user?: { name: string; admin: boolean; key: string /* "" when let in by the home pass (no session of their own) */; guest: boolean; no_pass?: boolean /* came by Telegram, never had a password: sets the first without the old one */; avatar?: string; kids?: boolean; age?: number; kids_device?: boolean /* kids because the device is a children's one */ } // who this device is now
  pin?: boolean // the parents' PIN is set (leaving a children's profile takes it)
  avatars?: Record<string, string> // the pictures of the users above ("style:seed")
}

// TrackerAccess: a tracker as an admin sees it for a user — open to them, switched on by them
export interface TrackerAccess {
  id: string
  name: string
  private: boolean
  adult?: boolean
  allowed: boolean
  enabled: boolean
  locked?: boolean // can never be opened to this user (a children's profile: private and 18+ ones)
}

// UserEntry: a user in the admins' list
export interface UserEntry {
  name: string
  admin: boolean
  created: number
  seen?: number // last seen on any of their devices, or logged in (none: never, or logged out everywhere)
  no_pass?: boolean // made by the bot, no password set yet
  me: boolean
  owner?: boolean // the oldest admin: the server's own tracker accounts, the config's TorrServer and the home pass act as them
  avatar?: string
  kids?: boolean // a children's profile
  age?: number // its age limit: 0, 6, 12, 16
}

// TrackersIndex: the index here (what searches and the master database brought) and this user's switch
export interface TrackersIndex {
  releases: number
  mine: boolean
}

// Analytics: the counters on the client's page (admins): Google Analytics' measurement ID, Yandex Metrika's counter,
// the owner's own code for <head>
export interface Analytics {
  google: string
  yandex: string
  webvisor: boolean
  head_html: string
}

// MasterSettings: the master this server reads (admins) — kinoapi's address and this server's API key there (set or not)
export interface MasterSettings {
  url: string
  key: boolean
  on: boolean
  status: { at?: number; error?: string }
}

// DeviceInfo: one of the user's devices (settings: its own document — see store.ts; somebody else's come without)
export interface DeviceInfo {
  id: string
  name: string
  auto: string
  kind?: 'phone' | 'tablet' | 'tv' | 'computer'
  ip: string
  seen: number
  users: string[]
  current: boolean
  kids?: boolean // a children's device: whoever uses it sees children's things only
  age?: number // its age limit (0 — 0+)
  settings?: Record<string, any> | null
}

// TvSource: a playlist as the server has it loaded
export interface TvSource {
  key: string
  channels: number
  groups: number
  error?: string
  loaded?: number
  loading?: boolean
}

export interface TvChannel {
  id: string
  name: string
  logo?: string
  group: string
  archive?: number
}

export interface TvProg {
  start: number // unix seconds
  stop: number
  title: string
  desc?: string
}

export const api = {
  auth: () => request<AuthState>('/api/auth'),
  devices: (all = false) => get<DeviceInfo[]>('/api/devices' + (all ? '?all=1' : ''), false),
  setDevice: (id: string, body: { name?: string; settings?: Record<string, any>; copy_from?: string; kids?: boolean; age?: number; pin?: string }) =>
    post<DeviceInfo>('/api/devices/' + id, body),
  // editDevice: a device's settings changed by fn over what the server has now (the list on screen may be older than
  // a change made on the device itself); all: among everybody's devices. Returns what was saved
  async editDevice(id: string, all: boolean, fn: (s: Record<string, any>) => void): Promise<Record<string, any>> {
    const d = (await api.devices(all)).find((x) => x.id === id)
    if (!d) throw new Error('Этого устройства больше нет в списке')
    const s = { ...(d.settings || {}) }
    fn(s)
    await api.setDevice(id, { settings: s })
    return s
  },
  thisDevice: () => get<{ id: string; kids?: boolean; age?: number }>('/api/device', false),
  unlinkDevice: (id: string, user?: string, pin?: string) => post<{}>(`/api/devices/${id}/unlink`, { user, pin }),
  pairStart: (pin?: string) => post<{ code: string; token: string; expires: number }>('/api/auth/pair', pin ? { pin } : {}),
  pairPoll: (token: string) => get<{ state: 'wait' | 'ok' | 'gone' }>('/api/auth/pair/' + token, false),
  // Telegram (modules/telegram): the login through the server's own bot, a user's link, the admin's part
  tgState: () => get<{ on: boolean; bot: string; auto?: boolean; down?: boolean /* set up, but Telegram takes its token no more */ }>('/api/auth/telegram', false),
  tgLoginStart: (pin?: string) => post<TgCode>('/api/auth/telegram', pin ? { pin } : {}),
  tgLoginPoll: (token: string) => get<{ state: TgState }>('/api/auth/telegram/' + token, false),
  tgMe: () => get<{ on: boolean; bot: string; down?: boolean; linked: TgPerson | null; no_pass?: boolean }>('/m/telegram/me', false),
  tgLinkStart: () => post<TgCode>('/m/telegram/link', {}),
  tgLinkPoll: (token: string) => get<{ state: TgState }>('/m/telegram/link/' + token, false),
  tgUnlink: () => post<{}>('/m/telegram/unlink', {}),
  tgAdmin: () => get<TgAdmin>('/m/telegram/admin', false),
  tgSetAdmin: (body: { enabled?: boolean; token?: string; auto?: boolean }) => post<TgAdmin>('/m/telegram/admin', body),
  // an existing account's Telegram, by an admin: a numeric id (linked now), @username (on its first Start), '' (none)
  tgSetUser: (user: string, telegram: string) => post<TgAdmin>('/m/telegram/users/' + encodeURIComponent(user), { telegram }),
  tgDecide: (id: number, action: 'approve' | 'reject' | 'clear') => post<TgAdmin>('/m/telegram/requests/' + id, { action }),
  pairConfirm: (code: string, from: string, as = '') => post<{}>('/api/pair', { code, from, as }),
  pairInfo: (code: string) => get<{ auto: string; kind: string; ip: string; age: number }>('/api/pair/' + code, false),
  tvOpen: (url: string, epg: string) => post<TvSource>('/m/iptv/open', { url, epg }),
  tvRefresh: (key: string) => post<TvSource>('/m/iptv/refresh', { key }),
  tvLegacy: () => get<{ id: string; name?: string; url: string; epg?: string; on: boolean }[]>('/m/iptv/legacy', false),
  tvChannels: (keys: string[]) => get<{ groups: string[]; channels: TvChannel[] }>('/m/iptv/channels?keys=' + keys.join(','), false),
  tvNow: (keys: string[]) => get<Record<string, { now?: TvProg; next?: TvProg }>>('/m/iptv/now?keys=' + keys.join(','), false),
  tvGuide: (id: string) => get<TvProg[]>('/m/iptv/guide/' + encodeURIComponent(id), false),
  tvPlay: (id: string) => get<{ url: string; direct: string }>('/m/iptv/play/' + encodeURIComponent(id), false),
  // shared playlists (an admin's, marked «общий»): an admin gets them with their addresses, a user they are shared
  // with their keys only (opened on the server), anybody else none
  tvShared: () => get<{ key: string; name: string; url?: string; epg?: string }[]>('/m/iptv/shared', false),
  setTvShared: (url: string, epg: string, name: string, on: boolean) => post<{ key: string; on: boolean }>('/m/iptv/shared', { url, epg, name, on }),
  tvShare: (user: string) => get<{ on: boolean }>(`/m/iptv/share?user=${encodeURIComponent(user)}`, false),
  setTvShare: (user: string, on: boolean) => post<{ on: boolean }>('/m/iptv/share', { user, on }),
  health: () => get<{ version: string }>('/api/health', false),
  authSetup: (name: string, password: string, guest: boolean) => post<{}>('/api/auth/setup', { name, password, guest }),
  authLogin: (name: string, password: string) => post<{}>('/api/auth/login', { name, password }),
  authSignup: (name: string, password: string) => post<{}>('/api/auth/signup', { name, password }),
  authGuest: (pin?: string) => post<{}>('/api/auth/guest', pin ? { pin } : {}),
  authSwitch: (name: string, pin?: string) => post<{}>('/api/auth/switch', { name, pin }),
  users: () => get<{ guest: boolean; signup?: boolean; pin: boolean; owner?: string; users: UserEntry[] }>('/api/users', false),
  // a user's history document as their devices keep it (store.ts: history, searches…; null — none yet), read only
  userHistory: (name: string) => get<{ history?: unknown[] } | null>('/api/users/' + encodeURIComponent(name) + '/history', false),
  addUser: (name: string, password: string, admin: boolean, kids = false) => post<{ name: string }>('/api/users', { name, password, admin, kids }),
  setPin: (pin: string) => post<{}>('/api/users/pin', { pin }),
  tunables: () => get<Tunable[]>('/api/tunables', false),
  setTunable: (key: string, value: string) => post<{ key: string; value: string }>('/api/tunables', { key, value }),
  restart: () => post<{ ok: boolean }>('/api/restart', {}),
  trackersIndex: () => get<TrackersIndex>('/m/trackers/index', false),
  masterSettings: () => get<MasterSettings>('/m/kinoapi/settings', false),
  analytics: () => get<Analytics>('/m/web/analytics', false),
  // the server's name and logo (admins); logo: a data: URL to set, '' — the built-in one
  setBrand: (body: Partial<{ name: string; logo: string }>) => post<Brand>('/m/web/brand', body),
  setAnalytics: (body: Partial<Analytics>) => post<Analytics>('/m/web/analytics', body),
  setMaster: (body: Partial<{ url: string; key: string }>) => post<MasterSettings>('/m/kinoapi/settings', body),
  setMyTrackersIndex: (on: boolean) => post<TrackersIndex>('/m/trackers/index/mine', { on }),
  // runSync: take from every source now, or from one (id)
  setAvatar: (avatar: string) => post<{}>('/api/auth/avatar', { avatar }),
  setUser: (name: string, body: { name?: string; password?: string; admin?: boolean; kids?: boolean; age?: number; avatar?: string }) => post<{}>('/api/users/' + encodeURIComponent(name), body),
  removeUser: (name: string) => request<{}>('/api/users/' + encodeURIComponent(name), { method: 'DELETE' }),
  setSignup: (on: boolean) => post<{ signup: boolean }>('/api/users/signup', { on }),
  setGuest: (on: boolean) => post<{ guest: boolean }>('/api/users/guest', { on }),
  trackerAccess: (user: string) => get<TrackerAccess[]>(`/m/trackers/access?user=${encodeURIComponent(user)}`, false),
  setTrackerAccess: (user: string, id: string, allowed: boolean) => post<{}>('/m/trackers/access', { user, id, allowed }),
  // the server's accounts lent to a user: private trackers opened to them through the owner's logins (admins)
  trackerLend: (user: string) => get<{ on: boolean }>(`/m/trackers/lend?user=${encodeURIComponent(user)}`, false),
  setTrackerLend: (user: string, on: boolean) => post<{ on: boolean }>('/m/trackers/lend', { user, on }),
  authLogout: (pin?: string) => post<{}>('/api/auth/logout', { pin }),
  authPassword: (old: string, next: string) => post<{}>('/api/auth/password', { old, new: next }),
  authLan: (trusted: boolean) => post<{ lan_trusted: boolean }>('/api/auth/lan', { trusted }),
  authHosts: (hosts: string[]) => post<{ hosts: string[] }>('/api/auth/lan', { hosts }),
  // row: one row of a section whole, a page at a time (its «Ещё» screen)
  row: (cat: string, genre: string, id: string, page: number) =>
    get<{ title: string; items: Item[]; more: boolean; pages?: number }>(`/m/tmdb/row?cat=${cat}&genre=${genre}&id=${encodeURIComponent(id)}&page=${page}`),
  home: (cat = '', page = 0, genre = '') => get<{ rows: Row[]; more: boolean }>(`/m/tmdb/home?cat=${cat}&page=${page}${genre ? '&genre=' + genre : ''}`),
  discover: (kind: Kind, params: Record<string, string>, page: number) =>
    get<{ items: Item[]; more: boolean; pages?: number }>(`/m/tmdb/discover/${kind}?page=${page}&` + new URLSearchParams(params).toString()),
  persons: (page: number) => get<{ persons: Person[]; more: boolean; pages?: number }>(`/m/tmdb/persons?page=${page}`),
  person: (id: number) => get<PersonPage>(`/m/tmdb/person/${id}`),
  genres: () => get<Record<Kind, Genre[]>>('/m/tmdb/genres'),
  card: (type: Kind, id: ItemId) => get<Card>(cardURL(type, id)),
  cardHere: (type: Kind, id: ItemId) => peek<Card>(cardURL(type, id)),
  cardAhead: (type: Kind, id: ItemId) => getAhead<Card>(cardURL(type, id)),
  // probeWalk: the server's tracks walk through the owner's TorrServer (an admin's): its settings and where it stands
  probeWalk: () => get<ProbeWalk>('/m/torrserver/probewalk', false),
  setProbeWalk: (s: Partial<ProbeWalk['settings']>) => post<ProbeWalk>('/m/torrserver/probewalk', s),
  // cardMore: TMDB's card of a title whose card came from KinoDB (more): its related, trailers, logo
  cardMore: (type: Kind, id: ItemId) => get<Card>(`/m/tmdb/card/${type}/${id}?src=tmdb`),
  // nextEpisodes: each series' next episode from KinoDB (TMDB's and Kinopoisk's series); KinoDB off — TMDB's alone
  nextEpisodes: (ids: ItemId[]) => {
    type Next = Record<string, { date?: string; s?: number; e?: number; name?: string; ended?: boolean }>
    const list = ids.filter((i) => (typeof i === 'number' && i > 0) || (typeof i === 'string' && i.startsWith('kp-')))
    const tmdb = (ids: ItemId[]) => {
      const nums = ids.filter((i) => typeof i === 'number')
      return nums.length ? get<Next>('/m/tmdb/next?ids=' + nums.join(','), false) : Promise.resolve({} as Next)
    }
    // the series KinoDB says nothing of (a new one its catalog has by Kinopoisk's id alone, or none at all): TMDB's
    return get<Next>('/m/kinodb/next?ids=' + list.join(','), false).then(
      (r) => {
        const missing = list.filter((i) => !r[String(i)])
        return missing.length ? tmdb(missing).then((t) => ({ ...t, ...r }), () => r) : r
      },
      () => tmdb(list),
    )
  },
  // calendar: the films and series coming out in the next days (KinoDB; known: the ones with a Russian name and a poster)
  calendar: (days = 30, known = true) => get<(Item & { date: string })[]>(`/m/kinodb/calendar?days=${days}${known ? '&known=1' : ''}`, false),
  // trailerFor: of a card's trailers the first YouTube shows wide and lets be embedded ("" — none: no Shorts, no
  // error); a screen held upright (a phone) — a tall one (Shorts) first
  trailerFor: (keys: string[], tall: boolean) =>
    get<{ key: string; tall: boolean }>('/m/tmdb/trailer?keys=' + keys.map(encodeURIComponent).join(',') + (tall ? '&tall=1' : ''), false),
  // kpTrailers: a title's Russian-voiced trailers on Kinopoisk (by its Kinopoisk id) — asked when TMDB has none; one
  // plays from /m/ratings/kp/trailer/{id}/index.m3u8 (through the server)
  kpTrailers: (kp: number) => get<{ trailers: { id: number; name: string }[] }>('/m/ratings/kp/trailers/' + kp, false),
    // kinodbStatus: the master's catalog (kinoapi's counts) and whether this server's key is set (admins)
  kinodbStatus: () => get<{ key_set: boolean; movies?: number; shows?: number; seasons?: number; episodes?: number; people?: number
    markers?: number; error?: string }>('/m/kinodb/status', false),
  season(id: ItemId, n: number) {
    const c = catalogOf(id)
    return get<{ n: number; name: string; episodes: Episode[] }>(c ? `${c.base}/season/${c.id}/${n}` : `/m/tmdb/season/${id}/${n}`)
  },
  // reactionAdd: the viewer's CUB reaction, sent by the server (CUB is blocked where many viewers are)
  reactionAdd: (kind: string, id: number | string, type: string, uid: string) => post<{ ok: boolean }>(`/m/reactions/${kind}/${id}/${type}`, { uid }),
  // kinodbSearch: KinoDB's titles by name (the server's own catalog: TMDB's, Kinopoisk's and IMDb's in one, the most
  // voted first) as the client's items — a title opens by TMDB's id, else Kinopoisk's ("kp-…"), as cards do now
  // kinodbPeople: KinoDB's people by any word of the name (two letters at least), the best known first
  kinodbPeople: (text: string) => get<{ tmdb: number; ru: string; en: string; photo: string; titles: number }[]>(`/m/kinodb/people?q=${q(text)}`)
    .then((rows) => rows.map((r): Person => ({ id: r.tmdb, name: r.ru || r.en, photo: r.photo || undefined }))),
  kinodbSearch: (text: string) => get<{ uid: string; kind: Kind; ru: string; en: string; orig: string; year: number; poster: string
    rating: number; ids: { tmdb?: number; kp?: number } }[]>(`/m/kinodb/search?limit=60&q=${q(text)}`).then((rows) => ({
    items: rows.filter((r) => r.ids.tmdb || r.ids.kp).map((r): Item => {
      const title = r.ru || r.en || r.orig
      return {
        id: r.ids.tmdb || 'kp-' + r.ids.kp, type: r.kind, title, original: r.orig && r.orig !== title ? r.orig : undefined,
        year: r.year ? String(r.year) : undefined, poster: r.poster || undefined, rating: r.rating || undefined,
      }
    }),
  })),

  // markers: where a film's or an episode's intro, recap and end credits are (KinoDB; seconds) — the player's skip
  markers(item: Item, season?: number, episode?: number, duration?: number) {
    const p = [`kind=${item.type === 'tv' ? 'tv' : 'movie'}`, `season=${season || 0}`, `episode=${episode || 0}`,
      `duration=${Math.round(duration || 0)}`]
    if (typeof item.id === 'number' && item.id) p.push(`tmdb=${item.id}`)
    else if (typeof item.id === 'string' && item.id.startsWith('kp-')) p.push(`kp=${item.id.slice(3)}`)
    else return Promise.resolve({} as Markers)
    return get<Markers>('/m/kinodb/markers?' + p.join('&'), false)
  },

  // facts: Kinopoisk's «Знаете ли вы, что…» and «Ошибки в фильме» of a title (the master's, through the server) —
  // by its TMDB id or Kinopoisk's, and the Kinopoisk and IMDb ids the card knows
  facts(item: Item, kp?: number, imdb?: string) {
    const p = [`kind=${item.type === 'tv' ? 'tv' : 'movie'}`]
    if (typeof item.id === 'number') p.push(`tmdb=${item.id}`)
    else if (item.id.startsWith('kp-')) p.push(`kp=${item.id.slice(3)}`)
    if (kp && !p.some((x) => x.startsWith('kp='))) p.push(`kp=${kp}`)
    if (imdb) p.push(`imdb=${q(imdb)}`)
    return get<{ facts: Fact[] }>('/m/ratings/facts?' + p.join('&'), false).then((r) => r.facts || [])
  },
  // personFacts: Kinopoisk's «Знаете ли вы, что…» of a person and their Kinopoisk page (height, birth place,
  // spouses) — when the master links the TMDB person to Kinopoisk's
  personFacts: (id: number, name: string, born?: string) =>
    get<{ facts: Fact[]; kp?: number; person?: KPPerson }>('/m/ratings/person-facts?' + new URLSearchParams({ tmdb: String(id), name, born: born || '' }).toString(), false)
      .then((r) => ({ facts: r.facts || [], person: r.person })),
  // kpPerson: a person by Kinopoisk's id (a card's Kinopoisk people), the master's
  kpPerson: (kp: number) => get<KPPerson>('/m/ratings/kp/person/' + kp, false),
  // kpCollection: a Kinopoisk collection (top250-movies, top250-tv, popular-movies, popular-tv, popular) as items
  kpCollection: (name: string, limit = 40) => get<{ items: Item[]; total: number }>(`/m/ratings/kp/collection/${name}?limit=${limit}`, false),

  // warmMarkers: series' seasons ("1399:2", "kp-123:1") whose markers the server asks ahead, behind (KinoDB)
  warmMarkers: (items: string[]) => items.length
    ? get<{ asked: number }>('/m/kinodb/markers/warm?items=' + encodeURIComponent(items.slice(0, 40).join(',')), false).catch(() => ({ asked: 0 }))
    : Promise.resolve({ asked: 0 }),

  // live: every tracker searched now (fresh seeders, what the index lacks) — the index's answer comes first and this
  // one behind it (mergeLive), unless the viewer chose live searches only (Settings → Где искать раздачи)
  watch: (item: Item, season?: number, episode?: number, prefs?: Settings, all = false, from?: 'live' | 'index') =>
    get<WatchResult>(watchURL(item, season, episode, prefs, all, from), false),
  // watchLive: the live search as it goes — onPart gets each tracker's releases as it answers (live.ts); over when the
  // last one has
  async watchLive(item: Item, season: number | undefined, episode: number | undefined, prefs: Settings, onPart: (part: LivePart) => void, signal?: AbortSignal) {
    const r = await fetch(watchURL(item, season, episode, prefs, false, 'live') + '&stream=1', { signal, headers: framed ? { 'X-KinoGo-Frame': '1' } : {} })
    if (r.status === 401) window.dispatchEvent(new Event('kg-auth'))
    if (!r.ok) {
      const body = await r.json().catch(() => ({}))
      throw new ApiError((body && body.error) || r.statusText, r.status, body)
    }
    await liveParts(r, onPart)
  },

  // «Клубничка» (modules/adult): ThePornDB's catalog through the master, for a viewer with an adult tracker on
  adultAccess: () => get<{ on: boolean }>('/m/adult/access', false),
  adultHome: (f: AdultFilter = {}) =>
    get<{ rows: { id: string; title: string; items: AdultItem[] }[] }>(`/m/adult/home?cat=${q(f.cat || '')}&tag=${q(f.tag || '')}`, false),
  // adultFilters: the sections and the tags there is anything of — the sections counted with f's tag, the tags with its section
  adultFilters: (f: AdultFilter = {}) => get<{ cats: AdultChoice[]; tags: AdultChoice[] }>(`/m/adult/filters?cat=${q(f.cat || '')}&tag=${q(f.tag || '')}`, false),
  adultList: (kind: string, page: number, f: { q?: string; performer?: string; site?: number } & AdultFilter = {}) =>
    get<{ items: AdultItem[]; page: number; pages: number }>(`/m/adult/list?kind=${kind}&page=${page}` +
      (f.q ? `&q=${q(f.q)}` : '') + (f.performer ? `&performer=${q(f.performer)}` : '') + (f.site ? `&site=${f.site}` : '') +
      (f.cat ? `&cat=${q(f.cat)}` : '') + (f.tag ? `&tag=${q(f.tag)}` : '')),
  adultSearch: (text: string) => get<{ scenes: AdultItem[]; movies: AdultItem[]; jav: AdultItem[];
    performers: { id: string; name: string; photo?: string }[]; sites: { id: number; name: string; logo?: string }[] }>(`/m/adult/search?q=${q(text)}`),
  adultItem: (kind: string, id: string) => get<AdultCard>(`/m/adult/item/${kind}/${q(id)}`),
  adultPerformer: (id: string) => get<{ id: string; name: string; bio?: string; photo?: string; face?: string; facts?: [string, string][] }>(`/m/adult/performer/${q(id)}`),

  // the shared TorrServer's file remuxed by the server for a browser (hevc: the video is HEVC — the client knows it)
  remuxUrl: (hash: string, file: number, audio: number, t: number, hevc: boolean, backup?: boolean) =>
    `/m/torrserver/remux/${hash}/${file}?audio=${audio}&t=${Math.floor(t)}${hevc ? '&hevc=1' : ''}${backup ? '&ts=backup' : ''}`,

  trackers: () => get<any[]>('/m/trackers/status', false),
  radioStations: () => get<{ stations: RadioStation[]; genres: string[]; off?: boolean }>('/m/radio/stations', false),
  // the radio switched on or off for a user (admins; the guest login: "guest")
  radioShare: (user: string) => get<{ on: boolean }>(`/m/radio/share?user=${encodeURIComponent(user)}`, false),
  setRadioShare: (user: string, on: boolean) => post<{ on: boolean }>('/m/radio/share', { user, on }),
  radioLoad: (text: string) => request<{ count: number }>('/m/radio/stations', { method: 'POST', body: text, headers: { 'Content-Type': 'application/json' } }),
  radioClear: () => request<{ count: number }>('/m/radio/stations', { method: 'DELETE' }),
  tsWhere: () => get<{ url: string; stream: string; auth?: string; save_db?: boolean; public?: string; remux?: boolean; rented?: boolean
    backup?: { url: string; stream: string; auth?: string; public?: string; remux?: boolean; rented?: boolean } }>('/m/torrserver/where', false),
  // ask: a play — several big videos and no season or episode named: the viewer chooses (404 with the files)
  pick: (body: { files: unknown[]; season?: number; episode?: number; file?: number; ask?: boolean }) => post<{ files: TorrentFile[]; file: number }>('/m/torrserver/pick', body),
  tracksFrom: (body: { probe: unknown; files: unknown[]; shared: boolean }) => post<Tracks>('/m/torrserver/tracks', body),
  probeSave: (body: { hash: string; ref?: string; file?: string; probe: unknown; files: unknown[]; clpi?: string }) => post<Probe>('/m/torrserver/probe', body),
  probes: (body: { hashes: string[]; refs: string[] }) => post<{ hash: Record<string, Probe>; ref: Record<string, Probe> }>('/m/torrserver/probes', body),
  cache: () => get<any>('/api/cache/stats', false),
  timings: () => get<{ since: number; routes: Timing[]; calls: Timing[] }>('/api/timings', false),
  timingsReset: () => request<{ ok: boolean }>('/api/timings', { method: 'DELETE' }),
  probesCount: () => get<{ probes: number; audio?: number; subs?: number; master?: { probes: number; audio: number; subs: number } }>('/m/torrserver/probes/count', false),
  accounts: () => get<TrackerAccount[]>('/m/trackers/accounts', false),
  setEnabled: (id: string, on: boolean) => post<TrackerAccount>('/m/trackers/enabled', { id, on }),
  setFLOnly: (id: string, on: boolean) => post<TrackerAccount>('/m/trackers/freeleech', { id, on }),
  setTrackerSite: (id: string, site: string) => post<TrackerAccount>('/m/trackers/' + id + '/site', { site }),
  trackerSites: (id: string) => get<{ site: string; state: 'ok' | 'cloudflare' | 'down'; ms?: number; status?: number }[]>('/m/trackers/' + id + '/sites', false),
  setAccount: (body: { id: string; username?: string; password?: string; cookie?: string; user_agent?: string }) =>
    post<TrackerAccount>('/m/trackers/accounts', body),
  // the server's browser on a tracker's login page (ui/browserlogin.tsx)
  remoteStart: (id: string) => post<{ token: string; width: number; height: number }>('/m/trackers/' + id + '/browser', {}),
  remoteState: (id: string, token: string) => get<{ logged_in: boolean; url: string }>('/m/trackers/' + id + '/browser/state?token=' + token, false),
  remoteInput: (id: string, body: Record<string, unknown>) => post<{}>('/m/trackers/' + id + '/browser/input', body),
  remoteDone: (id: string, token: string, force?: boolean) => post<TrackerAccount>('/m/trackers/' + id + '/browser/done', { token, force }),
  remoteClose: (id: string, token: string) => post<{}>('/m/trackers/' + id + '/browser/close', { token }),
  rentOffer: () => get<RentOffer>('/api/rent/offer', false),
  rentMe: () => get<RentMe>('/m/rent/me', false),
  setRentMe: (body: { use?: boolean; server?: number; new_password?: boolean }) => post<RentMe>('/m/rent/me', body),
  rentTry: () => post<RentMe>('/m/rent/try', {}),
  rentOrder: (days: number, by?: 'sbp' | 'crypto') => post<{ id: string; url: string; stars?: number; roubles?: number }>('/m/rent/orders', by ? { days, by } : { days }),
  rentOrderState: (id: string) => get<{ paid: boolean }>('/m/rent/orders/' + encodeURIComponent(id), false),
  rentSale: (body: Partial<RentSale>) => post<RentSale>('/m/rent/sale', body),
  rentRefund: (charge: string) => post<{}>('/m/rent/payments/refund', { charge }),
  rentRolly: (body: { key?: string; secret?: string; on?: boolean }) => post<RentRolly>('/m/rent/rolly', body),
  rentRollyTest: () => post<{ url: string }>('/m/rent/rolly/test', {}),
  rentAdmin: () => get<RentAdmin>('/m/rent/admin', false),
  rentAddServer: (body: { name?: string; url: string }) => post<{ id: number; key: string }>('/m/rent/servers', body),
  rentSetServer: (id: number, body: { name?: string; url?: string; on?: boolean; new_key?: boolean }) => post<{ key?: string }>('/m/rent/servers/' + id, body),
  rentDropServer: (id: number) => request<{}>('/m/rent/servers/' + id, { method: 'DELETE' }),
  rentTerm: (user: string, body: { days?: number; streams?: number; ips?: number }) => post<RentTerm>('/m/rent/terms/' + encodeURIComponent(user), body),
  rentEnd: (user: string) => request<{}>('/m/rent/terms/' + encodeURIComponent(user), { method: 'DELETE' }),
  // user: an admin reads and sets up somebody else's (their card in Users); none — the viewer's own
  tsSettings: (user?: string) => get<TsSettings>('/m/torrserver/settings' + (user ? '?user=' + encodeURIComponent(user) : ''), false),
  setTsSettings(body: { url?: string; public_url?: string; user?: string; password?: string; save_db?: boolean; ts?: Record<string, number | boolean>
    backup_url?: string; backup_public_url?: string; backup_user?: string; backup_password?: string }, of?: string) {
    return request<TsSettings>('/m/torrserver/settings' + (of ? '?user=' + encodeURIComponent(of) : ''), {
      method: 'POST', body: JSON.stringify(body), headers: { 'Content-Type': 'application/json' },
    })
  },
}

// imgWay: this device's picture quality (Settings → Картинки), read again at most every 3 s. The pictures come through
// the server (its cache; it takes them from the master database's side)
let imgWay: { step: number; at: number } | null = null
function imgMode() {
  if (!imgWay || Date.now() - imgWay.at > 3000) {
    let s: { imgQuality?: string } = {}
    try { s = JSON.parse(localStorage.getItem('kg_device') || '{}') } catch { /* defaults */ }
    imgWay = { step: imgStep(s.imgQuality), at: Date.now() }
  }
  return imgWay
}

// imgStep: the quality as a step — unset: high, a TV too (a weak box is set to «среднее» by hand: its graphics decode
// big posters slowly, row after row)
function imgStep(q?: string): number {
  if (q === 'low') return -1
  if (q === 'mid') return 0
  return 1
}

// sized: a picture's TMDB size moved a step along its own kind's sizes by the device's picture quality (Настройки →
// Каталог и рейтинги → Качество картинок: низкое — a step smaller, среднее — the screen's own, высокое (the default) — a step bigger)
const ladders = { poster: ['w185', 'w342', 'w500', 'w780', 'original'], backdrop: ['w300', 'w500', 'w780', 'w1280', 'original'] }
export function sized(kind: keyof typeof ladders, base: string): string {
  const l = ladders[kind], i = l.indexOf(base), step = imgMode().step
  return i < 0 || !step ? base : l[Math.max(0, Math.min(l.length - 1, i + step))]
}
// posterSize: the poster size for a picture shown h CSS pixels tall on this screen (its pixel density counted) — no
// bigger than the screen shows (a poster is 1.5 times as tall as its width: w500 750 px, w780 1170 px)
export function posterSize(h: number): string {
  const px = h * (window.devicePixelRatio || 1)
  return sized('poster', px <= 513 ? 'w342' : px <= 750 ? 'w500' : px <= 1170 ? 'w780' : 'original')
}

// backdropSize: a frame over the whole screen — on one no wider than 1920 pixels TMDB's cut to it, not the original (up
// to 4K: a longer load and a TV's long decode of what it cannot show)
export function backdropSize(): string {
  const s = sized('backdrop', 'w1280')
  return s === 'original' && Math.max(window.innerWidth, window.innerHeight) * (window.devicePixelRatio || 1) <= 1920 ? 'w1920_and_h1080_bestv2' : s
}

// rowPoster: the size of a row's poster (the card's first picture reuses it: it is already loaded). On a TV w185 at the
// screen's own quality: a box decodes a poster as its row slides in and holds the frame until it is done — w342 took
// 20 ms each on a Zidoo and stalled a step down 150–330 ms; w185 (a quarter of the pixels) all stay decoded.
// «Качество картинок → высокое» brings w342 back
export const rowPoster = () => sized('poster', document.documentElement.classList.contains('mode-tv') ? 'w185' : 'w342')

export const img = (size: string, path?: string) => {
  if (!path) return ''
  // the server's own picture (another catalog's: Kinopoisk's poster) — two sizes, a row's and the rest
  if (path.startsWith('/m/')) return /^w(92|154|185|342)$/.test(size) && path.includes('/poster/') ? path + '?small=1' : path
  return `/img/${size}${path}`
}

// imgFallback: a picture that did not come is hidden — a browser draws a broken one's sign in its place (Safari: a
// «?» in a frame)
export function imgFallback() {
  document.addEventListener('error', (e) => {
    const el = e.target as HTMLImageElement
    if (el && el.tagName === 'IMG') el.style.visibility = 'hidden'
  }, true)
}

export function sizeText(bytes: number) {
  if (bytes >= 1 << 30) return (bytes / (1 << 30)).toFixed(1) + ' ГБ'
  if (bytes >= 10 << 20) return Math.round(bytes / (1 << 20)) + ' МБ'
  if (bytes >= 1 << 20) return (bytes / (1 << 20)).toFixed(1) + ' МБ'
  return Math.round(bytes / (1 << 10)) + ' КБ'
}

// needsPin: the server refused for the parents' PIN — the request comes from a children's profile and leaves it
// (switching, logging out, a guest, a pairing code, unlinking a device): ask for the PIN, then send it again with it
export const needsPin = (e: unknown) => e instanceof ApiError && e.status === 403 && /PIN/.test(e.message)

// Tunable: a timeout or a limit an admin sets (Settings → Администрирование → Таймауты и перезапуск); value — what is in force after a restart
export type Tunable = {
  key: string; group: string; name: string; hint?: string; kind: 'duration' | 'int'
  default: string; config?: string; value: string; set: boolean
}

// ProbeWalk: the tracks walk (modules/torrserver/probewalk.go)
export interface ProbeWalk {
  settings: { on: boolean; per_hour: number; from: number; to: number; day_gb: number; timeout: number; parallel: number }
  state: { today: number; bytes: number; done: number; failed: number; rounds: number; last?: string; err?: string; err_at?: number; next?: number }
}
