import { useEffect, useMemo, useRef, useState } from 'preact/hooks'
import { api, ApiError, img, sizeText, type Card, type Item, type Probe, type Release, type Track, type TrackerAccount, type WatchResult } from '../api'
import { calls, callText, stillHushed, whyCalls, type Call } from '../calls'
import { joinParts, mergeLive, type LivePart } from '../live'
import { go, onRoute, top } from '../router'
import { episodes as epMarks, probeOn, settings, started } from '../store'
import { torr, torrentLink } from '../torr'
import { showTitle } from '../titles'
import { Badges, Button, Choice, Modal, Spinner } from '../ui/parts'
import { ErrorView } from '../ui/errors'
import { longPress } from '../ui/watched'

// The release list. Every release shows its audio: what its file really holds when somebody has read it (a
// TorrServer's ffprobe, kept on the server for everybody — «из файла»), else what its title lists («по названию»).
// «Узнать озвучки» reads the files of the releases on screen from this device's TorrServer, a few at a time. A
// long OK (a right click with a pointer) opens a release's menu: watch it, add it to the viewer's TorrServer (kept in
// its list), read its tracks, or watch it from another tracker: one torrent posted on several trackers is one row
// (mergeCopies) listing its trackers, the one OK plays first.

type Sort = 'best' | 'seeders' | 'size' | 'small' | 'date'
const sorts: { id: Sort; title: string; cmp: (a: Release, b: Release) => number }[] = [
  { id: 'best', title: 'Лучшие первыми', cmp: (a, b) => b.score - a.score },
  { id: 'seeders', title: 'Больше сидов', cmp: (a, b) => b.seeders - a.seeders },
  { id: 'size', title: 'Больше размер', cmp: (a, b) => b.size - a.size },
  { id: 'small', title: 'Меньше размер', cmp: (a, b) => a.size - b.size },
  { id: 'date', title: 'Новее', cmp: (a, b) => (b.date || '').localeCompare(a.date || '') },
]
// readable: a copy «Узнать озвучки» may read — not one whose tracker counts the .torrent downloads reading would spend
// (a magnet alone spends none; where there is a link too, the link is what is read)
const readable = (c: Release) => probeOn(c.source) || (!c.link && !!c.magnet)

const SORT_KEY = 'kg_release_sort'

const codecNames: Record<string, string> = { eac3: 'DD+', ac3: 'AC3', truehd: 'TrueHD', dts: 'DTS', aac: 'AAC', flac: 'FLAC', opus: 'Opus', mp3: 'MP3' }
const chans = (n?: number) => (!n ? '' : n === 1 ? '1.0' : n === 2 ? '2.0' : n === 6 ? '5.1' : n === 8 ? '7.1' : n + 'ch')

// audioParts: one track of a file as a two-part shield — what it is («RUS · Jaskier»: the language and the studio
// its title names, else its title cut short; an English track just «ENG») and how it sounds («DTS-HD MA 5.1»), with
// a tone for the format
function audioParts(t: Track): { k: string; v: string; rate: string; tone: string } {
  const lang = (t.lang || '').toUpperCase()
  let name = lang === 'ENG' && !t.voice ? '' : (t.voice || t.title || '').replace(/\s+/g, ' ').trim()
  if (name.length > 24) name = name.slice(0, 23) + '…'
  let codec = codecNames[t.codec || ''] || (t.codec || '').toUpperCase()
  // the profile says more for DTS ("DTS-HD MA", "DTS:X") and TrueHD/DD+ with Atmos
  if (t.profile && /DTS-HD|DTS:X/i.test(t.profile)) codec = t.profile
  else if (t.profile && /atmos/i.test(t.profile)) codec += ' Atmos'
  const tone = /atmos|truehd|dts:x/i.test(codec) ? 'gold' : /dts/i.test(codec) ? 'violet' : 'blue'
  const rate = !t.kbps ? '' : t.kbps >= 1000 ? (t.kbps / 1000).toFixed(1).replace('.', ',') + ' Мбит' : t.kbps + ' кбит'
  // no language and no name known (a Blu-ray's .m2ts keeps them in its playlists, not in the stream): the format alone
  return { k: [lang, name].filter(Boolean).join(' · '), v: [codec, chans(t.channels)].filter(Boolean).join(' '), rate, tone }
}

const plural = (n: number, one: string, few: string, many: string) =>
  n % 10 === 1 && n % 100 !== 11 ? one : n % 10 >= 2 && n % 10 <= 4 && (n % 100 < 10 || n % 100 >= 20) ? few : many

// seasonBadge: «S1 · 1–10 из 10», «S1–3», «1–10 из 10» — what the title says of seasons and episodes; once the
// release's file list is known (a read file), what it really holds: «S1 · 1–10 · 10 серий», «12 файлов»
function seasonBadge(r: Release, p?: Probe): string[] {
  const f = r.features
  const range = (a: [number, number]) => (a[1] && a[1] !== a[0] ? a[0] + '–' + a[1] : String(a[0]))
  if (p && p.ep_count) {
    const seasons = p.seasons && p.seasons[0] ? p.seasons : f.seasons
    const s = seasons && seasons[0] ? 'S' + range(seasons) : ''
    return [[s, range(p.episodes!), p.ep_count + ' ' + plural(p.ep_count, 'серия', 'серии', 'серий')].filter(Boolean).join(' · ')]
  }
  const s = f.seasons && f.seasons[0] ? 'S' + range(f.seasons) : ''
  const e = f.episodes && f.episodes[0] ? range(f.episodes) + (f.ep_total ? ' из ' + f.ep_total : '') : ''
  const out = [s, e].filter(Boolean).join(' · ')
  if (p && p.videos && p.videos > 1) return [[out, p.videos + ' ' + plural(p.videos, 'файл', 'файла', 'файлов')].filter(Boolean).join(' · ')]
  return out ? [out] : []
}

function subsLangs(list: Track[]): string {
  const langs: string[] = []
  for (const t of list) {
    const l = (t.lang || '?') + (t.forced ? ' форс.' : '')
    if (!langs.includes(l)) langs.push(l)
  }
  return langs.join(' · ')
}

