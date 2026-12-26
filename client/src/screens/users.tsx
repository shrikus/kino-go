// Settings → Пользователи (admins): every user as a card — the role, a new name or password, removal — and which
// private trackers are open to them (public ones are open to everybody; admins have all). Below: the guest login
// and the home network's pass.
import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks'
import { api, type AuthState, type DeviceInfo, type TgAdmin, type TrackerAccess, type TsSettings, type UserEntry } from '../api'
import { focus } from '../nav'
import { roleName } from '../role'
import type { Watched } from '../store'
import { Button, Field, Modal, SecretInput, Spinner, SwitchMark, Toggle } from '../ui/parts'
import { Avatar, AvatarPicker } from '../ui/avatar'
import { filterNames, pages, passes, perPage, pick, sortNames, type Filter, type Known, type Sort } from '../userlist'
import { ago, Devices, tsOf as tsOfDevice } from './devices'

type Edit = { kind: 'add' | 'pin' | 'hosts' } | { kind: 'rename' | 'password' | 'remove' | 'role' | 'kids'; user: UserEntry }

// rentWord: a user's rental in words — a free try (short: to the minute) or a rental, and until when
const rentWord = (t: { rented_trial?: boolean; rented_until?: number }) => (t.rented_trial ? 'бесплатный тест' : 'аренда')
  + (t.rented_until ? ' до ' + new Date(t.rented_until * 1000).toLocaleString('ru-RU', t.rented_trial
    ? { day: 'numeric', month: 'long', hour: '2-digit', minute: '2-digit' } : { day: 'numeric', month: 'long', year: 'numeric' }) : '')

