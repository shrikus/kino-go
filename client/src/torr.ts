// TorrServer is the client's business: the client adds releases, waits for their files, preloads, watches the
// numbers, reads tracks and subtitles, lists and removes — talking to TorrServer itself. Which one:
// this device's own (Settings → TorrServer → "На этом устройстве"), else the user's — every user has their own, there
// is no shared one — at the address the server gives this client (home or public, /m/torrserver/where). The server
// never talks to TorrServer's API: it only picks the file and parses ffprobe from what the client hands it
// (/m/torrserver/pick, /tracks), and remuxes audio for a browser from the user's one (/m/torrserver/remux).
//
// A browser lets an https page call an http address only for home addresses and only in Chrome (Local Network
// Access, after the viewer allows it); Safari never does. A TorrServer for browsers should be https.
import { api, ApiError, type PlayResult, type Probe, type TorrentFile, type TorrentStat, type Tracks, type TsTorrent } from './api'
import { deviceTS, settings } from './store'
import { shellReady, tvShell } from './shell'

interface Target {
  url: string // the API
  stream: string // the players' base, the login inside when there is one
  alt?: string // another players' base: the home address when this https page had to take the public one — a TV's
  // own player (no mixed-content rule there) tries it when the public one fails (a TLS it does not take)
  auth?: string // the API's Authorization
  rented?: boolean // ts-gate stands before it
  device: boolean // this device's own
  saveDB?: boolean // added releases stay in TorrServer's list (the user's setting)
  backup?: boolean // the user's backup TorrServer: their first one did not answer
  remux?: boolean // the server reaches it to remux for this client (false: a TorrServer only this home reaches)
}

export interface TsStatus {
  url: string
  version?: string
  error?: string
  backup?: boolean // the backup one answers: the first did not
  auth?: string // its login, when it does not answer (to carry over to its https address)
}

export const homeIP = /^(10\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.|127\.)/

// local: a request to a home address goes as a "local network" one (Chrome's Local Network Access): from an https
// page that is what lets it through, after the viewer allows it once
export function local(base: string): RequestInit {
  try {
    const h = new URL(base).hostname
    return homeIP.test(h) ? ({ targetAddressSpace: h.startsWith('127.') ? 'loopback' : 'local' } as RequestInit) : {}
  } catch {
    return {}
  }
}

// mixed: an https page and an http address — the browser's mixed-content rule refuses such a request
const mixed = (url: string) => location.protocol === 'https:' && url.startsWith('http:')

// mixedBlocked: this page may not call that address at all (https page, http address, not a home one Chrome lets
// through) — said plainly instead of a bare "Load failed". Our Android app allows it (its WebView's mixed content
// on), our Samsung TV app makes such requests itself (tsFetch): there an address that does not answer is
// TorrServer's own doing.
export const mixedBlocked = (base: string) => !(window as any).AndroidJS && !tvShell.proxies() && mixed(base)

// tsFetch: fetch for a TorrServer — an http one from this https page in our Samsung TV app goes through the app's
// own page (no mixed-content rule binds it: shell.ts); the whole answer at once, no streaming
export async function tsFetch(url: string, init?: RequestInit): Promise<Response> {
  if (mixed(url)) {
    await shellReady
    if (tvShell.proxies()) return tvShell.fetch(url, init)
  }
  return fetch(url, init)
}

// httpsTwin: the https address a browser needs for this http TorrServer (null: it needs none) — an https page and an
// http address other than this computer's own (http://localhost is let through; a home address is not, but by
// Chrome after the viewer allows it). TorrServer serves https itself on 8091 (a self-signed certificate: the viewer
// opens that address once and accepts it).
export function httpsTwin(base: string): string | null {
  if (!base || !mixedBlocked(base)) return null
  try {
    const u = new URL(base)
    if (/^(localhost|127\.|\[::1\])/.test(u.hostname)) return null
    u.protocol = 'https:'
    if (!u.port || u.port === '8090') u.port = '8091'
    return u.toString().replace(/\/$/, '')
  } catch {
    return null
  }
}

// loginOf: the user and password in a Basic authorization (the user's TorrServer login as the server hands it here)
export function loginOf(auth?: string): { user: string; password: string } {
  try {
    const s = new TextDecoder().decode(Uint8Array.from(atob((auth || '').replace(/^Basic /, '')), (c) => c.charCodeAt(0)))
    const i = s.indexOf(':')
    return i > 0 ? { user: s.slice(0, i), password: s.slice(i + 1) } : { user: '', password: '' }
  } catch {
    return { user: '', password: '' }
  }
}

const basic = (user: string, password: string) =>
  'Basic ' + btoa(String.fromCharCode(...new TextEncoder().encode(user + ':' + password)))

// streamRequest: a stream's link as fetch takes it — its login (the link's user:password, which fetch refuses in a
// URL) as a header, a home address as a "local network" request (the browser's own remux reads it: mse/session.ts)
export function streamRequest(stream: string): { url: string; init: RequestInit } {
  const u = new URL(stream)
  const dec = (v: string) => { try { return decodeURIComponent(v) } catch { return v } }
  const user = dec(u.username), pass = dec(u.password)
  u.username = ''
  u.password = ''
  const auth = user ? { Authorization: basic(user, pass) } : current && current.auth && u.origin === new URL(current.stream).origin ? { Authorization: current.auth } : undefined
  return { url: u.toString(), init: { headers: auth, credentials: 'omit', ...local(u.origin) } }
}

