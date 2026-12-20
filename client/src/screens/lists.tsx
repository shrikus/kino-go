// The side menu's lists: persons, the catalog of genres, releases (shown page by page) and the torrents
// TorrServer holds.
import { useAmbient } from '../ui/ambient'
import { useEffect, useRef, useState } from 'preact/hooks'
import { api, img, posterSize, rowPoster, sized, sizeText, type Genre, type Fact, type Item, type Kind, type KPPerson, type Person as P, type PersonPage, type Release, type TsTorrent } from '../api'
import { torr } from '../torr'
import { history, settings } from '../store'
import { go } from '../router'
import { isTV } from '../platform'
import { focus } from '../nav'
import { Button, FactTile, Modal, MoreTile, Poster, Row, Spinner, Strip } from '../ui/parts'
import { PosterView } from '../ui/posterview'
import { FilterBar } from './filter'

// Paged: one page of a paged screen — what it shows, whether there is a next one, how many pages there are (0: not
// known)
export type Paged<T> = { list: T[]; more: boolean; pages: number }

// gather: a screen's page made of `per` of the server's pages from `from` — the first says how many there are, the
// rest are asked together; a title twice (a list moving between pages) shown once
export async function gather<T>(from: number, per: number, load: (page: number) => Promise<{ list: T[]; more: boolean; pages?: number }>,
  key: (x: T) => string, offset = 0): Promise<Paged<T>> {
  const first = await load(from)
  const total = first.pages || 0
  const last = total ? Math.min(from + per, total) : from + per // the server's pages past this one's end
  const rest = first.more ? Array.from({ length: Math.max(0, last - from - 1) }, (_, i) => from + 1 + i) : []
  const all = [first, ...(await Promise.all(rest.map(load)))]
  const seen = new Set<string>()
  const list: T[] = []
  for (const r of all) for (const x of r.list) if (!seen.has(key(x))) { seen.add(key(x)); list.push(x) }
  return { list, more: all[all.length - 1].more, pages: total ? Math.ceil((total - offset) / per) : 0 }
}

// usePages: a screen shown page by page, «← Назад» and «Дальше →» its tiles (a grid growing as the remote ran down it
// showed the pictures coming in): the page asked for, the next one and its pictures fetched while this one is looked
// at, so it comes at once; a new page puts the focus on its first tile past «Назад» (first: its selector)
export function usePages<T>(load: (k: number) => Promise<Paged<T>>, picture: (x: T) => string, first: string) {
  const pages = useRef(new Map<number, Promise<Paged<T>>>())
  const [n, setN] = useState(0)
  const [shown, setShown] = useState<{ n: number; page: Paged<T> } | null>(null)
  const [error, setError] = useState('')
  const box = useRef<HTMLDivElement>(null)
  const fetchPage = (k: number): Promise<Paged<T>> => {
    let p = pages.current.get(k)
    if (!p) {
      p = load(k)
      p.catch(() => pages.current.delete(k)) // asked again next time
      pages.current.set(k, p)
    }
    return p
  }
  // the next page and its pictures, quietly (the browser keeps the pictures: they show at once)
  const warm = (k: number) => fetchPage(k).then((r) => { for (const x of r.list) { const u = picture(x); if (u) new Image().src = u } }, () => {})
  useEffect(() => {
    let alive = true
    setError('')
    fetchPage(n).then((page) => {
      if (!alive) return
      setShown({ n, page })
      if (page.more) warm(n + 1)
    }, (e) => alive && setError(String(e.message || e)))
    return () => { alive = false }
  }, [n])
  useEffect(() => {
    if (!shown || !box.current) return
    if (shown.n > 0 || isTV) focus(box.current.querySelector<HTMLElement>(first))
  }, [shown && shown.n])
  const page = shown && shown.n === n ? shown.page : null
  const total = page && page.pages > 1 ? page.pages : 0
  return { n, setN, shown, page, total, error, box }
}

// ---- persons ----

const PERSONS_PER = 4 // the server's pages (TMDB's 20 persons) on one page of the screen

