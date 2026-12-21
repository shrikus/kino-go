// «Клубничка»: ThePornDB's scenes, films and JAV (modules/adult, through the master) and the adult trackers' releases
// of them. The section shows only for a viewer with an adult tracker on (the menu asks api.adultAccess); a children's
// profile never has it. Nothing of it goes to the history, the bookmarks or anybody else's service: «Смотреть» opens
// the watch screen with an item of no id (the player keeps no history then), searched on the adult trackers alone.
import { useEffect, useRef, useState } from 'preact/hooks'
import { api, type AdultCard, type AdultItem, type Item } from '../api'
import { go } from '../router'
import { useAmbient } from '../ui/ambient'
import { Behind } from '../ui/layer'
import { Button, Modal, MoreTile, Spinner, Strip } from '../ui/parts'
import { ErrorView } from '../ui/errors'

const kindTitle: Record<string, string> = { fresh: 'Свежее на PornoLab', scenes: 'Сцены', jav: 'JAV', movies: 'Фильмы' }

const dateRu = (d?: string) => (d ? d.split('-').reverse().join('.') : '')
const minutes = (s?: number) => (s ? Math.round(s / 60) + ' мин' : '')

// asItem: the tile's frame behind the rows (ui/ambient.ts takes an Item)
const asItem = (x: AdultItem): Item => ({ id: 'adult-' + x.id, type: 'movie', title: x.title, poster: x.poster, backdrop: x.backdrop })

export function AdultTile({ x, onFocus, autofocus }: { x: AdultItem; onFocus?: (x: AdultItem) => void; autofocus?: boolean }) {
  const sub = [x.site, dateRu(x.date)].filter(Boolean).join(' · ')
  return (
    <div class="poster adult__tile" data-f tabIndex={-1} data-autofocus={autofocus ? '' : undefined}
      onClick={() => go({ name: 'adultCard', item: x })} onFocus={() => onFocus && onFocus(x)}>
      <div class="poster__img">
        {x.poster ? <img src={x.poster} decoding="async" alt="" /> : null}
        <div class="poster__noimg"><span class="poster__noimg-icon" /><span class="poster__noimg-title">{x.title}</span></div>
        {x.kind === 'jav' ? <span class="poster__note">JAV</span> : x.kind === 'movies' ? <span class="poster__note">Фильм</span> : null}
      </div>
      <div class="poster__title">{x.title}</div>
      <div class="poster__year">{sub}</div>
      {x.performers && x.performers.length ? <div class="poster__role">{x.performers.slice(0, 3).join(', ')}</div> : null}
    </div>
  )
}

// AdultHome: the section's rows — the tracker's fresh releases ThePornDB knows, then ThePornDB's newest
export function AdultHome({ active }: { active: boolean }) {
  const glow = useAmbient(active)
  const [rows, setRows] = useState<{ id: string; title: string; items: AdultItem[] }[] | null>(null)
  const [error, setError] = useState<unknown>(null)
  const [text, setText] = useState('')
  useEffect(() => {
    api.adultHome().then((r) => setRows(r.rows), setError)
  }, [])
  const search = () => {
    const t = text.trim()
    if (t) go({ name: 'adultList', kind: 'scenes', title: 'Поиск: ' + t, q: t })
  }
  return (
    <div class="page adult">
      <h1 class="page__title">Клубничка</h1>
      <div class="adult__search" data-line>
        <input class="search__input" data-f placeholder="Сцена, актриса, студия" value={text}
          onInput={(e) => setText((e.target as HTMLInputElement).value)} onKeyDown={(e) => { if (e.key === 'Enter') search() }} />
        <Button onClick={search}>Найти</Button>
      </div>
      {error ? <ErrorView e={error} /> : !rows ? <Spinner /> : rows.map((r, i) => (
        <Strip key={r.id} title={r.title}>
          {r.items.map((x, n) => <AdultTile key={x.kind + x.id} x={x} autofocus={i === 0 && n === 0} onFocus={(x) => glow(asItem(x))} />)}
          <MoreTile onClick={() => go({ name: 'adultList', kind: r.id, title: kindTitle[r.id] || r.title })} />
        </Strip>
      ))}
      {rows && !rows.some((r) => r.items.length) ? <div class="muted">Пока пусто: мастер-база ещё не сопоставила свежие раздачи.</div> : null}
    </div>
  )
}