// videoSrc: a stream's link for the page's own <video>. Chrome drops a login written in it and asks the viewer: a
// rented TorrServer (ts-gate) takes it as ?auth= instead; a plain TorrServer cannot, its link stays as it is
export function videoSrc(stream: string): string {
  if (!stream || !current || !current.rented || !current.auth || !stream.startsWith(current.stream + '/')) return stream
  const u = new URL(stream)
  u.username = ''
  u.password = ''
  const key = current.auth.replace(/^Basic /, '').replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
  return u.toString() + '&auth=' + key
}

// stale: the user's own login no longer fits (changed on another device, the rent over) — the next request asks our
// server for it anew. No event: a wrong one would ask in circles
function stale(t: Target, status: number) {
  if (status === 401 && !t.device && current === t) {
    shared = null
    current = null
  }
}

function withLogin(base: string, user: string, password: string): string {
  if (!user) return base
  try {
    const u = new URL(base)
    u.username = encodeURIComponent(user)
    u.password = encodeURIComponent(password)
    return u.toString().replace(/\/$/, '')
  } catch {
    return base
  }
}

let shared: Promise<Target | null> | null = null
let current: Target | null = null // what shared came to
let chosen = 0 // when the backup was taken

// where: one of the user's TorrServers as the server tells this client to reach it
type Where = { url: string; stream: string; auth?: string; public?: string; remux?: boolean; rented?: boolean }
function fromWhere(w: Where, saveDB?: boolean, backup?: boolean): Target {
  // a browser page on https and an http home address: browsers refuse it (Safari always) — the https one from
  // outside, when the user has one; our Android app allows the home address
  if (w.public && mixedBlocked(w.url)) {
    return { url: w.public.replace(/\/$/, ''), stream: w.public.replace(/\/$/, ''), alt: w.stream.replace(/\/$/, ''), device: false, saveDB, backup, remux: w.remux }
  }
  return { url: w.url.replace(/\/$/, ''), stream: w.stream.replace(/\/$/, ''), auth: w.auth, device: false, saveDB, backup, remux: w.remux, rented: w.rented }
}

// answers: the TorrServer is there (its /echo within 3 s; a 401 — there, asking for a login)
async function answers(t: Target): Promise<boolean> {
  const stop = new AbortController()
  const timer = setTimeout(() => stop.abort(), 3000)
  try {
    const r = await tsFetch(t.url + '/echo', { headers: headers(t), signal: stop.signal, credentials: 'omit', ...local(t.url) })
    return r.ok || r.status === 401
  } catch {
    return false
  } finally {
    clearTimeout(timer)
  }
}

// target: this device's own TorrServer, else the user's as the server tells this client to reach it — their backup
// one when the first does not answer and it does (null: none set)
export async function target(): Promise<Target | null> {
  await shellReady // whether the TV app makes http requests for this page decides which address (fromWhere)
  const d = deviceTS.get()
  if (d.url) {
    return { url: d.url, stream: withLogin(d.player || d.url, d.user, d.password), auth: d.user ? basic(d.user, d.password) : undefined, device: true }
  }
  if (!shared) {
    shared = api.tsWhere().then(
      async (w) => {
        const main = fromWhere(w, w.save_db)
        if (!w.backup || (await answers(main))) return main
        const backup = fromWhere(w.backup, w.save_db, true)
        if (!(await answers(backup))) return main // neither: the first one's error is the one to show
        chosen = Date.now()
        return backup
      },
      () => null,
    )
    shared.then((t) => {
      current = t
      if (!t) shared = null
    })
  }
  return shared
}

// onBackup: the user's backup TorrServer is the one in use (the player asks the server's remux from it)
export const onBackup = () => !!(current && current.backup)

// fresh: a new play — on the backup for 10 minutes or more, the first one is asked again (not during a play: its
// torrent is on the backup one)
function fresh() {
  if (current && current.backup && Date.now() - chosen > 10 * 60 * 1000) reset()
}

// forget what was learnt: the device's TorrServer or the user's address changed
export function reset() {
  shared = null
  current = null
  // the top bar's dot and Settings' notes ask again at once (health.ts), not in a minute
  setTimeout(() => window.dispatchEvent(new Event('kg-health')), 0)
}

// the device's settings came from elsewhere (another device of the user set its TorrServer): ask again
window.addEventListener('kg-device', () => reset())

// waits the admin sets (Settings → Администрирование → Таймауты и перезапуск): the file list, a reading of tracks — asked once
let waits: Promise<{ file_list?: number; probe?: number }> | null = null
const wait = async (k: 'file_list' | 'probe', def: number): Promise<number> => {
  if (!waits) waits = fetch('/api/tunables/client').then((r) => (r.ok ? r.json() : {}), () => ({}))
  const v = (await waits)[k]
  return v && v > 0 ? v * 1000 : def
}

