// Telegram (modules/telegram): a one-time link to the server's bot, shown as a QR code (a TV: scan it with the phone)
// and a button (a computer or a phone's browser: Telegram opens; not on a TV or in our apps), while the device asks the server how it goes. Used by the
// login («Войти через Telegram») and by Settings → Telegram (linking one's own Telegram).
import { useEffect, useState } from 'preact/hooks'
import { needsPin, type TgCode, type TgState } from '../api'
import { Button, Modal, PinAsk } from './parts'
import { QR } from './qr'
import { isTV } from '../platform'
import { framed } from '../shell'

// noOpen: no «Открыть Telegram» here — a TV or a box (the Tizen app, the Android app, the TV look): the link would
// open a browser on the screen, not Telegram; the QR code for the phone is the way there
const noOpen = isTV || framed || !!(window as any).AndroidJS

const texts: Record<TgState, string> = {
  wait: 'Откройте ссылку в Telegram и нажмите «Запустить» (Start).',
  pending: 'Заявка отправлена: ждём, когда администратор её одобрит. Окно можно не закрывать — вход случится сам.',
  ok: 'Готово.',
  rejected: 'Администратор отклонил заявку.',
  taken: 'Этот Telegram уже привязан к другому пользователю.',
  gone: 'Ссылка устарела.',
}

// TgWait: the modal; start asks for a link (pin: the parents' PIN, when a children's profile is on), poll reads its
// state, onOk is called once it is "ok"
export function TgWait({ title, start, poll, onOk, onClose }: {
  title: string
  start: (pin?: string) => Promise<TgCode>
  poll: (token: string) => Promise<{ state: TgState }>
  onOk: () => void
  onClose: () => void
}) {
  const [code, setCode] = useState<TgCode | null>(null)
  const [state, setState] = useState<TgState>('wait')
  const [error, setError] = useState('')
  const [round, setRound] = useState(0)
  const [pin, setPin] = useState('')
  const [locked, setLocked] = useState(false)
  useEffect(() => {
    let gone = false
    let timer = 0
    setError('')
    setCode(null)
    setState('wait')
    start(pin || undefined).then((x) => {
      if (gone) return
      setCode(x)
      const tick = async () => {
        if (gone) return
        try {
          const r = await poll(x.token)
          if (gone) return
          setState(r.state)
          if (r.state === 'ok') return onOk()
          if (r.state !== 'wait' && r.state !== 'pending') return // the end: a button below starts again
        } catch { /* the next poll */ }
        timer = window.setTimeout(tick, 2000)
      }
      timer = window.setTimeout(tick, 2000)
    }, (e) => {
      if (gone) return
      if (needsPin(e)) setLocked(true)
      else setError(String(e.message || e))
    })
    return () => { gone = true; clearTimeout(timer) }
  }, [round, pin])
  if (locked) {
    return (
      <PinAsk hint="Выйти из детского профиля: войти через Telegram" onClose={onClose}
        onPin={(v) => start(v).then(() => { setLocked(false); setPin(v); return '' }, (e) => String(e.message || e))} />
    )
  }
  const over = state !== 'wait' && state !== 'pending'
  return (
    <Modal settings title={title} onClose={onClose}>
      {error ? <div class="error">{error}</div> : !code ? <div class="muted">…</div> : (
        <div class="tg">
          {!over ? <QR text={code.url} size={220} /> : null}
          <div class="tg__text">
            <div class={over && state !== 'ok' ? 'error' : 'muted'}>{texts[state]}</div>
            {!over ? <div class="muted">{noOpen ? 'Наведите' : 'На телевизоре — наведите'} камеру телефона на код. Ссылка работает 10 минут и один раз.</div> : null}
          </div>
        </div>
      )}
      <div class="settings__buttons">
        {code && !over && !noOpen ? <Button primary onClick={() => window.open(code.url, '_blank', 'noopener')}>Открыть Telegram</Button> : null}
        {over || error ? <Button primary onClick={() => setRound((n) => n + 1)}>Ещё раз</Button> : null}
        <Button onClick={onClose}>Закрыть</Button>
      </div>
    </Modal>
  )
}
