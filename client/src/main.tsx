import './polyfills'
import { foreignFrame, initShell } from './shell'
import { healthRed, trackersDot, tsRed, useHealth, type Health } from './health'
import { torr } from './torr'
import { Component, render, type JSX } from 'preact'
import { useEffect, useMemo, useRef, useState } from 'preact/hooks'
import { BackCtx, LayerCtx } from './ui/layer'
import { api, catalogOf, clearMemo, imgFallback, type AuthState, type ItemId, type Kind } from './api'
import { settings, stillHere, sync, tvPlaylists } from './store'
import { arrange, forKids } from './menu'
import { importLegacy } from './tvlist'
import { Avatar } from './ui/avatar'
import { Guide } from './screens/guide'
import { PairConfirm } from './ui/pair'
;(window as any).__torr = torr // for checking from a browser's console
import { enterScreen, enterSide, installNav } from './nav'
import { applyLook, applyMode, askMode, inBrowser, isTV, mode, modeAnswered, setMode } from './platform'
import { blurFrame } from './ui/blurframe'
import { back, go, onGo, openSettings, section, top, useStack, type Route } from './router'
import { handOff } from './handoff'
import { initBoxLate } from './boxlate'
import { Button, Modal } from './ui/parts'
import { Card } from './screens/card'
import { Home } from './screens/home'
import { Library, Search, Status as StatusScreen } from './screens/other'
import { Catalog, Person, Persons, Releases, RowList, Torrents } from './screens/lists'
import { FilterList } from './screens/filter'
import { Login } from './screens/login'
import { SideOffer } from './screens/offer'
import { openStart, StartHost } from './screens/start'
import { Settings } from './screens/settings'
import { Player } from './screens/player'
import { Watch } from './screens/watch'
import { Tv } from './screens/tv'
import {
  IconAnime, IconArrowBack, IconBookmark, IconCartoon, IconCatalog, IconFull, IconHistory, IconHome, IconLaptop, IconMenu, IconMovie, IconPerson,
  IconAdult, IconLive, IconPulse, IconRadio, IconRelease, IconSearch, IconSettings, IconTorrent, IconTv,
} from './ui/icons'
import { pressed } from './quiet'
import './style.css'
import { Radio, RadioBar } from './screens/radio'
import { AdultCardScreen, AdultHome, AdultList, AdultSearch } from './screens/adult'
import { BrandLogo, BrandMark, brand } from './brand'
import { installTitle } from './title'

// The side menu: sections and catalog categories; settings live in the top bar
// grouped: the menu's items with a gap before each group (the catalog's sections; the viewer's own: bookmarks,
// history, torrents; the server's: settings, status) — only while each group stands in one piece: an order that mixes
// them (Bookmarks moved under Home) has no gaps at all, not a gap left hanging over a moved item
function grouped<T extends { group?: number }>(list: T[]) {
  const g = (m: T) => m.group || 0
  const whole = list.every((m, i) => i === 0 || g(m) === g(list[i - 1]) || !list.slice(0, i - 1).some((x) => g(x) === g(m)))
  return list.map((m, i) => ({ m, gap: whole && i > 0 && g(m) !== g(list[i - 1]) }))
}

// tailOf: where the server's items (the guide, settings, status) that end the menu begin: in a browser they stay at its
// foot while the sections scroll. One the user moved up among the sections is a section as any
function tailOf(list: { group?: number }[]): number {
  let i = list.length
  while (i > 0 && list[i - 1].group === 2) i--
  return i
}

