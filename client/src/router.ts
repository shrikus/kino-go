// A stack of screens. Screens below the top stay mounted (hidden): going back is instant and keeps scroll and
// focus. Back (a key, the browser's button, the Android app's Back) is nav's backPress: it closes a window, pops
// the stack or opens the menu.
import { useEffect, useState } from 'preact/hooks'
import type { AdultFilter, AdultItem, Card, Item, Kind, Release } from './api'
import type { Filter } from './screens/filter'

export type Route =
  | { name: 'home' }
  | { name: 'category'; cat: Category }
  | { name: 'settings'; section?: SettingsSection; tracker?: string /* its window open at once */ }
  | { name: 'persons' }
  | { name: 'person'; id: number | string; title?: string } // a string: Kinopoisk's person ("kp-…")
  | { name: 'catalog' }
  | { name: 'genre'; kind: Kind; id: string; title: string }
  | { name: 'row'; cat: string; genre: string; id: string; title: string } // a section's row whole (its «Ещё»)
  | { name: 'filter'; f: Filter } // what the catalog's filter finds
  | { name: 'releases' }
  | { name: 'torrents' }
  | { name: 'search'; text?: string } // text: what to look for at once (a person of a card without a TMDB id)
  | { name: 'library'; tab: 'bookmarks' | 'history' }
  | { name: 'status' }
  | { name: 'guide'; at?: 'torrserver' } // at: the part of it to open
  | { name: 'tv' }
  | { name: 'radio' }
  | { name: 'adult'; tag?: string } // «Клубничка»; tag: what has a release and this tag of ThePornDB (a card's tag)
  | { name: 'adultList'; kind: string; title: string; q?: string; performer?: string; site?: number; by?: AdultFilter }
  | { name: 'adultCard'; item: AdultItem }
  | { name: 'adultSearch' } // «Клубничка»'s own search
  | { name: 'card'; item: Item }
  | { name: 'watch'; item: Item; card?: Card; season?: number; episode?: number }
  | { name: 'player'; launch: Launch }

// Launch: what the player starts from — a release of a title (the player adds it to TorrServer itself)
export interface Launch {
  item: Item
  release: Release
  season?: number
  episode?: number
  hash?: string // already in TorrServer (the Torrents screen)
  file?: number // the file to play (resuming from the history)
  fileOf?: string // the torrent that file is of: a release updated since (a new .torrent) numbers its files anew
}

// SettingsSection: a page of the Settings. 'admin' — Администрирование, the admins' own page; the sections after it
// are its pages (an admin's only: the server refuses the others anyway)
export type SettingsSection = 'interface' | 'player' | 'releases' | 'torrserver' | 'trackers' | 'tv' | 'radio' | 'ratings' | 'access' | 'telegram' | 'other'
  | 'admin' | 'users' | 'sync' | 'tgbot' | 'brand' | 'analytics' | 'sites' | 'probewalk' | 'tvshared' | 'stations' | 'rent' | 'tuning'

// Category: a catalog section of the side menu
export type Category = 'movie' | 'tv' | 'cartoons' | 'anime'

export interface Entry {
  key: number
  route: Route
}

let seq = 0
let stack: Entry[] = [{ key: seq++, route: { name: 'home' } }]
const listeners = new Set<() => void>()
const emit = () => listeners.forEach((l) => l())

// beforeGo: a route taken elsewhere instead of being opened (main.tsx: a release handed to the TorrServe app)
let beforeGo: ((route: Route) => boolean) | null = null
export function onGo(f: (route: Route) => boolean) {
  beforeGo = f
}

export function go(route: Route) {
  if (beforeGo && beforeGo(route)) return
  stack = [...stack, { key: seq++, route }]
  emit()
}

// section switches the top-level section (menu): the stack restarts from it
export function section(route: Route) {
  stack = [{ key: seq++, route }]
  emit()
}

// openSettings opens Settings (a page of it) over the stack, without stacking a second Settings: the same page on top
// stays, the root on top drills down, another page on top is swapped for this one
export function openSettings(page?: SettingsSection) {
  const t = top()
  if (t.name !== 'settings') return go({ name: 'settings', section: page })
  if (t.section === page) return
  if (!t.section && page) return go({ name: 'settings', section: page })
  const below = stack.length > 1 ? stack[stack.length - 2].route : null
  if (!page && below && below.name === 'settings' && !below.section) return back() // the root is right under it
  stack = [...stack.slice(0, -1), { key: seq++, route: { name: 'settings', section: page } }]
  emit()
}

// back pops the top screen
export function back() {
  if (stack.length > 1) {
    stack = stack.slice(0, -1)
    emit()
  }
}

// The browser's history mirrors the stack: the page's own entry (0), a guard over it (1) — so a history Back always
// has somewhere to go (our Android app sends its Back key as window.history.back(), and only when the WebView can go
// back) — and an entry for every screen over the root. A screen opened by a tap gets its entry with the tap's user
// gesture, and that is what makes a phone's swipe back and the browser's arrow work: browsers skip entries pushed
// without one. A history step back is a Back press for the app (a window may take it and keep the screen); after it
// the history is put back in line with the stack — entries pushed again, or stepped back over.
let onHistoryBack: (() => void) | null = null
export function setHistoryBack(f: () => void) {
  onHistoryBack = f
}
let hi = 1 // the history entry we are at
let expect = -1 // a step back we made ourselves (history.go) — not a Back press
function syncHistory() {
  if (expect >= 0) return // the step is under way: once it lands
  const want = stack.length
  while (hi < want) history.pushState({ kg: ++hi }, '')
  if (hi > want) {
    expect = want
    history.go(want - hi)
  }
}
listeners.add(syncHistory)
history.replaceState({ kg: 0 }, '')
history.pushState({ kg: 1 }, '')
window.addEventListener('popstate', (e) => {
  const i = typeof e.state?.kg === 'number' ? e.state.kg : 0
  const ours = expect >= 0 && i === expect
  const backward = i < hi
  hi = i
  expect = -1
  if (!ours && backward && onHistoryBack) onHistoryBack()
  syncHistory()
})

export function useStack(): Entry[] {
  const [, set] = useState(0)
  useEffect(() => {
    const l = () => set((n) => n + 1)
    listeners.add(l)
    return () => {
      listeners.delete(l)
    }
  }, [])
  return stack
}

export const top = () => stack[stack.length - 1].route

// onRoute: called at every move between screens (unsubscribe: the returned function)
export function onRoute(l: () => void): () => void {
  listeners.add(l)
  return () => { listeners.delete(l) }
}
export const depth = () => stack.length
