// Fragmented MP4 for Media Source Extensions: an init segment (ftyp + moov, one track) and media segments (moof +
// mdat). Each SourceBuffer gets a track of its own (track id 1). Times are in the track's timescale; a video sample's
// composition offset may be negative (trun version 1), so a decode time is never shifted ahead of its frame.

class Writer {
  buf: Uint8Array
  n = 0
  constructor(size = 256) {
    this.buf = new Uint8Array(size)
  }
  private room(k: number) {
    if (this.n + k <= this.buf.length) return
    let size = this.buf.length * 2
    while (size < this.n + k) size *= 2
    const b = new Uint8Array(size)
    b.set(this.buf.subarray(0, this.n))
    this.buf = b
  }
  u8(v: number) { this.room(1); this.buf[this.n++] = v & 0xff; return this }
  u16(v: number) { this.room(2); this.buf[this.n++] = (v >> 8) & 0xff; this.buf[this.n++] = v & 0xff; return this }
  u24(v: number) { this.u8(v >> 16); return this.u16(v & 0xffff) }
  u32(v: number) {
    this.room(4)
    this.buf[this.n++] = (v >>> 24) & 0xff; this.buf[this.n++] = (v >>> 16) & 0xff
    this.buf[this.n++] = (v >>> 8) & 0xff; this.buf[this.n++] = v & 0xff
    return this
  }
  u64(v: number) { const hi = Math.floor(v / 4294967296); this.u32(hi); return this.u32(v - hi * 4294967296) }
  bytes(b: Uint8Array) { this.room(b.length); this.buf.set(b, this.n); this.n += b.length; return this }
  str(s: string) { for (let i = 0; i < s.length; i++) this.u8(s.charCodeAt(i)); return this }
  zeros(k: number) { this.room(k); this.buf.fill(0, this.n, this.n + k); this.n += k; return this }
  done() { return this.buf.slice(0, this.n) }
}

// box: a box of this type around what body writes (its size set at the end)
export function box(type: string, ...parts: (Uint8Array | ((w: Writer) => void))[]): Uint8Array {
  const w = new Writer()
  w.u32(0).str(type)
  for (const p of parts) {
    if (p instanceof Uint8Array) w.bytes(p)
    else p(w)
  }
  const out = w.done()
  new DataView(out.buffer).setUint32(0, out.length)
  return out
}
const full = (version: number, flags: number) => (w: Writer) => { w.u8(version); w.u24(flags) }

// ---- the init segment ----

export interface TrackInit {
  kind: 'video' | 'audio'
  timescale: number
  entry: Uint8Array // the sample entry box (avc1, hvc1, mp4a, Opus, …)
  width?: number
  height?: number
  duration?: number // seconds (0: not known)
}

const matrix = (w: Writer) => { for (const v of [0x10000, 0, 0, 0, 0x10000, 0, 0, 0, 0x40000000]) w.u32(v) }

export function initSegment(t: TrackInit): Uint8Array {
  const video = t.kind === 'video'
  const ftyp = box('ftyp', (w) => { w.str('isom').u32(0x200).str('isom').str('iso6').str('mp41') })
  const mvhd = box('mvhd', full(0, 0), (w) => {
    w.u32(0).u32(0).u32(1000).u32(0) // times, timescale, duration (fragments say it)
    w.u32(0x10000).u16(0x100).zeros(10)
    matrix(w)
    w.zeros(24).u32(2)
  })
  const tkhd = box('tkhd', full(0, 3), (w) => {
    w.u32(0).u32(0).u32(1).u32(0).u32(0)
    w.zeros(8).u16(0).u16(0).u16(video ? 0 : 0x100).u16(0)
    matrix(w)
    w.u32((t.width || 0) * 65536).u32((t.height || 0) * 65536)
  })
  const mdhd = box('mdhd', full(0, 0), (w) => { w.u32(0).u32(0).u32(t.timescale).u32(0).u16(0x55c4).u16(0) }) // 'und'
  const hdlr = box('hdlr', full(0, 0), (w) => { w.u32(0).str(video ? 'vide' : 'soun').zeros(12).str(video ? 'Video' : 'Sound').u8(0) })
  const head = video ? box('vmhd', full(0, 1), (w) => { w.zeros(8) }) : box('smhd', full(0, 0), (w) => { w.zeros(4) })
  const dinf = box('dinf', box('dref', full(0, 0), (w) => { w.u32(1) }, box('url ', full(0, 1))))
  const stbl = box('stbl',
    box('stsd', full(0, 0), (w) => { w.u32(1) }, t.entry),
    box('stts', full(0, 0), (w) => { w.u32(0) }),
    box('stsc', full(0, 0), (w) => { w.u32(0) }),
    box('stsz', full(0, 0), (w) => { w.u32(0).u32(0) }),
    box('stco', full(0, 0), (w) => { w.u32(0) }))
  const trak = box('trak', tkhd, box('mdia', mdhd, hdlr, box('minf', head, dinf, stbl)))
  const mvex = box('mvex',
    ...(t.duration ? [box('mehd', full(0, 0), (w) => { w.u32(Math.round(t.duration! * 1000)) })] : []),
    box('trex', full(0, 0), (w) => { w.u32(1).u32(1).u32(0).u32(0).u32(0) }))
  return concat([ftyp, box('moov', mvhd, trak, mvex)])
}

