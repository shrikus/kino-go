import { useAmbient } from '../ui/ambient'
import { useEffect, useRef, useState } from 'preact/hooks'
import { api, ApiError, sizeText, type Item, type Person, type MasterSettings, type Timing } from '../api'
import { torr } from '../torr'
import { bookmarks, history, searches } from '../store'
import { IconHistory } from '../ui/icons'
import { Button, Grid, SeenButton, Measured, Modal, Placeholder, Spinner } from '../ui/parts'
import { go } from '../router'
import { focus } from '../nav'
import { PersonTile } from './lists'

// refused: the server said no (not an admin, the module off), not that it could not answer
const refused = (e: unknown) => e instanceof ApiError && (e.status === 401 || e.status === 403 || e.status === 404)

export function Search({ initial = '', active }: { initial?: string; active: boolean }) {
  const glow = useAmbient(active, true) // the focused title's frame behind, as on the home screen; till a result has the focus the frame it was opened over stays
  const [text, setText] = useState(initial)
  // KinoDB's titles (the master database's catalog): the only search there is
  const [items, setItems] = useState<Item[] | null>([])
  // KinoDB's people by any word of the name (two letters at least)
  const [people, setPeople] = useState<Person[]>([])
  const [peopleWait, setPeopleWait] = useState(false) // people asked, not answered yet
  // the titles and the people found, a tab each (both found); the titles' first
  const [tab, setTab] = useState<'titles' | 'people'>('titles')
  const [error, setError] = useState('')
  const [past, setPast] = useState(searches.list())
  const timer = useRef(0)
  const input = useRef<HTMLInputElement>(null)
  // a search counts once it is used: Enter in the field, or a result opened
  const keep = () => {
    searches.add(text)
    setPast(searches.list())
  }
  // a past search picked: its results come and the focus goes to the first title (the field only when none is found)
  const jump = useRef(false)
  const titles = useRef<HTMLDivElement>(null)
  const again = (q: string) => {
    jump.current = true
    setText(q)
  }
  useEffect(() => {
    if (!jump.current || items === null || peopleWait) return
    jump.current = false
    const first = titles.current?.querySelector<HTMLElement>('[data-f]')
    if (first) focus(first)
    else input.current?.focus()
  }, [items, peopleWait])

  // typing waits 2 s after the last letter before searching (the old results stay meanwhile, no spinner); Enter or a
  // past search picked searches at once; an older search answering late is dropped. The search answers in tens of ms,
  // so after the typing wait the spinner is held 0.5 s at least: seen, the viewer knows the search went out
  const [waiting, setWaiting] = useState(false)
  const seq = useRef(0)
  const run = (t: string, hold = 0) => {
    clearTimeout(timer.current)
    setWaiting(false)
    const n = ++seq.current
    setItems(null)
    setPeople([])
    setTab('titles')
    const held = new Promise((ok) => setTimeout(ok, hold))
    api.kinodbSearch(t).then((r) => held.then(() => { if (n === seq.current) setItems(r.items) }),
      (e) => held.then(() => { if (n === seq.current) { setItems([]); setError(String(e.message || e)) } }))
    // people by any word of the name: «Питт», «Киану Ривз» (two letters at least)
    const two = [...t].length >= 2
    setPeopleWait(two)
    if (two) {
      api.kinodbPeople(t).then((p) => held.then(() => { if (n === seq.current) { setPeople(p); setPeopleWait(false) } }),
        () => { if (n === seq.current) setPeopleWait(false) })
    }
  }
  useEffect(() => {
    clearTimeout(timer.current)
    setError('')
    const t = text.trim()
    if (!t) {
      seq.current++
      setWaiting(false)
      setPeople([])
      setPeopleWait(false)
      return setItems([])
    }
    if (jump.current || t === initial.trim()) return run(t) // a past search, or the text it was opened with: at once
    setWaiting(true)
    timer.current = window.setTimeout(() => run(t, 500), 2000)
  }, [text])

  return (
    <div class="page">
      <input class="search__input" data-f data-autofocus placeholder="Фильм, сериал или актёр" value={text} ref={input}
        onInput={(e) => setText((e.target as HTMLInputElement).value)} onKeyDown={(e) => { if (e.key === 'Enter') { keep(); if (waiting && text.trim()) run(text.trim()) } }} />
      {!text.trim() && past.length ? (
        <div class="search__recent" data-line>
          <h2 class="search__title">Вы искали</h2>
          {past.map((q) => (
            <button key={q} class="search__past" data-f tabIndex={-1} onClick={() => again(q)}
              onContextMenu={(e) => { e.preventDefault(); searches.remove(q); setPast(searches.list()) }} title="Правый клик — убрать из истории">
              <IconHistory />{q}
            </button>
          ))}
          <button class="search__past search__clear" data-f tabIndex={-1} onClick={() => { searches.clear(); setPast([]) }}>Очистить</button>
        </div>
      ) : null}
      {(() => {
        // both found: a tab each; one: it alone. The titles are not shown before the people are in (a tab came in
        // over results already shown and moved them)
        if (items === null || peopleWait) return <Spinner />
        const both = items.length > 0 && people.length > 0
        const cur = both ? tab : items.length ? 'titles' : 'people'
        return (
          <>
            {both ? (
              <div class="tabsrow search__tabs" data-line>
                <button class={'tab' + (cur === 'titles' ? ' tab--on' : '')} data-f tabIndex={-1} onClick={() => setTab('titles')}>
                  Фильмы и сериалы<span class="tab__n">{items.length}</span>
                </button>
                <button class={'tab' + (cur === 'people' ? ' tab--on' : '')} data-f tabIndex={-1} onClick={() => setTab('people')}>
                  Персоны<span class="tab__n">{people.length}</span>
                </button>
              </div>
            ) : null}
            {cur === 'people' && people.length ? (
              <div class="search__results" onClickCapture={keep}>
                <div class="persons" data-line>{people.map((p) => <PersonTile key={p.id} p={p} />)}</div>
              </div>
            ) : null}
            {cur === 'titles' && items.length ? (
              <div class="search__results" onClickCapture={keep} ref={titles}>
                <Grid items={items} onFocus={glow} />
              </div>
            ) : null}
          </>
        )
      })()}
      {error ? <div class="error">Поиск не удался: {error}</div> : items && !items.length && !people.length && !peopleWait && text.trim() && !waiting ? <div class="muted">Ничего не нашлось</div> : null}
    </div>
  )
}

