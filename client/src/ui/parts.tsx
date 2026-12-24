import type { ComponentChildren, JSX } from 'preact'
import { type RefObject } from 'preact'
import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks'
import { img, rowPoster, sized, type Fact, type Item } from '../api'
import { enterModal, ensureFocus, focus, focused, pushBack } from '../nav'
import { ahead } from '../ahead'
import { isTV } from '../platform'
import { go } from '../router'
import { Layered } from './layer'
import { isSeen, markSeen, useSeen } from './seen'
import { Check } from './watched'

// onMenu: what a long OK, a right click or a long touch opens for this poster (a row's own actions)
// late: past what a screen shows of its row — loaded now too, after the ones in sight
export function Poster({ item, onFocus, wide, note, onMenu, late, autofocus }: { item: Item; onFocus?: (i: Item) => void; wide?: boolean; note?: { text: string; hot?: boolean }; onMenu?: (i: Item) => void; late?: boolean; autofocus?: boolean }) {
  const src = wide ? img(sized('backdrop', 'w500'), item.backdrop || item.poster) : img(rowPoster(), item.poster)
  // a row with no menu of its own: a long OK marks the title watched, or takes the mark off
  const [own, setOwn] = useState(false)
  const open = onMenu || (() => setOwn(true))
  const menu = useRef(open)
  menu.current = open
  const seen = useSeen(item)
  return (
    <>
    <div class={'poster' + (wide ? ' poster--wide' : '') + (seen ? ' poster--seen' : '')} data-f tabIndex={-1} data-autofocus={autofocus ? '' : undefined}
      ref={(el) => {
        if (el && !(el as any).__menu) {
          ;(el as any).__menu = true
          el.addEventListener('longpress', () => menu.current && menu.current(item))
        }
      }}
      onContextMenu={(e) => {
        e.preventDefault()
        open(item)
      }}
      onClick={() => go({ name: 'card', item })} onFocus={() => { ahead(item); if (onFocus) onFocus(item) }}>
      <div class="poster__img">
        {src ? <img src={src} decoding="async" alt="" {...(late ? { fetchpriority: 'low' } : {})} /> : null}
        {/* the placeholder: seen when there is no picture, or it did not load (imgFallback hides it then) */}
        <div class="poster__noimg"><span class="poster__noimg-icon" /><span class="poster__noimg-title">{item.title}</span></div>
        {item.rating ? <span class="poster__rating" title="TMDB">{item.rating.toFixed(1)}</span> : null}
        {seen ? <Check /> : null}
        {note ? <span class={'poster__note' + (note.hot ? ' poster__note--hot' : '')}>{note.text}</span>
          : item.type === 'tv' ? <span class="poster__tv">Сериал</span> : null}
      </div>
      <div class="poster__title">{item.title}</div>
      <div class="poster__year">{item.year}</div>
      {item.role ? <div class="poster__role">{item.role}</div> : null}
    </div>
    {own ? <Modal title={item.title} onClose={() => setOwn(false)}><SeenButton item={item} autofocus onDone={() => setOwn(false)} /></Modal> : null}
    </>
  )
}

// SeenButton: a poster's menu item — mark the title watched (a check on its poster), or take the mark off
export function SeenButton({ item, autofocus, onDone }: { item: Item; autofocus?: boolean; onDone: () => void }) {
  const on = isSeen(item)
  return (
    <Button autofocus={autofocus} icon={on ? undefined : '✓'} onClick={() => { markSeen(item, !on); onDone() }}>
      {on ? 'Снять отметку «просмотрено»' : 'Отметить просмотренным'}
    </Button>
  )
}

