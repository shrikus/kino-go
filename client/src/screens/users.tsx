// Settings → Пользователи (admins): every user as a card — the role, a new name or password, removal — and which
// private trackers are open to them (public ones are open to everybody; admins have all). Below: the guest login
// and the home network's pass.
import { useEffect, useState } from 'preact/hooks'
import { api, type AuthState, type TrackerAccess, type UserEntry } from '../api'
import { roleName } from '../role'
import { Button, Modal, SecretInput, Spinner } from '../ui/parts'
import { Avatar, AvatarPicker } from '../ui/avatar'
import { Devices } from './devices'

type Edit = { kind: 'add' | 'pin' } | { kind: 'rename' | 'password' | 'remove' | 'role' | 'kids'; user: UserEntry }

export function UsersAdmin({ auth, onAuth, flash }: { auth: AuthState; onAuth: () => void; flash: (s: string) => void }) {
  const [list, setList] = useState<{ guest: boolean; pin: boolean; users: UserEntry[] } | null>(null)
  const [access, setAccess] = useState<Record<string, TrackerAccess[]>>({})
  const [lend, setLend] = useState<Record<string, boolean>>({})
  // what else is shared with each user: the admins' shared TV playlists (off unless given), the radio (on unless taken)
  const [tvTo, setTvTo] = useState<Record<string, boolean>>({})
  const [radioTo, setRadioTo] = useState<Record<string, boolean>>({})
  const [edit, setEdit] = useState<Edit | null>(null)
  const [picture, setPicture] = useState<UserEntry | null>(null)
  const [devicesOf, setDevicesOf] = useState<UserEntry | null>(null)
  const fail = (e: unknown) => flash(String((e as Error).message || e))

  const load = async () => {
    const l = await api.users().catch(() => null)
    setList(l)
    if (!l) return
    const all: Record<string, TrackerAccess[]> = {}
    const lent: Record<string, boolean> = {}
    const tv: Record<string, boolean> = {}
    const radio: Record<string, boolean> = {}
    await Promise.all([...l.users.map(async (u) => {
      all[u.name] = await api.trackerAccess(u.name).catch(() => [])
      if (!u.admin && !u.kids) lent[u.name] = (await api.trackerLend(u.name).catch(() => ({ on: false }))).on
      if (!u.admin) {
        tv[u.name] = (await api.tvShare(u.name).catch(() => ({ on: false }))).on
        radio[u.name] = (await api.radioShare(u.name).catch(() => ({ on: true }))).on
      }
    }), api.radioShare('guest').then((r) => { radio.guest = r.on }, () => { radio.guest = true })])
    setAccess(all)
    setLend(lent)
    setTvTo(tv)
    setRadioTo(radio)
  }

  // lending the server's accounts switches the user's private trackers on (their defaults): their chips change too
  const toggleLend = async (u: UserEntry) => {
    const r = await api.setTrackerLend(u.name, !lend[u.name]).catch(fail)
    if (!r) return
    setLend({ ...lend, [u.name]: r.on })
    setAccess({ ...access, [u.name]: await api.trackerAccess(u.name).catch(() => access[u.name]) })
  }
  useEffect(() => { load() }, [])
  // as shown: the TV off unless given, the radio on unless taken (a list still loading too)
  const toggleTv = (name: string) => api.setTvShare(name, !tvTo[name]).then((r) => setTvTo((x) => ({ ...x, [name]: r.on })), fail)
  const toggleRadio = (name: string) => api.setRadioShare(name, radioTo[name] === false).then((r) => setRadioTo((x) => ({ ...x, [name]: r.on })), fail)

  const toggleTracker = async (u: UserEntry, t: TrackerAccess) => {
    await api.setTrackerAccess(u.name, t.id, !t.allowed).catch(fail)
    setAccess({ ...access, [u.name]: await api.trackerAccess(u.name).catch(() => access[u.name]) })
  }

  if (!list) return <Spinner />
  // there is always an admin: the last one can be neither made plain nor removed (the server refuses too)
  const admins = list.users.filter((u) => u.admin).length
  return (
    <div class="uadmin">
      <div class="uadmin__bar">
        <Button primary onClick={() => setEdit({ kind: 'add' })}>Добавить пользователя</Button>
        <Button onClick={() => api.setGuest(!list.guest).then(load, fail)}>Гостевой вход: {list.guest ? 'да' : 'нет'}</Button>
        {list.guest ? <Button onClick={() => toggleRadio('guest')}>Радио гостям: {radioTo.guest !== false ? 'да' : 'нет'}</Button> : null}
        <Button onClick={() => setEdit({ kind: 'pin' })}>Родительский PIN: {list.pin ? 'задан' : 'нет'}</Button>
        <Button onClick={() => setDevicesOf({ name: '*' } as UserEntry)}>Все устройства</Button>
        <Button onClick={() => api.authLan(!auth.lan_trusted).then(onAuth, fail)}>Без пароля дома: {auth.lan_trusted ? 'да' : 'нет'}</Button>
      </div>
      <div class="uadmin__hint muted">
        Отмеченные трекеры открыты пользователю: публичные — все, пока не снимете отметку. Приватные он включает сам и
        вписывает свой логин; отмеченные — с общим кешем и индексом, неотмеченные — только живой поиск его аккаунтом.
        Администраторам открыто всё, гостю — только публичные.
      </div>
      <div class="uadmin__grid">
        {list.users.map((u) => {
          const trackers = (access[u.name] || []).filter((t) => !t.locked) // locked: never to be opened to them (kids: 18+)
          const priv = trackers.filter((t) => t.private)
          const pub = trackers.filter((t) => !t.private)
          return (
            <div key={u.name} class="ucard">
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
                {(!u.admin || admins > 1) && !u.kids ? (
                  <Button onClick={() => setEdit({ kind: 'role', user: u })}>{u.admin ? 'Сделать обычным' : 'Сделать админом'}</Button>
                ) : null}
                {!u.admin ? <Button onClick={() => setEdit({ kind: 'kids', user: u })}>{u.kids ? 'Сделать взрослым' : 'Сделать детским'}</Button> : null}
                {!u.me && (!u.admin || admins > 1) ? <Button onClick={() => setEdit({ kind: 'remove', user: u })}>Удалить</Button> : null}
              </div>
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
              {/* the admins' shared TV playlists and the radio: an admin has them all */}
              {!u.admin ? (
                <>
                  <div class="ucard__label">ТВ и радио</div>
                  <button class={'ucard__lend' + (tvTo[u.name] ? ' ucard__lend--on' : '')} data-f tabIndex={-1} onClick={() => toggleTv(u.name)}>
                    <span class="ucard__lend-title">Делиться плейлистами ТВ: {tvTo[u.name] ? 'да' : 'нет'}</span>
                    <span class="ucard__lend-note">
                      {tvTo[u.name]
                        ? 'Общие плейлисты (Настройки → ТВ) есть на всех его устройствах. Ссылка на подписку ему не видна: каналы идут через сервер'
                        : 'Включите — общие плейлисты появятся на всех его устройствах, а ссылка на подписку останется скрытой'}
                    </span>
                  </button>
                  <button class={'ucard__lend' + (radioTo[u.name] !== false ? ' ucard__lend--on' : '')} data-f tabIndex={-1} onClick={() => toggleRadio(u.name)}>
                    <span class="ucard__lend-title">Радио: {radioTo[u.name] !== false ? 'да' : 'нет'}</span>
                    <span class="ucard__lend-note">Станции сервера (Настройки → Радио)</span>
                  </button>
                </>
              ) : null}
              {/* a children's profile has no private trackers at all: nothing to open to it */}
              <div class="ucard__label">Приватные трекеры</div>
              {!u.kids && !u.admin ? (
                <button class={'ucard__lend' + (lend[u.name] ? ' ucard__lend--on' : '')} data-f tabIndex={-1} onClick={() => toggleLend(u)}>
                  <span class="ucard__lend-title">Делиться аккаунтами сервера: {lend[u.name] ? 'да' : 'нет'}</span>
                  <span class="ucard__lend-note">
                    {lend[u.name]
                      ? 'Отмеченные приватные трекеры работают у него через ваши логины, пока он не впишет свой: его скачивания идут с вашего аккаунта и на ваш рейтинг'
                      : 'Без своего логина отмеченные приватные трекеры у него выключены. Включите — будут работать через ваши логины, а его скачивания пойдут на ваш рейтинг'}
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
            </div>
          )
        })}
      </div>
      {devicesOf ? (
        <Modal settings title={devicesOf.name === '*' ? 'Все устройства' : 'Устройства: ' + devicesOf.name} onClose={() => setDevicesOf(null)}>
          <div class="muted">TorrServer, плейлисты ТВ и синхронизация каждого — настраиваются отсюда; устройство возьмёт их в течение пары минут.</div>
          <Devices me={auth.user ? auth.user.name : ''} of={devicesOf.name} flash={flash} />
          <div class="settings__buttons"><Button onClick={() => setDevicesOf(null)}>Готово</Button></div>
        </Modal>
      ) : null}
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
      {edit ? <EditUser edit={edit} onClose={(changed) => {
        const me = 'user' in edit && edit.user.me
        setEdit(null)
        if (!changed) return
        if (me && edit.kind === 'rename') return location.reload() // this device's user has a new name
        load()
        flash(edit.kind === 'add' ? 'Пользователь добавлен' : edit.kind === 'remove' ? 'Пользователь удалён' : edit.kind === 'pin' ? 'PIN задан' : 'Сохранено')
      }} /> : null}
    </div>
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
        <input class="search__input settings__input" data-f data-autofocus spellcheck={false} placeholder="Имя"
          value={name} onInput={(e) => setName((e.target as HTMLInputElement).value)} onKeyDown={enter} />
      ) : null}
      {edit.kind === 'add' || edit.kind === 'password' || edit.kind === 'pin' ? (
        <SecretInput class="search__input settings__input" inputMode={edit.kind === 'pin' ? 'numeric' : undefined} data-f
          data-autofocus={edit.kind !== 'add' || undefined} placeholder={edit.kind === 'pin' ? 'От 4 до 8 цифр' : 'Пароль (от 6 символов)'}
          value={pw} onInput={(e) => setPw((e.target as HTMLInputElement).value)} onKeyDown={enter} />
      ) : null}
      {edit.kind === 'pin' ? <div class="muted">Им выходят из детского профиля и переключаются из него на другого пользователя.</div> : null}
      {edit.kind === 'kids' ? <div class="muted">{edit.user.kids
        ? 'Ему снова откроется весь каталог, а выход из профиля больше не будет спрашивать PIN.'
        : 'Он увидит только мультфильмы и семейное (по возрасту, который вы зададите), без трекеров 18+; выйти из профиля можно только с родительским PIN.'}</div> : null}
      {edit.kind === 'add' ? (
        <>
          <button class={'login__check' + (admin ? ' on' : '')} data-f tabIndex={-1} onClick={() => { setAdmin(!admin); setKids(false) }}>
            <span class="login__box-mark">{admin ? '✓' : ''}</span>
            <span>Администратор — управляет пользователями и общими настройками</span>
          </button>
          <button class={'login__check' + (kids ? ' on' : '')} data-f tabIndex={-1} onClick={() => { setKids(!kids); setAdmin(false) }}>
            <span class="login__box-mark">{kids ? '✓' : ''}</span>
            <span>Детский профиль — мультфильмы и семейное, выход по родительскому PIN</span>
          </button>
        </>
      ) : null}
      {error ? <div class="error">{error}</div> : null}
      <div class="settings__buttons">
        <Button primary onClick={run}>{edit.kind === 'remove' ? 'Удалить' : edit.kind === 'add' ? 'Добавить' : edit.kind === 'role' || edit.kind === 'kids' ? 'Да' : 'Сохранить'}</Button>
        <Button onClick={() => onClose(false)}>Отмена</Button>
      </div>
    </Modal>
  )
}

// Chip: a tracker open (✓) or closed to the user (a private one: shared or on their own); the title says whether they
// switched it on
function Chip({ t, onClick }: { t: TrackerAccess; onClick: () => void }) {
  return (
    <button class={'chip' + (t.allowed ? ' chip--on' : '')} data-f tabIndex={-1} onClick={onClick}
      title={t.allowed ? (t.enabled ? 'Открыт, включён' : 'Открыт, пользователь выключил')
        : t.private ? (t.enabled ? 'Не открыт: свой аккаунт, без общего кеша — включён' : 'Не открыт: может подключить свой аккаунт, без общего кеша') : 'Закрыт'}>
      {t.allowed ? '✓ ' : ''}{t.name}{t.adult ? ' 18+' : ''}{t.allowed && !t.enabled ? ' · выкл.' : ''}
    </button>
  )
}
