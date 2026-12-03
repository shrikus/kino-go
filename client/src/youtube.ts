// YouTube on this device: many a network keeps it out of reach (blocked or slowed down to nothing), and its embedded
// player then shows a black frame and says nothing. A player that has not begun loading or playing in its time marks
// YouTube out of reach here for a day (this device's alone: another network may let it through, and a day later it is
// tried again); one that plays clears the mark. Out of reach, the card offers Kinopoisk's trailers only.

const key = 'kg_youtube_down'
const day = 24 * 60 * 60 * 1000

// youtubeDown: YouTube did not answer on this device within the last day
export function youtubeDown(): boolean {
  const at = Number(localStorage.getItem(key) || 0)
  return at > 0 && Date.now() - at < day
}

// markYoutube: what a player found — it played (ok) or never began in its time
export function markYoutube(ok: boolean) {
  try {
    if (ok) localStorage.removeItem(key)
    else localStorage.setItem(key, String(Date.now()))
  } catch {
    // storage full or off: the device just tries YouTube again next time
  }
}

// ytState: the state YouTube's embedded player reports in a message (enablejsapi, once asked to «listen»): 1 playing,
// 3 buffering, … ; an error's code as { error }; null — not a player's state message
export function ytState(data: unknown): number | { error: number } | null {
  if (typeof data !== 'string') return null
  let d: any
  try { d = JSON.parse(data) } catch { return null }
  if (d.event === 'onError') return { error: Number(d.info) || 0 }
  if (d.event === 'onStateChange' && typeof d.info === 'number') return d.info
  if (d.event === 'infoDelivery' && d.info && typeof d.info.playerState === 'number') return d.info.playerState
  return null
}
