// Live TV: the categories on the left, the category's channels as tiles on the right (logo, what is on, how far it
// has gone), over them the focused channel's programme. OK opens a channel full screen: ↑ ↓ switch channels within
// the category, OK shows what is on, Back returns to the tiles. A box with its own player opens channels there.
import { useAmbient } from '../ui/ambient'
import { useEffect, useMemo, useRef, useState } from 'preact/hooks'
import { api, type TvChannel, type TvProg } from '../api'
import { focus, pushBack } from '../nav'
import { isTV } from '../platform'
import { go } from '../router'
import { settings, tv } from '../store'
import { openAll } from '../tvlist'
import { IconFull, IconMute, IconVolume } from '../ui/icons'
import { Button, noPoster, Spinner } from '../ui/parts'
import { Layered } from '../ui/layer'
import { radio } from '../radio'

const FAV = '★'
const ALL = '*'

const hm = (t: number) => new Date(t * 1000).toLocaleTimeString('ru-RU', { hour: '2-digit', minute: '2-digit' })
const progress = (p?: TvProg) => (p ? Math.min(100, Math.max(0, ((Date.now() / 1000 - p.start) / (p.stop - p.start)) * 100)) : 0)
const groupName = (g: string) => (g === FAV ? '★ Избранное' : g === ALL ? 'Все каналы' : g)