export function Library({ tab, active }: { tab: 'bookmarks' | 'history'; active: boolean }) {
  const glow = useAmbient(active) // the focused title's frame behind, as on the home screen
  const [, refresh] = useState(0)
  useEffect(() => {
    if (active) refresh((n) => n + 1)
  }, [active])
  const items = tab === 'bookmarks' ? bookmarks.list() : history.list().map((w) => w.item)
  // a long OK, a right click or a long touch on a poster: its menu (as «Продолжить просмотр» on the home screen)
  const [menuOf, setMenuOf] = useState<Item | null>(null)
  const act = (f: (i: Item) => void) => () => {
    if (menuOf) f(menuOf)
    setMenuOf(null)
    refresh((n) => n + 1)
  }
  // series: when their next episode comes (a new one: lit), or that they are over
  const [notes, setNotes] = useState<Record<string, { text: string; hot?: boolean }>>({})
  const tvIds = items.filter((i) => i.type === 'tv').map((i) => i.id)
  useEffect(() => {
    if (!active || !tvIds.length) return
    api.nextEpisodes(tvIds).then((r) => {
      const today = new Date().toISOString().slice(0, 10)
      const out: Record<string, { text: string; hot?: boolean }> = {}
      for (const [id, n] of Object.entries(r)) {
        const ep = n.s && n.e ? 'S' + n.s + 'E' + n.e : ''
        if (n.date) {
          const soon = n.date <= today
          const d = new Date(n.date + 'T12:00:00').toLocaleDateString('ru-RU', { day: 'numeric', month: 'short' }).replace('.', '')
          out['tv:' + id] = soon ? { text: 'Новая серия ' + ep, hot: true } : { text: ep + ' · ' + d }
        } else if (n.ended) out['tv:' + id] = { text: 'Завершён' }
      }
      setNotes(out)
    }, () => {})
  }, [active, tvIds.join(',')])
  return (
    <div class="page">
      <h1 class="page__title">{tab === 'bookmarks' ? 'Закладки' : 'История'}</h1>
      {items.length ? <Grid items={items} notes={notes} onFocus={glow} onMenu={setMenuOf} /> : <div class="muted">{tab === 'bookmarks' ? 'Закладок пока нет' : 'Пока ничего не смотрели'}</div>}
      {menuOf ? (
        <Modal title={menuOf.title} onClose={() => setMenuOf(null)}>
          {tab === 'history' ? <>
            <Button autofocus onClick={act((i) => history.remove(i))}>Удалить из истории</Button>
            <SeenButton item={menuOf} onDone={() => setMenuOf(null)} />
          </> : <>
            <Button autofocus onClick={act((i) => bookmarks.toggle(i))}>Убрать из закладок</Button>
            <SeenButton item={menuOf} onDone={() => setMenuOf(null)} />
          </>}
        </Modal>
      ) : null}
    </div>
  )
}