// useDragScroll: on a desktop a row is dragged left and right with the mouse; a drag is not a click on a card
export function useDragScroll(ref: RefObject<HTMLElement | null>, deps: unknown[]) {
  useEffect(() => {
    const el = ref.current
    if (isTV || !el) return
    let startX = 0, startLeft = 0, down = false, moved = false
    const onDown = (e: MouseEvent) => {
      if (e.button !== 0) return
      down = true
      moved = false
      startX = e.clientX
      startLeft = el.scrollLeft
    }
    const onMove = (e: MouseEvent) => {
      if (!down) return
      const dx = e.clientX - startX
      if (!moved && Math.abs(dx) > 6) {
        moved = true
        el.classList.add('dragging')
      }
      if (moved) {
        e.preventDefault()
        el.scrollLeft = startLeft - dx
      }
    }
    const onUp = () => {
      if (!down) return
      down = false
      el.classList.remove('dragging')
    }
    const onClick = (e: MouseEvent) => {
      if (!moved) return
      moved = false
      e.preventDefault()
      e.stopPropagation()
    }
    const noDrag = (e: Event) => e.preventDefault() // no native image drag
    el.addEventListener('mousedown', onDown)
    el.addEventListener('click', onClick, true)
    el.addEventListener('dragstart', noDrag)
    window.addEventListener('mousemove', onMove)
    window.addEventListener('mouseup', onUp)
    return () => {
      el.removeEventListener('mousedown', onDown)
      el.removeEventListener('click', onClick, true)
      el.removeEventListener('dragstart', noDrag)
      window.removeEventListener('mousemove', onMove)
      window.removeEventListener('mouseup', onUp)
    }
  }, deps)
}

// a row's mark (the server's Row.icon: «Популярное» fire, the top trophy…) is not drawn: the title alone says it
type RowIcon = 'fire' | 'top' | 'star'

export function Row({ title, items, onFocus, wide, icon, photo, notes, onMenu, autofocus, onMore }: {
  title: string; items: Item[]; onFocus?: (i: Item) => void; wide?: boolean; icon?: RowIcon; photo?: string
  notes?: Record<string, { text: string; hot?: boolean }> // a note over a poster, by "type:id"
  onMenu?: (i: Item) => void
  autofocus?: boolean // its first poster takes the screen's first focus
  onMore?: () => void // the row's last tile «Ещё»: the whole list
}) {
  if (!items.length) return null
  return (
    <Strip title={title} icon={icon} photo={photo}>
      {items.map((i, n) => <Poster key={i.type + i.id} item={i} onFocus={onFocus} wide={wide} note={notes && notes[i.type + ':' + i.id]} onMenu={onMenu} late={n >= 8} autofocus={autofocus && n === 0} />)}
      {onMore ? <MoreTile wide={wide} onClick={onMore} /> : null}
    </Strip>
  )
}

// MoreTile: a poster-sized tile with a word and an arrow — a row's end «Ещё →» that opens the row whole, a paged
// grid's «← Назад» and «Дальше →»
export function MoreTile({ wide, onClick, label = 'Ещё', arrow = '→', autofocus }: { wide?: boolean; onClick: () => void; label?: string; arrow?: string; autofocus?: boolean }) {
  return (
    <div class={'poster poster--more' + (wide ? ' poster--wide' : '')} data-f tabIndex={-1} onClick={onClick} data-autofocus={autofocus ? '' : undefined}>
      <div class="poster__img"><span class="poster__more">{label}<span class="poster__more-arrow">{arrow}</span></span></div>
    </div>
  )
}

// Strip: a titled row that scrolls sideways — the remote moves along it, a mouse drags it or uses the arrows
export function Strip({ title, photo, class: cls, listClass, children }: {
  title: string; icon?: RowIcon; photo?: string; class?: string; listClass?: string; children: ComponentChildren
}) {
  const list = useRef<HTMLDivElement>(null)
  useDragScroll(list, [true])
  const scroll = (dir: number) => {
    const el = list.current
    if (el) el.scrollBy({ left: dir * el.clientWidth * 0.8, behavior: 'smooth' })
  }
  return (
    <section class={'row' + (cls ? ' ' + cls : '')}>
      {title ? (
        <h2 class="row__title">
          {photo ? <img class="row__photo" src={img('w185', photo)} alt="" decoding="async" /> : null}
          {title}
        </h2>
      ) : null}
      <div class="row__wrap">
        <div class={'row__list' + (listClass ? ' ' + listClass : '')} data-line data-first data-track ref={list}>
          {children}
        </div>
        {isTV ? null : (
          <>
            <button class="row__arrow row__arrow--left" onClick={() => scroll(-1)} aria-label="Назад">‹</button>
            <button class="row__arrow row__arrow--right" onClick={() => scroll(1)} aria-label="Вперёд">›</button>
          </>
        )}
      </div>
    </section>
  )
}

export function Grid({ items, notes, onFocus, onMenu }: { items: Item[]; notes?: Record<string, { text: string; hot?: boolean }>; onFocus?: (i: Item) => void; onMenu?: (i: Item) => void }) {
  return <div class="grid">{items.map((i) => <Poster key={i.type + i.id} item={i} note={notes && notes[i.type + ':' + i.id]} onFocus={onFocus} onMenu={onMenu} />)}</div>
}

