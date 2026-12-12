// The catalog's filter: films or series by genre, year (or a decade), country and minimum rating, in an order —
// TMDB's discover, shown page by page as a section's row whole. The bar sits on the catalog's page; the last filter
// is kept on the device.
import { useEffect, useState } from 'preact/hooks'
import { api, img, rowPoster, type Genre, type Item, type Kind } from '../api'
import { go } from '../router'
import { useAmbient } from '../ui/ambient'
import { Button, Modal } from '../ui/parts'
import { gather, PosterPages, usePages } from './lists'

export interface Filter {
  kind: Kind
  genre: string // TMDB's genre id ('' any)
  year: string // '1996', a decade '1990s', or '' any
  country: string // ISO 3166-1 ('' any; SU — the USSR)
  sort: 'pop' | 'rating' | 'new' | 'old'
  min: number // the least rating (0 any)
}

const KEY = 'kg_catalog_filter'
const blank: Filter = { kind: 'movie', genre: '', year: '', country: '', sort: 'pop', min: 0 }

export const lastFilter = {
  get(): Filter {
    try {
      return { ...blank, ...JSON.parse(localStorage.getItem(KEY) || '{}') }
    } catch {
      return { ...blank }
    }
  },
  set(f: Filter) {
    try {
      localStorage.setItem(KEY, JSON.stringify(f))
    } catch { /* full */ }
  },
}

type Option<T> = { label: string; value: T }

const kinds: Option<Kind>[] = [{ label: 'Фильмы', value: 'movie' }, { label: 'Сериалы', value: 'tv' }]
const sorts: Option<Filter['sort']>[] = [
  { label: 'Популярные', value: 'pop' }, { label: 'С высоким рейтингом', value: 'rating' },
  { label: 'Сначала новые', value: 'new' }, { label: 'Сначала старые', value: 'old' },
]
const mins: Option<number>[] = [{ label: 'Любой', value: 0 }, { label: '6+', value: 6 }, { label: '7+', value: 7 }, { label: '8+', value: 8 }]
const countries: Option<string>[] = [
  { label: 'Любая', value: '' }, { label: 'Россия', value: 'RU' }, { label: 'СССР', value: 'SU' }, { label: 'США', value: 'US' },
  { label: 'Великобритания', value: 'GB' }, { label: 'Франция', value: 'FR' }, { label: 'Германия', value: 'DE' },
  { label: 'Италия', value: 'IT' }, { label: 'Испания', value: 'ES' }, { label: 'Канада', value: 'CA' },
  { label: 'Австралия', value: 'AU' }, { label: 'Япония', value: 'JP' }, { label: 'Южная Корея', value: 'KR' },
  { label: 'Китай', value: 'CN' }, { label: 'Индия', value: 'IN' }, { label: 'Турция', value: 'TR' },
  { label: 'Швеция', value: 'SE' }, { label: 'Дания', value: 'DK' }, { label: 'Норвегия', value: 'NO' },
  { label: 'Украина', value: 'UA' }, { label: 'Беларусь', value: 'BY' }, { label: 'Казахстан', value: 'KZ' },
]

const yearText = (y: string) => (!y ? 'Любой' : y.endsWith('s') ? y.slice(0, 4) + '-е' : y)
const labelOf = <T,>(o: Option<T>[], v: T) => (o.find((x) => x.value === v) || o[0]).label
const genreOf = (genres: Record<Kind, Genre[]> | null, f: Filter) => (genres && f.genre ? genres[f.kind].find((g) => g.id === f.genre) : undefined)

// params: the filter as TMDB's discover asks it
export function filterParams(f: Filter): Record<string, string> {
  const day = f.kind === 'movie' ? 'primary_release_date' : 'first_air_date'
  const p: Record<string, string> = {
    sort_by: { pop: 'popularity.desc', rating: 'vote_average.desc', new: day + '.desc', old: day + '.asc' }[f.sort],
  }
  if (f.genre) p.with_genres = f.genre
  if (f.country) p.with_origin_country = f.country
  if (/^\d{4}s$/.test(f.year)) {
    const y = +f.year.slice(0, 4)
    p[day + '.gte'] = y + '-01-01'
    p[day + '.lte'] = (y + 9) + '-12-31'
  } else if (/^\d{4}$/.test(f.year)) {
    p[day + '.gte'] = f.year + '-01-01'
    p[day + '.lte'] = f.year + '-12-31'
  }
  // «new»: what is out by now, not what is only announced
  const today = new Date().toISOString().slice(0, 10)
  if (f.sort === 'new' && (!p[day + '.lte'] || p[day + '.lte'] > today)) p[day + '.lte'] = today
  if (f.min) p['vote_average.gte'] = String(f.min)
  // a rating means something with enough votes; the dates' orders skip the titles nobody saw
  if (f.sort === 'rating' || f.min) p['vote_count.gte'] = f.kind === 'movie' ? '100' : '50'
  else if (f.sort !== 'pop') p['vote_count.gte'] = '5'
  return p
}

// filterTitle: «Фильмы · Комедии · 1996 · США»
export function filterTitle(f: Filter, genre?: Genre): string {
  const parts = [f.kind === 'tv' ? 'Сериалы' : 'Фильмы']
  if (genre) parts.push(genre.title)
  if (f.year) parts.push(yearText(f.year))
  if (f.country) parts.push(labelOf(countries, f.country))
  if (f.min) parts.push('рейтинг ' + f.min + '+')
  return parts.join(' · ')
}

