// My devices (Settings → Пользователи): every browser and app the user logged in from, as a short list; a device
// opens in a window with its own settings — the TorrServer, the IPTV playlists, whether what is watched there syncs —
// changed here for any of them (a box set up from a laptop takes them within two minutes; this device at once).
// Unlinking logs the user out of a device: it asks for a name and a password again. A new device logs in by a code
// from here (PairConfirm). An admin sees a user's devices (of) or everybody's, grouped by user (of = '*').
import { useEffect, useState } from 'preact/hooks'
import { enterModal } from '../nav'
import { api, needsPin, type DeviceInfo } from '../api'
import type { TvPlaylist } from '../playlists'
import { applyDevice, flushDevice, movedTS } from '../store'
import { withScheme } from '../torr'
import { IconLaptop, IconPhone, IconTablet, IconTv } from '../ui/icons'
import { Button, Field, Modal, PinAsk, SecretInput, Spinner } from '../ui/parts'
import { PairConfirm } from '../ui/pair'
import { TvSettings } from './settings'

export function ago(t: number) {
  const s = Date.now() / 1000 - t
  if (s < 300) return 'сейчас'
  if (s < 3600) return Math.round(s / 60) + ' мин назад'
  if (s < 86400) return Math.round(s / 3600) + ' ч назад'
  return new Date(t * 1000).toLocaleDateString('ru-RU', { day: 'numeric', month: 'short' })
}

// the icon of what a device is (the server tells; an older record: guessed from the name)
function DeviceIcon({ d }: { d: DeviceInfo }) {
  const kind = d.kind || (/iPhone/.test(d.auto) ? 'phone' : /iPad/.test(d.auto) ? 'tablet' : /приложение|Android/i.test(d.auto) ? 'tv' : 'computer')
  return kind === 'phone' ? <IconPhone /> : kind === 'tablet' ? <IconTablet /> : kind === 'tv' ? <IconTv /> : <IconLaptop />
}
export const tsOf = (d: DeviceInfo): string => (d.settings && d.settings.device_ts && d.settings.device_ts.url) || ''
// byApp: a box that hands releases to the TorrServe app on it (handoff.ts): it watches with no address set here
export const byApp = (d: DeviceInfo): boolean => !!(d.settings && d.settings.device && d.settings.device.tsClient === 'app')
const playlistsOf = (d: DeviceInfo): TvPlaylist[] => (d.settings && d.settings.tv_playlists) || []
const syncs = (d: DeviceInfo) => !(d.settings && d.settings.device_sync === 'off')

export function Devices({ me, of, flash }: { me: string; of?: string; flash: (t: string) => void }) {
  const [list, setList] = useState<DeviceInfo[] | null>(null)
  const [all, setAll] = useState<DeviceInfo[]>([]) // every device the settings may come from
  const [open, setOpen] = useState('')
  const [pair, setPair] = useState(false)
  const whose = of || me
  const load = () => api.devices(!!of).then((l) => {
    setAll(l)
    setList(of === '*' ? l : l.filter((d) => d.users.includes(whose)))
  }, (e) => { setList([]); flash(String(e.message || e)) })
  useEffect(() => { load() }, [])

  if (!list) return <Spinner />
  // everybody's: under each user (a device two use is under both)
  const groups: { user: string; items: DeviceInfo[] }[] = of === '*'
    ? [...new Set(list.flatMap((d) => d.users))].sort().map((user) => ({ user, items: list.filter((d) => d.users.includes(user)) }))
    : [{ user: '', items: list }]
  const shown = all.find((d) => d.id === open)
  return (
    <>
      <div class={'devs__head' + (of ? ' devs__head--in' : '')}>
        {of ? <span /> : <span class="devs__title">Мои устройства</span>}
        {of === '*' ? null : (
          <button class="devs__add" data-f tabIndex={-1} onClick={() => setPair(true)}>+ {of ? 'Подключить устройство для ' + of : 'Подключить по коду'}</button>
        )}
      </div>
      {of ? null : <div class="devs__hint">Где вы входили. Нажмите на устройство: свой TorrServer, плейлисты ТВ, синхронизация просмотров.</div>}
      {!list.length ? <div class="muted">{of && of !== '*' ? of + ' ещё нигде не входил(а)' : 'Устройств нет'}</div> : null}
      {groups.map((g) => (
        <div key={g.user} class="devs">
          {g.user ? <div class="params__title">{g.user}</div> : null}
          {g.items.map((d) => {
            const others = d.users.filter((u) => u !== (g.user || whose))
            const ts = tsOf(d)
            const pls = playlistsOf(d)
            return (
              <button key={d.id} class="dev" data-f tabIndex={-1} onClick={() => setOpen(d.id)}>
                <span class="dev__icon"><DeviceIcon d={d} /></span>
                <span class="dev__text">
                  <span class="dev__name">{d.name}{d.current ? <span class="dev__this">это устройство</span> : null}</span>
                  <span class="dev__meta">{[d.name !== d.auto ? d.auto : '', ago(d.seen), d.ip, others.length ? 'ещё: ' + others.join(', ') : ''].filter(Boolean).join(' · ')}</span>
                </span>
                <span class="dev__tags">
                  {d.kids ? <span class="dev__tag dev__tag--kids">детское {d.age ?? 12}+</span> : null}
                  {!syncs(d) ? <span class="dev__tag dev__tag--off">без синхронизации</span> : null}
                  {ts ? <span class="dev__tag">свой TorrServer</span> : byApp(d) ? <span class="dev__tag">приложение TorrServe</span> : null}
                  {pls.length ? <span class="dev__tag">ТВ: {pls.length}</span> : null}
                </span>
              </button>
            )
          })}
        </div>
      ))}
      {pair ? <PairConfirm as={of && of !== '*' ? of : undefined} onClose={(ok) => { setPair(false); if (ok) { flash('Устройство подключено'); setTimeout(load, 1500) } }} /> : null}
      {shown ? <DeviceWindow d={shown} all={all} of={of} flash={flash} onChanged={load} onClose={() => setOpen('')} /> : null}
    </>
  )
}

