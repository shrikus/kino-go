// Pairing: a device logs in from another one, without a password. PairShow is the new device's side (the login
// screen): a QR code and a code, waiting; PairConfirm is the other side (a phone that scanned the QR, or Settings →
// Пользователи → «Подключить по коду»): it confirms the code and picks whose settings the new device takes.
import { useEffect, useRef, useState } from 'preact/hooks'
import { api, ApiError, needsPin, type AuthState, type DeviceInfo } from '../api'
import { Button, Modal, PinAsk } from './parts'
import { QR } from './qr'
import { brand } from '../brand'

const spaced = (code: string) => code.slice(0, 3) + ' ' + code.slice(3)
const kindName: Record<string, string> = { tv: 'Телевизор / приставка', phone: 'Телефон', tablet: 'Планшет', computer: 'Компьютер' }

// PairShow: the QR and the code; onDone when another device confirmed (this one is logged in then)
export function PairShow({ onDone }: { onDone: () => void }) {
  const [p, setP] = useState<{ code: string; token: string; expires: number } | null>(null)
  const [error, setError] = useState('')
  const [round, setRound] = useState(0)
  // a children's profile on this device: a code (another user's login) takes the parents' PIN
  const [pin, setPin] = useState('')
  const [locked, setLocked] = useState(false)
  const [asking, setAsking] = useState(false)
  // the code the PIN's own request got: used as it is, not asked for a second time
  const given = useRef<{ code: string; token: string; expires: number } | null>(null)
  useEffect(() => {
    let gone = false
    let timer = 0
    let renew = 0
    setError('')
    const got = given.current
    given.current = null
    ;(got ? Promise.resolve(got) : api.pairStart(pin || undefined)).then((x) => {
      if (gone) return
      setP(x)
      const poll = async () => {
        if (gone) return
        try {
          const r = await api.pairPoll(x.token)
          if (r.state === 'ok') return onDone()
          if (r.state === 'gone') return setRound((n) => n + 1) // expired: a new code
        } catch { /* the next poll */ }
        timer = window.setTimeout(poll, 2000)
      }
      timer = window.setTimeout(poll, 2000)
      // a code lives 10 minutes: a new one a little before
      renew = window.setTimeout(() => { if (!gone) setRound((n) => n + 1) }, Math.max(60_000, (x.expires * 1000 - Date.now()) - 30_000))
    }, (e) => {
      if (gone) return
      if (needsPin(e)) setLocked(true)
      else {
        setError(String(e.message || e))
        // too many tries from this address (someone at home mistyped a password): a TV on the login screen asks
        // again in a minute by itself, nobody has to reload it
        if (e instanceof ApiError && e.status === 429) renew = window.setTimeout(() => { if (!gone) { setError(''); setRound((n) => n + 1) } }, 60_000)
      }
    })
    return () => { gone = true; clearTimeout(timer); clearTimeout(renew) }
  }, [round, pin])
  if (locked) {
    return (
      <div class="pair">
        <div class="pair__text">
          <div class="pair__title">Войти с телефона</div>
          <div class="muted">Здесь детский профиль: код для входа — с родительским PIN.</div>
          <Button onClick={() => setAsking(true)}>Ввести PIN</Button>
        </div>
        {asking ? (
          <PinAsk hint="Выйти из детского профиля: войти с телефона" onClose={() => setAsking(false)}
            onPin={(v) => api.pairStart(v).then((x) => {
              given.current = x; setLocked(false); setPin(v); setRound((n) => n + 1); return ''
            }, (e) => String(e.message || e))} />
        ) : null}
      </div>
    )
  }
  if (error) return <div class="muted">{error}</div> // no alarm: the form beside it works
  if (!p) return null
  const link = location.origin + '/?pair=' + p.code
  return (
    <div class="pair">
      <QR text={link} size={260} />
      <div class="pair__text">
        <div class="pair__title">Войти с телефона</div>
        <div class="muted">Наведите камеру телефона, где вы уже вошли в {brand().name}, или введите код там: Настройки → Профиль → Мои устройства →
          «Подключить по коду».</div>
        <div class="pair__code">{spaced(p.code)}</div>
      </div>
    </div>
  )
}