// Shield: a two-part sticker — a key on the left (with an icon), a value on the right in its tone
function Shield({ icon, k, v, rate, tone, extra }: { icon: preact.ComponentChildren; k: string; v: string; rate?: string; tone?: string; extra?: boolean }) {
  return (
    <span class={'shield' + (extra ? ' shield--extra' : '')}>
      <span class={'shield__k' + (k ? '' : ' shield__k--bare')}>{icon}{k}</span>
      {v || rate ? <span class={'shield__v shield__v--' + (tone || 'blue')}>{v}{rate ? <span class="shield__rate">{(v ? ' · ' : '') + rate}</span> : null}</span> : null}
    </span>
  )
}

// The filter (a window, as the sort's): groups, one value each ('' — any); a release passes when every chosen value is
// among its own. A group with fewer than two values in the list is not shown (unless chosen). The user's choice is
// kept (settings.releaseFilter), the season only for this screen.
type Picks = Record<string, string>
type Group = { id: string; title: string; of: (r: Release, p?: Probe) => string[]; order?: string[]; numeric?: boolean; keep?: boolean }

const resName = (res: number) => (res >= 2160 ? '4K' : res >= 1080 ? '1080p' : res >= 720 ? '720p' : res > 0 ? 'SD' : 'Неизвестно')
const hdrName = (h?: string) => (h === 'dv' ? 'Dolby Vision' : h === 'hdr10+' ? 'HDR10+' : h ? 'HDR10' : 'Без HDR')
// studioName: one name for a studio however it is written ("HDRezka Studio", "HDrezka" — HDRezka, as first seen);
// '' for what is not a studio (a kind, a language)
const notStudio = new Set(['дубляж', 'english', 'eng', 'оригинал', 'original', 'русский', 'rus', 'многоголосый', 'одноголосый', 'двухголосый', 'авторский'])
const studioCase = new Map<string, string>()
function studioName(v: string): string {
  const k = v.replace(/\s+studios?$/i, '').trim()
  const low = k.toLowerCase()
  if (!k || notStudio.has(low)) return ''
  if (!studioCase.has(low)) studioCase.set(low, k)
  return studioCase.get(low)!
}
const voiceKinds: Record<string, string> = { dub: 'Дубляж', mvo: 'Многоголосый', dvo: 'Двухголосый', avo: 'Авторский', vo: 'Одноголосый', orig: 'Оригинал' }

const groups: Group[] = [
  { id: 'res', title: 'Качество', of: (r, p) => [resName(resOf(r, p))], order: ['4K', '1080p', '720p', 'SD', 'Неизвестно'], keep: true },
  { id: 'src', title: 'Источник', of: (r) => (r.features.source && srcNames[r.features.source] ? [srcNames[r.features.source]] : []),
    order: ['Remux', 'WEB-DL', 'BDRip', 'WEBRip', 'HDRip', 'HDTV', 'DVD', 'Диск', 'CAM'], keep: true },
  { id: 'hdr', title: 'HDR', of: (r) => [hdrName(r.features.hdr)], order: ['Dolby Vision', 'HDR10+', 'HDR10', 'Без HDR'], keep: true },
  // the film's version (an edition: a director's cut, Open Matte, IMAX…); none named — the usual one. Hybrid is a mix
  // of sources, not a version
  { id: 'edition', title: 'Версия', of: (r) => {
    const e = (r.features.editions || []).filter((x) => x !== 'Hybrid')
    return e.length ? e : ['Обычная']
  }, order: ['Обычная', 'Театральная', 'Режиссёрская', 'Финальная', 'Расширенная', 'IMAX', 'Open Matte', 'Remastered', 'Без цензуры', 'Колоризация'], keep: true },
  { id: 'voice', title: 'Перевод', of: (r) => (r.features.voice && voiceKinds[r.features.voice] ? [voiceKinds[r.features.voice]] : []), order: Object.values(voiceKinds), keep: true },
  { id: 'studio', title: 'Озвучка', of: (r, p) => [...(r.features.voices || []), ...(p ? p.audio.map((t) => t.voice || '') : [])].map(studioName).filter(Boolean), keep: true },
  { id: 'season', title: 'Сезон', numeric: true, of: (r) => {
    const [a, b] = r.features.seasons
    if (!a) return []
    const out: string[] = []
    for (let n = a; n <= Math.max(a, b || a) && out.length < 50; n++) out.push(String(n))
    return out
  } },
  { id: 'tracker', title: 'Трекер', of: (r) => [trackerNames[r.source] || r.source], keep: true },
  { id: '3d', title: '3D', of: (r) => [r.features['3d'] ? '3D' : 'Обычное'], order: ['3D', 'Обычное'], keep: true },
]

// valsOf: a row's values in a group — every copy's (one tracker's title names a studio another one's leaves out)
const valsOf = (g: Group, r: Release, p?: Probe) => {
  const copies = (r as Row).copies
  return copies && copies.length > 1 ? copies.flatMap((c) => g.of(c, p)) : g.of(r, p)
}

// passes: the release has every chosen value (but the group skipped — to count that group's own values)
const passes = (r: Release, p: Probe | undefined, picks: Picks, skip = '') =>
  groups.every((g) => g.id === skip || !picks[g.id] || valsOf(g, r, p).includes(picks[g.id]))

// facets: each group's values in the list with their counts, under the other groups' choices
function facets(list: Release[], probes: Record<string, Probe>, picks: Picks) {
  return groups.map((g) => {
    const n = new Map<string, number>()
    for (const r of list) {
      if (!passes(r, probes[r.ref], picks, g.id)) continue
      for (const v of new Set(valsOf(g, r, probes[r.ref]))) n.set(v, (n.get(v) || 0) + 1)
    }
    let vals = [...n.entries()]
    if (g.numeric) vals.sort((a, b) => Number(a[0]) - Number(b[0]))
    else if (g.order && g.order.length) vals.sort((a, b) => ((g.order!.indexOf(a[0]) + 1 || 99) - (g.order!.indexOf(b[0]) + 1 || 99)) || b[1] - a[1])
    else vals.sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]))
    return { g, vals }
  })
}

const PAGE = 20 // releases drawn at a time; more as the list scrolls

const trackerNames: Record<string, string> = {
  rutracker: 'RuTracker', kinozal: 'Kinozal', rutor: 'RuTor', 'noname-club': 'NNM', tapochek: 'Tapochek',
  teamhd: 'TeamHD', lostfilm: 'LostFilm', megapeer: 'MegaPeer', bitru: 'Bitru', selezen: 'SeleZen',
}