type Step = 'main' | 'name' | 'ts' | 'tv' | 'copy' | 'unlink'

// DeviceWindow: one device and everything about it, in steps inside one window (Back: a step back, then closes)
function DeviceWindow({ d, all, of, flash, onChanged, onClose }: {
  d: DeviceInfo; all: DeviceInfo[]; of?: string; flash: (t: string) => void; onChanged: () => void; onClose: () => void
}) {
  const [step, setStep] = useState<Step>('main')
  const [error, setError] = useState('')
  const [moved, setMoved] = useState(false) // another TorrServer named: the old login was taken out of the fields
  const fail = (e: unknown) => setError(String((e as Error).message || e))
  const back = () => { setError(''); setMoved(false); if (step === 'main') onClose(); else setStep('main') }
  // unlinking this device from a children's profile ends it: the parents' PIN (asked when the server says so)
  const [pinAsk, setPinAsk] = useState(false)
  const unlink = async (pin?: string) => {
    if (of === '*') for (const u of d.users) await api.unlinkDevice(d.id, u, pin)
    else await api.unlinkDevice(d.id, of, pin)
    if (d.current && !of) return location.reload()
    flash('Отвязано')
    onChanged()
    onClose()
  }
  // a children's device: on (any age) at once; off or a looser age — the server asks for the PIN (an admin
  // elsewhere: none). This device's catalog changes with it: the page starts over.
  const [kidsPin, setKidsPin] = useState<{ kids: boolean; age?: number } | null>(null)
  const setKids = async (kids: boolean, age?: number, pin?: string) => {
    await api.setDevice(d.id, { kids, age, pin })
    if (d.current) return location.reload()
    flash(kids ? 'Детское устройство: до ' + (age ?? d.age ?? 12) + '+' : 'Устройство больше не детское')
    onChanged()
  }
  const kidsTo = (kids: boolean, age?: number) => setKids(kids, age).catch((e) => (needsPin(e) ? setKidsPin({ kids, age }) : fail(e)))

  // each step takes the focus (the remote's)
  useEffect(() => {
    const t = setTimeout(() => {
      const modals = document.querySelectorAll('.modal')
      if (modals.length) enterModal(modals[modals.length - 1])
    }, 0)
    return () => clearTimeout(t)
  }, [step])

  // save: the device's settings, changed by fn (this device's apply here at once)
  const save = async (fn: (s: Record<string, any>) => void) => {
    try {
      if (d.current) await flushDevice() // its own change not sent yet: into the server's copy first
      const s = await api.editDevice(d.id, !!of, fn)
      if (d.current) applyDevice(s)
      flash(d.current ? 'Сохранено' : 'Сохранено — устройство возьмёт в течение пары минут')
      onChanged()
      return true
    } catch (e) {
      fail(e)
      return false
    }
  }

  const ts = tsOf(d)
  const pls = playlistsOf(d)
  const sync = syncs(d)
  const sources = all.filter((x) => x.id !== d.id && x.settings && Object.keys(x.settings).length)
  const title = step === 'name' ? 'Имя устройства' : step === 'ts' ? 'TorrServer: ' + d.name : step === 'tv' ? 'Плейлисты ТВ: ' + d.name
    : step === 'copy' ? 'Настройки для «' + d.name + '» взять с' : step === 'unlink' ? (d.current ? 'Выйти на этом устройстве?' : 'Отвязать «' + d.name + '»?') : d.name

  return (
    <Modal settings title={title} onClose={back}>
      {step === 'main' ? (
        <div class="devw">
          <div class="muted">{[d.name !== d.auto ? d.auto : '', ago(d.seen), d.ip].filter(Boolean).join(' · ')}{d.users.length ? ' · ' + d.users.join(', ') : ''}</div>
          <div class="ucard__label">Синхронизация просмотров</div>
          <div class="ucard__chips">
            <button class={'chip' + (sync ? ' chip--on' : '')} data-f tabIndex={-1} data-autofocus onClick={() => !sync && save((x) => { x.device_sync = 'on' })}>
              Вкл — история и таймкоды в аккаунте</button>
            <button class={'chip' + (!sync ? ' chip--on' : '')} data-f tabIndex={-1} onClick={() => sync && save((x) => { x.device_sync = 'off' })}>
              Выкл — остаются на устройстве</button>
          </div>
          <div class="ucard__label">Детское устройство</div>
          <div class="ucard__chips">
            <button class={'chip' + (!d.kids ? ' chip--on' : '')} data-f tabIndex={-1} onClick={() => d.kids && kidsTo(false)}>Нет</button>
            {[0, 6, 12, 16].map((age) => (
              <button key={age} class={'chip' + (d.kids && d.age === age ? ' chip--on' : '')} data-f tabIndex={-1}
                onClick={() => !(d.kids && d.age === age) && kidsTo(true, age)}>{age}+</button>
            ))}
          </div>
          <div class="muted">{d.kids ? 'Кто бы ни вошёл здесь — только мультфильмы и семейное, фильмы до ' + (d.age ?? 12) + '+; выключить — родительский PIN'
            : 'Любой аккаунт на этом устройстве станет детским профилем: только мультфильмы и семейное'}</div>
          {kidsPin ? (
            <PinAsk hint={kidsPin.kids ? 'Поднять возрастное ограничение устройства' : 'Выключить детский режим устройства'} onClose={() => setKidsPin(null)}
              onPin={(pin) => setKids(kidsPin.kids, kidsPin.age, pin).then(() => '', (e) => String(e.message || e))} />
          ) : null}
          <div class="devw__row">
            <span class="devw__label">TorrServer</span>
            <span class="devw__value">{ts ? 'Свой: ' + ts : 'Как у пользователя (Настройки → TorrServer)'}</span>
            <Button onClick={() => setStep('ts')}>Изменить</Button>
          </div>
          <div class="devw__row">
            <span class="devw__label">ТВ</span>
            <span class="devw__value">{pls.length ? pls.map((p) => p.name + (p.on ? '' : ' (выкл)')).join(', ') : 'Своих плейлистов нет'}</span>
            <Button onClick={() => setStep('tv')}>Изменить</Button>
          </div>
          {error ? <div class="error">{error}</div> : null}
          <div class="settings__buttons">
            <Button onClick={() => setStep('name')}>Переименовать</Button>
            {sources.length ? <Button onClick={() => setStep('copy')}>Взять настройки с…</Button> : null}
            <Button onClick={() => setStep('unlink')}>{d.current ? 'Выйти здесь' : 'Отвязать'}</Button>
            <Button onClick={onClose}>Закрыть</Button>
          </div>
        </div>
      ) : null}

      {step === 'name' ? (
        <FieldsBody fields={[{ key: 'name', label: 'Имя', example: 'Например: Зида в зале, Проектор', value: d.name }]} error={error}
          onCancel={back} onSave={async (v) => {
            try {
              await api.setDevice(d.id, { name: v.name })
              onChanged()
              setStep('main')
            } catch (e) {
              fail(e)
            }
          }} />
      ) : null}

      {step === 'ts' ? (
        <FieldsBody error={error} onCancel={back}
          hint="Пусто — TorrServer пользователя (на всех его устройствах). Адрес — как его видит это устройство (дома: http://192.168.x.x:8090)"
          fields={[
            { key: 'url', label: 'Адрес', example: 'http://…:8090', value: ts },
            { key: 'user', label: 'Логин', example: 'Если есть', value: (d.settings?.device_ts?.user) || '' },
            { key: 'password', label: 'Пароль', example: 'Если есть', value: (d.settings?.device_ts?.password) || '', secret: true },
          ]}
          onSave={async (v) => {
            const url = await withScheme(v.url) // without a scheme: the one where TorrServer answers
            const old = d.settings?.device_ts || {}
            const kept = movedTS(old, { url })
            const next = { url, user: v.user.trim(), password: v.password }
            // another server with the old one's login still in the fields: cleared before anything is saved
            if (url && !moved && (next.user || next.password) && next.user === (old.user || '') && next.password === (old.password || '') && !kept.user && !kept.password) {
              setMoved(true)
              fail(new Error('Это другой TorrServer: прежний логин убран. Введите его логин или оставьте пусто и сохраните ещё раз'))
              return { user: '', password: '' }
            }
            const ok = await save((x) => { x.device_ts = movedTS(x.device_ts || {}, next) })
            if (ok) { setError(''); setMoved(false); setStep('main') }
          }} />
      ) : null}


      {step === 'tv' ? (
        <>
          <TvSettings flash={flash} list={pls} onList={(l) => { save((x) => { x.tv_playlists = l }) }} />
          <div class="settings__buttons"><Button onClick={back}>Готово</Button></div>
        </>
      ) : null}

      {step === 'copy' ? (
        <>
          {/* the server copies the device's whole document (store.ts deviceParts): say all of it, the part this window
              does not show too */}
          <div class="muted">Станет как там всё, что у устройства своё: TorrServer, плейлисты ТВ, синхронизация просмотров, картинки
            и API ключи — и то, что меняют на самом устройстве (Настройки → Интерфейс и Плеер): плеер, внешний плеер, размер
            интерфейса, анимация и фоновые картинки.</div>
          {sources.map((x) => (
            <Button key={x.id} onClick={async () => {
              try {
                const r = await api.setDevice(d.id, { copy_from: x.id })
                if (d.current && r.settings) applyDevice(r.settings)
                flash('Настройки перенесены')
                onChanged()
                setStep('main')
              } catch (e) {
                fail(e)
              }
            }}>{x.name}{x.current ? ' (это устройство)' : x.users.length ? ' · ' + x.users.join(', ') : ''}</Button>
          ))}
          {error ? <div class="error">{error}</div> : null}
          <Button onClick={back}>Отмена</Button>
        </>
      ) : null}

      {step === 'unlink' ? (
        <>
          <div class="muted">Оно спросит имя и пароль при следующем запуске{d.current ? '' : ' (дома тоже)'}. Его настройки останутся.</div>
          {error ? <div class="error">{error}</div> : null}
          <div class="settings__buttons">
            <Button primary onClick={() => unlink().catch((e) => (needsPin(e) ? setPinAsk(true) : fail(e)))}>{d.current ? 'Выйти' : 'Отвязать'}</Button>
            <Button autofocus onClick={back}>Отмена</Button>
          </div>
          {pinAsk ? (
            <PinAsk hint="Выйти из детского профиля на этом устройстве" onClose={() => setPinAsk(false)}
              onPin={(pin) => unlink(pin).then(() => '', (e) => String(e.message || e))} />
          ) : null}
        </>
      ) : null}
    </Modal>
  )
}

