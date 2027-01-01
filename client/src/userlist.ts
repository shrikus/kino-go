// The users' list of Настройки → Пользователи: which are shown, in what order, on which page.
import type { UserEntry } from './api'

const day = 86400
const awayDays = 30
const newDays = 7
export const perPage = 20

// Known: what the page knows of a user beyond the server's entry. ts undefined: not loaded yet — neither filter of
// TorrServer takes them
export interface Known { ts?: 'none' | 'own' | 'rent' | 'trial'; tg?: boolean }
// tsKind: what a user watches by. Who rents is a renter also while the rented server is not in use
export const tsKind = (t: { url?: string; rented_until?: number; rented_trial?: boolean }, ownDevice: boolean): NonNullable<Known['ts']> =>
  t.rented_until ? (t.rented_trial ? 'trial' : 'rent') : t.url || ownDevice ? 'own' : 'none'
export type Filter = 'never' | 'away' | 'new' | 'nots' | 'rent' | 'trial' | 'notg' | 'nopass' | 'admin' | 'kids'
export type Sort = 'seen' | 'created' | 'name'

export const filterNames: [Filter, string][] = [
  ['never', 'Не входили'],   ['away', `Не заходили ${awayDays} дней`], ['new', `Новые за ${newDays} дней`], ['nots', 'Без TorrServer'], ['rent', 'Аренда'],
  ['trial', 'Бесплатный тест'], ['notg', 'Без Telegram'], ['nopass', 'Без пароля'], ['admin', 'Администраторы'], ['kids', 'Детские'],
]
export const sortNames: [Sort, string][] = [['seen', 'По входу'], ['created', 'По регистрации'], ['name', 'По имени']]

// ownServer: what a user's devices watch by, in words, when they have something of their own: an address, or the
// TorrServe app on the box ("" — none has)
export function ownServer(mine: { url: string; app: boolean }[]): string {
  const urls = mine.filter((d) => d.url)
  const apps = mine.filter((d) => !d.url && d.app).length
  const app = !apps ? '' : mine.length === 1 ? 'приложение TorrServe на устройстве' : `приложение TorrServe на устройствах: ${apps} из ${mine.length}`
  const own = !urls.length ? '' : mine.length === 1 ? 'свой на устройстве, ' + urls[0].url : `свой на устройствах: ${urls.length} из ${mine.length}`
  return [own, app].filter(Boolean).join(', ')
}

// passes: the user is one of the filter's. Never seen (or logged out everywhere): away counts from the registration
export function passes(f: Filter, u: UserEntry, k: Known, now: number): boolean {
  switch (f) {
    case 'never': return !u.me && !u.seen
    case 'away': return !u.me && (u.seen || u.created) < now - awayDays * day
    case 'new': return u.created > now - newDays * day
    case 'nots': return k.ts === 'none'
    case 'rent': return k.ts === 'rent'
    case 'trial': return k.ts === 'trial'
    case 'notg': return k.tg === false && !u.kids
    case 'nopass': return !!u.no_pass
    case 'admin': return u.admin
    case 'kids': return !!u.kids
  }
}

// pick: the users that pass every filter and have the words in their name (or Telegram's), sorted; desc: the latest
// first, for names from the end. Equal ones go by name
export function pick(users: UserEntry[], o: { text: string; filters: Filter[]; sort: Sort; desc: boolean; now: number },
  known: (name: string) => Known & { tgName?: string }): UserEntry[] {
  const text = o.text.trim().toLowerCase().replace(/^@/, '')
  const byName = (a: UserEntry, b: UserEntry) => a.name.localeCompare(b.name, 'ru', { sensitivity: 'base', numeric: true })
  const sort = o.sort
  return users.filter((u) => {
    const k = known(u.name)
    return (!text || (u.name + '\n' + (k.tgName || '')).toLowerCase().includes(text)) && o.filters.every((f) => passes(f, u, k, o.now))
  }).sort((a, b) => {
    const d = sort === 'name' ? byName(a, b) : (a[sort] || 0) - (b[sort] || 0)
    return (o.desc ? -d : d) || byName(a, b)
  })
}

// pages: the numbers to show for n pages with p open (from 1); 0 — a gap
export function pages(n: number, p: number): number[] {
  const out: number[] = []
  for (let i = 1; i <= n; i++) {
    if (n <= 7 || i === 1 || i === n || Math.abs(i - p) <= 1) out.push(i)
    else if (out[out.length - 1] !== 0) out.push(0)
  }
  return out
}
