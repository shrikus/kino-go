// Two interfaces: "tv" (Android boxes — Zidoo, Shield: big, remote control, focus everywhere) and "desktop"
// (a browser with a mouse: denser, hover, volume in the player; narrow screens get its compact variant).
// Detected once; ?mode=tv|desktop or the switch in Settings overrides it (remembered).
import { settings } from './store'

export type Mode = 'tv' | 'desktop'

function detect(): Mode {
  const ua = navigator.userAgent
  // our Android app: a box (no touch screen) is used with a remote, a tablet or a phone with the app — by touch
  if ((window as any).AndroidJS) return navigator.maxTouchPoints > 0 ? 'desktop' : 'tv'
  const tvish = /Android|Tizen|Web0S|webOS|SMART-TV|SmartTV|AFT[A-Z]|BRAVIA|SHIELD|Zidoo|Philips|Hisense/i.test(ua)
  return tvish && navigator.maxTouchPoints === 0 ? 'tv' : 'desktop'
}

function initial(): Mode {
  const params = new URLSearchParams(location.search)
  const q = params.get('mode')
  if (q) {
    // remembered, and dropped from the address so a later switch (reload) is not overridden by it
    params.delete('mode')
    const rest = params.toString()
    history.replaceState(history.state, '', location.pathname + (rest ? '?' + rest : '') + location.hash)
  }
  if (q === 'tv' || q === 'desktop') {
    localStorage.setItem('kg_mode', q)
    return q
  }
  const saved = localStorage.getItem('kg_mode')
  return saved === 'tv' || saved === 'desktop' ? saved : detect()
}

export const mode: Mode = initial()
// askMode: our Android app on a touch screen asks once how it is used (main.tsx FirstRun) — a phone, a tablet, or a
// TV box with a touch remote; TVs and boxes are always the remote's, browsers are told apart by themselves; never when
// the view was set (Settings, ?mode=)
export const askMode = (() => {
  try {
    if (!(window as any).AndroidJS || navigator.maxTouchPoints === 0) return false
    return !localStorage.getItem('kg_mode') && !localStorage.getItem('kg_mode_asked')
  } catch {
    return false
  }
})()
export const isTV = mode === 'tv'
// inBrowser: a computer's or a phone's browser — not a TV, not one of our apps: the guides to the apps are for it
export const inBrowser = !isTV && !(window as any).AndroidJS && window.parent === window
// onComputer: a browser with a mouse, not a phone or a tablet (a laptop's touch screen is still a computer)
export const onComputer = inBrowser && matchMedia('(hover: hover) and (pointer: fine)').matches

// modeAnswered: the device's answer to the first question — kept; a reload only when the view changes
export function modeAnswered(m: Mode) {
  localStorage.setItem('kg_mode_asked', '1')
  if (m !== mode) setMode(m)
  else localStorage.setItem('kg_mode', m)
}

export function setMode(m: Mode | 'auto') {
  if (m === 'auto') localStorage.removeItem('kg_mode')
  else localStorage.setItem('kg_mode', m)
  location.reload()
}

// "auto" follows the system's switch while the app is open
window.matchMedia('(prefers-color-scheme: light)').addEventListener?.('change', () => applyLook())

export function applyMode() {
  document.documentElement.classList.add('mode-' + mode)
  applyLook()
}

// applyLook applies the interface settings: size, animation, background pictures
export function applyLook() {
  const s = settings.get()
  const html = document.documentElement
  const light = s.theme === 'light' || (s.theme === 'auto' && window.matchMedia('(prefers-color-scheme: light)').matches)
  html.classList.toggle('theme-light', light)
  document.querySelector('meta[name="theme-color"]')?.setAttribute('content', light ? '#f3f4f6' : '#0e1014')
  html.style.setProperty('--ui-scale', String(s.scale))
  html.classList.toggle('no-anim', !s.animation)
  html.classList.toggle('no-backdrops', !s.backdrops)
  html.classList.toggle('no-card-poster', s.cardPoster === false)
  html.classList.toggle('no-beauty', s.beauty === false)
  // behind the home screen and the sections: the focused title's frame blurred (the default), its poster blurred
  // (bg-poster: the same layer, another picture), a gradient, or dark
  html.classList.toggle('bg-blur', !s.bg || s.bg === 'blur' || s.bg === 'poster')
  html.classList.toggle('bg-poster', s.bg === 'poster')
  html.classList.toggle('bg-gradient', s.bg === 'gradient')
  html.classList.toggle('side-glass', s.sideBg === 'glass') // a TV's side menu: see-through
  html.classList.toggle('side-blur', s.sideBg === 'blur') // see-through and blurred
  html.style.setProperty('--bg-dim', String(bgDim()))
  html.style.setProperty('--card-dim', String(cardDim()))
  fitPosters()
}

// fitPosters: on a TV a row of posters shows whole ones only — as many as come nearest at their own width (11.5rem,
// 1.3rem apart, 3rem from the screen's edges), widened or narrowed a little to fill the line; a sixth cut at the
// right edge read as a mistake. The interface size changes how many.
function fitPosters() {
  const html = document.documentElement
  if (!html.classList.contains('mode-tv')) {
    html.style.removeProperty('--tv-poster')
    return
  }
  const rem = parseFloat(getComputedStyle(html).fontSize) || 16
  const w = window.innerWidth / rem
  const gap = 1.3, pad = 3, own = 11.5
  const n = Math.max(3, Math.round((w - pad + gap) / (own + gap)))
  html.style.setProperty('--tv-poster', ((w - 2 * pad - (n - 1) * gap) / n).toFixed(3) + 'rem')
}
window.addEventListener('resize', () => fitPosters())

// bgDim: how much of the full shade the frame behind the rows gets, 0..1 (Settings → Затемнение фона): the frame's own
// dimming (main.tsx dim) and the shade over it (style.css .ambient::after) both scaled by it
export function bgDim() {
  const v = settings.get().bgDim
  return typeof v === 'number' && v >= 0 && v <= 100 ? v / 100 : 1
}

// cardDim: the same behind a card (Settings → Затемнение в карточке), on its own — a sharp frame there, not a blurred
// one: what suits the rows is far too bright behind a card: its backdrop's dimming (card.tsx dimTo), the light shade
// over it and the trailer's (style.css .card__shade::before, .card__trailer--on: --card-dim)
export function cardDim() {
  const v = settings.get().cardDim
  return typeof v === 'number' && v >= 0 && v <= 100 ? v / 100 : 1
}
