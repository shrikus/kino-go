// The Samsung TV app's shell: our Tizen app (tizen/) holds this client in a frame — a page opened from the server
// has no access to the TV's own player there, the app's own page has (AVPlay: HEVC, 10 bit, HDR, Dolby Vision, DTS,
// TrueHD, every track of an MKV). The two talk by messages:
//
//	client → app  {kg: 'hello'}                                   is there a shell; it answers {kg: 'shell', avplay}
//	client → app  {kg: 'play', url, title, position, alt, sub, poster}   play it full screen (the frame hides meanwhile);
//	                                                              alt: the same at another address, tried when url fails;
//	                                                              sub, poster: the player's heading, as the client's own
//	app → client  {kg: 'length', duration}                       the video's length, once it is open (seconds)
//	client → app  {kg: 'marks', marks: {intro, recap, credits}, next}   where to skip (KinoDB, for that length), and whether
//	                                                              a next episode follows: the TV's player shows the skip button
//	client → app  {kg: 'tracks', audio, subs}                     the file's tracks in words ([{name, codec}], the file's order;
//	                                                              subs: those inside the file) — AVPlay names subtitles by number
//	app → client  {kg: 'done', result: {ok, elapsed, position, duration, end, error}}   stopped (Back, Stop, the end, an error:
//	                                                              AVPlay's; end 'next': «Следующая серия» pressed)
//	client → app  {kg: 'exit'}                                    Back with nothing left to go back to: leave the app
//
// The player screen treats it like our Android app's box player (screens/player.tsx: kgPlayerDone).

export const framed = typeof window !== 'undefined' && window.parent !== window

let avplay = false

// tvShell: the TV app's player, when this client runs in it
export const tvShell = {
  has: () => framed && avplay,
  play(url: string, title: string, position: number, alt?: string, head?: { sub: string; poster: string }) {
    window.parent.postMessage({ kg: 'play', url, title, position, alt, sub: head?.sub || '', poster: head?.poster || '' }, '*')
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
}

// initShell: asks the frame's parent whether it is our TV app; its answers come only from it
export function initShell() {
  if (!framed) return
  window.addEventListener('message', (e) => {
    if (e.source !== window.parent || !e.data || typeof e.data !== 'object') return
    const d = e.data as { kg?: string; avplay?: boolean; result?: unknown; duration?: number }
    if (d.kg === 'shell') avplay = !!d.avplay
    if (d.kg === 'length') {
      const f = (window as any).kgPlayerLength
      if (typeof f === 'function' && typeof d.duration === 'number') f(d.duration)
    }
    if (d.kg === 'done') {
      const done = (window as any).kgPlayerDone
      if (typeof done === 'function') done(d.result)
    }
  })
  window.parent.postMessage({ kg: 'hello' }, '*')
}