// Persons: the popular persons page by page (80), as a section's row whole (RowList): «← Назад» first and «Дальше →»
// last in the grid; the next page and its photos are fetched while this one is looked at
export function Persons({ active }: { active: boolean }) {
  // the focused person's photo blurred behind, as the titles' frames elsewhere
  const glow = useAmbient(active)
  const lit = (p: P) => { if (p.photo) glow({ id: p.id, type: 'movie', title: p.name, poster: p.photo }) }
  const { n, setN, shown, page, total, error, box } = usePages<P>(
    (k) => gather(k * PERSONS_PER, PERSONS_PER, (x) => api.persons(x).then((r) => ({ list: r.persons, more: r.more, pages: r.pages })), (p) => String(p.id)),
    (p) => (p.photo ? img('w185', p.photo) : ''), '.person:not(.person--more)')
  return (
    <div class="page" ref={box}>
      <h1 class="page__title">Персоны</h1>
      {n > 0 || (shown && shown.page.more) ? <div class="muted page__hint">Страница {n + 1}{total ? ' из ' + total : ''}</div> : null}
      {error ? <div class="error">{error}</div> : !shown ? <Spinner /> : (
        <div class={'persons' + (page ? '' : ' grid--wait')}>
          {n > 0 ? <PersonMore label="Назад" arrow="←" onClick={() => setN(n - 1)} /> : null}
          {shown.page.list.map((p) => <PersonTile key={p.id} p={p} onFocus={lit} />)}
          {shown.page.more ? <PersonMore label="Дальше" arrow="→" onClick={() => setN(n + 1)} /> : null}
        </div>
      )}
    </div>
  )
}

// PersonMore: a person-sized tile of a paged grid — «← Назад», «Дальше →» (a round one, as the photos)
function PersonMore({ label, arrow, onClick }: { label: string; arrow: string; onClick: () => void }) {
  return (
    <div class="person person--more" data-f tabIndex={-1} onClick={onClick}>
      <div class="person__photo"><span class="poster__more">{label}<span class="poster__more-arrow">{arrow}</span></span></div>
    </div>
  )
}

// initials: a name's first letters (two words at most) — «Johanne Bernard» → «JB»
const initials = (name: string) => name.split(/[\s-]+/).filter(Boolean).slice(0, 2).map((w) => w[0]).join('').toUpperCase()

// PersonTile: a person's photo and name (and what they are known for, or their role in a title)
export function PersonTile({ p, kp, onFocus }: { p: P; kp?: string; onFocus?: (p: P) => void }) {
  // a person opens by TMDB's id (their page through the master), else Kinopoisk's (kp: "kp-…"; a Kinopoisk-only card kept
  // before the master gave it has it in their photo's address only: /m/ratings/kp/staff/{id}); one without either is
  // looked for by the name
  const inPhoto = !p.id && !kp && p.photo ? /^\/m\/ratings\/kp\/staff\/(\d+)$/.exec(p.photo) : null
  const kpId = kp || (inPhoto ? 'kp-' + inPhoto[1] : '')
  const open = () => {
    if (p.id || kpId) go({ name: 'person', id: p.id || kpId, title: p.name })
    else if (p.name) go({ name: 'search', text: p.name })
  }
  return (
    <div class="person" data-f tabIndex={-1} onClick={open} onFocus={() => onFocus && onFocus(p)}>
      {/* the initials under the photo: they show where there is none, or it does not come */}
      <div class="person__photo"><span class="person__ini">{initials(p.name)}</span>{p.photo ? <img src={img('w185', p.photo)} decoding="async" alt=""
        onError={(e) => { e.currentTarget.style.visibility = 'hidden' }} /> : null}</div>
      <div class="person__name">{p.name}</div>
      {p.known ? <div class="person__known">{p.known}</div> : null}
    </div>
  )
}

const dateRu = (d?: string) => (d ? d.split('-').reverse().join('.') : '')

// kpJobs: Kinopoisk's jobs as a filmography's tabs name them, in their order
const kpJobs: [string, string][] = [['ACTOR', 'Актёр'], ['DIRECTOR', 'Режиссёр'], ['WRITER', 'Сценарист'], ['PRODUCER', 'Продюсер'],
  ['OPERATOR', 'Оператор'], ['COMPOSER', 'Композитор'], ['DESIGN', 'Художник'], ['EDITOR', 'Монтажёр'], ['VOICE_MALE', 'Озвучка'],
  ['VOICE_FEMALE', 'Озвучка'], ['VOICE_DIRECTOR', 'Режиссёр дубляжа'], ['TRANSLATOR', 'Переводчик'], ['HIMSELF', 'Играет себя'],
  ['HERSELF', 'Играет себя'], ['HRONO_TITR_MALE', 'В хронике'], ['HRONO_TITR_FEMALE', 'В хронике']]

