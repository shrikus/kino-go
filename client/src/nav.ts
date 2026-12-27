// Focus for keyboard and remote: arrows move to the nearest focusable element ([data-f]) in that direction; Enter
// clicks; Escape/Backspace go back. Zones: the side menu, the top bar and the visible screen (an open modal takes
// everything). The screen and the top bar are one plane; the side menu is entered by Left at the screen's left edge
// (or Back on a root screen) and left by Right, back to where the focus was. The mouse just works.
import { isTV } from './platform'
import { framed, tvShell } from './shell'
import { back, depth, setHistoryBack } from './router'

const SEL = '[data-f]'
let current: HTMLElement | null = null
const remembered = new WeakMap<Element, HTMLElement>() // screen -> its last focused element
// A line ([data-line]: a row of posters, episodes, buttons, tabs) remembers its last focused element: coming back
// to it with Up/Down returns there instead of to whatever is nearest on screen now. A line marked [data-first] (a card's
// people, facts) is entered the first time at its start, not under where the move comes from.
const lineMemory = new WeakMap<Element, HTMLElement>()

type Zone = 'side' | 'top' | 'main'

function zoneOf(el: Element): Zone {
  if (el.closest('.side')) return 'side'
  if (el.closest('.topbar')) return 'top'
  return 'main'
}

// visible lists the focusable elements under the roots that are rendered
function visible(...roots: (Element | null)[]): HTMLElement[] {
  const out: HTMLElement[] = []
  for (const root of roots) {
    root?.querySelectorAll<HTMLElement>(SEL).forEach((el) => {
      if (el.offsetParent !== null || el.getClientRects().length) out.push(el)
    })
  }
  return out
}

const activeScreen = () => document.querySelector('.screen.active')

// enterSide focuses the current section in the side menu (opens it on a TV)
export function enterSide() {
  const side = document.querySelector('.side')
  // scrolled into view: the menu is longer than a TV screen
  if (side) focus(side.querySelector<HTMLElement>('.side__item--on') || side.querySelector<HTMLElement>(SEL))
}

// blur drops the focus (the side menu closes with it): a screen with nothing to focus yet
function blur() {
  if (current) current.classList.remove('focused')
  current = null
  keep.disconnect()
  document.documentElement.classList.remove('side-open')
}

export function focus(el: HTMLElement | null, scroll = true) {
  if (!el) return
  if (current && current !== el) current.classList.remove('focused')
  current = el
  pending = null
  el.classList.add('focused')
  keep.disconnect()
  keep.observe(el, { attributes: true, attributeFilter: ['class'] })
  document.documentElement.classList.toggle('side-open', zoneOf(el) === 'side')
  if (document.activeElement !== el) el.focus({ preventScroll: true })
  const screen = el.closest('.screen')
  if (screen) remembered.set(screen, el)
  const line = el.closest('[data-line]')
  if (line) lineMemory.set(line, el)
  if (scroll) reveal(el)
  sideways = false // a focus set otherwise (a screen entered, a window) is no step along a line
}

// A re-render that sets the element's class attribute (Preact does on any class change) drops "focused": put it back.
const keep = new MutationObserver(() => {
  if (current && !current.classList.contains('focused')) current.classList.add('focused')
})

// pending is a screen that was entered before it had anything to focus (content still loading)
let pending: Element | null = null

// ---- scrolling ----
// Each scroller animates towards an absolute target. A key press while an animation runs moves the target and the
// animation continues from where it is, so repeated presses glide instead of stacking relative smooth scrolls.
type Axis = 'x' | 'y'
type Anim = { target: number; from: number; start: number; raf: number; native?: boolean }
const anims = new WeakMap<Element, { x?: Anim; y?: Anim }>()
const DURATION = 260

function pos(p: Element, axis: Axis) {
  const body = axis === 'y' ? slider(p) : null
  if (body) return slid.get(body) || 0
  return axis === 'x' ? p.scrollLeft : p.scrollTop
}

// ---- a screen's slide (TV) ----
// On a TV a screen does not scroll: its content slides up and down with a CSS transform transition, as Lampa does —
// composited, so smooth on a weak box (a scroll repainted the screen at every frame: a slideshow on Zidoo and
// Samsung). Its windows live beside it (ui/layer.tsx). The player's and the TV channels' screens scroll as before.
const slid = new WeakMap<Element, number>()
// [data-slide]: a list of its own that slides the same way — its first child moves (the release's files to pick from,
// in the player's screen: its scroll stepped a full-screen layer over the backdrop frame by frame on a box)
const slider = (p: Element) => !isTV ? null
  : p.classList.contains('screen--slide') ? p.querySelector<HTMLElement>(':scope > .screen__view > .screen__body')
    : p.hasAttribute('data-slide') ? p.firstElementChild as HTMLElement | null : null

