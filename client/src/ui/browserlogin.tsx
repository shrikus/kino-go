// BrowserLogin: a tracker's login done by the viewer in the server's own browser (modules/trackers/remote.go): the
// page comes as pictures, a click or typing goes back to it; once the site shows a way out of the account the server
// keeps the session (its cookies, its browser's User-Agent) and the window closes.
import { useEffect, useRef, useState } from 'preact/hooks'
import { api, type TrackerAccount } from '../api'
import { Button, Modal, Spinner } from './parts'

// the keys a page needs that are not text
const special: Record<string, string> = {
  Enter: 'Enter', Backspace: 'Backspace', Tab: 'Tab', Escape: 'Escape', Delete: 'Delete',
  ArrowLeft: 'ArrowLeft', ArrowRight: 'ArrowRight', ArrowUp: 'ArrowUp', ArrowDown: 'ArrowDown',
}

// captcha: a public tracker's code from a picture typed instead of a login; the person says when it is done
export function BrowserLogin({ account, captcha, onClose }: { account: TrackerAccount; captcha?: boolean; onClose: (done: TrackerAccount | null) => void }) {
  const [view, setView] = useState<{ token: string; width: number; height: number } | null>(null)
  const [error, setError] = useState('')
  const [frame, setFrame] = useState(0)
  const [text, setText] = useState('')
  const [saving, setSaving] = useState(false)
  const token = useRef('')
  const next = useRef(0)
  const id = account.id

  useEffect(() => {
    let gone = false
    api.remoteStart(id).then((v) => {
      // closed before the browser was up: nobody else would close it there
      if (gone) return void api.remoteClose(id, v.token).catch(() => {})
      token.current = v.token
      setView(v)
    }, (e) => setError(String(e.message || e)))
    return () => {
      gone = true
      clearTimeout(next.current)
      if (token.current) api.remoteClose(id, token.current).catch(() => {})
    }
  }, [])

  // the site let them in (or they say so: Готово): the session is kept, the window closes
  const finish = async (auto: boolean) => {
    if (!token.current || saving) return
    setSaving(true)
    setError('')
    try {
      const r = await api.remoteDone(id, token.current, !auto)
      token.current = ''
      onClose(r)
    } catch (e) {
      setSaving(false)
      if (!auto) setError(String((e as Error).message || e))
    }
  }
  useEffect(() => {
    if (!view) return
    const t = setInterval(() => {
      if (!token.current || document.hidden) return
      api.remoteState(id, token.current).then((s) => { if (s.logged_in) finish(true) }, (e) => {
        if ((e as any).status === 410) { token.current = ''; setError('Браузер сервера закрылся — откройте снова') }
      })
    }, 2000)
    return () => clearInterval(t)
  }, [view])

  // the next picture right after this one shows (or soon after an input)
  const loaded = (ms: number) => {
    clearTimeout(next.current)
    if (token.current) next.current = window.setTimeout(() => setFrame((n) => n + 1), ms)
  }
  const send = (body: Record<string, unknown>) => {
    if (!token.current) return
    api.remoteInput(id, { token: token.current, ...body }).then(() => {
      setError('') // the last one's: the page was still opening
      clearTimeout(next.current)
      next.current = window.setTimeout(() => setFrame((n) => n + 1), 150)
    }, (e) => setError(String(e.message || e)))
  }
  const click = (e: MouseEvent) => {
    if (!view) return
    const r = (e.currentTarget as HTMLElement).getBoundingClientRect()
    send({ type: 'click', x: Math.round((e.clientX - r.left) * view.width / r.width), y: Math.round((e.clientY - r.top) * view.height / r.height) })
  }
  const key = (e: KeyboardEvent) => {
    if (e.ctrlKey || e.metaKey || e.altKey) return
    if (special[e.key]) {
      e.preventDefault()
      e.stopPropagation()
      send({ type: 'key', key: special[e.key] })
    } else if (e.key.length === 1) {
      e.preventDefault()
      e.stopPropagation()
      send({ type: 'text', text: e.key })
    }
  }

  return (
    <Modal settings title={(captcha ? 'Код с картинки: ' : 'Вход: ') + account.name} wide class={view ? 'modal--browser' : undefined} onClose={() => onClose(null)}>
      <div class="muted">{captcha
        ? 'Это браузер сервера. Если сайт просит код, введите его на странице, дождитесь обычной страницы сайта и нажмите «Готово».'
        : 'Это браузер сервера: войдите на сайте как обычно — логин, пароль, капча. Как только сайт пустит, KinoGo сохранит вход сам.'}</div>
      {error ? <div class="error">{error}</div> : null}
 {/* a browser's window: its bar with the site's address, the page under it */}
      {view || !error ? (
        <div class="blogin">
          <div class="blogin__bar"><span class="blogin__dots" aria-hidden="true"><i /><i /><i /></span><span class="blogin__url">{account.site.replace(/^https?:[/][/]/, '').replace(/[/]$/, '')}</span></div>
      {!view ? <div class="blogin__wait"><Spinner text="Открываю браузер сервера…" /></div> : (
        <div class="blogin__screen" tabIndex={0} data-f onKeyDown={key} style={{ aspectRatio: view.width + ' / ' + view.height }}>
          <img src={`/m/trackers/${id}/browser/frame?token=${view.token}&n=${frame}`} onLoad={() => loaded(450)} onError={() => loaded(3000)} onClick={click as any} alt="" draggable={false} />
        </div>
      )}
        </div>
      ) : null}
      <div class="blogin__foot">
      {view ? (
        <div class="blogin__type">
          <input class="search__input settings__input" data-f placeholder="Текст — в поле, где курсор на странице" value={text}
            onInput={(e) => setText((e.target as HTMLInputElement).value)}
            onKeyDown={(e) => { if (e.key === 'Enter') { e.preventDefault(); if (text) { send({ type: 'text', text }); setText('') } } }} />
          <Button onClick={() => { if (text) { send({ type: 'text', text }); setText('') } }}>Ввести</Button>
          <span class="blogin__keys">
            <Button title="Стереть" onClick={() => send({ type: 'key', key: 'Backspace' })}>⌫</Button>
            <Button title="Следующее поле" onClick={() => send({ type: 'key', key: 'Tab' })}>Tab</Button>
            <Button title="Enter" onClick={() => send({ type: 'key', key: 'Enter' })}>Enter</Button>
          </span>
          <span class="blogin__keys">
            <Button title="Прокрутить вверх" onClick={() => send({ type: 'scroll', dy: -400 })}>↑</Button>
            <Button title="Прокрутить вниз" onClick={() => send({ type: 'scroll', dy: 400 })}>↓</Button>
          </span>
        </div>
      ) : null}
        <div class="settings__buttons">
        {view ? <Button primary onClick={() => finish(false)}>{captcha ? (saving ? 'Проверяю…' : 'Готово, код введён') : saving ? 'Сохраняю…' : 'Готово, я вошёл'}</Button> : null}
        <Button onClick={() => onClose(null)}>Закрыть</Button>
      </div>
      </div>
    </Modal>
  )
}