// kpPage: a Kinopoisk person as a person's page — their films by job (each the title here when KinoDB has it, else
// Kinopoisk's card), newest first
function kpPage(x: KPPerson): PersonPage {
  const female = x.sex === 'FEMALE'
  const roles: NonNullable<PersonPage['roles']> = []
  const byJob = new Map<string, Item[]>()
  for (const f of x.films || []) {
    const title = f.ru || f.en
    if (!title) continue
    const job = (kpJobs.find((j) => j[0] === f.job) || [f.job || '', ''])[1] || 'Другое'
    const it: Item = f.tmdb && f.type ? { id: f.tmdb, type: f.type, title, poster: f.poster && f.poster.startsWith('/') ? f.poster : '/m/ratings/kp/poster/' + f.kp }
      : { id: 'kp-' + f.kp, type: f.type || 'movie', title, poster: '/m/ratings/kp/poster/' + f.kp }
    if (f.en && f.en !== title) it.original = f.en
    if (f.year) it.year = String(f.year)
    if (f.rating) it.rating = f.rating
    if (f.role) it.role = f.role
    const l = byJob.get(job) || []
    if (!l.some((y) => y.id === it.id)) l.push(it)
    byJob.set(job, l)
  }
  for (const [title, items] of byJob) {
    items.sort((a, b) => Number(b.year || 0) - Number(a.year || 0))
    roles.push({ id: title, title, items })
  }
  return { id: x.kp, name: x.ru || x.en || '', original: x.ru && x.en && x.en !== x.ru ? x.en : undefined, photo: '/m/ratings/kp/staff/' + x.kp, born: x.birthday, died: x.death,
    place: x.birth_place, gender: x.sex ? (female ? 1 : 2) : undefined, rows: [], roles }
}

// kpLine: what Kinopoisk adds to a person's head — the height, the professions, the spouses
function kpLine(x: KPPerson): string[] {
  const out: string[] = []
  if (x.profession) out.push(x.profession)
  if (x.growth) out.push('Рост ' + (x.growth / 100).toFixed(2).replace('.', ',') + ' м')
  const sp = (x.spouses || []).filter((s) => s.name).map((s) => s.name + (s.divorced ? ' (' + ((s.reason || '').replace(/^\s*\(+|\)+\s*$/g, '').trim() || 'развод') + ')' : '') +
    (s.children ? ', ' + s.children + ' ' + (s.children === 1 ? 'ребёнок' : s.children < 5 ? 'ребёнка' : 'детей') : ''))
  if (sp.length) out.push((sp.length > 1 ? 'Супруги' : x.sex === 'FEMALE' ? 'Супруг' : 'Супруга') + ': ' + sp.join('; '))
  return out
}

// bioHead: a biography's paragraph "Главные награды:\n…" (the server's personBio: a heading on its line) as its
// heading and its text; null — a plain paragraph
function bioHead(x: string): [string, string] | null {
  const m = x.match(/^([^\n:]{2,50}):\n([\s\S]+)$/)
  return m ? [m[1], m[2]] : null
}

// BioText: the biography with its headings lit (in the text's own lines: the cut at a whole line stays true)
function BioText({ text }: { text: string }) {
  const ps = text.split(/\n\s*\n/).filter((x) => x.trim())
  return <>{ps.map((x, i) => {
    const h = bioHead(x.trim())
    return <span key={i}>{i ? '\n\n' : ''}{h ? <><span class="bio__head">{h[0]}</span>{'\n' + h[1]}</> : x.trim()}</span>
  })}</>
}

