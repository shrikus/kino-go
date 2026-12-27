// «Как начать смотреть»: what a newcomer without a TorrServer sees, in plain words, instead of «TorrServer не задан» —
// the server's own for rent (its free day starts right here, the Telegram it asks for is linked on the way) or one's
// own. Opened by the player (a film started with no TorrServer), Settings' red line and the top bar's dot; the free
// day's button alone is also in «Тарифы» (offer.tsx).
import { useEffect, useState } from 'preact/hooks'
import { api, type AuthState, type RentMe, type RentOffer } from '../api'
import { useHealth } from '../health'
import { enterModal } from '../nav'
import { inBrowser } from '../platform'
import { go, openSettings } from '../router'
import { tryState, type Try } from '../start'
import { reset } from '../torr'
import { Button, Modal } from '../ui/parts'
import { TgWait } from '../ui/telegram'

const opened = new EventTarget()
// openStart: the window over whatever is on the screen (StartHost shows it). From Settings → TorrServer itself: address
// asks for one's own right there (the window's button would lead to the same page), closed reads the page again
interface From { address?: () => void; closed?: () => void }
let from: From = {}
export const openStart = (f: From = {}) => {
  from = f
  opened.dispatchEvent(new Event('open'))
}

// a guest sent to log in from here: the window comes back by itself after the login (an hour at most)
const BACK = 'kg_start_back'
const comeBack = () => { try { localStorage.setItem(BACK, String(Date.now())) } catch { /* they find it again */ } }
function cameBack(): boolean {
  try {
    const at = Number(localStorage.getItem(BACK) || 0)
    localStorage.removeItem(BACK)
    return Date.now() - at < 3600e3
  } catch {
    return false
  }
}

export function StartHost({ user }: { user?: AuthState['user'] }) {
  const [open, setOpen] = useState(false)
  const [back, setBack] = useState(() => !!user && !user.guest && cameBack())
  const health = useHealth()
  useEffect(() => {
    const show = () => setOpen(true)
    opened.addEventListener('open', show)
    return () => opened.removeEventListener('open', show)
  }, [])
  useEffect(() => {
    if (!back || !health.ts) return
    setBack(false)
    if (health.ts === 'none') openStart()
  }, [back, health.ts])
  return open ? <Start address={from.address} onClose={() => { setOpen(false); if (from.closed) from.closed() }} /> : null
}

export interface Ways { offer: RentOffer | null; me: RentMe | null; user?: AuthState['user']; state: Try }
// useWays: asked when a window opens (null: not known yet)
export function useWays(): Ways | null {
  const [ways, setWays] = useState<Ways | null>(null)
  useEffect(() => {
    let gone = false
    Promise.all([api.rentOffer().catch(() => null), api.auth().catch(() => null)]).then(async ([offer, auth]) => {
      const user = (auth && auth.authed && auth.user) || undefined
      const me = offer && offer.on && user && !user.guest ? await api.rentMe().catch(() => null) : null
      if (!gone) setWays({ offer, me, user, state: tryState(offer, me, user) })
    })
    return () => { gone = true }
  }, [])
  return ways
}

// TryButton: the free day in one press — a guest goes to the login, a user with no Telegram links it on the way
export function TryButton({ ways, onDone, onLogin }: { ways: Ways; onDone: () => void; onLogin?: () => void }) {
  const [busy, setBusy] = useState(false)
  const [linking, setLinking] = useState(false)
  const [error, setError] = useState('')
  const period = (ways.offer && ways.offer.try) || ''
  const fail = (e: unknown) => setError(String((e as Error).message || e))
  if (ways.state === 'login') {
    if (!period) return null
    const login = () => {
      comeBack()
      if (!ways.user) return onLogin && onLogin()
      api.authLogout().then(() => location.reload(), fail)
    }
    return (
      <>
        <div class="muted">{ways.user ? 'Сейчас вы зашли гостем, а бесплатный доступ включается в своём аккаунте.' : 'Бесплатный доступ включается в своём аккаунте.'} Войдите
          через Telegram — дальше покажем, что нажать.</div>
        <Button primary autofocus onClick={login}>Войти и попробовать</Button>
        {error ? <div class="error">{error}</div> : null}
      </>
    )
  }
  if (ways.state !== 'try') return null
  const start = async () => {
    if (busy) return
    setBusy(true)
    setError('')
    try {
      // one free day per Telegram: it is linked first
      const tg = await api.tgMe()
      if (!tg.linked) return setLinking(true)
      await api.rentTry()
      reset()
      onDone()
    } catch (e) {
      fail(e)
    } finally {
      setBusy(false)
    }
  }
  return (
    <>
      <Button primary autofocus onClick={start}>{busy ? 'Включаю…' : 'Попробовать бесплатно — ' + period}</Button>
      <div class="muted">Платить и вводить карту не нужно. Если Telegram ещё не привязан, попросим привязать: бесплатный доступ даётся один раз.</div>
      {error ? <div class="error">{error}</div> : null}
      {linking ? <TgWait title="Привязать Telegram" start={() => api.tgLinkStart()} poll={api.tgLinkPoll}
        onOk={() => { setLinking(false); start() }} onClose={() => setLinking(false)} /> : null}
    </>
  )
}

