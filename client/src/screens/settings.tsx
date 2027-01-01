// Settings, grouped: interface, player and releases are this device's (localStorage); TorrServer's are
// the server's, the same for every device (the address we use, and TorrServer's own settings through its API).
import { Fragment, type ComponentChildren } from 'preact'
import { useEffect, useRef, useState } from 'preact/hooks'
import { api, type TgAdmin, type TgPerson, type ProbeWalk, type MasterSettings as MasterConf, type Analytics, type TrackersIndex, type Tunable, type AuthState, type FoundTS, type TrackerAccount, type TsSettings, type TvSource } from '../api'
import { applyLook, inBrowser, isTV, mode, setMode } from '../platform'
import { framed } from '../shell'
import { useOffer } from './offer'
import { roleName } from '../role'
import { UsersAdmin } from './users'
import { perPage } from '../userlist'
import { Pager, usePages } from '../ui/pager'
import { Devices } from './devices'
import { Avatar, AvatarPicker, WhoWatches } from '../ui/avatar'
import { homeIP, local, reset as torrReset, target, torr, tsFetch, withScheme, type TsStatus, httpsTwin, loginOf } from '../torr'
import { defaults, deviceSaveError, deviceTS, downloadLimit, probeOn, settings, settle, trailerDelay, tvPlaylists, type DeviceTS, type Settings as S } from '../store'
import { noLogin } from '../calls'
import { samePlaylist, type TvPlaylist } from '../playlists'
import { dropCopies, openAll, renameChannels } from '../tvlist'
import { canOpenLinks, externals, openLink } from '../external'
import { arrange, arrangeBy, FIXED, footItems, homeRows, menuItems, withUnlisted } from '../menu'
import { titleLevels } from '../titles'

// where a release's numbers and quality stand in the list (Settings → Раздачи → Сведения о раздаче)
const sideBgs: { label: string; value: 'dark' | 'glass' | 'blur' }[] = [{ label: 'Тёмный', value: 'dark' }, { label: 'Полупрозрачный', value: 'glass' }, { label: 'Размытый', value: 'blur' }]
const infoSides: { label: string; value: 'both' | 'left' }[] = [{ label: 'С обеих сторон', value: 'both' }, { label: 'Слева', value: 'left' }]
import { trackersDot, useHealth } from '../health'
import { openStart } from './start'
import { byTorrServe } from '../torrserve'
import { go, type SettingsSection } from '../router'
import { enterModal } from '../nav'
import { ActionRow, Button, Choice, Field, Measured, Modal, PinAsk, Placeholder, SecretInput, Spinner, SwitchMark, Toggle } from '../ui/parts'
import { BrowserLogin } from '../ui/browserlogin'
import { TgWait } from '../ui/telegram'
import { MyRent, RentAdminPage } from './rent'
import { Layered } from '../ui/layer'
import { useAmbient } from '../ui/ambient'
import { tvShell } from '../shell'
import { brandMark, productName, setBrand, useBrand } from '../brand'

type Option<T> = { label: string; value: T }

export type Ask =
  | { kind: 'pick'; title: string; note?: string; options: Option<any>[]; current: any; confirm?: boolean /* a question: yes or «Отмена», not a list */; onPick: (v: any) => void }
  | { kind: 'input'; title: string; value: string; hint: string; link?: { href: string; label: string }; secret?: boolean; clear?: string; onSave: (v: string) => Promise<string | void> }
  | { kind: 'pin'; hint: string; then: (pin: string) => Promise<string> }
  | { kind: 'password' }
  | { kind: 'tracker'; account: TrackerAccount }
  | { kind: 'login' }
  | { kind: 'master'; m: MasterConf; onSaved: (m: MasterConf) => void }
  | { kind: 'code'; value: string; onSave: (v: string) => Promise<string | void> }

// IndexPace: the index's pace (admins): catalog pages a minute, the latest releases, the walk's
// cycle — each a list of steps, «по умолчанию» the config's (tune.go)
function Switch({ on, title, onClick }: { on: boolean; title: string; onClick: () => void }) {
  return (
    <button class={'switch' + (on ? ' switch--on' : '')} data-f tabIndex={-1} role="switch" aria-checked={on} title={title} onClick={onClick}>
      <span class="switch__knob" />
    </button>
  )
}

// Param: a setting; warn — its value in red (something needed is missing); alert — a red dot by its name (what
// is wrong is inside: the gear's red dot leads here)
type Tone = 'ok' | 'mid' | 'high' | 'full'

export function Param({ name, value, descr, warn, tone, alert, sub, onClick, children }: { name: string; value?: string | boolean /* yes or no: a switch */; descr?: ComponentChildren; warn?: boolean; tone?: Tone; alert?: boolean; sub?: boolean; onClick: () => void; children?: ComponentChildren }) {
  return (
    <button class={'param' + (sub ? ' param--sub' : '')} data-f tabIndex={-1} onClick={onClick}>
      <span class="param__name">{name}{alert ? <span class="param__alert" /> : null}</span>
      {typeof value === 'boolean' ? <span class="param__switch"><SwitchMark on={value} /></span> : value !== undefined ? <span class={'param__value' + (warn ? ' param__value--warn' : tone ? ' param__value--' + tone : '')}>{value}</span> : null}
      {descr ? <span class="param__descr">{descr}</span> : null}
      {children ? <span class="param__extra">{children}</span> : null}
    </button>
  )
}

// the trailer behind a card: after how many seconds left alone, or never
const trailerDelays: Option<number>[] = [
  { label: 'Через 5 секунд', value: 5 }, { label: 'Через 10 секунд', value: 10 }, { label: 'Через 15 секунд', value: 15 },
  { label: 'Через 30 секунд', value: 30 }, { label: 'Не показывать', value: 0 },
]

// measureLink reads TorrServer's test data (/download) from this device for a few seconds: Mbit/s, or why not.
// stop: aborted by the caller when nobody waits for it any more
export async function measureLink(base: string, auth?: string, stop = new AbortController()): Promise<number | string> {
  const timer = setTimeout(() => stop.abort(), 9000)
  try {
    const resp = await fetch(base + '/download/1000', { headers: auth ? { Authorization: auth } : {}, signal: stop.signal, cache: 'no-store', ...local(base) } as RequestInit)
    if (resp.status === 401) return 'просит логин'
    if (resp.status === 429) return (await resp.json().catch(() => null))?.error || 'HTTP 429' // a rented server says why
    if (!resp.ok || !resp.body) return 'HTTP ' + resp.status
    const reader = resp.body.getReader()
    const start = performance.now()
    let n = 0
    while (performance.now() - start < 7000) {
      const { done, value } = await reader.read()
      if (done) break
      n += value.length
    }
    reader.cancel().catch(() => {})
    const secs = (performance.now() - start) / 1000
    return n && secs ? (n * 8) / secs / 1e6 : 'нет данных'
  } catch (e) {
    if (location.protocol === 'https:' && base.startsWith('http:')) return 'браузер не пустил https-страницу на домашний http-адрес — разрешите доступ к локальной сети или замерьте в приложении'
    return stop.signal.aborted ? 'не дождался' : 'не достать отсюда'
  } finally {
    clearTimeout(timer)
  }
}

// what a link carries, with room for bitrate peaks: 8K and 4K remuxes, 1080p remux / web, 720p
const qualities: [string, number][] = [['8K', 250], ['4K', 120], ['1080p', 40], ['720p', 10]]
const mbit = (v: number | string | undefined) => (typeof v === 'number' ? Math.round(v) + ' Мбит/с' : v || '—')

export function SpeedBadges({ mbps }: { mbps: number }) {
  return (
    <span class="badges speed-badges">
      {qualities.map(([q, need]) => <span key={q} class={'badge ' + (mbps >= need ? 'badge--4k' : 'speed-badge--no')}>{q}</span>)}
    </span>
  )
}

// probeEcho: a TorrServer at base, asked from this browser? Its /echo is a short version string (401 with a login).
async function probeEcho(base: string): Promise<FoundTS | null> {
  const stop = new AbortController()
  const timer = setTimeout(() => stop.abort(), 800) // at home a TorrServer answers in milliseconds
  try {
    const resp = await tsFetch(base + '/echo', { signal: stop.signal, cache: 'no-store', credentials: 'omit', ...local(base) } as RequestInit)
    if (resp.status === 401) return { url: base, version: '', login: true }
    const v = (await resp.text()).trim()
    return resp.ok && v && v.length < 64 && !v.startsWith('<') ? { url: base, version: v, login: false } : null
  } catch {
    return null
  } finally {
    clearTimeout(timer)
  }
}

// scanBrowser: what a browser can look at — this computer and its home network. From an https page the browser lets
// requests into the home network only as "local network" ones (Chrome asks the viewer once). The network: the
// page's own when it was opened by a home IP, else this device's address as the server sees it, else the usual ones.
async function scanBrowser(): Promise<FoundTS[]> {
  const bases = ['http://127.0.0.1:8090', 'https://127.0.0.1:8091', 'http://127.0.0.1:8091']
  const net24 = (ip?: string) => (ip && homeIP.test(ip) && !ip.startsWith('127.') /* this computer: in the list already */ ? /^(\d+\.\d+\.\d+)\.\d+$/.exec(ip)?.[1] : undefined)
  let net = net24(location.hostname)
  if (!net) net = net24(await api.auth().then((a) => a.ip, () => undefined))
  const nets = net ? [net] : ['192.168.0', '192.168.1', '10.0.0']
  for (const n of nets) for (let i = 1; i < 255; i++) bases.push(`http://${n}.${i}:8090`, `http://${n}.${i}:8091`)
  const found: FoundTS[] = []
  let next = 0
  const worker = async () => {
    while (next < bases.length) {
      const f = await probeEcho(bases[next++])
      if (f) found.push(f)
    }
  }
  await Promise.all(Array.from({ length: 96 }, worker))
  return found.sort((a, b) => a.url.localeCompare(b.url))
}

// TorrServer on the box itself: our Android app installs TorrServe (the TorrServer app) from its GitHub releases
// (AndroidJS.installTorrServe); TorrServe downloads and runs TorrServer, which then answers at LOOPBACK. After an
// install started here the page watches for it and makes it this device's TorrServer by itself.
const LOOPBACK = 'http://127.0.0.1:8090'
const SETUP = 'kg_ts_setup' // when an install was started here (ms)

type BoxApp = { installed: number; name?: string }

function boxApp(): BoxApp | null {
  const a = (window as any).AndroidJS
  if (!a || typeof a.torrServe !== 'function') return null
  try {
    return JSON.parse(a.torrServe())
  } catch {
    return null
  }
}

// loopbackVersion: TorrServer's version when it answers on the box itself, else ""
async function loopbackVersion(): Promise<string> {
  const stop = new AbortController()
  const timer = setTimeout(() => stop.abort(), 2500)
  try {
    const r = await tsFetch(LOOPBACK + '/echo', { signal: stop.signal, cache: 'no-store', ...local(LOOPBACK) } as RequestInit)
    return r.ok ? (await r.text()).trim() || 'TorrServer' : r.status === 401 ? 'с паролем' : ''
  } catch {
    return ''
  } finally {
    clearTimeout(timer)
  }
}

function TorrServeOnBox({ current, use, pick, flash }: {
  current: string
  use: () => Promise<void>
  pick: <T>(title: string, options: Option<T>[], current: T | undefined, onPick: (v: T) => void) => void
  flash: (text: string) => void
}) {
  const android = (window as any).AndroidJS
  const [app, setApp] = useState<BoxApp | null>(boxApp)
  const [running, setRunning] = useState<string | null>(null) // null: checking
  useEffect(() => {
    let gone = false
    const check = async () => {
      const a = boxApp()
      const v = await loopbackVersion()
      if (gone) return
      setApp(a)
      setRunning(v)
      const started = Number(localStorage.getItem(SETUP) || 0)
      if (!started) return
      if (Date.now() - started > 30 * 60_000) {
        localStorage.removeItem(SETUP)
        return
      }
      if (v) {
        // it answers: this device's TorrServer from now on
        localStorage.removeItem(SETUP)
        if (deviceTS.get().url !== LOOPBACK) {
          await use()
          flash('TorrServer на приставке подключён')
        }
      } else if (a && a.installed >= 0 && !localStorage.getItem(SETUP + '_open')) {
        // installed, not running yet: TorrServe's own screen, where TorrServer is installed and started
        localStorage.setItem(SETUP + '_open', '1')
        android.openTorrServe()
        flash('В TorrServe установите и запустите сервер — KinoGo подключит его сам')
      }
    }
    check()
    const timer = setInterval(check, 5000)
    const onShow = () => document.visibilityState === 'visible' && check()
    document.addEventListener('visibilitychange', onShow)
    return () => {
      gone = true
      clearInterval(timer)
      document.removeEventListener('visibilitychange', onShow)
    }
  }, [])
  if (!app) return null
  const install = () => {
    localStorage.setItem(SETUP, String(Date.now()))
    localStorage.removeItem(SETUP + '_open')
    android.installTorrServe()
  }
  const installed = app.installed >= 0
  const mine = current === LOOPBACK
  const value = !installed ? 'Не установлен' : running === null ? 'Проверяю…' : running ? 'Работает, ' + running : 'TorrServe ' + (app.name || '').replace(/\.Client$/, '')
  const descr = !installed ? 'Поставить прямо на эту приставку: без компьютера и флешки. Дальше подскажем, что нажать'
    : running ? (mine ? 'Это TorrServer этого устройства' : 'Работает на приставке — можно сделать его TorrServer этого устройства')
      : 'TorrServe установлен, но сервер не запущен: откройте TorrServe и установите или запустите в нём TorrServer'
  const options: Option<string>[] = []
  if (running && !mine) options.push({ label: 'Использовать на этом устройстве', value: 'use' })
  options.push({ label: 'Открыть TorrServe', value: 'open' }, { label: 'Обновить TorrServe', value: 'update' }, { label: 'Отмена', value: '' })
  return (
    <Param name="TorrServer на приставке" value={value} descr={descr}
      onClick={() => {
        if (!installed) return install()
        pick('TorrServer на приставке', options, undefined, async (v) => {
          if (v === 'use') {
            await use()
            flash('Теперь TorrServer этого устройства — на приставке')
          } else if (v === 'open') android.openTorrServe()
          else if (v === 'update') install()
        })
      }} />
  )
}

// BoxClient: who opens the releases on a box with TorrServe installed — KinoGo or that app
function BoxClient({ pick }: { pick: <T>(title: string, options: Option<T>[], current: T | undefined, onPick: (v: T) => void) => void }) {
  const [client, setClient] = useState(settings.get().tsClient || 'inner')
  const app = boxApp()
  if (!app || app.installed < 0) return null
  return (
    <Param name="Чем открывать раздачи" value={client === 'app' ? 'Приложением TorrServe' : 'KinoGo'}
      descr={client === 'app'
        ? 'Раздача открывается в приложении TorrServe: его окно загрузки, выбор файла и плеер. KinoGo не помнит, где остановились'
        : 'KinoGo сам запускает плеер, помнит, где остановились, и включает следующую серию'}
      onClick={() => pick('Чем открывать раздачи', [{ label: 'KinoGo', value: 'inner' as const }, { label: 'Приложением TorrServe', value: 'app' as const }],
        client, (v) => { settings.set({ tsClient: v }); setClient(v); window.dispatchEvent(new Event('kg-health')) })} />
  )
}

// findTS: TorrServers next to this device, looked for from the device itself — the box scans its home network
// natively (AndroidJS); a browser does what it may (scanBrowser)
function findTS(): Promise<FoundTS[]> {
  const android = (window as any).AndroidJS
  if (android && typeof android.findTorrServers === 'function') {
    return new Promise((resolve) => {
      const cb = '__kgFound' + Date.now()
      const done = (list: FoundTS[]) => {
        delete (window as any)[cb]
        resolve(list || [])
      }
      ;(window as any)[cb] = done
      setTimeout(() => done([]), 30000)
      android.findTorrServers(cb)
    })
  }
  return scanBrowser()
}
const label = <T,>(options: Option<T>[], v: T) => (options.find((o) => o.value === v) || { label: String(v) }).label

const afterEpisodes: Option<NonNullable<S['afterEpisode']>>[] = [
  { label: 'Следующая через 10 с', value: 'next' }, { label: 'Сразу следующая', value: 'now' }, { label: 'Остановиться', value: 'stop' }]
const themes: Option<S['theme']>[] = [{ label: 'Тёмная', value: 'dark' }, { label: 'Светлая', value: 'light' }, { label: 'Как в системе', value: 'auto' }]
const sizes: Option<number>[] = [{ label: 'Меньше', value: 0.9 }, { label: 'Обычный', value: 1 }, { label: 'Больше', value: 1.1 }]
const dims: Option<number>[] = [100, 90, 80, 70, 60, 50, 40, 30, 20, 0].map((n) => ({ label: n + '%' + (n === 100 ? ' (как задумано)' : n === 0 ? ' (без затемнения)' : ''), value: n }))
const rewinds: Option<number>[] = [5, 10, 15, 30, 60].map((n) => ({ label: n + ' с', value: n }))
const audios: Option<S['browserAudio']>[] = [
  { label: 'Когда браузер не тянет', value: 'auto' }, { label: 'Всегда', value: 'remux' }, { label: 'Выключена', value: 'direct' },
]
const tracks: Option<S['audio']>[] = [{ label: 'Русская (дубляж)', value: 'rus' }, { label: 'Оригинальная', value: 'orig' }]
const subs: Option<S['subs']>[] = [{ label: 'Выключены', value: 'off' }, { label: 'Только форсированные (надписи)', value: 'forced' },
  { label: 'Русские', value: 'rus' }, { label: 'Любые', value: 'any' }]
const players: Option<S['player']>[] = [{ label: 'Плеер приставки', value: 'box' }, { label: 'Встроенный KinoGo', value: 'inner' }]
// the rating sites a card shows (Settings → Интерфейс → Рейтинги)
const ratingSites = [
  { id: 'kp', short: 'КП', label: 'Кинопоиск' }, { id: 'imdb', short: 'IMDb', label: 'IMDb' }, { id: 'tmdb', short: 'TMDB', label: 'TMDB' },
  { id: 'rt', short: 'RT', label: 'Rotten Tomatoes' }, { id: 'mc', short: 'MC', label: 'Metacritic' },
]
const tvPlayers: Option<S['player']>[] = [{ label: 'Плеер телевизора', value: 'box' }, { label: 'Встроенный KinoGo', value: 'inner' }]
const resolutions: Option<number>[] = [{ label: '4K', value: 2160 }, { label: '1080p', value: 1080 }, { label: '720p', value: 720 }]
const seeders: Option<number>[] = [1, 3, 5, 10].map((n) => ({ label: String(n), value: n }))

