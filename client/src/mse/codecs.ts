// What a Matroska track is in MP4 terms: the codec string a browser is asked about (MediaSource.isTypeSupported)
// and the sample entry of its init segment. null: no such thing in fragmented MP4 (TrueHD, DTS, Vorbis, PCM…) —
// that sound is decoded and encoded again in the browser (transcode.ts), or another track plays.

import type { MkvTrack } from './ebml.ts'
import { audioEntry, box, esds, visualEntry } from './mp4.ts'

export interface Mapped {
  codec: string // for 'video/mp4; codecs="…"' or 'audio/mp4; codecs="…"'
  entry: (first?: Uint8Array) => Uint8Array // its sample entry; some (AC-3, E-AC-3) need the first frame
  needsFrame?: boolean
  timescale: number
}

const hex = (n: number, w = 2) => n.toString(16).toUpperCase().padStart(w, '0')

// ---- video ----

function reverse32(v: number): number {
  let r = 0
  for (let i = 0; i < 32; i++) { r = (r * 2) + (v & 1); v >>>= 1 }
  return r
}

// hevcCodec: hvc1.<space><profile>.<compat, reversed>.<tier><level>.<constraints> (ISO 14496-15, annex E)
export function hevcCodec(h: Uint8Array): string {
  const space = ['', 'A', 'B', 'C'][h[1] >> 6]
  const tier = h[1] & 0x20 ? 'H' : 'L'
  const profile = h[1] & 0x1f
  const compat = ((h[2] << 24) | (h[3] << 16) | (h[4] << 8) | h[5]) >>> 0
  let s = `hvc1.${space}${profile}.${reverse32(compat).toString(16).toUpperCase()}.${tier}${h[12]}`
  let last = 11
  while (last >= 6 && h[last] === 0) last--
  for (let i = 6; i <= last; i++) s += '.' + hex(h[i])
  return s
}

function av1Codec(c: Uint8Array): string {
  const profile = c[1] >> 5
  const level = c[1] & 0x1f
  const tier = c[2] & 0x80 ? 'H' : 'M'
  const high = (c[2] & 0x40) !== 0, twelve = (c[2] & 0x20) !== 0
  const depth = high ? (twelve ? 12 : 10) : 8
  return `av01.${profile}.${String(level).padStart(2, '0')}${tier}.${String(depth).padStart(2, '0')}`
}

function mapVideo(t: MkvTrack): Mapped | null {
  const cp = t.codecPrivate
  const w = t.width, h = t.height
  if (t.codecId === 'V_MPEG4/ISO/AVC' && cp && cp.length > 6) {
    return { codec: 'avc1.' + hex(cp[1]) + hex(cp[2]) + hex(cp[3]), timescale: 90000, entry: () => visualEntry('avc1', w, h, box('avcC', cp)) }
  }
  if (t.codecId === 'V_MPEGH/ISO/HEVC' && cp && cp.length > 22) {
    // Dolby Vision: its base layer is plain HEVC (profiles 7, 8; the extra NAL units go: dvStrip) — not profile 5,
    // whose picture is in Dolby's own colours
    if (t.dvProfile === 5 || (t.dvProfile && !t.dvCompat)) return null
    return { codec: hevcCodec(cp), timescale: 90000, entry: () => visualEntry('hvc1', w, h, box('hvcC', cp)) }
  }
  if (t.codecId === 'V_AV1' && cp && cp.length >= 4) {
    return { codec: av1Codec(cp), timescale: 90000, entry: () => visualEntry('av01', w, h, box('av1C', cp)) }
  }
  if (t.codecId === 'V_VP9') {
    const depth = t.bitDepth || 8
    const profile = depth > 8 ? 2 : 0
    const vpcC = box('vpcC', (x) => { x.u8(1).u24(0); x.u8(profile).u8(40).u8((depth << 4) | (1 << 1)).u8(2).u8(2).u8(2).u16(0) })
    return { codec: `vp09.${String(profile).padStart(2, '0')}.40.${String(depth).padStart(2, '0')}`, timescale: 90000, entry: () => visualEntry('vp09', w, h, vpcC) }
  }
  return null
}

// nalLength: how many bytes give each NAL unit's length in an HEVC frame (hvcC's lengthSizeMinusOne)
export const nalLength = (hvcC: Uint8Array) => (hvcC[21] & 3) + 1

// dvStrip: an HEVC frame without Dolby Vision's own NAL units (62: its metadata, 63: the enhancement layer) — the
// base layer alone, which any HEVC decoder plays. The frame as it is when it has none.
export function dvStrip(f: Uint8Array, len: number): Uint8Array {
  let p = 0, found = false
  while (p + len <= f.length) {
    let n = 0
    for (let i = 0; i < len; i++) n = n * 256 + f[p + i]
    const type = (f[p + len] >> 1) & 0x3f
    if (type === 62 || type === 63) { found = true; break }
    p += len + n
  }
  if (!found) return f
  const out = new Uint8Array(f.length)
  let w = 0
  p = 0
  while (p + len <= f.length) {
    let n = 0
    for (let i = 0; i < len; i++) n = n * 256 + f[p + i]
    const end = Math.min(f.length, p + len + n)
    const type = (f[p + len] >> 1) & 0x3f
    if (type !== 62 && type !== 63) {
      out.set(f.subarray(p, end), w)
      w += end - p
    }
    p = end
  }
  return out.subarray(0, w)
}

