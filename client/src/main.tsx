import { initShell } from './shell'
import { healthRed, trackersDot, tsRed, useHealth, type Health } from './health'
import { torr } from './torr'
import { Component, render, type JSX } from 'preact'
import { useEffect, useMemo, useRef, useState } from 'preact/hooks'
import { BackCtx, LayerCtx } from './ui/layer'
import { api, catalogOf, imgFallback, type AuthState, type ItemId, type Kind } from './api'
import { settings, sync, tvPlaylists } from './store'
import { arrange } from './menu'
import { importLegacy } from './tvlist'
import { Avatar } from './ui/avatar'
import { PairConfirm } from './ui/pair'
;(window as any).__torr = torr // for checking from a browser's console
import { enterScreen, enterSide, installNav } from './nav'
import { applyLook, applyMode, askMode, bgDim, isTV, mode, modeAnswered, setMode } from './platform'
import { back, go, onGo, openSettings, section, top, useStack, type Route } from './router'
import { handOff } from './handoff'
import { Button, Modal } from './ui/parts'
import { Card } from './screens/card'
import { Home } from './screens/home'
import { Library, Search, Status as StatusScreen } from './screens/other'
import { Catalog, Person, Persons, Releases, Torrents } from './screens/lists'
import { Login } from './screens/login'
import { Settings } from './screens/settings'
import { Player } from './screens/player'
import { Watch } from './screens/watch'
import { Tv } from './screens/tv'
import {
  IconAnime, IconArrowBack, IconBookmark, IconCartoon, IconCatalog, IconFull, IconHistory, IconHome, IconLaptop, IconMenu, IconMovie, IconPerson,
  IconLive, IconPulse, IconRadio, IconRelease, IconSearch, IconSettings, IconTorrent, IconTv,
} from './ui/icons'
import './style.css'
import { Radio, RadioBar } from './screens/radio'

// The side menu: sections and catalog categories; settings live in the top bar
// grouped: the menu's items with a gap before each group (the catalog's sections; the viewer's own: bookmarks,
// history, torrents; the server's: settings, status) — only while each group stands in one piece: an order that mixes
// them (Bookmarks moved under Home) has no gaps at all, not a gap left hanging over a moved item
function grouped<T extends { group?: number }>(list: T[]) {
  const g = (m: T) => m.group || 0
  const whole = list.every((m, i) => i === 0 || g(m) === g(list[i - 1]) || !list.slice(0, i - 1).some((x) => g(x) === g(m)))
  return list.map((m, i) => ({ m, gap: whole && i > 0 && g(m) !== g(list[i - 1]) }))
}

const menu: { id: string; title: string; icon: () => JSX.Element; route: Route; match: (r: Route) => boolean; group?: number; kids?: boolean; tv?: boolean }[] = [
  { id: 'search', title: 'Поиск', kids: true, icon: IconSearch, route: { name: 'search' }, match: (r) => r.name === 'search' },
  { id: 'home', title: 'Главная', kids: true, icon: IconHome, route: { name: 'home' }, match: (r) => r.name === 'home' },
  { id: 'movie', title: 'Фильмы', icon: IconMovie, route: { name: 'category', cat: 'movie' }, match: (r) => r.name === 'category' && r.cat === 'movie' },
  { id: 'tv', title: 'Сериалы', icon: IconTv, route: { name: 'category', cat: 'tv' }, match: (r) => r.name === 'category' && r.cat === 'tv' },
  { id: 'cartoons', title: 'Мультфильмы', kids: true, icon: IconCartoon, route: { name: 'category', cat: 'cartoons' }, match: (r) => r.name === 'category' && r.cat === 'cartoons' },
  { id: 'anime', title: 'Аниме', icon: IconAnime, route: { name: 'category', cat: 'anime' }, match: (r) => r.name === 'category' && r.cat === 'anime' },
  { id: 'persons', title: 'Персоны', icon: IconPerson, route: { name: 'persons' }, match: (r) => r.name === 'persons' },
  { id: 'catalog', title: 'Каталог', icon: IconCatalog, route: { name: 'catalog' }, match: (r) => r.name === 'catalog' },
  { id: 'releases', title: 'Релизы', icon: IconRelease, route: { name: 'releases' }, match: (r) => r.name === 'releases' },
  { id: 'live', title: 'ТВ', kids: true, tv: true, icon: IconLive, route: { name: 'tv' }, match: (r) => r.name === 'tv' },
  { id: 'radio', title: 'Радио', kids: true, icon: IconRadio, route: { name: 'radio' }, match: (r) => r.name === 'radio' },
  { id: 'bookmarks', title: 'Закладки', kids: true, icon: IconBookmark, route: { name: 'library', tab: 'bookmarks' }, match: (r) => r.name === 'library' && r.tab === 'bookmarks', group: 1 },
  { id: 'history', title: 'История', kids: true, icon: IconHistory, route: { name: 'library', tab: 'history' }, match: (r) => r.name === 'library' && r.tab === 'history', group: 1 },
  { id: 'torrents', title: 'Торренты', icon: IconTorrent, route: { name: 'torrents' }, match: (r) => r.name === 'torrents', group: 1 },
  { id: 'settings', title: 'Настройки', kids: true, icon: IconSettings, route: { name: 'settings' }, match: (r) => r.name === 'settings' && !r.section, group: 2 },
  { id: 'status', title: 'Состояние', icon: IconPulse, route: { name: 'status' }, match: (r) => r.name === 'status', group: 2 },
]