export function UsersAdmin({ auth, onAuth, flash }: { auth: AuthState; onAuth: () => void; flash: (s: string) => void }) {
  const [list, setList] = useState<{ guest: boolean; signup?: boolean; pin: boolean; users: UserEntry[] } | null>(null)
  const [access, setAccess] = useState<Record<string, TrackerAccess[]>>({})
  const [lend, setLend] = useState<Record<string, boolean>>({})
  // what else is shared with each user: the admins' shared TV playlists (off unless given), the radio (on unless taken)
  const [tvTo, setTvTo] = useState<Record<string, boolean>>({})
  const [radioTo, setRadioTo] = useState<Record<string, boolean>>({})
  const [edit, setEdit] = useState<Edit | null>(null)
  const [picture, setPicture] = useState<UserEntry | null>(null)
  const [devicesOf, setDevicesOf] = useState<UserEntry | null>(null)
  // each user's own TorrServer (the same on all their devices; a device may have its own over it)
  const [tsOf, setTsOf] = useState<Record<string, TsSettings>>({})
  const [devs, setDevs] = useState<DeviceInfo[]>([]) // everybody's: which have a TorrServer of their own
  const [tsEdit, setTsEdit] = useState<UserEntry | null>(null)
  const [historyOf, setHistoryOf] = useState<UserEntry | null>(null)
  const [open, setOpen] = useState('')
  const [entry, setEntry] = useState(false) // the window «Вход и доступ»: who gets in, and how
  const [tg, setTg] = useState<TgAdmin | null>(null) // null: the Telegram module is off (or not loaded yet)
  const [tgEdit, setTgEdit] = useState<UserEntry | null>(null)
  // the list as asked for: words of a name, filters (all at once), the order, the page
  const [text, setText] = useState('')
  const [filters, setFilters] = useState<Filter[]>([])
  const [order, setOrder] = useState<{ sort: Sort; desc: boolean }>({ sort: 'seen', desc: true })
  const [page, setPage] = useState(1)
  const rows = useRef<HTMLDivElement>(null)
  const turned = useRef(false) // a page was turned: its first row takes the focus
  useLayoutEffect(() => {
    if (!turned.current) return
    turned.current = false
    focus(rows.current?.querySelector<HTMLElement>('[data-f]') || null)
  }, [page])
  const fail = (e: unknown) => flash(String((e as Error).message || e))

  const load = async () => {
    const l = await api.users().catch(() => null)
    setList(l)
    if (!l) return
    const lent: Record<string, boolean> = {}
    const ts: Record<string, TsSettings> = {}
    await Promise.all([...l.users.map(async (u) => {
      const t = await api.tsSettings(u.me ? undefined : u.name).catch(() => null)
      if (t) ts[u.name] = t
      if (!u.admin && !u.kids) lent[u.name] = (await api.trackerLend(u.name).catch(() => ({ on: false }))).on
    }), api.devices(true).then(setDevs, () => {}), api.radioShare('guest').then((r) => setRadioTo((x) => ({ ...x, guest: r.on })), () => {})])
    setLend(lent)
    setTsOf(ts)
  }
  // what only a user's window shows is asked when it opens (and again when the list is), not for everybody at once
  useEffect(() => {
    const u = list?.users.find((x) => x.name === open)
    if (!u) return
    api.trackerAccess(u.name).then((r) => setAccess((x) => ({ ...x, [u.name]: r })), () => {})
    if (u.admin) return
    api.tvShare(u.name).then((r) => setTvTo((x) => ({ ...x, [u.name]: r.on })), () => {})
    api.radioShare(u.name).then((r) => setRadioTo((x) => ({ ...x, [u.name]: r.on })), () => {})
  }, [open, list])

  // lending the server's accounts switches the user's private trackers on (their defaults): their chips change too
  const toggleLend = async (u: UserEntry) => {
    const r = await api.setTrackerLend(u.name, !lend[u.name]).catch(fail)
    if (!r) return
    setLend({ ...lend, [u.name]: r.on })
    setAccess({ ...access, [u.name]: await api.trackerAccess(u.name).catch(() => access[u.name]) })
  }
  useEffect(() => { load(); api.tgAdmin().then(setTg, () => setTg(null)) }, [])
  // a user's Telegram as the list shows it: linked (who), waiting for the first Start, or none
  const tgOf = (name: string): { text: string; value: string } | null => {
    if (!tg) return null
    const l = tg.linked.find((x) => x.user === name)
    if (l) return { text: l.username ? '@' + l.username : l.name || 'id ' + l.id, value: String(l.id) }
    const p = tg.pre.find((x) => x.user === name)
    if (p) return { text: '@' + p.username + (p.expired ? ' — привязка истекла: сохраните снова, чтобы продлить' : ' — ожидает первого входа до ' + new Date(p.expires * 1000).toLocaleDateString('ru-RU')), value: '@' + p.username }
    return { text: '', value: '' }
  }
  // as shown: the TV off unless given, the radio on unless taken (a list still loading too)
  const toggleTv = (name: string) => api.setTvShare(name, !tvTo[name]).then((r) => setTvTo((x) => ({ ...x, [name]: r.on })), fail)
  const toggleRadio = (name: string) => api.setRadioShare(name, radioTo[name] === false).then((r) => setRadioTo((x) => ({ ...x, [name]: r.on })), fail)

  const toggleTracker = async (u: UserEntry, t: TrackerAccess) => {
    await api.setTrackerAccess(u.name, t.id, !t.allowed).catch(fail)
    setAccess({ ...access, [u.name]: await api.trackerAccess(u.name).catch(() => access[u.name]) })
  }

  // ownTs: a user's devices with a TorrServer of their own, in words ("" — none): it is enough to watch on those
  const ownTs = (name: string) => {
    const mine = devs.filter((d) => (d.users || []).includes(name))
    const urls = mine.map((d) => tsOfDevice(d)).filter(Boolean)
    if (!urls.length) return ''
    return mine.length === 1 ? 'свой на устройстве, ' + urls[0] : `свой на устройствах: ${urls.length} из ${mine.length}`
  }

  if (!list) return <Spinner />
  // there is always an admin: the last one can be neither made plain nor removed (the server refuses too)
  const admins = list.users.filter((u) => u.admin).length
  const known = (name: string): Known & { tgName?: string } => {
    const t = tsOf[name], g = tgOf(name)
    return { ts: !t ? undefined : t.rented ? (t.rented_trial ? 'trial' : 'rent') : t.url || ownTs(name) ? 'own' : 'none', tg: g ? !!g.text : undefined, tgName: g?.text }
  }
  const now = Date.now() / 1000
  const found = pick(list.users, { text, filters, ...order, now }, known)
  const last = Math.max(1, Math.ceil(found.length / perPage))
  const at = Math.min(page, last) // fewer users than when the page was turned
  const shown = found.slice((at - 1) * perPage, at * perPage)
  const turn = (p: number) => { turned.current = p !== at; setPage(p) }
  const filterBy = (f: Filter[]) => { setFilters(f); setPage(1) }
  // the user opened from the list (by name: it follows the list as it loads again)
  const openUser = list.users.find((u) => u.name === open)
  // card: everything about a user — their window from the list
  const card = (u: UserEntry) => {
    const trackers = (access[u.name] || []).filter((t) => !t.locked) // locked: never to be opened to them (kids: 18+)
    const priv = trackers.filter((t) => t.private)
    const pub = trackers.filter((t) => !t.private)
    return (
      <div class="ucard ucard--in">
        <div class="ucard__head">
          <button class="ucard__pic" data-f tabIndex={-1} onClick={() => setPicture(u)} title="Картинка">
            <Avatar spec={u.avatar} name={u.name} size={3.2} />
          </button>
          <span class="ucard__name">{u.name}{u.me ? <span class="muted"> · вы</span> : null}</span>
          <span class={'ucard__role ucard__role--' + (u.admin ? 'admin' : u.kids ? 'kids' : 'user')}>{roleName(u)}</span>
        </div>
        <div class="ucard__actions">
          <Button onClick={() => setEdit({ kind: 'rename', user: u })}>Имя</Button>
          <Button onClick={() => setEdit({ kind: 'password', user: u })}>Пароль</Button>
          <Button onClick={() => setDevicesOf(u)}>Устройства</Button>
          <Button onClick={() => setHistoryOf(u)}>История</Button>
          {(!u.admin || admins > 1) && !u.kids ? (
            <Button onClick={() => setEdit({ kind: 'role', user: u })}>{u.admin ? 'Сделать обычным' : 'Сделать админом'}</Button>
          ) : null}
          {!u.admin ? <Button onClick={() => setEdit({ kind: 'kids', user: u })}>{u.kids ? 'Сделать взрослым' : 'Сделать детским'}</Button> : null}
          {!u.me && (!u.admin || admins > 1) ? <span class="ucard__remove"><Button onClick={() => setEdit({ kind: 'remove', user: u })}>Удалить</Button></span> : null}
        </div>
        {/* two columns: the window fits the screen without scrolling */}
        <div class="ucard__cols">
        <div class="ucard__col">
        {u.kids ? (
          <>
            <div class="ucard__label">Возраст</div>
            <div class="ucard__chips">
              {[0, 6, 12, 16].map((age) => (
                <button key={age} class={'chip' + (u.age === age ? ' chip--on' : '')} data-f tabIndex={-1}
                  onClick={() => api.setUser(u.name, { age }).then(load, fail)}>{age}+</button>
              ))}
            </div>
            <div class="muted">Только мультфильмы и семейное; фильмы — до {u.age ?? 12}+ (рейтинг TMDB), 18+ никогда</div>
          </>
        ) : null}
        <div class="ucard__label">TorrServer</div>
        <button class={'ucard__ts' + (tsOf[u.name] && !tsOf[u.name].url && !tsOf[u.name].rented && !ownTs(u.name) ? ' ucard__ts--none' : '')} data-f tabIndex={-1} onClick={() => setTsEdit(u)}>
          <span class="ucard__lend-title">{!tsOf[u.name] ? 'Загрузка…' : tsOf[u.name].rented ? rentWord(tsOf[u.name]).replace(/^./, (c) => c.toUpperCase()) + ' · ' + tsOf[u.name].rented : tsOf[u.name].url
            ? tsOf[u.name].url + (u.owner && tsOf[u.name].url === tsOf[u.name].default_url ? ' (из конфига)' : '')
            : ownTs(u.name) ? ownTs(u.name)[0].toUpperCase() + ownTs(u.name).slice(1) : 'Не задан'}</span>
          <span class="ucard__lend-note">
            {tsOf[u.name]?.rented
              ? (tsOf[u.name].url ? 'Его собственный: ' + tsOf[u.name].url : 'Своего нет, нажмите, чтобы задать') + '. Изменить срок: Администрирование → Аренда TorrServer'
              : tsOf[u.name]?.url
              ? 'На всех его устройствах, где не задан свой' + (tsOf[u.name].backup_url ? ' · запасной: ' + tsOf[u.name].backup_url : '')
              : ownTs(u.name) ? 'Общий для всех его устройств не задан: где нет своего, «Смотреть» не работает. Нажмите, чтобы задать'
              : 'Без него «Смотреть» не работает на его устройствах, где не задан свой. Нажмите, чтобы задать'}
          </span>
        </button>
        {tg && !u.kids ? (
          <>
            <div class="ucard__label">Telegram</div>
            <button class="ucard__lend" data-f tabIndex={-1} onClick={() => setTgEdit(u)}>
              <span class="ucard__lend-title">{tgOf(u.name)?.text || 'Не привязан'}</span>
              <span class="ucard__lend-note">Нажмите, чтобы задать id или @username: войдёт через бота без заявки</span>
            </button>
          </>
        ) : null}
        {/* the admins' shared TV playlists and the radio: an admin has them all */}
        {!u.admin ? (
          <>
            <div class="ucard__label">ТВ и радио</div>
            <button class="ucard__lend" data-f tabIndex={-1} onClick={() => toggleTv(u.name)}>
              <span class="ucard__lend-title"><SwitchMark on={!!tvTo[u.name]} /> Делиться плейлистами ТВ</span>
              <span class="ucard__lend-note">
                {tvTo[u.name]
                  ? 'Общие плейлисты есть на всех его устройствах, ссылка на подписку ему не видна'
                  : 'Общие плейлисты появятся на всех его устройствах, ссылка на подписку останется скрытой'}
              </span>
            </button>
            <button class="ucard__lend" data-f tabIndex={-1} onClick={() => toggleRadio(u.name)}>
              <span class="ucard__lend-title"><SwitchMark on={radioTo[u.name] !== false} /> Радио</span>
              <span class="ucard__lend-note">Станции сервера</span>
            </button>
          </>
        ) : null}
        {/* a children's profile has no private trackers at all: nothing to open to it */}
        </div>
        <div class="ucard__col">
        <div class="ucard__label">Приватные трекеры</div>
        {!u.kids && !u.admin ? (
          <button class={'ucard__lend' + (lend[u.name] ? ' ucard__lend--risk' : '')} data-f tabIndex={-1} onClick={() => toggleLend(u)}>
            <span class="ucard__lend-title"><SwitchMark on={!!lend[u.name]} /> Делиться аккаунтами сервера</span>
            <span class="ucard__lend-note">
              {lend[u.name]
                ? 'Отмеченные ниже работают у него через ваши логины: его скачивания идут на ваш рейтинг'
                : 'Отмеченные ниже заработают у него через ваши логины, а скачивания пойдут на ваш рейтинг'}
            </span>
          </button>
        ) : null}
        {u.kids ? <div class="muted">У детского профиля нет приватных трекеров</div> : u.admin ? <div class="muted">Администратору открыты все{admins === 1 ? ' · единственный администратор' : ''}</div> : (
          <div class="ucard__chips">
            {priv.map((t) => <Chip key={t.id} t={t} onClick={() => toggleTracker(u, t)} />)}
          </div>
        )}
        <div class="ucard__label">Публичные</div>
        {u.admin ? <div class="muted">Открыты все</div> : (
          <div class="ucard__chips">
            {pub.map((t) => <Chip key={t.id} t={t} onClick={() => toggleTracker(u, t)} />)}
          </div>
        )}
        {!u.admin && !u.kids ? <div class="muted">Отмеченные открыты. Неотмеченный приватный он может включить со своим логином, но только для живого поиска</div> : null}
        </div>
        </div>
      </div>
    )
  }
  return (
    <div class="uadmin">
      {auth.lan_trusted && auth.lan_foreign_host ? (
        <div class="uadmin__hint error">
          Вы дома, но открыли сервер по имени {auth.host}, которое не считается его адресом: по нему без пароля не
          пускает. Если это ваше имя сервера — добавьте его: «Вход и доступ» → «Адреса сервера».
        </div>
      ) : null}
      <div class="ubar">
        <input class="search__input settings__input ubar__text" data-f spellcheck={false} placeholder="Найти по имени или Telegram"
          value={text} onInput={(e) => { setText((e.target as HTMLInputElement).value); setPage(1) }} />
        <Button primary autofocus onClick={() => setEdit({ kind: 'add' })}>Добавить</Button>
        <Button onClick={() => { setEntry(true); api.tgAdmin().then(setTg, () => {}) }}>Вход и доступ</Button>
        <Button onClick={() => setDevicesOf({ name: '*' } as UserEntry)}>Все устройства</Button>
      </div>
      <div class="ufind__chips">
        <button class={'chip' + (!filters.length ? ' chip--on' : '')} data-f tabIndex={-1} aria-pressed={!filters.length} onClick={() => filterBy([])}>Все<span class="ufind__n">{list.users.length}</span></button>
        {filterNames.map(([f, name]) => {
          const on = filters.includes(f)
          const n = list.users.filter((u) => passes(f, u, known(u.name), now)).length
          return n || on ? (
            <button key={f} class={'chip' + (on ? ' chip--on' : '')} data-f tabIndex={-1} aria-pressed={on}
              onClick={() => filterBy(on ? filters.filter((x) => x !== f) : [...filters, f])}>{name}<span class="ufind__n">{n}</span></button>
          ) : null
        })}
      </div>
      {/* over the rows, as a table's head: how many on the left, the order on the right */}
      <div class="uhead">
        <span class="uhead__n">{!found.length ? 'Никого не нашлось' : last > 1 ? `${(at - 1) * perPage + 1}–${(at - 1) * perPage + shown.length} из ${found.length}` : `Найдено: ${found.length}`}</span>
        {sortNames.map(([s, name]) => {
          const on = order.sort === s
          return (
            <button key={s} class={'uhead__sort' + (on ? ' uhead__sort--on' : '')} data-f tabIndex={-1} aria-pressed={on}
              title={on ? (s === 'name' ? (order.desc ? 'От Я до А' : 'От А до Я') : order.desc ? 'Сначала недавние' : 'Сначала давние') : undefined}
              onClick={() => { setOrder({ sort: s, desc: on ? !order.desc : s !== 'name' }); setPage(1) }}>
              {name}<span class="uhead__arrow">{on ? (order.desc ? '↓' : '↑') : ''}</span>
            </button>
          )
        })}
      </div>
      <div class="urows" ref={rows}>
        {shown.map((u) => {
          const t = tsOf[u.name]
          const meta = [
            u.kids ? 'до ' + (u.age ?? 12) + '+' : '',
            lend[u.name] ? 'делится аккаунтами' : '',
            tgOf(u.name)?.text ? 'Telegram: ' + tgOf(u.name)!.text : '',
          ].filter(Boolean).join(' · ')
          const server = 'TorrServer: ' + (!t ? '…' : t.rented ? rentWord(t) + ' (' + t.rented + ')' : t.url || ownTs(u.name) || 'не задан')
          const visits = [u.me ? 'сейчас здесь' : u.seen ? 'вход ' + ago(u.seen) : 'входов не видно', 'регистрация ' + new Date(u.created * 1000).toLocaleDateString('ru-RU', { day: '2-digit', month: '2-digit', year: '2-digit' })].join(' · ')
          return (
            <button key={u.name} class="dev urow" data-f tabIndex={-1} onClick={() => setOpen(u.name)}>
              <Avatar spec={u.avatar} name={u.name} size={2.2} />
              <span class="dev__text">
                <span class="dev__name">{u.name}{u.me ? <span class="dev__this">вы</span> : null}</span>
                <span class="dev__meta"><span class={known(u.name).ts === 'none' ? 'urow__warn' : ''}>{server}</span>{meta ? ' · ' + meta : ''}</span>
                <span class="dev__meta">{visits}</span>
              </span>
              {u.admin || u.kids ? <span class="dev__tags"><span class={'dev__tag urow__role--' + (u.admin ? 'admin' : 'kids')}>{roleName(u)}</span></span> : null}
            </button>
          )
        })}
      </div>
      {last > 1 ? (
        <div class="ufind__chips upages">
          {pages(last, at).map((p, i) => p ? (
            <button key={p} class={'chip' + (p === at ? ' chip--on' : '')} data-f tabIndex={-1} aria-label={'Страница ' + p} aria-current={p === at ? 'page' : undefined} onClick={() => turn(p)}>{p}</button>
          ) : <span key={'gap' + i} class="muted">…</span>)}
        </div>
      ) : null}
      {entry ? (
        <Modal settings title="Вход и доступ" onClose={() => setEntry(false)}>
          <div class="params__title">Новые пользователи</div>
          <Toggle name="Регистрация по паролю" descr="Кнопка «Создать аккаунт» на экране входа" on={!!list.signup}
            onClick={() => api.setSignup(!list.signup).then(load, fail)} />
          {tg?.enabled ? (
            <Toggle name="Одобрять новых автоматически" on={tg.auto}
              descr={tg.auto ? 'Пришедший через Telegram получает аккаунт сразу, бот напишет вам о нём. Больше 30 новых за час — остальные ждут вас' : 'Каждого, кто пришёл через Telegram, пускаете вы'}
              onClick={() => api.tgSetAdmin({ auto: !tg.auto }).then(setTg, fail)} />
          ) : null}
          <div class="params__title">Без аккаунта</div>
          <Toggle name="Гостевой вход" descr="Без пароля, только публичные трекеры" on={!!list.guest} onClick={() => api.setGuest(!list.guest).then(load, fail)} />
          {list.guest ? <Toggle name="Радио гостям" descr="Станции сервера" on={radioTo.guest !== false} onClick={() => toggleRadio('guest')} /> : null}
          <Toggle name="Без пароля дома" descr="Устройства домашней сети входят сами, как владелец" on={!!auth.lan_trusted}
            onClick={() => api.authLan(!auth.lan_trusted).then(onAuth, fail)} />
          {auth.lan_trusted ? <More name="Адреса сервера" descr="Имена, по которым дома пускает без пароля" value={auth.hosts && auth.hosts.length ? String(auth.hosts.length) : 'нет'} onClick={() => setEdit({ kind: 'hosts' })} /> : null}
          <div class="params__title">Дети</div>
          <More name="Родительский PIN" descr="Без него из детского профиля не выйти" value={list.pin ? 'задан' : 'не задан'} onClick={() => setEdit({ kind: 'pin' })} />
          {tg?.rejected.length ? (
            <>
              <div class="params__title">Отклонённые заявки</div>
              {tg.rejected.map((q) => (
                <More key={q.id} name={q.username ? '@' + q.username : q.name || 'id ' + q.id} value="Забыть"
                  descr={'Отклонил ' + (q.by || 'администратор') + ', ' + new Date(q.at * 1000).toLocaleDateString('ru-RU') + '. «Забыть» — сможет подать заявку снова'}
                  onClick={() => api.tgDecide(q.id, 'clear').then(setTg, fail)} />
              ))}
            </>
          ) : null}
          <div class="settings__buttons"><Button onClick={() => setEntry(false)}>Готово</Button></div>
        </Modal>
      ) : null}
      {openUser ? (
        <Modal settings wide onClose={() => setOpen('')}>
          {card(openUser)}
          <div class="settings__buttons"><Button onClick={() => setOpen('')}>Закрыть</Button></div>
        </Modal>
      ) : null}
      {devicesOf ? (
        <Modal settings title={devicesOf.name === '*' ? 'Все устройства' : 'Устройства: ' + devicesOf.name} onClose={() => setDevicesOf(null)}>
          <div class="muted">Здесь — то, что у каждого устройства своё: TorrServer поверх пользовательского, плейлисты ТВ и синхронизация. Устройство возьмёт их в течение пары минут.</div>
          <Devices me={auth.user ? auth.user.name : ''} of={devicesOf.name} flash={flash} />
          <div class="settings__buttons"><Button onClick={() => setDevicesOf(null)}>Готово</Button></div>
        </Modal>
      ) : null}
      {tgEdit ? <TgUserEdit user={tgEdit} value={tgOf(tgEdit.name)?.value || ''} onClose={(t) => {
        setTgEdit(null)
        if (!t) return
        setTg(t)
        flash('Сохранено')
      }} /> : null}
      {historyOf ? <UserHistory user={historyOf} onClose={() => setHistoryOf(null)} /> : null}
      {tsEdit ? <TsEdit user={tsEdit} ts={tsOf[tsEdit.name]} onClose={(t) => {
        const u = tsEdit
        setTsEdit(null)
        if (!t) return
        setTsOf((x) => ({ ...x, [u.name]: t }))
        flash('Сохранено')
      }} /> : null}
      {picture ? (
        <AvatarPicker title={'Картинка: ' + picture.name} current={picture.avatar} name={picture.name} onClose={() => setPicture(null)}
          onPick={(spec) => {
            const u = picture
            setPicture(null)
            api.setUser(u.name, { avatar: spec }).then(() => {
              load()
              if (u.me) window.dispatchEvent(new Event('kg-auth')) // the top bar's picture too
            }, fail)
          }} />
      ) : null}
      {edit && edit.kind === 'hosts' ? <HostsEdit hosts={auth.hosts || []} here={auth.host || ''} onClose={(changed) => {
        setEdit(null)
        if (changed) { onAuth(); flash('Сохранено') }
      }} /> : edit ? <EditUser edit={edit} onClose={(changed) => {
        const me = 'user' in edit && edit.user.me
        setEdit(null)
        if (!changed) return
        // this device's user has a new name, or is no admin any more (this admin's page would only get 403s)
        if (me && (edit.kind === 'rename' || edit.kind === 'role')) return location.reload()
        load()
        flash(edit.kind === 'add' ? 'Пользователь добавлен' : edit.kind === 'remove' ? 'Пользователь удалён' : edit.kind === 'pin' ? 'PIN задан' : 'Сохранено')
      }} /> : null}
    </div>
  )
}

