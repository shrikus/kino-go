// The sound the browser has no decoder for (TrueHD, DTS, AC-3 and E-AC-3 in most browsers), made playable in the
// remux's worker: decoded — by the browser's own WebCodecs decoder when it has one, else by our small ffmpeg
// build in WebAssembly (wasm/, LGPL: only its audio decoders; loaded from this server when first needed) — mixed
// down to stereo, and encoded again by the browser's WebCodecs encoder (Opus, else AAC).

import type { Frame, MkvTrack } from './ebml.ts'
import { aacConfig, opusHead } from './codecs.ts'
import { audioEntry, box, esds } from './mp4.ts'

const RATE = 48000

export interface Output {
  codec: string // 'opus' | 'mp4a.40.2'
  timescale: number
  entry: Uint8Array
  config: AudioEncoderConfig
}

function config(codec: string): AudioEncoderConfig {
  return codec === 'opus'
    ? { codec, sampleRate: RATE, numberOfChannels: 2, bitrate: 160000 }
    : ({ codec, sampleRate: RATE, numberOfChannels: 2, bitrate: 192000, aac: { format: 'aac' } } as AudioEncoderConfig)
}

export function makeOutput(codec: string): Output {
  const entry = codec === 'opus'
    ? audioEntry('Opus', 2, RATE, box('dOps', (w) => {
      const h = opusHead(2, 0, RATE)
      w.u8(0).u8(2).u16(0).u32(RATE).u16(0).u8(h[18])
    }))
    : audioEntry('mp4a', 2, RATE, esds(0x40, aacConfig(RATE, 2)))
  return { codec, timescale: RATE, entry, config: config(codec) }
}

// outputs: what this browser encodes to, in a worker (none: no transcoding here)
export async function outputs(): Promise<string[]> {
  if (typeof AudioEncoder === 'undefined' || typeof AudioData === 'undefined') return []
  const out: string[] = []
  for (const c of ['opus', 'mp4a.40.2']) {
    try {
      if ((await AudioEncoder.isConfigSupported(config(c))).supported) out.push(c)
    } catch { /* not this one */ }
  }
  return out
}

// ---- decoders ----

// webCodec: the track's codec as WebCodecs names it ('' when it has no name for it)
function webCodec(t: MkvTrack): string {
  const id = t.codecId
  if (id === 'A_AC3') return 'ac-3'
  if (id === 'A_EAC3') return 'ec-3'
  if (id === 'A_FLAC') return 'flac'
  if (id === 'A_OPUS') return 'opus'
  if (id === 'A_VORBIS') return 'vorbis'
  if (id === 'A_MPEG/L3') return 'mp3'
  if (id.startsWith('A_AAC')) return 'mp4a.40.2'
  return ''
}

function webConfig(t: MkvTrack): AudioDecoderConfig | null {
  const codec = webCodec(t)
  if (!codec) return null
  const c: AudioDecoderConfig = { codec, sampleRate: Math.round(t.rate), numberOfChannels: t.channels || 2 }
  if (t.codecPrivate && (codec === 'flac' || codec === 'opus' || codec === 'vorbis' || codec.startsWith('mp4a'))) c.description = t.codecPrivate
  return c
}

// our wasm decoders: the codec ids they take (wasm/kino-audio.c)
const WASM: Record<string, number> = { A_AC3: 1, A_EAC3: 2, A_DTS: 3, A_TRUEHD: 4, A_MLP: 5, 'A_MPEG/L2': 6 }
const wasmUrl = () => new URL('/wasm/kino-audio.mjs', self.location.origin).toString()
let wasmThere: Promise<boolean> | null = null
// wasmAvailable: this server has the wasm decoders (a build without them answers with its page, not a script)
function wasmAvailable(): Promise<boolean> {
  if (!wasmThere) {
    wasmThere = fetch(wasmUrl(), { method: 'HEAD' }).then(
      (r) => r.ok && /javascript/.test(r.headers.get('content-type') || ''),
      () => false,
    )
  }
  return wasmThere
}

const isPcm = (t: MkvTrack) => t.codecId === 'A_PCM/INT/LIT' || t.codecId === 'A_PCM/FLOAT/IEEE'

export async function canTranscode(t: MkvTrack): Promise<boolean> {
  if (typeof AudioEncoder === 'undefined') return false
  if (isPcm(t)) return true
  const wc = webConfig(t)
  if (wc && typeof AudioDecoder !== 'undefined') {
    try {
      if ((await AudioDecoder.isConfigSupported(wc)).supported) return true
    } catch { /* no */ }
  }
  return t.codecId in WASM && (await wasmAvailable())
}