export function Person({ id, active }: { id: number | string; active: boolean }) {
  // Kinopoisk's person ("kp-…": a card's Kinopoisk people): their page from Kinopoisk alone
  const kpId = typeof id === 'string' && id.startsWith('kp-') ? Number(id.slice(3)) : 0
  const [kpp, setKpp] = useState<KPPerson | null>(null)
  // the focused title's frame behind, as on the home screen; till a title has the focus (the photo, the facts) the
  // frame it was opened with stays — not faded to the ground
  const glow = useAmbient(active, true)
  const [p, setP] = useState<PersonPage | null>(null)
  const [error, setError] = useState('')
  const [bio, setBio] = useState(false)
  // "Читать дальше" only when the biography is cut: what fits is shown whole. On a TV the cut biography is a stop of
  // the remote and OK opens it whole in a window, a paragraph a step (opened in place, a long one ran off the screen,
  // and a step down threw the page past it)
  const [bioWindow, setBioWindow] = useState(false)
  const [photoOpen, setPhotoOpen] = useState(false) // the photo full screen
  const bioRef = useRef<HTMLDivElement>(null)
  const [cut, setCut] = useState(false)
  const led = useRef(false) // the first focus taken to the biography (once a page)
  useEffect(() => {
    const el = bioRef.current
    if (!el) return
    const check = () => {
      // cut at a whole line: the CSS height (by the screen's) fell between two, and half a line showed above the button
      el.style.maxHeight = ''
      if (!bio) {
        const cs = getComputedStyle(el)
        const max = parseFloat(cs.maxHeight), lh = parseFloat(cs.lineHeight)
        if (max > 0 && lh > 0) {
          let lines = Math.max(1, Math.floor(max / lh + 0.01))
          // not cut on a heading («Главные награды» the last line, its text under the cut): cut before it, the blank
          // line above it too
          const top = el.getBoundingClientRect().top + parseFloat(cs.paddingTop || '0')
          for (const h of Array.from(el.querySelectorAll<HTMLElement>('.bio__head'))) {
            const at = Math.round((h.getBoundingClientRect().top - top) / lh) // the heading's line
            if (at < lines && at + 2 > lines && at - 1 >= 1) lines = at - 1
          }
          el.style.maxHeight = lines * lh + 'px'
        }
      }
      const isCut = el.scrollHeight > el.clientHeight + 2
      setCut(isCut)
      // a TV comes in at the page's top: on the photo (OK: full screen; lit yellow — the biography's light grey did
      // not show where the focus was), on the biography with no photo when it is cut (a stop: OK opens it whole), the
      // first row only with neither (a first focus there slid the page down past the head). The first focus, given
      // before the biography was measured, moves to it — not once the viewer has moved
      if (isTV && isCut && !bio && !led.current && !p?.photo) {
        led.current = true
        const a = document.activeElement as HTMLElement | null
        if (!a || a === document.body || (a.hasAttribute('data-autofocus') && a.closest('.person-page') === el.closest('.person-page'))) {
          requestAnimationFrame(() => focus(el.parentElement as HTMLElement))
        }
      }
    }
    check()
    window.addEventListener('resize', check)
    return () => window.removeEventListener('resize', check)
  }, [p && p.bio, bio])
  // Kinopoisk's facts of the person (Settings: «Знаете ли вы, что…», as a card's) and their Kinopoisk page (height,
  // spouses, Russian places)
  const [facts, setFacts] = useState<Fact[]>([])
  const [fact, setFact] = useState<Fact | null>(null)
  const showFacts = settings.get().cardFacts !== false
  useEffect(() => {
    setKpp(null)
    setFacts([])
    let alive = true
    if (kpId) {
      api.kpPerson(kpId).then((x) => {
        if (!alive) return
        setKpp(x)
        setFacts((x.facts || []).map((text) => ({ text })))
        setP(kpPage(x))
      }, (e) => alive && setError(String(e.message || e)))
      return () => { alive = false }
    }
    // asked together with the page, and the page shown with them: the lines they add came in under a page already
    // drawn and moved it. Kinopoisk slow (a person asked of it the first time): the page after 2.5 s, theirs when in
    const kp = api.personFacts(Number(id), '', '').catch(() => null)
    const take = (r: Awaited<typeof kp>) => {
      if (!alive || !r) return
      setFacts(r.facts)
      if (r.person) setKpp(r.person)
    }
    const late = new Promise<null>((res) => setTimeout(() => res(null), 2500))
    api.person(Number(id)).then(async (x) => {
      const r = await Promise.race([kp, late])
      if (!alive) return
      take(r)
      setP(x)
      if (!r) kp.then(take)
    }, (e) => alive && setError(String(e.message || e)))
    return () => { alive = false }
  }, [id])
  if (error) return <div class="page"><div class="error">{error}</div></div>
  if (!p) return <div class="page"><Spinner /></div>
  const born = p.gender === 1 ? 'Родилась ' : p.gender === 2 ? 'Родился ' : 'Дата рождения: '
  const died = p.gender === 1 ? 'умерла ' : p.gender === 2 ? 'умер ' : 'дата смерти: '
  // the places Kinopoisk's (Russian) before TMDB's (English); where they died, Kinopoisk's alone
  const place = (kpp && kpp.birth_place) || p.place || ''
  const deathPlace = kpp && kpp.death_place && p.died ? 'место смерти: ' + kpp.death_place : ''
  const life = [p.born ? born + dateRu(p.born) : '', p.died ? died + dateRu(p.died) : '', place, deathPlace].filter(Boolean).join(' · ')
  return (
    <div class="person-page">
      {/* the page's head (nav: data-head) — the photo, the biography and the first row: while a step there stays in
          sight with the page at its top, the page does not move (it slid down at every step along «Известные работы») */}
      <div data-head>
      <div class="person-page__head">
        {/* the photo is the button that opens it full screen, as a card's poster; on a TV the first focus (lit yellow: the
            biography's light grey did not tell the viewer where the focus was). Down: to the biography when it is a
            stop (cut: OK opens it whole), not past it to the facts under the photo */}
        {p.photo ? (
          <button class="person-page__photo" data-f tabIndex={-1} title="Фото" onClick={() => setPhotoOpen(true)}
            data-autofocus={isTV ? '' : undefined} data-down=".person-page__bio--stop[data-f]">
            <img src={img('w342', p.photo)} alt="" />
          </button>
        ) : null}
        <div class="person-page__info">
          <h1 class="person-page__name">{p.name}</h1>
          {p.original ? <div class="person-page__original">{p.original}</div> : null}
          {life ? <div class="muted">{life}</div> : null}
          {kpp && kpLine(kpp).length ? <div class="muted person-page__kp">{kpLine(kpp).map((x, i) => <div key={i}>{x}</div>)}</div> : null}
          {/* the biography in its box: on a TV, cut, the box is the stop (lit round the text and its «Далее…» under the
              right end; OK opens it whole). The text's element stays the same whether cut or not (its measured height) */}
          {p.bio ? <div class={'person-page__biobox' + (isTV && cut ? ' person-page__bio--stop' : '')}
            data-f={isTV && cut ? '' : undefined} tabIndex={isTV && cut ? -1 : undefined} data-line={isTV && cut ? '' : undefined}
            data-autofocus={isTV && cut && !p.photo ? '' : undefined}
            data-no-top={isTV && cut ? '' : undefined} onClick={isTV && cut ? () => setBioWindow(true) : undefined}>
            <div ref={bioRef} class={'person-page__bio' + (bio ? ' person-page__bio--open' : '')}><BioText text={p.bio} /></div>
            {isTV && cut && !bio ? <div class="person-page__more">Далее…</div> : null}
          </div> : null}
          {!isTV && p.bio && (cut || bio) ? (
            <div class="card__buttons" data-line>
              <Button autofocus onClick={() => setBio((x) => !x)}>{bio ? 'Свернуть' : 'Читать дальше'}</Button>
            </div>
          ) : null}
        </div>
      </div>
      {/* Kinopoisk's facts right under the biography, before the known works */}
      {showFacts && facts.length ? (
        <Strip title="Знаете ли вы, что…" class="card__facts" listClass="card__facts-list">
          {facts.map((f, i) => <FactTile key={i} f={f} onOpen={() => setFact(f)} />)}
        </Strip>
      ) : null}
      <div class="rows">
        {p.rows.map((r, n) => <Row key={r.id} title={r.title} items={r.items} icon={r.icon} onFocus={glow} autofocus={isTV && n === 0 && !cut && !p.photo} />)}
      </div>
      </div>
      {p.roles && p.roles.length ? <Filmography roles={p.roles} onFocus={glow} /> : null}
      {photoOpen && p.photo ? (
        <PosterView path={p.photo} glow="w342" lo="w342" hi={posterSize(window.innerHeight)} alt={p.name} onClose={() => setPhotoOpen(false)} />
      ) : null}
      {fact ? (
        <Modal title="Знаете ли вы, что…" wide onClose={() => setFact(null)}>
          <div class="bio-full">
            {fact.text.split(/\n\s*\n/).filter((x) => x.trim()).map((x, i) => <p key={i} class="bio-full__p" data-f tabIndex={-1}>{x.trim()}</p>)}
          </div>
        </Modal>
      ) : null}
      {bioWindow && p.bio ? (
        <Modal title={p.name} wide onClose={() => setBioWindow(false)}>
          <div class="bio-full">
            {p.bio.split(/\n\s*\n/).filter((x) => x.trim()).map((x, i) => {
              const h = bioHead(x.trim())
              return <p key={i} class="bio-full__p" data-f tabIndex={-1}>{h ? <><span class="bio__head">{h[0]}</span>{'\n' + h[1]}</> : x.trim()}</p>
            })}
          </div>
        </Modal>
      ) : null}
    </div>
  )
}

