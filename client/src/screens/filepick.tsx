// FilePick: a release with several videos (a season, a few films) — which one to play. A row a file: the episode's
// frame with how far it was watched under it, its number, name and plot (the catalog's), the file's name, its length and
// what is left (or its size); «Продолжить» on top for the episode left halfway. A long press marks one watched or
// takes it out of the watched (ui/watched.tsx). A release of several seasons shows one at a time, chosen by tabs
// over the list (a long pack is not scrolled through); files without a season marker go under «Другое».
import { memo } from 'preact/compat'
import { useEffect, useRef, useState } from 'preact/hooks'
import { api, img, sizeText, type Episode, type Item, type TorrentFile } from '../api'
import { focus } from '../nav'
import { episodes, timecodes } from '../store'
import { Button } from '../ui/parts'
import { Check, longPress, MarkMenu, WatchBar } from '../ui/watched'

function clock(t: number) {
  const h = Math.floor(t / 3600), m = Math.floor((t % 3600) / 60), s = Math.floor(t % 60)
  return (h ? h + ':' + String(m).padStart(2, '0') : String(m)) + ':' + String(s).padStart(2, '0')
}

// a file's own name without its folders and extension
const bare = (f: TorrentFile) => (f.path || f.name).split('/').pop()!.replace(/\.[a-z0-9]{2,4}$/i, '')

// current: the file playing (the player's «Серии»): marked, focused, no «Продолжить» over it
type Props = {
  item: Item; hash: string; files: TorrentFile[]; season?: number; from: string; note?: string; current?: number; onChoose: (id: number) => void
}

// FilePick drawn again only when what it shows changes — not at each render of the player under it (its clock, the
// download's numbers): a long list on a box felt every one. onChoose is taken the latest, through a ref
export const FilePick = memo(FilePickList, (a, b) => a.item === b.item && a.hash === b.hash && a.files === b.files &&
  a.season === b.season && a.from === b.from && a.note === b.note && a.current === b.current)