function dateText(iso?: string) {
  if (!iso) return ''
  const d = new Date(iso)
  return isNaN(d.getTime()) ? '' : d.toLocaleDateString('ru-RU')
}

const reasonText: Record<string, string> = {
  name: 'другое название', year: 'другой год', season: 'другой сезон', episode: 'нет этой серии',
  'serial release for a movie': 'это сериал', 'movie release for a series': 'это фильм',
}

// the running «Узнать озвучки» (one over the app) and the screens showing it
type Batch = { done: number; total: number; stopping: boolean; ctl: AbortController }
let running: Batch | null = null
const batchSubs = new Set<(b: Batch | null) => void>()
const batchChanged = () => batchSubs.forEach((f) => f(running))

export function Watch({ item, card, season, episode }: { item: Item; card?: Card; season?: number; episode?: number }) {
  // the launch's logo loads while a release is chosen: the launch shows it at once (asked for the card when it is
  // not here — the launch asks the same, answered from the cache)
  useEffect(() => {
    const show = (l?: string) => { if (l) new Image().src = img('w500', l) }
    if (card) show(card.logo)
    else if (item.id) api.card(item.type, item.id).then((c) => show(c.logo), () => {})
  }, [])
  const [res, setRes] = useState<WatchResult | null>(null)
  const [error, setError] = useState<unknown>(null)
  const [picks, setPicksState] = useState<Picks>(() => ({ ...(settings.get().releaseFilter || {}) }))
  const setPicks = (p: Picks) => {
    setPicksState(p)
    const keep: Picks = {}
    for (const g of groups) if (g.keep && p[g.id]) keep[g.id] = p[g.id]
    settings.set({ releaseFilter: keep })
  }
  const [filtering, setFiltering] = useState(false) // the filter panel is open
  const [shown, setShown] = useState(PAGE)
  const end = useRef<HTMLDivElement>(null)
  const [others, setOthers] = useState<Release[] | null>(null)
  const [sort, setSortState] = useState<Sort>(() => (localStorage.getItem(SORT_KEY) as Sort) || 'best')
  const setSort = (v: Sort) => {
    localStorage.setItem(SORT_KEY, v)
    setSortState(v)
  }
  const [sorting, setSorting] = useState(false) // the sort menu is open
  const [menu, setMenu] = useState<Row | null>(null) // a release's long-OK menu
  const [adding, setAdding] = useState<string | null>(null) // its «Добавить в TorrServer»: '' — adding, else the outcome
  const [probes, setProbes] = useState<Record<string, Probe>>({}) // by ref
  const startedOf = useMemo(() => started.index(), []) // the releases this viewer started (an eye on them)
  // partOf: how far this viewer went in a release — a series' by its episodes watched (whatever release played them;
  // a finished episode keeps no resume point, the last file's share said nothing then), a film's by its file
  const partOf = (r: Release): number | undefined => {
    const was = startedOf(r)
    if (was === undefined || item.type !== 'tv') return was
    const eps = episodesOf(r, probes[r.ref], card)
    return eps.length ? eps.reduce((sum, [s, e]) => sum + epMarks.part(item, s, e), 0) / eps.length : was
  }
  const probesNow = useRef(probes) // the same, for a batch running across renders
  probesNow.current = probes
  const [probing, setProbing] = useState<Record<string, string>>({}) // ref -> '' while reading, else why it failed
  // «Узнать озвучки»: one queue over the app (running), outliving its screen — a screen opened again shows it and
  // stops it, never starts a second one beside it
  const [batch, setBatch] = useState<{ done: number; total: number } | null>(running ? { done: running.done, total: running.total } : null)
  const [stopping, setStopping] = useState(!!running && running.stopping)
  useEffect(() => {
    const f = (b: Batch | null) => {
      setBatch(b ? { done: b.done, total: b.total } : null)
      setStopping(!!b && b.stopping)
    }
    batchSubs.add(f)
    return () => { batchSubs.delete(f) }
  }, [])
  // leaving the screen does not stop the queue: it goes on to its end while the app is open (each release read is
  // kept on the server as it comes; the server's tracks walk picks up what is left) — only this screen's own state is
  // no longer drawn
  const alive = useRef(true)
  useEffect(() => () => { alive.current = false }, [])
  // the user's settings changed under this screen (titles, probing per tracker): redraw
  const [, redraw] = useState(0)
  useEffect(() => {
    const again = () => redraw((n) => n + 1)
    window.addEventListener('kg-settings', again)
    return () => window.removeEventListener('kg-settings', again)
  }, [])
  const [othersState, setOthersState] = useState('') // «Показать похожие»: '…' while asking, or why it failed

  // the index's releases at once; the live search behind them (every tracker now): the seeders in place as it comes,
  // the releases the index lacked after the rest — the screen stays as it is while the viewer looks
  const [live, setLive] = useState<'' | 'asking' | 'done'>('')
  useEffect(() => {
    const prefs = settings.get()
    const stop = typeof AbortController !== 'undefined' ? new AbortController() : null
    const start = Date.now()
    // each tracker's as it answers; the ones of one moment go in together (a TV draws the list once, not ten times)
    let parts: LivePart[] = []
    let timer: ReturnType<typeof setTimeout> | undefined
    const flush = () => {
      clearTimeout(timer)
      timer = undefined
      if (!alive.current || !parts.length) return
      const p = joinParts(parts)
      parts = []
      setRes((cur) => {
        const next = mergeLive(cur || { items: [], found: 0, took_ms: 0, sources: [] }, p)
        // nothing was shown yet: the time is the first releases' own
        return cur && cur.items.length ? next : { ...next, took_ms: Date.now() - start }
      })
    }
    const goLive = (shown: boolean) => {
      setLive('asking')
      api.watchLive(item, season, episode, prefs, (p) => {
        parts.push(p)
        if (!timer) timer = setTimeout(flush, 300)
      }, stop ? stop.signal : undefined).then(() => { flush(); if (alive.current) setLive('done') }, (e) => {
        flush()
        if (!alive.current) return
        setLive('')
        if (!shown) setError(e) // the releases it gave stay
      })
    }
    if (prefs.watchFrom === 'live') goLive(false)
    else api.watch(item, season, episode, prefs, false, 'index').then((r) => {
      if (!alive.current) return
      setRes(r)
      goLive(true)
    }, setError)
    return () => { clearTimeout(timer); if (stop) stop.abort() }
  }, [])
  // twins: the releases that are the same torrent as r — the same info hash, or the same size to the byte (the same
  // release posted on several trackers): one reading serves them all
  const twins = (r: Release, all: Release[]) => all.filter((x) => x === r || sameTorrent(r, x))
  // what is known of these releases' files (read before by anybody)
  const askedOf = useRef(new Set<string>()) // by ref: the list grows tracker by tracker, only the new ones are asked of
  const known = (list: Release[]) => {
    const fresh = list.filter((r) => !askedOf.current.has(r.ref))
    if (!fresh.length) return
    fresh.forEach((r) => askedOf.current.add(r.ref))
    api.probes({ hashes: fresh.map((r) => r.hash || '').filter(Boolean), refs: fresh.map((r) => r.ref) }).then((x) => {
      const got: Record<string, Probe> = {}
      for (const r of fresh) {
        const p = (r.hash && x.hash[r.hash]) || x.ref[r.ref]
        if (p) for (const t of twins(r, list)) got[t.ref] = p // its twins on other trackers too
      }
      setProbes((m) => {
        for (const r of fresh) { // …and a new one's twin read already
          const t = got[r.ref] || m[r.ref] ? undefined : twins(r, list).find((x) => m[x.ref])
          if (t) got[r.ref] = m[t.ref]
        }
        return { ...m, ...got }
      })
    }, () => {})
  }
  useEffect(() => {
    if (res) known(res.items)
  }, [res])
  useEffect(() => {
    if (others) known(others)
  }, [others])

  const everything = () => [...(res ? res.items : []), ...(others || [])]

  // probeOne: read one release's file from this device's TorrServer
  const probeOne = async (r: Release, signal?: AbortSignal, onDown?: () => void): Promise<Probe | null> => {
    alive.current && setProbing((m) => ({ ...m, [r.ref]: '' }))
    try {
      const p = await torr.probe({ link: r.link, magnet: r.magnet, ref: r.ref, title: r.title, season, episode }, signal)
      alive.current && setProbes((m) => {
        const n = { ...m }
        for (const x of twins({ ...r, hash: r.hash || p.hash }, everything())) n[x.ref] = p
        return n
      })
      alive.current && setProbing((m) => {
        const n = { ...m }
        delete n[r.ref]
        return n
      })
      return p
    } catch (e) {
      // TorrServer cannot download at all: no point reading the rest — the queue stops, the reason shown once
      if (e instanceof ApiError && e.body && e.body.bt) onDown && onDown()
      const why = (e as Error).name === 'AbortError' ? '' : String((e as Error).message || e)
      alive.current && setProbing((m) => {
        const n = { ...m }
        if (why) n[r.ref] = why
        else delete n[r.ref]
        return n
      })
      return null
    }
  }
  // toRead: the releases that can be read — not read yet, not a twin of one read or listed before, with seeders,
  // and not a tracker whose daily .torrent downloads reading would spend
  const toRead = (list: Row[]) => {
    const out: Release[] = []
    for (const row of list) {
      // the row's copy that can be read
      const r = row.copies.find((c) => c.seeders > 0 && readable(c))
      if (!r || twins(r, list).some((x) => probes[x.ref] || out.some((o) => sameTorrent(o, x)))) continue
      out.push(r)
    }
    return out
  }

  // probeAll: the releases on screen not read yet (with seeders), 3 at a time, the first 20 in the list's order;
  // pressed again while running — stop
  const probeAll = async (list: Row[]) => {
    if (running) {
      running.ctl.abort()
      running.stopping = true
      batchChanged()
      return
    }
    const queue = toRead(list).slice(0, 20)
    if (!queue.length) return
    const b: Batch = { done: 0, total: queue.length, stopping: false, ctl: new AbortController() }
    running = b
    batchChanged()
    // the player opened: the reading stops — TorrServer's way is the video's now
    const off = onRoute(() => { if (top().name === 'player') b.ctl.abort() })
    const read = new Set<string>() // the releases this queue read (its screen may be gone: not in its state)
    const worker = async () => {
      while (queue.length && !b.ctl.signal.aborted) {
        const r = queue.shift()!
        // a twin read meanwhile (by this batch or the server's answer): its tracks are this one's
        if (!twins(r, list).some((x) => probesNow.current[x.ref] || read.has(x.ref))) {
          const p = await probeOne(r, b.ctl.signal, () => b.ctl.abort())
          if (p) for (const x of twins({ ...r, hash: r.hash || p.hash }, list)) read.add(x.ref)
        }
        b.done++
        if (!b.ctl.signal.aborted) batchChanged()
      }
    }
    await Promise.all([worker(), worker(), worker()])
    off()
    if (running === b) running = null
    batchChanged()
  }

  const showOthers = () => {
    setOthersState('…')
    api.watch(item, season, episode, settings.get(), true).then((r) => { setOthers(r.items); setOthersState('') },
      (e) => setOthersState('Не получилось: ' + String(e.message || e)))
  }

  const where = season ? (episode ? `Сезон ${season}, серия ${episode}` : `Сезон ${season}`) : ''
  // the filters work on what is shown: the matching releases, or the similar ones once asked for
  const rows = useMemo(() => mergeCopies(res ? res.items : [], picks.tracker || ''), [res, picks.tracker])
  const otherRows = useMemo(() => (others ? mergeCopies(others, picks.tracker || '') : null), [others, picks.tracker])
  const base = otherRows || rows
  const list = base.filter((r) => passes(r, probes[r.ref], picks)).sort((sorts.find((x) => x.id === sort) || sorts[0]).cmp)
  const facs = facets(base, probes, picks)
  const chosen = groups.filter((g) => picks[g.id])
  // a new filter or order: from the top again, 20 drawn
  const listKey = JSON.stringify(picks) + sort + !!others // not its length: the trackers' answers lengthen it under the viewer
  useEffect(() => setShown(PAGE), [listKey])
  // the end of the drawn part comes near: 20 more
  useEffect(() => {
    const el = end.current
    const screen = el && el.closest('.screen')
    if (!el || !screen || shown >= list.length) return
    const io = new IntersectionObserver((e) => { if (e[0].isIntersecting) setShown((n) => n + PAGE) }, { root: screen, rootMargin: '0px 0px 150% 0px' })
    io.observe(el)
    return () => io.disconnect()
  }, [shown, list.length, listKey])
  // the trackers that wait for the viewer (calls.ts): asked at once, and again when the live search has told who was
  // refused, or something was changed in Settings
  const [accounts, setAccounts] = useState<TrackerAccount[]>([])
  useEffect(() => {
    const ask = () => api.accounts().then((l) => {
      if (!alive.current) return
      setAccounts(l)
      const was = settings.get().trackerHush || {}, now = stillHushed(l, was)
      if (Object.keys(now).length !== Object.keys(was).length) settings.set({ trackerHush: now })
    }, () => {})
    ask()
    window.addEventListener('kg-health', ask)
    return () => window.removeEventListener('kg-health', ask)
  }, [live === 'asking'])
  const waiting = calls(item.adult ? accounts : accounts.filter((a) => !a.adult), settings.get().trackerHush)
  const hush = (c: Call) => {
    settings.set({ trackerHush: { ...settings.get().trackerHush, ...Object.fromEntries(c.trackers.map((t) => [t.id, c.why])) } })
    setAccounts((l) => l.slice())
  }
  const switchOff = (c: Call) => Promise.all(c.trackers.map((t) => api.setEnabled(t.id, false)))
    .then(() => window.dispatchEvent(new Event('kg-health')), (e) => setError(e))
  // said by the lines above, closed there or switched off there: not said again here
  const told = new Set(accounts.filter((a) => !a.enabled || whyCalls(a)).map((a) => a.id))
  const failed = res ? (res.sources || []).filter((s) => s.error && !s.results && !told.has(s.id)) : []
  const failedText = failed.map((s) => (trackerNames[s.id] || s.id) + whyNot(s.error || ''))

  const unread = toRead(list).length // what «Узнать озвучки» would read: none — no button

  const openMenu = (r: Row) => {
    setAdding(null)
    setMenu(r)
  }
  // addToTs: the release into the viewer's TorrServer to stay in its list (watched from TorrServer's own page or a
  // player later), named as KinoGo names what it plays, with the title's poster
  const addToTs = async (r: Release) => {
    setAdding('')
    try {
      const c = card || item
      await torr.add({ link: torrentLink(r), title: c.title + ' — ' + r.title, poster: c.poster ? img('w342', c.poster) : undefined, keep: true })
      alive.current && setAdding('ok')
    } catch (e) {
      alive.current && setAdding(String((e as Error).message || e))
    }
  }
  // the release itself, not its row: the launch keeps it
  const start = (r: Release) => go({ name: 'player', launch: { item: card || item, release: (r as Row).copies ? (r as Row).copies[0] : r, season, episode } })
  // stateOf: the row's reading — of whichever copy is being read (toRead picks a copy that can be read)
  const stateOf = (r: Row) => r.copies.map((c) => probing[c.ref]).find((x) => x !== undefined)

  return (
    <div class="watch">
      <div class="watch__head">
        {item.poster ? <img class="watch__poster" src={img('w185', item.poster)} alt="" /> : null}
        <div>
          <h1 class="watch__title">{item.title}</h1>
          <div class="watch__sub">{[item.year, where].filter(Boolean).join(' · ')}</div>
          {res && (res.items.length || live !== 'asking') ? <div class="watch__stat">Найдено {rows.length} подходящих из {res.found} за {(res.took_ms / 1000).toFixed(1)} с
            {live === 'asking' ? <span class="muted"> · обновляю сиды на трекерах…</span> : live === 'done' ? <span class="muted"> · сиды свежие</span> : null}</div> : null}
          {res && failed.length && res.items.length ? <div class="watch__stat muted">{failedText.join(' · ')}</div> : null}
        </div>
      </div>
      {waiting.map((c) => (
        <div key={c.why} class="watch__call">
          <div class="watch__call-text">{callText(c)}</div>
          <div class="watch__call-buttons" data-line>
            <button class="tab" data-f tabIndex={-1} onClick={() => go({ name: 'settings', section: 'trackers', tracker: c.trackers.length === 1 ? c.trackers[0].id : undefined })}>{c.why === 'code' ? 'Ввести код' : 'Войти'}</button>
            {c.why === 'login' ? <button class="tab" data-f tabIndex={-1} onClick={() => switchOff(c)}>{c.trackers.length === 1 ? 'Выключить трекер' : 'Выключить их'}</button> : null}
            <button class="tab" data-f tabIndex={-1} onClick={() => hush(c)}>Скрыть</button>
          </div>
        </div>
      ))}
      {base.length ? (
        <div class="watch__filters" data-line>
          <button class={'tab' + (chosen.length ? ' tab--on' : '')} data-f tabIndex={-1} onClick={() => setFiltering(true)}>
            Фильтр <span class="tab__n">{list.length}{chosen.length ? ' из ' + base.length : ''}</span>
          </button>
          {chosen.map((g) => (
            <button key={g.id} class="tab" data-f tabIndex={-1} title="Снять" onClick={() => setPicks({ ...picks, [g.id]: '' })}>
              {g.id === 'season' ? 'Сезон ' + picks[g.id] : picks[g.id]}<span class="tab__x">✕</span>
            </button>
          ))}
          <button class="tab" data-f tabIndex={-1} title="Сортировка" onClick={() => setSorting(true)}>
            ⇅ {(sorts.find((x) => x.id === sort) || sorts[0]).title}
          </button>
          {batch || unread ? (
            <button class={'tab' + (batch ? ' tab--on' : '')} data-f tabIndex={-1}
              title="Показать под каждой раздачей, какие в ней озвучки и субтитры: TorrServer откроет до 20 раздач и прочитает их файлы"
              onClick={() => probeAll(list)}>
              {batch ? (stopping ? 'Останавливаю…' : `Узнаю озвучки: ${batch.done} из ${batch.total} · стоп`)
                : <><Mic />Узнать озвучки</>}
            </button>
          ) : null}
        </div>
      ) : null}
      {/* what the reading is for, while it goes on: a TV shows no tooltip */}
      {batch && !stopping ? <div class="muted watch__probing">TorrServer открывает раздачи и читает их файлы. Под каждой появятся её озвучки и субтитры, выбирать и смотреть можно уже сейчас.</div> : null}
      {(!res || (!res.items.length && live === 'asking')) && !error ? <Spinner text="Ищу на трекерах" /> : null}
      {error ? <ErrorView e={error} /> : null}
      {res && !res.items.length && live !== 'asking' && !error ? (
        <div class="empty">
          <div class="empty__title">{item.adult ? 'Такой раздачи' : 'Раздач этого ' + (item.type === 'tv' ? 'сериала' : 'фильма')} на трекерах пока нет</div>
          {res.found ? (
            <>
              <div class="muted">Нашлось {res.found} раздач с похожими названиями — {item.adult ? 'другие сцены и фильмы' : 'другие фильмы, сиквелы или другой год'}.</div>
              {!others ? (
                <Button autofocus onClick={showOthers}>{othersState === '…' ? 'Ищу…' : 'Показать похожие (' + res.found + ')'}</Button>
              ) : null}
              {othersState && othersState !== '…' ? <div class="error">{othersState}</div> : null}
            </>
          ) : !(res.sources || []).length ? (
            <div class="muted">Ни один трекер не включён.</div>
          ) : failed.length && res.sources.every((s) => s.error && !s.results) ? (
            <div class="muted">Ни один трекер не ответил:<br />{failedText.map((t) => <div key={t}>{t}</div>)}</div>
          ) : (
            <div class="muted">Ни один трекер ничего не нашёл по названию.{failed.length ? <><br />{failedText.join(' · ')}</> : null}</div>
          )}
          {!res.found ? <Button autofocus onClick={() => go({ name: 'settings', section: 'trackers' })}>Настройки → Трекеры</Button> : null}
        </div>
      ) : null}
      {base.length && !list.length ? <div class="muted">С этим фильтром ничего нет</div> : null}
      {filtering ? (
        <Modal title="Фильтр" onClose={() => setFiltering(false)}>
          {facs.filter(({ g, vals }) => vals.length > 1 || picks[g.id]).map(({ g, vals }, gi) => (
            <div key={g.id} class="fgroup">
              <div class="fgroup__title">{g.title}</div>
              <div class="fgroup__vals" data-line>
                <button class={'tab' + (!picks[g.id] ? ' tab--on' : '')} data-f tabIndex={-1} data-autofocus={gi === 0 ? '' : undefined}
                  onClick={() => setPicks({ ...picks, [g.id]: '' })}>Любое</button>
                {vals.map(([v, n]) => (
                  <button key={v} class={'tab' + (picks[g.id] === v ? ' tab--on' : '')} data-f tabIndex={-1}
                    onClick={() => setPicks({ ...picks, [g.id]: picks[g.id] === v ? '' : v })}>
                    {g.id === 'season' ? 'Сезон ' + v : v}<span class="tab__n">{n}</span>
                  </button>
                ))}
                {picks[g.id] && !vals.some(([v]) => v === picks[g.id]) ? (
                  <button class="tab tab--on" data-f tabIndex={-1} onClick={() => setPicks({ ...picks, [g.id]: '' })}>
                    {picks[g.id]}<span class="tab__n">0</span>
                  </button>
                ) : null}
              </div>
            </div>
          ))}
          <div class="filter__end">
            <Button primary onClick={() => setFiltering(false)}>Показать {list.length}</Button>
            {chosen.length ? <Button onClick={() => setPicks({})}>Сбросить всё</Button> : null}
          </div>
        </Modal>
      ) : null}
      {sorting ? (
        <Modal title="Сортировка" onClose={() => setSorting(false)}>
          <div class="choices">
            {sorts.map((x) => <Choice key={x.id} on={x.id === sort} onClick={() => { setSort(x.id); setSorting(false) }}>{x.title}</Choice>)}
          </div>
        </Modal>
      ) : null}
      {menu ? (
        <Modal title={showTitle(menu.title, settings.get().titles || 2, menu.features.name, menu.features.voices)} onClose={() => setMenu(null)}>
          <div class="muted relmenu__sub">{sizeText(menu.size)} · {menu.copies.length > 1
            ? 'на ' + menu.copies.length + ' ' + plural(menu.copies.length, 'трекере', 'трекерах', 'трекерах') : trackerNames[menu.source] || menu.source}</div>
          <Button primary autofocus={adding === null} icon="▶" onClick={() => { setMenu(null); start(menu) }}>Смотреть</Button>
          {adding === 'ok' ? <Button autofocus icon="✓" onClick={() => setMenu(null)}>Добавлено в TorrServer</Button>
            : <Button icon="+" onClick={() => adding !== '' && addToTs(menu)}>{adding === '' ? 'Добавляю…' : 'Добавить в TorrServer'}</Button>}
          {adding && adding !== 'ok' ? <div class="error">{adding}</div> : null}
          {!probes[menu.ref] && stateOf(menu) !== '' ? (
            <Button icon={<Mic />} onClick={() => { setMenu(null); probeOne(menu.copies.find(readable) || menu) }}>Узнать озвучки и субтитры</Button>
          ) : null}
          {menu.copies.length > 1 ? (
            <div class="mirrors">
              <div class="mirrors__h">Та же раздача</div>
              {menu.copies.map((c, i) => (
                <div key={c.ref} class="mirror" data-f tabIndex={-1} title="Смотреть с этого трекера" onClick={() => { setMenu(null); start(c) }}>
                  <span class="mirror__name">{trackerNames[c.source] || c.source}</span>
                  <span class="mirror__peers"><span class={'release__seeds' + (c.seeders < 3 ? ' release__seeds--low' : '')}>▲ {c.seeders}</span> <span class="muted">▼ {c.leechers}</span></span>
                  <span class="muted">{dateText(c.date)}</span>
                  {i === 0 ? <span class="mirror__now">✓ играет эта</span>
                    : !(c.hash && c.hash === menu.copies[0].hash) ? <span class="mirror__approx" title="Хеш торрента неизвестен: та же раздача по размеру, качеству и сериям">≈ по размеру</span>
                      : <span />}
                </div>
              ))}
            </div>
          ) : null}
        </Modal>
      ) : null}
      <div class={'releases' + (settings.get().releaseInfo === 'left' ? ' releases--left' : '')} data-center>
        {list.slice(0, shown).map((r, i) => (
          <div key={r.key} class="release" data-f tabIndex={-1} data-autofocus={i === 0 ? '' : undefined} onClick={() => start(r)}
            ref={longPress(() => openMenu(r))}
            onContextMenu={(e) => {
              e.preventDefault()
              openMenu(r)
            }}>
            {/* freeleech: a faint corner under the quality — gold FL (not counted), silver ½ (half) */}
            {r.freeleech ? <div class={'release__fl' + (r.freeleech === 'silver' ? ' release__fl--half' : '')} title={r.freeleech === 'gold' ? 'Фрилич: скачанное не идёт в рейтинг' : 'Серебро: в рейтинг идёт половина скачанного'}><span>{r.freeleech === 'gold' ? 'FL' : '½'}</span></div> : null}
            <div class="release__q">
              <span class={'release__res' + (resOf(r, probes[r.ref]) >= 2160 ? ' release__res--uhd' : '')}>{resText(resOf(r, probes[r.ref]))}</span>
              <span class="release__src">{srcNames[r.features.source || ''] || ''}</span>
              <Started part={partOf(r)} />
            </div>
            <div class="release__main">
              <Badges list={[...r.badges.filter((b) => !shownLeft.has(b)), ...seasonBadge(r, probes[r.ref]), ...(r.features.editions || [])]} />
              {r.match && !r.match.ok ? <div class="release__why">не тот тайтл: {reasonText[r.match.reason || ''] || r.match.reason}</div> : null}
              <div class="release__title">{showTitle(r.title, settings.get().titles || 2, r.features.name, r.features.voices)}</div>
              <ReleaseTracks r={r} probe={probes[r.ref]} state={stateOf(r)} />
            </div>
            <div class="release__num">
              <span class="release__size">{sizeText(r.size)}</span>
              <span class="release__peers"><span class={'release__seeds' + (r.seeders < 3 ? ' release__seeds--low' : '')}>▲ {r.seeders}</span> ▼ {r.leechers}</span>
              {r.copies.length > 1 ? (
                <span class="release__trackers" title="Та же раздача на этих трекерах; первый — откуда смотреть">
                  {r.copies.map((c) => <span key={c.ref}>{trackerNames[c.source] || c.source}</span>)}
                </span>
              ) : <span class="release__tracker">{trackerNames[r.source] || r.source}</span>}
              <span class="release__date">{dateText(r.date)}</span>
              {/* the tracks read from the file need no mark (they are shown as they are); reading them, or failing, does */}
              {probes[r.ref] ? null
                : stateOf(r) === '' ? <span class="release__tracks-mark release__tracks-mark--wait">читаю файл…</span>
                  : stateOf(r) ? <span class="release__tracks-mark release__tracks-mark--bad">не прочитать</span> : null}
            </div>
          </div>
        ))}
      </div>
      <div ref={end} />

    </div>
  )
}

