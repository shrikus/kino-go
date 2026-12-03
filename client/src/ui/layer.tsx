// The screen's layer: windows (Modal) and notes of a screen are drawn in a layer of their own beside its content, not
// inside it. On a TV a screen's content slides up and down with a transform (nav.ts, as Lampa does: composited, smooth
// on a weak box), and a transformed element holds its position: fixed descendants — a window would slide with the page.
// The layer is still the screen's: hidden with it when another screen covers it.
import { createContext, type ComponentChildren } from 'preact'
import { createPortal } from 'preact/compat'
import { useContext } from 'preact/hooks'

export const LayerCtx = createContext<HTMLElement | null>(null)
// BackCtx: the layer under a screen's content — its backdrop stays still there while the content slides (TV)
export const BackCtx = createContext<HTMLElement | null>(null)

// Behind: its children under the screen's content, still while the content scrolls or slides
export function Behind({ children }: { children: ComponentChildren }) {
  const back = useContext(BackCtx)
  return back ? createPortal(children as any, back) : <>{children}</>
}

// Layered: its children in the screen's layer (in place when there is none: the login, the app's own windows)
export function Layered({ children }: { children: ComponentChildren }) {
  const layer = useContext(LayerCtx)
  return layer ? createPortal(children as any, layer) : <>{children}</>
}