// withScheme: a TorrServer address as typed, with its scheme — typed without one: http (TorrServer's own), then https,
// the first where TorrServer answers (/echo); none answers — http, as before
export async function withScheme(typed: string): Promise<string> {
  const s = typed.trim().replace(/\/+$/, '')
  if (!s || /^https?:\/\//i.test(s)) return s
  for (const url of ['http://' + s, 'https://' + s]) {
    const stop = new AbortController()
    const timer = setTimeout(() => stop.abort(), 4000)
    try {
      const r = await tsFetch(url + '/echo', { signal: stop.signal, credentials: 'omit', ...local(url) })
      const v = (await r.text()).trim()
      if ((r.ok && v && !v.startsWith('<')) || r.status === 401) return url // 401: it is there, it asks for a login
    } catch { /* not this way */ } finally {
      clearTimeout(timer)
    }
  }
  return 'http://' + s
}

export const NOT_SET = 'TorrServer не задан: задайте свой в Настройках → TorrServer'

async function need(): Promise<Target> {
  const t = await target()
  if (!t) throw new ApiError(NOT_SET, 503, {})
  // not waited for long: a TorrServer slow to answer is the request's own business, the check goes on behind it
  await Promise.race([fastOff(t), new Promise((r) => setTimeout(r, 4000))])
  return t
}

// TorrServer's «быстрый режим чтения» (ResponsiveMode, on by default) hands out what a piece has received before the
// piece is whole; its cache drops pieces still downloading, the torrent client counts their received chunks as had
// and never fetches them again — such a read gets zeros for up to ~40 s, whatever the cache's size (TorrServer issue
// #925): the video breaks after a seek. Checked on the first contact each time the client starts and turned off, with
// a word — once per TorrServer address: one the viewer turns on again after that is left as they want it (the
// addresses turned off: the user's tsFastDone, the same on their devices). Only a turn-off of ours is remembered: one
// found off already is checked again next time (a reinstalled TorrServer comes back with it on).
const fastChecks = new Map<string, Promise<void>>()
function fastOff(t: Target): Promise<void> {
  let p = fastChecks.get(t.url)
  if (!p) {
    p = (async () => {
      const done = settings.get().tsFastDone || []
      if (done.includes(t.url)) return
      const all = await call<Record<string, unknown>>(t, '/settings', { action: 'get' })
      if (all.ResponsiveMode !== true) return
      await writeSets(t, { ResponsiveMode: false })
      settings.set({ tsFastDone: [...done.filter((u) => u !== t.url), t.url].slice(-20) })
      note('Выключили быстрый режим чтения в TorrServer: с ним видео ломается после перемотки')
      window.dispatchEvent(new Event('kg-ts-sets')) // Settings open on it read them again: its warning goes
    })().catch(() => {
      fastChecks.delete(t.url) // TorrServer not answering, a login asked: the next contact tries again
    })
    fastChecks.set(t.url, p)
  }
  return p
}

// writeSets: TorrServer's settings changed by a patch. A write costs TorrServer seconds (it drops every torrent and
// reconnects, retrying while its port is busy) and two at once overlap there: writes go one after another, and one
// that changes nothing is not sent. Gives the settings as TorrServer has them after.
let writing: Promise<unknown> = Promise.resolve()
function writeSets(t: Target, patch: Record<string, unknown>): Promise<Record<string, number | boolean>> {
  const run = async () => {
    const all = await call<Record<string, unknown>>(t, '/settings', { action: 'get' })
    if (Object.keys(patch).every((k) => all[k] === patch[k])) return all as Record<string, number | boolean>
    await call(t, '/settings', { action: 'set', sets: { ...all, ...patch } })
    return call<Record<string, number | boolean>>(t, '/settings', { action: 'get' })
  }
  const p = writing.then(run, run)
  writing = p.catch(() => {})
  return p
}

// note: a word at the bottom of the screen for a few seconds, over whatever is on it
function note(text: string) {
  const el = document.createElement('div')
  el.className = 'settings__note'
  el.textContent = text
  document.body.appendChild(el)
  setTimeout(() => el.remove(), 7000)
}

const headers = (t: Target, json = false): Record<string, string> => ({
  ...(json ? { 'Content-Type': 'application/json' } : {}),
  ...(t.auth ? { Authorization: t.auth } : {}),
})

// why a request to TorrServer failed when the browser says only "Failed to fetch" / "Load failed"
function unreachable(t: Target, e: unknown): Error {
  if ((e as Error).name === 'AbortError') return e as Error
  if (!t.device && current === t) shared = null // it stopped answering: the next call chooses again (the backup)
  if (mixedBlocked(t.url)) {
    return new ApiError('браузер не пускает https-страницу на http-адрес TorrServer — нужен TorrServer по https (или приложение)', 0, {})
  }
  return new ApiError('TorrServer не отвечает отсюда: ' + ((e as Error).message || e), 0, {})
}

// streamCheck: why a TV's player (AVPlay) could not open a stream — it says PLAYER_ERROR_CONNECTION_FAILED whether
// TorrServer refused it (no login, a wrong one) or was out of reach: this page asks the same address, its file's
// status, with the login the address carries. The answer in words, with the address (no password).
export async function streamCheck(stream: string, type: string): Promise<string> {
  let u: URL
  try {
    u = new URL(stream)
  } catch {
    return 'Телевизор не смог воспроизвести: ' + type
  }
  const dec = (v: string) => { try { return decodeURIComponent(v) } catch { return v } }
  const user = dec(u.username), pass = dec(u.password)
  const where = u.protocol + '//' + u.host + (user ? ' (с логином)' : '')
  u.username = ''
  u.password = ''
  const base = u.protocol + '//' + u.host
  if (mixedBlocked(base)) return `Телевизор не смог открыть поток с ${where}: ${type}`
  u.search = u.search.replace(/[?&]play/, '') + (u.search ? '&' : '?') + 'stat'
  const stop = new AbortController()
  const t = setTimeout(() => stop.abort(), 10000)
  try {
    const r = await tsFetch(u.toString(), { headers: user ? { Authorization: basic(user, pass) } : {}, credentials: 'omit', signal: stop.signal, ...local(base) })
    if (r.status === 401 || r.status === 403) return `TorrServer по адресу ${where} не пустил плеер телевизора (HTTP ${r.status}): проверьте логин и пароль TorrServer в настройках`
    if (!r.ok) return `TorrServer по адресу ${where} ответил HTTP ${r.status}`
    return `TorrServer по адресу ${where} отвечает, а плеер телевизора не открыл файл (${type}). Попробуйте другую раздачу`
  } catch {
    return `Телевизор не достучался до TorrServer по адресу ${where}. Этот адрес должен открываться с самого телевизора — не внутренний адрес Docker и не localhost`
  } finally {
    clearTimeout(t)
  }
}

async function get(t: Target, path: string, signal?: AbortSignal): Promise<Response> {
  try {
    const r = await tsFetch(t.url + path, { headers: headers(t), signal, credentials: 'omit', ...local(t.url) })
    stale(t, r.status)
    return r
  } catch (e) {
    throw unreachable(t, e)
  }
}

export const BT_DOWN = 'торрент-клиент TorrServer не запущен (порт для пиров занят) — перезапустите TorrServer'

async function call<T>(t: Target, path: string, body: unknown, signal?: AbortSignal): Promise<T> {
  let r: Response
  try {
    r = await tsFetch(t.url + path, { method: 'POST', headers: headers(t, true), body: JSON.stringify(body), signal, credentials: 'omit', ...local(t.url) })
  } catch (e) {
    throw unreachable(t, e)
  }
  stale(t, r.status)
  if (r.status === 401) throw new ApiError('TorrServer просит логин и пароль: задайте их в Настройках → TorrServer', 401, {})
  const text = await r.text()
  // its torrent client did not come back after a settings write (the peers' port still held by the old one's socket):
  // TorrServer answers 500 to every add until it is restarted
  if (/BT client not connected/i.test(text)) throw new ApiError(BT_DOWN, r.status, { bt: true })
  if (!r.ok) throw new ApiError('TorrServer: HTTP ' + r.status + (text ? ' ' + text.slice(0, 120) : ''), r.status, {})
  return (text ? JSON.parse(text) : {}) as T
}

interface TsFile { id: number; path: string; length: number }
interface TsT {
  hash: string; title: string; poster?: string; stat: number; stat_string: string; file_stats?: TsFile[]
  active_peers?: number; total_peers?: number; connected_seeders?: number; download_speed?: number; upload_speed?: number
  torrent_size?: number; preloaded_bytes?: number; preload_size?: number; loaded_size?: number
}

// torrentLink: what TorrServer is given — the server's link (it knows the way: the tracker's login, the mirror), a
// magnet only where there is no link
export const torrentLink = (r: { link: string; magnet?: string }) => r.link || r.magnet || ''

const absolute = (link: string) => (/^(magnet:|https?:)/i.test(link) ? link : new URL(link, location.origin).toString())

// clipInfo: the .clpi of a Blu-ray's .m2ts (base64), read through TorrServer; undefined when the file is none of a
// disc's or it does not come within 20 s
async function clipInfo(t: Target, hash: string, files: TsFile[], id: number, signal?: AbortSignal): Promise<string | undefined> {
  const m2ts = files.find((x) => x.id === id)
  const norm = (p: string) => p.replace(/\\/g, '/') // a Windows-made torrent's paths
  const clip = m2ts && /(^|\/)BDMV\/STREAM\/(\d{5})\.m2ts$/i.exec(norm(m2ts.path))
  if (!clip) return undefined
  const info = files.find((x) => norm(x.path).toUpperCase().endsWith('BDMV/CLIPINF/' + clip[2] + '.CLPI'))
  if (!info || info.length > 1 << 20) return undefined
  const ctl = new AbortController()
  const stop = setTimeout(() => ctl.abort(), 20000)
  signal?.addEventListener('abort', () => ctl.abort())
  try {
    const name = norm(info.path).split('/').pop() || 'clip.clpi'
    const res = await get(t, '/stream/' + encodeURIComponent(name) + '?link=' + hash + '&index=' + info.id + '&play', ctl.signal)
    if (!res.ok) return undefined
    const bytes = new Uint8Array(await res.arrayBuffer())
    let bin = ''
    for (let i = 0; i < bytes.length; i++) bin += String.fromCharCode(bytes[i])
    return btoa(bin)
  } catch {
    return undefined
  } finally {
    clearTimeout(stop)
  }
}

const sleep = (ms: number, signal?: AbortSignal) => new Promise<void>((resolve, reject) => {
  const t = setTimeout(resolve, ms)
  signal?.addEventListener('abort', () => { clearTimeout(t); reject(new DOMException('aborted', 'AbortError')) }, { once: true })
})

// the poster as a whole address: ours are this server's paths (/img/…), which TorrServer's own page took as its own
// keep: saved in TorrServer's list whatever the user's setting (a release added there by hand, not to play now)
async function addOn(t: Target, link: string, title: string, poster?: string, keep?: boolean): Promise<string> {
  const r = await call<TsT>(t, '/torrents', { action: 'add', link: absolute(link), title: '[KinoGo] ' + title, poster: poster ? absolute(poster) : '', save_to_db: !!(keep || t.saveDB) })
  fixPoster(t, r) // one there already keeps what it had
  return r.hash
}

// fixPoster: a torrent added by an older KinoGo keeps its poster as our path (/img/…), broken on TorrServer's page —
// set again as a whole address (in the background; a TorrServer without "set" stays as it was)
function fixPoster(t: Target, x: TsT) {
  if (!x || !x.hash || !x.poster || !x.poster.startsWith('/')) return
  call<TsT>(t, '/torrents', { action: 'set', hash: x.hash, title: x.title || '', poster: absolute(x.poster) }).catch(() => {})
}

// toVTT: a subtitle file (SRT, ASS/SSA, WebVTT; UTF-8 or Windows-1251) as WebVTT
function toVTT(buf: ArrayBuffer): string {
  let text: string
  try {
    text = new TextDecoder('utf-8', { fatal: true }).decode(buf)
  } catch {
    text = new TextDecoder('windows-1251').decode(buf)
  }
  text = text.replace(/^﻿/, '').replace(/\r\n/g, '\n')
  if (text.startsWith('WEBVTT')) return text
  if (text.includes('[Events]')) {
    const time = (t: string) => {
      const m = /^(\d+):(\d{2}):(\d{2})\.(\d{2})$/.exec(t.trim())
      return m ? `${m[1].padStart(2, '0')}:${m[2]}:${m[3]}.${m[4]}0` : '00:00:00.000'
    }
    const cues = text.split('\n')
      .map((l) => /^Dialogue:\s*[^,]*,([^,]*),([^,]*),(?:[^,]*,){6}(.*)$/.exec(l))
      .filter((m): m is RegExpExecArray => !!m)
      .map((m) => `${time(m[1])} --> ${time(m[2])}\n${m[3].replace(/\{[^}]*\}/g, '').replace(/\\[Nn]/g, '\n')}`)
    return 'WEBVTT\n\n' + cues.join('\n\n') + '\n'
  }
  // an SRT's markup: WebVTT drops a <br> it does not know (the two lines ran together) and shows {\an8} as text — the
  // breaks kept, the tags other than <i> <b> <u> and the positions dropped
  return 'WEBVTT\n\n' + text.replace(/(\d{1,2}:\d{2}:\d{2}),(\d{3})/g, '$1.$2')
    .replace(/[ \t]*(?:(?:<br\s*\/?>|\\N)[ \t]*)+\n?/gi, '\n') // a run of them, and the line's own end after: one break (a blank line would end the cue)
    .replace(/<(?!\/?[ibu]>)\/?[a-z][^>\n]*>/gi, '')
    .replace(/\{\\[^}\n]*\}/g, '')
}