export function Tv({ active }: { active: boolean }) {
  useAmbient(active) // the backgrounds' ground (dark, or the warm gradient) (under the guide; the channel's picture plays over it)
  const [data, setData] = useState<{ groups: string[]; channels: TvChannel[] } | null>(null)
  const [error, setError] = useState('')
  const [now, setNow] = useState<Record<string, { now?: TvProg; next?: TvProg }>>({})
  const [state, setState] = useState(tv.get())
  const [group, setGroup] = useState(state.group || '')
  const [sel, setSelNow] = useState<TvChannel | null>(null)
  // the channel shown above: after a short stop on it — a run over the grid does not draw the screen at every step
  const selTimer = useRef(0)
  const setSel = (c: TvChannel | null) => {
    clearTimeout(selTimer.current)
    selTimer.current = window.setTimeout(() => setSelNow(c), 150)
  }
  const [playing, setPlaying] = useState<TvChannel | null>(null)
  const [banner, setBanner] = useState(0) // a change bumps it: the banner shows for a few seconds
  const [guide, setGuide] = useState<TvProg[] | null>(null)
  const [volume, setVolume] = useState(() => Number(localStorage.getItem('kg_volume') || '1'))
  const [muted, setMuted] = useState(false)
  // a note over the grid for a moment (the box's player did not get a channel)
  const [note, setNote] = useState('')
  useEffect(() => {
    if (!note) return
    const t = setTimeout(() => setNote(''), 4000)
    return () => clearTimeout(t)
  }, [note])
  useEffect(() => { localStorage.setItem('kg_volume', String(volume)) }, [volume])
  const setVol = (v: number) => {
    setVolume(Math.round(Math.min(1, Math.max(0, v)) * 100) / 100)
    setMuted(false)
  }
  const android = (window as any).AndroidJS
  const boxPlayer = !!(android && android.openPlayer && settings.get().player === 'box')
  // frames of what is on (Settings → ТВ): new ones every 10 minutes, taken by the server for the tiles on screen
  const previews = settings.get().tvPreviews
  const [bucket, setBucket] = useState(() => Math.floor(Date.now() / 600000))
  useEffect(() => {
    if (!previews || !active) return
    const t = setInterval(() => setBucket(Math.floor(Date.now() / 600000)), 60000)
    return () => clearInterval(t)
  }, [previews, active])

  // the playlists here (the account's and this device's): opened on the server (loaded there if they are not yet), then their channels
  const [keys, setKeys] = useState<string[]>([])
  useEffect(() => {
    openAll().then(async ({ keys: own, sources }) => {
      // and the playlists an admin shares with this user (their keys only; an admin has their own)
      const shared = await api.tvShared().catch(() => [])
      const keys = [...own, ...shared.filter((p) => !p.url && !own.includes(p.key)).map((p) => p.key)]
      setKeys(keys)
      const d = await api.tvChannels(keys)
      setData(d)
      if (!d.channels.length) {
        const errs = Object.values(sources).map((s) => s.error).filter(Boolean)
        if (errs.length) setError(errs.join('; '))
      }
    }).catch((e) => setError(String(e.message || e)))
  }, [])
  // what is on: every minute while the screen is shown
  useEffect(() => {
    if (!active) return
    if (!keys.length) return
    // every minute; every 10 s while the server's guide is still coming (just after it started)
    // an answer that comes after the screen was left starts nothing: one chain of asks, ended with the screen
    let t: ReturnType<typeof setTimeout>
    let stop = false
    const load = () => api.tvNow(keys).then((n) => {
      if (stop) return
      setNow(n)
      t = setTimeout(load, Object.keys(n).length ? 60000 : 10000)
    }, () => { if (!stop) t = setTimeout(load, 60000) })
    load()
    return () => { stop = true; clearTimeout(t) }
  }, [active, keys.join(',')])
  // leaving the screen stops the picture
  useEffect(() => {
    if (!active) setPlaying(null)
  }, [active])

  const groups = useMemo(() => {
    if (!data) return []
    const out = data.groups.slice()
    if (state.fav.length) out.unshift(FAV)
    out.push(ALL)
    return out
  }, [data, state.fav.length])
  const current = group && groups.includes(group) ? group : groups[0] || ''
  const inGroup = (g: string) => {
    if (!data) return []
    if (g === ALL) return data.channels
    if (g === FAV) return state.fav.map((id) => data.channels.find((c) => c.id === id)).filter(Boolean) as TvChannel[]
    return data.channels.filter((c) => c.group === g)
  }
  const counts = useMemo(() => Object.fromEntries(groups.map((g) => [g, inGroup(g).length])), [groups, state.fav])
  const list = useMemo(() => inGroup(current), [data, current, state.fav])

  // the channel described on top: the focused one (its programme a moment after the focus stops on it)
  const shown = sel || list.find((c) => c.id === state.last) || list[0] || null
  // once per draw, not per tile (a thousand channels: a million comparisons at every step)
  const hasLast = list.some((x) => x.id === state.last)
  const favs = new Set(state.fav)
  useEffect(() => {
    if (!shown) return
    setGuide(null)
    // the focus moved on before the answer came: it is not this channel's programme
    let alive = true
    const t = setTimeout(() => api.tvGuide(shown.id).then((g) => { if (alive) setGuide(g) }, () => { if (alive) setGuide([]) }), 300)
    return () => { alive = false; clearTimeout(t) }
  }, [shown && shown.id])

  // a long OK on a tile: into or out of the favourites
  const gridRef = useRef<HTMLDivElement>(null)
  const toggleFav = useRef<(id: string) => void>(() => {})
  toggleFav.current = (id) => {
    tv.toggleFav(id)
    setState(tv.get())
  }
  useEffect(() => {
    const el = gridRef.current
    if (!el) return
    const h = (e: Event) => {
      const id = (e.target as HTMLElement).closest<HTMLElement>('.tvt')?.dataset.id
      if (id) toggleFav.current(id)
    }
    el.addEventListener('longpress', h)
    return () => el.removeEventListener('longpress', h)
  }, [!!data && data.channels.length > 0])

  const pickGroup = (g: string) => {
    setGroup(g)
    tv.set({ group: g })
  }
  async function play(c: TvChannel) {
    radio.stop() // a channel: the radio stops
    frameQueue.splice(0) // the frames wait: the subscription's connections go to the channel
    tv.set({ last: c.id })
    setState(tv.get())
    if (boxPlayer) {
      try {
        const p = await api.tvPlay(c.id)
        android.openPlayer(p.direct, JSON.stringify({ title: c.name }))
      } catch (e) {
        setNote(c.name + ': ' + String((e as Error).message || e)) // the grid stays: say it over it
      }
      return
    }
    setPlaying(c)
    setBanner(Date.now())
  }
  // step: the next or the previous channel of the category
  const step = (d: number) => {
    if (!playing || !list.length) return
    const i = list.findIndex((c) => c.id === playing.id)
    const next = list[(i + d + list.length) % list.length]
    setPlaying(next)
    setSel(next)
    setBanner(Date.now())
    tv.set({ last: next.id })
  }

  // the banner hides a few seconds after a change
  const [bannerOn, setBannerOn] = useState(false)
  useEffect(() => {
    if (!banner) return
    setBannerOn(true)
    const t = setTimeout(() => setBannerOn(false), 4500)
    return () => clearTimeout(t)
  }, [banner])

  // full screen takes the keys: ↑ ↓ — channels, OK — what is on, Back — the tiles again
  const stepRef = useRef(step)
  stepRef.current = step
  const full = !!playing
  useEffect(() => {
    if (!full) return
    document.documentElement.classList.add('live-on') // the menu and the top bar step aside
    const out = () => {
      const id = tv.get().last
      if (document.fullscreenElement) document.exitFullscreen().catch(() => {}) // the tiles: out of full screen too
      setPlaying(null)
      setTimeout(() => focus(document.querySelector<HTMLElement>(`.screen.active .tvt[data-id="${id}"]`)), 0) // on the channel watched
    }
    outRef.current = out
    const offBack = pushBack(() => { out(); return true })
    const keys = (e: KeyboardEvent) => {
      const stop = () => { e.preventDefault(); e.stopImmediatePropagation() }
      if (e.key === 'ArrowUp' || e.key === 'ChannelUp' || e.key === 'PageUp') { stop(); stepRef.current(-1) }
      else if (e.key === 'ArrowDown' || e.key === 'ChannelDown' || e.key === 'PageDown') { stop(); stepRef.current(1) }
      else if (e.key === 'Enter' || e.key === 'ArrowLeft' || e.key === 'ArrowRight') { stop(); setBanner(Date.now()) }
    }
    document.addEventListener('keydown', keys, true)
    return () => {
      document.removeEventListener('keydown', keys, true)
      offBack()
      document.documentElement.classList.remove('live-on')
    }
  }, [full])
  const outRef = useRef<() => void>(() => {})
  // Back on a tile goes to the categories (on a category: the side menu, as on any screen). After the full-screen
  // effect: its cleanup clears the handler, this one puts it back.
  useEffect(() => {
    if (!active || full) return
    return pushBack(() => {
      const cur = document.querySelector<HTMLElement>('.screen.active .tvt.focused')
      if (!cur) return false
      focus(document.querySelector<HTMLElement>('.screen.active .tvg__group--on'))
      return true
    })
  }, [active, full])

  const toSettings = () => go({ name: 'settings', section: 'tv' }) // over the stack: Back returns to the TV
  if (error && !data) {
    return (
      <div class="page">
        <div class="error">{error}</div>
        <div class="settings__buttons"><Button primary autofocus onClick={toSettings}>Открыть настройки</Button></div>
      </div>
    )
  }
  if (!data) return <div class="page"><Spinner /></div>
  if (!data.channels.length) {
    return (
      <div class="page">
        <h1 class="page__title">ТВ</h1>
        <div class="muted">{error ? 'Плейлист не загрузился: ' + error : 'Каналов нет: добавьте плейлист этого устройства в Настройках → ТВ.'}</div>
        <div class="settings__buttons"><Button primary autofocus onClick={toSettings}>Открыть настройки</Button></div>
      </div>
    )
  }

  const at = Date.now() / 1000
  const onAir = guide ? guide.find((p) => p.start <= at && p.stop > at) : undefined
  const shownNow = shown ? (now[shown.id] && now[shown.id].now ? now[shown.id].now : onAir) : undefined
  const later = (guide || []).filter((p) => p.start > at).slice(0, 4)
  const playingNow = playing ? now[playing.id] : undefined
  return (
    <div class="tvg">
      <div class="tvg__groups">
        {groups.map((g) => (
          <button key={g} class={'tvg__group' + (g === current ? ' tvg__group--on' : '')} data-f tabIndex={-1} onClick={() => pickGroup(g)}>
            <span class="tvg__group-name">{groupName(g)}</span>
            <span class="tvg__group-n">{counts[g]}</span>
          </button>
        ))}
      </div>
      <div class="tvg__main">
        {shown ? (
          <div class="tvg__hero">
            <div class="tvg__hero-logo">{shown.logo ? <img src={shown.logo} alt="" /> : null}</div>
            <div class="tvg__hero-now">
              <div class="tvg__hero-name">{shown.name}{state.fav.includes(shown.id) ? <i class="tvg__star">★</i> : null}</div>
              {shownNow ? (
                <>
                  <div class="tvg__hero-title">{shownNow.title}</div>
                  <div class="tvg__hero-time">
                    <span>{hm(shownNow.start)}</span>
                    <span class="tvg__bar"><i style={{ width: progress(shownNow) + '%' }} /></span>
                    <span>{hm(shownNow.stop)}</span>
                  </div>
                  {onAir && onAir.desc ? <div class="tvg__hero-desc">{onAir.desc}</div> : null}
                </>
              ) : <div class="muted">Программы передач нет</div>}
            </div>
            {later.length ? (
              <div class="tvg__later">
                <div class="tvg__later-title">Дальше</div>
                {later.map((p) => (
                  <div key={p.start} class="tvg__item"><span class="tvg__item-time">{hm(p.start)}</span><span class="tvg__item-title">{p.title}</span></div>
                ))}
              </div>
            ) : null}
          </div>
        ) : null}
        <div class="tvg__head">
          <span class="tvg__head-name">{groupName(current)}</span>
          <span class="muted">{isTV ? 'OK — смотреть · долгое OK — в избранное или из него' : 'Клик — смотреть · правый клик — в избранное или из него'}</span>
        </div>
        <div class="tvg__grid" ref={gridRef}>
          {list.map((c, i) => {
            const n = now[c.id] && now[c.id].now
            return (
              <button key={c.id} data-id={c.id} class={'tvt' + (c.id === state.last ? ' tvt--last' : '')} data-f tabIndex={-1}
                data-autofocus={(hasLast ? c.id === state.last : i === 0) ? '' : undefined}
                onFocus={() => setSel(c)} onMouseEnter={() => setSel(c)} onClick={() => play(c)}
                onContextMenu={(e) => { e.preventDefault(); toggleFav.current(c.id) }}>
                <span class={'tvt__logo' + (previews ? ' tvt__logo--frame' : '')}>
                  {c.logo ? <img class="tvt__mark" src={c.logo} loading="lazy" decoding="async" alt="" /> : <span class="tvt__noimg">{c.name}</span>}
                  {previews ? <Frame key={c.id + bucket} id={c.id} bucket={bucket} /> : null}
                  <span class="tvt__n">{i + 1}</span>
                  {favs.has(c.id) ? <span class="tvt__star">★</span> : null}
                </span>
                <span class="tvt__name">{c.name}</span>
                <span class="tvt__now">{n ? n.title : ' '}</span>
                <span class="tvg__bar"><i style={{ width: progress(n) + '%' }} /></span>
              </button>
            )
          })}
        </div>
      </div>
      {note ? <Layered><div class="settings__note">{note}</div></Layered> : null}
      {playing ? (
        <div class="tvg__full" onMouseMove={() => setBanner(Date.now())}
          onWheel={isTV ? undefined : (e) => { e.preventDefault(); setVol((muted ? 0 : volume) - Math.sign(e.deltaY) * 0.05); setBanner(Date.now()) }}>
          <LiveVideo channel={playing} volume={volume} muted={muted} onClick={() => setBanner(Date.now())} />
          {bannerOn ? (
            <div class="tvg__banner">
              {playing.logo ? <img class="tvg__banner-logo" src={playing.logo} alt="" /> : null}
              <div class="tvg__banner-text">
                <div class="tvg__banner-name"><span class="tvg__banner-n">{list.findIndex((c) => c.id === playing.id) + 1}</span>{playing.name}</div>
                {playingNow && playingNow.now ? (
                  <>
                    <div><span class="tvg__item-time">{hm(playingNow.now.start)}</span>{playingNow.now.title}</div>
                    <span class="tvg__bar tvg__bar--big"><i style={{ width: progress(playingNow.now) + '%' }} /></span>
                  </>
                ) : null}
                {playingNow && playingNow.next ? <div class="tvg__banner-next"><span class="tvg__item-time">{hm(playingNow.next.start)}</span>{playingNow.next.title}</div> : null}
              </div>
              <div class="tvg__banner-side">
                <div>{groupName(current)}{isTV ? ' · ↑ ↓ — каналы' : ''}</div>
                {isTV ? null : (
                  <div class="tvg__volume" onClick={(e) => e.stopPropagation()}>
                    <button class="pbtn" title={muted ? 'Включить звук' : 'Выключить звук'} onClick={() => setMuted((x) => !x)}>
                      {muted || volume === 0 ? <IconMute /> : <IconVolume />}
                    </button>
                    <input class="player__volume" type="range" min="0" max="1" step="0.05" value={muted ? 0 : volume}
                      onInput={(e) => setVol(Number((e.target as HTMLInputElement).value))} />
                    <span class="tvg__volume-n">{muted ? 0 : Math.round(volume * 100)}%</span>
                  </div>
                )}
                <div class="tvg__banner-buttons">
                  <button class="btn" onClick={(e) => { e.stopPropagation(); step(-1) }}>Предыдущий</button>
                  <button class="btn" onClick={(e) => { e.stopPropagation(); step(1) }}>Следующий</button>
                  <button class="btn tvg__fs" title="Во весь экран" onClick={(e) => { e.stopPropagation(); liveFullscreen() }}><IconFull /></button>
                  <button class="btn btn--primary" onClick={(e) => { e.stopPropagation(); outRef.current() }}>К каналам</button>
                </div>
              </div>
            </div>
          ) : null}
        </div>
      ) : null}
    </div>
  )
}