// episodesOf: the episodes a series' release holds (season, episode) — its file list's or its title's seasons, the
// widest of their episodes (a release updated since its files were read: «1-3» read, «1-4» in the title now); a whole
// season (no episodes named) as many as the card's season has. None when it cannot be told
function episodesOf(r: Release, p: Probe | undefined, card: Card | undefined): [number, number][] {
  const [s0, s1] = p && p.seasons && p.seasons[0] ? p.seasons : r.features.seasons
  const ranges = [p && p.episodes, r.features.episodes].filter((x): x is [number, number] => !!x && x[0] > 0)
  const e0 = ranges.length ? Math.min(...ranges.map((x) => x[0])) : 0
  const e1 = ranges.length ? Math.max(...ranges.map((x) => x[1] || x[0])) : 0
  if (!s0) return []
  const out: [number, number][] = []
  const last = Math.max(s0, s1 || s0)
  for (let s = s0; s <= last && out.length < 500; s++) {
    if (s0 === last && e0) {
      for (let e = e0; e <= Math.max(e0, e1 || e0); e++) out.push([s, e])
      continue
    }
    const n = card && card.seasons ? (card.seasons.find((x) => x.n === s) || { episodes: 0 }).episodes : 0
    if (!n) return []
    for (let e = 1; e <= n; e++) out.push([s, e])
  }
  return out
}

