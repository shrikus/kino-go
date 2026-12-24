// On a TV the viewer stops at a poster before the OK: its card is asked for then (api.ts keeps it, ratings.ts its
// ratings), and opens filled in instead of with placeholders; stopped a while longer, the frame behind the card is
// loaded too. Not while the remote runs along a row: only a poster dwelt on. The server refuses such a request when it
// has a few of them already (tmdb's aheadMax): nothing more is asked of the title then.
import { api, backdropSize, img, type Item } from './api'
import { isTV } from './platform'
import { askRatings } from './ratings'
import { askReactions } from './ui/reactions'

const dwell = 350 // ms
const long = 600 // ms more
let timer: ReturnType<typeof setTimeout> | undefined
let last = ''

export function ahead(item: Item) {
  if (!isTV) return
  clearTimeout(timer)
  timer = setTimeout(() => {
    const key = item.type + ':' + item.id
    if (!item.id || (item.type !== 'movie' && item.type !== 'tv') || key === last) return
    last = key
    const frame = new Promise<void>((ok) => { timer = setTimeout(ok, long) }) // never, when the remote went on
    api.cardAhead(item.type, item.id).then((c) => {
      if (c.logo) new Image().src = img('w500', c.logo) // the title is drawn with it
      askRatings(item, c.imdb || undefined).catch(() => {})
      askReactions(item)
      const b = item.backdrop || c.backdrop // the card shows the row's own first
      if (b) frame.then(() => { new Image().src = img(backdropSize(), b) })
    }, () => { if (last === key) last = '' })
  }, dwell)
}