// More: a row of a window that opens something or does it, its value on the right (Toggle's look, no switch)
function More({ name, descr, value, onClick }: { name: string; descr: string; value: string; onClick: () => void }) {
  return (
    <button class="toggle" data-f tabIndex={-1} onClick={onClick}>
      <span class="toggle__text"><span class="toggle__name">{name}</span><span class="toggle__descr">{descr}</span></span>
      <span class="toggle__value">{value}</span>
    </button>
  )
}

// HostsEdit: the server's own names beyond its addresses and local names — the home network's pass works only by
// them (a page of another site pointed at the server's home address must not get it)
function HostsEdit({ hosts, here, onClose }: { hosts: string[]; here: string; onClose: (changed: boolean) => void }) {
  const [text, setText] = useState(hosts.join(', '))
  const [error, setError] = useState('')
  const busy = useRef(false) // Enter twice (a remote's OK held): one save
  const run = () => {
    if (busy.current) return
    busy.current = true
    api.authHosts(text.split(/[\s,]+/).filter(Boolean)).then(() => onClose(true), (e) => { busy.current = false; setError(String(e.message || e)) })
  }
  return (
    <Modal settings title="Адреса сервера" onClose={() => onClose(false)}>
      <input class="search__input settings__input" data-f data-autofocus spellcheck={false} placeholder="kino.example.com, media.home.net"
        value={text} onInput={(e) => setText((e.target as HTMLInputElement).value)} onKeyDown={(e) => { if (e.key === 'Enter') run() }} />
      <div class="muted">
        Имена, по которым сервер открывают из дома, кроме IP-адреса, одного слова (kino) и домашних окончаний (.local,
        .lan, .home): дома без пароля пускает только по ним. Адрес из public_url считается и так. Сейчас вы открыли
        сервер как «{here}».
      </div>
      {error ? <div class="error">{error}</div> : null}
      <div class="settings__buttons">
        <Button primary onClick={run}>Сохранить</Button>
        <Button onClick={() => onClose(false)}>Отмена</Button>
      </div>
    </Modal>
  )
}

