// Matroska frames to MP4 fragments, a track each: the video with decode times derived from the frames' own times
// (Matroska keeps only presentation times), the audio laid end to end at its codec's frame size.

import type { Frame, MkvTrack } from './ebml.ts'
import { fragment, type Sample } from './mp4.ts'
import { dvStrip, frameSamples, nalLength } from './codecs.ts'

const REORDER = 16 // the most frames a decoder ever holds back (B-frame pyramids are well within it)

interface Pending { pts: number; key: boolean; data: Uint8Array }
interface Timed extends Pending { dts: number }

// VideoMux: frames in decode order with their presentation times in; samples with decode times, durations and
// composition offsets out. The k-th decode time is the k-th smallest presentation time: with frames reordered by at
// most REORDER places, that is known once REORDER more have come.
export class VideoMux {
  private queue: Pending[] = []
  private sorted: number[] = [] // the presentation times of the queue, in order
  private ready: Timed[] = []
  private lastDts = -Infinity
  private frameDur: number
  private started = false
  private firstKey = 0
  private strip = 0 // HEVC: the NAL length size, for Dolby Vision's units to go
  readonly timescale = 90000
  private tickNs: number
  constructor(track: MkvTrack, tickNs: number) {
    this.tickNs = tickNs
    this.frameDur = track.defaultDuration ? Math.round((track.defaultDuration * this.timescale) / 1e9) : 3754 // 23.976 fps
    if (track.codecId === 'V_MPEGH/ISO/HEVC' && track.codecPrivate && track.codecPrivate.length > 22) this.strip = nalLength(track.codecPrivate)
  }
  // ticks: the file's ticks in this timescale
  private ticks(t: number) {
    return Math.round((t * this.tickNs * this.timescale) / 1e9)
  }
  // reset: a seek — what was held goes; the next frame to take is a keyframe
  reset() {
    this.queue = []
    this.sorted = []
    this.ready = []
    this.lastDts = -Infinity
    this.started = false
  }
  // push: a frame; false when it was dropped (before the first keyframe, or a picture that leans on frames before it)
  push(f: Frame): boolean {
    const pts = this.ticks(f.time)
    if (!this.started) {
      if (!f.key) return false
      this.started = true
      this.firstKey = pts
    } else if (pts < this.firstKey) return false // an open GOP's leading pictures right after a seek
    const data = this.strip ? dvStrip(f.data, this.strip) : f.data
    this.queue.push({ pts, key: f.key, data })
    let i = this.sorted.length
    while (i > 0 && this.sorted[i - 1] > pts) i--
    this.sorted.splice(i, 0, pts)
    while (this.queue.length > REORDER) this.assign()
    return true
  }
  private assign() {
    const s = this.queue.shift()!
    let dts = this.sorted.shift()!
    if (dts <= this.lastDts) dts = this.lastDts + 1
    this.lastDts = dts
    this.ready.push({ ...s, dts })
  }
  get first(): number | null {
    return this.started ? this.firstKey / this.timescale : null
  }
  // take: a fragment of what is ready (all of it at the end: drain) — null when nothing is
  take(drain = false): { data: Uint8Array; start: number; end: number; bytes: number } | null {
    if (drain) while (this.queue.length) this.assign()
    const n = drain ? this.ready.length : this.ready.length - 1 // the last waits for the next one's time
    if (n <= 0) return null
    const samples: Sample[] = []
    let bytes = 0, start = Infinity, end = -Infinity
    for (let i = 0; i < n; i++) {
      const s = this.ready[i]
      const next = this.ready[i + 1]
      let dur = next ? next.dts - s.dts : this.frameDur
      if (next && dur > 0 && dur < 10 * this.timescale) this.frameDur = dur
      if (dur <= 0) dur = 1
      samples.push({ data: s.data, duration: dur, cto: s.pts - s.dts, key: s.key })
      bytes += s.data.length
      start = Math.min(start, s.pts)
      end = Math.max(end, s.pts + dur)
    }
    const data = fragment(this.ready[0].dts, samples)
    this.ready = this.ready.slice(n)
    return { data, start: start / this.timescale, end: end / this.timescale, bytes }
  }
}

// AudioMux: frames laid end to end — each the codec's frame size long (Matroska's millisecond times would leave
// gaps and overlaps between them); laid anew where the file's times jump (a cut, a seek)
export class AudioMux {
  private samples: Sample[] = []
  private dts0 = 0
  private next = -1 // where the next frame goes
  private lastTime = NaN
  private held: { time: number; data: Uint8Array } | null = null // a frame whose length the next one's time tells
  private pending: { data: Uint8Array; start: number; end: number; bytes: number }[] = []
  private codecId: string
  readonly timescale: number
  private tickNs: number
  private fixed: number
  constructor(codecId: string, timescale: number, tickNs: number, fixed = 0) {
    this.codecId = codecId
    this.timescale = timescale
    this.tickNs = tickNs
    this.fixed = fixed
  }
  reset() {
    this.samples = []
    this.next = -1
    this.lastTime = NaN
    this.held = null
  }
  private ticks(t: number) {
    return (t * this.tickNs * this.timescale) / 1e9
  }
  // push: a frame of the file (time in its ticks)
  push(f: Frame) {
    this.add(f.time, f.data, this.fixed || frameSamples(this.codecId, f.data, this.timescale))
  }
  // add: a frame at this time (the file's ticks) with this many samples (0: till the next frame's time)
  add(time: number, data: Uint8Array, samples: number) {
    if (this.held) {
      const h = this.held
      this.held = null
      const d = Math.round(this.ticks(time) - this.ticks(h.time))
      this.place(h.time, h.data, d > 0 && d < this.timescale ? d : Math.round(this.timescale / 50))
    }
    if (!samples) { this.held = { time, data }; return }
    this.place(time, data, samples)
  }
  // addAt: an encoded frame whose time is already in this timescale (the browser's encoder: transcode.ts)
  addAt(ts: number, data: Uint8Array, samples: number) {
    if (this.next < 0 || Math.abs(ts - this.next) > this.timescale / 10) this.anchor(ts)
    this.samples.push({ data, duration: samples, cto: 0, key: true })
    this.next += samples
  }
  private place(time: number, data: Uint8Array, samples: number) {
    // frames of one laced block share its time: they follow one another
    if (time !== this.lastTime) {
      const at = Math.round(this.ticks(time))
      if (this.next < 0 || Math.abs(at - this.next) > this.timescale / 10) this.anchor(at)
      this.lastTime = time
    }
    this.samples.push({ data, duration: samples, cto: 0, key: true })
    this.next += samples
  }
  private anchor(at: number) {
    if (this.samples.length) this.pending.push(this.cut())
    this.dts0 = Math.max(0, at)
    this.next = this.dts0
  }
  private cut() {
    let dur = 0, bytes = 0
    for (const s of this.samples) { dur += s.duration; bytes += s.data.length }
    const out = { data: fragment(this.dts0, this.samples), start: this.dts0 / this.timescale, end: (this.dts0 + dur) / this.timescale, bytes }
    this.dts0 += dur
    this.samples = []
    return out
  }
  // take: the fragments ready (the frames so far)
  take(drain = false): { data: Uint8Array; start: number; end: number; bytes: number }[] {
    if (drain && this.held) {
      const h = this.held
      this.held = null
      this.place(h.time, h.data, Math.round(this.timescale / 50))
    }
    if (this.samples.length) this.pending.push(this.cut())
    const out = this.pending
    this.pending = []
    return out
  }
}