function slideTo(p: Element, body: HTMLElement, target: number) {
  const max = Math.max(0, body.offsetHeight - p.clientHeight)
  target = Math.round(Math.max(0, Math.min(max, target)))
  if ((slid.get(body) || 0) === target) return
  slid.set(body, target)
  body.style.transform = target ? `translate3d(0, ${-target}px, 0)` : ''
  // the strip under the top bar (style.css): only over a page that has slid
  if (target) body.parentElement?.setAttribute('data-slid', '')
  else body.parentElement?.removeAttribute('data-slid')
}

// a mouse's wheel over a sliding screen (the TV view in a browser)
document.addEventListener('wheel', (e) => {
  const p = (e.target as Element).closest?.('[data-slide], .screen--slide')
  const body = p && slider(p)
  if (p && body && !document.querySelector('.modal')) slideTo(p, body, (slid.get(body) || 0) + e.deltaY)
}, { passive: true })

// targetOf is where the scroller is heading (or where it is when idle)
function targetOf(p: Element, axis: Axis) {
  if (axis === 'y' && slider(p)) return pos(p, axis)
  const a = anims.get(p)?.[axis]
  return a && (a.raf || (a.native && performance.now() - a.start < 600)) ? a.target : pos(p, axis)
}

function scrollTo(p: Element, axis: Axis, target: number) {
  const body = axis === 'y' ? slider(p) : null
  if (body) return slideTo(p, body, target)
  const max = axis === 'x' ? p.scrollWidth - p.clientWidth : p.scrollHeight - p.clientHeight
  target = Math.round(Math.max(0, Math.min(max, target)))
  let slot = anims.get(p)
  if (!slot) anims.set(p, (slot = {}))
  const prev = slot[axis]
  if (prev && prev.raf) {
    if (prev.target === target) return
    cancelAnimationFrame(prev.raf)
  }
  if (prev && prev.native && prev.target === target && performance.now() - prev.start < 600) return
  const from = pos(p, axis)
  if (from === target) return
  // a TV, up and down: the browser's own smooth scroll — it runs off the main thread, a frame drawn late there does
  // not stutter it
  if (isTV && axis === 'y' && 'scrollBehavior' in document.documentElement.style) {
    slot[axis] = { target, from, start: performance.now(), raf: 0, native: true }
    p.scrollTo({ top: target, behavior: 'smooth' })
    return
  }
  const a: Anim = { target, from, start: performance.now(), raf: 0 }
  slot[axis] = a
  const step = (now: number) => {
    const t = Math.min(1, (now - a.start) / DURATION)
    const e = 1 - (1 - t) * (1 - t) * (1 - t) // ease-out cubic
    const v = a.from + (a.target - a.from) * e
    if (axis === 'x') p.scrollLeft = v
    else p.scrollTop = v
    a.raf = t < 1 ? requestAnimationFrame(step) : 0
  }
  a.raf = requestAnimationFrame(step)
}

// ---- tracks (TV) ----
// A horizontal line on a TV ([data-track]: poster rows, episodes) does not scroll: it slides inside its parent (the
// clip) with a CSS transform transition — composited, so smooth on a weak box. The focused element is
// kept in the middle, the ends of the line stay at the clip's edges. Layout offsets ignore the transform, so the
// math holds mid-animation, and a new press just retargets the running transition.
const shifts = new WeakMap<Element, number>()

function slide(track: HTMLElement, el: HTMLElement) {
  const clip = track.parentElement
  if (!clip) return
  if (!track.contains(el)) return
  // positions inside the track from the rectangles: the element may sit in a group (the card's people: directors,
  // writers, actors), and it is the element that is centred, not its group — else the focus walks off the screen
  // along a long group while the line stands still. The track and its content move together, so the differences
  // hold mid-transition.
  const tr = track.getBoundingClientRect()
  const er = el.getBoundingClientRect()
  const last = track.lastElementChild as HTMLElement | null
  const end = last ? last.getBoundingClientRect().right - tr.left + parseFloat(getComputedStyle(track).paddingRight || '0') : 0
  const view = clip.clientWidth
  const max = Math.max(0, track.offsetLeft + end - view)
  const center = track.offsetLeft + er.left - tr.left + er.width / 2 - view / 2
  const shift = Math.round(Math.max(0, Math.min(max, center)))
  if ((shifts.get(track) || 0) === shift) return
  shifts.set(track, shift)
  track.style.transform = shift ? `translate3d(${-shift}px, 0, 0)` : ''
}

