import { ratingsHere, useRatings, votes, type Ratings } from '../ratings'
import { PersonTile } from './lists'
import { Reactions } from '../ui/reactions'
import type { ComponentChildren, RefObject } from 'preact'
import { useEffect, useMemo, useRef, useState } from 'preact/hooks'
import { api, backdropSize, catalogOf, fillCard, img, posterSize, rowPoster, type Card as CardT, type Episode, type Fact, type Item, type KPInfo, type Money, type Release, type Season, type WatchResult } from '../api'
import { enterScreen, focus, focused } from '../nav'
import { cardDim, isTV } from '../platform'
import { go } from '../router'
import { asRelease, bookmarks, episodes as epMarks, freshen, history, settings, timecodes, trailerDelay, whereIn, type Watched } from '../store'
import { dimTo } from '../glow'
import { Button, FactTile, Modal, noPoster, Row, Spinner, useDragScroll, Strip } from '../ui/parts'
import { Behind } from '../ui/layer'
import { Check, longPress, MarkMenu, WatchBar } from '../ui/watched'
import { frameBehind } from '../ui/ambient'
import { IconBookmark, IconBookmarkEmpty, IconInfo } from '../ui/icons'
import { playHls, TrailerView } from '../ui/trailerview'
import { markYoutube, youtubeDown, ytState } from '../youtube'
import { FrameView, PosterView, Progressive } from '../ui/posterview'

function clock(t: number) {
  const h = Math.floor(t / 3600)
  const m = Math.floor((t % 3600) / 60)
  const s = Math.floor(t % 60)
  return (h ? h + ':' + String(m).padStart(2, '0') : String(m)) + ':' + String(s).padStart(2, '0')
}

// kpTrailerList: a title's Russian-voiced trailers on Kinopoisk (by its Kinopoisk id), asked once a session — the
// card's «Трейлер» and the trailer behind it share the answer (the server keeps it a month)
const kpLists = new Map<number, Promise<{ id: number; name: string }[]>>()
function kpTrailerList(kp: number) {
  let p = kpLists.get(kp)
  if (!p) {
    p = api.kpTrailers(kp).then((r) => r.trailers || [], () => { kpLists.delete(kp); return [] })
    kpLists.set(kp, p)
  }
  return p
}

const epName = (s?: number, e?: number) => (e ? (s ? 'S' + s + 'E' + e : 'серия ' + e) : '')

// resumeOf: where the title was left — the resume point of the release and file it was last started from
// hhmm: a length in minutes as hours and minutes, 106 → 01:46
const hhmm = (min: number) => String(Math.floor(min / 60)).padStart(2, '0') + ':' + String(min % 60).padStart(2, '0')

export function resumeOf(w?: Watched): number {
  if (!w || w.done || !w.release || !w.hash || w.file === undefined) return 0
  const tc = timecodes.get(w.hash, w.file)
  return tc && tc.t > 30 && tc.t < tc.d - 60 ? tc.t : 0
}

// Continue: the card's main button from the history — the same release at the resume point («Продолжить S2E5 с
// 34:10»), or a series' next episode after one played to the end (the same release when it holds it, else a search).
// now: that release as its tracker lists it now — one updated in place (a new episode) holds more than the history
// says. The file kept is of the torrent played (fileOf): an updated release's new torrent is picked by the episode
function continueOf(w: Watched | undefined, c: CardT, watch: (s?: number, e?: number) => void, now?: Release | null): { label: string; run: () => void } | null {
  if (!w || !w.release) return null
  const release = w.release
  const at = settings.get().resume ? resumeOf(w) : 0
  if (at) {
    const ep = epName(w.season, w.episode)
    return {
      label: 'Продолжить ' + (ep ? ep + ' ' : '') + 'с ' + clock(at),
      run: () => go({ name: 'player', launch: { item: c, release: asRelease(release), season: w.season, episode: w.episode, file: w.file, fileOf: w.hash } }),
    }
  }
  if (!w.done && c.type === 'tv' && w.episode) {
    // a series' episode started and not watched yet, with no resume point (left while it loaded — the next episode
    // accepted, then Back —, or its start went nowhere): the home screen's row says S2E12, so does the card — that
    // one, from the same release and file, from its start
    return {
      label: 'Смотреть ' + epName(w.season, w.episode),
      run: () => go({ name: 'player', launch: { item: c, release: asRelease(release), season: w.season, episode: w.episode, file: w.file, fileOf: w.hash } }),
    }
  }
  if (!w.done || c.type !== 'tv' || !w.episode || !c.seasons) return null
  let s = w.season || 1
  let e = w.episode + 1
  const cur = c.seasons.find((x) => x.n === s)
  if (cur && cur.episodes && e > cur.episodes) {
    const nextSeason = c.seasons.find((x) => x.n === s + 1)
    if (!nextSeason) return null
    s = nextSeason.n
    e = 1
  }
  const inRange = (r: [number, number] | undefined, n: number) => !!r && r[0] <= n && n <= r[1]
  const seasons = now ? now.features.seasons : release.seasons
  const eps = now ? now.features.episodes : release.episodes
  const holds = inRange(seasons, s) && (!eps || !eps[1] || inRange(eps, e))
  return {
    label: 'Смотреть ' + epName(s, e),
    run: () => (holds ? go({ name: 'player', launch: { item: c, release: asRelease(release), season: s, episode: e } }) : watch(s, e)),
  }
}

// releaseSeasons: a series' seasons as its releases name them («Сезон 1, серии 1-5 из 8») — for a card whose catalog
// does not list them (a new series on Kinopoisk). A season holds the episodes out so far (the most a release has)
function releaseSeasons(items: Release[]): Season[] {
  const out = new Map<number, number>()
  for (const r of items) {
    if (r.match && !r.match.ok) continue
    const f = r.features
    const [s0, s1] = f.seasons && f.seasons[0] ? f.seasons : [1, 1] // no season marker: a series' only one
    if (s0 !== s1) continue // a pack of seasons says nothing of their episodes
    const out1 = f.episodes && f.episodes[1] ? f.episodes[1] : f.ep_total || 0
    if (out1 > 0 && out1 < 500) out.set(s0, Math.max(out.get(s0) || 0, out1))
  }
  return [...out.entries()].sort((a, b) => a[0] - b[0]).map(([n, episodes]) => ({ n, name: 'Сезон ' + n, episodes }))
}

// people: the card's people in groups — who made it (directors or a series' creators, writers), then the cast
function people(card: CardT) {
  // names alone (KinoDB, a card kept before the photos): tiles without a picture, found by the name when chosen
  type Who = { id: number; kp?: string; name: string; photo?: string; role?: string }
  const makers: Who[] = card.makers && card.makers.length ? card.makers : (card.directors || []).map((name) => ({ id: 0, name, role: 'director' }))
  const actors: Who[] = card.actors && card.actors.length ? card.actors : (card.cast || []).map((name) => ({ id: 0, name }))
  const of = (role: string) => makers.filter((m) => m.role === role).slice(0, 4).map((m) => ({ ...m, role: '' }))
  const groups = [
    { title: of('creator').length > 1 ? 'Создатели' : 'Создатель', list: of('creator') },
    { title: of('director').length > 1 ? 'Режиссёры' : 'Режиссёр', list: of('director') },
    { title: of('writer').length > 1 ? 'Сценаристы' : 'Сценарист', list: of('writer') },
    { title: 'Актёры', list: actors },
  ]
  return groups.filter((g) => g.list.length)
}

