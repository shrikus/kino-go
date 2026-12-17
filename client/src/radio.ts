// The radio's player: one audio element for the whole app — a station plays on while the viewer goes about the screens
// (the bar at the bottom: screens/radio.tsx RadioBar), stops when a film or a TV channel starts. The previous and the
// next station follow the list's order (the Radio screen hands it over); with the remote — the channel keys and the
// media keys, while a station plays and no film does. An HLS-only station goes through hls.js where the browser has no
// HLS of its own (as the TV channels do). The volume is this device's.
import type { RadioStation } from './api'

let audio: HTMLAudioElement | null = null
let hls: { destroy: () => void } | null = null
let now: RadioStation | null = null
let list: RadioStation[] = []
let state: 'off' | 'loading' | 'on' | 'error' = 'off'
let volume = Math.min(1, Math.max(0, parseFloat(localStorage.getItem('kg_radio_volume') || '1') || 1))

const tell = () => {
  document.documentElement.classList.toggle('radio-on', !!now)
  window.dispatchEvent(new Event('kg-radio'))
}

export const radio = {
  station: () => now,
  state: () => state,
  volume: () => volume,
  setList(l: RadioStation[]) {
    list = l
  },
  setVolume(v: number) {
    volume = Math.min(1, Math.max(0, v))
    localStorage.setItem('kg_radio_volume', String(volume))
    if (audio) audio.volume = volume
    tell()
  },
  // step: the next (1) or the previous (-1) station of the list
  step(d: number) {
    if (!now || !list.length) return
    const i = list.findIndex((s) => s.id === now!.id)
    radio.play(list[(i + d + list.length) % list.length])
  },
  async play(s: RadioStation) {
    radio.stop()
    now = s
    state = 'loading'
    tell()
    const a = audio || (audio = new Audio())
    a.volume = volume
    a.onplaying = () => { state = 'on'; tell() }
    a.onwaiting = () => { state = 'loading'; tell() }
    a.onerror = () => { if (now === s) { state = 'error'; tell() } }
    if (/\.m3u8(\?|$)/i.test(s.stream) && !a.canPlayType('application/vnd.apple.mpegurl')) {
      const { default: Hls } = await import('hls.js/light')
      if (now !== s) return
      if (Hls.isSupported()) {
        const h = new Hls()
        hls = h
        // a playlist that cannot be had (the network, the station) may give <audio> no error at all: the state
        // would stay «loading» for good
        h.on(Hls.Events.ERROR, (_e, d) => { if (d.fatal && now === s) { state = 'error'; tell() } })
        h.loadSource(s.stream)
        h.attachMedia(a)
      } else a.src = s.stream
    } else a.src = s.stream
    a.play().catch(() => { if (now === s && state !== 'on') { state = 'error'; tell() } })
  },
  stop() {
    if (hls) {
      hls.destroy()
      hls = null
    }
    if (audio) {
      audio.pause()
      audio.removeAttribute('src')
      audio.load()
    }
    if (now) {
      now = null
      state = 'off'
      tell()
    }
  },
}

// the remote while a station plays (not in a film or in a TV channel: their own keys)
window.addEventListener('keydown', (e) => {
  if (!now || document.querySelector('.app--player') || document.documentElement.classList.contains('live-on')) return
  if (e.key === 'ChannelUp' || e.key === 'MediaTrackNext') radio.step(1)
  else if (e.key === 'ChannelDown' || e.key === 'MediaTrackPrevious') radio.step(-1)
  else if (e.key === 'MediaStop' || e.key === 'MediaPlayPause' || e.key === 'MediaPause') radio.stop()
  else return
  e.preventDefault()
})