// reveal scrolls every scrollable ancestor so the element is in view with some margin. Positions are taken in the
// scroller's content coordinates against its target, so they stay right in the middle of an animation.
// stepping: the focus is being moved by a key of the remote or the keyboard (not a screen entered, content come in,
// the wheel or a pointer); ui/ambient.ts takes only those for the background's frame
let stepping = false
export const viewerStep = () => stepping

// sideways: the step that moved the focus went left or right (move sets it, focus's reveal reads it) — along a line
// the page does not move up or down while the line is in sight
let sideways = false

function reveal(el: HTMLElement) {
  const r = el.getBoundingClientRect()
  let p = el.parentElement
  while (p && p !== document.body) {
    if (isTV && p.hasAttribute('data-track')) {
      slide(p, el)
      p = p.parentElement
      continue
    }
    const cs = getComputedStyle(p)
    if (/(auto|scroll)/.test(cs.overflowX) && p.scrollWidth > p.clientWidth) {
      const pr = p.getBoundingClientRect()
      const pad = pr.width * 0.08
      const left = r.left - pr.left + p.scrollLeft
      const right = left + r.width
      const view = targetOf(p, 'x')
      if (left < view + pad) scrollTo(p, 'x', left - pad)
      else if (right > view + pr.width - pad) scrollTo(p, 'x', right - pr.width + pad)
    }
    const body = slider(p)
    if (body || (/(auto|scroll)/.test(cs.overflowY) && p.scrollHeight > p.clientHeight)) {
      const pr = p.getBoundingClientRect()
      const pad = pr.height * 0.18
      // a y in the content's own coordinates: against the sliding content itself (its rectangle moves with it, so
      // the difference holds mid-transition), or the scroller's top plus its scroll
      const bt = body ? body.getBoundingClientRect().top : 0
      const st = p.scrollTop
      const at = (y: number) => (body ? y - bt : y - pr.top + st)
      const top = at(r.top)
      const bottom = top + r.height
      const view = targetOf(p, 'y')
      // the first line: show the page head (hero, title) too; so does a page's head ([data-head]: a card's title,
      // poster and buttons) while the element stands in sight with the page at its top — a long plot running below
      // the screen's edge must not send the card down under the top bar at a step along its buttons, nor the
      // reactions coming in above them
      const head = el.closest('[data-head]')
      const ofHead = !!head && p.contains(head)
      const inHead = ofHead && bottom <= pr.height - 2
      if (inHead || isTopmost(el, p, r)) scrollTo(p, 'y', 0)
      // the head's element past the screen's edge (a plot of four lines at the bottom of a low screen): the page
      // moves only so far as to show it whole, not as a line to the top (the card went under the top bar)
      else if (ofHead && top >= 0 && r.height < pr.height * 0.6) scrollTo(p, 'y', Math.max(0, bottom - pr.height + pad * 0.25))
      // a step along a line in sight: the page stays (its slide put the line where it is)
      else if (sideways && top >= view && bottom <= view + pr.height) { /* stays */ }
      // a list of rows one under another ([data-center]: the releases): the focused one in the screen's middle, the
      // ones passed still in sight above it (near the top they hid at once, and the eye read the one before the focus)
      // — the list's first at the page's top (its poster and title whole above it)
      else if (body && el.closest('[data-center]')) {
        const list = el.closest('[data-center]') as HTMLElement
        scrollTo(p, 'y', list.querySelector('[data-f]') === el ? 0 : top + r.height / 2 - pr.height / 2)
      }
      // a TV's sliding screen, as Lampa: the focused line stands at one place near the top and the page moves at
      // every step (the eye stays put; a line coming in is never at the bottom edge). What heads the line (its row's
      // title, the seasons' tabs over the episodes: leadOf) stays below the top bar's fade, which is in rem: the
      // screen's share alone put a row's title under the bar on a TV with a larger rem or a lower screen
      else if (body && !p.closest('.side')) {
        const rem = parseFloat(getComputedStyle(document.documentElement).fontSize) || 16
        const lead = leadOf(el)
        const head = lead && p.contains(lead) ? Math.min(top, at(lead.getBoundingClientRect().top)) : top
        scrollTo(p, 'y', Math.min(top - pr.height * 0.16, head - barClear * rem))
      }
      // (the side menu moves only as an item comes near its edge)
      else if (top < view + pad) scrollTo(p, 'y', top - pad)
      else if (bottom > view + pr.height - pad) scrollTo(p, 'y', bottom - pr.height + pad)
    }
    // a window's own scrolling ends at the window: the page under it stays (the filters' window moved the releases)
    if (p.classList.contains('modal')) break
    p = p.parentElement
  }
}