function FilePickList(props: Props) {
  const { item, hash, files, season, from, note, current } = props
  const chooseRef = useRef(props.onChoose)
  chooseRef.current = props.onChoose
  const onChoose = (id: number) => chooseRef.current(id)
  const tv = item.type === 'tv'
  const [eps, setEps] = useState<Map<string, Episode>>(new Map())
  const [menu, setMenu] = useState<TorrentFile | null>(null)
  const [, redraw] = useState(0)
  const box = useRef<HTMLDivElement>(null)
  const seOf = (f: TorrentFile): [number, number] => [f.season || season || 0, f.episode || 0]

  // the catalog's episodes of the seasons in the release: their names, frames and lengths
  useEffect(() => {
    if (!tv || !item.id) return
    const seasons = [...new Set(files.map((f) => seOf(f)[0]).filter((s) => s > 0))]
    Promise.all(seasons.map((s) => api.season(item.id, s).then((r) => r.episodes.map((e) => [s + ':' + e.n, e] as const), () => [])))
      .then((all) => setEps(new Map(all.flat())))
  }, [])

  // the focus to «Продолжить» (or the first file) as the list opens: what had it (the releases) is gone
  useEffect(() => {
    const el = box.current
    if (el) focus(el.querySelector<HTMLElement>('[data-autofocus]') || el.querySelector<HTMLElement>('[data-f]'))
  }, [])

  const rows = files.map((f) => {
    const [s, e] = seOf(f)
    const ep = s && e ? eps.get(s + ':' + e) : undefined
    const mark = tv && s && e ? episodes.get(item, s, e) : undefined
    const tc = timecodes.get(hash, f.id)
    // how far: the episode's mark (any release, any device), else this file's resume point
    const part = tv && s && e && mark ? episodes.part(item, s, e) : tc && tc.d > 0 ? Math.min(1, tc.t / tc.d) : 0
    const t = mark && !mark.done ? mark.t : tc ? tc.t : 0
    const d = mark && mark.d ? mark.d : tc ? tc.d : ep && ep.runtime ? ep.runtime * 60 : 0
    const title = ep ? `${e}. ${ep.name}` : e ? `Серия ${e}` : bare(f)
    return { f, s, e, ep, part, t, d, at: Math.max(mark ? mark.at : 0, tc ? tc.at : 0), title }
  })
  const seasons = new Set(rows.map((r) => r.s).filter(Boolean))
  // the seasons' tabs: more than one season (or seasons and files of none, which go under «Другое», key 0)
  const tabs = [...new Set(rows.map((r) => r.s))].sort((a, b) => (a || 1e9) - (b || 1e9))
  const split = tabs.length > 1
  // «Продолжить»: the one left halfway most lately; none — the one after the last watched through
  const half = current !== undefined ? undefined : rows.filter((r) => r.part > 0 && r.part < 1 && r.t > 30).sort((a, b) => b.at - a.at)[0]
  const lastDone = rows.reduce((at, r, i) => (r.part >= 1 ? i : at), -1)
  const nextUp = current === undefined && !half && lastDone >= 0 && lastDone < rows.length - 1 ? rows[lastDone + 1] : undefined
  // the season shown first: the file playing, else the one «Продолжить»/«Дальше» leads to, else the first
  const lead = rows.find((r) => r.f.id === current) || half || nextUp
  const [shown, setShown] = useState<number>(lead ? lead.s : tabs[0])
  const list = split ? rows.filter((r) => r.s === shown) : rows
  const minutes = (sec: number) => Math.max(1, Math.round(sec / 60)) + ' мин'

  const markDone = (r: (typeof rows)[number]) => {
    if (tv && r.s && r.e) episodes.done(item, r.s, r.e)
    timecodes.remove(hash, r.f.id)
    redraw((n) => n + 1)
    window.dispatchEvent(new Event('kg-seen')) // the posters' checks
  }
  const markClear = (r: (typeof rows)[number]) => {
    if (tv && r.s && r.e) episodes.clear(item, r.s, r.e)
    timecodes.remove(hash, r.f.id)
    redraw((n) => n + 1)
    window.dispatchEvent(new Event('kg-seen')) // the posters' checks
  }
  const menuRow = menu ? rows.find((r) => r.f.id === menu.id) : undefined

  return (
    <div class="fpick" ref={box} data-nav data-slide>
      <div class="fpick__body">
      <h1 class="fpick__title">{item.title}{seasons.size === 1 ? ' · Сезон ' + [...seasons][0] : ''}</h1>
      <div class="muted fpick__sub">{files.length} видео в раздаче · {from}</div>
      {note ? <div class="muted fpick__sub">{note}</div> : null}
      {half || nextUp ? (
        <div class="fpick__top" data-line>
          {half ? <Button primary autofocus icon="▶" onClick={() => onChoose(half.f.id)}>{`Продолжить: ${half.title} с ${clock(half.t)}`}</Button>
            : nextUp ? <Button primary autofocus icon="▶" onClick={() => onChoose(nextUp.f.id)}>{`Дальше: ${nextUp.title}`}</Button> : null}
        </div>
      ) : null}
      {split ? (
        <div class="fpick__tabs tabsrow" data-line>
          {tabs.map((n) => (
            <button key={n} class={'tab' + (n === shown ? ' tab--on' : '')} data-f tabIndex={-1} onClick={() => setShown(n)}>
              {n ? 'Сезон ' + n : 'Другое'}<span class="tab__n">{rows.filter((r) => r.s === n).length}</span>
            </button>
          ))}
        </div>
      ) : null}
      <div class="fpick__list" key={split ? shown : 0}>
        {list.map((r, i) => (
          <button key={r.f.id} class={'fpick__row' + (r.f.id === current ? ' fpick__row--now' : '')} data-f tabIndex={-1} data-line
            data-autofocus={(current !== undefined ? r.f.id === current : !half && !nextUp && i === 0) ? '' : undefined}
            onClick={() => onChoose(r.f.id)} ref={longPress(() => setMenu(r.f))}
            onContextMenu={(e) => { e.preventDefault(); setMenu(r.f) }}>
            <div class="fpick__img">
              {r.ep && r.ep.still ? <img src={img('w300', r.ep.still)} alt="" decoding="async" />
                : item.backdrop ? <img class="fpick__fill" src={img('w300', item.backdrop)} alt="" decoding="async" /> : null}
              {r.part >= 1 ? <Check small /> : null}
              <WatchBar part={r.part} />
            </div>
            <div class="fpick__main">
              <div class="fpick__name">{r.title}{r.f.id === current ? <span class="fpick__now">сейчас</span> : null}</div>
              {r.ep && r.ep.overview ? <div class="fpick__plot">{r.ep.overview}</div> : null}
              <div class="fpick__file">{bare(r.f)}</div>
            </div>
            <div class="fpick__side">
              <div class="fpick__len">{r.d ? minutes(r.d) : sizeText(r.f.size)}</div>
              <div class="muted">{r.part >= 1 ? 'просмотрено' : r.part > 0 && r.d ? 'осталось ' + minutes(r.d - r.t) : r.d ? sizeText(r.f.size) : ''}</div>
            </div>
          </button>
        ))}
      </div>
      {menu && menuRow ? (
        <MarkMenu title={menuRow.title} part={menuRow.part} onDone={tv && menuRow.s && menuRow.e ? () => markDone(menuRow) : undefined}
          onClear={() => markClear(menuRow)} onClose={() => setMenu(null)} />
      ) : null}
      </div>
    </div>
  )
}