// hasTv: this device has a switched-on playlist, or an admin shares theirs with this user (the menu shows ТВ only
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

// title names a root screen in the top bar
function title(r: Route) {
  return menu.find((m) => m.match(r))?.title || ''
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
      return <Settings section={route.section} active={active} />
    case 'tv':
      return <Tv active={active} />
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
    case 'releases':
      return <Releases active={active} />
    case 'torrents':
      return <Torrents active={active} />
    case 'search':
      return <Search initial={route.text} active={active} />
    case 'library':
      return <Library tab={route.tab} active={active} />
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
// opens Settings → Пользователи
function Who({ me }: { me?: { name: string; guest: boolean; avatar?: string } }) {
  if (!me) return null
  return (
    <button class="topbar__who" data-f tabIndex={-1} onClick={() => openSettings('access')} title="Пользователи">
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
    if (tsRed(h)) return openSettings('torrserver')
    if (top().name !== 'status') go({ name: 'status' })
  }
  return (
    // two dots before the clock — the trackers' (above) and TorrServer's; their words in the tooltip
    <button class="status-lines" data-f tabIndex={-1} onClick={open}
      title={'Трекеры ' + (trackers ? `${trackers.ok}/${trackers.all}` : '…') + ' · TorrServer' + (ts === 'none' ? ' не задан' : ts === null ? '' : ts === 'ok' ? ' работает' : ' не отвечает')
        + (tsRed(h) ? ' — Настройки TorrServer' : ' — Состояние')}>
      <span class={'dot dot--' + trackersDot(h)} />
      <span class={'dot dot--' + (ts === null ? '' : ts === 'ok' ? 'ok' : 'bad')} />
    </button>
  )
}

// canFull: the page may go full screen itself (an iPhone's Safari never lets it — only a video, and the home screen)
const canFull = typeof document.documentElement.requestFullscreen === 'function'
// standalone: opened from the home screen (no browser bars already)
const standalone = (navigator as any).standalone === true || matchMedia('(display-mode: standalone)').matches

function fullscreen() {
  if (!canFull) {
    alert('На iPhone сайт не может развернуться сам. Нажмите «Поделиться» → «На экран „Домой“» — с этой иконки KinoGo откроется без строки браузера.')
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

  return (
    <div class={'app' + (top.route.name === 'player' ? ' app--player' : '')}>
      <nav class="side">
        <div class="side__logo"><img class="side__mark" src="/icon-192.png" alt="" /><span class="side__label brand">Kino<b>Go</b></span></div>
        {grouped(arrange(menu, settings.get()).filter((m) => (!kidsMode || m.kids) && (!m.tv || (hasTv && !(user && user.guest))))).map(({ m, gap }) => (
          <button key={m.title} class={'side__item' + (m.match(root) ? ' side__item--on' : '') + (gap ? ' side__item--gap' : '')}
            data-f tabIndex={-1} onClick={() => section(m.route)}>
            <span class="side__icon"><m.icon /></span>
            <span class="side__label">{m.title}</span>
          </button>
        ))}
      </nav>
      <header class="topbar">
        {/* with the remote — the logo and where we are; with a pointer (and in the desktop view, a phone's
            too) — menu and back buttons instead (not focusable: the remote has Left and Back for them) */}
        <div class="topbar__head">
          {/* the logo stays (with the remote or a mouse alike); a click on it opens the menu */}
          <button class="topbar__logo" tabIndex={-1} onClick={enterSide} title="Меню"><img class="side__mark" src="/icon-192.png" alt="" /></button>
          <button class="topbar__icon topbar__mouse topbar__menu" onClick={enterSide} title="Меню"><IconMenu /></button>
          {stack.length > 1 ? <button class="topbar__icon topbar__mouse" onClick={back} title="Назад"><IconArrowBack /></button> : null}
          {stack.length === 1 && isTV ? <span class="topbar__title">{title(root)}</span> : null}
        </div>
        {/* search over the stack (Back returns); Up from a screen's first line comes here, as in Lampa */}
        <button class={'topbar__icon topbar__search' + (top.route.name === 'search' ? ' topbar__icon--on' : '')} data-f tabIndex={-1}
          onClick={() => (top.route.name === 'search' ? null : go({ name: 'search' }))} title="Поиск">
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

function Gate() {
  const [pairCode, setPairCode] = useState(takePairCode)
  const [state, setState] = useState<AuthState | null>(null)
  const [error, setError] = useState('')
  const check = () => api.auth().then((s) => { setState(s); setError('') }, (e) => setError(String(e.message || e)))
  useEffect(() => {
    check()
    window.addEventListener('kg-auth', check)
    return () => window.removeEventListener('kg-auth', check)
  }, [])
  // the user's own state comes from the server before the app reads it
  const [synced, setSynced] = useState('')
  const who = state && state.authed && state.user ? state.user.name : ''
  useEffect(() => {
    if (!state || !state.authed || !state.user) return
    // the device's settings may have come with it (a box set up from elsewhere, a new browser): its look now
    sync(state.user).finally(() => { applyLook(); setSynced(state.user!.name) })
  }, [who])
  useEffect(() => {
    if (state && state.authed && synced) openLink()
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
      {pairCode && !state.user?.guest ? <PairConfirm code={pairCode} onClose={(ok) => { setPairCode(''); if (ok) flashPaired() }} /> : null}
      {pairCode && state.user?.guest ? (
        <Modal title="Подключить устройство" onClose={() => setPairCode('')}>
          <div>Гость не может подтвердить вход другого устройства. Войдите под своим именем (Настройки → Пользователи) и
            отсканируйте код ещё раз.</div>
          <div class="settings__buttons"><Button primary autofocus onClick={() => setPairCode('')}>Понятно</Button></div>
        </Modal>
      ) : null}
    </>
  )
}

applyMode()
installNav()
initShell() // our Samsung TV app around this client: its player (shell.ts)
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
window.addEventListener('kg-device', applyLook) // the device's settings changed elsewhere: size, animation, pictures
onGo((r) => r.name === 'player' && handOff(r.launch)) // «Клиент TorrServer» — the TorrServe app: our player not opened
render(<Gate />, document.getElementById('app')!)

// Ambient: behind the home screen and the sections (Settings → Интерфейс → Фон главной): the focused title's frame,
// blurred and dimmed, over a still warm gradient. As Lampa does it on the same TVs: canvases the screen's own size (a
// small one scaled up by CSS was drawn by the processor — a Samsung TV made a slideshow of it), the frame changed a
// second after the focus stops, and the change drawn into the shown canvas step by step — the old frame, the new one
// over it at a growing share — for 0.7 s after a short warm-up of the graphics card. Each change starts from what is
// shown that moment (mid-change too), so it never jumps. CSS fades of stacked layers came up at once there.
function Ambient() {
  const [shown, setShown] = useState(false) // a screen with rows is the one shown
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
    const step = () => {
      const el = Date.now() - start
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
      start = Date.now()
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
      box.current?.classList.remove('ambient--frame')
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
          // the screen's own proportions (a phone stands upright), 160 px across: blurred and dimmed small, then
          // drawn up to the screen's size once (smoothed: soft) — the change draws only whole canvases
          const [sw, sh] = screen()
          const w = 160, h = Math.max(40, Math.min(400, Math.round(160 * sh / sw)))
          const c = document.createElement('canvas')
          c.width = w
          c.height = h
          const cx = c.getContext('2d')
          // blurred by scaling: the frame drawn into a tiny canvas (an eighth), then up into this one smoothed — the
          // same soft picture in every browser (Safari has no canvas filter: its frame came out in big squares)
          const t = document.createElement('canvas')
          t.width = Math.max(4, Math.round(w / 8))
          t.height = Math.max(4, Math.round(h / 8))
          const tx = t.getContext('2d')
          if (!cx || !tx) return
          const k = Math.max(t.width / im.width, t.height / im.height)
          tx.imageSmoothingQuality = 'high'
          tx.drawImage(im, (t.width - im.width * k) / 2, (t.height - im.height * k) / 2, im.width * k, im.height * k)
          cx.imageSmoothingEnabled = true
          cx.imageSmoothingQuality = 'high'
          cx.drawImage(t, 0, 0, w, h)
          dim(cx, w, h)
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
          box.current?.classList.add('ambient--frame') // the frames' shade over them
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
  return <div class={'ambient' + (shown ? ' ambient--on' : '')} ref={box} aria-hidden="true"><canvas /></div>
}

// dim: a frame behind the rows no brighter than 20% on average — a light one (a sunny Kinopoisk cover) washed the
// titles out; a dark one stays as it is. Black over it in the share that brings the mean luminance down to 20%. A
// picture from another site without CORS cannot be read: a fixed share then, as dark as a bright frame would get
const ambientLuma = 0.2
const ambientPeak = 0.3 // the brightest tenth of the frame at most
// the light theme: the other way — the frame washed with white to a pastel (darkened, under the light shade it came out
// in muddy grey-brown patches): its mean at least 82% light, its darkest tenth at least 70%
const lightLuma = 0.82
const lightFloor = 0.7
function dim(ctx: CanvasRenderingContext2D, w: number, h: number) {
  if (document.documentElement.classList.contains('theme-light')) return lighten(ctx, w, h)
  let a = 0.75
  try {
    // the mean and the brightest tenth (a histogram): a frame dark at its edges and light in its middle has a fair
    // mean and glaring patches — the stricter of the two holds
    const d = ctx.getImageData(0, 0, w, h).data
    const hist = new Uint32Array(256)
    let sum = 0
    for (let i = 0; i < d.length; i += 4) {
      const l = 0.2126 * d[i] + 0.7152 * d[i + 1] + 0.0722 * d[i + 2]
      sum += l
      hist[Math.min(255, Math.round(l))]++
    }
    const n = d.length / 4
    const mean = sum / n / 255
    let seen = 0, p90 = 0
    for (let v = 255; v >= 0; v--) {
      seen += hist[v]
      if (seen >= n * 0.1) { p90 = v / 255; break }
    }
    const k = Math.min(1, mean > 0 ? ambientLuma / mean : 1, p90 > 0 ? ambientPeak / p90 : 1)
    a = 1 - k
  } catch { /* a tainted canvas */ }
  a *= bgDim() // as dark as the viewer set it (Settings → Затемнение фона)
  if (a <= 0) return
  ctx.filter = 'none'
  ctx.fillStyle = `rgba(0,0,0,${a.toFixed(3)})`
  ctx.fillRect(0, 0, w, h)
}

// lighten: dim's light-theme side — white over the frame in the share that brings its mean up to lightLuma and its
// darkest tenth up to lightFloor (the stricter of the two); a picture that cannot be read: a fixed share
function lighten(ctx: CanvasRenderingContext2D, w: number, h: number) {
  let a = 0.8
  try {
    const d = ctx.getImageData(0, 0, w, h).data
    const hist = new Uint32Array(256)
    let sum = 0
    for (let i = 0; i < d.length; i += 4) {
      const l = 0.2126 * d[i] + 0.7152 * d[i + 1] + 0.0722 * d[i + 2]
      sum += l
      hist[Math.min(255, Math.round(l))]++
    }
    const n = d.length / 4
    const mean = sum / n / 255
    let seen = 0, p10 = 0
    for (let v = 0; v <= 255; v++) {
      seen += hist[v]
      if (seen >= n * 0.1) { p10 = v / 255; break }
    }
    // white at a share a: l' = l + a(1 - l)
    const need = (to: number, l: number) => (l >= to ? 0 : (to - l) / (1 - l))
    a = Math.max(need(lightLuma, mean), need(lightFloor, p10))
  } catch { /* a tainted canvas */ }
  a *= bgDim() // the light theme's shade: as strong as the viewer set it
  if (a <= 0) return
  ctx.filter = 'none'
  ctx.fillStyle = `rgba(255,255,255,${a.toFixed(3)})`
  ctx.fillRect(0, 0, w, h)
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