// TorrServer's settings offered here (its BTSets keys)
const MB = 1 << 20
const tsNumbers: { key: string; name: string; descr: string; options: Option<number>[] }[] = [
  { key: 'CacheSize', name: 'Размер кеша', descr: 'Сколько видео TorrServer держит в памяти',
    options: [64, 128, 256, 512, 1024, 2048].map((n) => ({ label: n >= 1024 ? n / 1024 + ' ГБ' : n + ' МБ', value: n * MB })) },
  { key: 'PreloadCache', name: 'Предзагрузка', descr: 'Какая часть кеша заполняется до старта',
    options: [0, 10, 25, 50, 75, 95].map((n) => ({ label: n + '%', value: n })) },
  { key: 'ReaderReadAHead', name: 'Упреждающее чтение', descr: 'Какая часть кеша читается впереди просмотра',
    options: [50, 70, 85, 95].map((n) => ({ label: n + '%', value: n })) },
  { key: 'ConnectionsLimit', name: 'Соединений на раздачу', descr: '',
    options: [15, 25, 50, 100, 200].map((n) => ({ label: String(n), value: n })) },
  { key: 'TorrentDisconnectTimeout', name: 'Держать раздачу после остановки', descr: '',
    options: [10, 30, 60, 120, 300].map((n) => ({ label: n < 60 ? n + ' с' : n / 60 + ' мин', value: n })) },
  { key: 'DownloadRateLimit', name: 'Ограничение загрузки', descr: '',
    options: [0, 2500, 5000, 10000, 25000].map((n) => ({ label: n ? n / 125 + ' Мбит/с' : 'Без ограничения', value: n })) },
  { key: 'UploadRateLimit', name: 'Ограничение раздачи', descr: '',
    options: [0, 250, 625, 1250, 2500].map((n) => ({ label: n ? n / 125 + ' Мбит/с' : 'Без ограничения', value: n })) },
]
const tsToggles: { key: string; name: string; descr: string }[] = [
  { key: 'ResponsiveMode', name: 'Быстрый режим чтения', descr: 'Отдаёт данные, не дожидаясь докачки кусков: недокачанное приходит нулями, и видео после перемотки ломается. KinoGo выключает его сам один раз; включите, только если знаете зачем' },
  { key: 'DisableUpload', name: 'Не раздавать', descr: 'Только качать (некоторые трекеры за это режут скорость)' },
  { key: 'RemoveCacheOnDrop', name: 'Чистить кеш при удалении раздачи', descr: '' },
]
const fastToggle = tsToggles[0] // ResponsiveMode: shown first (or its warning in its place, when on)


const imgQualities: Option<string>[] = [{ label: 'Низкое', value: 'low' }, { label: 'Среднее (по экрану)', value: 'mid' }, { label: 'Высокое (по умолчанию)', value: 'high' }]

// the Settings' own pages (everybody's), then Администрирование (admins) and its pages
const sectionOrder: SettingsSection[] = ['interface', 'player', 'releases', 'torrserver', 'trackers', 'tv', 'radio', 'ratings', 'access', 'telegram', 'admin', 'other']
const adminOrder: SettingsSection[] = ['users', 'sync', 'tgbot', 'brand', 'analytics', 'sites', 'probewalk', 'tvshared', 'stations', 'rent', 'tuning']
const isAdminPage = (id?: SettingsSection) => !!id && (id === 'admin' || adminOrder.includes(id))
const sectionTitles: Record<SettingsSection, string> = {
  interface: 'Интерфейс', player: 'Плеер', releases: 'Раздачи', torrserver: 'TorrServer', trackers: 'Трекеры', tv: 'ТВ', radio: 'Радио',
  ratings: 'Картинки', access: 'Профиль', telegram: 'Telegram', other: 'О программе',
  admin: 'Администрирование', users: 'Пользователи', sync: 'Мастер-база', tgbot: 'Telegram-бот', brand: 'Название и логотип',
  analytics: 'Аналитика', sites: 'Адреса трекеров', probewalk: 'Обход дорожек', tvshared: 'Общие плейлисты ТВ', stations: 'Радио сервера',
  rent: 'Аренда TorrServer', tuning: 'Таймауты и перезапуск',
}
const sectionHints: Record<SettingsSection, string> = {
  interface: 'Вид, тема, размер, анимация', player: 'Плеер приставки, буфер перед стартом, дорожки, субтитры',
  releases: 'Качество, сиды, оригинальная озвучка, 3D', torrserver: 'Через что идут фильмы: подключить, проверить, продлить',
  trackers: 'Какие включены, аккаунты; индекс в поиске', tv: 'Плейлисты IPTV этого устройства: каналы и программа передач',
  radio: 'Станции интернет-радио сервера', access: 'Кто смотрит, картинка, пароль, мои устройства',
  ratings: 'Качество постеров и кадров', telegram: 'Свой Telegram: вход через бота сервера', other: 'Версия, сброс настроек',
  admin: 'Всё, что настраивает администратор: пользователи и заявки, мастер-база, бот, название, аналитика, трекеры, таймауты',
  users: 'Все пользователи, их трекеры и устройства; заявки через Telegram',
  sync: 'Откуда сервер берёт каталог, раздачи и дорожки: адрес мастер-базы и ключ API',
  tgbot: 'Свой бот сервера для входа через Telegram: токен, кто привязан',
  brand: 'Как называется этот сервер: название во вкладке, в меню и на экране входа, свой логотип',
  analytics: 'Счётчики посещений на странице сервера: Google Analytics, Яндекс Метрика, свой код',
  sites: 'С какого адреса (зеркала) сервер ходит на каждый трекер',
  probewalk: 'Сервер сам читает дорожки раздач через мой TorrServer: когда, сколько, трафик',
  tvshared: 'Мои плейлисты ТВ, общие для пользователей, с которыми вы делитесь ТВ',
  stations: 'Список станций сервера: загрузить файл JSON, очистить',
  rent: 'Ваши серверы TorrServer для пользователей: адреса, загрузка, сроки',
  tuning: 'Ожидание трекеров и мастер-базы, кеш сервера, перезапуск сервера',
}