// PairConfirm: confirm a code (given, or typed here) and choose whose settings the new device gets
export function PairConfirm({ code: given, as: asGiven, onClose }: { code?: string; as?: string; onClose: (ok: boolean) => void }) {
  const [code, setCode] = useState(given || '')
  const [devices, setDevices] = useState<DeviceInfo[]>([])
  const [from, setFrom] = useState('')
  // an admin may log the device in as somebody else (a parent's new box)
  const [me, setMe] = useState<AuthState['user'] | null>(null)
  const [users, setUsers] = useState<string[]>([])
  const [as, setAs] = useState(asGiven || '')
  // what asks: its name, kind, address — a code someone else's device shows would say so here
  const [asker, setAsker] = useState<{ auto: string; kind: string; ip: string; age: number } | null>(null)
  const digits = code.replace(/\D/g, '')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  // what asks, for the code as typed now: an answer for a code typed before is dropped (the device it names would
  // not be the one confirmed)
  useEffect(() => {
    let alive = true
    setAsker(null)
    setError('')
    if (digits.length !== 6) return
    api.pairInfo(digits).then((x) => { if (alive) setAsker(x) }, (e) => { if (alive) setError(String(e.message || e)) })
    return () => { alive = false }
  }, [digits])
  useEffect(() => {
    api.auth().then((a) => {
      setMe(a.user || null)
      const admin = !!(a.user && a.user.admin)
      if (admin) api.users().then((u) => setUsers(u.users.map((x) => x.name)), () => {})
      api.devices(admin).then((l) => setDevices(l.filter((d) => d.settings && Object.keys(d.settings).length)), () => {})
    }, () => {})
  }, [])
  const go = async () => {
    if (busy) return
    setBusy(true)
    setError('')
    try {
      await api.pairConfirm(code, from, as)
      onClose(true)
    } catch (e) {
      setError(String((e as Error).message || e))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal settings title="Подключить устройство" onClose={() => onClose(false)}>
      {given ? <div class="pair__code">{spaced(given)}</div> : (
        <input class="search__input settings__input" data-f data-autofocus inputMode="numeric" placeholder="Код с экрана устройства"
          value={code} onInput={(e) => setCode((e.target as HTMLInputElement).value)}
          onKeyDown={(e) => { if (e.key === 'Enter') go() }} />
      )}
      {asker ? (
        <div class="pair__asker">
          <div class="pair__asker-name">{kindName[asker.kind] || 'Устройство'}: {asker.auto}</div>
          <div class="muted">адрес {asker.ip} · код запрошен {asker.age < 60 ? asker.age + ' с' : Math.round(asker.age / 60) + ' мин'} назад</div>
          <div class="muted">Это ваше устройство? Если код прислал кто-то другой — не подтверждайте.</div>
        </div>
      ) : null}
      {users.length > 1 ? (
        <>
          <div class="ucard__label">Войдёт как</div>
          <div class="ucard__chips">
            {users.map((u) => (
              <button key={u} class={'chip' + ((as || (me && me.name)) === u ? ' chip--on' : '')} data-f tabIndex={-1} onClick={() => setAs(u)}>{u}</button>
            ))}
          </div>
        </>
      ) : <div class="muted">Устройство войдёт под вашим именем.</div>}
      <div class="ucard__label">Настройки (TorrServer, плейлисты ТВ, плеер) взять с</div>
      <div class="ucard__chips">
        <button class={'chip' + (from === '' ? ' chip--on' : '')} data-f tabIndex={-1} onClick={() => setFrom('')}>Не переносить</button>
        {devices.map((d) => (
          <button key={d.id} class={'chip' + (from === d.id ? ' chip--on' : '')} data-f tabIndex={-1} onClick={() => setFrom(d.id)}>
            {d.name}{d.current ? ' (это)' : d.users.length && me && !d.users.includes(me.name) ? ' · ' + d.users.join(', ') : ''}
          </button>
        ))}
      </div>
      {error ? <div class="error">{error}</div> : null}
      <div class="settings__buttons">
        <Button primary autofocus={!!given} onClick={go}>{busy ? '…' : 'Подключить'}</Button>
        <Button onClick={() => onClose(false)}>Отмена</Button>
      </div>
    </Modal>
  )
}