// Filmography: the person's works by role — a tab per role with its count, the role's works in a row below (as
// every list of titles: more of them seen at once on a TV), newest first, each with whom they played or what they did
function Filmography({ roles, onFocus }: { roles: NonNullable<PersonPage['roles']>; onFocus?: (i: Item) => void }) {
  const [cur, setCur] = useState(roles[0].id)
  const r = roles.find((x) => x.id === cur) || roles[0]
  return (
    <div class="filmo">
      <div class="filmo__head">
        <h2 class="filmo__title">Фильмография</h2>
        <div class="tabsrow" data-line>
          {roles.map((x) => (
            <button key={x.id} class={'tab' + (x.id === r.id ? ' tab--on' : '')} data-f tabIndex={-1} onClick={() => setCur(x.id)}>
              {x.title}<span class="tab__n">{x.items.length}</span>
            </button>
          ))}
        </div>
      </div>
      {/* Up from the row: the chosen tab, wherever the row is scrolled (the nearest by place may be the row above) */}
      <div data-up=".tab--on">
        <Strip key={r.id} title="" class="filmo__row">
          {r.items.map((i) => <Poster key={i.type + i.id} item={i} onFocus={onFocus} />)}
        </Strip>
      </div>
    </div>
  )
}

// ---- catalog ----