const menu: { id: string; title: string; icon: () => JSX.Element; route: Route; match: (r: Route) => boolean; group?: number; tv?: boolean; adult?: boolean; browser?: boolean }[] = [
  { id: 'search', title: 'Поиск', icon: IconSearch, route: { name: 'search' }, match: (r) => r.name === 'search' },
  { id: 'home', title: 'Главная', icon: IconHome, route: { name: 'home' }, match: (r) => r.name === 'home' },
  { id: 'movie', title: 'Фильмы', icon: IconMovie, route: { name: 'category', cat: 'movie' }, match: (r) => r.name === 'category' && r.cat === 'movie' },
  { id: 'tv', title: 'Сериалы', icon: IconTv, route: { name: 'category', cat: 'tv' }, match: (r) => r.name === 'category' && r.cat === 'tv' },
  { id: 'cartoons', title: 'Мультфильмы', icon: IconCartoon, route: { name: 'category', cat: 'cartoons' }, match: (r) => r.name === 'category' && r.cat === 'cartoons' },
  { id: 'anime', title: 'Аниме', icon: IconAnime, route: { name: 'category', cat: 'anime' }, match: (r) => r.name === 'category' && r.cat === 'anime' },
  { id: 'persons', title: 'Персоны', icon: IconPerson, route: { name: 'persons' }, match: (r) => r.name === 'persons' },
  { id: 'catalog', title: 'Каталог', icon: IconCatalog, route: { name: 'catalog' }, match: (r) => r.name === 'catalog' || r.name === 'filter' },
  { id: 'releases', title: 'Релизы', icon: IconRelease, route: { name: 'releases' }, match: (r) => r.name === 'releases' },
  { id: 'live', title: 'ТВ', tv: true, icon: IconLive, route: { name: 'tv' }, match: (r) => r.name === 'tv' },
  { id: 'radio', title: 'Радио', icon: IconRadio, route: { name: 'radio' }, match: (r) => r.name === 'radio' },
  { id: 'adult', title: 'Клубничка', adult: true, icon: IconAdult, route: { name: 'adult' }, match: (r) => r.name === 'adult' || r.name === 'adultList' || r.name === 'adultCard' || r.name === 'adultSearch' },
  { id: 'bookmarks', title: 'Закладки', icon: IconBookmark, route: { name: 'library', tab: 'bookmarks' }, match: (r) => r.name === 'library' && r.tab === 'bookmarks', group: 1 },
  { id: 'history', title: 'История', icon: IconHistory, route: { name: 'library', tab: 'history' }, match: (r) => r.name === 'library' && r.tab === 'history', group: 1 },
  { id: 'torrents', title: 'Торренты', icon: IconTorrent, route: { name: 'torrents' }, match: (r) => r.name === 'torrents', group: 1 },
  // the guide to the TV apps: in a browser only (a TV has the app)
  { id: 'apps', title: 'Приложения', icon: IconLaptop, browser: true, route: { name: 'guide' }, match: (r) => r.name === 'guide', group: 2 },
  { id: 'settings', title: 'Настройки', icon: IconSettings, route: { name: 'settings' }, match: (r) => r.name === 'settings' && !r.section, group: 2 },
  { id: 'status', title: 'Состояние', icon: IconPulse, route: { name: 'status' }, match: (r) => r.name === 'status', group: 2 },
]

// hasTv: there is a switched-on playlist here, or an admin shares theirs with this user (the menu shows ТВ only
// then); Settings → ТВ says when it changes
function useHasTv() {
  const [on, setOn] = useState(false)
  useEffect(() => {
    // the last answer counts (an older one coming late changes nothing); the item stays as it was meanwhile
    let seq = 0
    const check = () => {
      const n = ++seq
      if (tvPlaylists.list().some((p) => p.on)) return setOn(true)
      api.tvShared().then((l) => { if (n === seq) setOn(l.some((p) => !p.url)) }, () => { if (n === seq) setOn(false) })
    }
    check()
    importLegacy().then(check)
    window.addEventListener('kg-tv', check)
    return () => window.removeEventListener('kg-tv', check)
  }, [])
  return on
}

// useHasAdult: the server gives this user «Клубничка» (an adult tracker on for them; never a children's profile) —
// asked again when the user changes and when a setting changes (a tracker switched on in Settings → Трекеры)
function useHasAdult(user?: string) {
  const [on, setOn] = useState(false)
  useEffect(() => {
    let seq = 0
    const check = () => {
      const n = ++seq
      api.adultAccess().then((r) => { if (n === seq) setOn(!!r.on) }, () => { if (n === seq) setOn(false) })
    }
    check()
    window.addEventListener('kg-settings', check)
    return () => window.removeEventListener('kg-settings', check)
  }, [user])
  return on
}