// Planes: a decoded piece — float channels (in the order ffmpeg and WAVE share: L R C LFE, then the surrounds)
interface Planes { ch: Float32Array[]; rate: number; time: number; mask?: number } // time: the file's ticks of its first frame; mask: FFmpeg's channel bits

interface Decoder {
  push(f: Frame): void
  pending(): number // frames given and not yet out
  flush(): Promise<void>
  close(): void
}

class WebDecoder implements Decoder {
  private d: AudioDecoder
  private tickNs: number
  constructor(cfg: AudioDecoderConfig, tickNs: number, out: (p: Planes) => void, fail: (e: Error) => void) {
    this.tickNs = tickNs
    this.d = new AudioDecoder({
      output: (a) => {
        const ch: Float32Array[] = []
        for (let i = 0; i < a.numberOfChannels; i++) {
          const p = new Float32Array(a.numberOfFrames)
          a.copyTo(p, { planeIndex: i, format: 'f32-planar' })
          ch.push(p)
        }
        out({ ch, rate: a.sampleRate, time: (a.timestamp * 1000) / this.tickNs })
        a.close()
      },
      error: (e) => fail(e as Error),
    })
    this.d.configure(cfg)
  }
  push(f: Frame) {
    this.d.decode(new EncodedAudioChunk({ type: 'key', timestamp: (f.time * this.tickNs) / 1000, data: f.data }))
  }
  pending() {
    return this.d.decodeQueueSize
  }
  flush() {
    return this.d.flush()
  }
  close() {
    try { this.d.close() } catch { /* closed */ }
  }
}

// the wasm module's exports (wasm/kino-audio.c, built by wasm/build.sh)
interface KinoAudio {
  _kd_open(codec: number, extra: number, extraLen: number, rate: number, channels: number): number
  _kd_decode(h: number, data: number, len: number): number // samples a channel, <0: an error
  _kd_channels(h: number): number
  _kd_rate(h: number): number
  _kd_plane(h: number, i: number): number
  _kd_mask(h: number): number
  _kd_close(h: number): void
  _malloc(n: number): number
  _free(p: number): void
  HEAPU8: Uint8Array
  HEAPF32: Float32Array
}
let wasmModule: Promise<KinoAudio> | null = null

class WasmDecoder implements Decoder {
  private m: KinoAudio
  private h: number
  private out: (p: Planes) => void
  private buf = 0
  private bufLen = 0
  constructor(m: KinoAudio, t: MkvTrack, out: (p: Planes) => void) {
    this.m = m
    this.out = out
    const cp = t.codecPrivate
    let extra = 0
    if (cp && cp.length) {
      extra = m._malloc(cp.length)
      m.HEAPU8.set(cp, extra)
    }
    this.h = m._kd_open(WASM[t.codecId], extra, cp ? cp.length : 0, Math.round(t.rate), t.channels || 2)
    if (extra) m._free(extra)
    if (!this.h) throw new Error('декодер звука не открылся')
  }
  push(f: Frame) {
    const m = this.m
    if (f.data.length > this.bufLen) {
      if (this.buf) m._free(this.buf)
      this.bufLen = f.data.length * 2
      this.buf = m._malloc(this.bufLen)
    }
    m.HEAPU8.set(f.data, this.buf)
    const n = m._kd_decode(this.h, this.buf, f.data.length)
    if (n <= 0) return // a broken frame: skipped (the next one decodes)
    const ch: Float32Array[] = []
    const k = m._kd_channels(this.h)
    for (let i = 0; i < k; i++) {
      const p = m._kd_plane(this.h, i) >> 2
      ch.push(m.HEAPF32.slice(p, p + n))
    }
    this.out({ ch, rate: m._kd_rate(this.h), time: f.time, mask: m._kd_mask(this.h) >>> 0 })
  }
  pending() {
    return 0
  }
  async flush() {}
  close() {
    if (this.buf) this.m._free(this.buf)
    this.buf = 0
    this.m._kd_close(this.h)
  }
}

