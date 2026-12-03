import { useEffect, useRef, useState } from 'preact/hooks'
import { Modal, noPoster, Spinner } from './parts'
import { markYoutube, ytState } from '../youtube'

// TrailerView: a trailer full screen over the card (its «Трейлер» button), with its sound, closed by Back.
// "kp:<id>": Kinopoisk's, its HLS stream through the server in our <video> — OK pauses, ← → step 10 s; otherwise a
// YouTube key (TMDB's), in YouTube's embedded player with its own controls — OK pauses there too.
export function TrailerView({ id, onClose }: { id: string; onClose: () => void }) {
  return (
    <Modal bare onClose={onClose}>
      {id.startsWith('kp:') ? <KpTrailer id={id.slice(3)} onClose={onClose} /> : <YouTubeTrailer id={id} />}
    </Modal>
  )
}

// playHls: a stream's playlist in a <video> — Safari plays HLS itself, others through hls.js; the returned function
// stops it. muted: started silent (a browser may refuse sound it was not asked for: silent then, on its own)
export function playHls(v: HTMLVideoElement, src: string, muted: boolean, opts: { onFail?: () => void } = {}): () => void {
  let hls: any = null, gone = false
  v.muted = muted
  const go = () => v.play().catch(() => {
    if (gone || v.muted) return
    v.muted = true
    v.play().catch(() => {})
  })
  if (v.canPlayType('application/vnd.apple.mpegurl')) {
    v.src = src
    go()
  } else {
    import('hls.js/light').then(({ default: Hls }) => {
      if (gone) return
      if (!Hls.isSupported()) return opts.onFail?.()
      hls = new Hls({ maxBufferLength: 20 })
      hls.on(Hls.Events.ERROR, (_: unknown, d: any) => { if (d.fatal) opts.onFail?.() })
      hls.loadSource(src)
      hls.attachMedia(v)
      go()
    }, () => opts.onFail?.())
  }
  return () => {
    gone = true
    if (hls) hls.destroy()
    v.pause()
    v.removeAttribute('src')
    v.load()
  }
}

// a key of the remote, the player's own while it is open: OK — pause, ← → — 10 s back and on
function useTrailerKeys(ok: () => void, step?: (d: number) => void) {
  const fns = useRef({ ok, step })
  fns.current = { ok, step }
  useEffect(() => {
    const keys = (e: KeyboardEvent) => {
      const stop = () => { e.preventDefault(); e.stopImmediatePropagation() }
      if (e.key === 'Enter' || e.key === ' ' || e.key === 'MediaPlayPause') { stop(); fns.current.ok() }
      else if (e.key === 'ArrowLeft' || e.key === 'ArrowRight' || e.key === 'ArrowUp' || e.key === 'ArrowDown') {
        stop()
        if (e.key === 'ArrowLeft') fns.current.step?.(-10)
        if (e.key === 'ArrowRight') fns.current.step?.(10)
      }
    }
    document.addEventListener('keydown', keys, true)
    return () => document.removeEventListener('keydown', keys, true)
  }, [])
}

function KpTrailer({ id, onClose }: { id: string; onClose: () => void }) {
  const ref = useRef<HTMLVideoElement>(null)
  const [failed, setFailed] = useState(false)
  const [shown, setShown] = useState(false)
  useEffect(() => {
    const v = ref.current
    if (!v) return
    return playHls(v, '/m/ratings/kp/trailer/' + encodeURIComponent(id) + '/index.m3u8', false, { onFail: () => setFailed(true) })
  }, [id])
  const toggle = () => {
    const v = ref.current
    if (!v) return
    if (v.paused) v.play().catch(() => {})
    else v.pause()
  }
  useTrailerKeys(toggle, (d) => {
    const v = ref.current
    if (v && isFinite(v.duration)) v.currentTime = Math.max(0, Math.min(v.duration - 1, v.currentTime + d))
  })
  if (failed) return <div class="trailerview__error" data-f tabIndex={-1} data-autofocus="" onClick={onClose}>Трейлер не открылся</div>
  return (
    <div class="trailerview" data-f tabIndex={-1} data-autofocus="">
      {/* a poster of its own (a transparent pixel) and hidden till its first frame: without one a TV's browser (Tizen)
          fills the screen with its big «play» sign while the stream loads; our spinner meanwhile */}
      <video ref={ref} class={'trailerview__video' + (shown ? '' : ' trailerview__video--wait')} poster={noPoster}
        playsInline controls autoplay disablePictureInPicture onLoadedData={() => setShown(true)} onPlaying={() => setShown(true)}
        onEnded={onClose} onError={() => setFailed(true)} />
      {shown ? null : <div class="trailerview__wait"><Spinner /></div>}
    </div>
  )
}

