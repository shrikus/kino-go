// Three copies of a user's document made one: base — as the server had it when this device last agreed with it, mine —
// as it is here, theirs — as the server has it now (another device wrote it meanwhile). What changed on one side only
// is taken from that side; an entry removed on either side stays removed. Changed on both: the later one where the
// entries carry their time (at), field by field otherwise, this device's where even that does not tell. Pure: no DOM,
// no storage (tested in test/merge.test.ts).

type Obj = Record<string, unknown>
export type Doc = Record<string, unknown>

const isObj = (v: unknown): v is Obj => !!v && typeof v === 'object' && !Array.isArray(v)
const eq = (a: unknown, b: unknown) => a === b || JSON.stringify(a) === JSON.stringify(b)
const own = (o: Obj, k: string) => (Object.prototype.hasOwnProperty.call(o, k) ? o[k] : undefined)

// merge3: one value; undefined — not there
export function merge3(base: unknown, mine: unknown, theirs: unknown): unknown {
  if (eq(mine, theirs) || eq(theirs, base)) return mine
  if (eq(mine, base)) return theirs
  if (mine === undefined || theirs === undefined) return undefined // removed on one side: it does not come back
  if (isObj(mine) && isObj(theirs)) {
    if (typeof mine.at === 'number' && typeof theirs.at === 'number' && mine.at !== theirs.at) return mine.at > theirs.at ? mine : theirs
    return mergeMap(isObj(base) ? base : {}, mine, theirs)
  }
  return mine
}

export function mergeMap(base: Obj, mine: Obj, theirs: Obj, one = merge3): Obj {
  const out: Obj = {}
  for (const k of new Set([...Object.keys(theirs), ...Object.keys(mine)])) {
    if (k === '__proto__') continue
    const v = one(own(base, k), own(mine, k), own(theirs, k))
    if (v !== undefined) out[k] = v
  }
  return out
}

// mergeList: a list of entries told apart by key: the server's order, what was added here before it
export function mergeList(base: unknown[], mine: unknown[], theirs: unknown[], key: (v: any) => string): unknown[] {
  const map = (l: unknown[]) => new Map(l.filter((v) => v !== null && v !== undefined).map((v) => [key(v), v] as const))
  const b = map(base), m = map(mine), t = map(theirs)
  const out: unknown[] = []
  for (const [k, v] of m) if (!t.has(k) && !b.has(k)) out.push(v)
  for (const [k, v] of t) {
    const x = merge3(b.get(k), m.get(k), v)
    if (x !== undefined) out.push(x)
  }
  return out
}

const list = (v: unknown) => (Array.isArray(v) ? v : [])
const obj = (v: unknown) => (isObj(v) ? v : {})
const itemKey = (i: any) => i.type + ':' + i.id
const later = (_: unknown, m: unknown, t: unknown) => (typeof m === 'number' && typeof t === 'number' ? Math.max(m, t) : undefined)

// mergePart: one local key of a document (store.ts parts); defaults — the settings' own: a device writes them all with
// its first change, and one never touched there must not go over what another device set
function mergePart(part: string, base: unknown, mine: unknown, theirs: unknown, defaults: Obj): unknown {
  if (part !== 'settings' && (eq(mine, theirs) || eq(theirs, base))) return mine
  if (eq(mine, base)) return theirs
  switch (part) {
    case 'settings': {
      const m = { ...obj(mine) }
      for (const k of Object.keys(defaults)) if (own(obj(base), k) === undefined && eq(own(m, k), defaults[k])) delete m[k]
      return mergeMap(obj(base), m, obj(theirs))
    }
    case 'bookmarks':
      return mergeList(list(base), list(mine), list(theirs), itemKey)
    case 'history':
      return mergeList(list(base), list(mine), list(theirs), (w) => itemKey(w.item || {})).sort((a: any, b: any) => (b.at || 0) - (a.at || 0))
    case 'searches':
      return mergeList(list(base), list(mine), list(theirs), (q) => String(q).toLowerCase())
    case 'started': // a time per release
      return mergeMap(obj(base), obj(mine), obj(theirs), (b, m, t) => later(b, m, t) ?? merge3(b, m, t))
    case 'tv': {
      const b = obj(base), m = obj(mine), t = obj(theirs)
      const playlists = mergeList(list(b.playlists), list(m.playlists), list(t.playlists), (p) => String(p.url))
      const { playlists: _, ...rest } = mergeMap(b, m, t)
      return { ...rest, fav: mergeList(list(b.fav), list(m.fav), list(t.fav), String), ...(playlists.length ? { playlists } : {}) }
    }
  }
  return mergeMap(obj(base), obj(mine), obj(theirs))
}

export function mergeDoc(parts: string[], base: Doc, mine: Doc, theirs: Doc, defaults: Obj = {}): Doc {
  const out: Doc = {}
  for (const p of parts) {
    const v = mergePart(p, base[p], mine[p], theirs[p], defaults)
    if (v !== undefined) out[p] = v
  }
  return out
}