// Frame: a screen of the stack — its content (on a TV it slides up and down: nav.ts) and its layer for windows
// (ui/layer.tsx) beside it. The player's and the TV channels' screens do not slide: their video is fixed full screen.
function Frame({ route, active }: { route: Route; active: boolean }) {
  const [back, layer] = useMemo(() => ['screen__back', 'screen__layer'].map((c) => {
    const d = document.createElement('div')
    d.className = c
    return d
  }), [])
  const slide = route.name !== 'player' && route.name !== 'tv'
  // under the content: its still backdrop (ui/layer.tsx Behind); the content in a view that ends at the top bar on a
  // TV (nothing slides up under the bar's icons) and slides inside it; over it: its windows
  const put = (d: HTMLDivElement) => (el: HTMLDivElement | null) => { if (el && d.parentNode !== el) el.appendChild(d) }
  return (
    <main class={'screen' + (active ? ' active' : '') + (slide ? ' screen--slide' : '')}>
      <div ref={put(back)} />
      <div class="screen__view">
        <div class="screen__body">
          <BackCtx.Provider value={back}>
            <LayerCtx.Provider value={layer}>
              <Kept route={route} active={active} />
            </LayerCtx.Provider>
          </BackCtx.Provider>
        </div>
      </div>
      <div ref={put(layer)} />
    </main>
  )
}

// Kept: a screen of the stack draws again only when it is shown or hidden, or its route changes — not with the app
// (the health twice a minute, every step of the stack): a TV drew every screen under the top one each time
class Kept extends Component<{ route: Route; active: boolean }> {
  shouldComponentUpdate(n: { route: Route; active: boolean }) {
    return n.route !== this.props.route || n.active !== this.props.active
  }
  render() {
    return <Screen route={this.props.route} active={this.props.active} />
  }
}

function Screen({ route, active }: { route: Route; active: boolean }) {
  switch (route.name) {
    case 'home':
      return <Home active={active} />
    case 'category':
      return <Home active={active} cat={route.cat} />
    case 'settings':
      return <Settings section={route.section} tracker={route.tracker} active={active} />
    case 'tv':
      return <Tv active={active} />
    case 'adult':
      return <AdultHome active={active} tag={route.tag} />
    case 'adultList':
      return <AdultList active={active} kind={route.kind} title={route.title} q={route.q} performer={route.performer} site={route.site} by={route.by} />
    case 'adultCard':
      return <AdultCardScreen item={route.item} active={active} />
    case 'adultSearch':
      return <AdultSearch active={active} />
    case 'radio':
      return <Radio active={active} />
    case 'persons':
      return <Persons active={active} />
    case 'person':
      return <Person id={route.id} active={active} />
    case 'catalog':
      return <Catalog active={active} />
    case 'genre':
      return <Home key={route.kind + route.id} active={active} cat={route.kind} genre={route.id} title={route.title} />
    case 'row':
      return <RowList key={route.cat + '|' + route.genre + '|' + route.id} cat={route.cat} genre={route.genre} id={route.id} title={route.title} active={active} />
    case 'filter':
      return <FilterList f={route.f} active={active} />
    case 'releases':
      return <Releases active={active} />
    case 'torrents':
      return <Torrents active={active} />
    case 'search':
      return <Search initial={route.text} active={active} />
    case 'library':
      return <Library tab={route.tab} active={active} />
    case 'guide':
      return <Guide at={route.at} />
    case 'status':
      return <StatusScreen active={active} />
    case 'card':
      return <Card item={route.item} active={active} />
    case 'watch':
      return <Watch item={route.item} card={route.card} season={route.season} episode={route.episode} />
    case 'player':
      return <Player launch={route.launch} />
  }
}

const days = ['Воскресенье', 'Понедельник', 'Вторник', 'Среда', 'Четверг', 'Пятница', 'Суббота']
const months = ['января', 'февраля', 'марта', 'апреля', 'мая', 'июня', 'июля', 'августа', 'сентября', 'октября', 'ноября', 'декабря']

function Clock() {
  const [now, setNow] = useState(new Date())
  useEffect(() => {
    const t = setInterval(() => setNow(new Date()), 15000)
    return () => clearInterval(t)
  }, [])
  const hm = String(now.getHours()).padStart(2, '0') + ':' + String(now.getMinutes()).padStart(2, '0')
  return (
    <div class="clock">
      <div class="clock__time">{hm}</div>
      <div class="clock__date">{now.getDate()} {months[now.getMonth()]}<br />{days[now.getDay()]}</div>
    </div>
  )
}

