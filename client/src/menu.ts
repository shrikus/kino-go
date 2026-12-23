// The side menu as each user arranges it (Settings → Интерфейс → Меню): which sections show and in which order —
// the user's, the same on all their devices. «Настройки» always stays (the way back to this very setting).

// kids: in a children's profile too
export const menuItems: { id: string; title: string; kids?: boolean }[] = [
  { id: 'search', title: 'Поиск', kids: true },
  { id: 'home', title: 'Главная', kids: true },
  { id: 'movie', title: 'Фильмы' },
  { id: 'tv', title: 'Сериалы' },
  { id: 'cartoons', title: 'Мультфильмы', kids: true },
  { id: 'anime', title: 'Аниме' },
  { id: 'persons', title: 'Персоны' },
  { id: 'catalog', title: 'Каталог' },
  { id: 'releases', title: 'Релизы' },
  { id: 'live', title: 'ТВ', kids: true },
  { id: 'radio', title: 'Радио', kids: true },
  { id: 'adult', title: 'Клубничка' },
  { id: 'bookmarks', title: 'Закладки', kids: true },
  { id: 'history', title: 'История', kids: true },
  { id: 'torrents', title: 'Торренты' },
  { id: 'apps', title: 'Приложения' },
  { id: 'settings', title: 'Настройки', kids: true },
  { id: 'status', title: 'Состояние' },
]

export const forKids = (id: string) => menuItems.some((x) => x.id === id && x.kids)

export const FIXED = 'settings' // never hidden

// the rental's two at the menu's foot in a browser (screens/offer.tsx): shown or hidden, their place is their own
export const footItems: { id: string; title: string }[] = [
  { id: 'plans', title: 'Тарифы' },
  { id: 'support', title: 'Поддержка' },
]

export interface MenuPrefs {
  menuOrder?: string[]
  menuHidden?: string[]
}

// arrange: the items in the user's order (ones the user never placed keep their default place after the ones
// before them), without the hidden ones unless all is asked for
export function arrange<T extends { id: string }>(items: T[], p: MenuPrefs, all = false): T[] {
  return arrangeBy(items, p.menuOrder, p.menuHidden, all, FIXED)
}

// arrangeBy: items in a user's order (see arrange), the hidden ones left out unless all is asked for
export function arrangeBy<T extends { id: string }>(items: T[], userOrder?: string[], userHidden?: string[], all = false, keep = ''): T[] {
  const order = userOrder || []
  const pos = (id: string) => {
    const i = order.indexOf(id)
    if (i >= 0) return i
    // not placed: right after the placed item that precedes it by default
    const def = items.findIndex((x) => x.id === id)
    for (let j = def - 1; j >= 0; j--) {
      const k = order.indexOf(items[j].id)
      if (k >= 0) return k + 0.5 + def / 1000
    }
    return -1 + def / 1000
  }
  const hidden = new Set(userHidden || [])
  return [...items].sort((a, b) => pos(a.id) - pos(b.id)).filter((x) => all || x.id === keep || !hidden.has(x.id))
}

// withUnlisted: an order made where some items were not listed (a TV, a children's profile), with those put back — each
// after the item it stood after in all, the whole order as it was
export function withUnlisted(order: string[], all: string[]): string[] {
  const out = order.slice()
  all.forEach((id, i) => {
    if (!out.includes(id)) out.splice(i > 0 ? out.indexOf(all[i - 1]) + 1 : 0, 0, id)
  })
  return out
}

// The home screen's rows as each user arranges them (Settings → Интерфейс → Главная): the viewer's own two, the
// server's fixed ones (their ids — tmdb/sections.go) and «mix», the endless themed rows after them
export const homeRows: { id: string; title: string }[] = [
  { id: 'continue', title: 'Продолжить просмотр' },
  { id: 'bookmarks', title: 'Закладки' },
  { id: 'trending', title: 'Сейчас смотрят' },
  { id: 'digital', title: 'Новинки в цифре' },
  { id: 'tv_new', title: 'Сериалы: новые сезоны' },
  { id: 'calendar', title: 'Скоро выйдет' },
  { id: 'movies', title: 'Популярные фильмы' },
  { id: 'tv', title: 'Популярные сериалы' },
  { id: 'week', title: 'В тренде за неделю' },
  { id: 'upcoming', title: 'Смотрите в кинозалах' },
  { id: 'top', title: 'Топ фильмы' },
  { id: 'top_tv', title: 'Топ сериалы' },
  { id: 'kp:top250-movies', title: 'Топ-250 Кинопоиска: фильмы' },
  { id: 'kp:top250-tv', title: 'Топ-250 Кинопоиска: сериалы' },
  { id: 'kp:popular', title: 'Популярное на Кинопоиске' },
  { id: 'mix', title: 'Подборки: актёры, темы, жанры' },
]
