// The live search as it goes: the server tells of each tracker as it answers (watch's from=live&stream=1), and the
// releases on the screen are brought up to date tracker by tracker — a slow one keeps nobody waiting.
import type { WatchResult } from './api'

// LivePart: a tracker's releases (several trackers' put together: joinParts)
export type LivePart = Pick<WatchResult, 'items' | 'found' | 'sources'>

// mergeLive: live releases over the ones already shown — the same releases' seeders and leechers now (in place: the
// order and the remote's focus stay), the ones not there yet after them; the trackers that answered as they are now
export function mergeLive(shown: WatchResult, live: LivePart): WatchResult {
  const now = new Map(live.items.map((r) => [r.ref, r]))
  const items = shown.items.map((r) => {
    const l = now.get(r.ref)
    return l ? { ...r, seeders: l.seeders, leechers: l.leechers } : r
  })
  const have = new Set(shown.items.map((r) => r.ref))
  const told = new Set((live.sources || []).map((s) => s.id))
  return {
    ...shown, items: [...items, ...live.items.filter((r) => !have.has(r.ref))], found: Math.max(shown.found, live.found),
    sources: [...(shown.sources || []).filter((s) => !told.has(s.id)), ...(live.sources || [])],
  }
}

export const joinParts = (parts: LivePart[]): LivePart => ({
  items: parts.flatMap((p) => p.items), sources: parts.flatMap((p) => p.sources), found: Math.max(0, ...parts.map((p) => p.found)),
})

// liveParts: the answer's events read as they come; an old TV's browser that cannot read an answer in parts takes them
// all at its end. An answer that broke off before its last event is an error
export async function liveParts(r: Response, onPart: (part: LivePart) => void): Promise<void> {
  let text = ''
  let done = false
  const take = () => {
    for (let i = text.indexOf('\n\n'); i >= 0; i = text.indexOf('\n\n')) {
      const e = JSON.parse(text.slice(0, i).replace(/^data: /, ''))
      text = text.slice(i + 2)
      if (e.done) done = true
      else onPart(e)
    }
  }
  if (r.body && r.body.getReader && typeof TextDecoder !== 'undefined') {
    const reader = r.body.getReader()
    const dec = new TextDecoder()
    for (;;) {
      const x = await reader.read()
      if (x.done) break
      text += dec.decode(x.value, { stream: true })
      take()
    }
  } else {
    text = await r.text()
    take()
  }
  if (!done) throw new Error('ответ оборвался')
}