// pct: a share in whole percent («0,4 %» under one)
const pct = (a: number, b: number) => {
  if (!b) return '0 %'
  const p = (a / b) * 100
  return (p < 1 ? p.toFixed(1).replace('.', ',') : Math.round(p)) + ' %'
}
// n: a count as Russian text shows it (1 154 913)
const n = (v: number) => v.toLocaleString('ru-RU')
// eta: hours ahead in words (12 ч, 5 сут)

function ago(iso?: string) {
  if (!iso) return '—'
  const s = (Date.now() - new Date(iso).getTime()) / 1000
  if (s < 90) return 'только что'
  if (s < 5400) return Math.round(s / 60) + ' мин назад'
  if (s < 129600) return Math.round(s / 3600) + ' ч назад'
  return Math.round(s / 86400) + ' дн назад'
}

// cacheGroup: a cache namespace as a viewer reads it — a tracker's searches or .torrent files counted together
function cacheGroup(ns: string): string {
  if (ns.startsWith('trackers/search/')) return 'Поиск по трекерам'
  if (ns.startsWith('trackers/files/')) return '.torrent-файлы раздач'
  return ({
    'tmdb/img': 'Картинки TMDB', 'tmdb/api': 'Ответы TMDB', 'ratings/kp': 'Кинопоиск: карточки и рейтинги',
    'ratings/kpimg': 'Кинопоиск: картинки', 'radio/logo': 'Логотипы радио',
  } as Record<string, string>)[ns] || ns
}

// Tiles: a row of tiles (Status' cache and KinoDB) — a label, a big value, a bar where a share is told, a note; one
// line of them (row) on a wide screen, as many as come
type Tile = { key: string; label: string; value: string; note: string; bar?: [number, number]; barNote?: string; warn?: boolean }
function Tiles({ tiles, row, even, perRow }: { tiles: Tile[]; row?: boolean; even?: boolean; perRow?: number }) {
  // even: in rows of the same length — all in one up to 6, else halves (7 or 8: 4 and 4, not 6 and 2); perRow — so
  // many a row
  if (perRow) even = true
  const cols = perRow || (tiles.length <= 6 ? tiles.length : Math.ceil(tiles.length / 2))
  return (
    <div class={'kdb' + (row ? ' kdb--row' : '') + (even ? ' kdb--even' : '')} style={even ? { '--cols': String(cols) } : undefined}>
      {tiles.map((t) => (
        <div class={'kdb__tile' + (t.warn ? ' kdb__tile--warn' : '')} key={t.key} data-f tabIndex={-1}>
          <div class="kdb__label">{t.label}</div>
          <div class="kdb__value">{t.value}</div>
          {t.bar ? (
            <div class="kdb__bar-wrap">
              <div class="kdb__bar"><div class="kdb__bar-fill" style={{ width: Math.min(100, t.bar[1] ? (t.bar[0] / t.bar[1]) * 100 : 0) + '%' }} /></div>
              <div class="kdb__bar-note"><span>{t.barNote}</span><span>{pct(t.bar[0], t.bar[1])}</span></div>
            </div>
          ) : null}
          <div class="kdb__note">{t.note}</div>
        </div>
      ))}
    </div>
  )
}

