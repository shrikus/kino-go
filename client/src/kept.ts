// What the server said of the series watched, kept on the device between the app's runs — so «Продолжить просмотр» and
// the watched marks are drawn at once at the start, not when the answer comes. The user's own (another one's is not
// read), a day at most: asked again anyway, only drawn meanwhile.
const DAY = 24 * 3600 * 1000

export function readKept<T>(name: string, now = Date.now()): T | null {
  try {
    const x = JSON.parse(localStorage.getItem('kg_kept_' + name) || 'null')
    return x && x.of === (localStorage.getItem('kg_user') || '') && now - x.at < DAY && now >= x.at ? x.v as T : null
  } catch {
    return null
  }
}

export function writeKept(name: string, v: unknown) {
  try {
    localStorage.setItem('kg_kept_' + name, JSON.stringify({ of: localStorage.getItem('kg_user') || '', at: Date.now(), v }))
  } catch { /* no room: asked at the next start, as before */ }
}