// Started: a ring on a release this viewer watched — how far it went (partOf), the share in it; watched through
// (90% and more): a whole green ring with a check; started but not watched (no point kept, under 1%): nothing
function Started({ part }: { part: number | undefined }) {
  if (part === undefined) return null
  const pct = part > 0 ? Math.max(1, Math.round(part * 100)) : 0 // a glance is 1%, not nothing
  if (!pct) return null
  const done = pct >= 90
  return (
    <span class={'release__seen' + (done ? ' release__seen--done' : '')} title={'Вы смотрели: ' + pct + '%'}>
      <svg viewBox="0 0 36 36" aria-hidden="true">
        <circle class="release__seen-track" cx="18" cy="18" r="15.5" />
        <circle class="release__seen-arc" cx="18" cy="18" r="15.5" pathLength="100" stroke-dasharray={(done ? 100 : pct) + ' 100'} />
      </svg>
      <b>{done
        ? <svg viewBox="0 0 24 24"><path d="M9 16.2 4.8 12l-1.4 1.4L9 19 21 7l-1.4-1.4z" /></svg>
        : pct + '%'}</b>
    </span>
  )
}

// the left column: the resolution big, the source under it (their badges are not repeated in the middle)
const shownLeft = new Set(['4K', '1080p', '720p', 'Remux', 'WEB-DL'])
// resOf: the release's resolution — the file's own once read ("… 3840×1600": a wide 4K is 4K by its width), else
// what the title says
function resOf(r: Release, p?: Probe): number {
  const m = p && p.video ? /(\d{3,4})×(\d{3,4})/.exec(p.video) : null
  if (!m) return r.features.res
  const w = Number(m[1]), h = Number(m[2])
  return w >= 3200 || h >= 2000 ? 2160 : w >= 1800 || h >= 1000 ? 1080 : w >= 1200 || h >= 700 ? 720 : 480
}
const resText = (res: number) => (res >= 2160 ? '4K' : res >= 1080 ? '1080' : res >= 720 ? '720' : res > 0 ? 'SD' : '—')
const srcNames: Record<string, string> = {
  remux: 'Remux', webdl: 'WEB-DL', bdrip: 'BDRip', webrip: 'WEBRip', hdtv: 'HDTV', disc: 'Диск', dvd: 'DVD', hdrip: 'HDRip', cam: 'CAM',
}