type Ask = { title: string; options: Option<any>[]; current: any; onPick: (v: any) => void } | 'year' | null

// FilterBar: the filter's values as buttons (OK opens a list to choose from) and «Показать»
export function FilterBar({ genres }: { genres: Record<Kind, Genre[]> | null }) {
  const [f, setF] = useState<Filter>(lastFilter.get)
  const [ask, setAsk] = useState<Ask>(null)
  const set = (patch: Partial<Filter>) => setF((x) => {
    const next = { ...x, ...patch }
    // the genres are the kind's own: one the other kind has not is dropped
    if (patch.kind && genres && next.genre && !genres[next.kind].some((g) => g.id === next.genre)) next.genre = ''
    lastFilter.set(next)
    return next
  })
  const pick = <T,>(title: string, options: Option<T>[], current: T, onPick: (v: T) => void) => setAsk({ title, options, current, onPick })
  const genreOptions: Option<string>[] = [{ label: 'Любой', value: '' }, ...(genres ? genres[f.kind].map((g) => ({ label: g.title, value: g.id })) : [])]
  const chip = (k: string, v: string, onClick: () => void) => (
    <button class={'btn fchip' + (v && v !== 'Любой' && v !== 'Любая' ? ' fchip--set' : '')} data-f tabIndex={-1} onClick={onClick}>
      <span class="fchip__k">{k}</span><span class="fchip__v">{v}</span>
    </button>
  )
  return (
    <>
      <h2 class="catalog__title">Подборка</h2>
      <div class="fbar">
        {chip('Что', labelOf(kinds, f.kind), () => pick('Что', kinds, f.kind, (v) => set({ kind: v })))}
        {chip('Жанр', labelOf(genreOptions, f.genre), () => pick('Жанр', genreOptions, f.genre, (v) => set({ genre: v })))}
        {chip('Год', yearText(f.year), () => setAsk('year'))}
        {chip('Страна', labelOf(countries, f.country), () => pick('Страна', countries, f.country, (v) => set({ country: v })))}
        {chip('Рейтинг', labelOf(mins, f.min), () => pick('Рейтинг', mins, f.min, (v) => set({ min: v })))}
        {chip('Порядок', labelOf(sorts, f.sort), () => pick('Порядок', sorts, f.sort, (v) => set({ sort: v })))}
        <Button primary onClick={() => go({ name: 'filter', f })}>Показать</Button>
      </div>
      {ask === 'year' ? <YearPick current={f.year} onPick={(y) => { setAsk(null); set({ year: y }) }} onClose={() => setAsk(null)} />
        : ask ? (
          <Modal settings title={ask.title} onClose={() => setAsk(null)}>
            <div class={'cpick' + (ask.options.length > 8 ? ' cpick--grid' : '')}>
              {ask.options.map((o, i) => (
                <Button key={i} primary={o.value === ask.current} autofocus={o.value === ask.current}
                  onClick={() => { setAsk(null); ask.onPick(o.value) }}>
                  {o.label}
                </Button>
              ))}
            </div>
          </Modal>
        ) : null}
    </>
  )
}

// YearPick: any year, a decade, or a year of it — a line a decade, the newest first
function YearPick({ current, onPick, onClose }: { current: string; onPick: (y: string) => void; onClose: () => void }) {
  const now = new Date().getFullYear()
  const decades: number[] = []
  for (let d = now - (now % 10); d >= 1910; d -= 10) decades.push(d)
  const btn = (v: string, label: string) => (
    <Button key={v} primary={current === v} autofocus={current === v} onClick={() => onPick(v)}>{label}</Button>
  )
  return (
    <Modal settings wide title="Год" onClose={onClose}>
      {btn('', 'Любой')}
      <div class="years">
        {decades.map((d) => (
          <div key={d} class="years__row">
            {btn(d + 's', d + '-е')}
            {Array.from({ length: 10 }, (_, i) => d + i).filter((y) => y <= now).map((y) => btn(String(y), String(y)))}
          </div>
        ))}
      </div>
    </Modal>
  )
}

const FILTER_PER = 4 // TMDB's pages (20 titles) on one page of the screen

// FilterList: what the filter finds, page by page
export function FilterList({ f, active }: { f: Filter; active: boolean }) {
  const glow = useAmbient(active)
  const params = filterParams(f)
  const [genre, setGenre] = useState<Genre | undefined>(undefined)
  useEffect(() => { if (f.genre) api.genres().then((g) => setGenre(genreOf(g, f)), () => {}) }, [])
  const { n, setN, shown, page, total, error, box } = usePages<Item>(
    (k) => gather(k * FILTER_PER, FILTER_PER, (x) => api.discover(f.kind, params, x).then((r) => ({ list: r.items, more: r.more, pages: r.pages })), (i) => i.type + ':' + i.id),
    (i) => (i.poster ? img(rowPoster(), i.poster) : ''), '.poster:not(.poster--more)')
  return (
    <div class="page" ref={box}>
      <h1 class="page__title">{filterTitle(f, genre)}</h1>
      <div class="muted page__hint">{labelOf(sorts, f.sort)}{n > 0 || (shown && shown.page.more) ? ' · страница ' + (n + 1) + (total ? ' из ' + total : '') : ''}</div>
      <PosterPages n={n} setN={setN} shown={shown} page={page} error={error} glow={glow} empty="Ничего не нашлось — попробуйте убрать часть условий" />
    </div>
  )
}
