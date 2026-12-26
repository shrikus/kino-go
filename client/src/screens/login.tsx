// The login. The first visit (from the home network) sets the admin's password and whether guests may come in; later
// a device logs in with a name and a password — once: the server keeps the session for good, and the device
// remembers every user who logged in on it (switching between them asks for no password: Settings → Профиль →
// «Сменить пользователя»). A guest comes in with a button when an admin allowed it. Beside the form: a QR code to log
// in from a phone (no password typed with a remote). With the Telegram bot set up (modules/telegram): «Войти через
// Telegram» — a known Telegram logs in at once, a new one becomes a request an admin lets in.
import { useEffect, useRef, useState } from 'preact/hooks'
import { api, needsPin, type AuthState } from '../api'
import { Button, PinAsk, SecretInput, Toggle } from '../ui/parts'
import { PairShow } from '../ui/pair'
import { TgWait } from '../ui/telegram'
import { BrandLogo } from '../brand'
import { focus, focused } from '../nav'
import { inBrowser, isTV } from '../platform'
import { OfferBar, Papers, useOffer } from './offer'

export function Login({ state, onDone }: { state: AuthState; onDone: () => void }) {
  const [pinFor, setPinFor] = useState(false) // a guest from a children's profile: the parents' PIN first
  const guestIn = async () => {
    setError('')
    try {
      await api.authGuest()
      onDone()
    } catch (e) {
      if (needsPin(e)) setPinFor(true)
      else setError(String((e as Error).message || e))
    }
  }
  const [tg, setTg] = useState(false) // the server's bot is on
  const [down, setDown] = useState(false) // …was, and Telegram takes it no more: said instead of the button
  const [auto, setAuto] = useState(false) // …and lets new people in without an admin
  const [tgOpen, setTgOpen] = useState(false)
  const rent = useOffer(!state.setup) // TorrServer is for rent here: the prices and papers are open to anybody
  const box = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (!state.setup) api.tgState().then((x) => { setTg(x.on); setAuto(!!x.auto); setDown(!!x.down) }, () => setTg(false))
  }, [])
  // the bot's answer comes after the screen took its focus (the name): on a TV the Telegram button takes it, unless
  // the viewer has moved on already (a computer keeps the name, to type in)
  useEffect(() => {
    if (!tg || !isTV || !box.current) return
    const first = box.current.querySelector<HTMLElement>('.login__input')
    const cur = focused()
    if (!cur || cur === first) focus(box.current.querySelector<HTMLElement>('[data-autofocus]'))
  }, [tg])
  const [name, setName] = useState(state.setup ? 'admin' : '')
  const [pw, setPw] = useState('')
  const [pw2, setPw2] = useState('')
  const [guest, setGuest] = useState(false)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const setup = state.setup
  const [signing, setSigning] = useState(false) // making an account of one's own (an admin switched it on)
  const sign = (on: boolean) => {
    setSigning(on); setError(''); setPw(''); setPw2('')
    // the button pressed is gone: a remote's focus goes to the form's first field
    setTimeout(() => { if (box.current) focus(box.current.querySelector<HTMLElement>('.login__input')) }, 0)
  }

  const run = async (fn: () => Promise<unknown>) => {
    if (busy) return
    setBusy(true)
    setError('')
    try {
      await fn()
      onDone()
    } catch (e) {
      setError(String((e as Error).message || e))
    } finally {
      setBusy(false)
    }
  }
  const submit = () => {
    if ((setup || signing) && pw !== pw2) return setError('Пароли не совпадают')
    run(() => signing ? api.authSignup(name.trim(), pw) : (setup ? api.authSetup(name.trim(), pw, guest) : api.authLogin(name.trim(), pw)))
  }
  const enter = (e: KeyboardEvent) => { if (e.key === 'Enter') submit() }
  const field = (placeholder: string, value: string, set: (v: string) => void, type: 'text' | 'password' = 'text', autofocus = false) => (
    type === 'password'
      ? <SecretInput class="search__input login__input" data-f data-autofocus={autofocus || undefined} placeholder={placeholder}
          value={value} onInput={(e) => set((e.target as HTMLInputElement).value)} onKeyDown={enter} />
      : <input class="search__input login__input" type="text" data-f data-autofocus={autofocus || undefined} placeholder={placeholder}
          value={value} spellcheck={false} autocomplete="off" onInput={(e) => set((e.target as HTMLInputElement).value)} onKeyDown={enter} />
  )

  return (
    <main class="screen screen--out active">
      <div class={'login' + (rent?.on ? ' login--rent' : '')}>
        {rent?.on ? <OfferBar rent={rent} onLogin={tg ? () => setTgOpen(true) : undefined} /> : null}
        <div class="login__box" ref={box}>
          <BrandLogo />
          {setup && !state.setup_allowed ? (
            <>
              <h1 class="login__title">KinoGo ещё не настроен</h1>
              <div class="muted">Откройте его из домашней сети и задайте пароль администратора — тогда здесь можно будет войти.</div>
            </>
          ) : setup ? (
            <>
              <h1 class="login__title">Администратор</h1>
              <div class="muted">Им входят и управляют пользователями. Дома устройства пускаются без пароля.</div>
              {field('Имя', name, setName)}
              {field('Пароль (от 6 символов)', pw, setPw, 'password', true)}
              {field('Ещё раз', pw2, setPw2, 'password')}
              <Toggle name="Гостевой вход" descr="Без пароля, только публичные трекеры" on={guest} onClick={() => setGuest(!guest)} />
              {error ? <div class="error">{error}</div> : null}
              <Button primary onClick={submit}>{busy ? '…' : 'Готово'}</Button>
            </>
          ) : signing ? (
            <>
              <h1 class="login__title">Новый аккаунт</h1>
              {field('Имя: буквы и цифры, без пробелов', name, setName, 'text', true)}
              {field('Пароль (от 8 символов)', pw, setPw, 'password')}
              {field('Пароль ещё раз', pw2, setPw2, 'password')}
              {error ? <div class="error">{error}</div> : null}
              <Button primary onClick={submit}>{busy ? '…' : 'Создать аккаунт'}</Button>
              <Button onClick={() => sign(false)}>Назад</Button>
              <div class="login__hint muted">Запомните пароль: восстановить его сможет только администратор. Telegram можно привязать позже: «Настройки» → «Telegram».</div>
              <div class="login__hint muted">Уже входили через Telegram? Новый аккаунт будет отдельным, без вашей истории и закладок.</div>
            </>
          ) : (
            <>
              <h1 class="login__title">Вход</h1>
              {/* first, above the fields: with a remote, Down onto the password opens the on-screen keyboard */}
              {tg ? <Button primary autofocus onClick={() => setTgOpen(true)}>Войти через Telegram</Button> : null}
              {tg ? <div class="login__hint muted">Нет аккаунта? {auto ? 'Войдите через Telegram, и он появится сам.' : 'Войдите через Telegram — администратор одобрит заявку, и аккаунт появится сам.'}</div> : null}
              {tg ? <div class="login__or muted">или по паролю</div> : null}
              {down ? <div class="login__hint muted">Вход через Telegram временно не работает. Войдите по паролю{state.guest ? ' или гостем' : ''}{state.signup ? (state.guest ? ', ' : ' ') + 'либо создайте аккаунт' : ''}.</div> : null}
              {field('Имя', name, setName, 'text', !tg)}
              {field('Пароль', pw, setPw, 'password')}
              {error ? <div class="error">{error}</div> : null}
              <Button primary={!tg} onClick={submit}>{busy ? '…' : 'Войти'}</Button>
              {state.signup ? <Button onClick={() => sign(true)}>Создать аккаунт</Button> : null}
              {state.guest ? <Button onClick={guestIn}>Войти гостем</Button> : null}
              {tgOpen ? (
                <TgWait title="Вход через Telegram" start={api.tgLoginStart} poll={api.tgLoginPoll}
                  onOk={onDone} onClose={() => setTgOpen(false)} />
              ) : null}
              {pinFor ? (
                <PinAsk hint="Выйти из детского профиля и войти гостем" onClose={() => setPinFor(false)}
                  onPin={(pin) => api.authGuest(pin).then(() => { onDone(); return '' }, (e) => String(e.message || e))} />
              ) : null}
              {inBrowser ? <a class="login__apps" href="/apps">Как поставить приложение на телевизор</a> : null}
            </>
          )}
        </div>
        {!setup ? <div class="login__pair"><PairShow onDone={onDone} /></div> : null}
        {rent?.on ? <Papers rent={rent} /> : null}
      </div>
    </main>
  )
}