class PcmDecoder implements Decoder {
  private t: MkvTrack
  private out: (p: Planes) => void
  constructor(t: MkvTrack, out: (p: Planes) => void) {
    this.t = t
    this.out = out
  }
  push(f: Frame) {
    const k = this.t.channels || 2, bits = this.t.bitDepth || 16
    const float = this.t.codecId === 'A_PCM/FLOAT/IEEE'
    const bytes = bits / 8
    const n = Math.floor(f.data.length / (bytes * k))
    const dv = new DataView(f.data.buffer, f.data.byteOffset, f.data.length)
    const ch = Array.from({ length: k }, () => new Float32Array(n))
    for (let i = 0; i < n; i++) {
      for (let c = 0; c < k; c++) {
        const o = (i * k + c) * bytes
        ch[c][i] = float ? (bits === 64 ? dv.getFloat64(o, true) : dv.getFloat32(o, true))
          : bits === 16 ? dv.getInt16(o, true) / 32768
            : bits === 24 ? (((dv.getUint8(o + 2) << 24) | (dv.getUint8(o + 1) << 16) | (dv.getUint8(o) << 8)) >> 8) / 8388608
              : bits === 32 ? dv.getInt32(o, true) / 2147483648 : (dv.getUint8(o) - 128) / 128
      }
    }
    this.out({ ch, rate: Math.round(this.t.rate), time: f.time })
  }
  pending() {
    return 0
  }
  async flush() {}
  close() {}
}

// ---- mixing down, to 48 kHz ----

// FFmpeg's channel bits (AV_CH_*): which go left, right, to both; the LFE (8) to none
const LEFT = 0x10 | 0x40 | 0x200 | 0x1000 | 0x8000 // back, front-of-centre, side, top front, top back left
const RIGHT = 0x20 | 0x80 | 0x400 | 0x4000 | 0x20000
const BOTH = 0x4 | 0x100 | 0x800 | 0x2000 | 0x10000 // centre, back centre, top centre, top front and back centre

// stereo: L and R of any layout — the centre and the surrounds at -3 dB (ITU-R BS.775), the LFE left out; scaled so
// that the loudest mix of all channels at once does not clip, then lifted 3 dB back with a hard limit. The layout by
// FFmpeg's mask when the decoder says it, else by the count in WAVE's order.
export function stereo(ch: Float32Array[], mask = 0): [Float32Array, Float32Array] {
  const k = ch.length, n = ch[0] ? ch[0].length : 0
  if (k === 1) return [ch[0], ch[0].slice()]
  if (k === 2 && (!mask || mask === 3)) return [ch[0], ch[1]]
  const g = Math.SQRT1_2
  const l: number[] = [], r: number[] = [], c: number[] = []
  let fl = 0, fr = 1
  const bits: number[] = []
  for (let b = 1; mask && bits.length < k && b <= 0x80000000 && b > 0; b *= 2) if (mask & b) bits.push(b)
  if (bits.length === k) {
    fl = bits.indexOf(1)
    fr = bits.indexOf(2)
    bits.forEach((b, i) => { if (b & LEFT) l.push(i); else if (b & RIGHT) r.push(i); else if (b & BOTH) c.push(i) })
    if (fl < 0 || fr < 0) { fl = 0; fr = 1 }
  } else if (k === 3) c.push(2)
  else if (k === 4) { l.push(2); r.push(3) }
  else if (k === 5) { c.push(2); l.push(3); r.push(4) }
  else if (k === 6) { c.push(2); l.push(4); r.push(5) } // the LFE, 4th of 6, 7 and 8, left out
  else if (k === 7) { c.push(2, 4); l.push(5); r.push(6) } // 6.1: the back centre into both
  else { c.push(2); l.push(4, 6); r.push(5, 7) }
  const norm = Math.SQRT2 / (1 + g * c.length + g * l.length)
  const L = new Float32Array(n), R = new Float32Array(n)
  for (let i = 0; i < n; i++) {
    let a = ch[fl][i], b = ch[fr][i]
    for (const x of c) { a += g * ch[x][i]; b += g * ch[x][i] }
    for (const x of l) a += g * ch[x][i]
    for (const x of r) b += g * ch[x][i]
    a *= norm
    b *= norm
    L[i] = a > 1 ? 1 : a < -1 ? -1 : a
    R[i] = b > 1 ? 1 : b < -1 ? -1 : b
  }
  return [L, R]
}

// Resampler: linear, to 48 kHz, across pieces (its place between two samples kept)
class Resampler {
  private pos = 0 // where the next output sample falls, in input samples from the last one kept
  private last = [0, 0]
  resample(rate: number, a: Float32Array, b: Float32Array): [Float32Array, Float32Array] {
    if (rate === RATE) return [a, b]
    const step = rate / RATE
    const n = a.length
    const out = Math.max(0, Math.floor((n - this.pos) / step))
    const A = new Float32Array(out), B = new Float32Array(out)
    let p = this.pos
    for (let i = 0; i < out; i++, p += step) {
      const j = Math.floor(p), f = p - j
      const a0 = j - 1 < 0 ? this.last[0] : a[j - 1], b0 = j - 1 < 0 ? this.last[1] : b[j - 1]
      A[i] = a0 + (a[j] - a0) * f
      B[i] = b0 + (b[j] - b0) * f
    }
    this.pos = p - n
    if (n) this.last = [a[n - 1], b[n - 1]]
    return [A, B]
  }
}

