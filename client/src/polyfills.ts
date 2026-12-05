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
