// useAmbient: the focused title's frame (or poster) behind a screen of posters — main.tsx Ambient draws it. While
// the screen is the one shown the background is on; glow(item) is the posters' onFocus. An event, no state: the
// screen does not draw again when the focus moves.
import { useEffect, useRef } from 'preact/hooks'
import { img, rowPoster, type Item } from '../api'
import { isTV } from '../platform'
import { viewerStep } from '../nav'

// a phone or a tablet (a finger, no hover): no title's frame — no focus to rest there, a touch or a scroll set it
// anywhere and the screen flashed with whatever it fell on; the ground (the gradient) alone
const touch = !isTV && typeof matchMedia === 'function' && matchMedia('(hover: none) and (pointer: coarse)').matches

// the frame follows the steps of the remote's or the keyboard's arrows (nav's viewerStep); on a TV also the poster the
// screen itself put the focus on when it came in (its first, or the one the viewer left it on): the screen's frame at
// once, not after a step away and back. In a browser only the arrows: a screen opened with the mouse stays on its
// ground (the first title's frame came up by itself, nobody chose it); a mouse over the posters changes nothing

// keep: a screen with no frames of its own (Settings) keeps the one behind it — not faded to the ground
export function useAmbient(active: boolean, keep = false): (i: Item) => void {
  const shown = useRef(active)
  shown.current = active
  const last = useRef<Item | null>(null) // the poster the focus rests on (the frame to come back to)
  const first = useRef(true) // no frame yet since the screen came in: the screen's own focus counts
  const send = (i: Item) => {
    // «Фон главной → Постер»: the poster (the row's own size, already loaded); else the frame, the poster without one
    const poster = document.documentElement.classList.contains('bg-poster') && i.poster
    window.dispatchEvent(new CustomEvent('kg-ambient', { detail: poster || !i.backdrop ? img(rowPoster(), i.poster) : img('w300', i.backdrop) }))
  }
  useEffect(() => {
    window.dispatchEvent(new CustomEvent('kg-ambient-on', { detail: active && keep ? 'keep' : active }))
    first.current = true
    // back on the screen: the frame of the poster it was left on, at once
    if (active && !touch && last.current) {
      first.current = false
      send(last.current)
    }
  }, [active])
  useEffect(() => () => { window.dispatchEvent(new CustomEvent('kg-ambient-on', { detail: false })) }, [])
  return (i: Item) => {
    if (!shown.current || touch || !(i.backdrop || i.poster)) return
    // the viewer's own step (the remote, the keyboard), or the screen's first focus as it comes in
    if (viewerStep() || (isTV && first.current)) {
      first.current = false
      last.current = i
      send(i)
    }
  }
}