// money: an amount as the card says it — «63 млн $», «1,2 млрд ₽»
const curSign: Record<string, string> = { USD: '$', RUB: '₽', EUR: '€', GBP: '£', JPY: '¥', CNY: '¥', INR: '₹', KRW: '₩' }
function money(m?: Money): string {
  if (!m || !m.amount) return ''
  const sign = (m.currency && curSign[m.currency]) || m.currency || ''
  const a = m.amount
  const num = a >= 1e9 ? (a / 1e9).toFixed(1).replace('.0', '').replace('.', ',') + ' млрд' : a >= 1e6 ? Math.round(a / 1e6) + ' млн'
    : a.toLocaleString('ru-RU')
  return (num + ' ' + sign).trim()
}

// relNames: Kinopoisk's relations as the card names them (the similar have a row of their own)
const relNames: Record<string, string> = { SEQUEL: 'Сиквел', PREQUEL: 'Приквел', REMAKE: 'Ремейк', REMADE_AS: 'Ремейк',
  REMADE_FROM: 'Оригинал', SPIN_OFF: 'Спин-офф', SPIN_OFF_FROM: 'Оригинал', FOLLOWS: 'Предыдущая часть', FOLLOWED_BY: 'Следующая часть',
  VERSION_OF: 'Другая версия', ALTERNATE_LANGUAGE_VERSION_OF: 'Другая версия', UNKNOWN: 'Связанный' }

// kpJob: Kinopoisk's people in groups — the card shows the dubbing always, the rest when TMDB's people are not there
const kpGroups: { title: string; jobs: string[] }[] = [
  { title: 'Режиссёры', jobs: ['DIRECTOR'] }, { title: 'Сценаристы', jobs: ['WRITER'] }, { title: 'Актёры', jobs: ['ACTOR'] },
  { title: 'Продюсеры', jobs: ['PRODUCER'] }, { title: 'Операторы', jobs: ['OPERATOR'] }, { title: 'Композиторы', jobs: ['COMPOSER'] },
  { title: 'Художники', jobs: ['DESIGN'] }, { title: 'Монтаж', jobs: ['EDITOR'] },
]
const dubGroups: { title: string; jobs: string[] }[] = [
  { title: 'Роли озвучивали', jobs: ['VOICE_MALE', 'VOICE_FEMALE'] }, { title: 'Режиссёры дубляжа', jobs: ['VOICE_DIRECTOR'] },
  { title: 'Перевод', jobs: ['TRANSLATOR'] },
]
function kpPeople(k: KPInfo | undefined, groups: { title: string; jobs: string[] }[], max = 30) {
  const staff = (k && k.staff) || []
  return groups.map((g) => ({ title: g.title, list: staff.filter((s) => g.jobs.includes(s.job)).slice(0, max) })).filter((g) => g.list.length)
}

// details: the card's «Подробности» — the money, the premieres, the distributors, the critics, as label and value
function details(k: KPInfo | undefined): { label: string; value: string }[] {
  if (!k) return []
  const pr = k.premieres || {}
  const out = [
    { label: 'Бюджет', value: money(k.budget) },
    { label: 'Сборы в мире', value: money(k.gross_world) },
    { label: 'Сборы в США', value: money(k.gross_us) },
    { label: 'Сборы в России', value: money(k.gross_ru) },
    { label: 'Премьера в мире', value: dateRu(pr.world) },
    { label: 'Премьера в России', value: dateRu(pr.ru) },
    { label: 'Цифровой релиз', value: dateRu(pr.digital) },
    { label: 'DVD', value: dateRu(pr.dvd) },
    { label: 'Blu-ray', value: dateRu(pr.bluray) },
    { label: 'Критики в России', value: k.critics ? k.critics.toFixed(1).replace('.', ',') + (k.critics_votes ? ' · ' + k.critics_votes + ' оценок' : '') : '' },
    { label: 'Рецензии', value: k.good ? k.good + '% положительных' + (k.good_votes ? ' из ' + k.good_votes : '') : k.reviews ? String(k.reviews) : '' },
    { label: 'Дистрибьюторы', value: [...new Set((k.distributors || []).map((d) => d.name))].slice(0, 4).join(', ') },
  ]
  return out.filter((x) => x.value)
}
const dateRu = (d?: string) => (d ? d.slice(0, 10).split('-').reverse().join('.') : '')