// Who: the user this device is now (the Gate's state: a new picture shows at once) — their picture and name; a click
// opens Settings → Профиль
function Who({ me }: { me?: { name: string; guest: boolean; avatar?: string } }) {
  if (!me) return null
  return (
    <button class="topbar__who" data-f tabIndex={-1} onClick={() => openSettings('access')} title="Профиль">
      <Avatar spec={me.avatar} name={me.name} size={2.2} />
      <span class="topbar__who-name">{me.guest ? 'Гость' : me.name}</span>
    </button>
  )
}

// useHealth: trackers and TorrServer at a glance, refreshed every minute
// Status: the health in the top bar; a click — the Status screen, or Settings → TorrServer when TorrServer is the
// red one (there it is set)
function Status({ h }: { h: Health }) {
  const { trackers, ts } = h
  const open = () => {
    if (h.ts === 'none') return openStart()
    if (tsRed(h)) return openSettings('torrserver')
    if (top().name !== 'status') go({ name: 'status' })
  }
  return (
    // two dots before the clock — the trackers' (above) and TorrServer's; their words in the tooltip
    <button class="status-lines" data-f tabIndex={-1} onClick={open}
      title={'Трекеры ' + (trackers ? `${trackers.ok}/${trackers.all}` : '…') + ' · TorrServer' + (ts === 'none' ? ' не задан' : ts === null ? '' : ts === 'app' ? ' — приложение TorrServe' : ts === 'ok' ? ' работает' : ' не отвечает')
        + (ts === 'none' ? ' — как подключить' : tsRed(h) ? ' — Настройки TorrServer' : ' — Состояние')}>
      <span class={'dot dot--' + trackersDot(h)} />
      <span class={'dot dot--' + (ts === null ? '' : ts === 'ok' || ts === 'app' ? 'ok' : 'bad')} />
    </button>
  )
}

// canFull: the page may go full screen itself (an iPhone's Safari never lets it — only a video, and the home screen)
const canFull = typeof document.documentElement.requestFullscreen === 'function'
// standalone: opened from the home screen (no browser bars already)
const standalone = (navigator as any).standalone === true || matchMedia('(display-mode: standalone)').matches

function fullscreen() {
  if (!canFull) {
    alert('На iPhone сайт не может развернуться сам. Нажмите «Поделиться» → «На экран „Домой“» — с этой иконки ' + brand().name + ' откроется без строки браузера.')
    return
  }
  if (document.fullscreenElement) document.exitFullscreen()
  else document.documentElement.requestFullscreen().catch(() => {})
}

// card links: ?card=1058424&media=movie (TMDB's), ?card=kp-10863934&media=tv (another catalog's)
function openLink() {
  const q = new URLSearchParams(location.search)
  const raw = q.get('card') || ''
  const id: ItemId = /^\d+$/.test(raw) ? Number(raw) : raw
  const media = q.get('media') as Kind | null
  if (!id || (typeof id === 'string' && !catalogOf(id)) || (media !== 'movie' && media !== 'tv')) return
  history.replaceState(history.state, '', location.pathname)
  api.card(media, id).then((c) => go({ name: 'card', item: c }), () => {})
}