// ---- audio ----

const aacRates = [96000, 88200, 64000, 48000, 44100, 32000, 24000, 22050, 16000, 12000, 11025, 8000, 7350]

// aacConfig: an AudioSpecificConfig for a track that has none (A_AAC/MPEG4/LC and the like)
export function aacConfig(rate: number, channels: number, aot = 2): Uint8Array {
  let fi = aacRates.indexOf(rate)
  if (fi < 0) fi = 4
  return new Uint8Array([(aot << 3) | (fi >> 1), ((fi & 1) << 7) | ((channels & 15) << 3)])
}

// aacInfo: an AudioSpecificConfig's object type and rate (the core's: HE-AAC's frames count at it)
function aacInfo(asc: Uint8Array): { aot: number; rate: number; channels: number } {
  let aot = asc[0] >> 3
  let bit = 5
  const bits = (n: number) => {
    let v = 0
    for (let i = 0; i < n; i++, bit++) v = (v << 1) | ((asc[bit >> 3] >> (7 - (bit & 7))) & 1)
    return v
  }
  if (aot === 31) aot = 32 + bits(6)
  const fi = bits(4)
  const rate = fi === 15 ? bits(24) : aacRates[fi] || 44100
  const channels = bits(4)
  return { aot, rate, channels }
}

// opusDops: Opus's dOps box from its OpusHead (little-endian there, big-endian here)
function opusDops(head: Uint8Array): Uint8Array {
  const dv = new DataView(head.buffer, head.byteOffset, head.length)
  return box('dOps', (w) => {
    w.u8(0).u8(head[9]).u16(dv.getUint16(10, true)).u32(dv.getUint32(12, true)).u16(dv.getInt16(16, true) & 0xffff).u8(head[18])
    if (head[18] && head.length >= 21 + head[9]) w.bytes(head.subarray(19, 21 + head[9]))
  })
}

// opusHead: an OpusHead for an encoder's stereo (or mono) output — no channel mapping table
export function opusHead(channels: number, preskip: number, rate: number): Uint8Array {
  const b = new Uint8Array(19)
  b.set([0x4f, 0x70, 0x75, 0x73, 0x48, 0x65, 0x61, 0x64, 1, channels])
  const dv = new DataView(b.buffer)
  dv.setUint16(10, preskip, true)
  dv.setUint32(12, rate, true)
  return b
}

// flacDfla: FLAC's dfLa from the track's private data ("fLaC" + metadata blocks), the last block marked so
function flacDfla(cp: Uint8Array): Uint8Array | null {
  if (cp.length < 8 || cp[0] !== 0x66 || cp[1] !== 0x4c || cp[2] !== 0x61 || cp[3] !== 0x43) return null
  const blocks = cp.slice(4)
  let p = 0, last = -1
  while (p + 4 <= blocks.length) {
    const n = (blocks[p + 1] << 16) | (blocks[p + 2] << 8) | blocks[p + 3]
    if (p + 4 + n > blocks.length) break
    last = p
    const end = blocks[p] & 0x80
    p += 4 + n
    if (end) break
  }
  if (last < 0) return null
  blocks[last] |= 0x80
  return box('dfLa', (w) => { w.u32(0) }, blocks.subarray(0, p))
}

class Bits {
  bit = 0
  private b: Uint8Array
  constructor(b: Uint8Array) {
    this.b = b
  }
  get(n: number): number {
    let v = 0
    for (let i = 0; i < n; i++, this.bit++) v = (v << 1) | ((this.b[this.bit >> 3] >> (7 - (this.bit & 7))) & 1)
    return v
  }
}

// dac3: AC-3's box from its first frame's header
export function dac3(f: Uint8Array): Uint8Array {
  const r = new Bits(f)
  r.get(32) // sync, crc
  const fscod = r.get(2), frmsizecod = r.get(6), bsid = r.get(5), bsmod = r.get(3), acmod = r.get(3)
  if ((acmod & 1) && acmod !== 1) r.get(2)
  if (acmod & 4) r.get(2)
  if (acmod === 2) r.get(2)
  const lfe = r.get(1)
  return box('dac3', (w) => {
    const v = (fscod << 22) | (bsid << 17) | (bsmod << 14) | (acmod << 11) | (lfe << 10) | ((frmsizecod >> 1) << 5)
    w.u24(v)
  })
}