export function Card({ item, active }: { item: Item; active: boolean }) {
  // back from the player: the history (the «Продолжить» button) has changed
  const [, refresh] = useState(0)
  useEffect(() => {
    if (active) refresh((n) => n + 1)
  }, [active])
  const [card, setCard] = useState<CardT | null>(() => api.cardHere(item.type, item.id) || null) // asked ahead: whole at once
  const imdbId = card && card.imdb
  const [ratedOf, setRatedOf] = useState<string | null>(null) // the IMDb id the ratings here were asked with
  const kp = useRatings(item, card ? imdbId || undefined : undefined, false, setRatedOf) // other sites' ratings (the ratings module)
  const [error, setError] = useState('')
  const [marked, setMarked] = useState(bookmarks.has(item))
  const [season, setSeason] = useState(0)
  const [posterOpen, setPosterOpen] = useState(false) // the poster full screen
  const [badLogo, setBadLogo] = useState('') // a logo that did not load: the title in text in its place
  const [logoUp, setLogoUp] = useState('') // the logo loaded: shown only then, whole (not text first, then the logo)
  // the title in text waits a moment for the card and its logo, so the logo does not replace it before the eyes
  // (with the head, below); once it is there it stays
  const [shown, setShown] = useState(false)
  const [rest, setRest] = useState(false)
  const late = useRef({ title: false, next: false }) // what the head was shown without
  const [still, setStill] = useState<{ small: string; big: string } | null>(null) // a frame full screen
  const [award, setAward] = useState<NonNullable<KPInfo['awards']>[number] | null>(null)
  const [episodes, setEpisodes] = useState<Episode[] | null>(null)
  const [epMenu, setEpMenu] = useState<Episode | null>(null) // a long press on an episode: watched or not
  const [, remark] = useState(0)
  const episodesRef = useRef<HTMLDivElement>(null)
  useDragScroll(episodesRef, [season, !!episodes])
  const [trailerFull, setTrailerFull] = useState('') // «Трейлер»: the one open full screen ("kp:<id>" or a YouTube key)
  // Kinopoisk's facts (the ratings module, kept in KinoDB): asked once the card is in — again when its Kinopoisk id
  // comes with the ratings and none were found without it; a tile opens one whole in a window
  const [facts, setFacts] = useState<Fact[]>([])
  const [fact, setFact] = useState<Fact | null>(null)
  const factsFor = useRef('') // the item and Kinopoisk id whose facts came (an answer applied, not a request sent)
  const kpSeen = useRef(0) // the ratings' Kinopoisk id once known (the ratings ask again with the IMDb id: 0 meanwhile)
  const factsKp = (kp && kp.kp_id) || kpSeen.current
  if (kp && kp.kp_id) kpSeen.current = kp.kp_id
  const showFacts = settings.get().cardFacts !== false
  const hasCard = !!card
  useEffect(() => {
    if (!hasCard || !card || !showFacts) return // off: not asked either (no request of a Kinopoisk key)
    const key = item.type + ':' + item.id
    const want = key + ':' + factsKp
    if (factsFor.current === want) return
    if (factsFor.current.startsWith(key + ':') && facts.length) return // found already (a Kinopoisk id came later)
    if (!factsFor.current.startsWith(key + ':')) setFacts([])
    let live = true
    api.facts(item, factsKp || undefined, card.imdb).then((f) => {
      if (!live) return
      factsFor.current = want
      if (f.length) setFacts(f)
    }, () => {})
    return () => { live = false }
  }, [hasCard, factsKp, showFacts])
  // the trailer behind the card (Settings → Интерфейс): after so many seconds (5 unless set) with nothing pressed,
  // moved or touched while the card is the screen shown; anything the viewer does fades it out (2 s, then it stops)
  // and the frame back in, and the wait starts again
  const [trailer, setTrailer] = useState('')
  const [trailerShow, setTrailerShow] = useState(false)
  const [trailerPlays, setTrailerPlays] = useState(false) // YouTube says it plays: the poster may fade then (if the device wants it)
  // a Russian voice wanted (the default): Kinopoisk's trailer first (its id known; dubbed for most foreign films too),
  // played from its stream through the server ("kp:<id>" for TrailerBg) — YouTube, where TMDB's are, is out of reach
  // on many a network. None there, or the original wanted: TMDB's keys, the server picking the one to play (wide,
  // embeddable), the Russian-voiced first unless the original is wanted
  const trailerKeys = card && card.trailers ? card.trailers.map((t) => t.key + ':' + (t.lang || '')).join(',') : ''
  // its Kinopoisk id: the card's own or the ratings' (the trailer in Russian)
  const kpId = typeof item.id === 'string' && item.id.startsWith('kp-') ? Number(item.id.slice(3)) : (kp && kp.kp_id) || 0
  const kpRef = useRef(0)
  kpRef.current = kpId
  const picked = useRef<{ keys: string; key: string; tall: boolean } | null>(null)
  const [trailerTall, setTrailerTall] = useState(false)
  // deepRef: the viewer is below the card's head (deep, below): no trailer starts behind the rows — the wait starts
  // again at the next key, back up at the head
  const deepRef = useRef(false)
  useEffect(() => {
    setTrailer('')
    setTrailerShow(false)
    const delay = trailerDelay(settings.get())
    const russian = settings.get().cardTrailerVoice !== 'orig'
    if (!active || trailerFull || (!trailerKeys && !russian) || !delay) return
    // the keys to offer, in the order wanted (6 at most: the server looks at no more)
    const all = trailerKeys ? trailerKeys.split(',').map((x) => ({ key: x.split(':')[0], lang: x.split(':')[1] })) : []
    const offer = (russian ? [...all.filter((t) => t.lang === 'ru'), ...all.filter((t) => t.lang !== 'ru')] : all).slice(0, 6).map((t) => t.key)
    let idle = 0, gone = 0, live = true
    const start = (key: string, tall: boolean) => {
      if (!live || !key || deepRef.current) return
      clearTimeout(gone)
      setTrailerTall(tall)
      setTrailer(key)
      setTrailerShow(true)
    }
    const upright = window.innerHeight > window.innerWidth // a phone held upright: Shorts fill it
    const arm = () => {
      clearTimeout(idle)
      idle = window.setTimeout(async () => {
        if (deepRef.current) return
        // a Russian voice wanted: Kinopoisk's first (its list asked once a card: the server keeps it a month)
        if (russian && kpRef.current) {
          const kp = await kpTrailerList(kpRef.current)
          if (kp.length) return start('kp:' + kp[0].id, false)
        }
        if (!offer.length || youtubeDown()) return // YouTube out of reach here (youtube.ts): Kinopoisk's or none
        const want = offer.join(',') + (upright ? '|tall' : '')
        if (picked.current && picked.current.keys === want) return start(picked.current.key, picked.current.tall)
        api.trailerFor(offer, upright).then((r) => {
          picked.current = { keys: want, key: r.key, tall: r.tall }
          start(r.key, r.tall)
        }, () => {})
      }, delay * 1000)
    }
    const wake = () => {
      setTrailerShow(false)
      clearTimeout(gone)
      gone = window.setTimeout(() => { setTrailer(''); setTrailerPlays(false) }, 2000)
      arm()
    }
    const evs = ['keydown', 'pointerdown', 'pointermove', 'wheel', 'touchstart']
    evs.forEach((ev) => window.addEventListener(ev, wake, { capture: true, passive: true }))
    arm()
    return () => {
      live = false
      clearTimeout(idle)
      clearTimeout(gone)
      evs.forEach((ev) => window.removeEventListener(ev, wake, { capture: true }))
    }
    // its Kinopoisk id coming later than the trailer's wait (the ratings asked of a source take their time): asked
    // again, Kinopoisk's then — YouTube's had started meanwhile, in English when TMDB had no Russian one
  }, [active, trailerKeys, !!trailerFull, kpId])
  // the plot as a person's biography (lists.tsx Person): its first four lines, what fits shown whole. Cut: on a
  // computer or a phone «Читать дальше» opens it in place; on a TV it is a stop of the remote, lit, and OK opens it
  // whole in a window, a paragraph a step (opened in place, a long one moved the page and pushed the people away)
  const plotRef = useRef<HTMLParagraphElement>(null)
  const [plotCut, setPlotCut] = useState(false)
  const [plotOpen, setPlotOpen] = useState(false)
  const [plotWindow, setPlotWindow] = useState(false)
  useEffect(() => {
    const el = plotRef.current
    if (!el) return
    // a TV: as many lines (2 to 4) as fit above the screen's bottom with the page at its top, a margin left — a fourth
    // line cut by the edge on a lower screen (the rest opens by OK in a window, as a longer plot's). A plot that fits
    // whole is no stop: nothing more to open
    const fit = () => {
      if (!isTV || plotOpen) return
      const screen = el.closest('.screen')
      const body = screen && screen.querySelector(':scope > .screen__view > .screen__body')
      if (!screen || !body) return
      const line = parseFloat(getComputedStyle(el).lineHeight) || 0
      if (!line) return
      const top = el.getBoundingClientRect().top - body.getBoundingClientRect().top
      // a margin under it: a TV's edge sits under its frame (a line ending at the very bottom was half hidden)
      const room = screen.clientHeight - top - Math.max(line * 0.75, screen.clientHeight * 0.06)
      const n = String(Math.max(2, Math.min(4, Math.floor(room / line))))
      if (el.style.webkitLineClamp !== n) {
        el.style.webkitLineClamp = n
        el.style.setProperty('line-clamp', n)
      }
    }
    const check = () => {
      fit()
      setPlotCut(el.scrollHeight > el.clientHeight + 2)
    }
    const id = requestAnimationFrame(check)
    window.addEventListener('resize', check)
    // what stands above it comes in later (the logo, the ratings, the next episode): measured again
    const above = el.closest('.card__body')
    const ro = above && typeof ResizeObserver !== 'undefined' ? new ResizeObserver(() => check()) : null
    if (ro && above) ro.observe(above)
    return () => { cancelAnimationFrame(id); window.removeEventListener('resize', check); ro?.disconnect() }
  }, [card && card.overview, plotOpen])
  const started = history.last(item)
  const last = started && whereIn(started, (card && card.seasons) || undefined)
  // a series' last release as the index lists it now (continueOf): updated in place, it holds the next episode
  const [lastNow, setLastNow] = useState<Release | null>(null)
  const lastRel = last && last.done && item.type === 'tv' ? last.release : undefined
  useEffect(() => {
    setLastNow(null)
    if (!lastRel || !card) return
    let alive = true
    const path = (l: string) => l.split('?')[0] // a link without its key or signature
    api.watch(card).then((x) => {
      const r = x.items.find((i) => i.source === lastRel.source && path(i.link) === path(lastRel.link))
      if (alive && r) setLastNow(r)
    }, () => {})
    return () => { alive = false }
  }, [card && card.id, lastRel && lastRel.link, last && last.episode])

  // the seasons that came from the releases (releaseSeasons): their episodes are numbers alone
  const fromReleases = useRef(new Set<number>())
  useEffect(() => {
    const pick = (c: CardT) => {
      if (!c.seasons || !c.seasons.length) return
      // none watched: the first season, or the newest with the seasons from the newest (not the specials, season 0)
      // (one announced, with no episodes or a year ahead, is not it)
      const now = new Date().getFullYear()
      const newest = settings.get().seasonsNewFirst
        ? c.seasons.filter((x) => x.episodes > 0 && !(x.year && +x.year.slice(0, 4) > now)).reduce((m, x) => (x.n > m ? x.n : m), 0) : 0
      setSeason(last && last.season && c.seasons.some((x) => x.n === last.season) ? last.season : newest || c.seasons[0].n)
    }
    let alive = true
    api.card(item.type, item.id).then((c) => {
      if (!alive) return
      setCard(c)
      pick(c)
      freshen(c) // bookmarks and the history: its title and poster as they are now
      // KinoDB's card: TMDB's brings the rest (the related, the trailers, the logo) — the card is drawn meanwhile
      if (c.more) {
        api.cardMore(item.type, item.id).then((t) => { if (alive) setCard((prev) => fillCard(prev || c, t)) }, () => {})
      }
      // a series of another catalog (Kinopoisk, KinoDB: they learn of a new season late, or know no episodes): the
      // seasons its releases name that the catalog lacks join its own
      if (c.type === 'tv' && catalogOf(c.id)) {
        let own = c.seasons || []
        const add = (r: WatchResult) => {
          if (!alive) return
          const added = releaseSeasons(r.items).filter((x) => !own.some((o) => o.n === x.n))
          if (!added.length) return
          added.forEach((x) => fromReleases.current.add(x.n))
          const first = !own.length
          own = [...own, ...added].sort((a, b) => a.n - b.n)
          const seasons = own
          setCard((prev) => ({ ...(prev || c), seasons }))
          if (first) pick({ ...c, seasons })
        }
        // the index's releases at once, then the live search's (every tracker now): a season out since the index's
        // last look joins as it comes
        api.watch(c).then((r) => {
          add(r)
          api.watch(c, undefined, undefined, undefined, false, 'live').then(add, () => {})
        }, () => {})
      }
      // the screen was entered before the buttons existed
      setTimeout(() => enterScreen(document.querySelector('.screen.active')), 0)
    }, (e) => { if (alive) setError(String(e.message || e)) })
    return () => { alive = false }
  }, [item.type, item.id])

  // a series' next episode (KinoDB's schedule): when it comes out, or that the series is over
  const [nextEp, setNextEp] = useState('')
  const [nextKnown, setNextKnown] = useState(item.type !== 'tv')
  useEffect(() => {
    setNextEp('')
    if (item.type !== 'tv') return
    let alive = true
    api.nextEpisodes([item.id]).then((r) => {
      const n = r[String(item.id)]
      if (alive) setNextKnown(true)
      if (!alive || !n) return
      if (n.ended) return setNextEp('Сериал завершён')
      if (!n.date) return
      const day = new Date(n.date + 'T12:00:00').toLocaleDateString('ru-RU', { day: 'numeric', month: 'long' })
      const today = new Date().toISOString().slice(0, 10)
      const ep = (n.s ? n.s + ' сезон, ' : '') + (n.e ? n.e + ' серия' : '')
      const name = n.name && !/^(Эпизод|Episode|Серия) \d+$/.test(n.name) ? ' «' + n.name + '»' : ''
      setNextEp((n.date <= today ? 'Новая серия сегодня: ' : 'Следующая серия ' + day + ': ') + ep + name)
    }, () => { if (alive) setNextKnown(true) })
    return () => { alive = false }
  }, [item.type, item.id])

  useEffect(() => {
    if (!season) return
    setEpisodes(null)
    const known = fromReleases.current.has(season) && card && card.seasons && card.seasons.find((x) => x.n === season)
    if (known) return setEpisodes(Array.from({ length: known.episodes }, (_, i) => ({ n: i + 1, name: 'Серия ' + (i + 1) })))
    api.season(item.id, season).then((s) => setEpisodes(s.episodes), () => setEpisodes([]))
  }, [season, card && card.seasons])

  const topRef = useRef<HTMLDivElement>(null) // the card's head: Shade

  // the poster the card was opened with stays: a list from KinoDB (a person's filmography, the calendar) may carry
  // another of TMDB's pictures than the card's own Russian one, and the poster changed before the viewer's eyes once
  // the card came. Kinopoisk's through the server (/m/…) gives way to TMDB's: it is the smaller and worse one
  const keep = item.poster && !item.poster.startsWith('/m/') ? item.poster : ''
  const c = useMemo(() => (card ? (keep && card.poster !== keep ? { ...card, poster: keep } : card) : (item as CardT)), [card, item, keep])
  // the backdrop: the first one shown stays — the row's, then the card's, then TMDB's came one after another, each a
  // new picture fading in
  const firstBg = useRef('')
  if (!firstBg.current && c.backdrop) firstBg.current = c.backdrop
  const backdrop = firstBg.current
  // the same frame behind the screens' blurred background (unseen here): a person's page opened from the card keeps it
  useEffect(() => { if (active) frameBehind({ backdrop, poster: c.poster }) }, [active, backdrop])
  const oneSeason = !!card && !!card.seasons && card.seasons.length === 1
  // landOn: the episode the remote lands on coming down to the season — the first not watched through (by number,
  // whichever way the row runs), one not out yet too (every one out watched: the next to come); all watched: the one
  // last watched, else the first
  const landOn = (() => {
    if (!episodes || !episodes.length) return 0
    const byN = [...episodes].sort((a, b) => a.n - b.n)
    const open = byN.find((e) => epMarks.part(c, season, e.n) < 1)
    if (open) return open.n
    if (last && last.season === season && byN.some((e) => e.n === last.episode)) return last.episode!
    return byN[0].n
  })()
  // down to the episodes: a season begun (the one last watched) goes straight to the episode to land on, past its tab;
  // else to the chosen season's tab first
  const begun = !!last && !!last.season && last.season === season
  const toEpisodes = begun ? '.episodes [data-land]' : '.seasons__tabs .tab--on[data-f], .episodes [data-land]'
  const watch = (s?: number, e?: number) => go({ name: 'watch', item: c, card: card || undefined, season: s, episode: e })
  const cont = card ? continueOf(last, card, watch, lastNow) : null
  // «Смотреть S2E8» comes once the card and the history are in: the focus the screen put on «Смотреть» meanwhile
  // moves to it (the viewer's own move elsewhere stays)
  const buttonsRef = useRef<HTMLDivElement>(null)
  useEffect(() => {
    const row = buttonsRef.current
    if (!cont || !row) return
    const btns = row.querySelectorAll<HTMLElement>('.btn')
    const cur = focused()
    if (btns.length > 1 && (cur === btns[1] || !cur || !document.contains(cur))) focus(btns[0])
  }, [!!cont])
  const other = !!catalogOf(item.id) // another catalog's title (Kinopoisk's): its rating is its own, not TMDB's
  // «Трейлер»: Kinopoisk's Russian one first (its list asked once the card knows its Kinopoisk id), else TMDB's — the
  // one the background would take (wide, embeddable; the Russian-voiced first unless the device wants the original).
  // The button shows once a trailer is known to be there.
  const [kpList, setKpList] = useState<{ id: number; name: string }[]>([])
  useEffect(() => {
    setKpList([])
    if (!kpId) return
    let alive = true
    kpTrailerList(kpId).then((l) => { if (alive) setKpList(l) })
    return () => { alive = false }
  }, [kpId])
  const tmdbTrailers = card && card.trailers ? card.trailers : []
  // the plot: under the buttons, or behind «Описание» (after the bookmark) opening it whole in a window (Settings)
  const plotUnder = settings.get().cardPlot !== false && settings.get().cardPlot !== 'button'
  const plotStop = isTV && plotCut && plotUnder && !!card && !!card.overview // the plot is a stop of the remote
  const plotButton = settings.get().cardPlot === 'button'
  // TMDB's are YouTube's: not offered while YouTube is out of reach on this device (youtube.ts)
  const hasTrailer = kpList.length > 0 || (tmdbTrailers.length > 0 && !youtubeDown())
  const trailerBusy = useRef(false)
  const openTrailer = async () => {
    if (kpList.length) return setTrailerFull('kp:' + kpList[0].id)
    if (trailerBusy.current) return
    const orig = settings.get().cardTrailerVoice === 'orig'
    const keys = (orig ? tmdbTrailers : [...tmdbTrailers.filter((t) => t.lang === 'ru'), ...tmdbTrailers.filter((t) => t.lang !== 'ru')])
      .slice(0, 6).map((t) => t.key)
    if (!keys.length || youtubeDown()) return
    trailerBusy.current = true
    const r = await api.trailerFor(keys, false).catch(() => null)
    trailerBusy.current = false
    setTrailerFull((r && r.key) || keys[0])
  }
  const k = card ? card.kp : undefined
  // a series' years (its last one known: ended), the age, the MPAA rating, IMAX and 3D
  const years = c.year && k && k.year_end && String(k.year_end) !== c.year ? c.year + '–' + k.year_end : c.year
  const meta = [years, c.genres && c.genres.slice(0, 3).join(', '), c.runtime ? hhmm(c.runtime) : '',
    c.countries && c.countries.slice(0, 2).join(', ')].filter(Boolean)
  const logo = card && card.logo && card.logo !== badLogo ? card.logo : ''
  const logoShown = !!logo && logoUp === logo && !(shown && late.current.title)
  // the text: none while the card and its logo may still come (a moment), then where no logo shows
  const titleText = !logoShown && (shown || (!!card && !logo))
  // the head's text shows once, whole — the card, its logo, the ratings and the next episode in (0.6 s at most: then
  // what there is, and what comes later moves nothing: the title stays in text, the next episode goes under the
  // buttons, the ratings' and the reactions' lines have their places held). Each came on its own and pushed the
  // buttons down under the eyes. The buttons take the remote's focus meanwhile. The rows under the head (off the
  // screen) are drawn after it: all in one go held a TV still
  const rated = !!card && (ratedOf === (imdbId || '') || ratingsHere(item, imdbId || undefined))
  const whole = !!card && (!logo || logoShown) && rated && nextKnown
  const show = () => {
    late.current = { title: !logoShown, next: !nextKnown }
    setShown(true)
  }
  const nextLate = shown && late.current.next
  const showRef = useRef(show)
  showRef.current = show
  useEffect(() => {
    if (shown) return
    const t = setTimeout(() => showRef.current(), 600)
    return () => clearTimeout(t)
  }, [shown])
  useEffect(() => {
    if (shown || (!whole && !error)) return
    const t = setTimeout(() => showRef.current(), 40) // the plot's lines are fitted meanwhile
    return () => clearTimeout(t)
  }, [whole, !!error, shown])
  useEffect(() => {
    if (!shown || rest) return
    const t = setTimeout(() => setRest(true), 250) // the head's own fade over
    return () => clearTimeout(t)
  }, [shown])
  // the age ratings (MPAA's, then Russia's) go on the poster's corner; in the meta line only where no poster shows
  // (CSS: .card__top--poster)
  const ages = k ? [k.mpaa || '', k.age !== undefined && k.age >= 0 ? k.age + '+' : ''].filter(Boolean) : []
  const badges = k ? [k.imax ? 'IMAX' : '', k.three_d ? '3D' : ''].filter(Boolean) : []
  const showRelated = settings.get().cardRelated !== false
  const relatedIds = new Set((card && card.related ? card.related : []).map((r) => r.type + ':' + r.id))
  const kpLinked = showRelated && k && k.relations ? k.relations.filter((r) => r.rel !== 'SIMILAR').map((r) => ({ ...r, role: relNames[r.rel] || '' })) : []
  const kpSimilar = showRelated && k && k.relations ? k.relations.filter((r) => r.rel === 'SIMILAR' && !relatedIds.has(r.type + ':' + r.id)) : []
  const tmdbPeople = card ? people(card) : []
  const kpCrew = tmdbPeople.length ? [] : kpPeople(k, kpGroups)
  const kpDub = kpPeople(k, dubGroups)
  const info = settings.get().cardDetails !== false ? details(k) : []
  const awards = settings.get().cardAwards !== false && k && k.awards ? [...k.awards].sort((a, b) => Number(!!b.win) - Number(!!a.win)) : []
  const stills = settings.get().cardStills !== false && k && k.stills ? k.stills : []

  return (
    <div class={'card' + (c.poster ? ' card--poster' : '') + (trailerShow && trailerPlays && settings.get().cardTrailerHidePoster ? ' card--trailer' : '')}>
      <Behind>
        {/* no brighter than 20% on average at the full shade (a sunny frame washed the text out), up to as it is at
            none (Settings → Затемнение в карточке): dimTo, once it is loaded */}
        {backdrop ? <img class="card__bg" src={img(backdropSize(), backdrop)} alt=""
          onLoad={(e) => dimTo(e.currentTarget, 1 - 0.8 * cardDim())} /> : null}
        {trailer ? <TrailerBg id={trailer} tall={trailerTall} show={trailerShow} sound={!!settings.get().cardTrailerSound} onPlay={() => setTrailerPlays(true)} /> : null}
        <Shade head={topRef} below={deepRef} />
      </Behind>
      {plotWindow && card && card.overview ? (
        <Modal title={c.title} wide onClose={() => setPlotWindow(false)}>
          <div class="bio-full">
            {card.overview.split(/\n\s*\n/).filter((x) => x.trim()).map((x, i) => <p key={i} class="bio-full__p" data-f tabIndex={-1}>{x.trim()}</p>)}
          </div>
        </Modal>
      ) : null}
      {epMenu ? (
        <MarkMenu title={'Серия ' + epMenu.n + (epMenu.name && !/^Серия \d+$/.test(epMenu.name) ? ' · ' + epMenu.name : '')} part={epMarks.part(c, season, epMenu.n)}
          onDone={() => { epMarks.done(c, season, epMenu.n); remark((n) => n + 1); window.dispatchEvent(new Event('kg-seen')) }}
          onClear={() => { epMarks.clear(c, season, epMenu.n); remark((n) => n + 1); window.dispatchEvent(new Event('kg-seen')) }} onClose={() => setEpMenu(null)} />
      ) : null}
      {still ? <FrameView small={still.small} big={still.big} alt={c.title} onClose={() => setStill(null)} /> : null}
      {award ? (
        <Modal title={award.name} onClose={() => setAward(null)}>
          <div class="bio-full">
            <p class="bio-full__p" data-f tabIndex={-1}>{(award.win ? 'Победа' : 'Номинация') + (award.year ? ', ' + award.year : '') + (award.nomination ? ': ' + award.nomination : '')}</p>
            {award.people && award.people.length ? <p class="bio-full__p" data-f tabIndex={-1}>{award.people.join(', ')}</p> : null}
          </div>
        </Modal>
      ) : null}
      {posterOpen && c.poster ? (
        <PosterView path={c.poster} glow={rowPoster()} lo={cardPosterSize()} hi={posterSize(window.innerHeight)} alt={c.title}
          onClose={() => setPosterOpen(false)} />
      ) : null}
      {/* the text and, at its right, the poster (OK opens it full screen): what follows starts below the taller */}
      <div class={'card__top' + (c.poster ? ' card__top--poster' : '')} data-head ref={topRef}>
      <div class={'card__body' + (shown ? '' : ' card__body--wait')}>
        {/* a logo stands for the title: the original name under it is not repeated */}
        {logo ? <img class={'card__logo' + (logoShown ? '' : ' card__logo--loading')} src={img('w500', logo)} alt={c.title}
          onLoad={() => setLogoUp(logo)} onError={() => setBadLogo(logo)} /> : null}
        {logoShown ? null : <h1 class={'card__title' + (titleText ? '' : ' card__title--wait')}>{c.title}</h1>}
        {c.original && titleText ? <div class="card__orig">{c.original}</div> : null}
        <div class="card__meta">
          {ages.map((a) => <span key={a} class="card__badge card__badge--age">{a}</span>)}
          {badges.map((b) => <span key={b} class="card__badge">{b}</span>)}
          {meta.length ? <span>{meta.join(' · ')}</span> : null}
        </div>
        {nextEp && !nextLate ? <div class="card__next">{nextEp}</div> : null}
        <div class={'card__ratings' + (rated ? '' : ' card__ratings--wait')}><RatingChips r={kp} tmdb={other ? undefined : c.rating} tmdbVotes={card ? card.votes : undefined} /></div>
        <Reactions item={c} />
        {/* down from the buttons: the plot when it opens (cut), else the chosen season (a season begun: its episode to
            land on) — never an episode past them */}
        <div class="card__buttons" data-line data-entry ref={buttonsRef} data-down={'.card__overview[data-f], ' + toEpisodes}>
          {cont ? <Button primary autofocus icon="▶" onClick={cont.run}>{cont.label}</Button> : null}
          <Button primary={!cont} autofocus={!cont} icon={cont ? undefined : '▶'} onClick={() => (c.type === 'tv' ? watch(season || undefined) : watch())}>
            Смотреть
          </Button>
          <Button icon={marked ? <IconBookmark /> : <IconBookmarkEmpty />} title={marked ? 'В закладках' : 'В закладки'}
            onClick={() => setMarked(bookmarks.toggle(c))} />
          {plotButton && card && card.overview ? <Button icon={<IconInfo />} onClick={() => setPlotWindow(true)}>Описание</Button> : null}
          {hasTrailer ? <Button icon="🎬" onClick={openTrailer}>Трейлер</Button> : null}
        </div>
        {/* under the buttons: they stay where the eye and the remote are, the text reads after them */}
        {nextEp && nextLate ? <div class="card__next">{nextEp}</div> : null}
        {card && card.tagline ? <div class="card__tagline">{card.tagline}</div> : null}
        {card && card.overview && plotUnder ? (
          <p class={'card__overview' + (plotOpen ? '' : ' card__overview--clamp') + (isTV && plotCut ? ' card__overview--stop' : '')}
            ref={plotRef} data-f={isTV && plotCut ? '' : undefined} tabIndex={isTV && plotCut ? -1 : undefined}
            data-line={isTV && plotCut ? '' : undefined} data-down={toEpisodes} data-up=".card__buttons .btn" data-exact
            onClick={isTV && plotCut ? () => setPlotWindow(true) : undefined}>{card.overview}</p>
        ) : null}
        {!isTV && card && card.overview && plotUnder && (plotCut || plotOpen) ? (
          <div class="card__more">
            <Button onClick={() => setPlotOpen((x) => !x)}>{plotOpen ? 'Свернуть' : 'Читать дальше'}</Button>
          </div>
        ) : null}
        {!card && !error ? <Spinner /> : null}
        {error ? <div class="error">{error}</div> : null}
      </div>
      {/* the poster is the button that opens it full screen: left of «Смотреть» on the remote (no button «Постер» of its own) */}
      {c.poster ? (
        <button class="card__poster" data-f={settings.get().cardPoster !== false ? '' : undefined} tabIndex={-1} title="Постер"
          data-right=".card__buttons .btn" data-across
          onClick={() => setPosterOpen(true)}>
          <Progressive path={c.poster} lo={rowPoster()} hi={cardPosterSize()} />
          {ages.length ? <span class="card__ages">{ages.map((a) => <span key={a} class="card__age">{a}</span>)}</span> : null}
        </button>
      ) : null}
      </div>

      {rest && card && card.seasons && card.seasons.length ? (
        <div class="seasons">
          {/* the way back as the way down: the seasons, the plot (when it is a stop), «Смотреть» — the same at any season */}
          <div class="seasons__tabs" data-line data-up={plotStop ? '.card__overview[data-f]' : '.card__buttons .btn'} data-down=".episodes [data-land]" data-exact>
            {(settings.get().seasonsNewFirst ? [...card.seasons].reverse() : card.seasons).map((s) => (
              // one season: its tab a label, the remote goes from the buttons straight to the episodes
              <button key={s.n} class={'tab' + (s.n === season ? ' tab--on' : '')} data-f={oneSeason ? undefined : ''} tabIndex={-1} onClick={() => setSeason(s.n)}>
                {s.name || 'Сезон ' + s.n}
              </button>
            ))}
          </div>
          {/* Up from any episode: the chosen season (the nearest above was the buttons for the ones right of the tabs).
              On a TV the tabs' last row stays in sight over a focused episode (data-lead: nav.ts leadOf) */}
          <div class="episodes__clip" data-up={oneSeason ? (plotStop ? '.card__overview[data-f]' : '.card__buttons .btn') : '.seasons__tabs .tab--on'} data-exact data-lead=".seasons__tabs > :last-child">
          <div class="episodes" key={season} ref={episodesRef} data-line data-track>
            {episodes === null ? <Spinner /> : <Near key={season} list={settings.get().episodesNewFirst ? [...episodes].reverse() : episodes} at={(e) => e.n === landOn} draw={(e) => {
              const seen = last && last.season === season && last.episode === e.n
              // down from the seasons (one season: from the buttons) lands here — never the one that happens to stand
              // under the season's tab
              const land = e.n === landOn
              return (
                <div key={e.n} class={'episode' + (seen ? ' episode--last' : '')} data-f tabIndex={-1} data-land={land ? '' : undefined}
                  onClick={() => watch(season, e.n)} ref={longPress(() => setEpMenu(e))}
                  onContextMenu={(ev) => { ev.preventDefault(); setEpMenu(e) }}>
                  <div class="episode__img">
                    {/* no frame of its own (a series Kinopoisk alone knows, an episode not out yet): a screenshot of its
                        release (KinoDB), else the series' backdrop, dimmed */}
                    {e.still ? <img src={img('w300', e.still)} decoding="async" alt="" />
                      : card && card.shots && card.shots.length ? <img src={img('w300', card.shots[(e.n - 1) % card.shots.length])} decoding="async" alt="" />
                      : c.backdrop ? <img class="episode__fill" src={img('w300', c.backdrop)} decoding="async" alt="" /> : null}
                    <span class="episode__n">{e.n}</span>
                    {epMarks.part(c, season, e.n) >= 1 ? <Check small /> : null}
                    <WatchBar part={epMarks.part(c, season, e.n)} />
                  </div>
                  <div class="episode__name">{e.name}</div>
                  <div class="episode__date">{e.date ? e.date.split('-').reverse().join('.') : ''}</div>
                  {e.overview ? <div class="episode__plot">{e.overview}</div> : null}
                </div>
              )
            }} />}
          </div>
          </div>
        </div>
      ) : null}

      {/* one row: TMDB's people (else Kinopoisk's), then Kinopoisk's dubbing (by Kinopoisk's id: their page there) */}
      {rest && card && settings.get().cardPeople !== false && (tmdbPeople.length || kpCrew.length || kpDub.length) ? (
        <Strip title={tmdbPeople.length || kpCrew.length ? 'Персоны' : 'Дубляж'} class="card__actors" listClass="card__actors-list">
          {tmdbPeople.map((g) => (
            <div key={'t:' + g.title} class="pgroup">
              <div class="pgroup__title">{g.title}</div>
              <div class="pgroup__list">
                {g.list.map((a) => <PersonTile key={a.id || a.kp || a.name} kp={a.kp} p={{ id: a.id, name: a.name, photo: a.photo, known: a.role }} />)}
              </div>
            </div>
          ))}
          {[...kpCrew, ...kpDub].map((g) => (
            <div key={'k:' + g.title} class="pgroup">
              <div class="pgroup__title">{g.title}</div>
              <div class="pgroup__list">
                {g.list.map((a, i) => <PersonTile key={a.id + ':' + i} kp={a.id} p={{ id: 0, name: a.name, photo: a.photo, known: a.role }} />)}
              </div>
            </div>
          ))}
        </Strip>
      ) : null}
      {showFacts && facts.some((f) => !f.blooper) ? (
        <Strip title="Знаете ли вы, что…" class="card__facts" listClass="card__facts-list">
          {facts.filter((f) => !f.blooper).map((f, i) => <FactTile key={i} f={f} onOpen={() => setFact(f)} />)}
        </Strip>
      ) : null}
      {showFacts && facts.some((f) => f.blooper) ? (
        <Strip title="Ошибки в фильме" class="card__facts" listClass="card__facts-list">
          {facts.filter((f) => f.blooper).map((f, i) => <FactTile key={i} f={f} onOpen={() => setFact(f)} />)}
        </Strip>
      ) : null}
      {stills.length ? (
        <Strip title="Кадры" class="card__stills" listClass="card__stills-list">
          {stills.map((x, i) => (
            <button key={i} class="still" data-f tabIndex={-1} onClick={() => setStill(x)}>
              <img src={x.small} decoding="async" loading={i > 6 ? 'lazy' : undefined} alt="" />
            </button>
          ))}
        </Strip>
      ) : null}
      {awards.length ? (
        <Strip title="Награды и номинации" class="card__facts" listClass="card__facts-list">
          {awards.map((a, i) => (
            <div key={i} class={'fact award' + (a.win ? ' award--win' : '')} data-f tabIndex={-1} onClick={() => setAward(a)}>
              <div class="award__name">{a.win ? '🏆 ' : ''}{a.name}{a.year ? ', ' + a.year : ''}</div>
              {a.nomination ? <div class="award__nom">{a.nomination}</div> : null}
              {a.people && a.people.length ? <div class="award__who">{a.people.slice(0, 3).join(', ')}</div> : null}
            </div>
          ))}
        </Strip>
      ) : null}
      {info.length ? (
        <Strip title="Подробности" class="card__details" listClass="card__details-list">
          {info.map((x) => (
            <div key={x.label} class="detail" data-f tabIndex={-1}>
              <div class="detail__label">{x.label}</div>
              <div class="detail__value">{x.value}</div>
            </div>
          ))}
        </Strip>
      ) : null}
      {kpLinked.length ? <div class="card__related"><Row title="Сиквелы, приквелы и ремейки" items={kpLinked} /></div> : null}
      {card && showRelated && card.related && card.related.length ? <div class="card__related"><Row title="Похожие" items={card.related} /></div> : null}
      {kpSimilar.length ? <div class="card__related"><Row title="Похожие на Кинопоиске" items={kpSimilar} /></div> : null}
      {fact ? (
        <Modal title={fact.blooper ? 'Ошибка в фильме' : 'Знаете ли вы, что…'} wide onClose={() => setFact(null)}>
          <div class="bio-full">
            {fact.text.split(/\n\s*\n/).filter((x) => x.trim()).map((x, i) => <p key={i} class="bio-full__p" data-f tabIndex={-1}>{x.trim()}</p>)}
          </div>
        </Modal>
      ) : null}

      {trailerFull ? <TrailerView id={trailerFull} onClose={() => setTrailerFull('')} /> : null}
    </div>
  )
}