// FieldsBody: a few text fields and Save / Cancel, inside a window
function FieldsBody({ hint, fields, error, onSave, onCancel }: {
  hint?: string; error?: string
  fields: { key: string; label: string; example?: string; value: string; secret?: boolean }[]
  onSave: (v: Record<string, string>) => Promise<Record<string, string> | void> /* what to put into the fields instead */; onCancel: () => void
}) {
  const [v, setV] = useState<Record<string, string>>(Object.fromEntries(fields.map((f) => [f.key, f.value])))
  const go = () => onSave(v).then((x) => { if (x) setV((v) => ({ ...v, ...x })) })
  return (
    <>
      {fields.map((f, i) => {
        const props = {
          class: 'search__input settings__input', 'data-f': true, 'data-autofocus': i === 0 ? '' : undefined, placeholder: f.example, value: v[f.key],
          onInput: (e: Event) => setV({ ...v, [f.key]: (e.target as HTMLInputElement).value }),
          onKeyDown: (e: KeyboardEvent) => { if (e.key === 'Enter') go() },
        }
        return (
          <Field key={f.key} label={f.label}>
            {f.secret ? <SecretInput {...props} /> : <input {...props} spellcheck={false} autocomplete="off" type="text" />}
          </Field>
        )
      })}
      {hint ? <div class="muted">{hint}</div> : null}
      {error ? <div class="error">{error}</div> : null}
      <div class="settings__buttons">
        <Button primary onClick={go}>Сохранить</Button>
        <Button onClick={onCancel}>Отмена</Button>
      </div>
    </>
  )
}