// Frames come through a queue: two at a time, the tiles on screen only, each given up after 8 s — a channel that
// does not answer never holds the others (nor the browser's few connections to the server, which the programme
// needs too). A tile scrolled away or a category left drops its place in the queue.
type FrameJob = { url: string; done: (src: string | null, later?: boolean) => void; ctl: AbortController; started: boolean }
const frameQueue: FrameJob[] = []
let frameRunning = 0
function frameNext() {
  while (frameRunning < 2) {
    const job = frameQueue.shift()
    if (!job) return
    frameRunning++
    job.started = true
    const timer = setTimeout(() => job.ctl.abort(), 8000)
    const get = async () => {
      const r = await fetch(job.url, { signal: job.ctl.signal })
      if (r.status === 503) return job.done(null, true)
      const b = r.ok ? await r.blob() : null
      job.done(b && b.size ? URL.createObjectURL(b) : null)
    }
    get().catch(() => job.done(null))
      .finally(() => { clearTimeout(timer); frameRunning--; frameNext() })
  }
}

// Frame: a frame of what a channel shows, over its tile once it has come
function Frame({ id, bucket }: { id: string; bucket: number }) {
  const ref = useRef<HTMLImageElement>(null)
  const [src, setSrc] = useState<string | null>(null)
  useEffect(() => {
    const el = ref.current
    if (!el) return
    let job: FrameJob | null = null
    let url: string | null = null
    let retry: ReturnType<typeof setTimeout> | undefined
    let seen = false
    const drop = () => {
      if (!job) return
      const i = frameQueue.indexOf(job)
      if (i >= 0) frameQueue.splice(i, 1)
      else if (job.started) job.ctl.abort()
      job = null
    }
    const ask = () => {
      if (job || url || !seen) return
      job = {
        url: `/m/iptv/thumb/${encodeURIComponent(id)}?t=${bucket}`, ctl: new AbortController(), started: false,
        // later: the server is not taking frames now (a channel is playing) — again in 30 s
        done: (u, later) => { job = null; if (u) { url = u; setSrc(u) } else if (later) retry = setTimeout(ask, 30000) },
      }
      frameQueue.push(job)
      frameNext()
    }
    const io = new IntersectionObserver(([e]) => {
      seen = e.isIntersecting
      if (seen) ask()
      else drop()
    }, { rootMargin: '200px' })
    io.observe(el)
    return () => { io.disconnect(); drop(); clearTimeout(retry); if (url) URL.revokeObjectURL(url) }
  }, [id, bucket])
  useEffect(() => {
    if (src && ref.current) ref.current.parentElement!.classList.add('tvt__logo--shot')
  }, [src])
  return <img ref={ref} class="tvt__frame" src={src || undefined} alt="" />
}