// TrailerBg: a YouTube trailer behind the card — silent unless the device wants its sound, looped, no controls, covering the screen (a 16:9 frame larger
// than it), faded in over the backdrop and dimmed (its picture cannot be measured: another site's) to about a fifth of
// its brightness over the dark page
function TrailerBg(p: { id: string; tall: boolean; show: boolean; sound: boolean; onPlay: () => void }) {
  return p.id.startsWith('kp:') ? <KpTrailerBg {...p} /> : <YouTubeTrailerBg {...p} />
}

// KpTrailerBg: Kinopoisk's trailer from its HLS stream through the server (hls.js; Safari plays HLS itself) — the
// same frame as YouTube's, shown once the video plays; with its sound if wanted and allowed, else silent
function KpTrailerBg({ id, tall, show, sound, onPlay }: { id: string; tall: boolean; show: boolean; sound: boolean; onPlay: () => void }) {
  const [playing, setPlaying] = useState(false)
  const ref = useRef<HTMLVideoElement>(null)
  useEffect(() => {
    const v = ref.current
    if (!v) return
    return playHls(v, '/m/ratings/kp/trailer/' + encodeURIComponent(id.slice(3)) + '/index.m3u8', !sound)
  }, [id])
  // fading out (the viewer did something): its sound stops at once, not with the picture 2 s later
  useEffect(() => {
    if (!show && ref.current) ref.current.muted = true
  }, [show])
  return (
    <div class={'card__trailer' + (tall ? ' card__trailer--tall' : '') + (playing && show ? ' card__trailer--on' : '')} aria-hidden="true">
      <video ref={ref} poster={noPoster} playsInline loop preload="auto" tabIndex={-1} disablePictureInPicture
        onPlaying={() => { if (!playing) { setPlaying(true); onPlay() } }}
        onEnded={(e) => { const v = e.currentTarget; v.currentTime = 0; v.play().catch(() => {}) }} />
    </div>
  )
}