export function Catalog({ active }: { active: boolean }) {
  useAmbient(active, true) // no title's frame of its own (no titles here): the frame behind stays, as in Settings
  const [genres, setGenres] = useState<Record<Kind, Genre[]> | null>(null)
  const [error, setError] = useState('')
  useEffect(() => {
    api.genres().then(setGenres, (e) => setError(String(e.message || e)))
  }, [])
  const block = (kind: Kind, title: string) => (
    <>
      <h2 class="catalog__title">{title}</h2>
      <div class="catalog">
        {genres![kind].map((g) => (
          <div key={kind + g.id} class="genre" data-f tabIndex={-1}
            onClick={() => go({ name: 'genre', kind, id: g.id, title: (kind === 'tv' ? 'Сериалы: ' : 'Фильмы: ') + g.title })}>
            {g.backdrop ? <img src={img(sized('backdrop', 'w500'), g.backdrop)} decoding="async" alt="" /> : null}
            <span class="genre__title">{g.title}</span>
          </div>
        ))}
      </div>
    </>
  )
  return (
    <div class="page">
      <h1 class="page__title">Каталог</h1>
      {error ? <div class="error">{error}</div> : !genres ? <Spinner /> : (
        <>
          <FilterBar genres={genres} />
          {block('movie', 'Фильмы')}
          {block('tv', 'Сериалы')}
        </>
      )}
    </div>
  )
}

// ---- releases ----

// releases: what came out digitally in the last months, most popular first ("Релизы")
function releaseParams(): Record<string, string> {
  const day = (d: Date) => d.toISOString().slice(0, 10)
  const from = new Date()
  from.setMonth(from.getMonth() - 3)
  return {
    with_release_type: '4', region: 'US', 'release_date.gte': day(from), 'release_date.lte': day(new Date()),
    sort_by: 'popularity.desc', 'vote_count.gte': '10',
  }
}

// page by page (80 titles: ROW_PER of the server's), «← Назад» and «Дальше →», as a row's «Ещё»
export function Releases({ active }: { active: boolean }) {
  const glow = useAmbient(active) // the focused title's frame behind, as on the home screen
  const params = useRef(releaseParams())
  const { n, setN, shown, page, total, error, box } = usePages<Item>(
    (k) => gather(k * ROW_PER, ROW_PER, (x) => api.discover('movie', params.current, x).then((r) => ({ list: r.items, more: r.more, pages: r.pages })), (i) => i.type + ':' + i.id),
    (i) => (i.poster ? img(rowPoster(), i.poster) : ''), '.poster:not(.poster--more)')
  return (
    <div class="page" ref={box}>
      <h1 class="page__title">Релизы</h1>
      <div class="muted page__hint">
        Вышли в цифре за последние три месяца — их уже раздают в хорошем качестве
        {n > 0 || (shown && shown.page.more) ? ' · страница ' + (n + 1) + (total ? ' из ' + total : '') : ''}
      </div>
      <PosterPages n={n} setN={setN} shown={shown} page={page} error={error} glow={glow} />
    </div>
  )
}

// ---- a section's row whole ----

const ROW_PER = 4 // the server's pages (TMDB's 20 titles) on one page of the screen

