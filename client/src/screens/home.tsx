import { useAmbient } from '../ui/ambient'
import type { VNode } from 'preact'
import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks'
import { api, type Item, type Row as RowT } from '../api'
import { bookmarks, history, settings, timecodes, episodes, whereIn } from '../store'
import { arrangeBy, homeRows } from '../menu'
import { Button, Modal, Row, Spinner } from '../ui/parts'
import { ErrorView } from '../ui/errors'
import { go } from '../router'
import { rowsMoved } from '../nav'
import { resumeOf } from './card'
import { readKept, writeKept } from '../kept'
import { caughtUp } from '../airing'
import { isSeen, markSeen, seriesDone } from '../ui/seen'

// Home is the home screen, or a catalog section (cat): rows of posters over the background gradient

// firstPages: a screen's first page of rows as it last came (by section and genre), for this run of the app — a
// section opened again (each opening is a new screen) draws it at once instead of a spinner that flashed for the
// moment the server took, the rows jumping under it; older than half an hour, it is asked again
const firstPages = new Map<string, { rows: RowT[]; more: boolean; at: number }>()
const firstPageFresh = 30 * 60 * 1000

// upcomingKept: the last answer on the series finished up to an episode (their next episodes) — of this run of the app,
// at its start of the last one (kept.ts)
type UpcomingMap = Record<string, { date?: string; s?: number; e?: number; ended?: boolean }>
type UpcomingAnswer = { ids: string; v: UpcomingMap; at: number }
let upcomingKept: UpcomingAnswer | null = null