// App: the screens; user — who this device is now (a children's profile gets the children's menu, also when it logs
// in without a reload)
function App({ user }: { user?: AuthState['user'] }) {
  const stack = useStack()
  const top = stack[stack.length - 1]
  const root = stack[0].route
  const hasTv = useHasTv()
  const hasAdult = useHasAdult(user ? user.name : '')
  const health = useHealth()
  const kidsMode = !!(user && user.kids)
  // the user's menu (Settings → Интерфейс → Меню) changed here, or came from another device
  const [, setMenuRev] = useState(0)
  useEffect(() => {
    const again = () => setMenuRev((n) => n + 1)
    window.addEventListener('kg-menu', again)
    return () => window.removeEventListener('kg-menu', again)
  }, [])

  useEffect(() => {
    enterScreen(document.querySelector('.screen.active'))
  }, [top.key])

  const items = grouped(arrange(menu, settings.get()).filter((m) => (!kidsMode || forKids(m.id)) && (!m.tv || (hasTv && !(user && user.guest))) && (!m.adult || (hasAdult && !kidsMode)) && (!m.browser || inBrowser)))
  const tail = tailOf(items.map((x) => x.m))
  const sideItem = ({ m, gap }: typeof items[number]) => (
    <button key={m.title} class={'side__item' + (m.match(root) ? ' side__item--on' : '') + (gap ? ' side__item--gap' : '')}
      data-f tabIndex={-1} onClick={() => section(m.route)}>
      <span class="side__icon"><m.icon /></span>
      <span class="side__label">{m.title}</span>
    </button>
  )

  return (
    <div class={'app' + (top.route.name === 'player' ? ' app--player' : '')}>
      <nav class="side">
        <BrandLogo />
        {inBrowser ? (
          <>
            <div class="side__list">{items.slice(0, tail).map(sideItem)}</div>
            <div class="side__foot">
              {items.slice(tail).map((x) => sideItem({ m: x.m, gap: false }))}
              <SideOffer on={!kidsMode} />
            </div>
          </>
        ) : isTV ? (
          // the items slide by a transform, as a screen does (nav.ts [data-slide]): the menu's own scroll painted it
          // whole at every frame
          <div class="side__view" data-slide><div class="side__items">{items.map(sideItem)}</div></div>
        ) : items.map(sideItem)}
      </nav>
      <header class="topbar">
        {/* with the remote — nothing (Left opens the menu, Back goes back); with a pointer (and in the desktop view,
            a phone's too) — the menu and back buttons (not focusable) */}
        <div class="topbar__head">
          {/* the logo stays (with the remote or a mouse alike); a click on it opens the menu */}
          <button class="topbar__logo" tabIndex={-1} onClick={enterSide} title="Меню"><BrandMark /></button>
          <button class="topbar__icon topbar__mouse topbar__menu" onClick={enterSide} title="Меню"><IconMenu /></button>
          {stack.length > 1 ? <button class="topbar__icon topbar__mouse" onClick={back} title="Назад"><IconArrowBack /></button> : null}
        </div>
        {/* search over the stack (Back returns); Up from a screen's first line comes here, as in Lampa. In «Клубничка»
            (its screens, and a watch screen opened from it) it is the section's own search */}
        <button class={'topbar__icon topbar__search' + (top.route.name === 'search' || top.route.name === 'adultSearch' ? ' topbar__icon--on' : '')} data-f tabIndex={-1}
          onClick={() => {
            const r = top.route
            const adult = r.name === 'adult' || r.name === 'adultList' || r.name === 'adultCard' || (r.name === 'watch' && !!r.item.adult)
            if (r.name === 'search' || r.name === 'adultSearch') return
            go(adult ? { name: 'adultSearch' } : { name: 'search' })
          }} title={top.route.name.startsWith('adult') ? 'Поиск по «Клубничке»' : 'Поиск'}>
          <IconSearch />
        </button>
        {/* over the stack, as the avatar: Back returns to where the viewer was; next to the search (one step from it) */}
        <button class={'topbar__icon topbar__gear' + (top.route.name === 'settings' ? ' topbar__icon--on' : '')} data-f tabIndex={-1}
          onClick={() => openSettings()} title="Настройки">
          <IconSettings />
          {healthRed(health) ? <span class="topbar__alert" /> : null}
        </button>
        <Who me={user} />
        {(window as any).AndroidJS ? null : (
          // in a browser: preview the other interface (remembered, as the switch in Settings)
          <button class="topbar__icon topbar__view" data-f tabIndex={-1} onClick={() => setMode(isTV ? 'desktop' : 'tv')}
            title={isTV ? 'Интерфейс компьютера' : 'Интерфейс телевизора (как на Android)'}>
            {isTV ? <IconLaptop /> : <IconTv />}
          </button>
        )}
        {isTV || (!canFull && standalone) ? null : <button class="topbar__icon topbar__full" data-f tabIndex={-1} onClick={fullscreen} title="Во весь экран"><IconFull /></button>}
        <Status h={health} />
        <Clock />
      </header>
      <Ambient />
      <FirstRun />
      <RadioBar />
      {stack.map((e) => <Frame key={e.key} route={e.route} active={e === top} />)}
    </div>
  )
}