// YouTubeTrailerBg: a TMDB trailer from YouTube in its embedded player
function YouTubeTrailerBg({ id, tall, show, sound, onPlay }: { id: string; tall: boolean; show: boolean; sound: boolean; onPlay: () => void }) {
  const [playing, setPlaying] = useState(false)
  // with its sound: a browser may refuse to start a video with sound by itself (our app's WebView lets it), and
  // YouTube then waits, saying nothing of buffering — 8 s like that, it starts again silent; one that buffers (a slow
  // box) is left to start
  const [muted, setMuted] = useState(!sound)
  const trying = useRef(false) // YouTube said it buffers or plays
  const ref = useRef<HTMLIFrameElement>(null)
  const on = playing && show
  useEffect(() => {
    if (muted || playing) return
    const t = setTimeout(() => { if (!trying.current) setMuted(true) }, 8000)
    return () => clearTimeout(t)
  }, [muted, playing])
  // fading out (the viewer did something): its sound stops at once, not with the picture 2 s later
  useEffect(() => {
    if (!show && !muted) ref.current?.contentWindow?.postMessage(JSON.stringify({ event: 'command', func: 'mute', args: [] }), '*')
  }, [show])
  // YouTube's player says what it does (enablejsapi: its messages once asked to «listen»): shown only once it plays —
  // its title, its spinner, an error (a video that may not be embedded) never seen
  useEffect(() => {
    const msg = (e: MessageEvent) => {
      if (!ref.current || e.source !== ref.current.contentWindow) return
      const state = ytState(e.data)
      if (state === 1 || state === 3) {
        if (!trying.current) markYoutube(true)
        trying.current = true
      }
      if (state === 1) setTimeout(() => { setPlaying(true); onPlay() }, 1200) // its title fades by then
    }
    window.addEventListener('message', msg)
    // nothing from YouTube in 20 s (a slow box buffers by then, and says so): out of reach on this device (youtube.ts)
    const t = setTimeout(() => { if (!trying.current) markYoutube(false) }, 20000)
    return () => { window.removeEventListener('message', msg); clearTimeout(t) }
  }, [])
  const listen = () => ref.current?.contentWindow?.postMessage(JSON.stringify({ event: 'listening', id: 1, channel: 'widget' }), '*')
  const src = 'https://www.youtube-nocookie.com/embed/' + encodeURIComponent(id) + '?autoplay=1&mute=' + (muted ? 1 : 0) + '&controls=0&loop=1&playlist=' +
    encodeURIComponent(id) + '&modestbranding=1&playsinline=1&rel=0&iv_load_policy=3&disablekb=1&fs=0&enablejsapi=1&origin=' +
    encodeURIComponent(location.origin)
  return (
    <div class={'card__trailer' + (tall ? ' card__trailer--tall' : '') + (on ? ' card__trailer--on' : '')} aria-hidden="true">
      {/* the referrer YouTube wants of an embed (the page sends none: «Error 153») */}
      <iframe ref={ref} src={src} tabIndex={-1} allow="autoplay; encrypted-media" title="" referrerpolicy="strict-origin-when-cross-origin"
        onLoad={() => { listen(); setTimeout(listen, 1000) }} />
    </div>
  )
}