// barClear: where the strip under the top bar ends (style.css, the sliding screen's view: 6.5rem), in rem
const barClear = 6.6

// leadOf: what heads the element's line and must stay in sight above it — its row's title, or what the line names
// ([data-lead]: a selector in the line's parent — the seasons' tabs over the episodes)
function leadOf(el: HTMLElement): Element | null {
  const row = el.closest('section.row')
  const title = row && row.querySelector(':scope > .row__title')
  if (title) return title
  const l = el.closest<HTMLElement>('[data-lead]')
  return (l && l.parentElement && l.parentElement.querySelector(l.dataset.lead || '')) || null
}

// isTopmost: nothing focusable in the scroller lies above the element — but a stop that is only text to read
// ([data-no-top]: a person's biography): the row under it still brings the page to its top
function isTopmost(el: HTMLElement, scroller: Element, r: DOMRect) {
  for (const o of scroller.querySelectorAll<HTMLElement>(SEL)) {
    if (o === el || o.hasAttribute('data-no-top')) continue
    const b = o.getBoundingClientRect()
    if ((b.width || b.height) && b.bottom <= r.top + 2) return false
  }
  return true
}

type Dir = 'left' | 'right' | 'up' | 'down'

function move(dir: Dir) {
  const modals = document.querySelectorAll('.modal')
  const modal = modals.length ? modals[modals.length - 1] : null // the topmost window
  if (modal) {
    const list = visible(modal)
    if (!current || !list.includes(current)) return focus(list[0] || null)
    return focus(pick(current, list, dir))
  }
  // the focused one gone or not drawn (its own check: a scan of every screen in the stack at every key was a TV's work)
  if (!current || !current.isConnected || !current.matches(SEL) || !current.getClientRects().length) {
    enterScreen(activeScreen())
    if (!current) enterSide() // an empty screen: the menu is the only way on
    return
  }
  sideways = dir === 'left' || dir === 'right'
  if (zoneOf(current) === 'main') {
    const s = current.closest('.screen')
    if (s) walked.add(s)
  }
  if (zoneOf(current) === 'side') {
    if (dir === 'up' || dir === 'down') focus(pick(current, visible(document.querySelector('.side')), dir))
    else if (dir === 'right') enterScreen(activeScreen())
    return
  }
  const topbar = document.querySelector('.topbar')
  if (zoneOf(current) === 'top') {
    if (dir === 'down') return enterScreen(activeScreen())
    const best = pick(current, visible(topbar), dir)
    if (best) focus(best)
    else if (dir === 'left') enterSide()
    return
  }
  // the screen; the top bar is above its first line only. [data-up="<selector>"]: Up from inside goes to that element
  // (looked up beside it, in its parent, else on the screen; its line's element nearest to where it comes from) — a row
  // under its own tabs goes to the tabs, the tabs to the buttons above
  // [data-right] / [data-left]: across to that element itself (a card's poster: right to its first button, not the
  // reactions nearer its middle)
  if (dir === 'left' || dir === 'right') {
    const g = current.closest<HTMLElement>('[data-' + dir + ']')
    const sel = g && g.getAttribute('data-' + dir)
    const to = g && sel ? activeScreen()?.querySelector<HTMLElement>(sel) : null
    if (g && to && !g.contains(to) && to.getClientRects().length) return focus(to)
  }
  // [data-down] the same way down (a card's plot: down to the chosen season, not the episode nearest under it)
  if (dir === 'up' || dir === 'down') {
    const attr = dir === 'up' ? 'data-up' : 'data-down'
    const g = current.closest<HTMLElement>('[' + attr + ']')
    const sel = g && g.getAttribute(attr)
    // beside it first, else anywhere on the screen; a line's own remembered element over its first
    const to = g && sel ? g.parentElement?.querySelector<HTMLElement>(sel) || activeScreen()?.querySelector<HTMLElement>(sel) : null
    // within the group first (seasons' tabs in several rows: up to the row above, the jump from its top row only)
    const inside = g ? pick(current, visible(g).filter((el) => el !== current), dir) : null
    if (inside) return focus(inside)
    // into the target's line at its nearest element (seasons in several rows: the row next to where it comes from,
    // not the one last focused there — that skipped the rows between)
    if (g && to && !g.contains(to) && to.getClientRects().length) {
      // the chosen one (a season's tab marked --on): itself, wherever it is in its rows — coming back to the seasons
      // from the episodes or the buttons lands on the season picked
      // [data-land]: the one to land on; [data-exact] on the group: its target itself, wherever the step comes from (a
      // card's seasons up to «Смотреть», not to whichever button stands above the season)
      if (/--on\b/.test(to.className) || to.hasAttribute('data-land') || g.hasAttribute('data-exact')) return focus(to)
      const line = to.closest<HTMLElement>('[data-line]')
      return focus((line && pick(current, visible(line), dir)) || to)
    }
  }
  let best = nearest(current, activeScreen(), dir)
  if (best && (dir === 'up' || dir === 'down')) best = recall(best, current)
  // up out of the screen: the search (as in Lampa), else whatever is nearest in the bar
  if (!best && dir === 'up') best = visible(topbar).find((el) => el.classList.contains('topbar__search')) || pick(current, visible(topbar), dir)
  if (best) focus(best)
  else if (dir === 'left') enterSide()
}