// Gate: the app once the server lets this device in, else the login (again whenever an API call says 401)
// a QR code scanned on another device's screen: ?pair=123456 — this device (logged in) confirms it
function takePairCode() {
  // the page's counters took it out of the address first (modules/web/analytics.go): it waits here
  const w = window as unknown as { KG_PAIR?: string }
  if (typeof w.KG_PAIR === 'string') {
    const code = w.KG_PAIR.replace(/\D/g, '')
    delete w.KG_PAIR
    return code
  }
  const q = new URLSearchParams(location.search)
  const code = (q.get('pair') || '').replace(/\D/g, '')
  if (!q.has('pair')) return ''
  q.delete('pair')
  history.replaceState(history.state, '', location.pathname + (q.toString() ? '?' + q : ''))
  return code
}

function flashPaired() {
  const el = document.createElement('div')
  el.className = 'settings__note'
  el.textContent = 'Устройство подключено'
  document.body.appendChild(el)
  setTimeout(() => el.remove(), 2500)
}

// Foreign: another site shows this client in a frame of its own (shell.ts foreignFrame): nothing to click there
const Foreign = () => (
  <main class="screen active">
    <div class="login">
      <div class="login__box">
        <div>{brand().name} открыт внутри чужой страницы. Откройте его отдельно:</div>
        <a href={location.origin + '/'} target="_blank" rel="noopener">{location.host}</a>
      </div>
    </div>
  </main>
)

function Gate() {
  const [pairCode, setPairCode] = useState(takePairCode)
  const [state, setState] = useState<AuthState | null>(null)
  const [error, setError] = useState('')
  const check = () => api.auth().then((s) => {
    setState(s)
    setError('')
    if (s.authed && s.user && !s.user.guest) stillHere(s.user.name)
  }, (e) => setError(String(e.message || e)))
  useEffect(() => {
    check()
    window.addEventListener('kg-auth', check)
    return () => window.removeEventListener('kg-auth', check)
  }, [])
  // the user's own state comes from the server before the app reads it
  const [synced, setSynced] = useState('')
  const who = state && state.authed && state.user ? state.user.name : ''
  const last = useRef('') // who was here before, a login page in between or not
  useEffect(() => {
    // another user on the same page (a session that ended, a login as somebody else; another tab's switch): the
    // screens, the player and the modules hold what was the last one's — the page starts over
    if (who && last.current && last.current !== who) return location.reload()
    if (who) last.current = who
    clearMemo() // another user (or none): what the last one was shown is not kept for them
    if (!state || !state.authed || !state.user) return
    // the device's settings may have come with it (a box set up from elsewhere, a new browser): its look now
    sync(state.user).finally(() => { applyLook(); setSynced(state.user!.name) })
  }, [who])
  useEffect(() => {
    if (state && state.authed && synced) {
      openLink()
      initBoxLate() // a box player's result the page missed (it was reloaded meanwhile)
    }
  }, [state && state.authed, synced])
  // no answer: asked again by itself every 5 s (a box often starts before the network does)
  useEffect(() => {
    if (!error) return
    setTimeout(() => enterScreen(document.querySelector('.screen.active')), 0) // «Повторить» for the remote's OK
    const t = setInterval(check, 5000) // the same error again changes no state: an interval, not a timeout
    return () => clearInterval(t)
  }, [error])
  if (error && !state) {
    return (
      <main class="screen active">
        <div class="login">
          <div class="login__box">
            <div class="error">Сервер не отвечает: {error}</div>
            <div class="muted">Пробую ещё раз каждые 5 секунд…</div>
            <div class="settings__buttons"><Button primary autofocus onClick={check}>Повторить</Button></div>
          </div>
        </div>
      </main>
    )
  }
  if (!state) return null
  if (!state.authed) return <Login state={state} onDone={check} />
  if (synced !== who) return null
  return (
    <>
      <App user={state.user} />
      <StartHost user={state.user} />
      {pairCode && !state.user?.guest ? <PairConfirm code={pairCode} onClose={(ok) => { setPairCode(''); if (ok) flashPaired() }} /> : null}
      {pairCode && state.user?.guest ? (
        <Modal title="Подключить устройство" onClose={() => setPairCode('')}>
          <div>Гость не может подтвердить вход другого устройства. Войдите под своим именем (Настройки → Профиль) и
            отсканируйте код ещё раз.</div>
          <div class="settings__buttons"><Button primary autofocus onClick={() => setPairCode('')}>Понятно</Button></div>
        </Modal>
      ) : null}
    </>
  )
}