// ReleaseTracks: the release's tracks — from its file when read (shields), else the voices its title names; a file
// that could not be read says why
// Film, Subs: the shields' icons
const Film = () => (
  <svg class="vchip__icon" viewBox="0 0 24 24" aria-hidden="true">
    <path d="M18 3v2h-2V3H8v2H6V3H4v18h2v-2h2v2h8v-2h2v2h2V3h-2zM8 17H6v-2h2v2zm0-4H6v-2h2v2zm0-4H6V7h2v2zm10 8h-2v-2h2v2zm0-4h-2v-2h2v2zm0-4h-2V7h2v2z" />
  </svg>
)
const Subs = () => (
  <svg class="vchip__icon" viewBox="0 0 24 24" aria-hidden="true">
    <path d="M20 4H4a2 2 0 0 0-2 2v12a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2V6a2 2 0 0 0-2-2zM6 10h2v2H6v-2zm0 4h8v2H6v-2zm12 2h-2v-2h2v2zm0-4h-8v-2h8v2z" />
  </svg>
)

// Mic: the voice chip's icon
const Mic = () => (
  <svg class="vchip__icon" viewBox="0 0 24 24" aria-hidden="true">
    <path d="M12 14a3 3 0 0 0 3-3V5a3 3 0 0 0-6 0v6a3 3 0 0 0 3 3zm5-3a5 5 0 0 1-10 0H5a7 7 0 0 0 6 6.92V21h2v-3.08A7 7 0 0 0 19 11h-2z" />
  </svg>
)