function badgeKind(b: string) {
  if (b === '4K') return '4k'
  if (b === 'DV' || b.startsWith('HDR')) return 'hdr'
  if (/^(Atmos|TrueHD|DTS)/.test(b)) return 'audio'
  if (b === 'Remux' || b === 'WEB-DL') return 'src'
  if (b.startsWith('3D')) return '3d'
  if (/^(Дубляж|MVO|DVO|AVO)$/.test(b)) return 'voice'
  return ''
}

export function Badges({ list }: { list: string[] }) {
  if (!list.length) return null
  return (
    <div class="badges">
      {list.map((b) => <span key={b} class={'badge badge--' + badgeKind(b)}>{b}</span>)}
    </div>
  )
}

// Measured and Placeholder keep a page from jumping as its sections come in: Measured remembers how tall a section
// was (per screen width), and Placeholder stands in its place while it loads — grey bars of its kind, as tall as it
// was the last time (a guess the first time)
const heightKey = (name: string) => 'kg-h:' + name + ':' + window.innerWidth
// count: how many rows it holds (a table's), for its placeholder to draw as many; parts: a selector of its items
// (a list of settings), each one's height kept — the placeholder draws them one for one, a heading as a heading
export function Measured({ name, count, parts, stack, children }: { name: string; count?: number; parts?: string; stack?: boolean; children: ComponentChildren }) {
  const ref = useRef<HTMLDivElement>(null)
  useLayoutEffect(() => {
    const el = ref.current
    // a screen kept under another one (display: none) measures 0: not what it holds
    if (!el || !el.getClientRects().length) return
    const h = el.offsetHeight
    try {
      localStorage.setItem(heightKey(name), String(h))
      if (count !== undefined) localStorage.setItem('kg-n:' + name, String(count))
      if (parts) {
        const list = Array.from(el.querySelectorAll<HTMLElement>(parts)).map((x) => {
          const st = getComputedStyle(x) // a heading's margins in its height: the placeholder draws none
          return [Math.round(x.offsetHeight + parseFloat(st.marginTop) + parseFloat(st.marginBottom)), x.classList.contains('params__title') ? 1 : 0]
        })
        localStorage.setItem(heightKey('p:' + name), JSON.stringify(list))
      }
    } catch { /* private mode */ }
  })
  return <div ref={ref} class={stack ? 'measured--stack' : undefined}>{children}</div> // stack: a list's own gaps kept
}

// tiles: as many tiles as the section has, in its own grid (row: one line of them), and under them what follows —
// rows (KinoDB's processes) or more tiles (the cache's parts)
export function Placeholder({ name, kind, guess, tiles = 4, row, then }: {
  name: string; kind: 'rows' | 'tiles' | 'params'; guess: number; tiles?: number; row?: boolean; then?: 'rows' | 'tiles'
}) {
  let h = guess
  try {
    const saved = localStorage.getItem(heightKey(name))
    if (saved !== null) h = Number(saved) || 0
  } catch { /* private mode */ }
  if (!h) return null // it had nothing to show the last time
  let rows = 0 // a table's rows as many as it had, sharing its height under its head; else as many as fit
  try { rows = Number(localStorage.getItem('kg-n:' + name)) || 0 } catch { /* private mode */ }
  let shape: [number, number][] = []
  try { shape = JSON.parse(localStorage.getItem(heightKey('p:' + name)) || '[]') } catch { /* private mode, or not JSON */ }
  if (shape.length) {
    return (
      <div class={'skel skel--' + kind} aria-hidden="true">
        {shape.map(([ph, title], i) => <div key={i} class={'skel__item' + (title ? ' skel__item--title' : '')} style={{ height: ph + 'px' }} />)}
      </div>
    )
  }
  const items = (k: number, cls = '') => Array.from({ length: k }, (_, i) => <div key={i} class={'skel__item' + cls} />)
  return (
    <div class={'skel skel--' + kind} style={{ height: h + 'px' }} aria-hidden="true">
      {kind === 'tiles' ? (
        <>
          <div class={'kdb' + (row ? ' kdb--row' : '')}>{items(tiles, ' skel__tile')}</div>
          {then === 'rows' ? <div class="skel__rows">{items(24)}</div> : null}
          {then === 'tiles' ? <div class="kdb kdb--row">{items(6, ' skel__tile')}</div> : null}
        </>
      ) : rows ? <div class="skel__table">{items(rows)}</div> : items(24)}
    </div>
  )
}

