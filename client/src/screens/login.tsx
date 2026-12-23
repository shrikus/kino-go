// The login. The first visit (from the home network) sets the admin's password and whether guests may come in; later
// a device logs in with a name and a password — once: the server keeps the session for good, and the device
// remembers every user who logged in on it (switching between them asks for no password: Settings → Профиль →
// «Сменить пользователя»). A guest comes in with a button when an admin allowed it. Beside the form: a QR code to log
// in from a phone (no password typed with a remote). With the Telegram bot set up (modules/telegram): «Войти через
// Telegram» — a known Telegram logs in at once, a new one becomes a request an admin lets in.
import { useEffect, useRef, useState } from 'preact/hooks'
import { api, needsPin, type AuthState, type RentOffer } from '../api'
import { Button, PinAsk, SecretInput, Toggle } from '../ui/parts'
import { PairShow } from '../ui/pair'
import { TgWait } from '../ui/telegram'
import { BrandLogo } from '../brand'
import { focus, focused } from '../nav'
import { inBrowser, isTV } from '../platform'

// Offer: what is sold here, to anybody who opens the site: the plans with what each gives, the papers, the support
function Offer({ rent }: { rent: RentOffer }) {
  return (
    <>
      {rent.plans ? (
        <section class="offer" aria-label="Тарифы">
          <h2 class="offer__title">Тарифы: аренда TorrServer</h2>
          <p class="offer__lead">Личный доступ к готовому серверу для просмотра видео из торрентов: ставить и настраивать ничего не нужно.
            {rent.try ? ' Можно попробовать бесплатно: ' + rent.try + ', один раз.' : ''} <a href="/rent">Подробнее</a></p>
          <div class="offer__plans">
            {rent.plans.map((p) => (
              <div class="offer__plan" key={p.days}>
                <h3>TorrServer на {p.period}</h3>
                <b>{p.price}</b>
                <ul>
                  <li>доступ к серверу на {p.period}, свой логин и пароль</li>
                  <li>до {p.streams} видео одновременно</li>
                  <li>до {p.ips} мест одновременно</li>
                  <li>включается сам сразу после оплаты на всех ваших устройствах</li>
                  <li>помощь поддержки, без автоматического продления</li>
                </ul>
                <a class="offer__buy" href={'/rent/pay?days=' + p.days}>Оплатить {p.price}</a>
              </div>
            ))}
          </div>
        </section>
      ) : null}
      <footer class="login__docs">
        <a href="/rent">Аренда TorrServer</a>
        <a href="/rent/terms" target="_blank" rel="noopener">Пользовательское соглашение</a>
        <a href="/rent/privacy" target="_blank" rel="noopener">Политика конфиденциальности</a>
        {rent.bot ? <a href={'https://t.me/' + rent.bot + '?start=support'} target="_blank" rel="noopener">Поддержка: @{rent.bot}</a> : <a href="/rent#support">Поддержка</a>}
        {rent.word ? <span>{rent.word}</span> : null}
      </footer>
    </>
  )
}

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
  const [auto, setAuto] = useState(false) // …and lets new people in without an admin
  const [tgOpen, setTgOpen] = useState(false)
  const [rent, setRent] = useState<RentOffer | null>(null) // TorrServer is for rent here: its page and papers are open to anybody
  useEffect(() => { if (inBrowser) api.rentOffer().then((x) => { if (x.on) setRent(x) }, () => {}) }, [])
  const box = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (!state.setup) api.tgState().then((x) => { setTg(x.on); setAuto(!!x.auto) }, () => setTg(false))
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
    if (setup && pw !== pw2) return setError('Пароли не совпадают')
    run(() => (setup ? api.authSetup(name.trim(), pw, guest) : api.authLogin(name.trim(), pw)))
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
    <main class="screen active">
      <div class="login">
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
          ) : (
            <>
              <h1 class="login__title">Вход</h1>
              {/* first, above the fields: with a remote, Down onto the password opens the on-screen keyboard */}
              {tg ? <Button primary autofocus onClick={() => setTgOpen(true)}>Войти через Telegram</Button> : null}
              {tg ? <div class="login__hint muted">Нет аккаунта? {auto ? 'Войдите через Telegram, и он появится сам.' : 'Войдите через Telegram — администратор одобрит заявку, и аккаунт появится сам.'}</div> : null}
              {tg ? <div class="login__or muted">или по паролю</div> : null}
              {field('Имя', name, setName, 'text', !tg)}
              {field('Пароль', pw, setPw, 'password')}
              {error ? <div class="error">{error}</div> : null}
              <Button primary={!tg} onClick={submit}>{busy ? '…' : 'Войти'}</Button>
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
        {!setup && rent ? <Offer rent={rent} /> : null}
      </div>
    </main>
  )
}
