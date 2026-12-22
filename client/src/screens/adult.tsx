// «Клубничка»: ThePornDB's scenes, films and JAV (modules/adult, through the master) and the adult trackers' releases
// of them. The section shows only for a viewer with an adult tracker on (the menu asks api.adultAccess); a children's
// profile never has it. Nothing of it goes to the history, the bookmarks or anybody else's service: «Смотреть» opens
// the watch screen with an item of no id (the player keeps no history then), searched on the adult trackers alone.
import { useEffect, useRef, useState } from 'preact/hooks'
import { api, type AdultCard, type AdultChoice, type AdultFilter, type AdultItem, type Item } from '../api'
import { go } from '../router'
import { useAmbient } from '../ui/ambient'
import { Behind } from '../ui/layer'
import { Button, Modal, MoreTile, Spinner, Strip } from '../ui/parts'
import { ErrorView } from '../ui/errors'

const kindTitle: Record<string, string> = { scenes: 'Сцены', jav: 'JAV', movies: 'Фильмы' }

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

// FilterBar: the section of the adult tracker and ThePornDB's tag, each a button that opens the list of what there is
// (how many of it beside the name, of the other one chosen); the rows change on «Показать», as in the catalog. Nothing
// to choose from (a master that does not know the filters) — no bar
function FilterBar({ shown, show }: { shown: AdultFilter; show: (f: AdultFilter) => void }) {
  const [f, set] = useState<AdultFilter>(shown) // what is chosen, not shown yet
  const [has, setHas] = useState<{ cats: AdultChoice[]; tags: AdultChoice[] } | null>(null)
  const [ask, setAsk] = useState<'cat' | 'tag' | null>(null)
  const catTitle = useRef('') // the chosen section's name: it may have nothing of the tag chosen after it
  useEffect(() => {
    let on = true
    api.adultFilters(f).then((r) => { if (on) setHas(r) }, () => {})
    return () => { on = false }
  }, [f.cat, f.tag])
  if (!has || (!has.cats.length && !has.tags.length && !f.cat && !f.tag)) return null
  const chosen = has.cats.find((c) => c.id === f.cat)
  if (chosen) catTitle.current = chosen.title
  const chip = (what: 'cat' | 'tag', k: string, v: string, any: string) => (
    <button class={'btn fchip' + (v ? ' fchip--set' : '')} data-f tabIndex={-1} onClick={() => setAsk(what)}>
      <span class="fchip__k">{k}</span><span class="fchip__v">{v || any}</span>
    </button>
  )
  const options = ask === 'cat' ? has.cats : has.tags
  const current = (ask === 'cat' ? f.cat : f.tag) || ''
  const pick = (id: string) => {
    setAsk(null)
    set(ask === 'cat' ? { ...f, cat: id } : { ...f, tag: id })
  }
  return (
    <>
      <h2 class="catalog__title">Подборка</h2>
      <div class="fbar adult__filters" data-line>
        {has.cats.length || f.cat ? chip('cat', 'Категория', f.cat ? catTitle.current || f.cat : '', 'Все') : null}
        {has.tags.length || f.tag ? chip('tag', 'Тег', f.tag || '', 'Любой') : null}
        <Button primary onClick={() => show(f)}>Показать</Button>
      </div>
      {ask ? (
        <Modal settings wide title={ask === 'cat' ? 'Категория PornoLab' : 'Тег'} onClose={() => setAsk(null)}>
          <div class="adult__choices">
            <Button primary={!current} autofocus={!current} onClick={() => pick('')}>{ask === 'cat' ? 'Все' : 'Любой'}</Button>
            {options.map((o) => (
              <Button key={o.id} primary={o.id === current} autofocus={o.id === current} onClick={() => pick(o.id)}>
                {o.title}<span class="adult__count">{o.items}</span>
              </Button>
            ))}
          </div>
        </Modal>
      ) : null}
    </>
  )
}