// recall swaps a target in another line for that line's remembered element (none yet: a [data-first] line's first;
// a [data-entry] line's first always)
function recall(target: HTMLElement, from: HTMLElement): HTMLElement {
  const line = target.closest('[data-line]')
  if (!line || line === from.closest('[data-line]')) return target
  // [data-entry]: always its first, whatever was focused in it last (a card's buttons: «Смотреть»)
  if (line.hasAttribute('data-entry')) return visible(line)[0] || target
  const last = lineMemory.get(line)
  if (last && line.contains(last)) return last
  return (line.hasAttribute('data-first') && visible(line)[0]) || target
}

// gap: the distance between two segments, 0 when they overlap
const gap = (a1: number, a2: number, b1: number, b2: number) => Math.max(0, Math.max(a1, b1) - Math.min(a2, b2))

// pick finds the nearest element in the direction: distance along it plus the offset across it, weighted
function pick(from: HTMLElement, list: HTMLElement[], dir: Dir): HTMLElement | null {
  return scored(from, from.getBoundingClientRect(), list, dir).el
}

// nearest: pick over a screen without measuring all of it — a TV box spent 30 ms a key measuring ~300 elements. The
// elements outside lines and on the focused one's line are measured; the other lines ([data-line]) are measured as a
// whole first and, nearest first, opened only while one can still win: an element of a line at distance d scores at
// least d (the distance along the move), so no line farther than the best score so far can beat it.
function nearest(from: HTMLElement, screen: Element | null, dir: Dir): HTMLElement | null {
  if (!screen) return null
  const a = from.getBoundingClientRect()
  const own = from.closest('[data-line]')
  const free: HTMLElement[] = []
  const lines = new Map<Element, HTMLElement[]>()
  screen.querySelectorAll<HTMLElement>(SEL).forEach((el) => {
    // [data-across]: reached only across, from beside it (a card's poster: Left from «Смотреть») — never the nearest
    // one up or down (up from the actors landed on the poster, not on «Смотреть»)
    if ((dir === 'up' || dir === 'down') && el.hasAttribute('data-across')) return
    const l = el.closest('[data-line]')
    if (!l || l === own || !screen.contains(l)) free.push(el)
    else {
      const g = lines.get(l)
      if (g) g.push(el)
      else lines.set(l, [el])
    }
  })
  let best = scored(from, a, free, dir)
  const far: { d: number; els: HTMLElement[] }[] = []
  for (const [l, els] of lines) {
    const r = l.getBoundingClientRect()
    if (!r.width && !r.height) continue
    let d: number
    switch (dir) {
      case 'down':
        if (r.bottom <= a.bottom - 2) continue
        d = Math.max(0, r.top - a.bottom)
        break
      case 'up':
        if (r.top >= a.top + 2) continue
        d = Math.max(0, a.top - r.bottom)
        break
      case 'right':
        if (r.bottom <= a.top + 2 || r.top >= a.bottom - 2 || r.right <= a.right - 2) continue
        d = Math.max(0, r.left - a.right)
        break
      default:
        if (r.bottom <= a.top + 2 || r.top >= a.bottom - 2 || r.left >= a.left + 2) continue
        d = Math.max(0, a.left - r.right)
    }
    far.push({ d, els })
  }
  far.sort((x, y) => x.d - y.d)
  for (const f of far) {
    if (f.d >= best.score) break
    const got = scored(from, a, f.els, dir)
    if (got.score < best.score) best = got
  }
  return best.el
}