function EditUser({ edit, onClose }: { edit: Edit; onClose: (changed: boolean) => void }) {
  const [name, setName] = useState(edit.kind === 'rename' ? edit.user.name : '')
  const [pw, setPw] = useState('')
  const [admin, setAdmin] = useState(false)
  const [kids, setKids] = useState(false)
  const [error, setError] = useState('')
  const run = async () => {
    try {
      if (edit.kind === 'add') await api.addUser(name.trim(), pw, admin, kids)
      if (edit.kind === 'pin') await api.setPin(pw)
      if (edit.kind === 'kids') await api.setUser(edit.user.name, { kids: !edit.user.kids })
      if (edit.kind === 'rename') await api.setUser(edit.user.name, { name: name.trim() })
      if (edit.kind === 'password') await api.setUser(edit.user.name, { password: pw })
      if (edit.kind === 'remove') await api.removeUser(edit.user.name)
      if (edit.kind === 'role') await api.setUser(edit.user.name, { admin: !edit.user.admin })
      onClose(true)
    } catch (e) {
      setError(String((e as Error).message || e))
    }
  }
  const enter = (e: KeyboardEvent) => { if (e.key === 'Enter') run() }
  const title = edit.kind === 'add' ? 'Новый пользователь' : edit.kind === 'pin' ? 'Родительский PIN'
    : edit.kind === 'kids' ? (edit.user.kids ? 'Сделать ' + edit.user.name + ' взрослым?' : 'Сделать ' + edit.user.name + ' детским профилем?')
    : edit.kind === 'rename' ? 'Новое имя: ' + edit.user.name
    : edit.kind === 'password' ? 'Пароль: ' + edit.user.name
    : edit.kind === 'role' ? (edit.user.admin ? 'Сделать ' + edit.user.name + ' обычным?' : 'Сделать ' + edit.user.name + ' администратором?')
    : edit.kind === 'remove' ? 'Удалить ' + edit.user.name + '?' : ''
  return (
    <Modal settings title={title} onClose={() => onClose(false)}>
      {edit.kind === 'remove' ? <div class="muted">Вместе с его настройками, историей, закладками и логинами на трекерах.</div> : null}
      {edit.kind === 'role' ? <div class="muted">{edit.user.admin
        ? 'Он перестанет управлять пользователями и общими настройками; общий кеш приватных трекеров — только открытых ему.'
        : 'Он сможет управлять пользователями и общими настройками; ему откроются все приватные трекеры.'}</div> : null}
      {/* the owner (the oldest admin): the server's own accounts act as them — they move on */}
      {(edit.kind === 'remove' || (edit.kind === 'role' && edit.user.admin)) && edit.user.owner ? (
        <div class="error">Это владелец сервера: его аккаунты трекеров, TorrServer из конфига и домашний вход перейдут к следующему администратору.</div>
      ) : null}
      {edit.kind === 'add' || edit.kind === 'rename' ? (
        <Field label="Имя">
          <input class="search__input settings__input" data-f data-autofocus spellcheck={false}
            value={name} onInput={(e) => setName((e.target as HTMLInputElement).value)} onKeyDown={enter} />
        </Field>
      ) : null}
      {edit.kind === 'add' || edit.kind === 'password' || edit.kind === 'pin' ? (
        <Field label={edit.kind === 'pin' ? 'PIN' : 'Пароль'} hint={edit.kind === 'pin' ? 'От 4 до 8 цифр' : 'От 6 символов'}>
          <SecretInput class="search__input settings__input" inputMode={edit.kind === 'pin' ? 'numeric' : undefined} data-f
            data-autofocus={edit.kind !== 'add' || undefined}
            value={pw} onInput={(e) => setPw((e.target as HTMLInputElement).value)} onKeyDown={enter} />
        </Field>
      ) : null}
      {edit.kind === 'pin' ? <div class="muted">Им выходят из детского профиля и переключаются из него на другого пользователя.</div> : null}
      {edit.kind === 'kids' ? <div class="muted">{edit.user.kids
        ? 'Ему снова откроется весь каталог, а выход из профиля больше не будет спрашивать PIN.'
        : 'Он увидит только мультфильмы и семейное (по возрасту, который вы зададите), без трекеров 18+; выйти из профиля можно только с родительским PIN.'}</div> : null}
      {edit.kind === 'add' ? (
        <>
          <Toggle name="Администратор" descr="Управляет пользователями и общими настройками" on={admin} onClick={() => { setAdmin(!admin); setKids(false) }} />
          <Toggle name="Детский профиль" descr="Мультфильмы и семейное, выход по родительскому PIN" on={kids} onClick={() => { setKids(!kids); setAdmin(false) }} />
        </>
      ) : null}
      {error ? <div class="error">{error}</div> : null}
      <div class="settings__buttons">
        <Button primary onClick={run}>{edit.kind === 'remove' ? 'Удалить' : edit.kind === 'add' ? 'Добавить' : edit.kind === 'role' || edit.kind === 'kids' ? 'Да' : 'Сохранить'}</Button>
        <Button autofocus={edit.kind === 'remove'} onClick={() => onClose(false)}>Отмена</Button>
      </div>
    </Modal>
  )
}