// AdultHome: the section's rows (its search is the top bar's magnifier here) — scenes, JAV and films
// that have a release on the adult tracker, the newest released first; of a section and a tag when chosen (tag: opened
// by a card's tag)
export function AdultHome({ active, tag }: { active: boolean; tag?: string }) {
  const glow = useAmbient(active)
  const [f, setF] = useState<AdultFilter>({ tag })
  const [rows, setRows] = useState<{ id: string; title: string; items: AdultItem[] }[] | null>(null)
  const [error, setError] = useState<unknown>(null)
  useEffect(() => {
    let on = true
    setRows(null)
    setError(null)
    api.adultHome(f).then((r) => { if (on) setRows(r.rows.filter((x) => x.items.length)) }, (e) => { if (on) setError(e) })
    return () => { on = false }
  }, [f.cat, f.tag])
  const by = f.cat || f.tag ? f : undefined
  return (
    <div class="page adult">
      <FilterBar shown={f} show={setF} />
      {error ? <ErrorView e={error} /> : !rows ? <Spinner /> : rows.map((r, i) => (
        <Strip key={r.id} title={r.title}>
          {r.items.map((x, n) => <AdultTile key={x.kind + x.id} x={x} autofocus={i === 0 && n === 0} onFocus={(x) => glow(asItem(x))} />)}
          {!by || r.items.length >= 40 ? (
            <MoreTile onClick={() => go({ name: 'adultList', kind: r.id, title: (kindTitle[r.id] || r.title) + (f.tag ? ' · ' + f.tag : ''), by })} />
          ) : null}
        </Strip>
      ))}
      {rows && !rows.length ? <div class="muted">{by ? 'С раздачами такого пока нет.' : 'Пока пусто: мастер-база ещё не сопоставила раздачи.'}</div> : null}
    </div>
  )
}