// CacheTables: the data folder by part as tiles (KinoDB's look) — the whole of it against the disk, each part, the cache
// against its limit, the memory — and under them the cache by what it keeps, a line each
function CacheTables({ cache }: { cache: any }) {
  const parts: Record<string, number> = cache.parts || {}
  const groups = new Map<string, { entries: number; bytes: number; served: number; fetched: number; errors: number }>()
  for (const ns of cache.namespaces || []) {
    const name = cacheGroup(ns.namespace)
    const g = groups.get(name) || { entries: 0, bytes: 0, served: 0, fetched: 0, errors: 0 }
    g.entries += ns.entries
    g.bytes += ns.bytes
    g.served += ns.hits + ns.stale + ns.fallback
    g.fetched += ns.fetches
    g.errors += ns.errors
    groups.set(name, g)
  }
  const rows = [...groups.entries()].filter(([, g]) => g.entries || g.served || g.fetched).sort((a, b) => b[1].bytes - a[1].bytes)
  const data = cache.data_bytes || 0, free = cache.free_bytes || 0
  const tiles: Tile[] = [
    { key: 'all', label: 'Папка данных', value: sizeText(data), note: 'всё, что хранит сервер',
      ...(free ? { bar: [data, data + free] as [number, number], barNote: 'свободно ' + sizeText(free) } : {}) },
    ...([
      ['users', 'Пользователи', 'закладки, история, устройства, настройки'],
      ['trackers', 'Индекс раздач', 'раздачи трекеров'],
      ['kinodb', 'KinoDB', 'база фильмов и сериалов'],
    ] as const).filter(([k]) => parts[k]).map(([k, label, note]) => ({ key: k, label, value: sizeText(parts[k]), note })),
    ...(parts.cache ? [{ key: 'cache', label: 'Кеш на диске', value: sizeText(parts.cache), note: 'картинки, .torrent, ответы сайтов — удалится без потерь',
      ...(cache.disk_quota ? { bar: [parts.cache, cache.disk_quota] as [number, number], barNote: 'предел ' + sizeText(cache.disk_quota) } : {}) }] : []),
    { key: 'memory', label: 'Кеш в памяти', value: sizeText(cache.memory_bytes || 0), note: n(cache.memory_entries || 0) + ' записей · самое частое' },
  ]
  return (
    <>
      <div class="muted">Сверх предела кеша удаляется то, что давно не открывали; «отдано из кеша» и «скачано» — с запуска сервера.</div>
      <Tiles tiles={tiles} row />
      <Tiles tiles={rows.map(([name, g]) => ({
        key: name, label: name, value: sizeText(g.bytes), warn: !!g.errors,
        ...(g.served + g.fetched ? { bar: [g.served, g.served + g.fetched] as [number, number], barNote: 'отдано из кеша ' + n(g.served) } : {}),
        note: ['записей ' + n(g.entries), 'скачано ' + n(g.fetched), g.errors ? 'ошибок ' + n(g.errors) : ''].filter(Boolean).join(' · '),
      }))} even />
    </>
  )
}