// dec3: E-AC-3's box from its first frame's header (one independent substream; Atmos's extension goes unsaid —
// a decoder plays its 5.1 or 7.1 bed)
export function dec3(f: Uint8Array): Uint8Array {
  const r = new Bits(f)
  r.get(16)
  r.get(2) // strmtyp
  r.get(3)
  const frmsiz = r.get(11)
  let fscod = r.get(2)
  let blocks = 6
  if (fscod === 3) { r.get(2); fscod = 0 } else blocks = [1, 2, 3, 6][r.get(2)]
  const acmod = r.get(3), lfe = r.get(1), bsid = r.get(5)
  const rates = [48000, 44100, 32000]
  const kbps = Math.round(((frmsiz + 1) * 2 * 8 * (rates[fscod] / (256 * blocks))) / 1000)
  return box('dec3', (w) => {
    w.u16((kbps << 3) | 0) // data_rate, num_ind_sub - 1 = 0
    w.u8((fscod << 6) | (bsid << 1)) // fscod, bsid, reserved
    w.u8((0 << 7) | (0 << 4) | (acmod << 1) | lfe) // reserved, asvc, bsmod, acmod, lfeon
    w.u8(0) // reserved, num_dep_sub = 0, reserved
  })
}

function mapAudio(t: MkvTrack): Mapped | null {
  const id = t.codecId, cp = t.codecPrivate
  const ch = t.channels || 2
  if (id.startsWith('A_AAC')) {
    let asc = cp && cp.length >= 2 ? cp : null
    if (!asc) asc = aacConfig(/SBR/.test(id) ? t.rate / 2 : t.rate, ch, /SBR/.test(id) ? 5 : /MAIN/.test(id) ? 1 : 2)
    const i = aacInfo(asc)
    const a = asc
    return { codec: 'mp4a.40.' + i.aot, timescale: i.rate, entry: () => audioEntry('mp4a', ch, i.rate, esds(0x40, a)) }
  }
  if (id === 'A_OPUS' && cp && cp.length >= 19) {
    return { codec: 'opus', timescale: 48000, entry: () => audioEntry('Opus', ch, 48000, opusDops(cp)) }
  }
  if (id === 'A_FLAC' && cp) {
    const d = flacDfla(cp)
    if (!d) return null
    const rate = Math.round(t.rate)
    return { codec: 'flac', timescale: rate, entry: () => audioEntry('fLaC', ch, rate, d) }
  }
  if (id === 'A_MPEG/L3') {
    const rate = Math.round(t.rate)
    return { codec: 'mp4a.6B', timescale: rate, entry: () => audioEntry('mp4a', ch, rate, esds(0x6b)) }
  }
  if (id === 'A_AC3') {
    const rate = Math.round(t.rate)
    return { codec: 'ac-3', timescale: rate, needsFrame: true, entry: (f) => audioEntry('ac-3', ch, rate, dac3(f!)) }
  }
  if (id === 'A_EAC3') {
    const rate = Math.round(t.rate)
    return { codec: 'ec-3', timescale: rate, needsFrame: true, entry: (f) => audioEntry('ec-3', ch, rate, dec3(f!)) }
  }
  return null
}

export function mapTrack(t: MkvTrack): Mapped | null {
  if (t.encrypted || t.zlib) return null
  return t.type === 1 ? mapVideo(t) : t.type === 2 ? mapAudio(t) : null
}

// frameSamples: how many samples (at the track's timescale) one frame holds — by the codec's own rule; 0: it does
// not say (FLAC, the block's time decides)
export function frameSamples(codecId: string, f: Uint8Array, timescale: number): number {
  if (codecId.startsWith('A_AAC')) return 1024
  if (codecId === 'A_AC3') return 1536
  if (codecId === 'A_EAC3') {
    if (f.length < 5) return 1536
    const fscod = f[4] >> 6
    return fscod === 3 ? 1536 : [1, 2, 3, 6][(f[4] >> 4) & 3] * 256
  }
  if (codecId === 'A_MPEG/L3' || codecId === 'A_MPEG/L2') {
    if (f.length < 4) return 1152
    const v = (f[1] >> 3) & 3 // 3: MPEG-1
    return v === 3 ? 1152 : codecId === 'A_MPEG/L3' ? 576 : 1152
  }
  if (codecId === 'A_OPUS') return opusSamples(f) * (timescale / 48000)
  return 0
}

// opusSamples: an Opus packet's samples at 48 kHz (its TOC byte, RFC 6716 3.1)
export function opusSamples(p: Uint8Array): number {
  if (!p.length) return 0
  const toc = p[0], config = toc >> 3
  const size = config < 12 ? [480, 960, 1920, 2880][config & 3] : config < 16 ? [480, 960][config & 1] : [120, 240, 480, 960][config & 3]
  const code = toc & 3
  const frames = code === 0 ? 1 : code < 3 ? 2 : p.length > 1 ? p[1] & 0x3f : 1
  return size * frames
}