// RowList: a row of a section (home, a category, a genre) whole — its «Ещё», going on from the row (its first page,
// on the screen before, not again): page by page (80 titles), as usePages shows them
export function RowList({ cat, genre, id, title, active }: { cat: string; genre: string; id: string; title: string; active: boolean }) {
  const glow = useAmbient(active)
  const { n, setN, shown, page, total, error, box } = usePages<Item>(
    (k) => gather(1 + k * ROW_PER, ROW_PER, (x) => api.row(cat, genre, id, x).then((r) => ({ list: r.items, more: r.more, pages: r.pages })), (i) => i.type + ':' + i.id, 1),
    (i) => (i.poster ? img(rowPoster(), i.poster) : ''), '.poster:not(.poster--more)')
  return (
    <div class="page" ref={box}>
      <h1 class="page__title">{title}</h1>
      {n > 0 || (shown && shown.page.more) ? <div class="muted page__hint">Страница {n + 1}{total ? ' из ' + total : ''}</div> : null}
      <PosterPages n={n} setN={setN} shown={shown} page={page} error={error} glow={glow} />
    </div>
  )
}

// PosterPages: a paged grid of posters (usePages): «← Назад» first, «Дальше →» last
export function PosterPages({ n, setN, shown, page, error, glow, empty }: {
  n: number; setN: (n: number) => void; shown: { n: number; page: Paged<Item> } | null; page: Paged<Item> | null; error: string
  glow: (i: Item) => void; empty?: string
}) {
  if (error) return <div class="error">{error}</div>
  if (!shown) return <Spinner />
  if (!shown.page.list.length && n === 0) return <div class="muted">{empty || 'Ничего не нашлось'}</div>
  return (
    <div class={'grid' + (page ? '' : ' grid--wait')}>
      {n > 0 ? <MoreTile label="Назад" arrow="←" onClick={() => setN(n - 1)} /> : null}
      {shown.page.list.map((i) => <Poster key={i.type + i.id} item={i} onFocus={glow} />)}
      {shown.page.more ? <MoreTile label="Дальше" onClick={() => setN(n + 1)} /> : null}
    </div>
  )
}

// ---- torrents ----

const statusRu: Record<string, string> = {
  'Torrent added': 'добавлен', 'Torrent getting info': 'получает данные', 'Torrent preload': 'предзагрузка',
  'Torrent working': 'работает', 'Torrent closed': 'закрыт', 'Torrent in db': 'в списке',
}

// posterOf: TorrServer keeps the poster as a URL (ours are /img/… paths of this server)
const posterOf = (p?: string) => (p && (p.startsWith('/img/') || p.startsWith('http')) ? p : '')