// AdultList: a kind's grid a page at a time — a search, a performer's scenes, a studio's
export function AdultList({ active, kind, title, q, performer, site }: { active: boolean; kind: string; title: string; q?: string; performer?: string; site?: number }) {
  const glow = useAmbient(active)
  const [page, setPage] = useState(1)
  const [res, setRes] = useState<{ items: AdultItem[]; page: number; pages: number } | null>(null)
  const [error, setError] = useState<unknown>(null)
  const [person, setPerson] = useState<{ name: string; photo?: string; bio?: string; facts?: [string, string][] } | null>(null)
  const box = useRef<HTMLDivElement>(null)
  useEffect(() => {
    setRes(null)
    api.adultList(kind, page, { q, performer, site }).then(setRes, setError)
    const el = box.current && box.current.closest('.screen__body')
    if (el) el.scrollTop = 0
  }, [page])
  useEffect(() => {
    if (performer) api.adultPerformer(performer).then(setPerson, () => {})
  }, [performer])
  return (
    <div class="page adult" ref={box}>
      <h1 class="page__title">{title}</h1>
      {person ? (
        <div class="adult__person">
          {person.photo ? <img class="adult__person-photo" src={person.photo} alt="" /> : null}
          <div>
            {(person.facts || []).map(([k, v]) => <div key={k} class="adult__fact"><span class="muted">{k}: </span>{v}</div>)}
            {person.bio ? <p class="adult__bio">{person.bio}</p> : null}
          </div>
        </div>
      ) : null}
      {res && res.pages > 1 ? <div class="muted page__hint">Страница {res.page} из {res.pages}</div> : null}
      {error ? <ErrorView e={error} /> : !res ? <Spinner /> : !res.items.length ? <div class="muted">Ничего не нашлось.</div> : (
        <div class="grid">
          {page > 1 ? <MoreTile label="Назад" arrow="←" onClick={() => setPage(page - 1)} /> : null}
          {res.items.map((x, n) => <AdultTile key={x.kind + x.id} x={x} autofocus={n === 0} onFocus={(x) => glow(asItem(x))} />)}
          {res.page < res.pages ? <MoreTile label="Дальше" arrow="→" onClick={() => setPage(page + 1)} /> : null}
        </div>
      )}
    </div>
  )
}

// AdultCardScreen: a scene's, a film's or a JAV title's card — the picture behind, what ThePornDB tells of it, its
// trailer, its performers; «Смотреть» — the adult trackers' releases of it
export function AdultCardScreen({ item, active }: { item: AdultItem; active: boolean }) {
  useAmbient(active, true)
  const [card, setCard] = useState<AdultCard | null>(null)
  const [error, setError] = useState<unknown>(null)
  const [trailer, setTrailer] = useState(false)
  const [plot, setPlot] = useState(false)
  useEffect(() => {
    api.adultItem(item.kind, item.id).then(setCard, setError)
  }, [item.kind, item.id])
  const c: AdultItem & Partial<AdultCard> = card || item
  const meta = [kindTitle[c.kind], c.site, dateRu(c.date), minutes(c.duration)].filter(Boolean)
  const watch = () => {
    const search = card ? card.search : [item.title]
    if (!search.length) return
    go({ name: 'watch', item: { id: '', type: 'movie', title: c.title, poster: c.poster, backdrop: c.backdrop, adult: search } })
  }
  return (
    <div class={'card' + (c.poster ? ' card--poster' : '')}>
      <Behind>
        {c.backdrop ? <img class="card__bg" src={c.backdrop} alt="" /> : null}
        <div class="card__shade" />
      </Behind>
      {trailer && card && card.trailer ? (
        <Modal bare onClose={() => setTrailer(false)}>
          <video class="adult__trailer" src={card.trailer} controls autoPlay playsInline data-f tabIndex={-1} />
        </Modal>
      ) : null}
      {plot && card && card.overview ? (
        <Modal title={c.title} wide onClose={() => setPlot(false)}>
          <div class="bio-full"><p class="bio-full__p" data-f tabIndex={-1}>{card.overview}</p></div>
        </Modal>
      ) : null}
      <div class={'card__top' + (c.poster ? ' card__top--poster' : '')} data-head>
        <div class="card__body">
          <h1 class="card__title">{c.title}</h1>
          {card && card.code ? <div class="card__orig">{card.code}</div> : null}
          <div class="card__meta"><span class="card__badge card__badge--age">18+</span>{meta.length ? <span>{meta.join(' · ')}</span> : null}</div>
          <div class="card__buttons" data-line data-entry>
            <Button primary autofocus icon="▶" onClick={watch}>Смотреть</Button>
            {card && card.trailer ? <Button icon="🎬" onClick={() => setTrailer(true)}>Трейлер</Button> : null}
            {card && card.overview ? <Button onClick={() => setPlot(true)}>Описание</Button> : null}
            {card && card.site_id && c.site ? (
              <Button onClick={() => go({ name: 'adultList', kind: c.kind, title: c.site || '', site: card.site_id })}>{c.site}</Button>
            ) : null}
          </div>
          {card && card.overview ? <p class="card__overview card__overview--clamp">{card.overview}</p> : null}
          {card && card.tags && card.tags.length ? <div class="adult__tags muted">{card.tags.slice(0, 24).join(' · ')}</div> : null}
          {item.release ? <div class="adult__release muted">Раздача: {item.release}</div> : null}
          {!card && !error ? <Spinner /> : null}
          {error ? <ErrorView e={error} /> : null}
        </div>
        {c.poster ? <div class="card__poster"><img src={c.poster} alt="" /></div> : null}
      </div>
      {card && card.cast && card.cast.length ? (
        <Strip title="Актёры" class="card__actors" listClass="card__actors-list">
          {card.cast.map((p) => (
            <div key={p.id + p.name} class="person" data-f tabIndex={-1}
              onClick={() => go({ name: 'adultList', kind: 'scenes', title: p.name, performer: p.id })}>
              <div class="person__photo"><span class="person__ini">{p.name.split(/\s+/).slice(0, 2).map((w) => w[0]).join('').toUpperCase()}</span>
                {p.photo ? <img src={p.photo} decoding="async" alt="" onError={(e) => { e.currentTarget.style.visibility = 'hidden' }} /> : null}</div>
              <div class="person__name">{p.name}</div>
            </div>
          ))}
        </Strip>
      ) : null}
    </div>
  )
}
