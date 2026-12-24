// What older TV engines lack. A Samsung TV of 2020 (Tizen 5.5) runs Chromium 69: without queueMicrotask Preact
// renders nothing at all. Imported first by main.tsx, before anything else runs.

const w = window as unknown as Record<string, unknown>

if (typeof w.queueMicrotask !== 'function') {
  w.queueMicrotask = (f: () => void) => {
    Promise.resolve().then(f).catch((e) => setTimeout(() => { throw e }))
  }
}

if (!Object.fromEntries) {
  Object.fromEntries = <T>(entries: Iterable<readonly [PropertyKey, T]>) => {
    const o: Record<PropertyKey, T> = {}
    for (const [k, v] of Array.from(entries)) o[k as string] = v
    return o
  }
}

if (!String.prototype.matchAll) {
  String.prototype.matchAll = function (this: string, re: RegExp) {
    const r = new RegExp(re.source, re.flags.includes('g') ? re.flags : re.flags + 'g')
    const out: RegExpExecArray[] = []
    for (let m = r.exec(this); m; m = r.exec(this)) {
      out.push(m)
      if (!m[0]) r.lastIndex++
    }
    return out[Symbol.iterator]() as unknown as ReturnType<typeof String.prototype.matchAll>
  } as typeof String.prototype.matchAll
}

// flat, flatMap (Chrome 69): boxes with Chromium 66-68 — without them the user's documents never sync (docsync.ts)
if (!Array.prototype.flat) {
  Object.defineProperty(Array.prototype, 'flat', { configurable: true, writable: true, value: function (this: unknown[], depth = 1) {
    const out: unknown[] = []
    const put = (list: unknown[], d: number) => list.forEach((v) => { if (d > 0 && Array.isArray(v)) put(v, d - 1); else out.push(v) })
    put(this, depth)
    return out
  } })
}
if (!Array.prototype.flatMap) {
  Object.defineProperty(Array.prototype, 'flatMap', { configurable: true, writable: true, value: function (this: unknown[], f: (v: unknown, i: number, all: unknown[]) => unknown, self?: unknown) {
    return this.map(f, self).flat()
  } })
}

// Flex gap (Chrome 84): without it every row of buttons, icons and labels sits glued together. The class switches
// on margins in its place: the build writes them for each flex rule with a gap (vite.config.ts, flexGapFallback).
function flexGap(): boolean {
  const d = document.createElement('div')
  d.style.cssText = 'display:flex;flex-direction:column;row-gap:1px;position:absolute;visibility:hidden'
  d.appendChild(document.createElement('div'))
  d.appendChild(document.createElement('div'))
  document.documentElement.appendChild(d)
  const ok = d.scrollHeight === 1
  d.remove()
  return ok
}
if (!flexGap()) document.documentElement.classList.add('no-flexgap')