// CatalogTable: the master's catalog (kinoapi: TMDB's and Kinopoisk's in one) as tiles, and under them where it comes
// from (an admin's)
function CatalogTable({ c, master }: { c: Awaited<ReturnType<typeof api.kinodbStatus>>; master?: MasterSettings | null }) {
  const tiles: Tile[] = [
    { key: 'movies', label: 'Фильмы', value: n(c.movies || 0), note: 'в мастер-базе' },
    { key: 'shows', label: 'Сериалы', value: n(c.shows || 0), note: 'сезонов ' + n(c.seasons || 0) },
    { key: 'episodes', label: 'Серии', value: n(c.episodes || 0), note: 'названия, описания, даты' },
    { key: 'people', label: 'Персоны', value: n(c.people || 0), note: 'актёры и создатели' },
    { key: 'markers', label: 'Тайминги заставок', value: n(c.markers || 0), note: 'для «Пропустить заставку»' },
  ]
  type Proc = { key: string; label: string; state: string; cls: string; note: string; action?: { label: string; run: () => void } }
  const procs: Proc[] = [
    ...(master !== undefined ? [{ key: 'master', label: 'Мастер-база',
      state: !master || !master.on ? 'не настроена' : master.status.error || c.error ? 'ошибка' : 'работает',
      cls: !master || !master.on || master.status.error || c.error ? 'bad' : 'ok',
      note: !master || !master.on ? 'Администрирование → Мастер-база: адрес и ключ API' : master.status.error || c.error || master.url.replace(/^https?:[/][/]/, ''),
      action: { label: 'Настроить', run: () => go({ name: 'settings', section: 'sync' }) } }] : []),
  ]
  return (
    <>
      <Tiles tiles={tiles} perRow={3} />
      <div class="kdb__procs">
        {procs.map((p) => (
          // a row with its action: the row itself is the stop and OK runs it (a button aside in it was out of the
          // remote's reach: the full-width rows above and below were nearer)
          <div class={'kdb__proc' + (p.action ? ' kdb__proc--action' : '')} key={p.key}
            data-f tabIndex={-1} onClick={p.action ? p.action.run : undefined}>
            <span class="kdb__proc-label">{p.label}</span>
            <span class={'kdb__proc-state ' + p.cls}>{p.state}</span>
            <span class="kdb__proc-note">{p.note}</span>
            {p.action ? <span class="btn kdb__proc-btn">{p.action.label}</span> : null}
          </div>
        ))}
      </div>
    </>
  )
}

// trackerError: a tracker's error as a viewer reads it (the server's own words stay in the tooltip)
function trackerError(e: string): string {
  const l = e.toLowerCase()
  if (/captcha: the site/.test(l)) return 'сайт просит код с картинки: сутки ищем только по базе'
  if (/connection reset|broken pipe|eof\b/.test(l)) return 'сайт оборвал соединение'
  if (/timeout|deadline exceeded/.test(l)) return 'сайт не ответил вовремя'
  if (/no such host|server misbehaving/.test(l)) return 'адрес сайта не находится (DNS)'
  if (/connection refused/.test(l)) return 'сайт отказал в соединении'
  if (/session rejected|cookie expired|login|авториз/.test(l)) return 'сайт не принял вход — обновите cookie или пароль в «Настройки → Трекеры»'
  if (/x509|certificate|tls/.test(l)) return 'ошибка сертификата сайта'
  if (/cloudflare|challenge|firefox/.test(l)) return 'Cloudflare не пропустил браузер сервера'
  if (/http 429|too many/.test(l)) return 'сайт просит подождать: слишком много запросов'
  if (/http 403|forbidden/.test(l)) return 'сайт закрыл доступ (403)'
  if (/http 5\d\d/.test(l)) return 'ошибка на стороне сайта'
  return e
}

// trackerState: works · fails now and then (1–2 in a row) · does not answer (3+) · not asked yet
function trackerState(t: any): [string, string] {
  const fails = t.consecutive_fails || 0
  if (t.rest_until && Date.parse(t.rest_until) > Date.now()) return ['на паузе', 'warn']
  if (fails >= 3) return ['не отвечает', 'bad']
  if (fails > 0) return ['сбоит', 'warn']
  if (!t.last_ok && !t.searches) return ['ещё не спрашивали', 'muted']
  return ['работает', 'ok']
}

// TimingTable: routes' or calls' times (/api/timings), the 15 that took the most time
function TimingTable({ title, rows }: { title: string; rows: Timing[] }) {
  if (!rows.length) return null
  const t = (x: number) => x >= 1000 ? (x / 1000).toFixed(1).replace('.', ',') + ' с' : Math.round(x) + ' мс'
  return (
    <div class="table-scroll"><table class="table">
      <thead><tr><th>{title}</th><th>Запросов</th><th>Медиана</th><th>95%</th><th>Дольше всех</th><th>Медленных</th></tr></thead>
      <tbody>
        {rows.slice(0, 15).map((r) => (
          <tr key={r.name} data-f tabIndex={-1}>
            <td>{r.name}</td><td>{n(r.n)}</td><td>{t(r.p50)}</td>
            <td class={r.p95 >= 2000 ? 'warn' : ''}>{t(r.p95)}</td><td>{t(r.max)}</td>
            <td class={r.slow ? 'warn' : 'muted'}>{r.slow || '—'}</td>
          </tr>
        ))}
      </tbody>
    </table></div>
  )
}

