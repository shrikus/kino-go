import type { ComponentChildren } from 'preact'
import { useEffect, useMemo, useRef, useState } from 'preact/hooks'
import { NOT_SET, onBackup, streamCheck, streamRequest, torr, torrentLink, videoSrc } from '../torr'
import type { HeadInfo, MseSession } from '../mse/session'
import { tvShell } from '../shell'
import { api, ApiError, backdropSize, img, sizeText, type Card, type Markers, type TorrentFile, type TorrentStat, type Track, type Tracks } from '../api'
import { isBackKey, pushBack } from '../nav'
import { Start } from './start'
import { copyText, externalName, infuseName, openExternal, skipSegments, type External } from '../external'
import { back, go, top, type Launch } from '../router'
import { episodes, history, nearEnd, settings, timecodes, trackPicks } from '../store'
import { isTV } from '../platform'
import { pickSubs, tvSubs } from '../subs'
import { IconArrowBack, IconAudio, IconBack10, IconEpisodes, IconFull, IconFwd10, IconInfo, IconMute, IconNext, IconPause, IconPlay, IconPrev, IconSubs, IconVolume } from '../ui/icons'
import { FilePick } from './filepick'
import { Badges, Button, Modal, noPoster } from '../ui/parts'
import { ErrorView, explain } from '../ui/errors'
import { openTorrServe } from '../torrserve'
import { radio } from '../radio'
import { handOff } from '../handoff'
import { boxAway, creditsFor, playedOut, reallyOver, runtimeOf, type PlayerDone } from '../boxlate'

// The player: starts a release itself (TorrServer add -> peers -> files -> tracks -> buffer) behind an animated
// launch screen, then plays it in <video> — directly when the browser can; an MKV through the browser's own remux
// (mse/: the video and a track it plays copied, a track it has no decoder for decoded and encoded again — all in
// the browser); else remuxed by the server (ffmpeg: video copied, the chosen audio as AAC) when it reaches this
// TorrServer. Our controls: buttons, TorrServer's pieces on the progress bar,
// audio/subtitle menus, info window (I), next episode, position memory. In our Android wrapper — the native player.

// ready: the link to copy (external "copy"); away: the box's player plays it, its result is awaited (the next episode)
type Phase = 'add' | 'meta' | 'tracks' | 'buffer' | 'play' | 'choose' | 'error' | 'ready' | 'away'

// tracks: our Samsung TV app's — the sound and subtitles switched to in that play (shell.ts)

function clock(t: number) {
  if (!isFinite(t) || t < 0) t = 0
  const h = Math.floor(t / 3600)
  const m = Math.floor((t % 3600) / 60)
  const s = Math.floor(t % 60)
  return (h ? h + ':' + String(m).padStart(2, '0') : String(m)) + ':' + String(s).padStart(2, '0')
}

// speedText: a download speed (bytes a second) in bits, as connections are sold: 21 Мбит/с, 850 Кбит/с
const speedText = (b: number) => (b * 8 >= 1e6 ? (b * 8 / 1e6).toFixed(b * 8 >= 1e8 ? 0 : 1) + ' Мбит/с' : Math.round(b * 8 / 1e3) + ' Кбит/с')
const trackers: Record<string, string> = {
  rutracker: 'RuTracker', kinozal: 'Kinozal', rutor: 'RuTor', 'noname-club': 'NNM', tapochek: 'Tapochek',
  teamhd: 'TeamHD', lostfilm: 'LostFilm', megapeer: 'MegaPeer', bitru: 'Bitru', torrserver: 'TorrServer',
}
const langs: Record<string, string> = { rus: 'Русский', eng: 'Английский', ukr: 'Украинский', jpn: 'Японский', kor: 'Корейский', ger: 'Немецкий', fre: 'Французский', spa: 'Испанский', ita: 'Итальянский' }
const trackName = (t: Track) => [langs[t.lang || ''] || t.lang || '', t.title || '', t.forced && !/forced|форс|надпис/i.test(t.title || '') ? 'форсированные' : '']
  .filter(Boolean).join(' · ') || 'Дорожка ' + (t.n + 1)
const trackInfo = (t: Track) => [t.codec && t.codec.toUpperCase(), t.channels ? t.channels + ' кан.' : '', t.profile && /atmos/i.test(t.profile) ? 'Atmos' : ''].filter(Boolean).join(' ')