function scored(current: HTMLElement, a: DOMRect, list: HTMLElement[], dir: Dir): { el: HTMLElement | null; score: number } {
  const ay = a.top + a.height / 2
  let best: HTMLElement | null = null
  let bestScore = Infinity
  for (const el of list) {
    if (el === current) continue
    const b = el.getBoundingClientRect()
    if (!b.width && !b.height) continue // not drawn
    const by = b.top + b.height / 2
    // left/right stay on the same line: at the end of a row the focus stops instead of jumping to the next one
    if ((dir === 'left' || dir === 'right') && (b.bottom <= a.top + 2 || b.top >= a.bottom - 2)) continue
    let main: number, cross: number
    switch (dir) {
      // across: the gap between the two along the other axis (0 when they overlap — a wide field under a narrow
      // button is right below it); ties go to the one starting nearest along that axis (a row of buttons under a
      // wide field: its first one)
      case 'right':
        if (b.left < a.right - 2) continue
        main = b.left - a.right
        cross = gap(a.top, a.bottom, b.top, b.bottom) + Math.abs(by - ay) * 0.1
        break
      case 'left':
        if (b.right > a.left + 2) continue
        main = a.left - b.right
        cross = gap(a.top, a.bottom, b.top, b.bottom) + Math.abs(by - ay) * 0.1
        break
      case 'down':
        if (b.top < a.bottom - 2) continue
        main = b.top - a.bottom
        cross = gap(a.left, a.right, b.left, b.right) + Math.abs(b.left - a.left) * 0.1
        break
      case 'up':
        if (b.bottom > a.top + 2) continue
        main = a.top - b.bottom
        cross = gap(a.left, a.right, b.left, b.right) + Math.abs(b.left - a.left) * 0.1
        break
    }
    const score = main + cross * 2.5
    if (score < bestScore) {
      bestScore = score
      best = el
    }
  }
  return { el: best, score: bestScore }
}

// enterScreen focuses the screen's remembered element, else its [data-autofocus], else the first focusable
// scroll false: the screen stays where it is (a window opens over it from the menu)
export function enterScreen(screen: Element | null, scroll = true) {
  if (!screen) return
  // a window has the focus (one opened over the app as it starts — the first run's question): it keeps it; the
  // screen gets it when the window closes (ensureFocus)
  const modal = document.querySelector('.modal')
  if (modal && current && modal.contains(current)) {
    pending = screen
    return
  }
  const last = remembered.get(screen)
  if (last && document.contains(last)) return focus(last, scroll)
  const el = screen.querySelector<HTMLElement>('[data-autofocus]') || screen.querySelector<HTMLElement>(SEL)
  if (el) return focus(el, scroll)
  pending = screen
  if (current && zoneOf(current) === 'side') blur() // a section was picked: the menu closes even before content arrives
}

// ensureFocus focuses the active screen when nothing visible has the focus (content arrived after the screen opened)
export function ensureFocus() {
  if (document.querySelector('.modal')) return
  const screen = activeScreen()
  const shown = current && document.contains(current) && (current.offsetParent !== null || current.getClientRects().length)
  if (!shown || (pending && pending === screen)) enterScreen(screen)
}

// walked: the screens the viewer has moved in since they were first entered
const walked = new WeakSet<Element>()

// rowsMoved: a screen's rows came or went (the viewer's own ones, with their documents or an answer late) — the focus
// was given to the first row there was, and the new one stood above it out of sight. Not walked yet: the focus goes to
// the top anew; walked: the focused poster stays where the eye has it, the page is moved at once, not slid.
export function rowsMoved(screen: Element | null) {
  if (!screen) return
  const inside = !!current && screen.contains(current)
  if (!walked.has(screen)) {
    remembered.delete(screen)
    if (inside && !document.querySelector('.modal')) enterScreen(screen)
    return
  }
  if (!inside || !current || !screen.classList.contains('active')) return
  const body = slider(screen)
  if (!body) return
  body.style.transition = 'none'
  reveal(current)
  body.getBoundingClientRect() // drawn there before the transition is back
  body.style.transition = ''
}