// Start: the window. onReady: a TorrServer is there now (the player starts the film again); else it only closes
export function Start({ onClose, onReady, address }: { onClose: () => void; onReady?: () => void; address?: () => void }) {
  const ways = useWays()
  const [done, setDone] = useState(false)
  // the same window with another button: the remote's focus goes to it (after the Telegram window gave its own back)
  useEffect(() => {
    if (!done) return
    const t = setTimeout(() => { const m = document.querySelectorAll<HTMLElement>('.modal'); if (m.length) enterModal(m[m.length - 1]) }, 50)
    return () => clearTimeout(t)
  }, [done])
  const to = (f: () => void) => () => { onClose(); setTimeout(f, 0) } // the window first: Back must not meet it
  // address: its window after this one has given the focus back, else the remote would stay under it
  if (done) {
    return (
      <Modal title="Готово, можно смотреть" onClose={onReady || onClose}>
        <div>Бесплатный доступ включён на всех ваших устройствах. {onReady ? '' : 'Откройте любой фильм и нажмите «Смотреть».'}</div>
        <div class="settings__buttons"><Button primary autofocus onClick={onReady || onClose}>{onReady ? 'Смотреть' : 'Понятно'}</Button></div>
      </Modal>
    )
  }
  if (!ways) return null // the window comes with its buttons: the remote's focus is given once, as it opens
  const { offer, me, state, user } = ways
  const ours = state !== 'no'
  const plan = offer && offer.plans && offer.plans[0]
  const price = (plan ? plan.price + ' за ' + plan.period : (offer && offer.price) || '').replace(/ за 1 месяц$/, ' в месяц')
  const rent = to(() => openSettings('torrserver'))
  return (
    <Modal title="Как начать смотреть" onClose={onClose}>
      <div class="start__text">Здесь вы выбираете фильм, а показывает его TorrServer — программа, которая превращает раздачу в видео.
        {ours ? ' Без неё не посмотреть. Есть два варианта:' : ' Подключить её нужно один раз.'}</div>
      <div class="offer-plans">
        {ours ? (
          <section class="offer-plan">
            <h3>Наш готовый</h3>
            <div class="start__text">Ничего ставить не нужно: включили — и смотрите на телевизоре, телефоне и компьютере.</div>
            <div class="start__price">{(offer!.try && (state === 'try' || state === 'login') ? offer!.try + ' бесплатно, потом ' : '') + price}</div>
            {state === 'full' ? <div class="muted">{me!.sale!.full}</div>
              : state === 'active' ? <><div class="muted">{me!.use ? 'Уже включён у вас.' : 'Уже есть у вас, но выключен.'}</div><Button primary autofocus onClick={rent}>Открыть настройки</Button></>
              : state === 'used' ? <Button primary autofocus onClick={rent}>{me!.until ? 'Продлить' : 'Купить'}</Button>
              : <TryButton ways={ways} onDone={() => setDone(true)} />}
          </section>
        ) : null}
        <section class="offer-plan">
          <h3>Свой, бесплатно</h3>
          <div class="start__text">Программу нужно один раз поставить на приставку, компьютер или домашний сервер. Подойдёт, если вы немного разбираетесь в технике.</div>
          {user && user.kids ? <div class="muted">Попросите взрослых помочь.</div> : (
            <>
              {inBrowser ? <Button autofocus={!ours} onClick={to(() => go({ name: 'guide', at: 'torrserver' }))}>Инструкция по шагам</Button>
                : <div class="muted">Инструкция: откройте на телефоне {location.host}/apps</div>}
              <Button autofocus={!ours && !inBrowser} onClick={address ? () => { onClose(); setTimeout(address, 50) } : rent}>Уже поставили — указать адрес</Button>
            </>
          )}
        </section>
      </div>
      <div class="settings__buttons"><Button onClick={onClose}>Закрыть</Button></div>
    </Modal>
  )
}