// Chip: a tracker open (✓) or closed to the user (a private one: shared or on their own); the title says whether they
// switched it on
// UserHistory: what a user watched, newest first, as their account keeps it — read only. A device with syncing off
// keeps its history to itself: that is not here.
function UserHistory({ user, onClose }: { user: UserEntry; onClose: () => void }) {
  const [list, setList] = useState<Watched[] | null>(null)
  const [error, setError] = useState('')
  useEffect(() => {
    api.userHistory(user.name).then((d) => {
      const l = (Array.isArray(d?.history) ? d!.history : []) as Watched[]
      setList(l.filter((w) => w && w.item && w.item.title).sort((a, b) => (b.at || 0) - (a.at || 0)))
    }, (e) => setError(String((e as Error).message || e)))
  }, [user.name])
  const when = (at: number) => at ? new Date(at).toLocaleString('ru-RU', { day: 'numeric', month: 'short', year: 'numeric', hour: '2-digit', minute: '2-digit' }) : ''
  return (
    <Modal settings title={'История: ' + user.name} onClose={onClose}>
      <div class="muted">Что он смотрел — с устройств, где включена синхронизация просмотров (Устройства). Только просмотр.</div>
      {error ? <div class="error">{error}</div> : !list ? <Spinner /> : !list.length ? <div class="muted">Пока ничего не смотрел</div> : (
        <div class="uhist">
          {list.map((w, i) => (
            <div key={i} class="uhist__row" data-f tabIndex={-1} data-autofocus={i === 0 ? '' : undefined}>
              <div class="uhist__title">
                {w.item.title}{w.item.year ? <span class="muted"> ({w.item.year})</span> : null}
                {w.season || w.episode ? <span class="uhist__ep"> S{w.season || 1}E{w.episode || 1}</span> : null}
                {w.done ? <span class="uhist__done"> · досмотрено</span> : null}
              </div>
              <div class="uhist__meta muted">
                {[when(w.at), w.release ? w.release.source + ': ' + w.release.title : '', w.outside ? 'во внешнем плеере' : ''].filter(Boolean).join(' · ')}
              </div>
            </div>
          ))}
        </div>
      )}
      <div class="settings__buttons"><Button onClick={onClose}>Закрыть</Button></div>
    </Modal>
  )
}