function ReleaseTracks({ r, probe, state }: { r: Release; probe?: Probe; state?: string }) {
  if (probe) {
    const audio = probe.audio.map(audioParts)
    return (
      <div class="release__tracks release__tracks--file">
        {probe.video ? <Shield icon={<Film />} k="Видео" v={probe.video.replace(/\s+(\d+×\d+)/, ' · $1')} tone="grey" /> : null}
        {/* a phone shows the first four and counts the rest (style.css: --extra, --phone) */}
        {audio.slice(0, 8).map((a, i) => <Shield key={i} icon={<Mic />} k={a.k} v={a.v} rate={a.rate} tone={a.tone} extra={i >= 4} />)}
        {audio.length > 8 ? <span class="muted release__rest">ещё {audio.length - 8}</span> : null}
        {audio.length > 4 ? <span class="muted release__rest--phone">ещё {audio.length - 4}</span> : null}
        {probe.subs.length ? <Shield icon={<Subs />} k="Субтитры" v={subsLangs(probe.subs)} tone="grey" /> : null}
      </div>
    )
  }
  // from the title: only who voiced it — the kind (дубляж, MVO) is in the badges above already. Its file is read by
  // a long OK (a right click, a long touch) or «Узнать озвучки» for all
  const voices = r.features.voices || []
  if (!voices.length && !state) return null
  return (
    <div class="release__tracks">
      {voices.map((v) => <span key={v} class="vchip"><Mic />{v}</span>)}
      {state ? <span class="release__fail">не прочитать: {state}</span> : null}
    </div>
  )
}

