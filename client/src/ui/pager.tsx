// usePages: a long list shown a page at a time (perPage). rows goes on the element around the rows: a turned page
// gives its first row the focus (and the screen scrolls up to it); Pager is the numbers under them
import { useLayoutEffect, useRef, useState } from 'preact/hooks'
import { focus } from '../nav'
import { pages, perPage } from '../userlist'

export function usePages<T>(list: T[]) {
  const [page, setPage] = useState(1)
  const rows = useRef<HTMLDivElement>(null)
  const turned = useRef(false)
  useLayoutEffect(() => {
    if (!turned.current) return
    turned.current = false
    focus(rows.current?.querySelector<HTMLElement>('[data-f]') || null)
  }, [page])
  const last = Math.max(1, Math.ceil(list.length / perPage))
  const at = Math.min(page, last) // a shorter list than when the page was turned
  const from = (at - 1) * perPage
  const shown = list.slice(from, from + perPage)
  return {
    rows, last, at, shown,
    count: !list.length ? 'Никого не нашлось' : last > 1 ? `${from + 1}–${from + shown.length} из ${list.length}` : `Найдено: ${list.length}`,
    first: () => setPage(1), // another list: from its start
    turn: (p: number) => { turned.current = p !== at; setPage(p) },
  }
}

export function Pager({ last, at, turn }: { last: number; at: number; turn: (p: number) => void }) {
  if (last < 2) return null
  return (
    <div class="ufind__chips upages">
      {pages(last, at).map((p, i) => p ? (
        <button key={p} class={'chip' + (p === at ? ' chip--on' : '')} data-f tabIndex={-1} aria-label={'Страница ' + p} aria-current={p === at ? 'page' : undefined} onClick={() => turn(p)}>{p}</button>
      ) : <span key={'gap' + i} class="muted">…</span>)}
    </div>
  )
}