// RatingChips: a title's ratings, each with its site's mark — КП, IMDb, TMDB, Rotten Tomatoes, Metacritic, Letterboxd
// (the card's and the home screen's hero)
export function RatingChips({ r: all, tmdb: tmdbAll, tmdbVotes }: { r: Ratings | null; tmdb?: number; tmdbVotes?: number }) {
  // the sites this device hides (Settings → Интерфейс → Рейтинги)
  const hidden = new Set(settings.get().ratingsHidden || [])
  const r = all && {
    ...all,
    kp: hidden.has('kp') ? undefined : all.kp, imdb: hidden.has('imdb') ? undefined : all.imdb,
    rt: hidden.has('rt') ? undefined : all.rt, rt_audience: hidden.has('rt') ? undefined : all.rt_audience,
    mc: hidden.has('mc') ? undefined : all.mc, letterboxd: hidden.has('lb') ? undefined : all.letterboxd,
  }
  const tmdb = hidden.has('tmdb') ? undefined : tmdbAll
  return (
    <>
      {r && r.kp ? <span class="rating rating--kp"><b>КП</b> <span>{r.kp.toFixed(1)}</span>{r.kp_votes ? <i>{votes(r.kp_votes)}</i> : null}</span> : null}
      {r && r.imdb ? <span class="rating rating--imdb"><b>IMDb</b> <span>{r.imdb.toFixed(1)}</span>{r.imdb_votes ? <i>{votes(r.imdb_votes)}</i> : null}</span> : null}
      {tmdb ? <span class="rating rating--tmdb"><b>TMDB</b> <span>{tmdb.toFixed(1)}</span>{tmdbVotes ? <i>{votes(tmdbVotes)}</i> : null}</span> : null}
      {r && (r.rt || r.rt_audience) ? (
        <span class="rating rating--rt" title={'Rotten Tomatoes' + (r.rt ? ': критики ' + r.rt + '%' + (r.rt_fresh ? ' («свежий»)' : '') : '') + (r.rt_audience ? ', зрители ' + r.rt_audience + '%' : '')}>
          <b>RT</b>
          {r.rt ? <span class="rating__part">{r.rt >= 60 ? '🍅' : '🤢'}{r.rt}%</span> : null}
          {r.rt_audience ? <span class="rating__part">🍿{r.rt_audience}%</span> : null}
        </span>
      ) : null}
      {r && r.mc ? <span class={'rating rating--mc rating--mc-' + (r.mc >= 61 ? 'good' : r.mc >= 40 ? 'mixed' : 'bad')} title="Metacritic: критики"><b>MC</b> <span>{r.mc}</span></span> : null}
      {r && r.letterboxd ? <span class="rating rating--lb" title="Letterboxd"><b>LB</b> <span>{r.letterboxd.toFixed(1)}</span></span> : null}
    </>
  )
}