// ---- the transcoder ----

export interface Encoded { ts: number; data: Uint8Array; samples: number } // ts, samples: at 48 kHz

export class Transcoder {
  private t: MkvTrack
  private o: Output
  private tickNs: number
  private dec: Decoder | null = null
  private enc: AudioEncoder | null = null
  private done: Encoded[] = []
  private failed: Error | null = null
  private rs = new Resampler()
  private next = -1 // the next sample's time at 48 kHz
  private busy = 0 // ms spent waiting for the decoder and encoder
  private media = 0 // seconds of sound they turned out
  constructor(t: MkvTrack, o: Output, tickNs: number) {
    this.t = t
    this.o = o
    this.tickNs = tickNs
  }
  async ready() {
    this.enc = new AudioEncoder({
      output: (c, meta) => {
        void meta
        const data = new Uint8Array(c.byteLength)
        c.copyTo(data)
        const samples = Math.round(((c.duration || 0) * RATE) / 1e6) || (this.o.codec === 'opus' ? 960 : 1024)
        this.done.push({ ts: Math.round((c.timestamp * RATE) / 1e6), data, samples })
        this.media += samples / RATE
      },
      error: (e) => { this.failed = e as Error },
    })
    this.enc.configure(this.o.config)
    const out = (p: Planes) => this.planes(p)
    const fail = (e: Error) => { this.failed = e }
    if (isPcm(this.t)) { this.dec = new PcmDecoder(this.t, out); return }
    const wc = webConfig(this.t)
    if (wc && typeof AudioDecoder !== 'undefined') {
      try {
        if ((await AudioDecoder.isConfigSupported(wc)).supported) { this.dec = new WebDecoder(wc, this.tickNs, out, fail); return }
      } catch { /* the wasm one then */ }
    }
    if (!(this.t.codecId in WASM)) throw new Error('нет декодера для ' + this.t.codecId)
    if (!wasmModule) {
      wasmModule = import(/* @vite-ignore */ wasmUrl()).then((m: { default: () => Promise<KinoAudio> }) => m.default())
      wasmModule.catch(() => { wasmModule = null })
    }
    this.dec = new WasmDecoder(await wasmModule, this.t, out)
  }
  // planes: decoded sound to the encoder — stereo at 48 kHz, its time continuous (anew where the file's jumps)
  private planes(p: Planes) {
    if (!this.enc || this.enc.state !== 'configured') return
    const [l, r] = stereo(p.ch, p.mask)
    const [L, R] = this.rs.resample(p.rate, l, r)
    if (!L.length) return
    const at = Math.round((p.time * this.tickNs * RATE) / 1e9)
    if (this.next < 0 || Math.abs(at - this.next) > RATE / 10) this.next = at
    const data = new Float32Array(L.length * 2)
    data.set(L)
    data.set(R, L.length)
    const a = new AudioData({ format: 'f32-planar', sampleRate: RATE, numberOfFrames: L.length, numberOfChannels: 2, timestamp: (this.next * 1e6) / RATE, data })
    this.enc.encode(a)
    a.close()
    this.next += L.length
  }
  push(f: Frame) {
    if (this.failed) throw this.failed
    const t0 = performance.now()
    this.dec!.push(f)
    this.busy += performance.now() - t0
  }
  // take: what is encoded so far — once the decoder and the encoder caught up with what they were given
  async take(drain = false): Promise<Encoded[]> {
    const t0 = performance.now()
    if (drain) {
      await this.dec!.flush()
      await this.enc!.flush()
    } else {
      while ((this.dec!.pending() > 0 || this.enc!.encodeQueueSize > 0) && !this.failed) await new Promise((r) => setTimeout(r, 2))
    }
    this.busy += performance.now() - t0
    if (this.failed) throw this.failed
    const out = this.done
    this.done = []
    return out
  }
  // speed: how many times faster than it plays the sound is turned out (0: not known yet)
  speed(): number {
    return this.busy > 200 ? this.media / (this.busy / 1000) : 0
  }
  close() {
    this.dec?.close()
    try { this.enc?.close() } catch { /* closed */ }
  }
}