export function Home({ active, cat, genre, title }: { active: boolean; cat?: string; genre?: string; title?: string }) {
  const pageKey = (cat || '') + '|' + (genre || '')
  const kept = firstPages.get(pageKey)
  const warm = kept && Date.now() - kept.at < firstPageFresh ? kept : undefined
  const [rows, setRows] = useState<RowT[] | null>(warm ? warm.rows : null)
  const [error, setError] = useState<unknown>(null)
  // rows come a page (6) at a time, the next one as the viewer nears the end (within two screens)
  const next = useRef(warm ? { page: 1, more: warm.more, busy: false, shown: true, queued: new Set<string>() } : { page: 0, more: true, busy: false, shown: false, queued: new Set<string>() })
  // the spinner only for a wait one notices (a quick answer drew it for a blink)
  const [slow, setSlow] = useState(false)
  useEffect(() => {
    const t = window.setTimeout(() => setSlow(true), 400)
    return () => window.clearTimeout(t)
  }, [])
  const end = useRef<HTMLDivElement>(null)
  const [, refresh] = useState(0)
  // the focused title's frame behind the rows (ui/ambient.ts)
  const glow = useAmbient(active)
  // a row drawn already whose titles are the same is not gone through again: each answer of the app's start (a dozen of
  // them) redrew every poster of every row, right as the viewer began to walk them
  const drawn = useRef(new Map<string, { items: Item[]; el: VNode }>())
  const same = (id: string, items: Item[], make: () => VNode): VNode => {
    const d = drawn.current.get(id)
    if (d && d.items === items) return d.el
    const el = make()
    drawn.current.set(id, { items, el })
    return el
  }

  // the home screen in the user's order: «Подборки» hidden — no more pages once the fixed rows are in
  const s = settings.get()
  const layout = cat ? null : arrangeBy(homeRows, s.homeOrder, s.homeHidden).map((x) => x.id)
  const fixedIds = new Set(homeRows.map((x) => x.id))
  const loadMore = () => {
    const n = next.current
    if (!n.more || n.busy) return
    const s = settings.get()
    if (!cat && (s.homeHidden || []).includes('mix') && n.page >= 2) return
    n.busy = true
    api.home(cat, n.page, genre).then((r) => {
      if (n.page === 0) firstPages.set(pageKey, { rows: r.rows, more: r.more, at: Date.now() })
      n.page++
      n.more = r.more
      // a page's rows one at a time (the first page at once): six rows of posters drawn in one go held a TV box
      // still for half a second, right as the viewer neared the end
      const first = !n.shown
      n.shown = true
      if (first) {
        n.busy = false
        setRows((prev) => [...(prev || []), ...r.rows])
        return
      }
      n.queued = new Set(r.rows.map((x) => x.id)) // in, not drawn yet (the rows after them wait: render)
      const add = (i: number) => {
        if (i >= r.rows.length) {
          n.busy = false
          return
        }
        n.queued.delete(r.rows[i].id)
        setRows((prev) => [...(prev || []), r.rows[i]])
        window.setTimeout(() => add(i + 1), 80)
      }
      add(0)
    }, (e) => {
      n.busy = false
      if (!n.page) setError(e)
    })
  }
  useEffect(() => {
    if (!warm) loadMore() // a kept first page: the next ones as the viewer nears the end, as always
  }, [])
  // the end of the rows near the screen: the next page (and again if a page came back short)
  useEffect(() => {
    const el = end.current
    const screen = el && el.closest('.screen')
    if (!el || !screen) return
    const io = new IntersectionObserver((e) => { if (e[0].isIntersecting) loadMore() }, { root: screen, rootMargin: '0px 0px 200% 0px' })
    io.observe(el)
    return () => io.disconnect()
  }, [rows])
  // local rows change while the viewer is elsewhere
  useEffect(() => {
    if (active) refresh((n) => n + 1)
  }, [active])
  // whether a series that is over was watched to its end has become known (seen.ts): «Продолжить просмотр» again
  useEffect(() => {
    if (cat) return
    const again = () => refresh((n) => n + 1)
    window.addEventListener('kg-seen', again)
    return () => window.removeEventListener('kg-seen', again)
  }, [])
  // the rows rearranged in Settings: redraw
  useEffect(() => {
    const again = () => {
      drawn.current.clear() // the posters' size, their ratings
      refresh((n) => n + 1)
    }
    window.addEventListener('kg-settings', again)
    return () => window.removeEventListener('kg-settings', again)
  }, [])

  // the series watched lately: their next episodes (when they air), to tell the ones caught up with. A series finished
  // up to an episode stays out of «Продолжить просмотр» until the answer comes: drawn first and taken out a moment
  // later, it jumped out of the row under the viewer's eyes. So the answer is kept, between the app's runs too
  // (upcomingKept), and asked for all of them, not the finished ones alone: an episode finished last is known already
  const past = cat ? [] : history.list().map((w) => whereIn(w)) // the episodes marked watched by hand counted in
  const old = Date.now() - 60 * 24 * 3600 * 1000 // not touched for two months: not in the row, nothing to ask
  const lateTv = past.filter((w) => w.item.type === 'tv' && !w.hidden && w.at >= old)
  const askTv = [...lateTv.filter((w) => w.done), ...lateTv.filter((w) => !w.done)].map((w) => w.item.id).slice(0, 60).join(',')
  const [upc, setUpc] = useState<UpcomingAnswer | null>(() => upcomingKept || (cat ? null : upcomingKept = readKept<UpcomingAnswer>('upcoming')))
  const answered = new Set(upc ? upc.ids.split(',') : []) // the series the answer covers
  const upcoming = upc ? upc.v : {}
  useEffect(() => {
    if (!active || !askTv) return
    const ids = askTv
    const done = (v: UpcomingMap, came = true) => {
      upcomingKept = { ids, v, at: Date.now() }
      if (came) writeKept('upcoming', upcomingKept)
      setUpc(upcomingKept)
    }
    // asked again each time the screen comes back (a new episode out brings the series back), a kept answer drawn meanwhile
    api.nextEpisodes(ids.split(',').map((x) => (/^\d+$/.test(x) ? Number(x) : x))).then((v) => done(v), () => done(upc ? upc.v : {}, false))
  }, [active, askTv])
  // the viewer's own rows only on the home screen; "continue" says where each was left. Not in it: what the viewer
  // took out or marked watched (a long OK on the poster), a film watched to the end, a series caught up with (its
  // finished episode is the last out: the next one airs later), a start that went nowhere — under 3 minutes in the
  // built-in player (the box's player and an app say nothing of where they stopped: those stay) — and what was not
  // touched for two months (all of it stays in the history)
  const watched = past.filter((w) => {
    if (w.hidden || w.at < old) return false
    if (w.done && w.item.type === 'tv' && (!answered.has(String(w.item.id)) || caughtUp(w, upcoming[w.item.id]))) return false
    if (w.done && w.item.type !== 'tv') return false
    // a series with episodes left; out until it is known that it has (isSeen asks): the schedule may name no next one,
    // or on its day the very episode just watched
    if (w.done) return !isSeen(w.item) && seriesDone(w, true) === false
    const tc = w.hash && w.file !== undefined ? timecodes.get(w.hash, w.file) : undefined
    if (tc && tc.d && tc.t / tc.d > 0.92 && w.item.type !== 'tv') return false
    // a series being watched stays, however short the last start was
    if (w.item.type === 'tv' && episodes.begun(w.item)) return true
    if (tc) return tc.t >= 180
    // the box's player or an app: it says nothing of how far — kept; the built-in one: under 10 s; an entry from
    // before the player was noted: kept as it was
    return w.outside !== false
  }).slice(0, 20)
  const [menuOf, setMenuOf] = useState<Item | null>(null)
  const cont = watched.map((w) => w.item)
  const contNotes: Record<string, { text: string }> = {}
  for (const w of watched) {
    const at = resumeOf(w)
    const ep = w.episode ? (w.season ? 'S' + w.season + 'E' + w.episode : 'серия ' + w.episode) : ''
    const text = [ep && w.done ? ep + ' ✓' : ep, at ? Math.floor(at / 60) + ' мин' : ''].filter(Boolean).join(' · ')
    if (text) contNotes[w.item.type + ':' + w.item.id] = { text }
  }
  const marks = cat ? [] : bookmarks.list().slice(0, 20)
  // once a day on this device: the markers (the intro's, the credits') of the series being watched asked ahead — the
  // season it is at and the next one — so «Пропустить заставку» is there at once
  useEffect(() => {
    if (cat || !active) return
    const day = new Date().toISOString().slice(0, 10)
    if (localStorage.getItem('kg_marks_warm') === day) return
    localStorage.setItem('kg_marks_warm', day)
    const items: string[] = []
    for (const w of history.list()) {
      if (w.item.type !== 'tv' || w.hidden || w.at < Date.now() - 60 * 24 * 3600 * 1000 || !w.season) continue
      items.push(String(w.item.id) + ':' + w.season, String(w.item.id) + ':' + (w.season + 1))
    }
    api.warmMarkers(items)
  }, [active])
  // «Скоро выйдет»: the release calendar (KinoDB), the day over each poster
  const [soon, setSoon] = useState<(Item & { date: string })[]>([])
  useEffect(() => {
    if (cat || !active || soon.length) return
    api.calendar(45).then((l) => setSoon(l.slice(0, 40)), () => {})
  }, [active])
  const soonNotes = () => {
    const out: Record<string, { text: string }> = {}
    for (const i of soon) {
      out[i.type + ':' + i.id] = { text: new Date(i.date + 'T12:00:00').toLocaleDateString('ru-RU', { day: 'numeric', month: 'short' }).replace('.', '') }
    }
    return out
  }

  // moreOf: a row's «Ещё» — a person's row opens the person's page (all their works), the others the row whole
  const moreOf = (r: RowT): (() => void) | undefined => {
    const person = /_p(\d+)$/.exec(r.id)
    if (person && r.photo) return () => go({ name: 'person', id: +person[1], title: r.title })
    if (!r.more) return undefined
    return () => go({ name: 'row', cat: cat || '', genre: genre || '', id: r.id, title: r.title })
  }

  // Kinopoisk's collections (the master's): the rows the viewer's order holds, asked once each
  const [kpRows, setKpRows] = useState<Record<string, Item[]>>({})
  useEffect(() => {
    if (cat || !active || !layout) return
    for (const id of layout) {
      if (!id.startsWith('kp:') || kpRows[id]) continue
      api.kpCollection(id.slice(3), 40).then((r) => setKpRows((x) => ({ ...x, [id]: r.items })), () => setKpRows((x) => ({ ...x, [id]: [] })))
    }
  }, [active])

  // a first start on this device: which series go on is not known yet — the rows under «Продолжить просмотр» wait for the
  // answer (2.5 s at most), else it came in above the focused row
  const [late, setLate] = useState(false)
  useEffect(() => {
    if (cat) return
    const t = window.setTimeout(() => setLate(true), 2500)
    return () => window.clearTimeout(t)
  }, [])
  const unsure = !cat && !late && lateTv.some((w) => w.done && (!upc || seriesDone(w, true) === undefined))

  // rows that came late all the same (a document, the calendar, a collection): the focus and the page follow (nav.ts)
  const root = useRef<HTMLDivElement>(null)
  const drawnRows = useRef('')
  useLayoutEffect(() => {
    const el = root.current
    if (!el || cat) return
    const now = [cont.map((i) => i.type + i.id).join(), marks.map((i) => i.type + i.id).join(), ...Array.from(el.querySelectorAll('.row__title')).map((t) => t.textContent)].join('|')
    const was = drawnRows.current
    drawnRows.current = now
    // only the ones added at the end: nothing moved
    if (was && !now.startsWith(was)) rowsMoved(el.closest('.screen'))
  })

  let waiting = false // a row of the viewer's order not in yet: the rows after it wait (render)
  return (
    <div class="home home--section" ref={root}>
      {/* a section's name over its rows (a computer: on a TV only the room under the bar); the home screen's none —
          its rows say what they are */}
      <h1 class="home__section">{title || ''}</h1>
      <div class="rows">
        {(layout || ['continue', 'bookmarks', 'mix']).map((id) => {
          if (waiting) return null
          const server = (r: RowT) => same(r.id, r.items, () => <Row key={r.id} title={r.title} items={r.items} onFocus={glow} icon={r.icon} photo={r.photo} wide={r.wide}
            onMore={moreOf(r)} />)
          if (id === 'continue' && unsure) {
            waiting = true
            return null
          }
          if (id === 'continue') return <Row key={id} title="Продолжить просмотр" items={cont} onFocus={glow} notes={contNotes} onMenu={setMenuOf} />
          if (id === 'bookmarks') return <Row key={id} title="Закладки" items={marks} onFocus={glow} />
          if (id === 'calendar') return same(id, soon, () => <Row key={id} title="Скоро выйдет" items={soon} onFocus={glow} notes={soonNotes()} />)
          if (id.startsWith('kp:')) {
            const def = homeRows.find((x) => x.id === id)
            return kpRows[id] ? same(id, kpRows[id], () => <Row key={id} title={def ? def.title : id} items={kpRows[id]} onFocus={glow} />) : null
          }
          // a section (cat) has no layout: all its rows; the home screen — the rest after the fixed ones
          if (id === 'mix') return rows ? rows.filter((r) => !layout || !fixedIds.has(r.id)).map(server) : null
          const r = rows && rows.find((x) => x.id === id)
          // a server row not in yet (the fixed rows come in the first two pages): the rows after it wait for it — they
          // came first and it pushed them down as it came, under the viewer's eyes and the remote
          if (!r && ((next.current.more && next.current.page < 2) || next.current.queued.has(id))) waiting = true
          return r ? server(r) : null
        })}
        <div ref={end} class="rows__end" />
        {menuOf ? (
          <Modal title={menuOf.title} onClose={() => setMenuOf(null)}>
            <Button autofocus onClick={() => { history.hide(menuOf); setMenuOf(null) }}>Убрать из «Продолжить просмотр»</Button>
            <Button onClick={() => { history.seen(menuOf); markSeen(menuOf, true); setMenuOf(null) }}>Отметить просмотренным</Button>
            <Button onClick={() => { history.remove(menuOf); setMenuOf(null) }}>Удалить из истории</Button>
          </Modal>
        ) : null}
        {!rows && !error && slow ? <Spinner text="Загружаю каталог" /> : null}
        {error ? <ErrorView e={error} /> : null}
      </div>
    </div>
  )
}