// cardPosterSize: the poster at the right of a card, as tall as it shows on this screen
const cardPosterSize = () => posterSize(Math.min(window.innerHeight * 0.64, 42 * parseFloat(getComputedStyle(document.documentElement).fontSize)))

// Shade: the shade over the card's frame. Below the card's head (the seasons, the people, the related) it is deep — a
// busy still behind rows of faces and posters read badly — and so as soon as the focus goes past the head, not only
// once the head is scrolled away. On its own: as the card's state it made the whole card again at that very step, all
// its episodes and people. below: told to the card (no trailer starts there)
function Shade({ head, below }: { head: RefObject<HTMLDivElement | null>; below: { current: boolean } }) {
  const [scrolled, setScrolled] = useState(false)
  const [focusDeep, setFocusDeep] = useState(false)
  const deep = scrolled || focusDeep
  below.current = deep
  useEffect(() => {
    const el = head.current
    if (!el || typeof IntersectionObserver !== 'function') return
    const io = new IntersectionObserver(([e]) => setScrolled(e.intersectionRatio < 0.5), { threshold: [0, 0.5, 1] })
    io.observe(el)
    return () => io.disconnect()
  }, [])
  useEffect(() => {
    const top = head.current
    const card = top && top.closest('.card')
    if (!top || !card) return
    const on = (e: FocusEvent) => {
      const el = e.target as HTMLElement
      if (card.contains(el)) setFocusDeep(!top.contains(el))
    }
    document.addEventListener('focusin', on)
    return () => document.removeEventListener('focusin', on)
  }, [])
  return <div class={'card__shade' + (deep ? ' card__shade--deep' : '')} />
}

