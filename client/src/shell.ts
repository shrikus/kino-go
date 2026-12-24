// The Samsung TV app's shell: our Tizen app (tizen/) holds this client in a frame — a page opened from the server
// has no access to the TV's own player there, the app's own page has (AVPlay: HEVC, 10 bit, HDR, Dolby Vision, DTS,
// TrueHD, every track of an MKV). The two talk by messages:
//
//	client → app  {kg: 'hello'}                                   is there a shell; it answers {kg: 'shell', avplay, fetch}
//	client → app  {kg: 'fetch', id, url, method, headers, body}   a request this https page may not make (an http
//	                                                              TorrServer: the mixed-content rule), made by the app's
//	                                                              own page, which no such rule binds (fetch: it can)
//	app → client  {kg: 'fetched', id, status, body} | {kg: 'fetched', id, error}   its answer (body: an ArrayBuffer)
//	client → app  {kg: 'fetch-abort', id}                         not wanted any more
//	client → app  {kg: 'hello', name, logo}                      the server's name and logo: the app's start page shows them
//	client → app  {kg: 'play', url, title, position, alt, sub, poster, tracks}   play it full screen (the frame hides
//	                                                              meanwhile); alt: the same at another address, tried when url
//	                                                              fails; sub, poster: the player's heading, as the client's own;
//	                                                              tracks {a, t}: the sound and subtitles chosen in this release
//	                                                              before, by AVPlay's order of each kind (t -1: off)
//	app → client  {kg: 'length', duration}                       the video's length, once it is open (seconds)
//	client → app  {kg: 'marks', marks: {intro, recap, credits}, next}   where to skip (KinoDB, for that length), and whether
//	                                                              a next episode follows: the TV's player shows the skip button
//	client → app  {kg: 'tracks', audio, subs}                     the file's tracks in words ([{name, codec}], the file's order;
//	                                                              subs: those inside the file) — AVPlay names subtitles by number
//	app → client  {kg: 'done', result: {ok, elapsed, position, duration, end, error, tracks}}   stopped (Back, Stop, the end,
//	                                                              an error: AVPlay's; end 'next': «Следующая серия» pressed);
//	                                                              tracks {a?, t?}: what the viewer switched to in this play
//	client → app  {kg: 'exit'}                                    Back with nothing left to go back to: leave the app
//
// The player screen treats it like our Android app's box player (screens/player.tsx: kgPlayerDone).

export const framed = typeof window !== 'undefined' && window.parent !== window

let avplay = false
let proxy = false // the app makes the requests this page may not (an older app does not)

// shellReady: the app's answer to hello came (or it is not there: no frame, no answer within 2 s)
let ready: () => void = () => {}
export const shellReady: Promise<void> = framed ? new Promise((r) => { ready = r; setTimeout(r, 2000) }) : Promise.resolve()

let fetchId = 0
const fetches = new Map<number, { resolve: (r: Response) => void; reject: (e: Error) => void }>()

// tvShell: the TV app's player, when this client runs in it
export const tvShell = {
  has: () => framed && avplay,
  play(url: string, title: string, position: number, alt?: string, head?: { sub: string; poster: string }, tracks?: { a?: number; t?: number }) {
    window.parent.postMessage({ kg: 'play', url, title, position, alt, sub: head?.sub || '', poster: head?.poster || '', tracks: tracks || {} }, '*')
  },
  marks(marks: { intro?: [number, number]; recap?: [number, number]; credits?: [number, number] }, next: boolean) {
    window.parent.postMessage({ kg: 'marks', marks, next }, '*')
  },
  tracks(audio: { name: string; codec: string }[], subs: { name: string; codec: string }[]) {
    window.parent.postMessage({ kg: 'tracks', audio, subs }, '*')
  },
  exit() {
    window.parent.postMessage({ kg: 'exit' }, '*')
  },
  // proxies: the app makes the requests for this page (see shellReady for when it is known)
  proxies: () => framed && proxy,
  // fetch: a request made by the app's page — a string body out, the whole answer back (no streaming); a network
  // failure is a TypeError, as fetch's own
  fetch(url: string, init: RequestInit = {}): Promise<Response> {
    const id = ++fetchId
    const signal = init.signal
    return new Promise<Response>((resolve, reject) => {
      if (signal?.aborted) return reject(new DOMException('Aborted', 'AbortError'))
      fetches.set(id, { resolve, reject })
      signal?.addEventListener('abort', () => {
        if (!fetches.delete(id)) return
        window.parent.postMessage({ kg: 'fetch-abort', id }, '*')
        reject(new DOMException('Aborted', 'AbortError'))
      })
      const headers: Record<string, string> = {}
      new Headers(init.headers).forEach((v, k) => { headers[k] = v })
      window.parent.postMessage({ kg: 'fetch', id, url, method: init.method || 'GET', headers, body: typeof init.body === 'string' ? init.body : null }, '*')
    })
  },
}

// foreignFrame: this client in a frame of some other site (a click made there is made with the viewer's session) — not
// drawn at all. Our Samsung TV app's page is the app package's own: file:, app:, "null" on Tizen. A page of a site can
// be "null" too (sandboxed), so that one counts on a Samsung TV only
export function foreignFrame(): boolean {
  if (!framed) return false
  const tizen = /Tizen/i.test(navigator.userAgent)
  const up = (location as unknown as { ancestorOrigins?: ArrayLike<string> }).ancestorOrigins
  if (up && up.length) {
    return Array.from(up).some((o) => o !== location.origin && (/^https?:/i.test(o) || (!tizen && !/^(file|app):/i.test(o))))
  }
  try {
    if (window.top!.location.origin === location.origin) return false
  } catch { /* another origin's */ }
  return !tizen || /^https?:/i.test(document.referrer) && !document.referrer.startsWith(location.origin + '/')
}

// fromApp: a message of our TV app — its page is the app package's own (file:, app:; Tizen 5.5 says "null"), never a
// site's: a site that put this client in a frame of its own (with the viewer's session) gets no say — no player, no
// requests made through it
function fromApp(e: MessageEvent): boolean {
  return e.source === window.parent && window.parent === window.top && !/^https?:/i.test(e.origin || '')
}

// initShell: asks the frame's parent whether it is our TV app; its answers come only from it
export function initShell(brand: { name: string; logo: string }) {
  if (!framed) return
  window.addEventListener('message', (e) => {
    if (!fromApp(e) || !e.data || typeof e.data !== 'object') return
    const d = e.data as { kg?: string; avplay?: boolean; fetch?: boolean; result?: unknown; duration?: number; id?: number; status?: number; body?: ArrayBuffer | string; error?: string }
    if (d.kg === 'shell') {
      avplay = !!d.avplay
      proxy = !!d.fetch
      ready()
    }
    if (d.kg === 'fetched' && typeof d.id === 'number') {
      const f = fetches.get(d.id)
      if (!f) return
      fetches.delete(d.id)
      const status = d.status || 0
      if (d.error || status < 200 || status > 599) return f.reject(new TypeError('Failed to fetch' + (d.error ? ': ' + d.error : '')))
      f.resolve(new Response([204, 205, 304].includes(status) ? null : d.body ?? '', { status }))
    }
    if (d.kg === 'length') {
      const f = (window as any).kgPlayerLength
      if (typeof f === 'function' && typeof d.duration === 'number') f(d.duration)
    }
    if (d.kg === 'done') {
      const done = (window as any).kgPlayerDone
      if (typeof done === 'function') done(d.result)
    }
  })
  window.parent.postMessage({ kg: 'hello', name: brand.name, logo: brand.logo }, '*')
}