// sameTorrent: two releases are the same torrent posted on two trackers — the same info hash, or (a hash is not
// always listed) the same size within 0.2% (trackers round sizes their own way) with the same resolution, seasons
// and episodes
function sameTorrent(a: Release, b: Release): boolean {
  if (a.hash && b.hash) return a.hash === b.hash
  if (!(a.size > 0 && b.size > 0) || Math.abs(a.size - b.size) > Math.max(a.size, b.size) * 0.002) return false
  const fa = a.features, fb = b.features
  return fa.res === fb.res && fa.seasons[0] === fb.seasons[0] && fa.seasons[1] === fb.seasons[1] &&
    fa.episodes[0] === fb.episodes[0] && fa.episodes[1] === fb.episodes[1]
}

// Row: a release as the list shows it — one torrent with its copies on every tracker; copies[0] is the one it plays
// (and the row's own fields are its), key keeps the row the same as copies come and go
type Row = Release & { copies: Release[]; key: string }

// sameCopy: b is a's torrent on another tracker — the same info hash, or (no hash to compare) sameTorrent's size and
// numbers with the same source and HDR too: a wrong guess here hides a release behind another one
function sameCopy(a: Release, b: Release): boolean {
  if (a.hash && b.hash) return a.hash === b.hash
  return a.source !== b.source && sameTorrent(a, b) && a.features.source === b.features.source && a.features.hdr === b.features.hdr
}

// mergeCopies: the releases as rows, each torrent once with its trackers. The copy played is the one with the most
// seeders (the tracker the filter chose, if the torrent is there); the row sorts by its best score
function mergeCopies(items: Release[], prefer: string): Row[] {
  const sets: Release[][] = []
  for (const r of items) {
    const g = sets.find((g) => g.some((x) => sameCopy(x, r)))
    if (g) g.push(r)
    else sets.push([r])
  }
  return sets.map((g) => {
    const copies = [...g].sort((a, b) => b.seeders - a.seeders)
    const i = prefer ? copies.findIndex((c) => (trackerNames[c.source] || c.source) === prefer) : -1
    if (i > 0) copies.unshift(...copies.splice(i, 1))
    return { ...copies[0], score: Math.max(...g.map((c) => c.score)), copies, key: g[0].ref }
  })
}

// whyNot: why a tracker gave nothing, after its name — the network's own errors in plain words, the tracker module's
// (in Russian already) as they are
function whyNot(error: string): string {
  if (/deadline exceeded|timeout|timed out/i.test(error)) return ' не ответил вовремя'
  if (/connection refused|connection reset|no such host|no route to host|network is unreachable|broken pipe|\bEOF\b|tls:|x509/i.test(error)) return ' недоступен'
  const http = /\b(?:HTTP|status)\s*:?\s*(\d{3})\b/i.exec(error)
  if (http) return ' ответил ошибкой ' + http[1]
  return ': ' + error
}