// TsEdit: a user's own TorrServer, set up by an admin (what they set themselves in Settings → TorrServer). Not checked
// from here: it is often reachable only from that user's home network. A password left empty stays as it is.
function TsEdit({ user, ts, onClose }: { user: UserEntry; ts?: TsSettings; onClose: (saved: TsSettings | null) => void }) {
  const [v, setV] = useState({
    url: ts?.url || '', public_url: ts?.public_url || '', user: ts?.user || '', password: '',
    backup_url: ts?.backup_url || '', backup_public_url: ts?.backup_public_url || '', backup_user: ts?.backup_user || '', backup_password: '',
  })
  const [error, setError] = useState('')
  const scheme = (s: string) => {
    const t = s.trim().replace(/\/+$/, '')
    return t && !/^https?:\/\//i.test(t) ? 'http://' + t : t
  }
  const save = async () => {
    // only what changed: the owner's untouched address and login stay the config's (they follow it), not pinned
    const body: Record<string, string> = {}
    const now = { ...v, url: scheme(v.url), public_url: scheme(v.public_url), backup_url: scheme(v.backup_url), backup_public_url: scheme(v.backup_public_url) }
    for (const k of ['url', 'public_url', 'user', 'backup_url', 'backup_public_url', 'backup_user'] as const) {
      if (now[k].trim() !== ((ts?.[k] as string | undefined) || '')) body[k] = now[k]
    }
    if (user.owner && body.url !== undefined && body.url === ts?.default_url) body.url = '' // the config's again
    if (v.password) body.password = v.password
    if (v.backup_password) body.backup_password = v.backup_password
    if (!Object.keys(body).length) return onClose(null)
    try {
      onClose(await api.setTsSettings(body, user.me ? undefined : user.name))
    } catch (e) {
      setError(String((e as Error).message || e))
    }
  }
  const field = (key: keyof typeof v, label: string, placeholder = '', secret = false, first = false) => {
    const props = {
      class: 'search__input settings__input', 'data-f': true, 'data-autofocus': first ? '' : undefined, placeholder, value: v[key],
      onInput: (e: Event) => setV({ ...v, [key]: (e.target as HTMLInputElement).value }),
      onKeyDown: (e: KeyboardEvent) => { if (e.key === 'Enter') save() },
    }
    return (
      <Field key={key} label={label}>
        {secret ? <SecretInput {...props} /> : <input {...props} spellcheck={false} autocomplete="off" type="text" />}
      </Field>
    )
  }
  return (
    <Modal settings title={'TorrServer: ' + user.name} onClose={() => onClose(null)}>
      <div class="muted">Его TorrServer на всех его устройствах, где не задан свой (Устройства). То же, что он задаёт сам в
        Настройках → TorrServer. Адрес — как его видят его устройства (дома: http://192.168.x.x:8090).
        {user.owner ? ' Пусто — адрес из конфига сервера.' : ''}</div>
      {field('url', 'Адрес', 'http://…:8090', false, true)}
      {!ts?.away || ts.public_url ? field('public_url', 'Внешний адрес для плееров вне дома', 'Если есть') : null}
      {field('user', 'Логин', 'Если есть')}
      {field('password', 'Пароль', ts?.has_password ? 'Задан; пусто — не менять' : 'Если есть', true)}
      <div class="ucard__label">Запасной — когда основной не отвечает</div>
      {field('backup_url', 'Адрес', 'http://…:8090')}
      {!ts?.away || ts.backup_public_url ? field('backup_public_url', 'Внешний адрес', 'Если есть') : null}
      {field('backup_user', 'Логин', 'Если есть')}
      {field('backup_password', 'Пароль', ts?.backup_has_password ? 'Задан; пусто — не менять' : 'Если есть', true)}
      {error ? <div class="error">{error}</div> : null}
      <div class="settings__buttons">
        <Button primary onClick={save}>Сохранить</Button>
        <Button onClick={() => onClose(null)}>Отмена</Button>
      </div>
    </Modal>
  )
}

function Chip({ t, onClick }: { t: TrackerAccess; onClick: () => void }) {
  return (
    <button class={'chip' + (t.allowed ? ' chip--on' : '')} data-f tabIndex={-1} onClick={onClick}
      title={t.allowed ? (t.enabled ? 'Открыт, включён' : 'Открыт, пользователь выключил')
        : t.private ? (t.enabled ? 'Не открыт: свой аккаунт, без общего кеша — включён' : 'Не открыт: может подключить свой аккаунт, без общего кеша') : 'Закрыт'}>
      {t.allowed ? '✓ ' : ''}{t.name}{t.adult ? ' 18+' : ''}{t.allowed && !t.enabled ? ' · выкл.' : ''}
    </button>
  )
}

// TgUserEdit: an admin gives an existing user their Telegram — a numeric id (linked at once) or an @username (bound
// to them on its first Start of the bot, then by id); empty — none
function TgUserEdit({ user, value: given, onClose }: { user: UserEntry; value: string; onClose: (t: TgAdmin | null) => void }) {
  const [value, setValue] = useState(given)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const save = async (v: string) => {
    setBusy(true)
    try {
      onClose(await api.tgSetUser(user.name, v.trim()))
    } catch (e) {
      setError(String((e as Error).message || e))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal settings title={'Telegram: ' + user.name} onClose={() => onClose(null)}>
      <input class="search__input settings__input" type="text" data-f data-autofocus spellcheck={false} autocomplete="off"
        placeholder="123456789 или @username" value={value}
        onInput={(e) => { setValue((e.target as HTMLInputElement).value); setError('') }}
        onKeyDown={(e) => { if (e.key === 'Enter') save(value) }} />
      <div class="muted">Числовой id привязывается сразу: его называет сам бот сервера в ответ на /start. @username ждёт неделю: кто с
        таким именем первым нажмёт «Запустить» у бота сервера, тот и привяжется к {user.name} — по id, без заявки, а вам придёт
        сообщение; вход на устройство он всё равно подтверждает в боте. Сохранить тот же @username снова — продлить ещё на неделю.
        {user.admin ? ' Администратору — только числовой id.' : ''} Пусто — отвязать.</div>
      {error ? <div class="error">{error}</div> : null}
      <div class="settings__buttons">
        <Button primary onClick={() => save(value)}>{busy ? 'Сохраняю…' : 'Сохранить'}</Button>
        {given ? <Button onClick={() => save('')}>Отвязать</Button> : null}
        <Button onClick={() => onClose(null)}>Отмена</Button>
      </div>
    </Modal>
  )
}