export function Settings({ section, tracker, active = true }: { section?: SettingsSection; tracker?: string; active?: boolean }) {
  useAmbient(active, true) // the frame behind stays (the screen it was opened from); none — the ground
  const [s, setS] = useState<S>(settings.get())
  const health = useHealth()
  const [menuOpen, setMenuOpen] = useState(false)
  const [ratingsOpen, setRatingsOpen] = useState(false)
  const [homeOpen, setHomeOpen] = useState(false) // the home rows' editor
  const [ask, setAsk] = useState<Ask | null>(null)
  const [ts, setTs] = useState<TsSettings | null>(null)
  const [tsBusy, setTsBusy] = useState(false)
  const [tsMore, setTsMore] = useState(false) // «Дополнительно» of the TorrServer page, unfolded
  const [note, setNote] = useState('')
  const android = (window as any).AndroidJS

  const [auth, setAuth] = useState<AuthState | null>(null)
  // at home with the home network trusted: no passwords, no logging out — just a choice of user
  const home = !!auth && auth.lan && auth.lan_trusted
  const [picking, setPicking] = useState(false)
  const [index, setIndex] = useState<TrackersIndex | null>(null)
  const [indexDone, setIndexDone] = useState(false) // its answer came (or its error): the trackers page shows whole
  useEffect(() => {
    if (section === 'trackers' && auth && auth.user) {
      api.trackersIndex().then((r) => { setIndex(r); setIndexDone(true) }, () => setIndexDone(true))
    }
  }, [section, auth && auth.user && auth.user.admin])
  const [who, setWho] = useState(false)
  // another user on this device: their own state comes in — start over
  const switchTo = (name: string, pin?: string) => settle().then(() => api.authSwitch(name, pin)).then(() => { location.reload(); return '' }, (e) => String(e.message || e))
  // out of a children's profile: the parents' PIN first
  const kidsLocked = !!(auth && auth.user && auth.user.kids)
  const leave = (hint: string, then: (pin?: string) => Promise<string>) => (kidsLocked
    ? setAsk({ kind: 'pin', hint, then })
    : then().then((err) => { if (err) flash(err) }))
  const [devErr, setDevErr] = useState(deviceSaveError) // the server did not keep this device's settings: why
  useEffect(() => {
    const on = () => setDevErr(deviceSaveError)
    window.addEventListener('kg-device-error', on)
    return () => window.removeEventListener('kg-device-error', on)
  }, [])
  const [accounts, setAccounts] = useState<TrackerAccount[] | null>(null)
  // opened for one tracker (the releases' screen): its window, once
  const asked = useRef(false)
  useEffect(() => {
    const a = !asked.current && tracker && accounts && accounts.find((x) => x.id === tracker)
    if (!a) return
    asked.current = true
    setAsk({ kind: 'tracker', account: a })
  }, [accounts])
  useEffect(() => {
    api.accounts().then(setAccounts, () => setAccounts([]))
  }, [])
  const [authDone, setAuthDone] = useState(false)
  useEffect(() => {
    api.auth().then((a) => { setAuth(a); setAuthDone(true) }, () => setAuthDone(true))
  }, [])
  const admin = !!(auth && auth.user && auth.user.admin)
  // what waits for an admin in Администрирование: Telegram's requests, a master not set or failing (its red dot)
  const [adminAlert, setAdminAlert] = useState({ requests: 0, master: false })
  useEffect(() => {
    if (!admin || (section && section !== 'admin')) return
    api.tgAdmin().then((a) => setAdminAlert((x) => ({ ...x, requests: a.requests.length })), () => {})
    api.masterSettings().then((m) => setAdminAlert((x) => ({ ...x, master: !m.on || !!m.status.error })), () => {})
  }, [admin, section])
  const adminDot = (id: SettingsSection) => (id === 'admin' ? adminAlert.requests > 0 || adminAlert.master
    : id === 'users' ? adminAlert.requests > 0 : id === 'sync' ? adminAlert.master : false)
  // toAdmin: a line in a section of one's own that leads to the admins' part of it (admins only)
  const toAdmin = (id: SettingsSection, descr: string) => (admin
    ? <Param name={'Администрирование · ' + sectionTitles[id]} descr={descr} onClick={() => go({ name: 'settings', section: id })} /> : null)
  const [dts, setDts] = useState<DeviceTS>(deviceTS.get)
  // the TorrServer this device uses (its own, else the shared one), as this device reaches it: does it answer, and
  // its own settings (cache, preload, connections…)
  const [own, setOwn] = useState<{ version?: string; error?: string; backup?: boolean; url?: string; auth?: string; ts?: Record<string, number | boolean> } | null>(null)
  const loadOwn = async () => {
    setOwn({})
    const st = await torr.status()
    const sets = st.error ? undefined : await torr.settings().catch(() => undefined)
    setOwn({ version: st.version, error: st.error, backup: st.backup, url: st.url, auth: st.auth, ts: sets })
    loadBackup()
  }
  // the backup TorrServer as this device reaches it (undefined: being asked, null: none set)
  const [backupSt, setBackupSt] = useState<TsStatus | null | undefined>(undefined)
  const loadBackup = () => {
    setBackupSt(undefined)
    torr.backupStatus().then(setBackupSt, () => setBackupSt(null))
  }
  useEffect(() => {
    loadOwn()
    // the client turned TorrServer's «быстрый режим чтения» off meanwhile (torr.ts fastOff): its warning goes
    const again = () => torr.settings().then((sets) => setOwn((o) => (o && o.ts ? { ...o, ts: sets } : o)), () => {})
    window.addEventListener('kg-ts-sets', again)
    return () => window.removeEventListener('kg-ts-sets', again)
  }, [])
  // the device's TorrServer changed: the client forgets what it learnt and asks it again
  const deviceChanged = async () => {
    torrReset()
    setDts(deviceTS.get())
    setSpeed('')
    setSpeedFor(null)
    await loadOwn()
  }
  const [speed, setSpeed] = useState<string>('')
  const [speedFor, setSpeedFor] = useState<number | null>(null) // the video's path: this device's link, else the server's
  const [finding, setFinding] = useState(false)
  // the device measures its link to TorrServer along the video's path (its players' address)
  const runSpeed = async () => {
    setSpeed('Меряю…')
    setSpeedFor(null)
    const t = await target()
    if (!t) {
      setSpeed('TorrServer не задан')
      return
    }
    const d = deviceTS.get()
    const dev = await measureLink(t.device && d.player ? d.player : t.url, t.auth)
    setSpeed('Это устройство ↔ TorrServer: ' + mbit(dev))
    setSpeedFor(typeof dev === 'number' ? dev : null)
  }
  // toHttps: this browser cannot reach an http TorrServer from this https page — TorrServer's own https (8091) as this
  // device's TorrServer (only here: the user's other devices, a box's players, keep the http one). The viewer opens
  // it in a new tab and accepts its self-signed certificate first; then it is checked from here.
  const toHttps = (twin: string, login: { user: string; password: string }) => {
    window.open(twin, '_blank', 'noopener')
    pick('Открылся TorrServer по https и сертификат принят?', [
      { label: 'Да — взять ' + twin + ' на этом устройстве', value: true }, { label: 'Отмена', value: false }], true,
    async (yes) => {
      if (!yes) return
      const f = await probeEcho(twin)
      if (!f) {
        flash('По ' + twin + ' TorrServer не отвечает: включён ли у него https (порт 8091) и принят ли сертификат в этом браузере?')
        return
      }
      deviceTS.set({ url: twin, user: login.user, password: login.password, player: '' })
      await deviceChanged()
      flash('Теперь здесь TorrServer по https')
    }, true)
  }
  const useFound = async (f: FoundTS) => {
    const twin = httpsTwin(f.url)
    if (twin) return toHttps(twin, { user: '', password: '' })
    // no TorrServer yet: the one found becomes the user's on all their devices (the box's own address means nothing to
    // the others, a guest has no settings on the server)
    if (ts && !ts.error && !ts.url && !ts.rented && !dts.url && !/^https?:\/\/(127\.|localhost)/.test(f.url)) {
      try {
        setTs(await api.setTsSettings({ url: f.url }))
        torrReset()
        await loadOwn()
        flash(f.login ? 'Подключили. Он просит логин и пароль: впишите их ниже' : 'Готово, можно смотреть')
        return
      } catch { /* this device's then */ }
    }
    deviceTS.set({ url: f.url })
    await deviceChanged()
    if (f.login) setDevice('Логин TorrServer', 'user', 'TorrServer просит логин и пароль')
  }
  const runFind = async () => {
    if (finding) return
    setFinding(true)
    const list = await findTS().catch(() => [] as FoundTS[])
    setFinding(false)
    if (!list.length) {
      flash('TorrServer в сети не найден')
      return
    }
    // always ask: the one found may be not the viewer's
    const options: Option<FoundTS | null>[] = list.map((f) => ({ label: f.url + (f.login ? ' · с паролем' : f.version ? ' · ' + f.version : '') + (httpsTwin(f.url) ? ' · отсюда — по https' : ''), value: f }))
    options.push({ label: 'Отмена', value: null })
    pick(list.length === 1 ? 'Найден TorrServer — взять его?' : 'Найдено ' + list.length + ' — какой взять?', options,
      list.find((f) => f.url === dts.url), (f) => {
        if (f) useFound(f)
      })
  }
  const loadTs = () => api.tsSettings().then(setTs, (e) => setTs({ url: '', default_url: '', save_db: false, error: String(e.message || e) }))
  useEffect(() => {
    loadTs()
  }, [])
  // this device's TorrServer: kept here, the client talks to it itself (torr.ts)
  const setDevice = (title: string, key: keyof DeviceTS, hint: string) => setAsk({
    kind: 'input', title, value: dts[key] || '', hint, secret: key === 'password', clear: 'Очистить',
    onSave: async (v) => {
      // an address typed without a scheme: the one where TorrServer answers (http, then https)
      deviceTS.set({ [key]: key === 'url' || key === 'player' ? await withScheme(v) : v })
      await deviceChanged()
    },
  })

  const set = (patch: Partial<S>) => {
    settings.set(patch)
    setS(settings.get())
    applyLook()
  }
  // changed on another device while this page is open
  useEffect(() => {
    const on = () => setS(settings.get())
    window.addEventListener('kg-settings', on)
    return () => window.removeEventListener('kg-settings', on)
  }, [])
  const pick = <T,>(title: string, options: Option<T>[], current: T | undefined, onPick: (v: T) => void, confirm = false) =>
    setAsk({ kind: 'pick', title, options, current, confirm, onPick })
  const flash = (text: string) => {
    setNote(text)
    setTimeout(() => setNote((n) => (n === text ? '' : n)), 3000)
  }

  // TorrServer's own settings, written on the TorrServer this device uses (from here)
  const saveOwn = async (patch: Record<string, number | boolean>) => {
    setTsBusy(true)
    const was = own && own.ts
    // shown at once (TorrServer takes seconds over a write), put back if it refuses
    setOwn((o) => (o && o.ts ? { ...o, ts: { ...o.ts, ...patch } } : o))
    try {
      const sets = await torr.setSettings(patch)
      setOwn((o) => ({ ...(o || {}), ts: sets }))
    } catch (e) {
      setOwn((o) => ({ ...(o || {}), ts: was || undefined }))
      flash(String((e as Error).message || e))
    } finally {
      setTsBusy(false)
    }
  }
  const saveTs = async (body: Parameters<typeof api.setTsSettings>[0]) => {
    setTsBusy(true)
    try {
      setTs(await api.setTsSettings(body))
    } catch (e) {
      flash(String((e as Error).message || e))
    } finally {
      setTsBusy(false)
    }
  }

  const saved = localStorage.getItem('kg_mode')
  const views: Option<string>[] = [
    { label: 'Телевизор', value: 'tv' }, { label: 'Компьютер', value: 'desktop' },
    { label: 'Определять само (сейчас ' + (mode === 'tv' ? 'телевизор' : 'компьютер') + ')', value: 'auto' },
  ]

  // a children's profile has «Интерфейс» and «Доступ» only: another section reached by a link (an error's
  // «Настройки → TorrServer», the TV screen's «Открыть настройки») says so instead of offering its settings
  if (kidsLocked && section && section !== 'interface' && section !== 'access') {
    return (
      <div class="page settings">
        <h1 class="page__title">{'Настройки · ' + (sectionTitles[section] || '')}</h1>
        <div class="muted">Недоступно в детском профиле. Попросите взрослого.</div>
        <div class="params"><Param name="К настройкам" onClick={() => go({ name: 'settings' })} /></div>
      </div>
    )
  }

  // Настройки → TorrServer. In plain words for somebody who never heard of it: does it work and through what (tsNow),
  // then the two ways to have one — the rented and one's own — with only what each needs; the logins, the second
  // addresses, the backup, this device's own one and TorrServer's own settings are folded in «Дополнительно» (tsMore)
  const tsPage = (ts: TsSettings) => {
    const known = !!own && !!(own.version || own.error)
    // a guest has no settings on the server: their TorrServer is this device's, in the same lines as everybody's
    const guest = !!(auth && auth.user && auth.user.guest)
    const plain = (u: string) => u.replace(/^https?:\/\//, '')
    // through what the films go on this device
    const via = dts.url ? 'device' : byTorrServe() ? 'app' : ts.rented ? 'rent' : ts.url ? 'mine' : 'none'
    const name = { device: (guest ? 'ваш TorrServer, ' : 'TorrServer только этого устройства, ') + plain(dts.url || ''), app: 'приложение TorrServe на этой приставке', rent: 'арендованный сервер «' + ts.rented + '»', mine: 'ваш TorrServer, ' + plain(ts.url), none: '' }[via]
    const locked = known && !!own!.error && /логин|парол|401/i.test(own!.error) // it asks for a login: those lines come up
    const again = async () => { torrReset(); await loadOwn() }
    // a line of the user's own TorrServer: its value typed in a window, saved on the server
    const line = (key: 'public_url' | 'user' | 'password' | 'backup_url' | 'backup_public_url' | 'backup_user' | 'backup_password',
      title: string, ask: string, value: string, hint: string, descr?: string) => (
      <Param key={key} name={title} value={value || 'Нет'} descr={descr} onClick={() => setAsk({
        kind: 'input', title: ask, value: key.endsWith('password') ? '' : value, hint, secret: key.endsWith('password'), clear: key === 'public_url' && ts.default_public_url ? undefined : 'Очистить',
        onSave: async (v) => {
          try {
            setTs(await api.setTsSettings({ [key]: key === 'backup_url' && v.trim() ? await withScheme(v) : v }))
            await again()
          } catch (e) {
            return String((e as Error).message || e)
          }
        },
      })} />
    )
    const login = (
      <>
        {line('user', 'Логин', 'Логин TorrServer', ts.user || '', 'Пусто — без пароля', 'Нужен, только если вы сами закрыли свой TorrServer паролем')}
        {ts.user ? line('password', 'Пароль', 'Пароль TorrServer', ts.has_password ? '••••••' : '', 'Новый пароль') : null}
      </>
    )
    const deviceLogin = (
      <>
        <Param name="Логин" value={dts.user || 'Нет'} descr="Нужен, только если этот TorrServer закрыт паролем"
          onClick={() => setDevice('Логин TorrServer', 'user', 'Пусто — без пароля')} />
        <Param name="Пароль" value={dts.password ? '••••••' : 'Нет'} onClick={() => setDevice('Пароль TorrServer', 'password', '')} />
      </>
    )
    const address = () => guest ? setDevice('Адрес TorrServer', 'url', 'Например, 192.168.1.5:8090. Его показывает сам TorrServer') : setAsk({
      kind: 'input', title: 'Адрес TorrServer', value: ts.url, clear: ts.default_url ? undefined : 'Очистить',
      hint: ts.default_url ? 'Пусто — по умолчанию (' + ts.default_url + ')' : 'Например, 192.168.1.5:8090. Его показывает сам TorrServer',
      onSave: async (v) => {
        try {
          setTs(await api.setTsSettings({ url: v.trim() ? await withScheme(v) : '' }))
          await again()
        } catch (e) {
          return String((e as Error).message || e)
        }
      },
    })
    const find = (
      <Param name="Найти автоматически" value={finding ? 'Ищу…' : undefined}
        descr={(window as any).AndroidJS ? 'Если TorrServer уже стоит на приставке или компьютере дома — найдём его сами'
          : 'Если TorrServer уже стоит дома — найдём его сами (браузер может спросить разрешение на поиск в домашней сети)'}
        onClick={runFind} />
    )
    const box = (
      <TorrServeOnBox current={dts.url} pick={pick} flash={flash} use={async () => {
        deviceTS.set({ url: LOOPBACK, user: '', password: '', player: '' })
        await deviceChanged()
      }} />
    )
    const guide = (
      <Param name="Как поставить TorrServer" value={inBrowser ? 'Открыть' : location.host + '/apps'}
        descr={inBrowser ? 'На приставку, компьютер или NAS — по шагам' : 'Откройте этот адрес на телефоне или компьютере: там всё по шагам'}
        onClick={() => { if (inBrowser) go({ name: 'guide', at: 'torrserver' }) }} />
    )
    const mine = (
      <>
        {ts.url ? (
          <Param name="Адрес" value={plain(ts.url)} descr={via === 'rent' ? 'Сейчас вместо него — арендованный' : 'Работает на всех ваших устройствах. Нажмите, чтобы изменить'} onClick={address} />
        ) : null}
        {ts.url && locked && via === 'mine' ? login : null}
        {!ts.url ? find : null}
        {!ts.url ? <Param name="Ввести адрес вручную" descr="Если вы его знаете: например, 192.168.1.5:8090" onClick={address} /> : null}
        {box}
        {!ts.url ? guide : null}
      </>
    )
    const ownTop = via !== 'rent' || !!ts.url // who watches through the rented one and has no other: nothing to do here
    const rent = <MyRent key="rent" ask={setAsk} flash={flash} onDevice={!!dts.url} changed={async () => { setTs(await api.tsSettings()); await again() }} />
    const ownBlock = ownTop ? (
      <>
        <div class="params__title">{ts.url ? 'Свой TorrServer' : 'Свой TorrServer — бесплатно'}</div>
        {mine}
      </>
    ) : null
    return (
      <div class="params">
        {/* an https page, an http TorrServer that does not answer: most likely the browser refused it — say so and
            offer TorrServer's own https (not inside the TV's frame: its own player has no such rule) */}
        {!ts.error && own && own.error && own.url && !own.backup && httpsTwin(own.url) && !framed ? (
          <Param name="Браузер не пускает на http-адрес TorrServer" value="Перейти на https" warn alert
            descr={'Страница открыта по https, а TorrServer — по http: Safari и Firefox туда не пускают, Chrome — только с разрешения на доступ к локальной сети. '
              + 'Включите https у TorrServer (порт 8091, MatriX умеет сам). Нажмите — откроется ' + httpsTwin(own.url) + ': примите сертификат, и это устройство станет брать TorrServer по https'}
            onClick={() => toHttps(httpsTwin(own.url!)!, dts.url ? { user: dts.user, password: dts.password } : loginOf(own.auth))} />
        ) : null}
        {via === 'none' ? (
          <Param name="Пока не подключён" value="Выбрать" warn alert
            descr="TorrServer — программа, которая превращает раздачу в видео: без неё фильмы не идут. Подключается один раз. Нажмите — поможем выбрать"
            onClick={() => openStart({ address, closed: () => { loadTs(); again() } })} />
        ) : via === 'app' ? (
          <Param name="Можно смотреть" value="Подключено" tone="ok" descr={'Фильмы открывает ' + name} onClick={again} />
        ) : !known ? <Param name="Проверяю…" descr={'Фильмы идут через ' + name} onClick={() => {}} />
          : own!.error ? (
            <Param name="TorrServer не отвечает" value="Проверить ещё раз" warn alert
              descr={(locked ? 'Он просит логин и пароль: впишите их ниже. ' : via === 'rent' ? 'Проверьте интернет на этом устройстве или подождите немного. ' : 'Проверьте, включено ли устройство, на котором он стоит. ')
                + 'Сейчас выбран ' + name + '. Причина: ' + own!.error}
              onClick={again} />
          ) : (
            <Param name="Всё работает, можно смотреть" value="Подключено" tone="ok"
              descr={own!.backup ? 'Основной не отвечает, поэтому фильмы пока идут через запасной, ' + plain(ts.backup_url || '') : 'Фильмы идут через ' + name}
              onClick={again} />
          )}
        {/* TorrServer's «responsive» reads hand a piece not downloaded yet as zeros: the video breaks after a seek
            (a browser: «cannot play», a box's decoder errors) — said first, with the way out */}
        {own && own.ts && own.ts.ResponsiveMode && !(ts.rented && !dts.url) ? (
          <Param name="Видео может ломаться после перемотки" value="Исправить" warn alert
            descr="В TorrServer включён быстрый режим чтения: он отдаёт ещё не скачанные куски пустыми. Нажмите, чтобы выключить"
            onClick={() => saveOwn({ ResponsiveMode: false }).then(() => flash('Быстрый режим чтения выключен'))} />
        ) : null}
        {via !== 'none' && via !== 'app' && !(known && own!.error) ? (
          <Param name="Проверить скорость" descr={speed || 'Хватит ли её для 4K на этом устройстве. Займёт несколько секунд'} onClick={runSpeed}>
            {speedFor !== null ? <SpeedBadges mbps={speedFor} /> : null}
          </Param>
        ) : null}
        {dts.url ? (
          <>
            <div class="params__title">{guest ? 'Свой TorrServer' : 'Только на этом устройстве'}</div>
            <Param name="Адрес" value={plain(dts.url)} descr={guest ? 'Запомнен на этом устройстве. Нажмите, чтобы изменить' : 'На других ваших устройствах — общий'}
              onClick={guest ? address : () => setDevice('TorrServer этого устройства', 'url', 'Как его видит это устройство: http://192.168.1.5:8090. Пусто — общий для всех устройств')} />
            {locked ? deviceLogin : null}
            {guest ? null : <Param name="Вернуть общий" descr="Смотреть здесь так же, как на остальных ваших устройствах"
              onClick={() => pick('Забыть TorrServer этого устройства и вернуться к общему?', [{ label: 'Вернуть', value: true }, { label: 'Отмена', value: false }], false,
                async (yes) => {
                  if (!yes) return
                  deviceTS.set({ url: '' })
                  await deviceChanged()
                  flash('Теперь общий TorrServer')
                }, true)} />}
          </>
        ) : null}
        {guest ? (dts.url ? null : ownBlock) : ts.error ? null : ts.url && !ts.rented ? <>{ownBlock}{rent}</> : <>{rent}{ownBlock}</>}
        <div class="params__title">Остальное</div>
        <Param name="Дополнительно" value={tsMore ? 'Свернуть' : 'Показать'} descr="Для тех, кто разбирается. Если всё работает, сюда можно не заходить"
          onClick={() => setTsMore(!tsMore)} />
        {tsMore ? (
          <>
            {!ts.error ? (
              <>
                {!ownTop || ts.url ? <div class="params__title">Свой TorrServer</div> : null}
                {!ownTop ? mine : null}
                {ts.url ? (
                  <>
                    {!(locked && via === 'mine') ? login : null}
                    {!ts.away || ts.public_url || ts.default_public_url ? line('public_url', 'Адрес вне дома', 'Адрес TorrServer вне дома', ts.public_url || ts.default_public_url || '',
                      ts.default_public_url ? 'Пусто — по умолчанию (' + ts.default_public_url + ')' : 'Например, https://torr.example.com', 'Чтобы смотреть не из домашней сети. Пусто — везде один адрес') : null}
                    <Param name="Хранить раздачи в списке TorrServer" value={ts.save_db} descr="Иначе раздача уходит из TorrServer после просмотра"
                      onClick={() => saveTs({ save_db: !ts.save_db }).then(() => torrReset())} />
                    {guide}
                  </>
                ) : null}
                {toAdmin('probewalk', 'Сервер сам читает дорожки раздач через мой TorrServer')}
                <div class="params__title">Запасной — если основной не отвечает</div>
                {line('backup_url', 'Адрес', 'Запасной TorrServer', ts.backup_url || '', 'Например, http://192.168.1.6:8090. Пусто — без запасного',
                  !ts.backup_url ? 'Другой компьютер или сервер у друзей: включится сам'
                    : (backupSt === undefined ? 'Проверяю…' : !backupSt ? 'Не проверить отсюда' : backupSt.error ? 'Не отвечает отсюда: ' + backupSt.error : 'Работает, ' + backupSt.version)
                      + (own && own.backup ? ' · сейчас вместо основного' : ''))}
                {ts.backup_url ? (
                  <>
                    {line('backup_user', 'Логин', 'Логин запасного TorrServer', ts.backup_user || '', 'Пусто — без пароля', 'Нужен, только если он закрыт паролем')}
                    {ts.backup_user ? line('backup_password', 'Пароль', 'Пароль запасного TorrServer', ts.backup_has_password ? '••••••' : '', 'Новый пароль') : null}
                    {!ts.away || ts.backup_public_url ? line('backup_public_url', 'Адрес вне дома', 'Запасной TorrServer вне дома', ts.backup_public_url || '', 'Например, https://torr2.example.com', 'Пусто — везде один адрес') : null}
                  </>
                ) : null}
              </>
            ) : null}
            {guest && !dts.url ? null : <div class="params__title">{guest ? 'Свой TorrServer' : 'Другой TorrServer только на этом устройстве'}</div>}
            {guest && !dts.url ? null : !dts.url ? (
              <>
                <Param name="Адрес" value="Нет" descr="Нужен редко: например, для приставки в другом доме"
                  onClick={() => setDevice('TorrServer этого устройства', 'url', 'Как его видит это устройство: http://192.168.1.5:8090. Пусто — общий для всех устройств')} />
                {ts.url || !ownTop ? find : null}
              </>
            ) : (
              <>
                {!locked ? deviceLogin : null}
                <Param name="Адрес для плееров" value={dts.player || 'Тот же'} descr="Если плееры видят TorrServer по другому адресу, чем это устройство"
                  onClick={() => setDevice('Адрес для плееров', 'player', 'Например, http://192.168.1.5:8090. Пусто — тот же')} />
                {find}
              </>
            )}
            <BoxClient pick={pick} />
            <div class="params__title">Настройки самого TorrServer</div>
            {ts.rented && !dts.url ? <div class="uadmin__hint muted">Настройки арендованного TorrServer задаёт администратор</div> : own && own.ts ? (
              <>
                {tsNumbers.map((p) => (
                  <Param key={p.key} name={p.name} value={label(p.options, own.ts![p.key] as number)} descr={p.descr}
                    onClick={() => pick(p.name, p.options, own.ts![p.key], (v) => saveOwn({ [p.key]: v }))} />
                ))}
                {tsToggles.filter((p) => p !== fastToggle || !own.ts![p.key]).map((p) => (
                  <Param key={p.key} name={p.name} value={!!own.ts![p.key]} descr={p.descr}
                    onClick={() => saveOwn({ [p.key]: !own.ts![p.key] })} />
                ))}
              </>
            ) : <div class="uadmin__hint muted">{via === 'none' ? 'Появятся, когда TorrServer будет подключён' : own && own.error ? 'Недоступны: TorrServer не отвечает отсюда' : 'Читаю настройки…'}</div>}
          </>
        ) : null}
        {tsBusy ? <div class="muted">Сохраняю…</div> : null}
      </div>
    )
  }

  return (
    // not recorded by Metrika's Webvisor: the admin's pages (users, keys, tokens), and the user's own (their TorrServer,
    // playlists, devices): ym-hide-content
    <div class="page settings ym-hide-content">
      <h1 class="page__title">{section ? 'Настройки · ' + (section !== 'admin' && isAdminPage(section) ? 'Администрирование · ' : '') + sectionTitles[section] : 'Настройки'}</h1>
      {!section && !kidsLocked ? <HealthNotes /> : null}
      {!section && devErr ? <div class="error">Настройки этого устройства не сохранились на сервере: {devErr}</div> : null}
      {!section ? (
        <div class="params">
          {sectionOrder.filter((id) => (!(auth && auth.user && auth.user.kids) || id === 'interface' || id === 'access')
            && !(id === 'tv' && auth && auth.user && auth.user.guest) // a guest has no TV (the server refuses playlists)
            && !(id === 'telegram' && auth && auth.user && auth.user.guest)
            && (id !== 'admin' || admin)).map((id) => (
            <Param key={id} name={sectionTitles[id]} descr={sectionHints[id]} alert={sectionAlert(id, health) || adminDot(id)}
              onClick={() => go({ name: 'settings', section: id })} />
          ))}
        </div>
      ) : null}
      {/* Администрирование: its pages (admins; another user who got here sees only that it is not theirs) */}
      {section === 'admin' && admin ? (
        <div class="params">
          {adminOrder.map((id) => (
            <Param key={id} name={sectionTitles[id]} descr={sectionHints[id]} alert={adminDot(id)}
              onClick={() => go({ name: 'settings', section: id })} />
          ))}
        </div>
      ) : null}
      {isAdminPage(section) && authDone && !admin ? <div class="params"><div class="uadmin__hint muted">Только для администратора</div></div> : null}
      {note ? <Layered><div class="settings__note">{note}</div></Layered> : null}

      {section === 'interface' ? (
        <>
      <div class="params">
        <div class="params__title">Экран и меню</div>
        <Param name="Вид" value={label(views, saved || 'auto')} descr="Телевизор — пульт и крупно, компьютер — мышь и плотнее"
          onClick={() => pick('Вид', views, saved || 'auto', (v) => setMode(v as 'tv' | 'desktop' | 'auto'))} />
        <Param name="Тема" value={label(themes, s.theme)} onClick={() => pick('Тема', themes, s.theme, (v) => set({ theme: v }))} />
        <Param name="Размер интерфейса" value={label(sizes, s.scale)} descr="На этом устройстве" onClick={() => pick('Размер интерфейса', sizes, s.scale, (v) => set({ scale: v }))} />
        <Param name="Меню" value={(s.menuHidden || []).length ? 'скрыто ' + (s.menuHidden || []).length : 'все пункты'}
          descr="Что показывать в боковом меню и в каком порядке · ваше, на всех ваших устройствах"
          onClick={() => setMenuOpen(true)} />
        <Param name="Главная" value={(s.homeHidden || []).length ? 'скрыто рядов: ' + (s.homeHidden || []).length : (s.homeOrder || []).length && (s.homeOrder || []).join() !== homeRows.map((x) => x.id).join() ? 'свой порядок' : 'как есть'}
          descr="Какие ряды показывать на главной и в каком порядке · ваше, на всех ваших устройствах"
          onClick={() => setHomeOpen(true)} />
        <div class="params__title">Оформление</div>
        <Param name="Фон главной" value={s.bg === 'dark' ? 'тёмный' : s.bg === 'gradient' ? 'градиент' : s.bg === 'poster' ? 'постер' : 'кадр фильма'}
          descr="Под рядами главной и разделов — размытый кадр или постер фильма в фокусе (плавно сменяется), тёплый градиент или просто тёмный · на этом устройстве"
          onClick={() => pick('Фон главной', [{ label: 'Кадр фильма', value: 'blur' }, { label: 'Постер', value: 'poster' }, { label: 'Градиент', value: 'gradient' }, { label: 'Тёмный', value: 'dark' }], s.bg || 'blur',
            (v) => set({ bg: v as 'blur' | 'poster' | 'gradient' | 'dark' }))} />
        {!s.bg || s.bg === 'blur' || s.bg === 'poster' ? (
          <Param name="Затемнение фона" value={(s.bgDim ?? 100) + '%'}
            descr="Насколько притемнять кадр или постер под рядами главной и разделов: 100% — как задумано, меньше — фон ярче. Размытие остаётся · на этом устройстве"
            onClick={() => pick('Затемнение фона', dims, s.bgDim ?? 100, (v) => set({ bgDim: v }))} />
        ) : null}
        {mode === 'tv' ? (
          <Param name="Фон меню" value={label(sideBgs, s.sideBg || 'dark')}
            descr="Боковое меню поверх экрана: тёмное, полупрозрачное (экран просвечивает) или размытое (просвечивает размытым; тяжелее для слабой приставки) · на этом устройстве"
            onClick={() => pick('Фон меню', sideBgs, s.sideBg || 'dark', (v) => set({ sideBg: v }))} />
        ) : null}
        <Param name="Затемнение в карточке" value={(s.cardDim ?? 100) + '%'}
          descr="Насколько притемнять кадр и трейлер за карточкой фильма или сериала: 100% — как задумано, меньше — ярче. Текст ниже шапки остаётся на тёмном · на этом устройстве"
          onClick={() => pick('Затемнение в карточке', dims, s.cardDim ?? 100, (v) => set({ cardDim: v }))} />
        <Param name="Красота" value={s.beauty !== false}
          descr="Градиенты и полупрозрачность: фон под верхней панелью, полупрозрачные кнопки, градиент главной. Выключить — проще и легче для слабой приставки · на этом устройстве"
          onClick={() => set({ beauty: s.beauty === false })} />
        <Param name="Анимация" value={s.animation} descr="Выключить на слабой приставке · на этом устройстве" onClick={() => set({ animation: !s.animation })} />
        <div class="params__title">Карточка фильма</div>
        <Param name="Фоновые картинки" value={s.backdrops} descr="Кадр из фильма за карточкой (и за заставкой) · на этом устройстве" onClick={() => set({ backdrops: !s.backdrops })} />
        <Param name="Описание" value={s.cardPlot === 'button' ? 'Кнопкой' : s.cardPlot === false ? 'Выкл' : 'Под кнопками'}
          descr="Описание фильма на карточке: под кнопками, кнопкой «Описание» рядом с закладками (откроется окном) или не показывать"
          onClick={() => pick('Описание', [{ label: 'Под кнопками', value: 'under' }, { label: 'Кнопкой', value: 'button' }, { label: 'Не показывать', value: 'off' }],
            s.cardPlot === 'button' ? 'button' : s.cardPlot === false ? 'off' : 'under',
            (v) => set({ cardPlot: v === 'button' ? 'button' : v !== 'off' }))} />
        <Param name="Персоны" value={s.cardPeople !== false} descr="Режиссёры и актёры ниже на карточке"
          onClick={() => set({ cardPeople: s.cardPeople === false })} />
        <Param name="Знаете ли вы, что…" value={s.cardFacts !== false} descr="Факты и ошибки в фильме с Кинопоиска на карточке, факты об актёрах и режиссёрах на их странице"
          onClick={() => set({ cardFacts: s.cardFacts === false })} />
        <Param name="Похожие" value={s.cardRelated !== false} descr="Ряды похожих фильмов, сиквелов и приквелов внизу карточки"
          onClick={() => set({ cardRelated: s.cardRelated === false })} />
        <Param name="Кадры" value={s.cardStills !== false} descr="Кадры из фильма с Кинопоиска на карточке"
          onClick={() => set({ cardStills: s.cardStills === false })} />
        <Param name="Награды" value={s.cardAwards !== false} descr="Награды и номинации фильма с Кинопоиска"
          onClick={() => set({ cardAwards: s.cardAwards === false })} />
        <Param name="Подробности" value={s.cardDetails !== false} descr="Бюджет и сборы, премьеры и дистрибьюторы, оценки критиков и рецензии с Кинопоиска"
          onClick={() => set({ cardDetails: s.cardDetails === false })} />
        <Param name="Порядок серий" value={s.episodesNewFirst ? 'Сначала новые' : 'С первой'}
          descr="Серии сезона на карточке сериала: с первой или с новых (сразу видно, когда выйдет следующая)"
          onClick={() => set({ episodesNewFirst: !s.episodesNewFirst })} />
        <Param name="Порядок сезонов" value={s.seasonsNewFirst ? 'Сначала новые' : 'С первого'}
          descr="Сезоны на карточке сериала: с первого или с нового. Сначала новые — карточка открывается на последнем сезоне, если вы ещё ничего не смотрели"
          onClick={() => set({ seasonsNewFirst: !s.seasonsNewFirst })} />
        <Param name="Постер на карточке" value={s.cardPoster !== false} descr="Постер слева на карточке фильма — с «Смотреть» влево и OK, на весь экран · на этом устройстве (на слабой приставке можно выключить)"
          onClick={() => set({ cardPoster: s.cardPoster === false })} />
        <Param name="Рейтинги" value={(s.ratingsHidden || []).length ? ratingSites.filter((x) => !(s.ratingsHidden || []).includes(x.id)).map((x) => x.short).join(', ') || 'никаких' : 'все'}
          descr="Какие рейтинги показывать в карточке фильма · на этом устройстве"
          onClick={() => setRatingsOpen(true)} />
        <div class="params__title">Трейлер на фоне карточки</div>
        <Param name="Когда запускать" value={label(trailerDelays, trailerDelay(s))}
          descr="Если карточку столько не трогать, за описанием идёт трейлер, затемнённый; любое нажатие его убирает · на этом устройстве (на слабой приставке можно выключить)"
          onClick={() => pick('Трейлер на фоне карточки', trailerDelays, trailerDelay(s), (v) => set({ cardTrailerDelay: v }))} />
        {trailerDelay(s) ? (
          <Param name="Звук" value={s.cardTrailerSound ? 'Со звуком' : 'Без звука'}
            descr="Со звуком — в приложении KinoGo сразу; браузер может не дать запустить видео со звуком само, тогда трейлер пойдёт без звука · на этом устройстве"
            onClick={() => set({ cardTrailerSound: !s.cardTrailerSound })} />
        ) : null}
        {trailerDelay(s) ? (
          <Param name="Озвучка" value={s.cardTrailerVoice === 'orig' ? 'Оригинал' : 'Русская, если есть'}
            descr="Русская — трейлер Кинопоиска (через сервер, один запрос ключа Кинопоиска на фильм), а если его нет — с YouTube (TMDB), русский там первым; оригинал — сразу с YouTube · на этом устройстве"
            onClick={() => set({ cardTrailerVoice: s.cardTrailerVoice === 'orig' ? 'ru' : 'orig' })} />
        ) : null}
        {trailerDelay(s) ? (
          <Param name="Скрывать постер" value={!!s.cardTrailerHidePoster}
            descr="Пока идёт трейлер, постер слева на карточке плавно исчезает; иначе остаётся на месте · на этом устройстве"
            onClick={() => set({ cardTrailerHidePoster: !s.cardTrailerHidePoster })} />
        ) : null}
      </div>

        </>
      ) : null}

      {section === 'player' ? (
        <>
      <div class="params">
        {!android ? (
          <Param name="Внешний плеер" value={(externals().find((o) => o.value === s.external) || externals()[0]).label}
            descr="Открывать фильмы в приложении телефона или планшета (Infuse, VLC…): оно само играет MKV, звук и субтитры · на этом устройстве"
            onClick={() => pick('Внешний плеер', externals(), s.external, (v) => set({ external: v }))} />
        ) : null}
        {tvShell.has() ? (
          <Param name="Плеер" value={label(tvPlayers, s.player)}
            descr="Плеер телевизора сам играет MKV, HEVC, HDR, Dolby Vision, DTS и TrueHD; встроенный — плеер KinoGo в странице, как в браузере · на этом устройстве"
            onClick={() => pick('Плеер', tvPlayers, s.player, (v) => set({ player: v }))} />
        ) : null}
        {android ? (
          <>
            <Param name="Плеер" value={label(players, s.player)} descr="Плеер приставки сам играет MKV, Dolby Vision и Atmos и переключает дорожки"
              onClick={() => pick('Плеер', players, s.player, (v) => set({ player: v }))} />
            <Param name="Сбросить плеер приставки" descr="Приставка снова спросит, каким плеером открывать видео"
              onClick={() => {
                if (android.clearDefaultPlayer) {
                  android.clearDefaultPlayer()
                  flash('Выбор плеера сброшен')
                } else flash('Эта версия приложения не умеет сбрасывать плеер')
              }} />
          </>
        ) : null}
        {/* the client waits for TorrServer's preload; how much it preloads is TorrServer's own setting (Settings → TorrServer) */}
        <Param name="Ждать буфер перед стартом" value={s.preload} descr="Перед стартом TorrServer набирает буфер, пока заливается логотип — потом без подтормаживаний"
          onClick={() => set({ preload: !s.preload })} />
        <Param name="Продолжать с места" value={s.resume} descr="Встроенный плеер помнит, где остановились" onClick={() => set({ resume: !s.resume })} />
        <Param name="После серии" value={label(afterEpisodes, s.afterEpisode || 'next')}
          descr="Когда серия досмотрена: следующая — через 10 секунд (можно отменить) или сразу, или плеер закрывается"
          onClick={() => pick('После серии', afterEpisodes, s.afterEpisode || 'next', (v) => set({ afterEpisode: v }))} />
        <Param name="Перемотка стрелками" value={label(rewinds, s.rewind)} onClick={() => pick('Перемотка стрелками', rewinds, s.rewind, (v) => set({ rewind: v }))} />
        <Param name="Звуковая дорожка" value={label(tracks, s.audio)} descr="С какой начинать; русская — сначала дубляж студии из названия раздачи"
          onClick={() => pick('Звуковая дорожка', tracks, s.audio, (v) => set({ audio: v }))} />
        <Param name="Субтитры" value={label(subs, s.subs)} descr="Включать сами при старте. Форсированные — только надписи и иностранная речь; в браузере — если они лежат в раздаче файлом" onClick={() => pick('Субтитры', subs, s.subs, (v) => set({ subs: v }))} />
        {/* the app's built-in player never remuxes (the WebView plays the file as is): nothing to choose there */}
        {!android ? (
          <Param name="Пересборка звука" value={label(audios, s.browserAudio)}
            descr="Встроенный плеер: браузер не играет AC3, DTS и TrueHD — сервер пересобирает видео со звуком AAC. Выключена — всегда напрямую"
            onClick={() => pick('Пересборка звука', audios, s.browserAudio, (v) => set({ browserAudio: v }))} />
        ) : null}
      </div>
      {android ? (
        <div class="uadmin__hint muted">Звуковые дорожки и встроенные субтитры переключает плеер приставки — его меню или кнопки пульта.
          Встроенный плеер KinoGo в приложении играет дорожку файла по умолчанию.</div>
      ) : null}

        </>
      ) : null}

      {section === 'releases' ? (
        <>
      <div class="params">
        <Param name="Где искать раздачи" value={s.watchFrom === 'live' ? 'На трекерах' : 'В индексе'}
          descr={s.watchFrom === 'live' ? 'Каждый раз на всех трекерах: сиды точные, но ответ ждёт самый медленный трекер (до 15 секунд)'
            : 'Сразу из индекса сервера, трекеры опрашиваются в фоне для следующего раза; сиды могут быть не самые свежие. Если в индексе ничего нет — ищет на трекерах'}
          onClick={() => set({ watchFrom: s.watchFrom === 'live' ? 'index' : 'live' })} />
        <Param name="Максимальное качество" value={label(resolutions, s.maxRes)} descr="Выше — не предлагать первыми"
          onClick={() => pick('Максимальное качество', resolutions, s.maxRes, (v) => set({ maxRes: v }))} />
        <Param name="Минимум сидов" value={String(s.minSeeders)} descr="Меньше — раздача может не пойти"
          onClick={() => pick('Минимум сидов', seeders, s.minSeeders, (v) => set({ minSeeders: v }))} />
        <Param name="Оригинальная озвучка подходит" value={s.original} descr="Иначе раздачи без русской дорожки ниже"
          onClick={() => set({ original: !s.original })} />
        <Param name="3D-проектор" value={s.threeD} descr="3D-раздачи первыми" onClick={() => set({ threeD: !s.threeD })} />
        <Param name="Названия раздач" value={label(titleLevels, s.titles || 2)}
          descr="Как на трекере, без озвучек (они плашками), без лишнего (ещё без режиссёров, стран, жанров и форматов: качество и звук видны отдельно) или только название"
          onClick={() => pick('Названия раздач', titleLevels, s.titles || 2, (v) => set({ titles: v }))} />
        <Param name="Сведения о раздаче" value={label(infoSides, s.releaseInfo || 'both')}
          descr="Размер, сиды, трекер и качество: по обе стороны от названия или обе колонки слева, перед ним · на этом устройстве"
          onClick={() => pick('Сведения о раздаче', infoSides, s.releaseInfo || 'both', (v) => set({ releaseInfo: v }))} />
      </div>

        </>
      ) : null}

      {section === 'torrserver' ? (!ts ? <Spinner /> : tsPage(ts)) : null}

      {section === 'trackers' ? (
        <>
      {/* the trackers, the user and the index all in first: the index's rows go above the list, and coming later they
          pushed it down under the viewer's eyes */}
      {!accounts || !authDone || (auth && auth.user && !indexDone) ? <Placeholder name="settings.trackers" kind="params" guess={600} /> : (
        <Measured name="settings.trackers" parts=".params > *"><div class="params">
          {index && auth && auth.user && !auth.user.guest ? (
            <Param name="Индекс в моём поиске" value={index.mine}
              descr={(index.mine ? 'Поиск — живой плюс раздачи мастер-базы; трекер лёг — отвечает индекс' : 'Только живой поиск по трекерам — для вас, на всех ваших устройствах')
                + ' · здесь ' + index.releases.toLocaleString('ru-RU') + ' раздач'}
              onClick={() => api.setMyTrackersIndex(!index.mine).then(setIndex, (e) => flash(String(e.message || e)))} />
          ) : null}
          {index && auth && auth.user && !auth.user.guest ? <div class="params__title">Трекеры</div> : null}
          {accounts.map((a) => (
            <div key={a.id} class="param-row">
              <Param name={a.name}
                warn={a.enabled && a.captcha_now}
                value={!a.enabled ? 'выключен' : a.captcha_now ? 'введите код' : noLogin(a) ? 'нужен вход' : a.login_lost ? 'войдите снова' : a.healthy ? 'работает' : 'сбоит'}
                descr={[a.adult ? '18+' : '', !a.private ? 'аккаунт не нужен' : a.lent ? 'аккаунт сервера' : a.username ? 'аккаунт ' + a.username : a.cookie_set ? 'вход по cookie из браузера' : a.user_agent ? 'вход через браузер сервера' : 'аккаунт не задан',
                  a.own ? 'свой: живой поиск, без общего кеша' : '',
                  a.enabled && a.captcha_now ? 'сайт просит код с картинки: нажмите, чтобы ввести' : a.enabled && !a.healthy && a.error ? a.error : ''].filter(Boolean).join(' · ')}
                onClick={() => setAsk({ kind: 'tracker', account: a })} />
              <Switch on={a.enabled} title={a.enabled ? 'Выключить' : 'Включить'} onClick={() => api.setEnabled(a.id, !a.enabled).then((r) => {
                setAccounts((list) => list && list.map((x) => (x.id === r.id ? r : x)))
                window.dispatchEvent(new Event('kg-health')) // the top bar's count
              }, (e) => flash(String(e.message || e)))} />
            </div>
          ))}
          {toAdmin('sites', 'С какого адреса (зеркала) сервер ходит на каждый трекер')}
          {accounts.some((a) => a.private && a.enabled) ? (
            <>
              <div class="params__title">Кнопка «Узнать озвучки»</div>
              {accounts.filter((a) => a.private && a.enabled).map((a) => (
                <div key={a.id} class="param-row">
                  <Param name={a.name} 
                    descr={'«Узнать озвучки» скачивает .torrent каждой раздачи' + (downloadLimit[a.id] ? ' — у ' + a.name + ' ' + downloadLimit[a.id] + ', поэтому по умолчанию выключено' : '') + '; раздачи, у которых есть только magnet-ссылка, читаются всё равно'}
                    onClick={() => set({ probe: { ...(s.probe || {}), [a.id]: !probeOn(a.id) } })} />
                  <Switch on={probeOn(a.id)} title={probeOn(a.id) ? 'Выключить' : 'Включить'}
                    onClick={() => set({ probe: { ...(s.probe || {}), [a.id]: !probeOn(a.id) } })} />
                </div>
              ))}
            </>
          ) : null}
        </div></Measured>
      )}

        </>
      ) : null}


      {section === 'sites' && admin ? (
        !accounts ? <div class="params"><Spinner /></div> : (
          <div class="params">
            <div class="uadmin__hint muted">Если сайт ляжет, KinoGo сам переключится на работающее зеркало; здесь адрес выбирается вручную.</div>
            {accounts.map((a) => (
              <Param key={a.id} name={a.name} value={host(a.site)} warn={a.enabled && !a.healthy}
                descr={a.enabled && !a.healthy ? 'Не отвечает — выберите другой адрес' : 'Нажмите, чтобы проверить адреса и выбрать другой'}
                onClick={async () => {
                  // every known address asked from the server first (where searches go from): which answer now
                  flash('Проверяю адреса ' + a.name + '…')
                  const states = await api.trackerSites(a.id).catch(() => [])
                  const mark = (m: string) => {
                    const st = states.find((x) => x.site === m)
                    return !st ? '' : st.state === 'ok' ? ' — ✓ ' + st.ms + ' мс' : st.state === 'cloudflare' ? ' — Cloudflare (проверка «я не робот»)' : ' — ✗ не отвечает'
                  }
                  const options: Option<string>[] = (a.mirrors || []).map((m) => ({ label: host(m) + mark(m), value: m }))
                  if (!options.some((o) => o.value === a.site)) options.unshift({ label: host(a.site) + mark(a.site), value: a.site })
                  options.push({ label: 'Свой адрес…', value: '?' }, { label: 'По умолчанию', value: '' })
                  pick(a.name + ': адрес сайта', options, a.site, (v) => {
                    const apply = (site: string) => api.setTrackerSite(a.id, site).then((r) => {
                      setAccounts((list) => list && list.map((x) => (x.id === r.id ? r : x)))
                      window.dispatchEvent(new Event('kg-health'))
                      flash(a.name + ': ' + host(r.site))
                    }, (e) => flash(String(e.message || e)))
                    if (v !== '?') return apply(v)
                    setAsk({ kind: 'input', title: a.name + ': свой адрес', value: a.site, hint: 'Например, https://kinozal.guru/',
                      onSave: async (x) => { await apply(x); return '' } })
                  })
                }} />
            ))}
          </div>
        )
      ) : null}
      {section === 'probewalk' && admin ? <div class="params"><ProbeWalkParams pick={pick} /></div> : null}

      {section === 'access' ? (
        <>
      {auth && auth.user ? (
        <div class="params">
          <button class="me-card" data-f tabIndex={-1} onClick={() => !auth.user!.guest && setPicking(true)}>
            <Avatar spec={auth.user.avatar} name={auth.user.name} size={4.5} />
            <span class="me-card__text">
              <span class="me-card__name">{auth.user.guest ? 'Гость' : auth.user.name}<span class="me-card__role">{roleName(auth.user)}</span></span>
              <span class="muted">{auth.user.guest ? 'Только публичные трекеры; настройки и история — на этом устройстве'
                : 'Настройки, закладки, история и трекеры — свои, на всех устройствах · нажмите, чтобы сменить картинку'}</span>
            </span>
          </button>
          <Param name="Сменить пользователя"
            descr={kidsLocked ? 'Нужен родительский PIN' : home ? 'Дома — без пароля' : 'Кто уже входил на этом устройстве — без пароля, другой — с паролем'}
            onClick={() => (auth.accounts.length > 1 || !home ? setWho(true) : setAsk({ kind: 'login' }))} />
          {!auth.user.guest && !kidsLocked ? <Param name={auth.user.no_pass ? 'Задать пароль' : 'Сменить пароль'}
            descr={auth.user.no_pass ? 'Вы входили через Telegram, своего пароля ещё нет. С ним можно войти на новом устройстве и без Telegram' : undefined}
            onClick={() => setAsk({ kind: 'password' })} /> : null}
          {!home && !kidsLocked ? (
            <Param name="Выйти на этом устройстве" descr={auth.accounts.length > 1 ? 'Останутся другие, кто входил здесь' : ''}
              onClick={() => settle().then(() => api.authLogout()).then(() => location.reload(), (e) => flash(String(e.message || e)))} />
          ) : null}
          {toAdmin('users', 'Все пользователи, их трекеры и устройства; заявки через Telegram')}
          {auth.user.kids_device ? (
            <Param name={'Детское устройство · до ' + (auth.user.age ?? 12) + '+'} descr="Выключить — нужен родительский PIN"
              onClick={() => setAsk({ kind: 'pin', hint: 'Выключить детский режим этого устройства',
                then: (pin) => api.thisDevice().then((d) => api.setDevice(d.id, { kids: false, pin })).then(() => { location.reload(); return '' },
                  (e) => String(e.message || e)) })} />
          ) : null}

        </div>
      ) : <Spinner />}
      {auth && auth.user && !auth.user.guest && !kidsLocked ? <Devices me={auth.user.name} flash={flash} /> : null}

        </>
      ) : null}

      {picking && auth && auth.user ? (
        <AvatarPicker title="Ваша картинка" current={auth.user.avatar} name={auth.user.name} onClose={() => setPicking(false)}
          onPick={(spec) => {
            setPicking(false)
            api.setAvatar(spec).then(() => {
              api.auth().then(setAuth, () => {})
              window.dispatchEvent(new Event('kg-auth')) // the top bar's picture too
            }, (e) => flash(String(e.message || e)))
          }} />
      ) : null}
      {who && auth && auth.user ? (
        <WhoWatches names={auth.accounts.includes(auth.user.name) ? auth.accounts : [auth.user.name, ...auth.accounts]}
          avatars={auth.avatars || {}} current={auth.user.name} other={!home}
          onPick={(n) => { setWho(false); if (n !== auth.user!.name) leave('Выйти из детского профиля: смотреть как ' + n, (pin) => switchTo(n, pin)) }} onOther={() => { setWho(false); setAsk({ kind: 'login' }) }} onClose={() => setWho(false)} />
      ) : null}
      {section === 'users' && auth && admin ? (
        <>
          <TelegramSettings flash={flash} ask={setAsk} admin part="requests" />
          <UsersAdmin auth={auth} onAuth={() => api.auth().then(setAuth, () => {})} flash={flash} />
        </>
      ) : null}

      {section === 'tv' ? (
        <>
          <TvSettings flash={flash} admin={admin} />
          {admin ? <div class="params">{toAdmin('tvshared', 'Какие из моих плейлистов общие для пользователей')}</div> : null}
        </>
      ) : null}
      {section === 'tvshared' && admin ? <TvShared flash={flash} ask={setAsk} /> : null}
      {section === 'radio' ? (
        <>
          <RadioSettings admin={admin} />
          {admin ? <div class="params">{toAdmin('stations', 'Загрузить список станций (файл JSON), очистить')}</div> : null}
        </>
      ) : null}
      {section === 'stations' && admin ? <RadioStations flash={flash} ask={setAsk} /> : null}
      {section === 'sync' && admin ? <MasterSettings flash={flash} ask={setAsk} /> : null}
      {section === 'telegram' && auth && auth.user && !auth.user.guest && !kidsLocked ? (
        <>
          <TelegramSettings flash={flash} ask={setAsk} admin={admin} part="me" />
          {admin ? <div class="params">{toAdmin('tgbot', 'Токен бота, кто привязан; заявки — в «Пользователи»')}</div> : null}
        </>
      ) : null}
      {section === 'rent' && admin ? <RentAdminPage ask={setAsk} flash={flash} /> : null}
      {section === 'tgbot' && admin ? <TelegramSettings flash={flash} ask={setAsk} admin part="bot" /> : null}
      {section === 'brand' && admin ? <BrandSettings flash={flash} ask={setAsk} /> : null}
      {section === 'analytics' && admin ? <AnalyticsSettings flash={flash} ask={setAsk} /> : null}

      {section === 'ratings' ? (
        <>
      <div class="params">
        <Param name="Качество картинок" value={label(imgQualities, s.imgQuality || 'high')}
          descr="Постеры и фоны: низкое — быстрее и меньше трафика, высокое — чётче на большом экране · на этом устройстве"
          onClick={() => pick('Качество картинок', imgQualities, s.imgQuality || 'high', (v) => set({ imgQuality: v as 'low' | 'mid' | 'high' }))} />
      </div>
        </>
      ) : null}

      {section === 'other' ? (
        <>
      <About />
      <div class="params">
        {/* a build that takes its updates elsewhere (a store) says so: updatesEnabled() false */}
        {typeof (window as any).AndroidJS?.checkUpdate === 'function'
          && !(typeof (window as any).AndroidJS.updatesEnabled === 'function' && !(window as any).AndroidJS.updatesEnabled()) ? (
          // the Android app: its version, and a look for a newer one in its GitHub releases (as the app's menu)
          <Param name="Проверить обновления" value={'Приложение ' + (/KinoGo\/(\S+)/.exec(navigator.userAgent)?.[1] || '')}
            descr="Новая версия приложения из релизов KinoGo — скачается и предложит установиться"
            onClick={() => (window as any).AndroidJS.checkUpdate()} />
        ) : null}
        {inBrowser ? (
          <Param name="Приложения для телевизора" descr="Как поставить на Android TV, Samsung и Apple TV и подключить" onClick={() => go({ name: 'guide' })} />
        ) : null}
        {/* settings.reset: the user's half (synced: every device of theirs) and this device's look and player */}
        <Param name="Сбросить настройки" descr="Ваши настройки — на всех ваших устройствах, и вид этого устройства — по умолчанию. Закладки и история остаются"
          onClick={() => setAsk({
            kind: 'pick', title: 'Сбросить настройки?', current: false, confirm: true,
            note: 'По умолчанию станут ваши настройки на всех ваших устройствах (тема, плеер: дорожки, субтитры, перемотка; раздачи: качество, сиды, 3D) '
              + 'и настройки этого устройства: размер интерфейса, анимация, фоновые картинки, откуда брать картинки, плеер. '
              + 'Закладки, история, места остановки, TorrServer, трекеры и плейлисты ТВ останутся.',
            options: [{ label: 'Сбросить', value: true }, { label: 'Отмена', value: false }],
            onPick: (yes) => {
              if (!yes) return
              settings.reset()
              setS({ ...defaults })
              applyLook()
              flash('Настройки сброшены')
            },
          })} />
      </div>
        </>
      ) : null}

      {menuOpen ? <MenuEditor kids={kidsLocked} onClose={() => setMenuOpen(false)} onChange={(p) => set(p)} /> : null}
      {/* the server's timeouts and limits, and its restart (admins) */}
      {section === 'tuning' && admin ? <Tuning flash={flash} ask={setAsk} /> : null}
      {ratingsOpen ? (
        <Modal settings title="Показывать рейтинги" onClose={() => setRatingsOpen(false)}>
          {ratingSites.map((x, i) => {
            const off = (s.ratingsHidden || []).includes(x.id)
            return (
              <Toggle key={x.id} name={x.label} on={!off} autofocus={i === 0}
                onClick={() => set({ ratingsHidden: off ? (s.ratingsHidden || []).filter((k) => k !== x.id) : [...(s.ratingsHidden || []), x.id] })} />
            )
          })}
          <div class="muted">В карточке фильма · на этом устройстве</div>
          <div class="settings__buttons"><Button onClick={() => setRatingsOpen(false)}>Готово</Button></div>
        </Modal>
      ) : null}
      {homeOpen ? <HomeEditor onClose={() => setHomeOpen(false)} onChange={(p) => set(p)} /> : null}
      {ask && ask.kind === 'pick' ? (
        <Modal settings title={ask.title} onClose={() => setAsk(null)}>
          {ask.note ? <div class="muted">{ask.note}</div> : null}
          {/* by index: object values (a found TorrServer) all stringify alike */}
          {ask.confirm ? (
            <div class="settings__buttons">
              {ask.options.map((o, i) => (
                <Button key={i} primary={o.label !== 'Отмена'} autofocus={o.value === ask.current} onClick={() => { setAsk(null); ask.onPick(o.value) }}>{o.label}</Button>
              ))}
            </div>
          ) : (
            <div class="choices">
              {ask.options.map((o, i) => <Choice key={i} on={o.value === ask.current} onClick={() => { setAsk(null); ask.onPick(o.value) }}>{o.label}</Choice>)}
            </div>
          )}
        </Modal>
      ) : null}
      {ask && ask.kind === 'input' ? <InputAsk ask={ask} onClose={() => setAsk(null)} /> : null}
      {ask && ask.kind === 'master' ? <MasterAsk ask={ask} onClose={() => setAsk(null)} /> : null}
      {ask && ask.kind === 'code' ? <CodeAsk ask={ask} onClose={() => setAsk(null)} /> : null}
      {ask && ask.kind === 'pin' ? <PinAsk hint={ask.hint} onPin={(pin) => ask.then(pin)} onClose={() => setAsk(null)} /> : null}
      {ask && ask.kind === 'tracker' ? (
        <TrackerAsk account={ask.account} onClose={(changed) => {
          setAsk(null)
          if (changed) {
            setAccounts((list) => list && list.map((x) => (x.id === changed.id ? changed : x)))
            window.dispatchEvent(new Event('kg-health'))
            flash(changed.error ? changed.name + ': ' + changed.error : changed.name + ': сохранено')
          }
        }} />
      ) : null}
      {ask && (ask.kind === 'password' || ask.kind === 'login') ? (
        <PasswordAsk mode={ask.kind} first={ask.kind === 'password' && !!auth?.user?.no_pass} name={auth?.user?.name} onClose={(ok) => {
          setAsk(null)
          if (ok && ask.kind === 'login') location.reload() // another user: their own state comes in
          else if (ok) { flash('Пароль сохранён'); api.auth().then(setAuth, () => {}) }
        }} />
      ) : null}
    </div>
  )
}

function InputAsk({ ask, onClose }: { ask: Extract<Ask, { kind: 'input' }>; onClose: () => void }) {
  const [value, setValue] = useState(ask.value)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const save = async (v: string) => {
    setBusy(true)
    const err = await ask.onSave(v)
    setBusy(false)
    if (err) setError(err)
    else onClose()
  }
  return (
    <Modal settings title={ask.title} onClose={onClose}>
      <Field hint={ask.hint}>
        {ask.secret
        ? <SecretInput class="search__input settings__input" data-f data-autofocus value={value}
            onInput={(e) => setValue((e.target as HTMLInputElement).value)} onKeyDown={(e) => { if (e.key === 'Enter') save(value) }} />
        : <input class="search__input settings__input" data-f data-autofocus value={value} spellcheck={false}
            onInput={(e) => setValue((e.target as HTMLInputElement).value)}
            onKeyDown={(e) => { if (e.key === 'Enter') save(value) }} />}
      </Field>
      {ask.link && isTV ? <div class="settings__link">{ask.link.label}: {ask.link.href.replace(/^https?:[/][/]/, '')}</div> : null}
      {error ? <div class="error">{error}</div> : null}
      <div class="settings__buttons">
        <Button primary onClick={() => save(value)}>{busy ? 'Проверяю…' : 'Сохранить'}</Button>
        {ask.link && (!isTV || (window as any).AndroidJS) && canOpenLinks() ? <Button onClick={() => openLink(ask.link!.href)}>Получить ключ ↗</Button> : null}
        {ask.value || ask.secret ? <Button onClick={() => save('')}>{ask.clear || 'По умолчанию'}</Button> : null}
      </div>
    </Modal>
  )
}

// MasterAsk: the master's connection in one form — kinoapi's address and this server's API key there — checked and
// saved together; an empty key keeps the one set (a new address needs its key)
function MasterAsk({ ask, onClose }: { ask: Extract<Ask, { kind: 'master' }>; onClose: () => void }) {
  const m = ask.m
  const [url, setUrl] = useState(m.url)
  const [key, setKey] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const send = async (body: Parameters<typeof api.setMaster>[0]) => {
    setBusy(true)
    try {
      ask.onSaved(await api.setMaster(body))
      onClose()
    } catch (e) {
      setError(String((e as Error).message || e))
    }
    setBusy(false)
  }
  const sameURL = url.trim().replace(/[/]+$/, '') === m.url
  const save = () => {
    if (!/^https?:[/][/]/.test(url.trim())) return setError('Адрес — https://…')
    const k = key.trim()
    if ((!m.key || !sameURL) && !k) return setError('Нужен ключ API')
    if (k && !k.startsWith('kino_live_')) return setError('Ключ API начинается с kino_live_')
    const body: Parameters<typeof api.setMaster>[0] = { url: url.trim() }
    if (k) body.key = k
    send(body)
  }
  const enter = (e: KeyboardEvent) => { if (e.key === 'Enter') save() }
  return (
    <Modal settings title="Мастер-база" onClose={onClose}>
      <div class="muted">Адрес мастер-базы и ключ API. Ключ создаётся на её сайте в личном кабинете, для api.kinom.net нужна подписка.</div>
      <Field label="Адрес мастер-базы">
      <input class="search__input settings__input" type="text" data-f data-autofocus spellcheck={false} autocomplete="off"
        placeholder="https://api.kinom.net" value={url} onInput={(e) => { setUrl((e.target as HTMLInputElement).value); setError('') }} onKeyDown={enter} />
      </Field>
      <Field label="Ключ API">
      <SecretInput class="search__input settings__input" data-f value={key}
        placeholder={m.key && sameURL ? 'задан — пусто, чтобы оставить' : 'kino_live_…'}
        onInput={(e) => { setKey((e.target as HTMLInputElement).value); setError('') }} onKeyDown={enter} />
      </Field>
      {error ? <div class="error">{error}</div> : null}
      <div class="settings__buttons">
        <Button primary onClick={() => !busy && save()}>{busy ? 'Проверяю…' : 'Сохранить'}</Button>
        {m.url ? <Button onClick={() => !busy && send({ url: '', key: '' })}>Отключить</Button> : null}
        <Button onClick={onClose}>Отмена</Button>
      </div>
    </Modal>
  )
}

// PasswordAsk: change one's own password, or log in as another user on this device
// first: they have no password yet (came by Telegram) — the new one is typed twice, no old one asked for
function PasswordAsk({ mode, first, name, onClose }: { mode: 'password' | 'login'; first?: boolean; name?: string; onClose: (ok: boolean) => void }) {
  const [a, setA] = useState('')
  const [b, setB] = useState('')
  const [error, setError] = useState('')
  const change = mode === 'password'
  const save = async () => {
    if (first && a !== b) return setError('Пароли не совпадают')
    try {
      if (change) await api.authPassword(first ? '' : a, b)
      else {
        await settle()
        await api.authLogin(a.trim(), b)
      }
      // a new password brings a new key for download links: the app takes the state again
      if (change) window.dispatchEvent(new Event('kg-auth'))
      onClose(true)
    } catch (e) {
      setError(String((e as Error).message || e))
    }
  }
  const enter = (e: KeyboardEvent) => { if (e.key === 'Enter') save() }
  return (
    <Modal settings title={first ? 'Задать пароль' : change ? 'Сменить пароль' : 'Войти другим пользователем'} onClose={() => onClose(false)}>
      {first ? <div class="muted">Имя для входа: <b>{name}</b>. Запомните его вместе с паролем.</div> : null}
      <Field label={first ? 'Новый пароль' : change ? 'Текущий пароль' : 'Имя'} hint={first ? 'От 6 символов' : undefined}>
        {change
        ? <SecretInput class="search__input settings__input" data-f data-autofocus value={a}
            onInput={(e) => setA((e.target as HTMLInputElement).value)} onKeyDown={enter} />
        : <input class="search__input settings__input" type="text" data-f data-autofocus spellcheck={false}
            value={a} onInput={(e) => setA((e.target as HTMLInputElement).value)} onKeyDown={enter} />}
      </Field>
      <Field label={first ? 'Ещё раз' : change ? 'Новый пароль' : 'Пароль'} hint={change && !first ? 'От 6 символов' : undefined}>
        <SecretInput class="search__input settings__input" data-f value={b} onInput={(e) => setB((e.target as HTMLInputElement).value)} onKeyDown={enter} />
      </Field>
      {error ? <div class="error">{error}</div> : null}
      <div class="settings__buttons">
        <Button primary onClick={save}>{first ? 'Сохранить' : change ? 'Сменить' : 'Войти'}</Button>
        <Button onClick={() => onClose(false)}>Отмена</Button>
      </div>
    </Modal>
  )
}

// TrackerAsk: a tracker's login, password and (for sites with a captcha or cookie-only ones) a browser's cookie
// cookieExample: what a tracker's cookie line holds (the names its session needs)
const cookieExample: Record<string, string> = {
  teamhd: 'uid=12345; pass=…; PHPSESSID=…; token=…',
  kinozal: 'uid=12345; pass=…',
  rutracker: 'bb_session=0-12345-…',
  pornolab: 'bb_session=0-12345-…',
}

function TrackerAsk({ account, onClose }: { account: TrackerAccount; onClose: (changed: TrackerAccount | null) => void }) {
  const [username, setUsername] = useState(account.username || '')
  const [password, setPassword] = useState('')
  const [cookie, setCookie] = useState('')
  const [ua, setUa] = useState(account.user_agent || '')
  const [flOnly, setFLOnly] = useState(!!account.fl_only)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [on, setOn] = useState(account.enabled)
  const [changed, setChanged] = useState<TrackerAccount | null>(null)
  const [browsing, setBrowsing] = useState(false)
  // the cookie and its browser: open at once where nothing else logs in
  const [byCookie, setByCookie] = useState(account.private && !account.login && !account.browser)
  const save = async () => {
    if (!account.private) return onClose(changed)
    setBusy(true)
    setError('')
    try {
      const r = await api.setAccount({ id: account.id, username, password, ...(cookie ? { cookie } : {}), user_agent: ua.trim() })
      if (r.error) setError(r.error)
      else onClose(r)
    } catch (e) {
      setError(String((e as Error).message || e))
    } finally {
      setBusy(false)
    }
  }
  // the login by hand in the server's browser: done — the account as it is now, with its session
  if (browsing) return <BrowserLogin account={account} captcha={account.captcha} onClose={(r) => (r ? onClose(r) : setBrowsing(false))} />
  return (
    <Modal settings title={account.name} onClose={() => onClose(changed)}>
      <Toggle name={'Трекер включён' + (account.adult ? ' (18+)' : '')} on={on} autofocus onClick={async () => {
        try {
          const r = await api.setEnabled(account.id, !on)
          setOn(r.enabled)
          setChanged(r)
        } catch (e) {
          setError(String((e as Error).message || e))
        }
      }} />
      {account.freeleech ? (
        <Toggle name="Только фрилич" on={flOnly}
          descr="Брать с этого трекера только раздачи, скачивание которых не идёт в рейтинг (золото, серебро — наполовину). Они и так помечены в списке уголком FL."
          onClick={async () => {
            try {
              const r = await api.setFLOnly(account.id, !flOnly)
              setFLOnly(!!r.fl_only)
              setChanged(r)
            } catch (e) {
              setError(String((e as Error).message || e))
            }
          }} />
      ) : null}
      {!account.private ? <div class="muted">Открытый трекер — аккаунт не нужен.</div> : null}
      {account.lent ? <div class="muted">Работает через аккаунт сервера, его дал администратор. Впишите свой — дальше будет через ваш.</div> : null}
      {account.private && account.login ? (
        <>
          <Field label="Логин">
            <input class="search__input settings__input" data-f value={username} spellcheck={false} autocomplete="off"
              onInput={(e) => setUsername((e.target as HTMLInputElement).value)} />
          </Field>
          <Field label="Пароль" hint="KinoGo войдёт на сайт сам">
            <SecretInput class="search__input settings__input" data-f
              placeholder={account.password_set ? 'Задан; пусто — оставить' : ''} value={password}
              onInput={(e) => setPassword((e.target as HTMLInputElement).value)} />
          </Field>
        </>
      ) : null}
      {account.private && account.browser ? (
        <ActionRow icon="🌐" name="Войти в браузере" onClick={() => setBrowsing(true)}
          descr={(account.login ? '' : 'Логин и пароль здесь не помогут: сайт просит «Я не робот». ') + 'Откроется браузер сервера: войдите на сайте сами, KinoGo сохранит вход'} />
      ) : null}
      {account.captcha ? (
        <ActionRow icon="🔢" name="Ввести код с картинки" onClick={() => setBrowsing(true)}
          descr={account.captcha_now
            ? 'Сайт просит код и пока не пускает KinoGo, раздачи берутся из базы. Введите код в браузере сервера, и сайт снова пустит'
            : 'Сейчас сайт KinoGo пускает. Понадобится, если он попросит код'} />
      ) : null}
      {account.private && (account.login || account.browser) ? (
        <ActionRow icon="🍪" name="Войти по cookie" open={byCookie} onClick={() => setByCookie(!byCookie)}
          descr={account.cookie_set ? 'Cookie задан' : 'Если сайт просит капчу, а вы уже вошли в него в своём браузере'} />
      ) : null}
      {byCookie ? (
        <>
          <Field label="Cookie из браузера" hint={<>{account.login || account.browser ? '' : 'Этот сайт пускает только так. '}
            В браузере, где вы вошли на сайт: DevTools (F12) → Application → Cookies, или расширение вроде «Get cookies.txt».</>}>
            <input class="search__input settings__input" data-f spellcheck={false}
              placeholder={account.cookie_set ? 'Задан; пусто — оставить' : cookieExample[account.id] || 'name=value; name2=value2'}
              value={cookie} onInput={(e) => setCookie((e.target as HTMLInputElement).value)} />
          </Field>
          <Field label="User-Agent того браузера" hint={<>Некоторые сайты (TeamHD) пускают по cookie только с ним.
            {!isTV ? <> Если cookie из этого же браузера — <button class="linkish" data-f tabIndex={-1} onClick={() => setUa(navigator.userAgent)}>подставить его User-Agent</button>.</> : null}</>}>
            <input class="search__input settings__input" data-f spellcheck={false}
              placeholder="Пусто — свой у сервера" value={ua} onInput={(e) => setUa((e.target as HTMLInputElement).value)} />
          </Field>
        </>
      ) : null}
      {error ? <div class="error">{error}</div> : null}
      <div class="settings__buttons">
        {account.private ? <Button primary onClick={save}>{busy ? 'Вхожу…' : 'Сохранить'}</Button> : null}
        <Button onClick={() => onClose(changed)}>{account.private ? 'Отмена' : 'Готово'}</Button>
      </div>
    </Modal>
  )
}

// radioCompact: a stations file with only what the server reads (Radio Record's list is a megabyte of drawings —
// over a reverse proxy's default body limit); not JSON or no list: as it is, the server says what is wrong
const radioKeys = ['id', 'prefix', 'stationuuid', 'title', 'name', 'short_title', 'tooltip', 'description', 'icon_fill_colored', 'icon_fill_white',
  'logo', 'icon', 'image', 'favicon', 'icon_gray', 'stream_320', 'stream_128', 'stream_64', 'stream', 'url', 'url_resolved', 'stream_hls', 'genre', 'genres']
function radioCompact(text: string): string {
  try {
    const raw = JSON.parse(text)
    const list: unknown = Array.isArray(raw) ? raw : raw && (raw.stations || (raw.result && raw.result.stations))
    if (!Array.isArray(list)) return text
    return JSON.stringify(list.map((o: any) => {
      const out: Record<string, unknown> = {}
      for (const k of radioKeys) {
        if (o && o[k] !== undefined && o[k] !== null && o[k] !== '') {
          out[k] = Array.isArray(o[k]) ? o[k].map((g: any) => (g && typeof g === 'object' ? { name: g.name } : g)) : o[k]
        }
      }
      return out
    }))
  } catch {
    return text
  }
}

// RadioSettings: the server's stations as a viewer sees them — how many, and the way to Радио
function RadioSettings({ admin }: { admin: boolean }) {
  const [count, setCount] = useState<number | null>(null)
  useEffect(() => { api.radioStations().then((r) => setCount(r.stations.length), () => setCount(0)) }, [])
  return (
    <div class="params">
      <Param name="Станции" value={count === null ? '…' : String(count)} descr="Список станций сервера, один на всех пользователей · открыть Радио"
        onClick={() => go({ name: 'radio' })} />
      {!admin ? <div class="muted">Список станций загружает администратор.</div> : null}
    </div>
  )
}

// RadioStations: the server's stations (Администрирование → Радио сервера): the file that brings them, clearing them
function RadioStations({ flash, ask }: { flash: (t: string) => void; ask: (a: Ask) => void }) {
  const [count, setCount] = useState<number | null>(null)
  const [busy, setBusy] = useState(false)
  const input = useRef<HTMLInputElement>(null)
  useEffect(() => { api.radioStations().then((r) => setCount(r.stations.length), () => setCount(0)) }, [])
  const load = async (f: File) => {
    setBusy(true)
    try {
      const r = await api.radioLoad(radioCompact(await new Response(f).text()))
      setCount(r.count)
      flash('Загружено станций: ' + r.count)
    } catch (e) {
      flash('Не загрузилось: ' + String((e as Error).message || e))
    } finally {
      setBusy(false)
    }
  }
  return (
    <div class="params">
      <Param name="Станции" value={count === null ? '…' : String(count)} descr="Список станций сервера, один на всех пользователей · открыть Радио"
        onClick={() => go({ name: 'radio' })} />
      <Param name="Загрузить список" value={busy ? 'загружаю…' : undefined}
        descr="Файл JSON: список Radio Record (stations.json) или свой — [{title, stream, logo, genre}]. Заменяет прежний. Логотипы кешируются на сервере, http-потоки идут через него по https"
        onClick={() => input.current?.click()} />
      {count ? <Param name="Очистить" descr="Убрать все станции" onClick={() => ask({
        kind: 'pick', title: 'Убрать все станции?', note: 'Список пропадёт у всех пользователей; вернуть — загрузить файл заново',
        options: [{ label: 'Убрать', value: true }, { label: 'Отмена', value: false }], current: false, confirm: true,
        onPick: (yes: boolean) => { if (yes) api.radioClear().then(() => { setCount(0); flash('Станции убраны') }, () => {}) },
      })} /> : null}
      <input type="file" accept=".json,application/json" ref={input} hidden
        onChange={(e) => { const t = e.target as HTMLInputElement; const f = t.files && t.files[0]; if (f) load(f); t.value = '' }} />
    </div>
  )
}

// TvSettings: the IPTV playlists — the account's, on all the user's devices, and this device's own — and the frames
// option; or another device's own ones (list)
export function TvSettings({ flash, list: given, onList, admin }: {
  flash: (t: string) => void
  admin?: boolean // this device's user is an admin: which of their playlists are shared is in Администрирование → Общие плейлисты ТВ
  list?: TvPlaylist[] // another device's (Settings → Пользователи → its card): changed through onList
  onList?: (list: TvPlaylist[]) => void
}) {
  const [list, setListState] = useState<TvPlaylist[]>(given || tvPlaylists.list())
  const [sources, setSources] = useState<Record<string, TvSource>>({})
  const [edit, setEdit] = useState<TvPlaylist | 'new' | null>(null)
  const [previews, setPreviews] = useState(settings.get().tvPreviews)
  const remote = !!onList
  // the shared playlists (an admin's, marked «общий»): a user sees which they have (an admin shares them in
  // Администрирование → Общие плейлисты ТВ)
  const [shared, setShared] = useState<{ key: string; name: string; url?: string; epg?: string }[]>([])
  useEffect(() => { if (!remote && !admin) api.tvShared().then(setShared, () => {}) }, [])
  const setList = (next: TvPlaylist[]) => {
    setListState(next)
    if (onList) onList(next)
    else {
      tvPlaylists.set(next)
      setListState(tvPlaylists.list())
    }
  }
  // the account's changed on another device
  useEffect(() => {
    if (remote) return
    const again = () => setListState(tvPlaylists.list())
    window.addEventListener('kg-tv', again)
    return () => window.removeEventListener('kg-tv', again)
  }, [])
  // the server's state of each, the switched-off ones too (loads the ones it has not yet). Nothing is saved from
  // here but a playlist's new key, into this list (this device's, or the device the window is about)
  const look = (l = list) => openAll(l.map((p) => ({ ...p, on: true })), false).then((r) => {
    setSources(r.sources)
    if (!l.some((p) => r.renames[p.id])) return
    setList(l.map((p) => (r.renames[p.id] ? { ...p, id: r.renames[p.id] } : p)))
    if (!remote) renameChannels(r.renames) // this device's: the favourites and the last channel keep up
  }, () => {})
  useEffect(() => { look() }, [])
  useEffect(() => {
    if (!Object.values(sources).some((s) => s.loading)) return
    const t = setTimeout(() => look(), 3000)
    return () => clearTimeout(t)
  }, [sources])
  const when = (t?: number) => (t ? new Date(t * 1000).toLocaleString('ru-RU', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' }) : '')
  return (
    <>
      <div class="params">
        {list.map((p) => {
          const s = sources[p.id]
          return (
            <Param key={p.id} name={p.name} value={!p.on ? 'выключен' : !s ? '…' : s.error && !s.channels ? 'ошибка' : s.channels ? s.channels + ' каналов' : 'загружается…'}
              descr={[remote ? '' : p.all ? 'На всех ваших устройствах' : 'Только на этом устройстве', s && s.error ? s.error : s && s.loaded ? 'обновлён ' + when(s.loaded) : ''].filter(Boolean).join(' · ')}
              onClick={() => setEdit(p)} />
          )
        })}
        <Param name="Добавить плейлист" descr={'Ссылка M3U от IPTV-провайдера. ' + (remote ? 'Только для этого устройства; общий для всех добавляют в «Настройки → ТВ»' : 'Можно сразу на все ваши устройства или только на это')}
          onClick={() => setEdit('new')} />
      </div>
      {!remote && !admin && shared.length ? (
        <div class="params">
          <div class="params__title">От администратора</div>
          {shared.map((p) => <Param key={p.key} name={p.name} value="общий" descr="Плейлист администратора: его каналы есть в разделе ТВ на всех ваших устройствах" onClick={() => {}} />)}
        </div>
      ) : null}
      {!remote ? (
        <div class="params">
          <Param name="Кадры из эфира" value={previews}
            descr="Плитки каналов показывают кадр того, что идёт сейчас (обновляется раз в 10 минут)"
            onClick={() => { settings.set({ tvPreviews: !previews }); setPreviews(!previews) }} />
        </div>
      ) : null}
      {edit ? (
        <PlaylistAsk playlist={edit === 'new' ? null : edit} everywhere={!remote}
          taken={(url) => list.find((p) => p.url === url && !(edit !== 'new' && samePlaylist(p, edit)))}
          onClose={(next) => {
          setEdit(null)
          if (next === undefined) return
          const cur = edit === 'new' ? null : edit
          let l = list
          if (next === null) l = list.filter((p) => !samePlaylist(p, cur!))
          else if (cur) l = list.map((p) => (samePlaylist(p, cur) ? next : p))
          else l = [...list, next]
          setList(l)
          look(l)
          // no longer the account's under this address: its copies on the other devices go too
          if (cur && cur.all && !(next && next.all && next.url === cur.url)) {
            dropCopies(cur.url).catch((e) => flash('На других устройствах плейлист мог остаться: ' + String(e.message || e)))
          }
          flash(next === null ? 'Плейлист удалён' : 'Сохранено')
        }} />
      ) : null}
    </>
  )
}

// TvShared: which of this admin's playlists are shared with the users they share TV with
// (Администрирование → Общие плейлисты ТВ): the users get their channels through the server, never the link
function TvShared({ flash, ask }: { flash: (t: string) => void; ask: (a: Ask) => void }) {
  const [shared, setShared] = useState<{ key: string; name: string; url?: string; epg?: string }[] | null>(null)
  const load = () => api.tvShared().then(setShared, (e) => { setShared([]); flash(String(e.message || e)) })
  useEffect(() => { load() }, [])
  const mine = tvPlaylists.list()
  const setShare = (p: { url: string; epg?: string; name: string }, on: boolean) =>
    api.setTvShared(p.url, p.epg || '', p.name, on).then(() => {
      load()
      flash(on ? 'Плейлист общий: его увидят пользователи, с которыми вы делитесь ТВ' : 'Плейлист больше не общий')
    }, (e) => flash(String((e as Error).message || e)))
  // making it shared is at once; stopping asks first — the users lose its channels
  const toggle = (p: { url: string; epg?: string; name: string }, on: boolean) => on ? setShare(p, true) : ask({
    kind: 'pick', title: 'Перестать делиться «' + p.name + '»?', note: 'Пользователи, с которыми вы делитесь ТВ, потеряют его каналы',
    options: [{ label: 'Перестать делиться', value: true }, { label: 'Отмена', value: false }], current: false, confirm: true,
    onPick: (yes: boolean) => { if (yes) setShare(p, false) },
  })
  if (!shared) return <div class="params"><Spinner /></div>
  const others = shared.filter((x) => !mine.some((p) => p.id === x.key))
  return (
    <div class="params">
      <div class="uadmin__hint muted">Общий плейлист — у пользователей, с которыми вы делитесь ТВ (Администрирование → Пользователи →
        «Делиться плейлистами ТВ»); ссылка на подписку им не видна, каналы идут через сервер.</div>
      {mine.length ? <div class="params__title">Ваши плейлисты</div> : null}
      {mine.map((p) => {
        const on = shared.some((x) => x.key === p.id)
        return (
          <div key={p.id} class="param-row">
            <Param name={p.name} value={on ? 'общий' : 'только мой'} descr={on ? 'Нажмите, чтобы перестать делиться' : 'Нажмите, чтобы сделать общим'}
              onClick={() => toggle(p, !on)} />
            <Switch on={on} title={on ? 'Перестать делиться' : 'Сделать общим'} onClick={() => toggle(p, !on)} />
          </div>
        )
      })}
      {!mine.length ? <div class="uadmin__hint muted">Плейлистов нет: добавьте свой в «Настройки → ТВ».</div> : null}
      {others.length ? <div class="params__title">Общие с других ваших устройств</div> : null}
      {others.map((p) => (
        <Param key={p.key} name={p.name} value="общий" descr="Нажмите, чтобы перестать делиться"
          onClick={() => p.url && toggle({ url: p.url, epg: p.epg, name: p.name }, false)} />
      ))}
    </div>
  )
}

// PlaylistAsk: add a playlist, or change, refresh, switch off, delete one; closes with the playlist as it is now
// (null: deleted, undefined: nothing changed)
function PlaylistAsk({ playlist, onClose, everywhere, taken, shared, onShare }: {
  playlist: TvPlaylist | null; onClose: (next?: TvPlaylist | null) => void
  everywhere?: boolean // may be the account's (all the user's devices), not this device's alone
  taken: (url: string) => TvPlaylist | undefined // another one with this address
  shared?: boolean // an admin's own playlist: whether it is shared with the users (undefined: not theirs to share)
  onShare?: (p: TvPlaylist, on: boolean) => void
}) {
  const [name, setName] = useState(playlist ? playlist.name : '')
  const [url, setUrl] = useState(playlist ? playlist.url : '')
  const [epg, setEpg] = useState(playlist ? playlist.epg || '' : '')
  const [all, setAll] = useState(playlist ? !!playlist.all : !!everywhere)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState('')
  const [sure, setSure] = useState(false)
  // the question takes the window over: the focus goes to its «Отмена»
  useEffect(() => {
    if (!sure) return
    const modals = document.querySelectorAll('.modal')
    if (modals.length) enterModal(modals[modals.length - 1])
  }, [sure])
  // save: the server loads it first — a wrong address says so now
  const save = async (on = playlist ? playlist.on : true) => {
    setBusy('save')
    setError('')
    try {
      const twin = taken(url.trim())
      if (twin) throw new Error('Этот плейлист уже есть: «' + twin.name + '»')
      const s = await api.tvOpen(url.trim(), epg.trim())
      if (s.error && !s.channels) throw new Error(s.error)
      onClose({ id: s.key, name: name.trim() || 'IPTV', url: url.trim(), epg: epg.trim(), on, ...(all ? { all } : {}) })
    } catch (e) {
      setError(String((e as Error).message || e))
    } finally {
      setBusy('')
    }
  }
  const refresh = async () => {
    if (!playlist) return
    setBusy('refresh')
    try {
      const s = await api.tvRefresh(playlist.id)
      setError(s.error || '')
      if (!s.error) onClose(playlist)
    } catch (e) {
      setError(String((e as Error).message || e))
    } finally {
      setBusy('')
    }
  }
  const field = (label: string, placeholder: string, value: string, set: (v: string) => void, autofocus = false) => (
    <Field label={label}><input class="search__input settings__input" data-f data-autofocus={autofocus ? '' : undefined} spellcheck={false} autocomplete="off"
      placeholder={placeholder} value={value} onInput={(e) => set((e.target as HTMLInputElement).value)} /></Field>
  )
  if (playlist && sure) {
    return (
      <Modal settings title={'Удалить «' + playlist.name + '»?'} onClose={() => setSure(false)}>
        <div class="muted">Его каналы пропадут из раздела ТВ {playlist.all ? 'на всех ваших устройствах' : 'на этом устройстве'}.</div>
        <div class="settings__buttons">
          <Button primary onClick={() => onClose(null)}>Удалить</Button>
          <Button autofocus onClick={() => setSure(false)}>Отмена</Button>
        </div>
      </Modal>
    )
  }
  return (
    <Modal settings title={playlist ? playlist.name : 'Новый плейлист'} onClose={() => onClose()}>
      {field('Название', 'Например, имя провайдера', name, setName, !playlist)}
      {field('Ссылка на плейлист', 'https://….m3u', url, setUrl)}
      {field('Программа передач (XMLTV)', 'Пусто — из плейлиста', epg, setEpg)}
      {everywhere ? (
        <Field label="Где показывать" hint={all ? 'Появится в разделе ТВ везде, где вы вошли под своим именем' : 'Например, подписка только для этого дома или приставки'}>
          <div class="ucard__chips">
            <button class={'chip' + (all ? ' chip--on' : '')} data-f tabIndex={-1} aria-pressed={all} onClick={() => setAll(true)}>На всех моих устройствах</button>
            <button class={'chip' + (!all ? ' chip--on' : '')} data-f tabIndex={-1} aria-pressed={!all} onClick={() => setAll(false)}>Только на этом</button>
          </div>
        </Field>
      ) : null}
      {!playlist ? <div class="muted">Каналы по запросу (фильмы, сериалы) из плейлиста пока не показываются — только эфир.</div> : null}
      {error ? <div class="error">{error}</div> : null}
      <div class="settings__buttons">
        <Button primary onClick={() => save()}>{busy === 'save' ? 'Загружаю…' : playlist ? 'Сохранить' : 'Добавить'}</Button>
        {playlist ? (
          <>
            <Button onClick={() => onClose({ ...playlist, on: !playlist.on })}>{playlist.on ? 'Выключить' : 'Включить'}</Button>
            {shared !== undefined && onShare ? (
              <Button onClick={() => { onShare(playlist, !shared); onClose() }}>Общий для пользователей: {shared ? 'да' : 'нет'}</Button>
            ) : null}
            <Button onClick={refresh}>{busy === 'refresh' ? 'Обновляю…' : 'Обновить'}</Button>
            <Button onClick={() => setSure(true)}>Удалить</Button>
          </>
        ) : null}
        <Button onClick={() => onClose()}>Отмена</Button>
      </div>
    </Modal>
  )
}

// About: the version and the data source. TMDB's terms ask apps that use its API to say so in the app itself.
function About() {
  const [version, setVersion] = useState('')
  useEffect(() => {
    api.health().then((h) => setVersion(h.version), () => {})
  }, [])
  return (
    <div class="about">
      <div class="about__name"><span class="brand">Kino<b>Go</b></span> <span class="muted">{version}</span></div>
      <div class="muted">Свободная программа, лицензия MIT.</div>
      <div class="muted about__note">KinoGo не хранит и не раздаёт фильмы и сериалы и не держит для этого своих серверов: он ищет
        по источникам, которые вы сами настроили, вашими аккаунтами, и показывает через ваш сервер воспроизведения. Сведения о фильмах —
        открытые данные (источники ниже). За то, что вы ищете, скачиваете и смотрите, и за соблюдение законов своей страны отвечаете вы.</div>
      <div class="about__tmdb">
        <span class="about__tmdb-mark">TMDB</span>
        <span>Данные о фильмах и сериалах и картинки — The Movie Database (themoviedb.org).
          <br /><span class="muted">This product uses the TMDB API but is not endorsed or certified by TMDB.</span></span>
      </div>
      {/* every source whose data is shown, with the attribution its terms ask for: IMDb's datasets, OMDb's CC BY-NC,
          IntroDB's ODbL (where its markers are shown: the skip button) */}
      <div class="about__sources">
        {sources.map((x) => (
          <div key={x.mark} class="about__src">
            <span class={'about__mark about__mark--' + x.cls}>{x.mark}</span>
            <span>{x.text}{x.note ? <><br /><span class="muted">{x.note}</span></> : null}</span>
          </div>
        ))}
      </div>
    </div>
  )
}

// sources: every source whose data is shown, under TMDB, as a mark in its own colours (a name, not its logo: the
// logos' terms keep them to their owners) and the attribution its terms ask for — IMDb's datasets, OMDb's CC BY-NC,
// IntroDB's ODbL (where its markers are shown: the skip button)
const sources: { mark: string; cls: string; text: string; note?: string }[] = [
  { mark: 'Кинопоиск', cls: 'kp', text: 'Описания, рейтинги и кадры на русском (kinopoisk.ru)' },
  { mark: 'IMDb', cls: 'imdb', text: 'Рейтинги IMDb', note: 'Information courtesy of IMDb (imdb.com). Used with permission.' },
  { mark: 'OMDb', cls: 'omdb', text: 'Оценки Rotten Tomatoes и Metacritic — OMDb API (omdbapi.com)', note: 'CC BY-NC 4.0' },
  { mark: 'Shikimori', cls: 'shiki', text: 'Аниме — Shikimori (shikimori.one)' },
  { mark: 'MAL', cls: 'mal', text: 'Аниме — MyAnimeList (myanimelist.net)' },
  { mark: 'TheXEM', cls: 'xem', text: 'Нумерация серий (thexem.info)' },
  { mark: 'IntroDB', cls: 'intro', text: '«Пропустить заставку» и титры — тайминги TheIntroDB, IntroDB, SkipDB и AniSkip',
    note: 'Contains data from IntroDB (introdb.app), available under the ODbL.' },
]

// MenuEditor: the side menu's sections — shown or hidden, moved up and down (the user's settings; menu.ts)
function MenuEditor({ kids, onClose, onChange }: { kids: boolean; onClose: () => void; onChange: (p: { menuOrder: string[]; menuHidden: string[] }) => void }) {
  // «Приложения» is a browser's only: not listed on a TV or in our apps; a children's profile is shown its own sections
  // only. The arrangement is one for all the user's devices: what is not listed keeps its place, after the item it
  // stood after, and stays hidden if it was
  const items = menuItems.filter((x) => (inBrowser || x.id !== 'apps') && (!kids || x.kids))
  const rent = useOffer(!kids) // the foot's two: only where the menu has them
  const foot = rent ? footItems.filter((x) => x.id !== 'plans' || (rent.on && rent.plans)) : []
  const all = arrange(menuItems, settings.get(), true).map((x) => x.id)
  const kept = kids ? (settings.get().menuHidden || []).filter((id) => !items.some((x) => x.id === id)) : []
  return (
    <OrderEditor title="Меню" note="Переключатель — показывать; стрелки — выше и ниже. «Настройки» остаются всегда." items={items} keep={FIXED} foot={foot}
      order={all.filter((id) => items.some((x) => x.id === id))} hidden={settings.get().menuHidden || []} onClose={onClose}
      onChange={(o, h) => {
        onChange({ menuOrder: withUnlisted(o, all), menuHidden: [...h, ...kept.filter((id) => !h.includes(id))] })
        window.dispatchEvent(new Event('kg-menu'))
      }} />
  )
}

// HomeEditor: the home screen's rows — shown or hidden, moved up and down (the user's settings; menu.ts homeRows)
function HomeEditor({ onClose, onChange }: { onClose: () => void; onChange: (p: { homeOrder: string[]; homeHidden: string[] }) => void }) {
  const s = settings.get()
  return (
    <OrderEditor title="Главная" note="Переключатель — показывать; стрелки — выше и ниже. «Подборки» — бесконечные ряды в конце." items={homeRows}
      order={arrangeBy(homeRows, s.homeOrder, s.homeHidden, true).map((x) => x.id)} hidden={s.homeHidden || []} onClose={onClose}
      onChange={(o, h) => onChange({ homeOrder: o, homeHidden: h })} />
  )
}

// OrderEditor: a list to arrange — each item shown or hidden (keep: never hidden), moved up and down; foot: shown or hidden
// only, after the rest; «По умолчанию»
function OrderEditor({ title, note, items, keep, foot = [], order: order0, hidden: hidden0, onClose, onChange }: {
  title: string; note: string; items: { id: string; title: string }[]; keep?: string; foot?: { id: string; title: string }[]; order: string[]; hidden: string[]
  onClose: () => void; onChange: (order: string[], hidden: string[]) => void
}) {
  const [order, setOrder] = useState(order0)
  const [hidden, setHidden] = useState<string[]>(hidden0)
  const FIXED = keep
  const menuItems = items
  const save = (o: string[], h: string[]) => {
    setOrder(o)
    setHidden(h)
    onChange(o, h)
  }
  const move = (id: string, d: number) => {
    const i = order.indexOf(id)
    const j = i + d
    if (j < 0 || j >= order.length) return
    const o = [...order]
    ;[o[i], o[j]] = [o[j], o[i]]
    save(o, hidden)
  }
  const nameOf = (id: string) => (menuItems.find((x) => x.id === id) || { title: id }).title
  return (
    <Modal settings title={title} onClose={onClose}>
      <div class="muted">{note}</div>
      <div class="menued">
        {order.map((id, i) => (
          <div key={id} class="menued__row" data-line>
            <button class={'menued__item' + (hidden.includes(id) ? ' menued__item--off' : '')} data-f tabIndex={-1}
              data-autofocus={i === 0 ? '' : undefined} disabled={id === FIXED}
              onClick={() => save(order, hidden.includes(id) ? hidden.filter((x) => x !== id) : [...hidden, id])}>
              <SwitchMark on={!hidden.includes(id)} />{nameOf(id)}
            </button>
            <button class="menued__arrow" data-f tabIndex={-1} title="Выше" disabled={i === 0} onClick={() => move(id, -1)}>↑</button>
            <button class="menued__arrow" data-f tabIndex={-1} title="Ниже" disabled={i === order.length - 1} onClick={() => move(id, 1)}>↓</button>
          </div>
        ))}
        {foot.map((x) => (
          <div key={x.id} class="menued__row" data-line>
            <button class={'menued__item' + (hidden.includes(x.id) ? ' menued__item--off' : '')} data-f tabIndex={-1}
              onClick={() => save(order, hidden.includes(x.id) ? hidden.filter((h) => h !== x.id) : [...hidden, x.id])}>
              <SwitchMark on={!hidden.includes(x.id)} />{x.title}
            </button>
          </div>
        ))}
      </div>
      <Button onClick={() => save(menuItems.map((x) => x.id), [])}>По умолчанию</Button>
    </Modal>
  )
}

// sectionAlert: the Settings section where what the gear's red dot means is fixed
function sectionAlert(id: SettingsSection, h: ReturnType<typeof useHealth>): boolean {
  if (id === 'torrserver') return h.ts === 'bad' || h.ts === 'none'
  if (id === 'trackers') return trackersDot(h) === 'bad' || trackersDot(h) === 'warn'
  return false
}

// HealthNotes: what is wrong, in words, on top of Settings — the gear's red dot says only that something is
function HealthNotes() {
  const h = useHealth()
  const notes: { text: string; section: SettingsSection; start?: boolean }[] = []
  if (h.ts === 'none') notes.push({ text: 'Чтобы смотреть фильмы, осталось подключить TorrServer. Нажмите — покажем, как', section: 'torrserver', start: true })
  else if (h.ts === 'bad') notes.push({ text: 'TorrServer не отвечает' + (h.tsError ? ': ' + h.tsError : '') + ' — проверьте адрес в «TorrServer»', section: 'torrserver' })
  if (h.trackers && h.trackers.all && h.trackers.ok < h.trackers.all) {
    const down = h.trackers.down
    notes.push({ text: (h.trackers.ok ? 'Не отвечают трекеры: ' : 'Ни один трекер не отвечает: ') + down.join(', '), section: 'trackers' })
  }
  if (!notes.length) return null
  return (
    <div class="params health-notes">
      {notes.map((n) => (
        <button key={n.text} class="health-note" data-f tabIndex={-1} onClick={() => (n.start ? openStart() : go({ name: 'settings', section: n.section }))}>
          <span class="param__alert" />{n.text}
        </button>
      ))}
    </div>
  )
}

// host: an address as people read it ("kinozal.guru")
const host = (u: string) => u.replace(/^https?:\/\//, '').replace(/\/$/, '')

// seconds: a Go duration ("1h30m0s", "15m", "20s", "500ms") in seconds
function seconds(d: string): number {
  let n = 0
  for (const m of d.matchAll(/([\d.]+)(ms|h|m|s)/g)) n += parseFloat(m[1]) * ({ h: 3600, m: 60, s: 1, ms: 0.001 } as Record<string, number>)[m[2]]
  return n
}

// spoken: a duration as read — "7 дн", "2 ч 30 мин", "15 мин", "20 с"
function spoken(d: string): string {
  let n = Math.round(seconds(d))
  const parts: string[] = []
  for (const [k, w] of [[86400, 'дн'], [3600, 'ч'], [60, 'мин'], [1, 'с']] as [number, string][]) {
    if (n >= k) {
      parts.push(Math.floor(n / k) + ' ' + w)
      n %= k
    }
  }
  return parts.slice(0, 2).join(' ') || '0 с'
}

const tuneShow = (t: Tunable, v: string) => (t.kind === 'int' ? v : spoken(v))

// tunableTitles: the titles of the timeouts' groups (the server's Tunable.group)
const tunableTitles: Record<string, string> = {
  'Трекеры': 'Ожидание трекеров и кеш поиска', 'Смотреть': 'Ожидание «Смотреть»', 'Каталог': 'Каталог: ожидание мастер-базы и кеш',
  'ТВ': 'Обновление плейлистов', 'Кеш': 'Кеш сервера',
}

// Tuning: the server's timeouts and limits (Администрирование → Таймауты и перезапуск): each with its default and
// the config's value; set ones lie over both and take effect after a restart of the server (the client's own waits —
// at the next page load); and the restart itself
function Tuning({ flash, ask }: { flash: (s: string) => void; ask: (a: Ask) => void }) {
  const [list, setList] = useState<Tunable[] | null>(null)
  const [changed, setChanged] = useState(false)
  const [restarting, setRestarting] = useState(false)
  const load = () => api.tunables().then(setList, (e) => flash(String(e.message || e)))
  useEffect(() => { load() }, [])
  if (!list) return <div class="params"><Spinner /></div>
  const groups = [...new Set(list.map((t) => t.group))]
  const restart = async () => {
    setRestarting(true)
    try {
      await api.restart()
    } catch (e) {
      setRestarting(false)
      flash(String((e as Error).message || e))
      return
    }
    // the server goes down and its service starts it again: wait for it to answer
    const start = Date.now()
    await new Promise((r) => setTimeout(r, 1500))
    for (;;) {
      try {
        await api.health()
        break
      } catch {
        if (Date.now() - start > 60000) {
          setRestarting(false)
          flash('Сервер не поднялся за минуту')
          return
        }
        await new Promise((r) => setTimeout(r, 1000))
      }
    }
    setRestarting(false)
    setChanged(false)
    load()
    flash('Сервер перезапущен')
  }
  return (
    <div class="params">
      {list.length ? <div class="uadmin__hint muted">Своё значение ложится поверх конфига и значения по умолчанию. Серверные применяются после перезапуска сервера, ожидания клиента — при следующем открытии страницы.</div> : null}
      {groups.map((g) => (
        <Fragment key={g}>
          <div class="params__title">{tunableTitles[g] || g}</div>
          {list.filter((t) => t.group === g).map((t) => {
            const notes = [t.hint, 'по умолчанию ' + tuneShow(t, t.default)]
            if (t.config) notes.push('в конфиге ' + tuneShow(t, t.config))
            if (t.set) notes.push('задано здесь')
            return (
              <Param key={t.key} name={t.name} value={tuneShow(t, t.value)} warn={t.set} descr={notes.filter(Boolean).join(' · ')}
                onClick={() => ask({
                  kind: 'input', title: t.name, value: t.set ? t.value.replace(/m0s$/, 'm').replace(/h0m$/, 'h') : '',
                  hint: (t.kind === 'int' ? 'Число' : 'Время: 30s, 15m, 6h, 168h (просто число — секунды)')
                    + '; пусто — ' + (t.config ? 'как в конфиге (' + tuneShow(t, t.config) + ')' : 'по умолчанию (' + tuneShow(t, t.default) + ')'),
                  onSave: async (v) => {
                    try {
                      await api.setTunable(t.key, v)
                    } catch (e) {
                      return String((e as Error).message || e)
                    }
                    if (!t.key.startsWith('client.')) setChanged(true)
                    load()
                  },
                })} />
            )
          })}
        </Fragment>
      ))}
      <div class="params__title">Сервер</div>
      <Param name={restarting ? 'Перезапускается…' : 'Перезапустить сервер'} alert={changed}
        descr={changed ? 'Есть изменения: применятся после перезапуска' : 'Перечитать конфиг и применить таймауты; идущие поиски прервутся на несколько секунд'}
        onClick={() => !restarting && ask({
          kind: 'pick', title: 'Перезапустить сервер?', current: false, confirm: true,
          note: 'Сервер остановится и сразу запустится снова: идущие поиски прервутся, просмотр через TorrServer продолжится.',
          options: [{ label: 'Перезапустить', value: true }, { label: 'Отмена', value: false }],
          onPick: (yes) => { if (yes) restart() },
        })} />
    </div>
  )
}


// SyncSettings: the other KinoGo servers this one takes the index of releases and the tracks in releases' files from
// (Settings → Синхронизация, admins): several at once, every 30 minutes only what is new; shown live while open
// MasterSettings: where this server takes the catalog, the trackers' releases and the tracks from — the master
// (kinoapi: TMDB's and Kinopoisk's catalog, the ratings, our releases and tracks), by this server's API key there
function MasterSettings({ flash, ask }: { flash: (s: string) => void; ask: (a: Ask) => void }) {
  const [m, setM] = useState<MasterConf | null>(null)
  useEffect(() => {
    const load = () => { if (!document.hidden) api.masterSettings().then(setM, (e) => flash(String(e.message || e))) }
    load()
    const t = setInterval(load, 10000)
    return () => clearInterval(t)
  }, [])
  const edit = () => m && ask({ kind: 'master', m, onSaved: (x) => { setM(x); flash('Сохранено') } })
  if (!m) return <div class="params"><Spinner /></div>
  const ago = (t: number) => {
    const s = Date.now() / 1000 - t
    return s < 90 ? 'только что' : s < 5400 ? Math.round(s / 60) + ' мин назад' : Math.round(s / 3600) + ' ч назад'
  }
  return (
    <div class="params">
      <div class="uadmin__hint muted">Каталог фильмов и сериалов, рейтинги, раздачи трекеров и дорожки сервер берёт из мастер-базы
        (api.kinom.net); ключей TMDB, Кинопоиска и других сайтов ему не нужно.</div>
      <Param name="Состояние" value={!m.on ? 'не настроена' : m.status.error ? 'ошибка' : m.status.at ? 'работает' : 'ещё не спрашивал'}
        warn={!m.on || !!m.status.error}
        descr={!m.on ? 'Нажмите, чтобы указать адрес мастер-базы и ключ API' : m.status.error ? m.status.error : m.status.at ? 'Последний ответ ' + ago(m.status.at) : ''}
        onClick={() => (m.on ? api.masterSettings().then(setM, () => {}) : edit())} />
      <Param name="Адрес мастер-базы" value={m.url ? m.url.replace(/^https?:[/][/]/, '') : 'нет'} warn={!m.url}
        descr="https://api.kinom.net" onClick={edit} />
      <Param name="Ключ API" value={m.key ? 'есть' : 'нет'} warn={!m.key}
        descr="kino_live_… — создаётся на сайте мастер-базы, в личном кабинете" onClick={edit} />
    </div>
  )
}

// AnalyticsSettings: the counters on this server's page (admins): Google Analytics, Yandex Metrika, code of one's own —
// put into the page's <head> by the server (modules/web/analytics.go); saved here they lie over the config's
function AnalyticsSettings({ flash, ask }: { flash: (s: string) => void; ask: (a: Ask) => void }) {
  const [a, setA] = useState<Analytics | null>(null)
  useEffect(() => { api.analytics().then(setA, (e) => flash(String(e.message || e))) }, [])
  if (!a) return <div class="params"><Spinner /></div>
  const save = async (body: Partial<Analytics>) => {
    try {
      setA(await api.setAnalytics(body))
      flash('Сохранено: счётчики появятся при следующем открытии страницы')
    } catch (e) {
      return String((e as Error).message || e)
    }
  }
  return (
    <div class="params">
      <div class="uadmin__hint muted">Счётчики посещений на странице этого сервера — в браузере, на приставках и телевизорах,
        которые открывают его клиент. Каждый экран клиента счётчики видят отдельной страницей, с её названием.</div>
      <Param name="Google Analytics" value={a.google || 'нет'} descr="Идентификатор потока данных GA4: G-XXXXXXXXXX"
        onClick={() => ask({ kind: 'input', title: 'Google Analytics', value: a.google, hint: 'Идентификатор потока GA4 вида G-XXXXXXXXXX. Пусто — выключить',
          onSave: (v) => save({ google: v }) })} />
      <Param name="Яндекс Метрика" value={a.yandex || 'нет'} descr="Номер счётчика: только цифры"
        onClick={() => ask({ kind: 'input', title: 'Яндекс Метрика', value: a.yandex, hint: 'Номер счётчика, например 12345678. Пусто — выключить',
          onSave: (v) => save({ yandex: v }) })} />
      {a.yandex ? <Param name="Вебвизор" value={a.webvisor}
        descr="Запись действий посетителей в Метрике, как видео. Поля ввода, окна настроек и раздел Администрирование скрыты от записи; остальные экраны записываются как есть"
        onClick={() => save({ webvisor: !a.webvisor })} /> : null}
      <Param name="Свой код" value={a.head_html ? 'есть' : 'нет'} warn={!!a.head_html}
        descr="Любой другой счётчик: код вставляется в <head> страницы как есть. Он выполняется у каждого, кто открывает сервер, и у администраторов тоже — с их правами: вставляйте только код, которому доверяете"
        onClick={() => ask({ kind: 'code', value: a.head_html, onSave: (v) => save({ head_html: v }) })} />
    </div>
  )
}

// TelegramSettings: the server's Telegram bot (modules/telegram). Everybody (not a guest, not a children's profile)
// links their own Telegram, to log in with it; an admin also sets the bot up (its token from @BotFather) and lets in
// the people who asked for an account through it
// TgLinked: who is linked to the bot — found by the user's name or Telegram, a page at a time
function TgLinked({ linked, who }: { linked: TgAdmin['linked']; who: (p: TgPerson) => string }) {
  const [text, setText] = useState('')
  const q = text.trim().toLowerCase()
  const pg = usePages(linked.filter((l) => !q || (l.user + '\n' + who(l) + '\n' + l.id).toLowerCase().includes(q))
    .sort((a, b) => a.user.localeCompare(b.user, 'ru', { sensitivity: 'base', numeric: true })))
  return (
    <>
      <div class="params__title">Привязаны{linked.length ? ' · ' + linked.length : ''}</div>
      {!linked.length ? <div class="uadmin__hint muted">Никто ещё не привязал Telegram</div> : (
        <>
          {linked.length > perPage ? (
            <>
              <div class="ubar">
                <input class="search__input settings__input ubar__text" data-f spellcheck={false} placeholder="Найти по имени или Telegram"
                  value={text} onInput={(e) => { setText((e.target as HTMLInputElement).value); pg.first() }} />
              </div>
              <div class="muted">{pg.count}</div>
            </>
          ) : null}
          <div class="urows" ref={pg.rows}>
            {pg.shown.map((l) => <Param key={l.id} name={l.user} value={who(l)} onClick={() => {}} />)}
          </div>
          <Pager last={pg.last} at={pg.at} turn={pg.turn} />
        </>
      )}
    </>
  )
}

// part: 'me' — the personal link (Настройки → Telegram); 'bot' — the bot and who is linked, 'requests' — the
// requests (both an admin's: Администрирование → Telegram-бот / Пользователи)
function TelegramSettings({ flash, ask, admin, part }: { flash: (s: string) => void; ask: (a: Ask) => void; admin: boolean; part: 'me' | 'bot' | 'requests' }) {
  const [me, setMe] = useState<{ on: boolean; bot: string; down?: boolean; linked: TgPerson | null; no_pass?: boolean } | null>(null)
  const [a, setA] = useState<TgAdmin | null>(null)
  const [linking, setLinking] = useState(false)
  const [busy, setBusy] = useState(false)
  const [off, setOff] = useState('') // the module is off in the config (its routes are not there), or another error
  const loadMe = () => part !== 'me' ? Promise.resolve() : api.tgMe().then(setMe, (e) => setOff(e.status === 404 ? 'Модуль Telegram выключен в конфиге сервера' : String(e.message || e)))
  const loadAdmin = () => {
    if (admin && part !== 'me') api.tgAdmin().then(setA, (e) => { if (e.status === 404) setOff('Модуль Telegram выключен в конфиге сервера'); else flash(String(e.message || e)) })
  }
  useEffect(() => { loadMe(); loadAdmin() }, [])
  // requests come while the page is open: a look now and then
  useEffect(() => {
    if (!admin || part !== 'requests') return
    const t = window.setInterval(loadAdmin, 15000)
    return () => clearInterval(t)
  }, [admin])
  if (off) return part === 'requests' ? null : <div class="params"><div class="uadmin__hint muted">{off}</div></div>
  if (part === 'me' ? !me : !a) return part === 'requests' ? null : <div class="params"><Spinner /></div>
  const who = (p: TgPerson) => (p.name || '') + (p.username ? (p.name ? ' · ' : '') + '@' + p.username : '') || 'id ' + p.id
  const saveAdmin = async (body: { enabled?: boolean; token?: string; auto?: boolean }) => {
    setBusy(true)
    try {
      setA(await api.tgSetAdmin(body))
      loadMe()
      flash('Сохранено')
    } catch (e) {
      return String((e as Error).message || e)
    } finally {
      setBusy(false)
    }
  }
  const decide = async (id: number, action: 'approve' | 'reject' | 'clear') => {
    try {
      setA(await api.tgDecide(id, action))
      flash(action === 'approve' ? 'Пользователь создан' : action === 'reject' ? 'Заявка отклонена' : 'Готово')
    } catch (e) {
      flash(String((e as Error).message || e))
    }
  }
  return (
    <>
      {part === 'me' && me ? <div class="params">
        <div class="params__title">Мой Telegram</div>
        {me.down ? (
          <div class="uadmin__hint muted">Бот сервера временно не работает: войти или привязать Telegram пока нельзя.{me.linked ? ' Ваша привязка сохранена.' : ''}
            {admin ? ' Причина: Администрирование → Telegram-бот.' : ''}</div>
        ) : !me.on ? (
          <div class="uadmin__hint muted">{admin ? 'Бот ещё не настроен — Администрирование → Telegram-бот.' : 'Бот на этом сервере не настроен.'}</div>
        ) : me.linked ? (
          <>
            <Param name="Привязан" value={who(me.linked)} descr={'Входить через Telegram: «Войти через Telegram» на экране входа, бот @' + me.bot} onClick={() => {}} />
            <Param name="Отвязать" descr={me.no_pass ? 'Сначала задайте пароль в «Профиле»: пока его нет, без Telegram на новом устройстве не войти' : 'Входить через Telegram станет нельзя; пароль остаётся'}
              onClick={() => me.no_pass ? ask({
                kind: 'pick', title: 'Сначала задайте пароль', note: 'Вы входите только через Telegram. Без него и без пароля на новом устройстве войти будет нечем', current: true, confirm: true,
                options: [{ label: 'Открыть профиль', value: true }, { label: 'Отмена', value: false }],
                onPick: (yes: boolean) => { if (yes) go({ name: 'settings', section: 'access' }) },
              }) : ask({
                kind: 'pick', title: 'Отвязать Telegram?', note: 'Входить через Telegram станет нельзя, пока не привяжете снова' + (admin ? '; заявки новых людей перестанут приходить вам в бот' : ''),
                options: [{ label: 'Отвязать', value: true }, { label: 'Отмена', value: false }], current: false, confirm: true,
                onPick: (yes: boolean) => { if (yes) api.tgUnlink().then(() => { loadMe(); loadAdmin(); flash('Отвязан') }, (e) => flash(String(e.message || e))) },
              })} />
          </>
        ) : (
          <Param name="Привязать Telegram" descr={'Тогда на экране входа хватит «Войти через Telegram»' + (admin ? '; администратору бот присылает заявки новых людей' : '')}
            onClick={() => setLinking(true)} />
        )}
      </div> : null}
      {linking ? (
        <TgWait title="Привязать Telegram" start={() => api.tgLinkStart()} poll={api.tgLinkPoll}
          onOk={() => { setLinking(false); loadMe(); loadAdmin(); flash('Telegram привязан') }} onClose={() => setLinking(false)} />
      ) : null}
      {part === 'bot' && a ? (
        <div class="params">
          <div class="params__title">Бот</div>
          <div class="uadmin__hint muted">Создайте бота в Telegram у @BotFather командой /newbot и вставьте его токен. Новый человек открывает
            бота с экрана входа, и вам приходит заявка. Пускать всех сразу: Пользователи → «Вход и доступ».</div>
          <Param name="Вход через Telegram" value={busy ? '…' : a.enabled} descr={a.token ? '' : 'Сначала токен бота'}
            onClick={() => { if (a.token) saveAdmin({ enabled: !a.enabled }) }} />
          <Param name="Токен бота" value={a.token ? 'есть' : 'нет'} warn={!a.token}
            descr={a.bot ? 'Бот @' + a.bot : a.error ? a.error : a.token ? 'Бот ещё не ответил' : 'Выдаёт @BotFather: вида 123456789:AA…'}
            onClick={() => ask({ kind: 'input', title: 'Токен бота', value: '', secret: true,
              hint: 'Токен из @BotFather. Хранится только на сервере и сюда не возвращается. Пусто — убрать бота',
              link: { href: 'https://t.me/BotFather', label: 'Открыть @BotFather' },
              onSave: (v) => saveAdmin({ token: v.trim() }) })} />
          {a.error && a.bot ? <div class="error">{a.error}</div> : null}
          <TgLinked linked={a.linked} who={who} />
        </div>
      ) : null}
      {part === 'requests' && a && a.requests.length ? (
        <div class="params">
          <div class="params__title">Заявки через Telegram · {a.requests.length}</div>
          {a.requests.map((q) => (
            <div key={q.id} class="tg-row">
              <div class="tg-row__who">
                <span class="param__name">{who(q)}</span>
                <span class="param__descr">{'Заявка от ' + new Date(q.at * 1000).toLocaleString('ru-RU')}</span>
              </div>
              <div class="settings__buttons">
                <Button primary onClick={() => decide(q.id, 'approve')}>Пустить</Button>
                <Button onClick={() => decide(q.id, 'reject')}>Отклонить</Button>
              </div>
            </div>
          ))}
        </div>
      ) : null}
    </>
  )
}

// BrandSettings: the server's own name and logo (admins) — the tab's title, the menu, the login screen, the
// home-screen icon (modules/web/brand.go); the product itself stays KinoGo («О программе»)
function BrandSettings({ flash, ask }: { flash: (s: string) => void; ask: (a: Ask) => void }) {
  const b = useBrand()
  const file = useRef<HTMLInputElement>(null)
  const save = async (body: Partial<{ name: string; logo: string }>) => {
    try {
      setBrand(await api.setBrand(body))
      flash('Сохранено')
    } catch (e) {
      const m = String((e as Error).message || e)
      flash(m)
      return m
    }
  }
  const pickFile = () => {
    const f = file.current
    if (!f) return
    f.value = ''
    f.click()
  }
  const onFile = () => {
    const f = file.current && file.current.files && file.current.files[0]
    if (!f) return
    if (f.size > 512 * 1024) {
      flash('Картинка — не больше 512 КБ')
      return
    }
    const r = new FileReader()
    r.onload = () => { save({ logo: String(r.result) }) }
    r.readAsDataURL(f)
  }
  return (
    <div class="params">
      <div class="uadmin__hint muted">Так этот сервер называется у всех, кто его открывает: во вкладке браузера, в меню, на экране входа и на иконке
        «На экран „Домой“». В «О программе» остаётся KinoGo. Логотип выбирается файлом — это делается в браузере на компьютере или телефоне,
        не с пульта.</div>
      <Param name="Название" value={b.name} descr={'Не длиннее 32 знаков. Пусто — ' + productName}
        onClick={() => ask({ kind: 'input', title: 'Название сервера', value: b.name === productName ? '' : b.name,
          hint: 'Как называется этот сервер. Пусто — ' + productName, onSave: (v) => save({ name: v }) })} />
      <Param name="Логотип" value={b.logo ? 'свой' : 'встроенный'} descr="Квадратная картинка PNG, JPEG, WebP или GIF, не больше 512 КБ; лучше от 192×192"
        onClick={pickFile}>
        <img class="brand__preview" src={brandMark(b)} alt="" />
      </Param>
      {b.logo ? <Param name="Вернуть встроенный логотип" onClick={() => save({ logo: '' })} /> : null}
      <input ref={file} type="file" accept="image/png,image/jpeg,image/webp,image/gif" style="display:none" onChange={onFile} />
    </div>
  )
}

// CodeAsk: a few lines of HTML (Settings → Аналитика, the owner's own code for the page's <head>)
function CodeAsk({ ask, onClose }: { ask: Extract<Ask, { kind: 'code' }>; onClose: () => void }) {
  const [value, setValue] = useState(ask.value)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const save = async (v: string) => {
    setBusy(true)
    const err = await ask.onSave(v)
    setBusy(false)
    if (err) setError(err)
    else onClose()
  }
  return (
    <Modal settings title="Свой код в <head>" onClose={onClose}>
      <textarea class="search__input settings__input settings__code" data-f data-autofocus spellcheck={false} value={value}
        placeholder={'<script src="https://…"></script>'} onInput={(e) => { setValue((e.target as HTMLTextAreaElement).value); setError('') }} />
      <div class="muted">Вставляется в страницу как есть и выполняется у всех, кто её открывает, — и у администраторов, с их правами
        (этот код может делать на сервере всё, что может администратор). Только код, которому доверяете. Не больше 16 КБ</div>
      {error ? <div class="error">{error}</div> : null}
      <div class="settings__buttons">
        <Button primary onClick={() => save(value)}>{busy ? 'Сохраняю…' : 'Сохранить'}</Button>
        <Button onClick={() => save('')}>Убрать</Button>
      </div>
    </Modal>
  )
}

// ProbeWalkParams: the server's tracks walk (an admin's) — releases of the public trackers read through the owner's
// TorrServer ahead, at night by default, so many an hour, no more than so much traffic a day
function ProbeWalkParams({ pick }: { pick: <T,>(title: string, options: { label: string; value: T }[], current: T, onPick: (v: T) => void) => void }) {
  const [w, setW] = useState<ProbeWalk | null>(null)
  // the last request's answer only: a poll sent before a change and answered after it must not put the old back
  const seq = useRef(0)
  const take = (n: number) => (x: ProbeWalk) => { if (n === seq.current) setW(x) }
  useEffect(() => {
    const load = () => api.probeWalk().then(take(++seq.current), () => {})
    load()
    const t = setInterval(load, 15000)
    return () => { seq.current++; clearInterval(t) }
  }, [])
  if (!w) return null
  const s = w.settings
  const save = (x: Partial<ProbeWalk['settings']>) => {
    setW({ ...w, settings: { ...w.settings, ...x } }) // at once: a second press goes from the new value
    return api.setProbeWalk(x).then(take(++seq.current), () => {})
  }
  const windows = [{ label: 'Ночью, 2–8', value: '2-8' }, { label: 'Ночью, 0–8', value: '0-8' }, { label: 'Вечер и ночь, 22–8', value: '22-8' },
    { label: 'Днём, 10–18', value: '10-18' }, { label: 'Круглосуточно', value: '0-0' }]
  const win = s.from + '-' + s.to
  const winLabel = (windows.find((x) => x.value === win) || { label: s.from === s.to ? 'Круглосуточно' : s.from + '–' + s.to }).label
  const gb = (b: number) => (b / (1 << 30)).toFixed(b < 10 * (1 << 30) ? 1 : 0)
  const st = w.state
  return (
    <>
      <div class="params__title">Обход дорожек — сервер через мой TorrServer</div>
      <div class="param-row">
        <Param name="Обход дорожек" value={s.on ? 'Включён' : 'Выключен'}
          descr="Сервер сам добавляет раздачи публичных трекеров в мой TorrServer, читает их дорожки (озвучки, субтитры) и удаляет — список раздач показывает дорожки до того, как их кто-то откроет. Сначала самые раздаваемые; приватные трекеры не трогаются. На машине с TorrServer нужен ffmpeg"
          onClick={() => save({ on: !s.on })} />
        <Switch on={s.on} title={s.on ? 'Выключить' : 'Включить'} onClick={() => save({ on: !s.on })} />
      </div>
      {s.on ? (
        <>
          <Param name="Когда" value={winLabel} descr="По времени сервера"
            onClick={() => pick('Когда обходить', windows, win, (v) => { const [from, to] = v.split('-').map(Number); save({ from, to }) })} />
          <Param name="Раздач в час" value={String(s.per_hour)} descr="Чем больше, тем выше нагрузка на TorrServer и сеть"
            onClick={() => pick('Раздач в час', [10, 20, 30, 60, 120, 240, 360, 600].map((n) => ({ label: String(n), value: n })), s.per_hour, (v) => save({ per_hour: v }))} />
          <Param name="Одновременно" value={String(s.parallel || 1)} descr="Сколько раздач TorrServer читает разом: раздача без пиров не держит остальные"
            onClick={() => pick('Раздач одновременно', [1, 2, 3, 5, 8, 10].map((n) => ({ label: String(n), value: n })), s.parallel || 1, (v) => save({ parallel: v }))} />
          <Param name="Трафик в сутки" value={s.day_gb ? 'до ' + s.day_gb + ' ГБ' : 'без ограничения'}
            descr="Сколько TorrServer скачает для обхода за сутки (начало файла и его буфер, обычно 10–50 МБ на раздачу); дальше — до завтра"
            onClick={() => pick('Трафик в сутки', [5, 10, 20, 50, 100, 0].map((n) => ({ label: n ? n + ' ГБ' : 'Без ограничения', value: n })), s.day_gb, (v) => save({ day_gb: v }))} />
          <Param name="Ждать раздачу" value={s.timeout + ' с'} descr="Раздача без пиров дольше этого пропускается и месяц не пробуется"
            onClick={() => pick('Ждать раздачу', [30, 60, 120, 300].map((n) => ({ label: n + ' с', value: n })), s.timeout, (v) => save({ timeout: v }))} />
          <Param name="Сейчас" warn={!!st.err} onClick={() => api.probeWalk().then(setW, () => {})}
            value={'сегодня ' + st.today + ' · ' + gb(st.bytes) + ' ГБ'}
            descr={(st.err ? st.err + ' · ' : '') + 'всего прочитано ' + st.done + ', без результата ' + st.failed +
              (st.last ? ' · последняя: ' + st.last : '') + (st.rounds ? ' · кругов пройдено: ' + st.rounds : '')} />
        </>
      ) : null}
    </>
  )
}