// Status: the trackers, TorrServer and the cache as they are now — asked again every few seconds while the screen is
// shown (not when another one covers it or the page is hidden)
export function Status({ active = true }: { active?: boolean }) {
  useAmbient(active, true) // no frame of its own: the frame behind stays (the screen it was opened from), as in Settings
  const [trackers, setTrackers] = useState<any[] | null>(null)
  const [ts, setTs] = useState<any>(null)
  const [cache, setCache] = useState<any>(null)
  const [timings, setTimings] = useState<Awaited<ReturnType<typeof api.timings>> | null>(null)
  const [probes, setProbes] = useState<Awaited<ReturnType<typeof api.probesCount>> | null>(null)
  const [catalog, setCatalog] = useState<Awaited<ReturnType<typeof api.kinodbStatus>> | null | undefined>(undefined) // an admin's only; undefined: loading
  const [master, setMaster] = useState<MasterSettings | null | undefined>(undefined)
  // a user sees the trackers and their TorrServer; the cache, the tracks, KinoDB and the master database are the server's — an
  // admin's (undefined: not known yet)
  const [admin, setAdmin] = useState<boolean | undefined>(undefined)
  useEffect(() => {
    api.auth().then((a) => setAdmin(!!(a.user && a.user.admin)), () => setAdmin(false))
  }, [])
  useEffect(() => {
    if (!active || admin === undefined) return
    let busy = false
    const load = () => {
      if (busy || document.hidden) return
      busy = true
      Promise.all([ // each catches its own failure: one down does not stop the others
        api.trackers().then((all) => setTrackers(all.filter((t) => t.enabled)), () => setTrackers((x) => x || [])),
        // TorrServer as this device reaches it (its own, or the shared one): its version and what it has now
        Promise.all([torr.status(), torr.torrents().catch(() => ({ torrents: [] }))])
          .then(([s, l]) => setTs({ ...s, torrents: l.torrents.filter((t) => t.active) }), () => setTs({ error: 'нет ответа' })),
        ...(admin ? [
          api.cache().then(setCache, () => {}),
          api.timings().then(setTimings, () => {}),
          api.probesCount().then(setProbes, () => {}),
          // refused — nothing to show (its place goes); failed (the server restarting, a slow answer) — the last one
          // stays, or the placeholder until one comes (a failure measured as nothing took the placeholder away)
          api.kinodbStatus().then(setCatalog, (e) => setCatalog((x) => (refused(e) ? null : x))),
          api.masterSettings().then(setMaster, (e) => setMaster((x) => (refused(e) ? null : x))),
        ] : []),
      ]).then(() => { busy = false })
    }
    load()
    const t = setInterval(load, 5000)
    return () => clearInterval(t)
  }, [active, admin])
  return (
    <div class="page status">
      {/* each section in its place from the start: a placeholder as tall as it was until it comes (the page jumped as
          they came in). The rest show once the trackers are in: a screen still loading gives the focus to the first
          row that comes, and the cache's or KinoDB's (quicker) took it — the screen opened in its middle */}
      <h2>Трекеры</h2>
      {!trackers ? <Placeholder name="status.trackers" kind="rows" guess={330} /> : (
        <Measured name="status.trackers" count={trackers.length}><div class="table-scroll"><table class="table">
          <thead><tr><th>Трекер</th><th>Адрес</th><th>Состояние</th><th>Последний успех</th><th>В мастер-базе</th><th>Здесь</th><th>Ошибка</th></tr></thead>
          <tbody>
            {trackers.map((t) => (
              <tr key={t.id} data-f tabIndex={-1}>
                <td>{t.name}</td>
                <td class="muted">{String(t.site || '').replace(/^https?:[/][/]/, '').replace(/[/]$/, '')}</td>
                <td class={trackerState(t)[1]}>{trackerState(t)[0]}</td>
                <td>{t.last_ok ? ago(t.last_ok) : 'ещё не было'}</td>
                <td>{t.master != null ? t.master.toLocaleString('ru-RU') : '—'}</td>
                <td title="Взято из мастер-базы, по мере того как искали">{(t.kept || 0).toLocaleString('ru-RU')}</td>
                {/* the error while it is the latest (a success after it: gone) */}
                <td class="muted" title={t.last_error || ''}>{t.last_error && (t.consecutive_fails || 0) > 0 ? <div class="table__wrap">{trackerError(t.last_error)}</div> : null}</td>
              </tr>
            ))}
          </tbody>
        </table></div></Measured>
      )}
      <h2>TorrServer</h2>
      {!trackers || !ts ? <Placeholder name="status.ts" kind="rows" guess={120} /> : (
        <Measured name="status.ts" count={ts.error ? 0 : Math.min(10, (ts.torrents || []).length)}>{ts.error ? <div class="error">{ts.error}</div> : (
          <div>
            <div class="muted">{ts.url} · {ts.version}</div>
            <div class="table-scroll"><table class="table">
              <tbody>
                {(ts.torrents || []).slice(0, 10).map((t: any) => (
                  <tr key={t.hash} data-f tabIndex={-1}>
                    <td>{t.title}</td><td>{t.status}</td><td>{t.peers ? `пиров ${t.peers}` : ''}</td>
                    <td>{t.speed ? (t.speed * 8 / 1e6).toFixed(1) + ' Мбит/с' : ''}</td>
                  </tr>
                ))}
              </tbody>
            </table></div>
          </div>
        )}</Measured>
      )}
      {admin ? <>
      <h2>Кеш</h2>
      {!trackers || !cache ? <Placeholder name="status.cache" kind="tiles" guess={330} tiles={6} row then="tiles" /> : <Measured name="status.cache"><CacheTables cache={cache} /></Measured>}
      <h2>Дорожки</h2>
      {!trackers || probes === null ? <Placeholder name="status.probes" kind="tiles" guess={130} tiles={3} row /> : (
        <Measured name="status.probes">{!probes.probes && !probes.master?.probes ? <div class="muted">Дорожки ещё не разбирались</div> : (
          // with a master: the master's count big, this server's in the note (as the trackers' «В мастер-базе»,
          // «Здесь»); without a master, this server's own
          <Tiles tiles={([['releases', 'Раздачи', 'probes'], ['audio', 'Звук', 'audio'], ['subs', 'Субтитры', 'subs']] as const).map(([key, label, f]) => {
            const here = probes[f] || 0, all = probes.master ? probes.master[f] : undefined
            const per = (x: { probes: number; audio?: number; subs?: number }) => x.probes ? ' · в среднем ' + ((x[f] || 0) / x.probes).toFixed(1).replace('.', ',') + ' на раздачу' : ''
            const what = f === 'probes' ? 'с разобранными дорожками' : f === 'audio' ? 'озвучки и языки' : 'дорожки субтитров'
            return all !== undefined
              ? { key, label, value: n(all), note: 'в мастер-базе · здесь ' + n(here) + (f === 'probes' ? '' : per(probes.master!)) }
              : { key, label, value: n(here), note: what + (f === 'probes' ? '' : per(probes)) }
          })} row />
        )}</Measured>
      )}
      <h2>Каталог</h2>
      {!trackers || catalog === undefined ? <Placeholder name="status.kinodb" kind="tiles" guess={360} tiles={3} then="rows" />
        : <Measured name="status.kinodb">{catalog ? <CatalogTable c={catalog} master={master} /> : null}</Measured>}
      <h2>Скорость</h2>
      {!trackers || !timings ? <Placeholder name="status.timings" kind="rows" guess={400} /> : (
        <Measured name="status.timings">
          <div class="muted">С запуска сервера или сброса ({ago(new Date(timings.since * 1000).toISOString())}), больше всего времени — сверху; медленные — дольше 2 с</div>
          <div class="card__buttons" data-line>
            <Button onClick={() => api.timingsReset().then(() => api.timings()).then(setTimings, () => {})}>Сбросить</Button>
          </div>
          <TimingTable title="Ответы сервера" rows={timings.routes} />
          <TimingTable title="Запросы наружу" rows={timings.calls} />
        </Measured>
      )}
      </> : null}
    </div>
  )
}