export function Spinner({ text }: { text?: string }) {
  return (
    <div class="spinner">
      <div class="spinner__ring" />
      {text ? <div class="spinner__text">{text}</div> : null}
    </div>
  )
}

// Modal takes focus and Back while open
// bare: no box — a picture over the dimmed screen (a poster full size)
// settings: a window of the settings (opened over them, but rendered outside them: their smaller descriptions)
export function Modal({ title, onClose, children, bare, wide, settings, class: cls }: { title?: string; onClose: () => void; children: ComponentChildren; bare?: boolean; wide?: boolean; settings?: boolean; class?: string }) {
  const ref = useRef<HTMLDivElement>(null)
  const close = useRef(onClose) // Back calls the latest (a window with steps goes a step back first)
  close.current = onClose
  useEffect(() => {
    const opener = focused() // the focus goes back there when the window closes
    enterModal(ref.current)
    const offBack = pushBack(() => {
      close.current()
      return true
    })
    return () => {
      offBack()
      setTimeout(() => {
        // back where it was opened from (in the window under this one, if any)
        if (opener && document.contains(opener)) focus(opener, false)
        else {
          const modals = document.querySelectorAll('.modal')
          if (modals.length) enterModal(modals[modals.length - 1])
          else ensureFocus()
        }
      }, 0)
    }
  }, [])
  return (
    <Layered>
      <div class={'modal' + (bare ? ' modal--bare' : '') + (wide ? ' modal--wide' : '') + (settings ? ' modal--settings ym-hide-content' : '') + (cls ? ' ' + cls : '')} ref={ref} onClick={(e) => e.target === ref.current && onClose()}>
        <div class="modal__box">
          {title ? (
            <div class="modal__head">
              <h2 class="modal__title">{title}</h2>
              {/* for a mouse and a finger only: a remote has Back, and the focus starts at what the window is for */}
              <button class="modal__x" type="button" tabIndex={-1} title="Закрыть" aria-label="Закрыть" onClick={onClose}>
                <svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" aria-hidden="true"><path d="M6 6l12 12M18 6L6 18" /></svg>
              </button>
            </div>
          ) : null}
          {children}
        </div>
      </div>
    </Layered>
  )
}

// Field: a text field of a window — its name over it, a word of help under it
export function Field({ label, hint, children }: { label?: string; hint?: ComponentChildren; children: ComponentChildren }) {
  return (
    <div class="field">
      {label ? <div class="field__label">{label}</div> : null}
      {children}
      {hint ? <div class="field__hint">{hint}</div> : null}
    </div>
  )
}

// Choice: one of a list to choose from, a row; the chosen one has a tick
export function Choice({ on, onClick, children, extra }: { on: boolean; onClick: () => void; children: ComponentChildren; extra?: ComponentChildren }) {
  return (
    <button class={'choice' + (on ? ' choice--on' : '')} data-f tabIndex={-1} data-autofocus={on ? '' : undefined} aria-pressed={on} onClick={onClick}>
      <span class="choice__name">{children}</span>
      {extra}
      <span class="choice__tick" aria-hidden="true">{on ? '✓' : ''}</span>
    </button>
  )
}

// ActionRow: a step further from a window (another window, a part of this one to unfold), as a row like Toggle's
// open: it unfolds a part of this window (true: it is unfolded)
export function ActionRow({ icon, name, descr, open, onClick }: { icon?: ComponentChildren; name: string; descr?: ComponentChildren; open?: boolean; onClick: () => void }) {
  return (
    <button class="toggle" data-f tabIndex={-1} aria-expanded={open} onClick={onClick}>
      {icon ? <span class="toggle__icon" aria-hidden="true">{icon}</span> : null}
      <span class="toggle__text">
        <span class="toggle__name">{name}</span>
        {descr ? <span class="toggle__descr">{descr}</span> : null}
      </span>
      <span class={'toggle__mark' + (open === undefined ? '' : open ? ' toggle__mark--up' : ' toggle__mark--down')} aria-hidden="true">›</span>
    </button>
  )
}

// SwitchMark: an on/off switch's look (a pill with a knob) inside a button that toggles something
export function SwitchMark({ on }: { on: boolean }) {
  return <span class={'switch-mark' + (on ? ' switch-mark--on' : '')} aria-hidden="true"><span class="switch-mark__knob" /></span>
}

