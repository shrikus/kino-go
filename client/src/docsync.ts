// The user's documents between this device (localStorage) and the server (/api/me/{kind}, core/users.go): each is one
// JSON kept whole there. Next to the local copy lies the base — the document and its version as the two last agreed
// (kg_base_<kind>@<user>): the local copy differing from it is what the server has not got yet, a reload or a crash
// included. The rules:
//   - a write names its user: a session that became another user's is refused (409), nothing goes into their document;
//   - a write names the version it was made from: refused (412) when another device wrote meanwhile — the document is
//     read again, the two merged (merge.ts) and sent;
//   - a document not read yet in this run is not written: a failed read must not end in our half over the server's;
//   - no network, 5xx, 429: tried again, later and later; another 4xx: not again until the document changes.
// No DOM here: the browser's things come in env (store.ts), a test brings its own (test/docsync.test.ts).
import type { Doc } from './merge.ts'

export interface SyncEnv {
  storage: Pick<Storage, 'getItem' | 'setItem' | 'removeItem'>
  fetch: (url: string, init: RequestInit) => Promise<Response>
  headers: () => Record<string, string>
  off: (kind: string) => boolean // a document this device keeps to itself (syncing off)
  merge: (kind: string, base: Doc, mine: Doc, theirs: Doc) => Doc
  changed: (kind: string) => void // the server's changes came in
  stranger: () => void // the session is gone, or another user's
  wait?: (attempt: number) => number // ms before the next try
}

type Step = 'ok' | 'retry' | 'stop'
interface Base { v: string; text: string }

const VERSION = 'X-KinoGo-Version'
const UNREAD = '?' // the base before the server's document was ever read here
const SOON = 1500
const again = (status: number) => status === 408 || status === 425 || status === 429 || status >= 500
const backoff = (attempt: number) => Math.min(5000 * 2 ** (attempt - 1), 300_000)

// what a page being closed may still send (fetch's keepalive: 64 KB for all the requests together)
const KEEPALIVE = 60_000

