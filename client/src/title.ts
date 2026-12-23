// The tab's title follows the screen on top («Сериалы — KinoM», «Аида! (2026) — KinoM»), and every move between
// screens is a page view for the server's counters (modules/web/analytics.go): the client keeps one URL for all its
// screens, so without this Google Analytics and Yandex Metrika would see only the first page of a visit.
import { brand } from './brand'
import { onRoute, top, type Route } from './router'

const categories: Record<string, string> = { movie: 'Фильмы', tv: 'Сериалы', cartoons: 'Мультфильмы', anime: 'Аниме' }

const named = (t: string, year?: string) => (year ? `${t} (${year})` : t)

// screenOf: the screen's name for the title ('' — the home screen: the server's name alone) and a path for the
// counters
function screenOf(r: Route): { title: string; path: string } {
  switch (r.name) {
    case 'home': return { title: '', path: '/' }
    case 'category': return { title: categories[r.cat] || '', path: '/' + r.cat }
    case 'settings': return { title: 'Настройки', path: '/settings' + (r.section ? '/' + r.section : '') }
    case 'persons': return { title: 'Персоны', path: '/persons' }
    case 'person': return { title: r.title || 'Персона', path: '/person/' + r.id }
    case 'catalog': return { title: 'Каталог', path: '/catalog' }
    case 'genre': return { title: r.title, path: `/genre/${r.kind}/${r.id}` }
    case 'row': return { title: r.title, path: `/row/${r.cat}/${r.id}` }
    case 'filter': return { title: 'Каталог', path: '/catalog/filter' }
    case 'releases': return { title: 'Релизы', path: '/releases' }
    case 'torrents': return { title: 'Торренты', path: '/torrents' }
    case 'search': return { title: 'Поиск', path: '/search' }
    case 'library': return r.tab === 'history' ? { title: 'История', path: '/history' } : { title: 'Закладки', path: '/bookmarks' }
    case 'guide': return { title: 'Приложения и TorrServer', path: '/guide' }
    case 'status': return { title: 'Статус', path: '/status' }
    case 'tv': return { title: 'ТВ', path: '/tv' }
    case 'radio': return { title: 'Радио', path: '/radio' }
    // «Клубничка»: no scene, performer or search goes to the tab or the counters, only the section
    case 'adult': case 'adultList': case 'adultCard': case 'adultSearch': return { title: 'Клубничка', path: '/adult' }
    case 'card': return { title: named(r.item.title, r.item.year), path: `/${r.item.type}/${r.item.id}` }
    case 'watch': if (r.item.adult) return { title: 'Клубничка', path: '/adult' }
      return { title: named(r.item.title, r.item.year), path: `/${r.item.type}/${r.item.id}/watch` }
    case 'player': if (r.launch.item.adult) return { title: 'Клубничка', path: '/adult' }
      return { title: named(r.launch.item.title, r.launch.item.year), path: `/${r.launch.item.type}/${r.launch.item.id}/play` }
  }
}

type W = { gtag?: (...a: unknown[]) => void; ym?: (...a: unknown[]) => void; KG_YM?: number }

let last = ''

function update(count: boolean) {
  const s = screenOf(top())
  const name = brand().name
  const title = s.title ? `${s.title} — ${name}` : name
  if (document.title !== title) document.title = title
  if (!count || s.path === last) return
  last = s.path
  const w = window as unknown as W
  const url = location.origin + s.path
  try {
    if (typeof w.gtag === 'function') w.gtag('event', 'page_view', { page_title: title, page_location: url, page_path: s.path })
    if (typeof w.ym === 'function' && w.KG_YM) w.ym(w.KG_YM, 'hit', url, { title, referer: location.origin + '/' })
  } catch { /* a counter's own trouble is not ours */ }
}

// keysHidden: with Metrika on the page, no field's typing goes into its Webvisor recordings — every input, text area
// and editable element gets Metrika's ym-disable-keys class, those drawn later too (Metrika itself hides only
// password fields). The Settings pages and windows and a stream's address are hidden whole
// (ym-hide-content: settings.tsx, parts.tsx, player.tsx).
function keysHidden() {
  if (!(window as unknown as W).KG_YM) return
  const mark = (root: ParentNode) => {
    root.querySelectorAll('input, textarea, select, [contenteditable]').forEach((el) => {
      if (!el.classList.contains('ym-disable-keys')) el.classList.add('ym-disable-keys')
    })
  }
  mark(document)
  new MutationObserver((changes) => {
    for (const c of changes) c.addedNodes.forEach((n) => {
      if (n instanceof Element) {
        if (n.matches('input, textarea, select, [contenteditable]')) n.classList.add('ym-disable-keys')
        mark(n)
      }
    })
  }).observe(document.documentElement, { childList: true, subtree: true })
}

// installTitle: once at start. The first screen is not counted here: the counters count the page's load themselves.
export function installTitle() {
  keysHidden()
  last = screenOf(top()).path
  update(false)
  onRoute(() => update(true))
  window.addEventListener('kg-brand', () => update(false))
}