// YouTubeTrailer: TMDB's trailer in YouTube's player. A spinner till it begins; nothing from it in 10 s — YouTube is
// out of reach here (youtube.ts: marked for a day, the card then offers Kinopoisk's only) and the screen says so
// instead of a black frame; the player's own error (the video gone, kept off other sites) says that instead
function YouTubeTrailer({ id }: { id: string }) {
  const ref = useRef<HTMLIFrameElement>(null)
  const playing = useRef(true)
  const [state, setState] = useState<'wait' | 'on' | 'down' | 'error'>('wait')
  const began = useRef(false)
  const cmd = (func: string) => ref.current?.contentWindow?.postMessage(JSON.stringify({ event: 'command', func, args: [] }), '*')
  useTrailerKeys(() => {
    cmd(playing.current ? 'pauseVideo' : 'playVideo')
    playing.current = !playing.current
  })
  useEffect(() => {
    const msg = (e: MessageEvent) => {
      if (!ref.current || e.source !== ref.current.contentWindow) return
      const st = ytState(e.data)
      if (st === null) return
      if (typeof st === 'object') {
        began.current = true
        setState('error')
        return
      }
      if (st === 1 || st === 3) {
        if (!began.current) markYoutube(true)
        began.current = true
        setState('on')
      }
    }
    window.addEventListener('message', msg)
    const t = setTimeout(() => {
      if (began.current) return
      markYoutube(false)
      setState('down')
    }, 10000)
    return () => { window.removeEventListener('message', msg); clearTimeout(t) }
  }, [id])
  const listen = () => ref.current?.contentWindow?.postMessage(JSON.stringify({ event: 'listening', id: 1, channel: 'widget' }), '*')
  const src = 'https://www.youtube-nocookie.com/embed/' + encodeURIComponent(id) + '?autoplay=1&controls=1&modestbranding=1&playsinline=1&rel=0' +
    '&iv_load_policy=3&enablejsapi=1&origin=' + encodeURIComponent(location.origin)
  return (
    <div class="trailerview" data-f tabIndex={-1} data-autofocus="">
      {state === 'down' || state === 'error' ? null : (
        // the referrer YouTube wants of an embed (the page sends none: «Error 153»)
        <iframe ref={ref} class="trailerview__video" src={src} allow="autoplay; encrypted-media; fullscreen" allowFullScreen title="Трейлер"
          referrerpolicy="strict-origin-when-cross-origin" onLoad={() => { listen(); setTimeout(listen, 1000) }} />
      )}
      {state === 'wait' ? <div class="trailerview__wait"><Spinner /></div> : null}
      {state === 'down' ? (
        <div class="trailerview__msg">
          <div class="trailerview__msg-title">YouTube не открывается на этом устройстве</div>
          <div class="trailerview__msg-text">Этот трейлер есть только на YouTube, а он, похоже, заблокирован или замедлен в этой сети.
            Трейлеры Кинопоиска работают — у фильмов, где они есть, кнопка «Трейлер» откроет их. YouTube попробуем снова через сутки.</div>
          <div class="trailerview__msg-hint">Назад — закрыть</div>
        </div>
      ) : null}
      {state === 'error' ? (
        <div class="trailerview__msg">
          <div class="trailerview__msg-title">Этот ролик не открывается</div>
          <div class="trailerview__msg-text">YouTube не даёт показать его здесь: ролик удалён или его нельзя смотреть на других сайтах.</div>
          <div class="trailerview__msg-hint">Назад — закрыть</div>
        </div>
      ) : null}
    </div>
  )
}