// one stream at a time: a new one stops whatever played before (a quick switch never leaves two sounds)
// liveFullscreen: the page full screen (and back); an iPhone gives a page none — the video itself goes full screen in
// the system's player
function liveFullscreen() {
  if (typeof document.documentElement.requestFullscreen !== 'function') {
    const v = live && (live.video as any)
    if (v && typeof v.webkitEnterFullscreen === 'function') v.webkitEnterFullscreen()
    return
  }
  document.fullscreenElement ? document.exitFullscreen() : document.documentElement.requestFullscreen().catch(() => {})
}

let live: { hls: any; video: HTMLVideoElement } | null = null
function stopLive() {
  if (!live) return
  if (live.hls) live.hls.destroy()
  live.video.pause()
  live.video.removeAttribute('src')
  live.video.load()
  live = null
}

// LiveVideo: a channel's stream behind everything, always whole on the screen (HLS: hls.js where the browser has
// no HLS of its own)
function LiveVideo({ channel, volume, muted, onClick }: { channel: TvChannel; volume: number; muted: boolean; onClick: () => void }) {
  const video = useRef<HTMLVideoElement>(null)
  const [error, setError] = useState('')
  const [waiting, setWaiting] = useState(true)
  const sound = () => {
    const v = video.current
    if (v) { v.volume = volume; v.muted = muted }
  }
  useEffect(sound, [volume, muted])

  useEffect(() => {
    const v = video.current
    if (!v) return
    let gone = false
    stopLive()
    setError('')
    setWaiting(true)
    api.tvPlay(channel.id).then(async (p) => {
      if (gone) return
      const { default: Hls } = await import('hls.js/light')
      if (gone) return
      stopLive()
      document.querySelectorAll('video').forEach((x) => x !== v && x.pause())
      if (Hls.isSupported()) {
        const hls = new Hls({ backBufferLength: 30 })
        live = { hls, video: v }
        let recovers = 0 // a decoding error that comes back each time: twice tried, then said (no endless spinner)
        hls.on(Hls.Events.ERROR, (_: unknown, d: any) => {
          if (!d.fatal) return
          if (d.type === Hls.ErrorTypes.MEDIA_ERROR && recovers < 2) {
            recovers++
            hls.recoverMediaError()
          } else if (d.type === Hls.ErrorTypes.MEDIA_ERROR) setError('Канал не воспроизводится в этом браузере (ошибка декодирования)')
          else setError(d.response && d.response.code ? 'Канал не отвечает (HTTP ' + d.response.code + ')' : 'Канал не открылся')
        })
        hls.loadSource(p.url)
        hls.attachMedia(v)
      } else if (v.canPlayType('application/vnd.apple.mpegurl')) {
        v.src = p.url
        live = { hls: null, video: v }
      } else setError('Этот браузер не умеет HLS')
      v.play().catch(() => {})
    }, (e) => setError(String(e.message || e)))
    return () => {
      gone = true
      if (live && live.video === v) stopLive()
    }
  }, [channel.id])

  return (
    <div class="tvg__stage" onClick={onClick}>
      <video ref={video} poster={noPoster} autoPlay playsInline onPlaying={() => { setWaiting(false); sound() }} onWaiting={() => setWaiting(true)} />
      {error ? <div class="tvg__note">{error}</div> : waiting ? <div class="tvg__note"><Spinner /></div> : null}
    </div>
  )
}