// ---- sample entries ----

export function visualEntry(type: string, width: number, height: number, ...config: Uint8Array[]): Uint8Array {
  return box(type, (w) => {
    w.zeros(6).u16(1) // reserved, data reference index
    w.zeros(16).u16(width).u16(height).u32(0x480000).u32(0x480000).u32(0).u16(1)
    w.zeros(32).u16(0x18).u16(0xffff)
  }, ...config)
}

export function audioEntry(type: string, channels: number, rate: number, ...config: Uint8Array[]): Uint8Array {
  return box(type, (w) => {
    w.zeros(6).u16(1).zeros(8)
    w.u16(channels).u16(16).u16(0).u16(0)
    w.u32(rate < 65536 ? rate * 65536 : 0)
  }, ...config)
}

// descriptor: an MPEG-4 descriptor (esds) — its length in four bytes, as encoders write it
function descriptor(tag: number, body: Uint8Array): Uint8Array {
  const w = new Writer()
  const n = body.length
  w.u8(tag).u8(0x80 | ((n >> 21) & 0x7f)).u8(0x80 | ((n >> 14) & 0x7f)).u8(0x80 | ((n >> 7) & 0x7f)).u8(n & 0x7f).bytes(body)
  return w.done()
}

// esds: an MPEG-4 audio's description (AAC: oti 0x40 with its AudioSpecificConfig; MP3: 0x6B)
export function esds(oti: number, specific?: Uint8Array): Uint8Array {
  const dc = new Writer()
  dc.u8(oti).u8(0x15).u24(0).u32(0).u32(0)
  if (specific) dc.bytes(descriptor(5, specific))
  const es = new Writer()
  es.u16(1).u8(0).bytes(descriptor(4, dc.done())).bytes(descriptor(6, new Uint8Array([2])))
  return box('esds', full(0, 0), descriptor(3, es.done()))
}

// ---- media segments ----

export interface Sample {
  data: Uint8Array
  duration: number
  cto: number // composition time minus decode time
  key: boolean
}

let sequence = 0

// fragment: a moof + mdat of these samples, the first decoded at dts
export function fragment(dts: number, samples: Sample[]): Uint8Array {
  const n = samples.length
  const trunSize = 12 + 8 + n * 16
  const trafSize = 8 + 16 + 20 + trunSize // traf, tfhd, tfdt v1, trun
  const moofSize = 8 + 16 + trafSize
  let bytes = 0
  for (const s of samples) bytes += s.data.length
  const w = new Writer(moofSize + 8 + bytes)
  w.u32(moofSize).str('moof')
  w.u32(16).str('mfhd').u32(0).u32(++sequence)
  w.u32(trafSize).str('traf')
  w.u32(16).str('tfhd').u8(0).u24(0x020000).u32(1) // the base is the moof
  w.u32(20).str('tfdt').u8(1).u24(0).u64(Math.max(0, dts))
  w.u32(trunSize).str('trun').u8(1).u24(0x000f01).u32(n).u32(moofSize + 8)
  for (const s of samples) {
    w.u32(s.duration).u32(s.data.length).u32(s.key ? 0x02000000 : 0x01010000).u32(s.cto | 0)
  }
  w.u32(8 + bytes).str('mdat')
  for (const s of samples) w.bytes(s.data)
  return w.done()
}

export function concat(parts: Uint8Array[]): Uint8Array {
  let n = 0
  for (const p of parts) n += p.length
  const out = new Uint8Array(n)
  let o = 0
  for (const p of parts) { out.set(p, o); o += p.length }
  return out
}