// guessQuery: a release's name as a catalog search — the dots and brackets out, cut before its season, year or quality
// («Silo.S01.2160p.ATVP.WEB-DL…» → «Silo»; «Дюна / Dune (2021) 2160p» → «Дюна»), and whether it reads as a series
function guessQuery(title: string): { q: string; tv: boolean } {
  const t = title.replace(/^\[KinoGo\]\s*/, '').replace(/[._]+/g, ' ')
  const tv = /\bS\d{1,2}(E\d{1,3})?\b|сезон|\bseason\b/i.test(t) // \b is Latin only: «сезон» as it is
  let q = t.split(/\s\/\s/)[0]
  // past the first word: a title may be a year itself («2012»)
  const first = q.search(/\s/) + 1
  const cut = first > 0 ? q.slice(first).search(/[\[(]|\bS\d{1,2}(E\d{1,3})?\b|\b(19|20)\d{2}\b|\b(2160|1080|720|480)[pi]\b|\b(WEB|BDRip|BluRay|HDTV|Remux|UHD|4K)\b|сезон|\bseason\b/i) : -1
  if (cut >= 0) q = q.slice(0, first + cut)
  return { q: q.replace(/[-–:,\s]+$/, '').trim(), tv }
}

// a torrent's title (one TorrServer holds without a poster) → the catalog's title found for it, once a session
const guessed = new Map<string, Promise<Item | null>>()
function guessItem(title: string): Promise<Item | null> {
  let p = guessed.get(title)
  if (!p) {
    const { q, tv } = guessQuery(title)
    p = q.length < 2 ? Promise.resolve(null) : api.kinodbSearch(q).then((r) => {
      const all = (r.items || []).filter((i) => i.poster)
      return all.find((i) => (i.type === 'tv') === tv) || all[0] || null
    }, () => null)
    guessed.set(title, p)
  }
  return p
}

export function Torrents({ active }: { active: boolean }) {
  useAmbient(active, true) // no frame of its own: the frame behind stays (the screen it was opened from), as in Settings
  const [list, setList] = useState<TsTorrent[] | null>(null)
  const [error, setError] = useState('')
  const [ask, setAsk] = useState<TsTorrent | null>(null)
  const [removeError, setRemoveError] = useState('') // a removal that failed: over the list, which stays
  // a torrent without a poster in TorrServer (added elsewhere, or without one): its title from the history (the same
  // torrent watched here: it plays as that title), else the catalog's search by its name — a guess, for the poster only
  // (a wrong one would go into the history)
  const [items, setItems] = useState<Record<string, { item: Item; sure: boolean }>>({})
  const load = () => torr.torrents().then((r) => { setList(r.torrents); setError('') }, (e) => setError(String(e.message || e)))
  useEffect(() => {
    if (active) load()
  }, [active])
  useEffect(() => {
    if (!list) return
    const seen = history.list()
    for (const t of list) {
      if (posterOf(t.poster) || items[t.hash]) continue
      const w = seen.find((x) => x.hash && x.hash.toLowerCase() === t.hash.toLowerCase())
      if (w) {
        setItems((m) => ({ ...m, [t.hash]: { item: w.item, sure: true } }))
        continue
      }
      guessItem(t.title).then((i) => { if (i) setItems((m) => ({ ...m, [t.hash]: { item: i, sure: false } })) })
    }
  }, [list])

  const play = (t: TsTorrent) => {
    const known = items[t.hash]
    const item: Item = known && known.sure ? known.item : { id: 0, type: 'movie', title: t.title }
    const release = { source: 'torrserver', title: t.title, link: '', size: t.size, seeders: t.seeders, leechers: 0, score: 0, badges: [], features: {} } as unknown as Release
    go({ name: 'player', launch: { item, release, hash: t.hash } })
  }

  return (
    <div class="page">
      <h1 class="page__title">Торренты</h1>
      <div class="muted page__hint">Что лежит в вашем TorrServer</div>
      {error ? (
        <>
          <div class="error">{error}</div>
          <div class="settings__buttons"><Button primary autofocus onClick={() => go({ name: 'settings', section: 'torrserver' })}>Настройки TorrServer</Button></div>
        </>
      ) : !list ? <Spinner /> : !list.length ? <div class="muted">TorrServer пуст</div> : (
        <>
        {removeError ? <div class="error">Не удалилось: {removeError}</div> : null}
        <div class="torrents">
          {list.map((t) => (
            <div key={t.hash} class="torrent" data-line>
              <button class="torrent__main" data-f tabIndex={-1} onClick={() => play(t)}>
                {posterOf(t.poster) ? <img class="torrent__poster" src={posterOf(t.poster)} loading="lazy" alt="" />
                  : items[t.hash] && items[t.hash].item.poster ? <img class="torrent__poster" src={img(sized('poster', 'w185'), items[t.hash].item.poster)} loading="lazy" alt="" />
                  : <span class="torrent__poster" />}
                <span class="torrent__body">
                  <span class="torrent__title">{t.title}</span>
                  <span class="torrent__meta">
                    <span class={'dot dot--' + (t.active ? 'ok' : '')} /> {statusRu[t.status] || t.status}
                    {t.size ? ' · ' + sizeText(t.size) : ''}
                    {t.active && t.peers ? ` · пиров ${t.peers}` : ''}
                  </span>
                </span>
              </button>
              <button class="btn torrent__remove" data-f tabIndex={-1} onClick={() => setAsk(t)}>Удалить</button>
            </div>
          ))}
        </div>
        </>
      )}
      {ask ? (
        <Modal title="Удалить из TorrServer?" onClose={() => setAsk(null)}>
          <div>{ask.title}</div>
          <div class="muted">Раздача уйдёт из вашего TorrServer.</div>
          <div class="settings__buttons">
            {/* «Отмена» takes the focus: a second OK of the remote does not remove at once */}
            <Button primary onClick={() => {
              const t = ask
              setAsk(null)
              setRemoveError('')
              torr.remove(t.hash).then(load, (e) => setRemoveError(String(e.message || e)))
            }}>Удалить</Button>
            <Button autofocus onClick={() => setAsk(null)}>Отмена</Button>
          </div>
        </Modal>
      ) : null}
    </div>
  )
}