export function enterModal(modal: Element | null) {
  if (!modal) return
  const auto = modal.querySelector<HTMLElement>('[data-autofocus]')
  // a window with nothing picked for the focus opens at its top: its first button may be the one at its foot, and the
  // window could run down to it as it opened (a TV still goes to it: there the focus must be seen)
  focus(auto || modal.querySelector<HTMLElement>(SEL), !!auto || isTV)
}

const keys: Record<string, Dir> = { ArrowLeft: 'left', ArrowRight: 'right', ArrowUp: 'up', ArrowDown: 'down' }
const backCodes = new Set([8, 27, 461, 10009]) // Backspace, Escape, webOS and Tizen remotes
// isBackKey: the key is a Back (a remote's, the keyboard's)
export const isBackKey = (e: KeyboardEvent) => e.key === 'BrowserBack' || backCodes.has(e.keyCode)

// Back handlers stack up: a window over a window (a dialog opened from a dialog, the player's menu) takes Back first,
// and closing it gives Back to the one under it again.
const onBack: (() => boolean)[] = []
// pushBack lets a modal or the player take Back first (h returns true when it handled it); the function it returns
// takes that handler away (whatever was pushed after it stays)
export function pushBack(h: () => boolean): () => void {
  onBack.push(h)
  return () => {
    const i = onBack.lastIndexOf(h)
    if (i >= 0) onBack.splice(i, 1)
  }
}

let lastKeyBack = 0

// focused: the element with the focus now
export const focused = () => current

// backPress is the one Back: a window (a modal, the player's menus) takes it first; then the screen under this one;
// on a root screen (a section of the menu) it opens the menu, and in the open menu it closes it.
// It answers whether it did something: our Android app asks (window.__kinogoBack) and, when the menu is already
// open on a root screen (nothing left to go back to), offers to leave instead.
export function backPress(fromApp = false): boolean {
  const top = onBack[onBack.length - 1]
  if (top && top()) return true
  // the open menu closes first, on any screen (a deeper one too: Back must not take the screen away under it)
  if (current && zoneOf(current) === 'side') {
    if (fromApp && depth() <= 1) return false
    enterScreen(activeScreen())
    if (current && zoneOf(current) === 'side') blur()
    return true
  }
  if (depth() > 1) {
    back()
    return true
  }
  enterSide()
  return true
}