// AdultList: a kind's grid a page at a time — a search, a performer's scenes, a studio's; by: what has a release, of a
// section of the adult tracker and a tag
export function AdultList({ active, kind, title, q, performer, site, by }: { active: boolean; kind: string; title: string; q?: string; performer?: string; site?: number; by?: AdultFilter }) {
  const glow = useAmbient(active)
  const [page, setPage] = useState(1)
  const [res, setRes] = useState<{ items: AdultItem[]; page: number; pages: number } | null>(null)
  const [error, setError] = useState<unknown>(null)
  const [person, setPerson] = useState<{ name: string; photo?: string; bio?: string; facts?: [string, string][] } | null>(null)
  const box = useRef<HTMLDivElement>(null)
  useEffect(() => {
    setRes(null)
    api.adultList(kind, page, { q, performer, site, ...by }).then(setRes, setError)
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
  // a JAV title's name begins with its code, which has a line of its own under it
  const name = card && card.code ? c.title.replace(/^[A-Z0-9]+-\d+[A-Z]?\s*[:\-–—]\s*(?=\S)/i, '') : c.title
  const watch = () => {
    const search = card ? card.search : [item.title]
    if (!search.length) return
    const who = (card && card.cast ? card.cast.map((p) => p.name) : c.performers || []).concat(c.site || [])
    go({ name: 'watch', item: { id: '', type: 'movie', title: c.title, poster: c.poster, backdrop: c.backdrop, adult: search, adultWho: who } })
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
          <h1 class={'card__title' + (name.length > 60 ? ' card__title--long' : '')} title={c.title}>{name}</h1>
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
          {card && card.tags && card.tags.length ? (
            // a tag: what has a release and this tag
            <div class="adult__tags">
              {card.tags.slice(0, 24).map((t) => <button key={t} class="chip" data-f tabIndex={-1} onClick={() => go({ name: 'adult', tag: t })}>{t}</button>)}
            </div>
          ) : null}
          {item.release ? <div class="adult__release muted">Раздача: {item.release}</div> : null}
          {!card && !error ? <Spinner /> : null}
          {error ? <ErrorView e={error} /> : null}
        </div>
        {c.poster ? <div class="card__poster"><img src={c.poster} alt="" /></div> : null}
      </div>
      {card && card.cast && card.cast.length ? (
        <Strip title="Актёры" class="card__actors" listClass="card__actors-list">
          {card.cast.map((p) => <AdultPerson key={p.id + p.name} p={p} />)}
        </Strip>
      ) : null}
    </div>
  )
}

// AdultPerson: a performer's tile — their scenes on a click
function AdultPerson({ p }: { p: { id: string; name: string; photo?: string } }) {
  return (
    <div class="person" data-f tabIndex={-1} onClick={() => go({ name: 'adultList', kind: 'scenes', title: p.name, performer: p.id })}>
      <div class="person__photo"><span class="person__ini">{p.name.split(/\s+/).slice(0, 2).map((w) => w[0]).join('').toUpperCase()}</span>
        {p.photo ? <img src={p.photo} decoding="async" alt="" onError={(e) => { e.currentTarget.style.visibility = 'hidden' }} /> : null}</div>
      <div class="person__name">{p.name}</div>
    </div>
  )
}

type Found = Awaited<ReturnType<typeof api.adultSearch>>

// AdultSearch: the section's own search, a screen of its own — performers, studios, scenes, films and JAV found, a row
// each. Nothing of it is kept (no «Вы искали»: the section leaves no history)
export function AdultSearch({ active }: { active: boolean }) {
  const glow = useAmbient(active, true)
  const [text, setText] = useState('')
  const [found, setFound] = useState<Found | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const timer = useRef(0)
  const seq = useRef(0)
  const run = (t: string) => {
    clearTimeout(timer.current)
    const n = ++seq.current
    setBusy(true)
    setError('')
    api.adultSearch(t).then((r) => { if (n === seq.current) { setFound(r); setBusy(false) } },
      (e) => { if (n === seq.current) { setFound(null); setBusy(false); setError(String(e.message || e)) } })
  }
  // typing waits 1.5 s after the last letter (ThePornDB is asked five times a search); Enter searches at once
  useEffect(() => {
    clearTimeout(timer.current)
    const t = text.trim()
    if (!t) {
      seq.current++
      setFound(null)
      setBusy(false)
      return
    }
    timer.current = window.setTimeout(() => run(t), 1500)
  }, [text])
  const t = text.trim()
  const more = (kind: string, title: string) => go({ name: 'adultList', kind, title: title + ': ' + t, q: t })
  const rows: [string, string, AdultItem[]][] = found ? [['scenes', 'Сцены', found.scenes], ['movies', 'Фильмы', found.movies], ['jav', 'JAV', found.jav]] : []
  const empty = found && !found.performers.length && !found.sites.length && rows.every(([, , l]) => !l.length)
  return (
    <div class="page adult">
      <input class="search__input" data-f data-autofocus placeholder="Сцена, актриса, студия, код JAV" value={text}
        onInput={(e) => setText((e.target as HTMLInputElement).value)} onKeyDown={(e) => { if (e.key === 'Enter' && t) run(t) }} />
      {busy ? <Spinner /> : null}
      {error ? <div class="error">Поиск не удался: {error}</div> : null}
      {empty && !busy ? <div class="muted">Ничего не нашлось</div> : null}
      {found && !busy ? (
        <>
          {found.performers.length ? (
            <Strip title="Актрисы и актёры">{found.performers.map((p) => <AdultPerson key={p.id} p={p} />)}</Strip>
          ) : null}
          {found.sites.length ? (
            <Strip title="Студии">
              {found.sites.map((s) => (
                <div key={s.id} class="adult__studio" data-f tabIndex={-1} onClick={() => go({ name: 'adultList', kind: 'scenes', title: s.name, site: s.id })}>
                  <div class="adult__studio-logo">{s.logo ? <img src={s.logo} decoding="async" alt="" onError={(e) => { e.currentTarget.style.display = 'none' }} /> : null}</div>
                  <div class="person__name">{s.name}</div>
                </div>
              ))}
            </Strip>
          ) : null}
          {rows.map(([kind, title, items]) => items.length ? (
            <Strip key={kind} title={title}>
              {items.map((x) => <AdultTile key={x.kind + x.id} x={x} onFocus={(x) => glow(asItem(x))} />)}
              {items.length >= 20 ? <MoreTile onClick={() => more(kind, title)} /> : null}
            </Strip>
          ) : null)}
        </>
      ) : null}
    </div>
  )
}