// the Russian track first: the dubbing (by the studios the release names as "Dub (...)"), then any Russian,
// then the file's default
function pickAudio(list: Track[], releaseTitle: string): number {
  const rus = list.filter((t) => t.lang === 'rus' && !/коммент|comment/i.test(t.title || ''))
  const m = releaseTitle.match(/(?:Dub|Дубляж)[^(\[|]*[(\[|]([^)\]|]+)/i)
  const studios = m ? m[1].split(/[,+]/).map((x) => x.trim().toLowerCase()).filter((x) => x.length > 2) : []
  const byStudio = rus.find((t) => studios.some((st) => (t.title || '').toLowerCase().includes(st)))
  const dub = rus.find((t) => /дубл|dub/i.test(t.title || ''))
  return (byStudio || dub || rus[0] || list.find((t) => t.default) || list[0] || { n: 0 }).n
}

// the original track instead (Settings: audio "orig"): the file's default when it is not Russian, else the first
// non-Russian one
function pickOriginal(list: Track[]): number | undefined {
  const orig = list.find((t) => t.default && t.lang !== 'rus') || list.find((t) => t.lang && t.lang !== 'rus')
  return orig ? orig.n : undefined
}

// avc10: the video is H.264 at 10 bit (High 10, High 4:4:4 — «[10-bit]» BDRips): a TV's chip does not decode it, its
// player only says it could not open the file. By the file's own look (the server's ffprobe), else the release's name
function avc10(video: string | undefined, title: string): boolean {
  if (video) return /^H\.?264|^AVC/i.test(video) && /High 10|4:4:4|10.?bit/i.test(video)
  return /H\.?264|AVC|x264/i.test(title) && /10.?bit/i.test(title)
}

// trackKey: a track as the viewer chose it — the same in the next episode's file even where the order differs
const trackKey = (t: Track) => [t.lang || '', (t.title || '').toLowerCase(), t.forced ? 'f' : ''].join('|')
// chosen: the track picked in this release before — by its key, else at its number when that one is still there
function chosen(list: Track[], p: { key: string; n: number }): Track | undefined {
  return list.find((t) => trackKey(t) === p.key) || list.find((t) => t.n === p.n)
}

// knownTracks: the release's tracks the server keeps (by its hash, else its tracker ref) — one file's, read before;
// another file of the release (a series' episode) has its sound but not its length. No remux on them: that is offered
// only on this TorrServer's own reading
async function knownTracks(hash: string, ref: string | undefined, name: string): Promise<Tracks | null> {
  try {
    const r = await api.probes({ hashes: [hash.toLowerCase()], refs: ref ? [ref] : [] })
    const p = r.hash[hash.toLowerCase()] || (ref ? r.ref[ref] : undefined)
    if (!p || !p.audio || !p.audio.length) return null
    const same = !p.file || fileName(p.file) === fileName(name)
    return { duration: same ? p.duration || 0 : 0, video: p.video, audio: p.audio, subs: p.subs || [], browser: false, remux: false }
  } catch {
    return null
  }
}

// ---- the browser's own remux (mse/) ----

// mseOk: this browser can (a desktop one: the TV and Android apps play the file themselves)
const mseOk = () => typeof window !== 'undefined' && typeof (window as any).MediaSource !== 'undefined' && typeof Worker !== 'undefined'
  && !(window as any).AndroidJS && !isTV
const mkv = (name: string) => /\.(mkv|mk3d|webm)$/i.test(name)
const lang2 = (l: string) => (l || '').toLowerCase().slice(0, 2)

// openMse: the file's head read by the browser's remux; null when it cannot play it (not Matroska, a video codec
// the browser has not, no answer in 30 s)
async function openMse(stream: string, size: number): Promise<MseSession | null> {
  if (!mseOk() || !size) return null
  let s: MseSession | null = null
  try {
    const { MseSession } = await import('../mse/session')
    const { url, init } = streamRequest(stream)
    s = new MseSession(url, init, size)
    await Promise.race([s.open(), new Promise((_, no) => setTimeout(() => no(new Error('timeout')), 30000))])
    if (s.videoOk() && s.head.audio.length) return s
  } catch { /* not for it */ }
  s?.close()
  return null
}

interface MseChoice { n: number; transcode: string }
// mseChoice: the track the browser's remux plays for the one wanted — it itself when the browser plays it (or, chosen
// by the viewer, can decode it); else a playable one of the same language (more channels first); else the wanted
// one decoded and encoded again; else a playable one of another language. null: none at all.
function mseChoice(s: MseSession, want: number, chosenByViewer: boolean): MseChoice | null {
  const list = s.head.audio
  const w = list[want] || list.find((a) => a.default) || list[0]
  if (!w) return null
  if (s.copyable(w.n)) return { n: w.n, transcode: '' }
  const tr = s.transcodable(w.n)
  if (chosenByViewer && tr) return { n: w.n, transcode: tr }
  const copy = list.filter((a) => s.copyable(a.n)).sort((a, b) => b.channels - a.channels)
  const same = copy.find((a) => lang2(a.lang) === lang2(w.lang))
  if (same) return { n: same.n, transcode: '' }
  if (tr) return { n: w.n, transcode: tr }
  if (copy.length) return { n: copy[0].n, transcode: '' }
  const any = list.find((a) => s.transcodable(a.n))
  return any ? { n: any.n, transcode: s.transcodable(any.n) } : null
}

// headTracks: the tracks as the browser's remux read them (no probe from TorrServer: its ffprobe missing)
function headTracks(h: HeadInfo): Tracks {
  const codec = (id: string) => id.replace(/^A_/, '').replace(/\/.*/, '').toLowerCase()
  return {
    duration: h.duration, video: h.video ? h.video.id.replace(/^V_/, '') : undefined, subs: [], browser: false, remux: false,
    audio: h.audio.map((a) => ({ n: a.n, lang: a.lang, title: a.name || undefined, codec: codec(a.id), channels: a.channels, default: a.default })),
  }
}

// byName: a release's files in the order of their names, numbers as numbers (E2 before E10) — the files' window, «next»,
// «previous» and «Серии» alike
const byName = (a: TorrentFile, b: TorrentFile) => (a.path || a.name).localeCompare(b.path || b.name, 'ru', { numeric: true })

function nextFile(files: TorrentFile[], cur: TorrentFile): TorrentFile | undefined {
  const videos = files.filter((f) => f.video)
  if (cur.episode) {
    const s = cur.season || 0
    const same = videos.filter((f) => (f.season || 0) === s && (f.episode || 0) > cur.episode!).sort((a, b) => a.episode! - b.episode!)
    if (same.length) return same[0]
    return videos.filter((f) => (f.season || 0) > s && f.episode).sort((a, b) => a.season! - b.season! || a.episode! - b.episode!)[0]
  }
  const sorted = [...videos].sort(byName)
  const i = sorted.findIndex((f) => f.id === cur.id)
  return i >= 0 ? sorted[i + 1] : undefined
}

// For a box's player (our Android app hands them on, as Lampa's app does): the torrent's subtitle files of a video and
// a series' episodes in order
const subExt = /\.(srt|ass|ssa|vtt)$/i
const fileName = (p: string) => p.replace(/\\/g, '/').split('/').pop() || p
const stem = (p: string) => fileName(p).replace(/\.[^.]+$/, '').toLowerCase()
const episodeIn = (p: string): [number, number] | null => {
  const m = /s(\d{1,2})[ ._-]*e(\d{1,3})/i.exec(p) || /\b(\d{1,2})x(\d{2,3})\b/i.exec(p)
  return m ? [Number(m[1]), Number(m[2])] : null
}

// subsFor: the subtitle files of the video v — named as it is (its name and more: «Film.rus.srt»), else of its episode
// by the name, else every one when the torrent has this video alone
export function subsFor(files: TorrentFile[], v: TorrentFile): TorrentFile[] {
  const subs = files.filter((x) => subExt.test(x.path || x.name))
  if (!subs.length) return []
  const vs = stem(v.path || v.name)
  // the video's name and then a separator or the end («Film.rus.srt», «Film.srt» — not «10.srt» for «1.mkv»)
  let m = subs.filter((x) => {
    const ss = stem(x.path || x.name)
    return ss === vs || (ss.startsWith(vs) && /^[ ._\-\[(]/.test(ss.slice(vs.length)))
  })
  if (!m.length && v.episode) {
    m = subs.filter((x) => {
      const e = episodeIn(x.path || x.name)
      return !!e && e[1] === v.episode && (!v.season || e[0] === v.season)
    })
  }
  if (!m.length && files.filter((x) => x.video).length === 1) m = subs
  return m.slice(0, 30)
}

// subName: a subtitle file as a player lists it — its path past the video's folder, without the extension
// («Subs · Rus · Forced»)
function subName(x: TorrentFile, v: TorrentFile): string {
  const dir = (v.path || '').replace(/\\/g, '/').split('/').slice(0, -1).join('/')
  let p = (x.path || x.name).replace(/\\/g, '/')
  if (dir && p.startsWith(dir + '/')) p = p.slice(dir.length + 1)
  return p.replace(/\.[^.]+$/, '').split('/').filter(Boolean).join(' · ')
}

// episodesOf: the videos in the order «next» walks them (nextFile), the whole list (a film's parts by their paths)
function episodesOf(files: TorrentFile[], v: TorrentFile): TorrentFile[] {
  const videos = files.filter((f) => f.video)
  if (v.episode) return videos.filter((f) => f.episode).sort((a, b) => (a.season || 0) - (b.season || 0) || a.episode! - b.episode!)
  return [...videos].sort(byName)
}

export function Player({ launch }: { launch: Launch }) {
  const { item, release } = launch
  const video = useRef<HTMLVideoElement>(null)
  const [phase, setPhase] = useState<Phase>('add')
  const [error, setError] = useState<unknown>(null) // why the start failed (ui/errors explains it)
  const [hash, setHash] = useState(launch.hash || '')
  const [files, setFiles] = useState<TorrentFile[]>([])
  const [file, setFile] = useState<TorrentFile | null>(null)
  const [choices, setChoices] = useState<TorrentFile[]>([])
  // a series' episode progress (store.ts episodes) — by the file's own season and episode, the launch's for the file
  // started first (its name may carry no number)
  const firstFile = useRef(-1)
  // the first file picked by hand from the files' window (not the one the launch asked for): its number is its place
  const picked = useRef(false)
  // a file with no number in its name (a season's files named only by order: that is when the files are picked from) is
  // the first file's episode moved by how far it stands from it in the release's order — the next one after S2E1 is
  // S2E2, not the launch's S2E1 again
  const epOf = (f: TorrentFile, list: TorrentFile[] = files): [number, number] => {
    const season = f.season || launch.season || 0
    if (f.episode) return [season, f.episode]
    if (item.type !== 'tv') return [season, launch.episode || 0] // a film's parts: no episodes
    const order = list.filter((x) => x.video).sort(byName)
    // picked by hand: a numberless file is the episode its place in the list says (the 5th file — episode 5)
    if (picked.current) {
      const i = order.findIndex((x) => x.id === f.id)
      return [season, i >= 0 ? i + 1 : 0]
    }
    if (f.id === firstFile.current) return [season, launch.episode || 0]
    const first = order.find((x) => x.id === firstFile.current)
    const base = first ? first.episode || launch.episode || 0 : 0
    const step = order.findIndex((x) => x.id === f.id) - order.findIndex((x) => x.id === firstFile.current)
    return [season, first && base && step > 0 ? base + step : 0]
  }
  // creditsAt: where the end credits start in a file (KinoDB's markers, asked for its length), once known
  const creditsAt = useRef<{ hash: string; file: number; at: number } | null>(null)
  const creditsOf = (h: string, f: TorrentFile) => {
    const c = creditsAt.current
    return c && c.hash === h && c.file === f.id ? c.at : undefined
  }
  const epNote = (f: TorrentFile, t: number, d: number, credits?: number) => {
    const [s, e] = epOf(f)
    if (item.type === 'tv' && s && e) episodes.watching(item, s, e, t, d, credits)
  }
  // resumeOf: where the file stopped last time — its resume point, else (another release of the episode, another
  // device's player) how far the episode was watched
  const resumeOf = (h: string, f: TorrentFile): number => {
    const tc = timecodes.get(h, f.id)
    if (tc && tc.t > 30 && tc.t < tc.d - 60) return tc.t
    const [se, ep] = epOf(f)
    const m = item.type === 'tv' && se && ep ? episodes.get(item, se, ep) : undefined
    return m && !m.done && m.t > 30 && (!m.d || m.t < m.d - 60) ? m.t : 0
  }
  const epDone = (f: TorrentFile) => {
    const [s, e] = epOf(f)
    if (item.type === 'tv' && s && e) episodes.done(item, s, e)
  }
  const [direct, setDirect] = useState('') // TorrServer stream URL
  const [tracks, setTracks] = useState<Tracks | null>(null)
  const [remux, setRemux] = useState(false)
  const [audio, setAudio] = useState(0)
  const [offset, setOffset] = useState(0) // remux: the stream starts at this second
  // the browser's own remux: its session, the MediaSource's address, how the sound goes (copied, encoded again)
  const mse = useRef<MseSession | null>(null)
  const [mseSrc, setMseSrc] = useState('')
  const [local, setLocal] = useState<'' | 'copy' | 'transcode'>('')
  const [mseMarks, setMseMarks] = useState<Record<number, string> | null>(null) // per audio track: what the browser does with it
  const [silent, setSilent] = useState('') // an MKV none of whose tracks the browser plays, nor the server remuxes: their codecs
  const [sub, setSub] = useState<Track | null>(null)
  // the subtitle file's address: the server's (shared TorrServer), or a blob made here (this device's own)
  const [subSrc, setSubSrc] = useState('')
  useEffect(() => {
    if (!sub || !sub.file || !hash) {
      setSubSrc('')
      return
    }
    let url = ''
    let alive = true
    torr.subtitles(hash, sub.n, remux ? offset : 0).then((u) => {
      url = u
      if (alive) setSubSrc(u)
    }, () => alive && setSubSrc(''))
    return () => {
      alive = false
      if (url.startsWith('blob:')) URL.revokeObjectURL(url)
    }
  }, [sub, hash, remux, offset])
  const [paused, setPaused] = useState(false)
  const [waiting, setWaiting] = useState(true)
  const [time, setTime] = useState(0) // video.currentTime
  const [vDuration, setVDuration] = useState(0)
  const [lengthOf, setLengthOf] = useState('') // whose length vDuration is (hash:file): the last file's stays till the next one opens
  const [ahead, setAhead] = useState(0)
  const [size, setSize] = useState('')
  const [stat, setStat] = useState<TorrentStat | null>(null)
  const speeds = useRef<number[]>([])
  const [pieces, setPieces] = useState<{ done: [number, number][]; loading: [number, number][] }>({ done: [], loading: [] })
  const [ui, setUi] = useState(true)
  const [controls, setControls] = useState(-1) // focused control button, -1 = seek mode
  const [menu, setMenu] = useState<'' | 'audio' | 'subs' | 'episodes'>('')
  const [info, setInfo] = useState(false)
  const [note, setNote] = useState('')
  const [failed, setFailed] = useState(false)
  const [failInfo, setFailInfo] = useState('')
  const [fastOn, setFastOn] = useState(false) // TorrServer's «быстрый режим чтения» is on: the likely cause (torr.ts fastOff)
  const [disc, setDisc] = useState(false) // a disc's image (.iso): only a box's player or VLC plays it
  const [nexting, setNexting] = useState<number | null>(null)
  const [volume, setVolume] = useState(() => Number(localStorage.getItem('kg_volume') || '1'))
  const [muted, setMuted] = useState(false)
  const [hover, setHover] = useState<{ x: number; t: number } | null>(null) // time under the mouse on the bar
  const hideTimer = useRef(0)
  const tapShows = useRef(false) // this tap (touch) only shows the controls
  const resumeAt = useRef(0)
  // TorrServer's preload before any player starts: its end, its request and the progress watch
  const preloadDone = useRef<(() => void) | null>(null)
  const preloadAbort = useRef<AbortController | null>(null)
  const preloadSeen = useRef({ bytes: 0, at: 0 })
  const [box, setBox] = useState(false) // the box's player takes the stream
  // the file the box's player is playing, while its result is awaited
  const away = useRef<{ hash: string; file: TorrentFile; stream?: string } | null>(null)
  const [readyUrl, setReadyUrl] = useState('') // external "copy": the stream's link, copied by the viewer's tap
  // an external app plays it (a browser's: Infuse, VLC…): which, and the title it gets (its button on an iPhone)
  const [ext, setExt] = useState<{ kind: External; name: string } | null>(null)
  const android = (window as any).AndroidJS
  const prefs = settings.get()
  // the screen is gone (Back during a launch): a launch under way stops at its next step, opens no player and never
  // takes away a screen that is not this one
  const gone = useRef(false)
  const startSeq = useRef(0) // the latest start (start)
  const lastStart = useRef<{ file?: number; hash?: string }>({}) // what the latest start asked for: «Ещё раз» repeats it
  // an external app's wait for the page to hide: dropped when the screen goes or another start begins
  const hideListener = useRef<(() => void) | null>(null)
  const dropHide = () => {
    if (hideListener.current) document.removeEventListener('visibilitychange', hideListener.current)
    hideListener.current = null
  }
  useEffect(() => () => { gone.current = true; dropHide() }, [])
  const leave = () => {
    const t = top()
    if (!gone.current && t.name === 'player' && t.launch === launch) back()
  }

  // the playing file's episode (epOf: a numberless one by its place, not the launch's)
  const season = file ? epOf(file)[0] || undefined : launch.season
  const episode = file ? epOf(file)[1] || undefined : launch.episode
  const where = episode ? `${season ? 'Сезон ' + season + ', ' : ''}серия ${episode}` : ''
  const duration = remux ? (tracks && tracks.duration) || 0 : vDuration
  const position = (remux ? offset : 0) + time
  // where it is exactly now (the state follows the video once a second: a seek counts from the video itself)
  const posNow = () => (remux ? offset : 0) + (video.current ? video.current.currentTime : time)
  const posRef = useRef({ position, duration })
  posRef.current = { position, duration }
  const next = file ? nextFile(files, file) : undefined

  // the intro, recap and end credits (KinoDB): a button to skip the one playing now — OK presses it
  const [marks, setMarks] = useState<Markers>({})
  const durKnown = duration > 0 && (remux || (!!file && lengthOf === hash + ':' + file.id))
  useEffect(() => {
    setMarks({})
    if (!durKnown || (item.type === 'tv' && !episode)) return
    let alive = true
    const h = hash, fid = file ? file.id : -1
    api.markers(item, season, episode, duration).then((m) => {
      if (!alive) return
      setMarks(m)
      creditsAt.current = m.credits && m.credits[0] > 0 ? { hash: h, file: fid, at: m.credits[0] } : null
    }, () => {})
    if (item.type === 'tv' && season) api.warmMarkers([String(item.id) + ':' + (season + 1)]) // the next season's, ahead
    return () => { alive = false }
  }, [item.id, season, episode, durKnown])
  const skip: { label: string; to: number | 'next' } | null = (() => {
    const at = position
    const within = (p?: [number, number]) => !!p && p[1] > p[0] && at >= p[0] && at < p[1] - 1
    if (within(marks.intro)) return { label: 'Пропустить заставку', to: marks.intro![1] }
    if (within(marks.recap)) return { label: 'Пропустить пересказ', to: marks.recap![1] }
    const c = marks.credits
    if (c && c[0] > 0 && at >= c[0] && (!c[1] || at < c[1] - 1) && (next || c[1])) {
      return next ? { label: 'Следующая серия', to: 'next' } : { label: 'Пропустить титры', to: c[1] }
    }
    return null
  })()
  // a TV's remote: Up while the button shows stands on it (lit), OK presses it; Up without it only shows the controls
  const [skipOn, setSkipOn] = useState(false)
  const skipShown = !!skip && nexting === null
  useEffect(() => { if (!skipShown) setSkipOn(false) }, [skipShown])
  function doSkip() {
    if (!skip) return
    if (skip.to === 'next') goNext()
    else seek(skip.to)
  }
  const own = useMemo(() => videoSrc(direct), [direct]) // once a play: a link changed midway would start it over
  const src = !file || !direct ? '' : remux ? api.remuxUrl(hash, file.id, audio, offset, /^HEVC/i.test(tracks?.video || ''), onBackup()) : local ? mseSrc : silent ? '' : own

  // ---- the browser's own remux ----
  function closeMse() {
    mse.current?.close()
    mse.current = null
    setMseSrc('')
    setLocal('')
    setMseMarks(null)
  }
  useEffect(() => () => { mse.current?.close() }, [])
  useEffect(() => { if (mse.current && local) mse.current.bind(video.current) }, [src])
  // playMse: track c from `at` seconds on
  function playMse(s: MseSession, c: MseChoice, at: number) {
    setRemux(false)
    setOffset(0)
    setAudio(c.n)
    setLocal(c.transcode ? 'transcode' : 'copy')
    resumeAt.current = at
    setMseSrc(s.start(c.n, at, c.transcode))
  }
  // mseFailed: the browser's remux broke — the server's remux takes over where it reaches this TorrServer, else the
  // window with the link
  const mseFailRef = useRef<(m: string) => void>(() => {})
  mseFailRef.current = (m: string) => {
    if (!mse.current) return
    const at = posNow()
    closeMse()
    if (tracks && tracks.remux && !android) {
      flash('В браузере не вышло — пересобирает сервер')
      setRemux(true); setOffset(at); setTime(0); setWaiting(true)
      return
    }
    setFailInfo('в браузере, ' + m)
    setFailed(true); setWaiting(false); setPhase('play')
  }
  const slowRef = useRef<(x: number) => void>(() => {})
  slowRef.current = (x: number) => {
    if (local !== 'transcode' || failed || x >= 1.1) return
    setFailInfo(`перекодирование звука в браузере, компьютер не успевает (${x.toFixed(1)}× от скорости воспроизведения)`)
    setFailed(true)
  }
  function watchMse(s: MseSession) {
    s.onError = (m) => mseFailRef.current(m)
    s.onSpeed = (x) => slowRef.current(x)
    const marks: Record<number, string> = {}
    for (const a of s.head.audio) marks[a.n] = s.copyable(a.n) ? '' : s.transcodable(a.n) ? 'перекодирование в браузере' : 'не поддерживается браузером'
    setMseMarks(marks)
  }

  function poke() {
    setUi(true)
    clearTimeout(hideTimer.current)
    hideTimer.current = window.setTimeout(() => { setUi(false); setControls(-1) }, 4000)
  }
  function flash(text: string, ms = 1800) {
    setNote(text)
    window.setTimeout(() => setNote((n) => (n === text ? '' : n)), ms)
  }
  // say: a note that stays long enough to read a sentence
  const say = (text: string) => flash(text, 7000)

  // ---- launching ----
  // preloaded resolves when TorrServer's preload is done: at 95% (from /stat), when its request returns, or after
  // 30 s without new bytes
  function preloaded(h: string, fileId: number): Promise<void> {
    return new Promise((resolve) => {
      preloadSeen.current = { bytes: 0, at: Date.now() }
      preloadAbort.current?.abort() // a preload of an earlier start: TorrServer stops it
      preloadAbort.current = new AbortController()
      const done = () => {
        if (preloadDone.current !== done) return
        preloadDone.current = null
        preloadAbort.current?.abort()
        resolve()
      }
      preloadDone.current = done
      torr.preload(h, fileId, preloadAbort.current.signal).then(done, () => { /* the stat watch decides */ })
    })
  }

  async function start(fileId?: number, knownHash?: string) {
    // a newer start (the next episode, one picked in «Серии» while this one still waits) makes this one stale: it
    // stops at its next step and sets nothing of the other file's
    const run = ++startSeq.current
    lastStart.current = { file: fileId, hash: knownHash }
    const stale = () => gone.current || run !== startSeq.current
    dropHide()
    radio.stop() // a film: the radio stops
    closeMse()
    setSilent('')
    setFailed(false)
    setFastOn(false)
    setError(null)
    // the TorrServe app as «Клиент TorrServer» (set while this page was open, «Повторить»): it plays, not this page
    if (handOff(launch)) {
      leave()
      return
    }
    try {
      let h = knownHash || hash
      if (!h) {
        setPhase('add')
        h = (await torr.add({ link: torrentLink(release), title: item.title + (where ? ' — ' + where : ''), poster: img('w342', item.poster) })).hash
        if (stale()) return
        setHash(h)
      }
      setPhase('meta')
      const p = await torr.play({ hash: h, link: torrentLink(release), title: item.title + (where ? ' — ' + where : ''),
        poster: img('w342', item.poster), season: launch.season, episode: launch.episode, file: fileId,
        fileOf: fileId === launch.file ? launch.fileOf : undefined })
      if (p.hash !== h) setHash(p.hash) // added again
      if (stale()) return
      const f = p.files.find((x) => x.id === p.file)!
      if (firstFile.current < 0) firstFile.current = f.id
      setFiles(p.files)
      setFile(f)
      // the history keeps the release and the file: the card's «Продолжить» starts the same one again
      const remember = (outside = false) => {
        const [es, ee] = epOf(f, p.files) // not the launch's episode for every file (epOf)
        if (item.id) history.add(item, es || undefined, ee || undefined, { release, hash: p.hash, file: f.id, outside })
      }
      const name = item.title + (f.episode ? ' — ' + (f.season ? 'S' + f.season + 'E' + f.episode : 'серия ' + f.episode) : '')
      // a disc's image (a Blu-ray's .iso, a 3D one): a box's player opens it (Zidoo's), a browser and the Samsung TV's
      // player do not — its link, and why, in place of a try that only fails
      const disc = /\.iso$/i.test(f.path || f.name)
      setDisc(disc)
      if (tvShell.has() && prefs.player !== 'inner' && !disc) {
        // our Samsung TV app: the TV's own player (AVPlay) plays it over this screen, which waits under it for where it
        // stopped (like the box's player below)
        remember(true)
        torr.remember(p.hash, f.id, f.name, release.ref)
        setBox(true)
        let saved = 0
        if (prefs.resume) try {
          saved = resumeOf(p.hash, f)
        } catch { /* bad value */ }
        // the tracks chosen in this release before; subtitles never chosen here: as the settings say, by the file's own
        // tracks, read while it preloads (6 s more at most)
        const tv = { ...(trackPicks.get(p.hash) || { tv: undefined }).tv }
        const read = tv.t === undefined && prefs.subs !== 'off' ? torr.tracks(p.hash, f.id).then((t) => t.subs, () => null) : null
        if (prefs.preload) {
          setPhase('buffer')
          await preloaded(p.hash, f.id)
          if (stale()) return
        }
        if (tv.t === undefined) {
          const subs = read && await Promise.race([read, new Promise<null>((ok) => setTimeout(() => ok(null), 6000))])
          if (stale()) return
          const t = tvSubs(subs, prefs.subs)
          if (t !== undefined) tv.t = t
        }
        // the heading as this player's own: the title, then the episode and the file; the poster at a full address
        // (the TV app's page is not the server's)
        const [se0, ep0] = epOf(f, p.files)
        const ep = ep0 || undefined, se = se0 || undefined
        const poster = item.poster ? new URL(img('w185', item.poster), location.href).href : ''
        tvShell.play(p.stream, item.title, saved, p.alt, {
          sub: [ep ? `${se ? 'Сезон ' + se + ', ' : ''}серия ${ep}` : '', f.name].filter(Boolean).join(' · '), poster }, tv)
        away.current = { hash: p.hash, file: f, stream: p.stream }
        setPhase('away')
        return
      }
      if (android && android.openPlayer && prefs.player === 'box') {
        // our Android wrapper: the box's own player (Zidoo's plays MKV, Dolby Vision, Atmos, switches tracks itself).
        // TorrServer preloads first while the logo fills; the player opens at 95% or when it is done.
        remember(true)
        torr.remember(p.hash, f.id, f.name, release.ref)
        setBox(true)
        // where it stopped last time: the box's player starts there (the app hands it on as each player reads it)
        let saved = 0
        if (prefs.resume) try {
          saved = resumeOf(p.hash, f)
        } catch { /* bad value */ }
        // the skip markers, for a player that takes them (mpvNova; the app says so): asked while it preloads, for the
        // file's length when the base knows it; 2 s more at most — no skip button beats a late film
        const [ms, me] = epOf(f, p.files)
        const asked = typeof android.takesMarks === 'function' && android.takesMarks() && (item.type !== 'tv' || me)
          ? knownTracks(p.hash, release.ref, f.name).then((t) => (t && t.duration) || 0)
            .then((d) => api.markers(item, ms || undefined, me || undefined, d).then((m) => skipSegments(m, item.type === 'tv', d)))
            .catch(() => [])
          : null
        if (prefs.preload) {
          setPhase('buffer')
          await preloaded(p.hash, f.id)
          if (stale()) return
        }
        const marks = asked ? await Promise.race([asked, new Promise<[]>((ok) => setTimeout(() => ok([]), 2000))]) : []
        if (stale()) return
        // the subtitle files of this video and the series' episodes, at the same TorrServer (the app hands them to the
        // players that take them)
        const base = p.stream.slice(0, p.stream.lastIndexOf('/stream/'))
        const urlOf = (x: TorrentFile) => base + '/stream/' + encodeURIComponent(x.name) + '?link=' + p.hash + '&index=' + x.id + '&play'
        const subs = subsFor(p.files, f).map((x) => ({ url: urlOf(x), name: subName(x, f) }))
        // the episodes around this one (a long anime: a list of 200 at most, this one always in it)
        const all = episodesOf(p.files, f)
        const at = Math.max(0, all.findIndex((x) => x.id === f.id))
        const eps = all.slice(Math.max(0, at - 99), at + 100)
        const playlist = eps.length > 1 ? eps.map((x) => ({ url: urlOf(x), name: item.title + (x.episode ? ' — ' + (x.season ? 'S' + x.season + 'E' + x.episode : 'серия ' + x.episode) : '') })) : []
        // what this screen waits for, kept should the page be gone by the player's end (boxlate.ts)
        boxAway.set(item, p.hash, f, (eps.length > 1 ? eps : [f]).map((x) => ({ id: x.id, s: x.season || launch.season || 0, e: x.episode || (x.id === f.id ? launch.episode || 0 : 0) })))
        android.openPlayer(p.stream, JSON.stringify({ title: name, position: saved, subs, playlist, marks }))
        // an app that tells when its player closes: this screen waits under it (the next episode, where it stopped)
        if (typeof android.playerResults === 'function' && android.playerResults()) {
          away.current = { hash: p.hash, file: f }
          setPhase('away')
          return
        }
        leave()
        return
      }
      if (!android && prefs.external && prefs.external !== 'none') {
        // a phone's browser: an app of its own plays it (Infuse, VLC…), after the preload as with a box
        remember(true)
        torr.remember(p.hash, f.id, f.name, release.ref)
        setBox(true)
        // Infuse finds the skip markers itself, by a name it can look up
        const extName = (prefs.external === 'infuse' && infuseName(item, ...epOf(f, p.files), f.name)) || name
        setExt({ kind: prefs.external, name: extName })
        if (prefs.preload) {
          setPhase('buffer')
          await preloaded(p.hash, f.id)
          if (stale()) return
        }
        if (prefs.external !== 'copy') {
          // a browser opens another app's link only from the viewer's own tap (Chromium: Chrome, Yandex — a link with
          // no tap behind it is dropped) or asks first (Safari: «Открыть в …?»): it is tried at once, and this screen
          // stays with a button for it (leaving at once took Safari's question away: the screen blinked). The app
          // opened (the page hidden): this screen goes
          setReadyUrl(p.stream)
          setPhase('ready')
          const onHide = () => {
            if (!document.hidden) return
            dropHide()
            if (!stale()) leave()
          }
          hideListener.current = onHide
          document.addEventListener('visibilitychange', onHide)
          openExternal(prefs.external, p.stream, extName)
          return
        }
        // "copy": the link with a button — a clipboard write takes the viewer's own tap
        setReadyUrl(p.stream)
        setPhase('ready')
        return
      }
      if (disc) {
        remember(true)
        setReadyUrl(p.stream)
        setPhase('ready')
        return
      }
      setPhase('tracks')
      // what's inside decides how to play: as is, or remuxed with the Russian track
      // the release's tracks already known on the server (read before, here or by the master), asked meanwhile: when
      // this TorrServer's ffprobe does not answer (none in a box's build, the head not in yet), they are the list
      const known = knownTracks(p.hash, release.ref, f.name)
      const t = await Promise.race([
        torr.tracks(p.hash, f.id, { ref: release.ref, name: f.name }).catch(() => null),
        new Promise<null>((r) => setTimeout(() => r(null), 25000)),
      ]) || await known
      if (stale()) return
      const canRemux = !!t && t.remux && !android
      // the order: as it is (the browser plays the file and its default track is the one wanted) → the browser's own
      // remux (an MKV: copied, or the sound encoded again in the browser) → the server's remux (when it reaches this
      // TorrServer) → as it is anyway (the window with the link when it fails). Settings «Пересборка звука»:
      // «Всегда» — the server's first; «Выключена» — as it is only.
      // what the viewer chose in this release before (an earlier episode) over the settings' choice
      const pick = trackPicks.get(p.hash)
      const wanted = (x: Tracks | null) => {
        const picked = x && pick && pick.a ? chosen(x.audio, pick.a) : undefined
        const n = picked ? picked.n : x ? (prefs.audio === 'orig' ? pickOriginal(x.audio) ?? pickAudio(x.audio, release.title) : pickAudio(x.audio, release.title)) : 0
        return { picked, n }
      }
      const defOf = (x: Tracks | null) => (x ? x.audio.find((y) => y.default) || x.audio[0] : undefined)
      let tt = t
      let w = wanted(t)
      const asIs = !!t && t.browser && (!defOf(t) || w.n === defOf(t)!.n)
      let ses: MseSession | null = null
      if (prefs.browserAudio !== 'direct' && !(canRemux && prefs.browserAudio === 'remux') && mkv(f.name) && !asIs) {
        ses = await openMse(p.stream, f.size)
        if (stale()) { ses?.close(); return }
        if (ses && !tt) {
          tt = headTracks(ses.head)
          w = wanted(tt)
        }
      }
      setTracks(tt)
      const pickedA = w.picked, a = w.n
      setAudio(a)
      const choice = ses ? mseChoice(ses, a, !!pickedA) : null
      let mute = ''
      if (ses && !choice) {
        // the browser plays the video but none of the sound: as it is, a picture without sound (Chrome says nothing)
        mute = [...new Set(ses.head.audio.map((x) => x.id.replace(/^A_/, '').replace(/\/.*/, '')))].join(', ')
        ses.close()
        ses = null
      }
      const useRemux = canRemux && !ses && (prefs.browserAudio === 'remux' || (prefs.browserAudio === 'auto' && !t!.browser))
      // a track other than the file's default, chosen before: the remux plays it, as when it was switched to
      const def = defOf(tt)
      const remuxing = useRemux || (!ses && canRemux && !!pickedA && !!def && pickedA.n !== def.n)
      setRemux(remuxing)
      if (ses && choice) {
        mse.current = ses
        watchMse(ses)
        setAudio(choice.n)
        setLocal(choice.transcode ? 'transcode' : 'copy')
        if (choice.n !== a && tt) {
          const w = tt.audio.find((x) => x.n === a), g = tt.audio.find((x) => x.n === choice.n)
          if (w && g) window.setTimeout(() => say(`«${trackName(w)}» (${trackInfo(w)}) браузер не воспроизводит — играет «${trackName(g)}»`), 2500)
        }
      }
      if (tt) {
        const ps = pick ? pick.s : undefined
        setSub(ps === null ? null : ps ? chosen(tt.subs.filter((x) => x.file === ps.file), ps) || pickSubs(tt.subs, prefs.subs) : pickSubs(tt.subs, prefs.subs))
      }
      let saved = 0
      if (prefs.resume) try {
        saved = resumeOf(p.hash, f)
      } catch { /* bad value */ }
      resumeAt.current = remuxing ? 0 : saved
      setOffset(remuxing ? saved : 0)
      if (saved) flash('Продолжаю с ' + clock(saved))
      setTime(0)
      setPhase('buffer')
      setWaiting(true)
      if (prefs.preload) await preloaded(p.hash, f.id)
      if (stale()) return
      if (ses && choice && mse.current === ses) playMse(ses, choice, saved)
      setDirect(p.stream)
      remember()
      if (mute && !remuxing) {
        // the window with the link at once (VLC plays it)
        setSilent(mute)
        setFailInfo('звук ' + mute + ': ни одну дорожку браузер не воспроизводит и не может перекодировать')
        setFailed(true); setWaiting(false); setPhase('play')
      }
    } catch (e) {
      if (stale()) return
      const err = e as ApiError
      if (err.status === 404 && err.body && err.body.files) {
        // in the order of their names (a season's episodes one after another), numbers as numbers
        setChoices((err.body.files as TorrentFile[]).filter((f) => f.video)
          .sort(byName))
        if (err.body.hash) setHash(err.body.hash)
        setPhase('choose')
        return
      }
      setError(e)
      setPhase('error')
    }
  }

  useEffect(() => {
    start(launch.file)
  }, [])

  async function goNext() {
    if (next) await playFile(next.id)
  }
  // playFile: another file of the release (the next episode, one picked in «Серии»); the one playing keeps its point
  async function playFile(id: number) {
    setNexting(null)
    closeMse()
    setDirect('')
    setTracks(null)
    speeds.current = []
    await start(id, hash)
  }

  // ---- live numbers ----
  useEffect(() => {
    // none while the files are picked from: nothing shows them, and each answer drew the list again (a box felt it)
    if (!hash || phase === 'choose') return
    let stop = false
    const load = () => torr.stat(hash).then((s) => {
      if (stop) return
      setStat(s)
      speeds.current = [...speeds.current.slice(-39), s.speed]
    }, () => {})
    load()
    if (phase === 'away') return () => { stop = true } // the box's player plays: nothing to show meanwhile
    const t = setInterval(load, phase === 'play' ? 2000 : 1000)
    return () => { stop = true; clearInterval(t) }
  }, [hash, phase === 'play', phase === 'away', phase === 'choose'])

  // the preload's watch: done at 95%; 30 s without new bytes — go on anyway
  useEffect(() => {
    if (!preloadDone.current || !stat) return
    if (stat.preloaded > preloadSeen.current.bytes) preloadSeen.current = { bytes: stat.preloaded, at: Date.now() }
    if ((stat.preload_size > 0 && stat.preloaded / stat.preload_size >= 0.95) || Date.now() - preloadSeen.current.at > 30000) preloadDone.current()
  }, [stat])
  useEffect(() => () => preloadAbort.current?.abort(), [])

  useEffect(() => {
    if (!hash || !file) return
    let stop = false
    const load = () => torr.pieces(hash, file.id).then((p) => !stop && setPieces(p), () => {})
    load()
    const t = setInterval(load, 3000)
    return () => { stop = true; clearInterval(t) }
  }, [hash, file && file.id])

  // ---- position memory ----
  useEffect(() => {
    if (!hash || !file) return
    const save = () => {
      const { position, duration } = posRef.current
      if (position > 10 && duration) {
        timecodes.set(hash, file.id, position, duration)
        epNote(file, position, duration, creditsOf(hash, file))
      }
    }
    const t = setInterval(save, 5000)
    return () => {
      clearInterval(t)
      save()
      // left in the end credits or the last minutes: watched through, as if it played out (no resume point there)
      const { position, duration } = posRef.current
      if (nearEnd(position, duration, creditsOf(hash, file))) {
        timecodes.remove(hash, file.id)
        epDone(file)
        if (item.id) history.finished(item)
        window.dispatchEvent(new Event('kg-seen'))
      }
    }
  }, [hash, file && file.id])

  // ---- volume (desktop; on a TV the remote does it) ----
  useEffect(() => {
    const v = video.current
    if (v) {
      v.volume = volume
      v.muted = muted
    }
    localStorage.setItem('kg_volume', String(volume))
  }, [volume, muted, src])

  // ---- keys ----
  const buttons = useRef<HTMLElement[]>([])
  // the remux's quiet restarts after a broken stream (onError): how many in a row, and where the last one was
  const glitch = useRef({ n: 0, at: 0 })
  if (glitch.current.n && position > glitch.current.at + 30) glitch.current = { n: 0, at: 0 } // half a minute fine: again two
  function seek(to: number) {
    to = Math.max(0, duration ? Math.min(duration - 1, to) : to)
    if (remux) {
      setOffset(to)
      setTime(0)
      setWaiting(true)
    } else if (video.current) video.current.currentTime = to
  }
  // fastRetry: TorrServer's «быстрый режим чтения» off, the video again from where it broke
  async function fastRetry() {
    try {
      await torr.fastReadOff()
    } catch (e) {
      flash('Не удалось выключить: ' + String((e as Error).message || e))
      return
    }
    const at = posNow()
    setFailed(false)
    setFastOn(false)
    setWaiting(true)
    if (remux) seek(at + 1) // a new remux from there (the same offset would not start one)
    else if (local && mse.current) playMse(mse.current, { n: audio, transcode: local === 'transcode' ? mse.current.transcodable(audio) : '' }, at)
    else if (video.current) {
      resumeAt.current = at
      video.current.load()
    }
  }
  function toggle() {
    const v = video.current
    if (v) v.paused ? v.play() : v.pause()
  }
  useEffect(() => {
    const offBack = pushBack(() => {
      if (menu) { setMenu(''); return true }
      if (nexting !== null) { stopNext(); return true } // the countdown stops, the player stays (the box's: back to the card)
      if (info) { setInfo(false); return true }
      // the controls on the screen: Back hides them; with them hidden it leaves the film
      // only while it plays and they are up of themselves (paused, they stay: Back leaves at once)
      if (phase === 'play' && (controls >= 0 || (ui && !paused))) { setControls(-1); setUi(false); clearTimeout(hideTimer.current); return true }
      video.current?.pause()
      return false
    })
    const keys = (e: KeyboardEvent) => {
      if (document.querySelector('.modal') || isBackKey(e)) return // Back: its handler above (it hides the controls)
      if (phase === 'choose' || menu === 'episodes') return // the files' list: the arrows are the screen's (nav.ts)
      poke()
      const step = (d: number) => {
        e.preventDefault()
        seek(posNow() + d)
        flash((d > 0 ? '+' : '−') + clock(Math.abs(d)))
      }
      if (controls >= 0) {
        // the control row: ← → between buttons, Enter presses, ↑ back to seeking
        const list = buttons.current.filter(Boolean)
        if (e.key === 'ArrowLeft') { e.preventDefault(); setControls(Math.max(0, controls - 1)) }
        else if (e.key === 'ArrowRight') { e.preventDefault(); setControls(Math.min(list.length - 1, controls + 1)) }
        else if (e.key === 'ArrowUp') { e.preventDefault(); setControls(-1) }
        else if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); list[controls]?.click() }
        return
      }
      if (skipShown && e.key === 'ArrowUp') { e.preventDefault(); setSkipOn(true); return } // onto the skip button
      if (skipOn && e.key !== 'Enter') setSkipOn(false) // off it: the key does its own
      if (e.key === 'Enter' && skip) { e.preventDefault(); setSkipOn(false); doSkip() } // the skip button showing: OK presses it
      else if (e.key === ' ' || e.key === 'Enter') { e.preventDefault(); toggle() }
      else if (e.key === 'ArrowRight') step(prefs.rewind)
      else if (e.key === 'ArrowLeft') step(-prefs.rewind)
      else if (e.key === 'ArrowUp') e.preventDefault() // the controls come up (poke above); no seek: a minute jumped by mistake
      else if (e.key === 'ArrowDown') { e.preventDefault(); setControls(0) }
      else if (/^[nт]$/i.test(e.key)) goNext()
      else if (/^[iш]$/i.test(e.key)) setInfo((x) => !x)
      else if (/^[aф]$/i.test(e.key)) setMenu('audio')
      else if (/^[sы]$/i.test(e.key)) setMenu('subs')
      else if (/^[eу]$/i.test(e.key) && several) setMenu('episodes')
      else if (/^[fа]$/i.test(e.key)) { e.preventDefault(); fullscreen() }
      else if (/^[mь]$/i.test(e.key)) setMuted((x) => !x)
    }
    document.addEventListener('keydown', keys)
    return () => { document.removeEventListener('keydown', keys); offBack() }
  })
  useEffect(() => { poke(); return () => clearTimeout(hideTimer.current) }, [])

  function fullscreen() {
    // an iPhone: no full screen for a page — the video itself goes full screen in the system's player
    const v = video.current as any
    if (typeof document.documentElement.requestFullscreen !== 'function') {
      if (v && typeof v.webkitEnterFullscreen === 'function') v.webkitEnterFullscreen()
      return
    }
    document.fullscreenElement ? document.exitFullscreen() : document.documentElement.requestFullscreen().catch(() => {})
  }

  // ---- video events ----
  function onMeta() {
    const v = video.current
    if (!v) return // gone: another file starts (its last event came after)
    setVDuration(v.duration)
    setLengthOf(file ? hash + ':' + file.id : '')
    setSize(v.videoWidth ? `${v.videoWidth}×${v.videoHeight}` : '')
    if (resumeAt.current) {
      v.currentTime = resumeAt.current
      resumeAt.current = 0
    }
  }
  // the time and what is buffered ahead, as whole seconds: the screen draws again once a second, not at every
  // timeupdate and progress event (a TV box redrew the whole player four times a second)
  function onTime() {
    const v = video.current
    if (!v) return
    setTime((t) => (Math.floor(t) === Math.floor(v.currentTime) ? t : v.currentTime))
    let a = 0
    for (let i = 0; i < v.buffered.length; i++) {
      if (v.currentTime >= v.buffered.start(i) - 1 && v.currentTime <= v.buffered.end(i)) a = v.buffered.end(i) - v.currentTime
    }
    setAhead((x) => (Math.round(x) === Math.round(a) ? x : a))
  }
  function onPlaying() {
    setWaiting(false)
    setPhase('play')
  }
  // boxDone: the box's player closed. Played to the end — the player says so, or stopped in the last minutes, or (a
  // player that says nothing, as Zidoo's) was open for 90% of the video's length: the episode is watched and the next
  // one starts after the countdown, in the box's player again; else where it stopped is kept for «Продолжить»
  const doneRef = useRef<(r: PlayerDone) => void>(() => {})
  doneRef.current = async (r: PlayerDone) => {
    const a = away.current
    if (!a || gone.current) return
    away.current = null
    boxAway.clear()
    // the sound or subtitles switched in the TV's player: the next file of this release starts with them
    if (r.tracks && (r.tracks.a !== undefined || r.tracks.t !== undefined)) trackPicks.set(a.hash, { tv: r.tracks })
    // the TV's player failed: why, in words (its own error says little), on this screen with its «again»
    if (r.end === 'error' && a.stream) {
      setPhase('buffer')
      let why = await streamCheck(a.stream, r.error || 'ошибка')
      // TorrServer gives the file and the player refused it: a video the TV cannot decode, said as such (the file's
      // look, read before or now — 8 s at most, else the release's name alone)
      if (/отвечает, а плеер/.test(why)) {
        const t = await Promise.race([torr.tracks(a.hash, a.file.id).catch(() => null), new Promise<null>((ok) => setTimeout(() => ok(null), 8000))])
        if (avc10(t && t.video ? t.video : undefined, release.title))
          why = 'Телевизор не умеет воспроизводить H.264 в 10 бит — так сжато видео этой раздачи. Выберите другую: с обычным H.264, HEVC или Remux'
      }
      const fast = await torr.fastRead()
      if (gone.current) return
      setBox(false)
      // TorrServer's «быстрый режим чтения» on (the viewer turned it on again): said, with a way to turn it off
      setError(fast ? Object.assign(new Error(why + '. В TorrServer включён быстрый режим чтения: после перемотки он отдаёт пустые куски, и видео ломается'), { fastRead: true }) : new Error(why))
      setPhase('error')
      return
    }
    // the box's player went on along the episodes (MX with the list): the one it stopped on is this result's, those
    // it played through on the way are watched, and «Продолжить» points at it
    let cur = a.file
    const at = r.url ? /[?&]index=(\d+)/.exec(r.url) : null
    if (at && Number(at[1]) !== a.file.id) {
      const nf = files.find((x) => x.id === Number(at[1]))
      if (nf) {
        // only those before it, when it went forward («previous» in the player: none are watched by that)
        const order = episodesOf(files, a.file)
        const from = order.findIndex((x) => x.id === a.file.id), to = order.findIndex((x) => x.id === nf.id)
        if (from >= 0 && to > from) for (const x of order.slice(from, to)) { timecodes.remove(a.hash, x.id); epDone(x) }
        cur = nf
        setFile(nf)
        const [ns, ne] = epOf(nf)
        if (item.id) history.add(item, ns || undefined, ne || undefined, { release, hash: a.hash, file: nf.id, outside: true })
      }
    }
    const nx = nextFile(files, cur)
    // «Следующая серия» pressed in the TV's player (its credits): this one is watched, the next starts at once
    if (r.end === 'next') {
      timecodes.remove(a.hash, cur.id)
      epDone(cur)
      if (item.id) history.finished(item)
      if (nx) goNext()
      else leave()
      return
    }
    let d = r.duration || 0
    if (!d) {
      d = await Promise.race([
        torr.tracks(a.hash, cur.id).then((t) => t.duration || 0, () => 0),
        new Promise<number>((res) => setTimeout(() => res(0), 10000)),
      ])
    }
    if (gone.current) return
    const pos = r.position || 0
    // a player of the box's: nobody asked for its markers on the way (our TV app's length did)
    const credits = creditsOf(a.hash, cur) ?? await creditsFor(item, ...epOf(cur), pos, d)
    if (gone.current) return
    const ended = playedOut(r, d, credits, runtimeOf(item))
    if (!ended) {
      const len = d || runtimeOf(item) || 0 // the card's runtime when the file's length is not known: the resume point kept
      if (pos > 30 && len > pos) {
        timecodes.set(a.hash, cur.id, pos, len)
        epNote(cur, pos, len, credits)
      }
      leave()
      return
    }
    timecodes.remove(a.hash, cur.id)
    epDone(cur)
    if (item.id) history.finished(item)
    if (nx && reallyOver(r, d, credits)) afterEnd()
    else leave()
  }
  // lengthRef: our Samsung TV app's player has the video open and says its length — the markers for it go back to it,
  // and it shows the skip button itself (this screen is hidden under it meanwhile)
  const lengthRef = useRef<(d: number) => void>(() => {})
  lengthRef.current = (d: number) => {
    const a = away.current
    if (!a || gone.current || !(d > 0)) return
    const [s0, ep0] = epOf(a.file)
    const s = s0 || undefined, ep = ep0 || undefined
    if (item.type === 'tv' && !ep) return
    api.markers(item, s, ep, d).then((m) => {
      if (away.current !== a) return
      tvShell.marks(m, !!next)
      if (m.credits && m.credits[0] > 0) creditsAt.current = { hash: a.hash, file: a.file.id, at: m.credits[0] }
    }, () => {})
    // the file's tracks in words (the server's look into it): the TV's player knows only numbers for subtitles
    torr.tracks(a.hash, a.file.id).then((t) => {
      if (away.current !== a) return
      const named = (x: Track) => ({ name: trackName(x), codec: x.codec || '' })
      tvShell.tracks(t.audio.map(named), t.subs.filter((x) => !x.file).map(named))
    }, () => {})
  }
  useEffect(() => {
    const w = window as any
    w.kgPlayerDone = (r: PlayerDone) => doneRef.current(r)
    w.kgPlayerLength = (d: number) => lengthRef.current(d)
    return () => {
      if (w.kgPlayerDone) delete w.kgPlayerDone
      if (w.kgPlayerLength) delete w.kgPlayerLength
    }
  }, [])
  // no next episode after all: the box's countdown ends at the card
  const stopNext = () => {
    setNexting(null)
    if (box) setTimeout(leave, 0)
  }

  function onEnded() {
    if (hash && file) timecodes.remove(hash, file.id)
    if (file) epDone(file)
    if (item.id) history.finished(item) // the card offers the next episode then
    if (next) afterEnd()
  }
  // afterEnd: an episode played to its end, a next one there — as Settings → «После серии» says: the next after a
  // countdown (cancelled from its window), at once, or the player closes
  function afterEnd() {
    const how = settings.get().afterEpisode || 'next'
    if (how === 'now') goNext()
    else if (how === 'stop') leave()
    else setNexting(10)
  }
  useEffect(() => {
    if (nexting === null) return
    if (nexting <= 0) { goNext(); return }
    const t = setTimeout(() => setNexting(nexting - 1), 1000)
    return () => clearTimeout(t)
  }, [nexting])

  function onBar(e: MouseEvent) {
    const r = (e.currentTarget as HTMLElement).getBoundingClientRect()
    if (duration) seek(((e.clientX - r.left) / r.width) * duration)
  }

  // ---- launch progress ----
  const peers = stat ? stat.peers : 0
  const preload = stat && stat.preload_size > 0 ? stat.preloaded / stat.preload_size : 0
  const progress = phase === 'add' ? 0.03
    : phase === 'meta' ? 0.05 + Math.min(peers, 20) / 20 * 0.1
      : phase === 'tracks' ? 0.18
        : phase === 'buffer' ? 0.2 + 0.8 * Math.min(1, Math.max(preload, ahead / 6))
          : 1
  const launching = phase !== 'play'
  const pct = (x: number) => Math.max(0, Math.min(100, x * 100)) + '%'
  const now = new Date()
  const hm = String(now.getHours()).padStart(2, '0') + ':' + String(now.getMinutes()).padStart(2, '0')
  const bitrate = duration && file && file.size ? (file.size * 8 / duration / 1e6).toFixed(1) + ' Мбит/с' : ''

  // «Серии»: the release's videos to pick from (a season, a film's parts)
  // the same list while the file is the same: «Серии» over the video is not drawn again at each second of it
  const episodeList = useMemo(() => (file ? episodesOf(files, file) : []), [files, file])
  const order = episodeList
  const several = order.length > 1
  // «Предыдущая серия»: the one before in the same order «next» walks (none on the first)
  const prev = file ? order[order.findIndex((f) => f.id === file.id) - 1] : undefined
  const controlButtons: { title: string; icon: ComponentChildren; onClick: () => void }[] = [
    { title: paused ? 'Смотреть' : 'Пауза', icon: paused ? <IconPlay /> : <IconPause />, onClick: toggle },
    { title: '−10 с', icon: <IconBack10 />, onClick: () => seek(posNow() - 10) },
    { title: '+10 с', icon: <IconFwd10 />, onClick: () => seek(posNow() + 10) },
    ...(prev ? [{ title: 'Предыдущая серия', icon: <IconPrev />, onClick: () => playFile(prev.id) }] : []),
    ...(next ? [{ title: 'Следующая серия', icon: <IconNext />, onClick: goNext }] : []),
    ...(several ? [{ title: 'Серии', icon: <IconEpisodes />, onClick: () => { setControls(-1); setMenu('episodes') } }] : []),
    { title: 'Аудио', icon: <IconAudio />, onClick: () => setMenu('audio') },
    { title: 'Субтитры', icon: <IconSubs />, onClick: () => setMenu('subs') },
    { title: 'Информация', icon: <IconInfo />, onClick: () => setInfo((x) => !x) },
    ...(isTV ? [] : [
      { title: muted ? 'Включить звук' : 'Выключить звук', icon: muted || volume === 0 ? <IconMute /> : <IconVolume />, onClick: () => setMuted((x) => !x) },
      { title: 'Во весь экран', icon: <IconFull />, onClick: fullscreen },
    ]),
  ]
  const curAudio = tracks ? tracks.audio.find((t) => t.n === audio) : undefined
  // the audio track switches by the browser's own remux or the server's, and only in a browser (the app's WebView
  // plays the file's default track; the box's player switches its own)
  const serverSwitch = !!tracks && tracks.remux && !android
  const canSwitch = serverSwitch || !!mseMarks
  const shown = ui || paused || controls >= 0

  return (
    <div class={'player' + (shown ? ' player--ui' : '') + (launching ? ' player--launching' : '')} onMouseMove={poke}
      onWheel={isTV ? undefined : (e) => {
        // the mouse wheel: volume (the computer view; on a TV the remote does it)
        e.preventDefault()
        const next = Math.round(Math.min(1, Math.max(0, (muted ? 0 : volume) - Math.sign(e.deltaY) * 0.05)) * 100) / 100
        setVolume(next)
        setMuted(false)
        flash('Громкость ' + Math.round(next * 100) + '%')
      }}>
      {src ? (
        // a touch screen: a tap on hidden controls only shows them, a tap while they show plays or pauses (taken at
        // the touch's start: the mouse events a tap brings show the controls before the click comes)
        <video ref={video} key={src} src={src} poster={noPoster} autoPlay preload="auto" onDblClick={isTV ? undefined : fullscreen}
          onPointerDown={(e) => { tapShows.current = e.pointerType === 'touch' && !shown }}
          onClick={() => { if (tapShows.current) { tapShows.current = false; poke() } else toggle() }}
          onLoadedMetadata={onMeta} onTimeUpdate={onTime} onProgress={onTime}
          onPlay={() => setPaused(false)} onPause={() => setPaused(true)}
          onWaiting={() => setWaiting(true)} onPlaying={onPlaying} onEnded={onEnded}
          onError={() => {
            const err = video.current && video.current.error
            if (local && mse.current) return mseFailRef.current(err ? err.message || 'код ' + err.code : 'сбой')
            // the remux broken midway (TorrServer handed bytes not there yet, right after a seek): started again a
            // little further on, twice, before the error shows
            if (remux && err && err.code >= 2 && glitch.current.n < 2) {
              const at = posNow()
              glitch.current = { n: glitch.current.n + 1, at }
              flash('Сбой потока, продолжаю…')
              seek(at + 2)
              return
            }
            const codes = ['', 'прервано', 'сеть', 'декодирование', 'формат не поддерживается']
            setFailInfo((remux ? 'пересборка, ' : 'напрямую, ') + (err ? codes[err.code] || 'код ' + err.code : '') + (err && err.message ? ' — ' + err.message : ''))
            setFailed(true); setWaiting(false); setPhase('play')
            torr.fastRead().then(setFastOn)
          }}>
          {sub && sub.file && hash && subSrc ? <track kind="subtitles" src={subSrc} srcLang={sub.lang || 'ru'} label={trackName(sub)} default /> : null}
        </video>
      ) : null}

      {launching ? (
        <Launcher item={item} release={release} where={where} phase={phase} progress={progress} stat={stat}
          speeds={speeds.current} error={error} choices={choices} remux={remux} local={local} audio={curAudio} box={box} ext={ext} readyUrl={readyUrl} disc={disc}
          hash={hash} season={launch.season} onChoose={(id) => { picked.current = true; start(id) }} onRetry={() => start(lastStart.current.file ?? launch.file, lastStart.current.hash)} onLeave={leave} />
      ) : null}

      <div class="player__top">
        {/* with a mouse or a finger: the way out (the remote has Back) */}
        <button class="backbtn" title="Назад" onClick={leave}><IconArrowBack /></button>
        {item.poster ? <img class="player__poster" src={img('w185', item.poster)} alt="" /> : null}
        <div class="player__heading">
          <div class="player__title">{item.title}</div>
          <div class="player__sub">{[where, file && file.name].filter(Boolean).join(' · ')}</div>
          <Badges list={release.badges} />
        </div>
        <div class="player__clock">{hm}</div>
      </div>

      {info ? (
        <div class="player__info">
          <div class="player__info-title">Информация</div>
          <table><tbody>
            <tr><td>Пиры</td><td><span class={'dot dot--' + (peers ? 'ok' : 'warn')} /> {stat ? `${stat.peers} из ${stat.total_peers}, сидов ${stat.seeders}` : '…'}</td></tr>
            <tr><td>Загрузка</td><td>{stat ? '▼ ' + speedText(stat.speed) + (stat.upload ? ' · ▲ ' + speedText(stat.upload) : '') : '…'}</td></tr>
            <tr><td>Буфер</td><td>{Math.round(ahead)} с впереди{stat && stat.preload_size ? ` · кеш ${sizeText(stat.preloaded)} из ${sizeText(stat.preload_size)}` : ''}</td></tr>
            <tr><td>Видео</td><td>{[tracks && tracks.video, size, bitrate].filter(Boolean).join(' · ') || '…'}</td></tr>
            <tr><td>Аудио</td><td>{curAudio ? trackName(curAudio) + ' · ' + trackInfo(curAudio) : '…'}{remux ? ' → AAC (пересборка)' : local === 'transcode' ? ' → перекодировано в браузере' : local === 'copy' ? ' · собрано в браузере' : ''}</td></tr>
            <tr><td>Файл</td><td>{file ? file.name + ' · ' + sizeText(file.size) : '…'}</td></tr>
            <tr><td>Раздача</td><td>{trackers[release.source] || release.source}{stat && stat.size ? ' · ' + sizeText(stat.size) : ''}</td></tr>
          </tbody></table>
          <div class="player__info-release">{release.title}</div>
        </div>
      ) : null}

      {!launching && waiting && !failed ? (
        <div class="player__center">
          <div class="spinner__ring player__ring" />
          <div class="player__buffering">Буферизация{stat ? <span class="muted"> · ▼ {speedText(stat.speed)} · {stat.peers} пиров</span> : null}</div>
        </div>
      ) : !launching && paused && !failed ? <div class="player__center player__bigicon"><IconPause /></div> : null}

      {note ? <div class="player__note">{note}</div> : null}

      {skip && nexting === null ? (
        <button class={'player__skip' + (skipOn ? ' player__skip--on' : '')} onClick={doSkip}>{skip.label}{isTV ? <span class="muted"> · OK</span> : null}</button>
      ) : null}

      {nexting !== null && next ? (
        // a window: the remote moves between its buttons (the player's arrows and OK yield to it); Back cancels
        <Modal title={'Следующая серия через ' + nexting + ' с'} onClose={stopNext}>
          <div>{next.episode ? (next.season ? 'Сезон ' + next.season + ', серия ' : 'Серия ') + next.episode : next.name}</div>
          <div class="player__actions">
            <Button primary autofocus onClick={goNext}>Смотреть сейчас</Button>
            <Button onClick={stopNext}>Отмена</Button>
          </div>
        </Modal>
      ) : null}

      <div class="player__bottom">
        <div class="player__bar" onClick={onBar}
          onMouseMove={(e) => {
            const r = (e.currentTarget as HTMLElement).getBoundingClientRect()
            if (duration) setHover({ x: e.clientX - r.left, t: ((e.clientX - r.left) / r.width) * duration })
          }}
          onMouseLeave={() => setHover(null)}>
          {hover ? <div class="player__hover" style={{ left: hover.x + 'px' }}>{clock(hover.t)}</div> : null}
          {pieces.done.map(([a, b], i) => <div key={'d' + i} class="player__piece" style={{ left: pct(a), width: pct(b - a) }} />)}
          {pieces.loading.map(([a, b], i) => <div key={'l' + i} class="player__piece player__piece--loading" style={{ left: pct(a), width: pct(b - a) }} />)}
          <div class="player__played" style={{ width: pct(duration ? position / duration : 0) }} />
          <div class="player__knob" style={{ left: pct(duration ? position / duration : 0) }} />
        </div>
        <div class="player__times">
          <span>{clock(position)}</span>
          <span class="muted">{duration ? '−' + clock(duration - position) + ' · ' + clock(duration) : ''}</span>
        </div>
        <div class="player__controls">
          {controlButtons.map((b, i) => (
            <button key={b.title} ref={(el) => { if (el) buttons.current[i] = el }} title={b.title}
              class={'pbtn' + (controls === i ? ' focused' : '')} onClick={() => { b.onClick(); poke() }}>
              {b.icon}
              {controls === i ? <span class="pbtn__label">{b.title}</span> : null}
            </button>
          ))}
          {isTV ? null : (
            <input class="player__volume" type="range" min="0" max="1" step="0.05" value={muted ? 0 : volume}
              onInput={(e) => { setVolume(Number((e.target as HTMLInputElement).value)); setMuted(false) }} />
          )}
          <span class="player__track muted">{curAudio ? trackName(curAudio) : ''}{sub ? ' · субтитры: ' + trackName(sub) : ''}</span>
        </div>
      </div>

      {menu === 'episodes' && file ? (
        <div class="player__episodes">
          <FilePick item={item} hash={hash} files={episodeList} season={launch.season} current={file.id}
            from={trackers[release.source] || release.source} onChoose={(id) => { setMenu(''); if (id !== file.id) playFile(id) }} />
        </div>
      ) : null}
      {menu === 'audio' ? (
        <Modal title="Аудиодорожка" onClose={() => setMenu('')}>
          {tracks && tracks.audio.length ? tracks.audio.map((t) => (
            <button key={t.n} class={'file' + (t.n === audio ? ' file--on' : '') + (canSwitch || t.n === audio ? '' : ' file--off')} data-f tabIndex={-1}
              data-autofocus={t.n === audio ? '' : undefined}
              onClick={() => {
                if (t.n === audio) return setMenu('')
                if (!canSwitch) return flash(android ? 'Дорожки переключает плеер приставки' : 'Переключение недоступно: на сервере нет ffmpeg')
                const s = mse.current
                const tr = s ? s.transcodable(t.n) : ''
                if (s && (s.copyable(t.n) || tr)) {
                  // the browser's own remux: the same file again from here, with this track
                  setMenu('')
                  if (hash) trackPicks.set(hash, { a: { key: trackKey(t), n: t.n } })
                  playMse(s, { n: t.n, transcode: s.copyable(t.n) ? '' : tr }, posNow())
                  setTime(0); setWaiting(true)
                  flash(trackName(t) + (tr && !s.copyable(t.n) ? ' — перекодирую звук в браузере…' : ''))
                  return
                }
                if (!serverSwitch) return flash('Эту дорожку браузер не воспроизводит, а сервер не может её пересобрать')
                const at = posNow()
                closeMse()
                setMenu('')
                setAudio(t.n)
                if (hash) trackPicks.set(hash, { a: { key: trackKey(t), n: t.n } })
                setOffset(at); setTime(0); setRemux(true); setWaiting(true)
                flash(trackName(t))
              }}>
              <span>{trackName(t)}</span><span class="muted">{trackInfo(t)}{mseMarks && mseMarks[t.n] ? ' · ' + mseMarks[t.n] : ''}</span>
            </button>
          )) : <div class="muted">Дорожки ещё не прочитаны</div>}
          {android ? <div class="muted">Встроенный плеер приложения играет дорожку файла по умолчанию; выбрать другую — в плеере приставки (Настройки → Плеер).</div>
            : !canSwitch && tracks ? <div class="muted">Переключение в браузере недоступно (на сервере нет ffmpeg).</div> : null}
        </Modal>
      ) : null}

      {menu === 'subs' ? (
        <Modal title="Субтитры" onClose={() => setMenu('')}>
          <button class={'file' + (!sub ? ' file--on' : '')} data-f tabIndex={-1} data-autofocus={!sub ? '' : undefined}
            onClick={() => { setSub(null); if (hash) trackPicks.set(hash, { s: null }); setMenu('') }}>Выключены</button>
          {tracks ? tracks.subs.map((t) => (
            <button key={(t.file ? 'f' : 'e') + t.n} class={'file' + (sub === t ? ' file--on' : '') + (t.file ? '' : ' file--off')} data-f tabIndex={-1}
              onClick={() => { if (t.file) { setSub(t); if (hash) trackPicks.set(hash, { s: { key: trackKey(t), n: t.n, file: true } }); setMenu('') } else flash('Встроенные субтитры — в плеере ТВ') }}>
              <span>{trackName(t)}</span><span class="muted">{t.file ? 'файл' : 'встроенные'} · {(t.codec || '').toUpperCase()}</span>
            </button>
          )) : null}
          <div class="muted">Встроенные в MKV субтитры браузер показать не может — их покажет плеер ТВ.</div>
        </Modal>
      ) : null}

      {failed ? (
        // a window: the remote moves between its buttons; Back leaves the player, as «Назад»
        <Modal title="Браузер не может воспроизвести этот поток" onClose={leave}>
          <div class="errview__text">{/не успевает/.test(failInfo) ? 'Компьютер не успевает перекодировать звук в браузере.'
            : silent ? `Звук этого файла (${silent}) браузер не воспроизводит и перекодировать не может.`
            : /декодирование|формат/.test(failInfo)
            ? 'Браузер не умеет этот формат видео или звука (часто HEVC, 10 бит, DTS или TrueHD).'
            : /сеть/.test(failInfo) ? 'Поток оборвался: TorrServer перестал отдавать файл или пропала сеть.'
              : 'Браузер не смог воспроизвести этот файл.'}</div>
          {fastOn ? <div class="errview__text">В TorrServer включён быстрый режим чтения: после перемотки он отдаёт пустые куски, и видео ломается. Выключите его — и смотрите дальше с этого места.</div> : null}
          <div class="errview__hint">{serverSwitch && !remux ? 'Пересоберите для браузера или откройте ссылку в VLC или другом плеере:' : 'Откройте ссылку в VLC или другом плеере:'}</div>
          {failInfo ? <div class="errview__detail">Подробности: {failInfo}</div> : null}
          <div class="player__url ym-hide-content">{direct}</div>
          <div class="player__actions">
            {fastOn ? <Button primary autofocus onClick={fastRetry}>Выключить быстрый режим и повторить</Button> : null}
            <Button autofocus={!fastOn} onClick={() => copyText(direct).then((ok) => flash(ok ? 'Ссылка скопирована' : 'Браузер не дал скопировать — выделите ссылку'))}>Копировать ссылку</Button>
            {serverSwitch && !remux ? <Button onClick={() => { const at = posNow(); closeMse(); setFailed(false); setRemux(true); setOffset(at); setWaiting(true) }}>Пересобрать для браузера</Button> : null}
            {remux ? <Button onClick={() => { setFailed(false); setRemux(false); setWaiting(true) }}>Попробовать напрямую</Button> : null}
            {silent ? <Button onClick={() => { setFailed(false); setSilent(''); setWaiting(true) }}>Смотреть без звука</Button> : null}
            <Button onClick={leave}>Назад</Button>
          </div>
        </Modal>
      ) : null}
    </div>
  )
}

// ---- the launch screen ----
// LogoMark: the logo (or the title) twice, one over the other — faint, and bright clipped to the filled share of
// its own width, so the logo is filled exactly as far as the percentage says
function LogoMark({ logo, title, fill, onLoad }: { logo: string; title: string; fill: number; onLoad?: (e: Event) => void }) {
  // the logo in its own colours: what is loaded (the left part, as the buffer fills) bright, the rest dimmed
  const clip = { clipPath: `inset(0 ${Math.round((1 - Math.min(1, Math.max(0, fill))) * 1000) / 10}% 0 0)` }
  return (
    <div class="launch__logo-stack">
      {logo ? (
        <>
          <img class="launch__logo-back" src={img('w500', logo)} alt={title} onLoad={onLoad} />
          <img class="launch__logo-fill" src={img('w500', logo)} alt="" style={clip} />
        </>
      ) : (
        <>
          <div class="launch__logo-title launch__logo-back">{title}</div>
          <div class="launch__logo-title launch__logo-fill" style={clip}>{title}</div>
        </>
      )}
    </div>
  )
}

// isDark: the logo's visible pixels are dark on average (a dark logo vanishes on our dark screen: a light glow round it)
function isDark(image: HTMLImageElement): boolean {
  try {
    const c = document.createElement('canvas')
    c.width = 64
    c.height = Math.max(1, Math.round((64 * image.naturalHeight) / Math.max(1, image.naturalWidth)))
    const ctx = c.getContext('2d')!
    ctx.drawImage(image, 0, 0, c.width, c.height)
    const d = ctx.getImageData(0, 0, c.width, c.height).data
    let sum = 0, n = 0
    for (let i = 0; i < d.length; i += 4) {
      if (d[i + 3] < 128) continue
      sum += 0.2126 * d[i] + 0.7152 * d[i + 1] + 0.0722 * d[i + 2]
      n++
    }
    return n > 0 && sum / n < 80
  } catch {
    return false // a tainted canvas: leave the logo as it is
  }
}

function Launcher({ item, release, where, phase, progress, stat, speeds, error, choices, remux, local, audio, box, ext, readyUrl, disc, hash, season, onChoose, onRetry, onLeave }: {
  item: Launch['item']; release: Launch['release']; where: string; phase: Phase; progress: number; stat: TorrentStat | null
  speeds: number[]; error: unknown; choices: TorrentFile[]; remux: boolean; local: '' | 'copy' | 'transcode'; audio?: Track; box?: boolean
  ext: { kind: External; name: string } | null; readyUrl: string; disc?: boolean
  hash: string; season?: number
  onChoose: (id: number) => void; onRetry: () => void; onLeave: () => void
}) {
  const fastRead = !!(error && (error as { fastRead?: boolean }).fastRead) // TorrServer's «быстрый режим чтения» broke the TV's player
  const [copied, setCopied] = useState<'' | 'ok' | 'no'>('')
  // the title's logo from TMDB (Russian first): the card has it; launched without the card — ask for it
  const [logo, setLogo] = useState((item as Card).logo || '')
  const [dark, setDark] = useState(false)
  useEffect(() => {
    if (!logo && item.id) api.card(item.type, item.id).then((c) => c.logo && setLogo(c.logo), () => {})
  }, [])
  const steps: { id: Phase[]; done: string; doing: string }[] = [
    { id: ['add'], done: 'Раздача добавлена', doing: 'Добавляю раздачу' },
    { id: ['meta'], done: `Найдено пиров: ${stat ? stat.peers : 0}`, doing: stat && stat.peers ? `Пиров: ${stat.peers}, получаю список файлов` : 'Ищу пиров' },
    { id: ['tracks'], done: box ? (ext ? 'Откроется во внешнем плеере' : 'Откроется в плеере приставки')
      : local === 'transcode' ? `Перекодирую звук в браузере…${audio ? ' ' + trackName(audio) : ''}`
        : local === 'copy' ? `Собираю поток в браузере${audio ? ': ' + trackName(audio) : ''}`
          : remux ? `Пересобираю для браузера${audio ? ': ' + trackName(audio) : ''}` : 'Дорожки прочитаны', doing: 'Читаю дорожки' },
    { id: ['buffer'], done: 'Готово', doing: `Буферизация ${Math.round(progress * 100)}%` },
  ]
  const order: Phase[] = ['add', 'meta', 'tracks', 'buffer', 'play']
  const at = order.indexOf(phase === 'choose' || phase === 'error' ? 'meta' : phase === 'ready' || phase === 'away' ? 'play' : phase)
  const maxSpeed = Math.max(1, ...speeds)
  const line = speeds.map((s, i) => `${(i / 39) * 100},${30 - (s / maxSpeed) * 28}`).join(' ')

  return (
    <div class="launch">
      <button class="backbtn launch__back" title="Назад" onClick={onLeave}><IconArrowBack /></button>
      {/* shown once loaded, faded in once (not dark while it loads, then a flash) */}
      {item.backdrop ? <img class="launch__bg" src={img(backdropSize(), item.backdrop)} alt=""
        onLoad={(e) => e.currentTarget.classList.add('launch__bg--on')} /> : null}
      <div class="launch__shade" />
      {/* the files over the whole screen, in place of the logo and the progress */}
      {phase === 'choose' ? (
        <FilePick item={item} hash={hash} files={choices} season={season} from={(trackers[release.source] || release.source) + (release.badges && release.badges.length ? ' · ' + release.badges.slice(0, 3).join(' ') : '')}
          note={where ? 'Не нашёл нужную серию по именам файлов — выберите сами' : undefined} onChoose={onChoose} />
      ) : null}
      <div class="launch__body" hidden={phase === 'choose'}>
        {/* the logo twice — faint underneath, and bright in a box as wide as the progress */}
        <div class={'launch__logo' + (dark ? ' launch__logo--dark' : '')}>
          <LogoMark logo={logo} title={item.title} fill={progress} onLoad={(e) => setDark(isDark(e.target as HTMLImageElement))} />
        </div>
        <div class="launch__pct">{Math.round(progress * 100)}%</div>
        {where ? <div class="launch__where">{where}</div> : null}
        {phase === 'away' ? <div class="launch__where muted">Идёт в плеере приставки</div> : null}
        <Badges list={release.badges} />

        {phase === 'ready' && ext && ext.kind !== 'copy' ? (
          // no window of ours over Safari's own question: the buttons on the screen, for a «Cancel» there
          <div class="launch__ext">
            <div class="launch__where">Открывается в {externalName(ext.kind) || 'плеере'}</div>
            {copied ? <div class={copied === 'no' ? 'error' : 'muted'}>{copied === 'ok' ? 'Ссылка скопирована — вставьте в плеер' : 'Браузер не дал скопировать'}</div> : null}
            <div class="player__actions">
              <Button primary onClick={() => openExternal(ext.kind, readyUrl, ext.name)}>Открыть в {externalName(ext.kind) || 'плеере'}</Button>
              <Button onClick={() => copyText(readyUrl).then((ok) => setCopied(ok ? 'ok' : 'no'))}>Скопировать ссылку</Button>
              <Button onClick={onLeave}>Назад</Button>
            </div>
          </div>
        ) : phase === 'ready' ? (
          <Modal title={disc ? 'Образ диска (ISO)' : 'Ссылка на поток готова'} onClose={onLeave}>
            {disc ? <div class="muted">Браузер и телевизор Samsung не открывают образы дисков. Его играет плеер приставки (Zidoo и другие — в приложении для Android TV: Настройки → Плеер → «Плеер приставки») или VLC: скопируйте ссылку.</div>
              : <div class="muted">Скопируйте её и откройте в любом плеере (VLC, Infuse, mpv…).</div>}
            <div class="player__url ym-hide-content">{readyUrl}</div>
            {copied ? <div class={copied === 'no' ? 'error' : ''}>{copied === 'ok' ? 'Скопировано — вставьте в плеер' : 'Браузер не дал скопировать — выделите ссылку и скопируйте сами'}</div> : null}
            <div class="player__actions">
              <Button primary autofocus onClick={() => copyText(readyUrl).then((ok) => setCopied(ok ? 'ok' : 'no'))}>Скопировать</Button>
              <Button onClick={onLeave}>Назад</Button>
            </div>
          </Modal>
        ) : phase === 'error' && error instanceof Error && error.message === NOT_SET ? (
          <Start onClose={onLeave} onReady={onRetry} />
        ) : phase === 'error' ? (
          <Modal title={explain(error).title} onClose={onLeave}>
            <ErrorView e={error} title={false} />
            <div class="player__actions">
              {fastRead ? <Button primary autofocus onClick={() => torr.fastReadOff().then(onRetry, () => onRetry())}>Выключить быстрый режим и повторить</Button> : null}
              {explain(error).torrServe ? <Button primary autofocus={!fastRead} onClick={() => openTorrServe()}>Открыть TorrServe</Button> : null}
              {explain(error).settings ? (
                <Button autofocus={!fastRead && !explain(error).torrServe} onClick={() => go({ name: 'settings', section: 'torrserver' })}>Настройки → TorrServer</Button>
              ) : null}
              <Button autofocus={!fastRead && !explain(error).settings} onClick={onLeave}>Выбрать другую раздачу</Button>
              <Button onClick={onRetry}>Ещё раз</Button>
            </div>
          </Modal>
        ) : phase === 'choose' ? null : (
          <>
            <div class="launch__steps">
              {steps.map((s, i) => (
                <div key={i} class={'launch__step' + (i < at ? ' launch__step--done' : i === at ? ' launch__step--now' : '')}>
                  <span class="launch__mark">{i < at ? '✓' : i === at ? '•' : ''}</span>{i < at ? s.done : s.doing}
                </div>
              ))}
            </div>
            <div class="launch__stats">
              <span><span class={'dot dot--' + (stat && stat.peers ? 'ok' : 'warn')} /> {stat ? stat.peers : 0} пиров · {stat ? stat.seeders : 0} сидов</span>
              <span>▼ {speedText(stat ? stat.speed : 0)}</span>
              <span>{sizeText(stat ? stat.loaded || stat.preloaded : 0)} загружено</span>
            </div>
            <svg class="launch__spark" viewBox="0 0 100 32" preserveAspectRatio="none">
              {speeds.length > 1 ? <polyline points={line} /> : null}
            </svg>
            <div class="launch__release">{trackers[release.source] || release.source} · {release.title}</div>
          </>
        )}
      </div>
    </div>
  )
}