export function installNav() {
  // our Android app calls Back directly (history entries pushed before the first user gesture are skipped by the
  // WebView's back, so going through history.back() can do nothing right after the start)
  ;(window as any).__kinogoBack = () => backPress(true)
  // a screen entered while still loading gets the focus as soon as something focusable appears
  let queued = 0
  new MutationObserver(() => {
    if (!pending || queued) return
    queued = requestAnimationFrame(() => {
      queued = 0
      ensureFocus()
    })
  }).observe(document.body, { childList: true, subtree: true })
  // Keys: a held arrow moves at most once per 100 ms counted from the end of the previous move (a slow
  // box never queues up moves), separate presses are never throttled; OK acts on release — holding it does not
  // repeat the click, and a hold of 800 ms is a long press ("longpress" on the focused element) instead.
  let lastMove = 0
  let okDown = false
  let okLong = false
  let okTimer = 0
  // plain: a link or a button outside the remote's focus reached with Tab (a browser): Enter is the browser's own there
  const plain = (t: HTMLElement | null) => {
    const el = !isTV && t && t.closest ? t.closest('a[href], button, select, summary') : null
    return !!el && el !== current && !el.closest('[data-f]')
  }
  const enterTarget = (typing: boolean) => {
    // in the player Enter is play/pause unless a player button has the focus
    if (document.querySelector('.player') && !(current && current.closest('.player, .modal'))) return null
    return current && !typing && document.contains(current) ? current : null
  }
  document.addEventListener('keyup', (e) => {
    if (keys[e.key]) lastMove = 0
    if (e.key !== 'Enter' || !okDown) return
    okDown = false
    clearTimeout(okTimer)
    if (okLong) return
    const t = e.target as HTMLElement
    const el = enterTarget(!!t && (t.tagName === 'INPUT' || t.tagName === 'TEXTAREA'))
    if (el) {
      e.preventDefault()
      el.click()
    }
  })
  document.addEventListener('keydown', (e) => {
    if (isTV) document.documentElement.classList.remove('pointer') // back to the remote
    const t = e.target as HTMLElement
    const typing = t && (t.tagName === 'INPUT' || t.tagName === 'TEXTAREA')
    if (keys[e.key]) {
      // in a text field left/right move the caret; at the field's edge they leave it (Left at the start -> the menu)
      if (typing && (e.key === 'ArrowLeft' || e.key === 'ArrowRight')) {
        const f = t as HTMLInputElement
        const len = f.value.length
        const start = f.selectionStart ?? 0
        const end = f.selectionEnd ?? len
        const edge = e.key === 'ArrowLeft' ? start === 0 && end === 0 : start === len && end === len
        if (!edge) return
      }
      // the player handles arrows, but in a window or a [data-nav] part of it (the files of a release to pick from)
      if (document.querySelector('.player') && !document.querySelector('.modal, .player [data-nav]')) return
      e.preventDefault()
      if (lastMove && performance.now() - lastMove < 100) return
      // a held key's repeat that waited out a frame held up: one press moved two posters on after it
      if (e.repeat && performance.now() - e.timeStamp > 150) return
      stepping = true // a key's step: the background may take the title's frame
      try {
        move(keys[e.key])
      } finally {
        stepping = false
      }
      lastMove = performance.now()
      return
    }
    if (e.key === 'Enter') {
      if (plain(t)) return
      const el = enterTarget(typing)
      if (!el) return
      e.preventDefault() // no native click: it comes on release
      if (e.repeat || okDown) return
      okDown = true
      okLong = false
      okTimer = window.setTimeout(() => {
        okLong = true
        el.dispatchEvent(new CustomEvent('longpress', { bubbles: true }))
      }, 800)
      return
    }
    if (e.key === 'BrowserBack' || backCodes.has(e.keyCode)) {
      if (typing && e.keyCode === 8) return
      e.preventDefault()
      lastKeyBack = performance.now()
      // in our Samsung TV app, Back with nothing left to go back to leaves the app (like our Android app)
      if (!backPress(framed) && framed) tvShell.exit()
    }
  })
  // the browser's Back and the Android app's Back come as history steps; a Back key that also moved the history
  // (a WebView that sends both) counts once
  setHistoryBack(() => {
    if (performance.now() - lastKeyBack > 400) backPress()
  })
  if (isTV) {
    // TV in a browser: the wheel steps lines (one step per 200 ms), shift or a sideways wheel steps along a line
    let lastWheel = 0
    document.addEventListener('wheel', (e) => {
      if (document.querySelector('.player') || (e.target as HTMLElement).closest('.modal__box')) return
      e.preventDefault()
      const now = performance.now()
      if (now - lastWheel < 200) return
      lastWheel = now
      const side = e.shiftKey || Math.abs(e.deltaX) > Math.abs(e.deltaY)
      const d = side ? e.deltaX || e.deltaY : e.deltaY
      if (d) move(side ? (d > 0 ? 'right' : 'left') : d > 0 ? 'down' : 'up')
    }, { passive: false })
    // TV: an air mouse / pointer moves the focus too — only on a real move: content scrolling under a still
    // pointer also fires mouse events and must not steal the focus from the remote
    let mx = -1, my = -1
    document.addEventListener('mousemove', (e) => {
      if (e.clientX === mx && e.clientY === my) return
      mx = e.clientX
      my = e.clientY
      document.documentElement.classList.add('pointer') // the pointer is in use: show its buttons
      const target = e.target as HTMLElement
      const el = target.closest<HTMLElement>(SEL)
      const open = document.documentElement.classList.contains('side-open')
      if (mx <= 4 && !open) return enterSide() // the hidden menu: the left screen edge opens it
      if (target.closest('.side')) {
        // inside the menu only while it is open (not while it slides away after a pick)
        if (open && el && el !== current) focus(el, false)
        return
      }
      if (open) {
        // the pointer left the menu: close it, the focus goes back to the screen
        enterScreen(activeScreen())
        if (current && zoneOf(current) === 'side') blur()
      }
      if (el && el !== current) focus(el, false)
    })
  } else {
    // desktop: the focus ring only while the keyboard is in use; the mouse has :hover
    document.addEventListener('mousedown', () => document.documentElement.classList.remove('kbd'))
    // keyboard mode only for keys that move or act: a modifier (Win, Alt, Ctrl, Shift), a system key or a shortcut
    // (Alt+Tab, Win+…) must not light up the focused row
    document.addEventListener('keydown', (e) => {
      if (e.metaKey || e.altKey || e.ctrlKey || ['Meta', 'OS', 'Alt', 'AltGraph', 'Control', 'Shift', 'CapsLock', 'ContextMenu'].includes(e.key)) return
      document.documentElement.classList.add('kbd')
    }, true)
  }
}