// shiftVTT moves cues back by shift seconds (a remuxed stream starts there), dropping those that end before zero
function shiftVTT(vtt: string, shift: number): string {
  if (shift <= 0) return vtt
  const sec = (h: string, m: string, s: string, ms: string) => +h * 3600 + +m * 60 + +s + +ms / 1000
  const stamp = (t: number) => {
    const ms = Math.round(t * 1000)
    const p = (n: number, w = 2) => String(n).padStart(w, '0')
    return `${p(Math.floor(ms / 3600000))}:${p(Math.floor(ms / 60000) % 60)}:${p(Math.floor(ms / 1000) % 60)}.${p(ms % 1000, 3)}`
  }
  const cue = /^(\d{2,}):(\d{2}):(\d{2})\.(\d{3}) --> (\d{2,}):(\d{2}):(\d{2})\.(\d{3})(.*)$/
  const out: string[] = []
  for (const block of vtt.split('\n\n')) {
    const lines = block.split('\n')
    let keep = true
    for (let i = 0; i < lines.length; i++) {
      const m = cue.exec(lines[i])
      if (!m) continue
      const a = sec(m[1], m[2], m[3], m[4]) - shift
      const e = sec(m[5], m[6], m[7], m[8]) - shift
      if (e <= 0) {
        keep = false
        break
      }
      lines[i] = stamp(Math.max(a, 0)) + ' --> ' + stamp(e) + m[9]
    }
    if (keep) out.push(lines.join('\n'))
  }
  return out.join('\n\n')
}

