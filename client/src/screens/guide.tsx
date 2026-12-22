// The guide (the TV apps, TorrServer) inside the client, its menu and top bar in place: the same static page as at
// /apps. The page (client/public/apps/guide.js) hides its own header here, scrolls to its parts itself and hands the
// link to the site to us, so the frame adds nothing to the browser's history (router.ts mirrors the stack there).
import { useEffect, useRef } from 'preact/hooks'
import { section } from '../router'

export function Guide({ at }: { at?: string }) {
  const frame = useRef<HTMLIFrameElement>(null)
  useEffect(() => {
    const open = (e: MessageEvent) => {
      if (e.origin === location.origin && frame.current && e.source === frame.current.contentWindow && e.data === 'kg-home') section({ name: 'home' })
    }
    window.addEventListener('message', open)
    return () => window.removeEventListener('message', open)
  }, [])
  return <iframe ref={frame} class="guide-page" src={'/apps' + (at ? '#' + at : '')} title="Приложения и TorrServer" />
}