// Toggle: an on/off setting as a row — its name (and what it does) on the left, the switch on the right; the whole
// row is one button (one step for a remote)
export function Toggle({ name, descr, on, onClick, autofocus }: {
  name: ComponentChildren; descr?: ComponentChildren; on: boolean; onClick: () => void; autofocus?: boolean
}) {
  return (
    <button class={'toggle' + (on ? ' toggle--on' : '')} data-f tabIndex={-1} role="switch" aria-checked={on}
      data-autofocus={autofocus ? '' : undefined} onClick={onClick}>
      <span class="toggle__text">
        <span class="toggle__name">{name}</span>
        {descr ? <span class="toggle__descr">{descr}</span> : null}
      </span>
      <SwitchMark on={on} />
    </button>
  )
}

// Button: with no children — a round button of its icon alone, title naming it
export function Button({ children, onClick, primary, autofocus, icon, title }: {
  children?: ComponentChildren; onClick: () => void; primary?: boolean; autofocus?: boolean; icon?: ComponentChildren; title?: string
}) {
  return (
    <button class={'btn' + (primary ? ' btn--primary' : '') + (children == null ? ' btn--icon' : '')} data-f
      data-autofocus={autofocus ? '' : undefined} tabIndex={-1} title={title} aria-label={title} onClick={onClick}>
      {icon ? <span class="btn__icon">{icon}</span> : null}
      {children}
    </button>
  )
}

// PinAsk: the parents' PIN, asked before something that leaves a children's profile; onPin answers with the error
// to show ("" — done, the window closes)
export function PinAsk({ hint, onPin, onClose }: { hint: string; onPin: (pin: string) => Promise<string>; onClose: () => void }) {
  const [pin, setPin] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const run = async () => {
    if (busy) return
    setBusy(true)
    const err = await onPin(pin)
    setBusy(false)
    if (err) setError(err)
    else onClose()
  }
  return (
    <Modal title="Родительский PIN" onClose={onClose}>
      <Field hint={hint}>
      <SecretInput class="search__input settings__input" inputMode="numeric" autocomplete="off" data-f data-autofocus
        placeholder="PIN" value={pin} onInput={(e) => setPin((e.target as HTMLInputElement).value)} onKeyDown={(e) => { if (e.key === 'Enter') run() }} />
      </Field>
      {error ? <div class="error">{error}</div> : null}
      <div class="settings__buttons">
        <Button primary onClick={run}>{busy ? 'Проверяю…' : 'Продолжить'}</Button>
        <Button onClick={onClose}>Отмена</Button>
      </div>
    </Modal>
  )
}

// SecretInput: a password field with an eye on its right — shows what is typed (a remote's typing is easy to get wrong)
// and hides it again. The field keeps its own classes; the wrapper takes its bottom margin so the eye sits on its middle
export function SecretInput(props: Omit<JSX.IntrinsicElements['input'], 'type'>) {
  const [shown, setShown] = useState(false)
  return (
    <div class="secret">
      <input {...(props as any)} type={shown ? 'text' : 'password'} autocomplete={props.autocomplete ?? 'off'} spellcheck={false} />
      <button type="button" class={'secret__eye' + (shown ? ' secret__eye--on' : '')} data-f tabIndex={-1}
        title={shown ? 'Скрыть' : 'Показать'} aria-label={shown ? 'Скрыть пароль' : 'Показать пароль'} onClick={() => setShown(!shown)}>
        <svg viewBox="0 0 24 24" width="24" height="24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <path d="M2 12s3.6-7 10-7 10 7 10 7-3.6 7-10 7S2 12 2 12z" />
          <circle cx="12" cy="12" r="3" />
          {shown ? <path d="M3 3l18 18" /> : null}
        </svg>
      </button>
    </div>
  )
}

// FactTile: one of a title's or a person's facts, its first lines — a spoiler blurred under its word; OK or a tap opens it whole
export function FactTile({ f, onOpen }: { f: Fact; onOpen: () => void }) {
  return (
    <div class={'fact' + (f.spoiler ? ' fact--spoiler' : '')} data-f tabIndex={-1} onClick={onOpen}>
      <div class="fact__text">{f.text}</div>
      {f.spoiler ? <div class="fact__veil">Спойлер — открыть</div> : null}
    </div>
  )
}

// noPoster: a <video>'s poster, a transparent pixel — without one a TV's browser (Tizen) draws its own big «play»
// sign over the whole video while a stream loads, till its first frame
export const noPoster = 'data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7'
