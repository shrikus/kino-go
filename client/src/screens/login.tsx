// The login. The first visit (from the home network) sets the admin's password and whether guests may come in; later
// a device logs in with a name and a password — once: the server keeps the session for good, and the device
// remembers every user who logged in on it (switching between them asks for no password: Settings → Пользователи →
// «Сменить пользователя»). A guest comes in with a button when an admin allowed it. Beside the form: a QR code to log
// in from a phone (no password typed with a remote). With the Telegram bot set up (modules/telegram): «Войти через
// Telegram» — a known Telegram logs in at once, a new one becomes a request an admin lets in.
import { useEffect, useState } from 'preact/hooks'
import { api, needsPin, type AuthState } from '../api'
import { Button, PinAsk, SecretInput } from '../ui/parts'
import { PairShow } from '../ui/pair'
import { TgWait } from '../ui/telegram'
import { BrandLogo } from '../brand'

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
  const [tgOpen, setTgOpen] = useState(false)
  useEffect(() => {
    if (!state.setup) api.tgState().then((x) => setTg(x.on), () => setTg(false))
  }, [])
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
        <div class="login__box">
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
              <button class={'login__check' + (guest ? ' on' : '')} data-f tabIndex={-1} onClick={() => setGuest(!guest)}>
                <span class="login__box-mark">{guest ? '✓' : ''}</span>
                <span>Гостевой вход — без пароля, только публичные трекеры</span>
              </button>
              {error ? <div class="error">{error}</div> : null}
              <Button primary onClick={submit}>{busy ? '…' : 'Готово'}</Button>
            </>
          ) : (
            <>
              <h1 class="login__title">Вход</h1>
              {field('Имя', name, setName, 'text', true)}
              {field('Пароль', pw, setPw, 'password')}
              {error ? <div class="error">{error}</div> : null}
              <Button primary onClick={submit}>{busy ? '…' : 'Войти'}</Button>
              {state.guest ? <Button onClick={guestIn}>Войти гостем</Button> : null}
              {tg ? <Button onClick={() => setTgOpen(true)}>Войти через Telegram</Button> : null}
              {tgOpen ? (
                <TgWait title="Вход через Telegram" start={api.tgLoginStart} poll={api.tgLoginPoll}
                  onOk={onDone} onClose={() => setTgOpen(false)} />
              ) : null}
              {pinFor ? (
                <PinAsk hint="Выйти из детского профиля и войти гостем" onClose={() => setPinFor(false)}
                  onPin={(pin) => api.authGuest(pin).then(() => { onDone(); return '' }, (e) => String(e.message || e))} />
              ) : null}
            </>
          )}
        </div>
        {!setup ? <div class="login__pair"><PairShow onDone={onDone} /></div> : null}
      </div>
    </main>
  )
}
