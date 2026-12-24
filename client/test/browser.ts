// A browser just enough for store.ts and api.ts, and node taught their imports without «.ts». Not a test itself.
import { registerHooks } from 'node:module'

registerHooks({
  resolve: (spec, ctx, next) => next(/^\.\.?\//.test(spec) && !/\.\w+(\?.*)?$/.test(spec) ? spec + '.ts' : spec, ctx),
})

export type Call = { url: string; method: string; body: any; keepalive: boolean }
// browser: fresh storage, events and network; answer — the server's JSON for a request
export function browser(kept: Record<string, string>, answer: (c: Call) => unknown = () => null) {
  const calls: Call[] = [], store = new Map(Object.entries(kept))
  const localStorage = {
    getItem: (k: string) => store.get(k) ?? null, setItem: (k: string, v: string) => { store.set(k, String(v)) }, removeItem: (k: string) => { store.delete(k) },
    key: (i: number) => [...store.keys()][i] ?? null, get length() { return store.size },
  }
  const window = Object.assign(new EventTarget(), { localStorage }) as any
  window.parent = window
  const document = Object.assign(new EventTarget(), { hidden: false, cookie: '' })
  const all: Record<string, unknown> = {
    window, document, localStorage, location: { protocol: 'https:', origin: 'https://kino.test', href: 'https://kino.test/' },
    setInterval: () => 0, // the store's own polling keeps no test alive
    fetch: async (url: string, init: RequestInit = {}) => {
      const c = { url, method: init.method || 'GET', body: init.body ? JSON.parse(String(init.body)) : undefined, keepalive: !!init.keepalive }
      calls.push(c)
      return new Response(JSON.stringify(answer(c)), { headers: { 'X-KinoGo-Version': '1' } })
    },
  }
  for (const [k, v] of Object.entries(all)) Object.defineProperty(globalThis, k, { value: v, configurable: true, writable: true })
  return { calls, store, window, document, json: (k: string) => JSON.parse(store.get(k) || 'null') }
}
let n = 0
// loadStore: store.ts run anew, as a page opened
export const loadStore = (): Promise<typeof import('../src/store.ts')> => import('../src/store.ts?' + ++n)