// Near: a season's episodes on a TV — the ones near the focus only (at: where it comes down to), the room of the others
// held at both ends: a season of 500 (an anime's) held a TV still as the card opened, and slowed every step on it
const nearBy = 16
function Near({ list, at, draw }: { list: Episode[]; at: (e: Episode) => boolean; draw: (e: Episode) => ComponentChildren }) {
  const land = Math.max(0, list.findIndex(at))
  const [mid, setMid] = useState(land)
  const start = useRef<HTMLDivElement>(null)
  const all = !isTV || list.length <= 3 * nearBy
  const from = all ? 0 : Math.max(0, Math.min(mid, list.length - 1) - nearBy)
  const to = all ? list.length : Math.min(list.length, mid + nearBy + 1)
  useEffect(() => { // the history came in, an episode was marked: elsewhere to land, unless the viewer is among them
    const line = start.current && start.current.parentElement
    if (line && !line.contains(document.activeElement)) setMid(land)
  }, [land])
  useEffect(() => {
    const line = start.current && start.current.parentElement
    if (!line || all) return
    const on = (e: FocusEvent) => {
      const el = (e.target as HTMLElement).closest('.episode')
      const n = el ? [...line.querySelectorAll('.episode')].indexOf(el) : -1
      if (n < 0) return
      if ((from > 0 && n < 8) || (to < list.length && to - from - n <= 8)) setMid(from + n)
    }
    line.addEventListener('focusin', on)
    return () => line.removeEventListener('focusin', on)
  }, [all, from, to, list.length])
  if (all) return <>{list.map(draw)}</>
  // an episode's width and the gap after it (style.css .episode, .episodes)
  const room = (n: number) => ({ flex: 'none', width: `calc(${n} * 18.2rem - 1.2rem)`, display: n ? undefined : 'none' })
  return (
    <>
      <div ref={start} key="start" style={room(from)} />
      {list.slice(from, to).map(draw)}
      {/* none at the end: the line ends with its last episode (nav.ts slide measures the last child) */}
      {to < list.length ? <div key="end" style={room(list.length - to)} /> : null}
    </>
  )
}