// probing: the torrents being read for their tracks right now, by hash (torr.probe)
const probing = new Map<string, Promise<{ probe: Probe; raw: unknown; files: unknown[]; file?: string }>>()

async function statusOf(t: Target): Promise<TsStatus> {
  const r = await get(t, '/echo')
  if (r.status === 401) return { url: t.url, error: 'просит логин и пароль', backup: t.backup }
  const v = (await r.text()).trim()
  return r.ok && v && !v.startsWith('<') ? { url: t.url, version: v, backup: t.backup } : { url: t.url, error: 'HTTP ' + r.status, backup: t.backup }
}

export const torr = {
  add: async (body: { link: string; title: string; poster?: string; keep?: boolean }) => {
    fresh()
    return { hash: await addOn(await need(), body.link, body.title, body.poster, body.keep) }
  },

  // play: add (unless added), wait for the file list, let the server pick the file, build the players' link
  // fileOf: the torrent body.file is of — another one (the release updated in place: a new episode) is picked by the
  // season and episode instead
  async play(body: { link?: string; hash?: string; title: string; poster?: string; season?: number; episode?: number; file?: number; fileOf?: string }, signal?: AbortSignal): Promise<PlayResult> {
    if (!body.hash) fresh() // a new one (not the next episode of one added)
    const t = await need()
    let hash = body.hash || (await addOn(t, body.link || '', body.title, body.poster))
    const deadline = Date.now() + (await wait('file_list', 30000))
    let got: TsT
    let again = !body.hash || !body.link
    for (;;) {
      try {
        got = await call<TsT>(t, '/torrents', { action: 'get', hash }, signal)
      } catch (e) {
        // TorrServer forgets a torrent it does not keep (its db off) once nobody reads it — the next episode after
        // the box's player found it gone: add it again, once
        if (again || !(e instanceof ApiError) || (e.status !== 404 && e.status !== 400)) throw e
        again = true
        hash = await addOn(t, body.link!, body.title, body.poster)
        continue
      }
      if (got.file_stats && got.file_stats.length) break
      if (Date.now() > deadline) {
        call(t, '/torrents', { action: 'drop', hash }).catch(() => {})
        throw new ApiError('no peers: the file list did not arrive', 504, { hash })
      }
      await sleep(700, signal)
    }
    let pick: { files: TorrentFile[]; file: number }
    try {
      const file = body.fileOf && body.fileOf.toLowerCase() !== hash.toLowerCase() ? undefined : body.file
      pick = await api.pick({ files: got.file_stats!, season: body.season, episode: body.episode, file, ask: true })
    } catch (e) {
      if (e instanceof ApiError) e.body = { ...(e.body || {}), hash }
      throw e
    }
    const f = pick.files.find((x) => x.id === pick.file)!
    return {
      hash, files: pick.files, file: pick.file,
      stream: t.stream + '/stream/' + encodeURIComponent(f.name) + '?link=' + hash + '&index=' + f.id + '&play',
      alt: t.alt ? t.alt + '/stream/' + encodeURIComponent(f.name) + '?link=' + hash + '&index=' + f.id + '&play' : undefined,
      peers: got.active_peers || 0, seeders: got.connected_seeders || 0,
    }
  },

  // preload: TorrServer fills its preload buffer and answers when done (the progress comes from stat)
  async preload(hash: string, file: number, signal?: AbortSignal) {
    const t = await need()
    const r = await get(t, `/stream/file?link=${hash}&index=${file}&preload`, signal)
    await r.arrayBuffer().catch(() => {})
    if (!r.ok) throw new ApiError('TorrServer: HTTP ' + r.status, r.status, {})
    return {}
  },

  async stat(hash: string): Promise<TorrentStat> {
    const x = await call<TsT>(await need(), '/torrents', { action: 'get', hash })
    return {
      status: x.stat_string, peers: x.active_peers || 0, total_peers: x.total_peers || 0, seeders: x.connected_seeders || 0,
      speed: x.download_speed || 0, upload: x.upload_speed || 0, preloaded: x.preloaded_bytes || 0,
      preload_size: x.preload_size || 0, loaded: x.loaded_size || 0, size: x.torrent_size || 0,
    }
  },

  // probe: a release's real tracks without playing it — added to this device's TorrServer, its file list awaited, the
  // file picked (the episode, else the main one), TorrServer's ffprobe of the file's head read, then removed again
  // (unless it was in TorrServer before). The server keeps what was found for everybody. About 40 s at most.
  async probe(r: { link: string; magnet?: string; ref: string; title: string; season?: number; episode?: number }, signal?: AbortSignal): Promise<Probe> {
    const t = await need()
    const had = new Set(((await call<TsT[]>(t, '/torrents', { action: 'list' }, signal)) || []).map((x) => x.hash))
    const added = await call<TsT>(t, '/torrents', { action: 'add', link: absolute(torrentLink(r)), title: '[KinoGo] ' + r.title, save_to_db: false }, signal)
    const hash = added.hash
    // the same torrent from another tracker is being read already: its answer is this one's (and it must not be
    // removed from under that reading)
    const running = probing.get(hash)
    if (running) return running.then((p) => api.probeSave({ hash, ref: r.ref, file: p.file, probe: p.raw, files: p.files }).then(() => p.probe).catch(() => p.probe))
    let done!: (v: { probe: Probe; raw: unknown; files: unknown[] }) => void
    let fail!: (e: unknown) => void
    const mine = new Promise<{ probe: Probe; raw: unknown; files: unknown[]; file?: string }>((a, b) => { done = a; fail = b })
    mine.catch(() => {})
    probing.set(hash, mine.then((x) => ({ ...x, file: x.probe.file })))
    try {
      const deadline = Date.now() + (await wait('probe', 40000))
      let got: TsT
      for (;;) {
        got = await call<TsT>(t, '/torrents', { action: 'get', hash }, signal)
        if (got.file_stats && got.file_stats.length) break
        if (Date.now() > deadline) throw new ApiError('нет пиров', 504, {})
        await sleep(1000, signal)
      }
      const pick = await api.pick({ files: got.file_stats!, season: r.season, episode: r.episode })
      const f = pick.files.find((x) => x.id === pick.file)
      // TorrServer runs ffprobe itself (its /ffp): a slow file keeps it waiting, an ffprobe it does not have (or one
      // that fails) answers an error at once — said so, not «файл не отдаёт начало» after the wait
      let probe = ''
      let quick = 0
      let tries = 0
      let failed = ''
      while (!probe.includes('"codec_type"')) {
        const t0 = Date.now()
        tries++
        const res = await get(t, `/ffp/${hash}/${pick.file}`, signal).then(
          async (x) => ({ ok: x.ok, status: x.status, text: await x.text().catch(() => '') }), () => ({ ok: false, status: 0, text: '' }))
        if (res.ok && res.text.includes('"codec_type"')) {
          probe = res.text
          break
        }
        // no ffprobe there at all — said at once; ffprobe that ran and failed on this file (its error names it too)
        // is a failed read: tried again, its own words in the end
        if (/executable file not found|ffprobe.{0,40}(not found|no such file)|no such file.{0,40}ffprobe/i.test(res.text)) {
          throw new ApiError('у TorrServer нет ffprobe — поставьте ffmpeg на машину с TorrServer', 502, {})
        }
        // an answer at once without the streams (an error, or an empty one): ffprobe did not run — reading a slow file
        // keeps TorrServer waiting instead
        if (res.status && Date.now() - t0 < 3000) {
          quick++
          failed = 'HTTP ' + res.status + (res.text.trim() ? ': ' + res.text.trim().slice(0, 100) : ', пустой ответ')
        }
        if (Date.now() > deadline + 20000) {
          throw new ApiError(quick >= 3 && quick >= tries * 0.8 ? `TorrServer не прочитал файл (${failed})`
            : 'файл не отдаёт начало', 504, {})
        }
        await sleep(2500, signal)
      }
      const raw = JSON.parse(probe)
      // a Blu-ray (BDMV/STREAM/00800.m2ts): its clip's information (BDMV/CLIPINF/00800.clpi, a few KB) says the tracks'
      // languages the stream does not — the server reads them from it (bdmv.go); no file, no answer: as it is
      const clpi = await clipInfo(t, hash, got.file_stats!, pick.file, signal)
      const saved = await api.probeSave({ hash, ref: r.ref, file: f ? f.name : '', probe: raw, files: got.file_stats!, clpi })
      done({ probe: saved, raw, files: got.file_stats! })
      return saved
    } catch (e) {
      fail(e)
      throw e
    } finally {
      probing.delete(hash)
      if (!had.has(hash)) call(t, '/torrents', { action: 'rem', hash }).catch(() => {})
    }
  },

  // remember: a release being watched in another player (the box's, an app's): its tracks are read in the background
  // once the file's head is in, and kept on the server for everybody — unless somebody has done it already
  async remember(hash: string, file: number, name: string, ref?: string) {
    try {
      const known = await api.probes({ hashes: [hash.toLowerCase()], refs: ref ? [ref] : [] })
      if (known.hash[hash.toLowerCase()]) return
      const t = await need()
      for (let i = 0; i < 24; i++) {
        await sleep(i ? 5000 : 3000)
        const probe = await get(t, `/ffp/${hash}/${file}`).then((r) => (r.ok ? r.text() : ''), () => '')
        if (!probe.includes('"codec_type"')) continue
        const x = await call<TsT>(t, '/torrents', { action: 'get', hash }).catch(() => null)
        await api.probeSave({ hash, ref, file: name, probe: JSON.parse(probe), files: (x && x.file_stats) || [] })
        return
      }
    } catch { /* nothing to keep */ }
  },

  // tracks: TorrServer's ffprobe read from here (it fails until the file's head is in: retry a while), parsed by the
  // server; remux is offered only for the user's TorrServer (the server may reach that one, not a device's own)
  // keep: what was read also goes to the server's shared tracks of releases (as «Узнать озвучки» does)
  async tracks(hash: string, file: number, keep?: { ref?: string; name?: string }): Promise<Tracks> {
    const t = await need()
    let probe = ''
    for (let i = 0; i < 10 && !probe.includes('"codec_type"'); i++) {
      if (i) await sleep(2500)
      probe = await get(t, `/ffp/${hash}/${file}`).then((r) => (r.ok ? r.text() : ''), () => '')
    }
    if (!probe.includes('"codec_type"')) throw new ApiError('ffprobe: no answer', 502, {})
    const x = await call<TsT>(t, '/torrents', { action: 'get', hash })
    if (keep) api.probeSave({ hash, ref: keep.ref, file: keep.name, probe: JSON.parse(probe), files: x.file_stats || [] }).catch(() => {})
    // a remux only from a TorrServer the server reaches (one at this client's home it cannot: no remux offered)
    return api.tracksFrom({ probe: JSON.parse(probe), files: x.file_stats || [], shared: !t.device && t.remux !== false })
  },

  // subtitles: a subtitle file of the torrent read from here and made WebVTT here, handed to <track> as a blob;
  // shift — a remuxed stream starts at that second
  async subtitles(hash: string, file: number, shift: number): Promise<string> {
    const t = await need()
    const r = await get(t, `/stream/sub?link=${hash}&index=${file}&play`)
    if (!r.ok) throw new ApiError('субтитры: HTTP ' + r.status, r.status, {})
    return URL.createObjectURL(new Blob([shiftVTT(toVTT(await r.arrayBuffer()), shift)], { type: 'text/vtt' }))
  },

  // pieces: which parts of the file TorrServer has (fractions 0..1 of the file) — from its piece cache; files lie
  // one after another in id order
  async pieces(hash: string, file: number): Promise<{ done: [number, number][]; loading: [number, number][] }> {
    const t = await need()
    const x = await call<TsT>(t, '/torrents', { action: 'get', hash })
    let offset = 0
    let length = 0
    for (const f of [...(x.file_stats || [])].sort((a, b) => a.id - b.id)) {
      if (f.id === file) {
        length = f.length
        break
      }
      offset += f.length
    }
    const c = await call<{ PiecesLength?: number; Pieces?: Record<string, { Completed?: boolean; Priority?: number; Size?: number }> }>(t, '/cache', { action: 'get', hash })
    const done: [number, number][] = []
    const loading: [number, number][] = []
    if (!length || !c.PiecesLength || !c.Pieces) return { done, loading }
    const pl = c.PiecesLength
    const first = Math.floor(offset / pl)
    const last = Math.floor((offset + length - 1) / pl)
    const frac = (b: number) => Math.max(0, Math.min(1, (b - offset) / length))
    const add = (list: [number, number][], n: number) => {
      const a = frac(n * pl)
      const b = frac((n + 1) * pl)
      const tail = list[list.length - 1]
      if (tail && tail[1] >= a - 1e-9) tail[1] = b
      else list.push([a, b])
    }
    const ids = Object.keys(c.Pieces).map(Number).filter((n) => n >= first && n <= last).sort((a, b) => a - b)
    for (const n of ids) {
      const p = c.Pieces[String(n)]
      if (p.Completed) add(done, n)
      else if ((p.Size || 0) > 0 || (p.Priority || 0) > 0) add(loading, n)
    }
    return { done, loading }
  },

  async torrents(): Promise<{ torrents: TsTorrent[] }> {
    const t = await need()
    const list = await call<TsT[]>(t, '/torrents', { action: 'list' })
    for (const x of list || []) fixPoster(t, x)
    return {
      torrents: (list || []).map((x) => ({
        hash: x.hash, title: (x.title || '').replace(/^\[KinoGo\] /, ''), poster: x.poster, size: x.torrent_size || 0,
        status: x.stat_string, active: x.stat !== 5, peers: x.active_peers || 0, seeders: x.connected_seeders || 0, speed: x.download_speed || 0,
      })),
    }
  },

  remove: async (hash: string) => call<{}>(await need(), '/torrents', { action: 'rem', hash }),

  // status: does TorrServer answer from here
  async status(): Promise<TsStatus> {
    let t: Target | null = null
    try {
      t = await need()
      return await statusOf(t)
    } catch (e) {
      return { url: t ? t.url : '', error: String((e as Error).message || e), auth: t?.auth }
    }
  },

  // backupStatus: does the user's backup TorrServer answer from here (null: none set)
  async backupStatus(): Promise<TsStatus | null> {
    const w = await api.tsWhere().catch(() => null)
    if (!w || !w.backup) return null
    try {
      return await statusOf(fromWhere(w.backup, w.save_db, true))
    } catch (e) {
      return { url: w.backup.url, error: String((e as Error).message || e), backup: true }
    }
  },

  // fastRead: TorrServer's «быстрый режим чтения» is on (turned on again by the viewer: a broken video says so)
  async fastRead(): Promise<boolean> {
    try {
      const all = await call<Record<string, unknown>>(await need(), '/settings', { action: 'get' })
      return all.ResponsiveMode === true
    } catch {
      return false
    }
  },
  // fastReadOff: turns it off (the viewer's own choice, from a broken video's window)
  async fastReadOff(): Promise<void> {
    await writeSets(await need(), { ResponsiveMode: false })
  },

  // TorrServer's own settings (cache, preload, connections…)
  settings: async (): Promise<Record<string, number | boolean>> => call(await need(), '/settings', { action: 'get' }),
  async setSettings(patch: Record<string, number | boolean>): Promise<Record<string, number | boolean>> {
    return writeSets(await need(), patch)
  },
}