export function docSync(env: SyncEnv, parts: Record<string, string[]>) {
  const kinds = Object.keys(parts)
  const st = env.storage
  let user = ''
  let on = false
  let run = 0 // the user's run: answers of an earlier one are dropped
  let fails = 0
  let pause = 0 // the server's Retry-After, ms
  let timer: ReturnType<typeof setTimeout> | undefined
  const queue = new Set<string>()
  const read = new Set<string>() // the server's document was read in this run
  const stale = new Set<string>() // to be read (again) before anything is written
  const refused = new Map<string, string>() // a document the server does not take: not again as it is
  const chain = new Map<string, Promise<Step>>()
  const mem = new Map<string, string>() // the bases the storage had no room for

  const baseKey = (kind: string, who = user) => 'kg_base_' + kind + '@' + who
  const unsentKey = (who: string) => 'kg_unsent@' + who

  // text: the document as kept here, put together without parsing it
  const text = (kind: string) => '{' + parts[kind].flatMap((p) => {
    const v = st.getItem('kg_' + p)
    return v === null ? [] : [JSON.stringify(p) + ':' + v]
  }).join(',') + '}'
  const textOf = (kind: string, d: Doc) => '{' + parts[kind].flatMap((p) => (d[p] === undefined ? [] : [JSON.stringify(p) + ':' + JSON.stringify(d[p])])).join(',') + '}'
  const parse = (s: string): Doc => {
    try {
      const v = JSON.parse(s)
      return v && typeof v === 'object' && !Array.isArray(v) ? v : {}
    } catch {
      return {}
    }
  }

  const getBase = (kind: string, who = user): Base | null => {
    const raw = mem.get(baseKey(kind, who)) ?? st.getItem(baseKey(kind, who))
    if (raw === null || raw === undefined) return null
    const i = raw.indexOf('\n')
    return { v: raw.slice(0, i), text: raw.slice(i + 1) }
  }
  const setBase = (kind: string, v: string, t: string) => {
    const k = baseKey(kind)
    mem.delete(k)
    try {
      st.setItem(k, v + '\n' + t)
    } catch { // no room: for this run only, and no old one left behind
      st.removeItem(k)
      mem.set(k, v + '\n' + t)
    }
  }
  const unsent = (kind: string) => {
    const b = getBase(kind)
    return !!b && text(kind) !== b.text && refused.get(kind) !== text(kind)
  }

  const ask = (kind: string, init: RequestInit, version: string) =>
    env.fetch('/api/me/' + kind, {
      ...init,
      headers: { ...env.headers(), 'X-KinoGo-User': encodeURIComponent(user), ...(version ? { [VERSION]: version } : {}) },
    }).catch(() => null)

  const failed = (r: Response | null): Step => {
    if (r && (r.status === 401 || r.status === 409)) {
      stop()
      env.stranger()
      return 'stop'
    }
    if (r && r.status >= 400 && !again(r.status)) return 'ok' // no use trying again
    const s = r ? Number(r.headers.get('Retry-After')) : 0
    if (s > 0) pause = Math.max(pause, Math.min(s, 3600) * 1000)
    return 'retry'
  }

  // pull: the server's document in, merged with what changed here since the base
  async function pull(kind: string, mine: number): Promise<Step> {
    const known = getBase(kind)
    const r = await ask(kind, { cache: 'no-store' }, known && known.v !== UNREAD ? known.v : '')
    if (mine !== run) return 'stop'
    if (r && r.status === 204) {
      read.add(kind)
      stale.delete(kind)
      return 'ok'
    }
    if (!r || !r.ok) return failed(r)
    const v = r.headers.get(VERSION)
    const got = await r.json().catch(() => undefined)
    if (mine !== run) return 'stop'
    if (!v || got === undefined) return 'retry' // not our server's answer (a hotel's login page, a cut one)
    if (got === null || typeof got !== 'object') {
      setBase(kind, v, '{}') // none there yet: what this device has becomes the user's
    } else {
      const base = getBase(kind) // as it is now: another tab may have moved it
      const theirs = textOf(kind, got)
      const was = text(kind)
      const out = base && was !== base.text ? env.merge(kind, parse(base.text), parse(was), got) : (got as Doc)
      if (textOf(kind, out) !== was) {
        try {
          for (const p of parts[kind]) {
            if (out[p] === undefined) st.removeItem('kg_' + p)
            else st.setItem('kg_' + p, JSON.stringify(out[p]))
          }
        } catch {
          return 'retry' // no room: the base stays, so nothing half written is taken for the viewer's change
        }
        setBase(kind, v, theirs)
        env.changed(kind)
      } else setBase(kind, v, theirs)
    }
    read.add(kind)
    stale.delete(kind)
    return 'ok'
  }

  async function step(kind: string, mine: number, push: boolean): Promise<Step> {
    for (let i = 0; i < 4; i++) {
      if (mine !== run) return 'stop'
      if (env.off(kind)) return 'ok'
      if (!read.has(kind) || stale.has(kind)) {
        const got = await pull(kind, mine)
        if (got !== 'ok') return got
      }
      if (!push || !read.has(kind) || !unsent(kind)) return 'ok'
      const sent = text(kind)
      const r = await ask(kind, { method: 'PUT', body: sent }, getBase(kind)!.v)
      if (mine !== run) return 'stop'
      if (r && r.ok) {
        const v = r.headers.get(VERSION)
        if (v) setBase(kind, v, sent)
        else stale.add(kind)
        return 'ok'
      }
      if (!r || r.status !== 412) {
        const f = failed(r)
        if (f === 'ok') refused.set(kind, sent)
        return f
      }
      stale.add(kind) // written by another device meanwhile
    }
    return 'retry'
  }

  // one request at a time for a document
  const next = (kind: string, push = true): Promise<Step> => {
    const mine = run
    const p = (chain.get(kind) || Promise.resolve('ok' as Step)).then(() => step(kind, mine, push)).catch(() => 'retry' as Step)
    chain.set(kind, p)
    return p
  }

  function schedule(ms: number) {
    clearTimeout(timer)
    timer = setTimeout(() => { timer = undefined; flush() }, ms)
  }

  async function settled(list: string[], steps: Step[]) {
    const bad = list.filter((_, i) => steps[i] === 'retry')
    if (!on) return
    if (!bad.length) {
      if (list.length) fails = 0
      return
    }
    bad.forEach((k) => queue.add(k))
    fails++
    const ms = Math.max((env.wait || backoff)(fails), pause)
    pause = 0
    schedule(ms)
  }

  async function flush() {
    if (!on) return
    clearTimeout(timer)
    timer = undefined
    const list = [...queue]
    queue.clear()
    const mine = run
    const steps = await Promise.all(list.map((k) => next(k)))
    if (mine === run) await settled(list, steps)
  }

  function stop() {
    on = false
    run++
    clearTimeout(timer)
    timer = undefined
    queue.clear()
  }

  return {
    // prepare: before anything is asked — what is here now is where this user's changes are counted from, unless a
    // base says so better
    prepare(name: string) {
      stop()
      user = name
      fails = 0
      read.clear()
      stale.clear()
      refused.clear()
      const kept = st.getItem(unsentKey(name))
      if (kept !== null) { // left here unsent when another user came (leave)
        st.removeItem(unsentKey(name))
        const all = parse(kept) as Record<string, { v: string; base: string; doc: string }>
        for (const kind of kinds) {
          const k = all[kind]
          if (!k || env.off(kind) || getBase(kind)) continue
          try {
            for (const [p, v] of Object.entries(parse(k.doc))) if (parts[kind].includes(p)) st.setItem('kg_' + p, JSON.stringify(v))
          } catch { /* no room */ }
          setBase(kind, k.v, k.base)
        }
      }
      for (const kind of kinds) if (!getBase(kind)) setBase(kind, UNREAD, text(kind))
    },
    // start: the server's documents come in (the app waits for this); what is not sent yet goes up after
    async start() {
      on = true
      const mine = run
      const list = kinds.filter((k) => !env.off(k))
      const steps = await Promise.all(list.map((k) => next(k, false)))
      if (mine !== run) return
      await settled(list, steps)
      for (const k of list) if (unsent(k)) queue.add(k)
      if (queue.size && !timer) schedule(SOON)
    },
    // resume: the session is this user's after all (it had been another's, or gone, when a request was refused)
    resume(name: string) {
      if (on || !user || name !== user) return
      on = true
      fails++ // not at once: refused again, it would go round and round
      for (const k of kinds) if (!env.off(k)) { stale.add(k); queue.add(k) }
      schedule((env.wait || backoff)(fails))
    },
    // leave: user who goes from this device — what the server has not got is kept for their next time here
    leave(who: string) {
      const all: Record<string, { v: string; base: string; doc: string }> = {}
      for (const kind of kinds) {
        const b = getBase(kind, who)
        if (b && !env.off(kind) && text(kind) !== b.text) all[kind] = { v: b.v, base: b.text, doc: text(kind) }
        st.removeItem(baseKey(kind, who))
        mem.delete(baseKey(kind, who))
      }
      if (!who || !Object.keys(all).length) return
      try { st.setItem(unsentKey(who), JSON.stringify(all)) } catch { /* no room */ }
    },
    dirty(kind: string) {
      if (!on || env.off(kind)) return
      queue.add(kind)
      if (!(fails && timer)) schedule(SOON) // failing: at the next try
    },
    // refresh: what other devices wrote comes in; now — tried at once however the last tries went
    refresh(now = false) {
      if (!on || (!now && (fails || queue.size))) return
      for (const k of kinds) {
        if (env.off(k)) continue
        stale.add(k)
        queue.add(k)
      }
      return flush()
    },
    // settle: what is not sent yet goes now, ms at most to wait for it
    async settle(ms = 3000) {
      if (!on) return
      for (const k of kinds) if (!env.off(k) && unsent(k)) queue.add(k)
      if (queue.size) await Promise.race([flush(), new Promise((r) => setTimeout(r, ms))])
    },
    // unload: the page goes away — a small document outlives it (keepalive), a big one may; what does not arrive
    // goes at the next start (the base tells)
    unload() {
      if (!on) return
      let room = KEEPALIVE
      for (const kind of kinds) {
        if (env.off(kind) || !read.has(kind) || !unsent(kind)) continue
        const body = text(kind)
        const size = new TextEncoder().encode(body).length
        const keepalive = size <= room
        if (keepalive) room -= size
        ask(kind, { method: 'PUT', body, ...(keepalive ? { keepalive } : {}) }, getBase(kind)!.v)
      }
    },
    stop,
  }
}
