// Telegram (modules/telegram): a one-time link to the server's bot, shown as a QR code (a TV: scan it with the phone)
// and a button (a computer or a phone's browser: Telegram opens; not on a TV or in our apps), while the device asks the server how it goes. The
// screen shows a check code: the bot repeats it in its question, and only the person's «Да, это я» there lets the
// device in (a link sent to somebody else logs nobody in). Used by the
// login («Войти через Telegram») and by Settings → Telegram (linking one's own Telegram).
import { useEffect, useRef, useState } from 'preact/hooks'
import { needsPin, type TgCode, type TgState } from '../api'
import { Button, Modal, PinAsk } from './parts'
import { QR } from './qr'
import { isTV } from '../platform'
import { framed } from '../shell'

// noOpen: no «Открыть Telegram» here — a TV or a box (the Tizen app, the Android app, the TV look): the link would
// open a browser on the screen, not Telegram; the QR code for the phone is the way there
export const noOpen = isTV || framed || !!(window as any).AndroidJS

const texts: Record<TgState, string> = {
  wait: 'Откроется чат с ботом. Внизу чата нажмите кнопку «Запустить» (Start): без этого вход не начнётся. Писать боту ничего не нужно.',
  pending: 'Заявка отправлена: ждём, когда администратор её одобрит. Окно можно не закрывать — бот спросит вас, когда её одобрят.',
  confirm: 'Бот спрашивает в Telegram: сверьте код с этим экраном и нажмите «Да, это я».',
  ok: 'Готово.',
  rejected: 'Администратор отклонил заявку.',
  denied: 'Вход отклонён в Telegram.',
  taken: 'Этот Telegram уже привязан к другому пользователю.',
  gone: 'Ссылка устарела.',
}

// waiting: states the device keeps asking in
const waiting = (s: TgState) => s === 'wait' || s === 'pending' || s === 'confirm'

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
  // the link the PIN's own request got: used as it is, not asked for a second time
  const given = useRef<TgCode | null>(null)
  // the PIN was right: PinAsk's closing after it only hides the PIN (the waiting goes on), its «Отмена» closes all
  const pinned = useRef(false)
  useEffect(() => {
    let gone = false
    let timer = 0
    setError('')
    setCode(null)
    setState('wait')
    const got = given.current
    given.current = null
    ;(got ? Promise.resolve(got) : start(pin || undefined)).then((x) => {
      if (gone) return
      setCode(x)
      const tick = async () => {
        if (gone) return
        try {
          const r = await poll(x.token)
          if (gone) return
          setState(r.state)
          if (r.state === 'ok') return onOk()
          if (!waiting(r.state)) return // the end: a button below starts again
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
      <PinAsk hint="Выйти из детского профиля: войти через Telegram"
        onClose={() => { if (pinned.current) pinned.current = false; else onClose() }}
        onPin={(v) => start(v).then((x) => {
          // the same PIN asked again (a link that ran out) changes no state: the round does, so the link is used
          given.current = x; pinned.current = true; setLocked(false); setPin(v); setRound((n) => n + 1); return ''
        }, (e) => String(e.message || e))} />
    )
  }
  const over = !waiting(state)
  return (
    <Modal settings title={title} onClose={onClose}>
      {error ? <div class="error">{error}</div> : !code ? <div class="muted">…</div> : (
        <div class="tg">
          {state === 'wait' ? <QR text={code.url} size={220} /> : null}
          <div class="tg__text">
            {code.check && !over ? <div class="tg__check">Код на экране: <b>{code.check}</b></div> : null}
            <div class={over && state !== 'ok' ? 'error' : state === 'wait' ? '' : 'muted'}>{texts[state]}</div>
            {state === 'wait' ? <div class="muted">{noOpen ? 'Наведите' : 'На телевизоре — наведите'} камеру телефона на QR-код. Бот покажет тот же код
              и спросит, вы ли это. Ссылка работает 10 минут и один раз.</div> : null}
          </div>
        </div>
      )}
      <div class="settings__buttons">
        {code && state === 'wait' && !noOpen ? <Button primary onClick={() => window.open(code.url, '_blank', 'noopener')}>Открыть Telegram</Button> : null}
        {over || error ? <Button primary onClick={() => setRound((n) => n + 1)}>Ещё раз</Button> : null}
        <Button onClick={onClose}>Закрыть</Button>
      </div>
    </Modal>
  )
}