applyMode()
installNav()
initShell(brand()) // our Samsung TV app around this client: its player (shell.ts)
// a narrow screen (a phone, a small window): the menu slides out over the screen — a tap outside it closes it, and
// only that: what is under the tap is not opened too
const overlayMenu = matchMedia('(max-width: 760px)')
document.addEventListener('click', (e) => {
  if (!document.documentElement.classList.contains('side-open') || isTV || !overlayMenu.matches) return
  const t = e.target as Element
  if (t && !t.closest('.side, .topbar__menu')) {
    e.preventDefault()
    e.stopPropagation()
    enterScreen(document.querySelector('.screen.active'))
  }
}, true)
imgFallback()
window.addEventListener('kg-look', applyLook) // the user's settings changed on another device: the theme
window.addEventListener('kg-device', applyLook) // the device's settings changed elsewhere: size, animation, pictures
onGo((r) => r.name === 'player' && handOff(r.launch)) // «Чем открывать раздачи» — the TorrServe app: our player not opened
installTitle()
render(foreignFrame() ? <Foreign /> : <Gate />, document.getElementById('app')!)

// Ambient: behind the home screen and the sections (Settings → Интерфейс → Фон главной): the focused title's frame,
// blurred and dimmed, over a still warm gradient. As Lampa does it on the same TVs: canvases the screen's own size (a
// small one scaled up by CSS was drawn by the processor — a Samsung TV made a slideshow of it), the frame changed a
// second after the focus stops, and the change drawn into the shown canvas step by step — the old frame, the new one
// over it at a growing share — for 0.7 s after a short warm-up of the graphics card. Each change starts from what is
// shown that moment (mid-change too), so it never jumps. CSS fades of stacked layers came up at once there.
function Ambient() {
  const [shown, setShown] = useState(false) // a screen with rows is the one shown
  const [frame, setFrame] = useState(false) // a title's frame is in: the frames' shade over it (state: a render keeps it)
  const box = useRef<HTMLDivElement>(null)
  useEffect(() => {
    const out = box.current?.querySelector('canvas')
    const ctx = out?.getContext('2d')
    const from = document.createElement('canvas') // what was shown when the change began
    const spare = [document.createElement('canvas'), document.createElement('canvas')] // the frames coming in, in turn
    let spareAt = 0
    const fx = from.getContext('2d')
    if (!out || !ctx || !fx) return
    let to: HTMLCanvasElement | null = null // the frame coming in (null: fading out to the ground)
    let start = 0
    let raf = 0
    const fade = 700
    const warmup = 80
    const screen = () => [Math.max(1, window.innerWidth), Math.max(1, window.innerHeight)]
    let at = 0 // the step before
    const step = () => {
      const now = Date.now()
      // the page slides after a key: the change waits — two whole canvases drawn at each frame of the slide held it
      if (pressed(350)) start += now - at
      at = now
      if (pressed(350)) { raf = requestAnimationFrame(step); return }
      const el = now - start
      const w = out.width, h = out.height
      if (el < warmup) { // the warm-up: both drawn unseen, so the first visible step does not stall
        ctx.globalAlpha = 0
        ctx.drawImage(from, 0, 0)
        if (to) ctx.drawImage(to, 0, 0)
        ctx.globalAlpha = 1
        raf = requestAnimationFrame(step)
        return
      }
      const t = document.documentElement.classList.contains('no-anim') ? 1 : Math.min(1, (el - warmup) / fade)
      const e = t * t * (3 - 2 * t)
      ctx.clearRect(0, 0, w, h)
      if (to) {
        ctx.drawImage(from, 0, 0)
        ctx.globalAlpha = e
        ctx.drawImage(to, 0, 0)
      } else {
        ctx.globalAlpha = 1 - e
        ctx.drawImage(from, 0, 0)
      }
      ctx.globalAlpha = 1
      raf = t < 1 ? requestAnimationFrame(step) : 0
    }
    // begin: from what is shown now to next (null: to the ground)
    const begin = (next: HTMLCanvasElement | null) => {
      const [w, h] = screen()
      from.width = w
      from.height = h
      if (out.width === w && out.height === h) fx.drawImage(out, 0, 0)
      else { out.width = w; out.height = h } // the window's shape changed: from the ground
      to = next
      start = at = Date.now()
      cancelAnimationFrame(raf)
      raf = requestAnimationFrame(() => { raf = requestAnimationFrame(step) })
    }
    // a screen with the background comes in: the frame behind stays (with its shade) until the screen's own fades in
    // over it. A screen with no frame (Settings, the TV guide) or one whose frame does not come: it fades to the ground
    let last = ''
    let framed = false // a frame of this screen is in (the screen's first comes after 150 ms, the next ones as the focus stops)
    let timer = 0
    let idle = 0
    let lit = false // a frame is shown or coming in (not the ground)
    const clear = () => {
      clearTimeout(idle)
      if (!lit) return
      lit = false
      begin(null)
      setFrame(false)
    }
    const on = (e: Event) => {
      const d = (e as CustomEvent<boolean | 'keep'>).detail
      const v = !!d
      setShown(v)
      if (!v) return
      if (d === 'keep') { clearTimeout(timer); clearTimeout(idle); return } // Settings: the frame behind stays as it is
      last = ''
      framed = false
      clearTimeout(timer)
      clearTimeout(idle)
      idle = window.setTimeout(clear, 1200)
    }
    // the focused title's frame (home.tsx), once the focus rests on it: drawn small and blurred, then faded in
    const pic = (e: Event) => {
      const src = (e as CustomEvent<string>).detail || ''
      if (!src || src === last || !document.documentElement.classList.contains('bg-blur')) return
      last = src
      clearTimeout(timer)
      clearTimeout(idle) // a frame is on its way: the one behind waits for it
      timer = window.setTimeout(() => {
        const im = new Image()
        im.onerror = () => { if (src === last && !framed) clear() }
        im.onload = () => {
          if (src !== last) return
          // blurred and dimmed small (blurframe.ts), then drawn up to the screen's size once (smoothed: soft) — the
          // change draws only whole canvases
          const [sw, sh] = screen()
          const c = blurFrame(im, sw, sh)
          if (!c) return
          // two screen-sized canvases taken in turn (a new one at every change: 8 MB each, freed slowly by a TV's
          // WebView); the one not shown now — begin copies what is shown before it draws
          const big = spare[(spareAt = 1 - spareAt)]
          if (big.width !== sw || big.height !== sh) { big.width = sw; big.height = sh }
          const bx = big.getContext('2d')
          if (!bx) return
          bx.clearRect(0, 0, sw, sh)
          bx.imageSmoothingEnabled = true
          bx.imageSmoothingQuality = 'high'
          bx.drawImage(c, 0, 0, sw, sh)
          lit = true
          begin(big)
          setFrame(true) // the frames' shade over them
          framed = true
        }
        im.src = src
      }, framed ? 1000 : 150) // the screen's first frame at once; the next ones a second after the focus stops (as Lampa)
    }
    window.addEventListener('kg-ambient-on', on)
    window.addEventListener('kg-ambient', pic)
    return () => {
      window.removeEventListener('kg-ambient-on', on)
      window.removeEventListener('kg-ambient', pic)
      cancelAnimationFrame(raf)
    }
  }, [])
  return <div class={'ambient' + (shown ? ' ambient--on' : '') + (frame ? ' ambient--frame' : '')} ref={box} aria-hidden="true"><canvas /></div>
}

// FirstRun: on a new device, once — how it is used: with a remote (a TV, a box) or by touch and mouse (a phone, a
// tablet, a computer). The guess has the focus (one OK is enough); Settings → Интерфейс → Вид changes it later.
function FirstRun() {
  const [open, setOpen] = useState(askMode)
  if (!open) return null
  const pick = (m: 'tv' | 'desktop') => {
    setOpen(false)
    modeAnswered(m)
  }
  return (
    <Modal title="Как вы будете управлять?" onClose={() => pick(mode)}>
      <div class="muted">Интерфейс подстроится: под пульт — крупно и с фокусом, под касание и мышь — плотнее. Поменять можно в Настройки → Интерфейс → Вид.</div>
      <Button autofocus={mode === 'tv'} primary={mode === 'tv'} icon="📺" onClick={() => pick('tv')}>Пультом — телевизор, приставка</Button>
      <Button autofocus={mode === 'desktop'} primary={mode === 'desktop'} icon="👆" onClick={() => pick('desktop')}>Касанием или мышью — телефон, планшет, компьютер</Button>
    </Modal>
  )
}
