// Matroska (MKV/WebM) reading for the browser's own remux (mse/): the head (tracks, the length, the index of
// keyframes), then clusters as they stream in, block by block. Only what playing needs: no tags, chapters or
// attachments. Positions are absolute byte offsets in the file; times are in the file's ticks (Info.TimecodeScale
// nanoseconds each, a millisecond in nearly every file).

export const ID = {
  EBML: 0x1a45dfa3, Segment: 0x18538067, SeekHead: 0x114d9b74, Seek: 0x4dbb, SeekID: 0x53ab, SeekPosition: 0x53ac,
  Info: 0x1549a966, TimecodeScale: 0x2ad7b1, Duration: 0x4489,
  Tracks: 0x1654ae6b, TrackEntry: 0xae, TrackNumber: 0xd7, TrackType: 0x83, CodecID: 0x86, CodecPrivate: 0x63a2,
  Language: 0x22b59c, LanguageBCP47: 0x22b59d, Name: 0x536e, FlagDefault: 0x88, FlagEnabled: 0xb9, FlagForced: 0x55aa,
  DefaultDuration: 0x23e383, CodecDelay: 0x56aa, SeekPreRoll: 0x56bb,
  Video: 0xe0, PixelWidth: 0xb0, PixelHeight: 0xba, DisplayWidth: 0x54b0, DisplayHeight: 0x54ba, Colour: 0x55b0, BitsPerChannel: 0x55b2,
  Audio: 0xe1, SamplingFrequency: 0xb5, OutputSamplingFrequency: 0x78b5, Channels: 0x9f, BitDepth: 0x6264,
  ContentEncodings: 0x6d80, ContentEncoding: 0x6240, ContentCompression: 0x5034, ContentCompAlgo: 0x4254, ContentCompSettings: 0x4255,
  ContentEncryption: 0x5035,
  BlockAdditionMapping: 0x41e4, BlockAddIDType: 0x41e7, BlockAddIDExtraData: 0x41ed,
  Cues: 0x1c53bb6b, CuePoint: 0xbb, CueTime: 0xb3, CueTrackPositions: 0xb7, CueTrack: 0xf7, CueClusterPosition: 0xf1,
  Cluster: 0x1f43b675, Timecode: 0xe7, SimpleBlock: 0xa3, BlockGroup: 0xa0, Block: 0xa1, BlockDuration: 0x9b, ReferenceBlock: 0xfb,
  Tags: 0x1254c367, Chapters: 0x1043a770, Attachments: 0x1941a469, Void: 0xec, CRC32: 0xbf,
}

// the elements that stand at the Segment's top: one of them ends a cluster of unknown size
const TOP = new Set([ID.Cluster, ID.Cues, ID.Tags, ID.Chapters, ID.Attachments, ID.SeekHead, ID.Info, ID.Tracks])
export const UNKNOWN = -1 // an element's size not given (a live recording's Segment and clusters)

// ---- the numbers of EBML ----

// vintLength: how many bytes the number starting with byte b takes (0: not a valid start)
export function vintLength(b: number): number {
  for (let i = 0; i < 8; i++) if (b & (0x80 >> i)) return i + 1
  return 0
}

// readId: an element's id at p, its marker bit kept (as the ids above are written); null: not a valid one
export function readId(buf: Uint8Array, p: number): { id: number; len: number } | null {
  const len = vintLength(buf[p])
  if (!len || len > 4 || p + len > buf.length) return null
  let id = 0
  for (let i = 0; i < len; i++) id = id * 256 + buf[p + i]
  return { id, len }
}

// readSize: a size (or a lacing's number) at p, its marker bit off; all ones is UNKNOWN
export function readSize(buf: Uint8Array, p: number): { size: number; len: number } | null {
  const len = vintLength(buf[p])
  if (!len || p + len > buf.length) return null
  let v = buf[p] & (0xff >> len)
  let ones = v === 0xff >> len
  for (let i = 1; i < len; i++) {
    v = v * 256 + buf[p + i]
    if (buf[p + i] !== 0xff) ones = false
  }
  return { size: ones ? UNKNOWN : v, len }
}

export function readUint(buf: Uint8Array, p: number, n: number): number {
  let v = 0
  for (let i = 0; i < n; i++) v = v * 256 + buf[p + i]
  return v
}

export function readFloat(buf: Uint8Array, p: number, n: number): number {
  const dv = new DataView(buf.buffer, buf.byteOffset + p, n)
  return n === 4 ? dv.getFloat32(0) : n === 8 ? dv.getFloat64(0) : 0
}

export function readString(buf: Uint8Array, p: number, n: number): string {
  let end = p + n
  while (end > p && buf[end - 1] === 0) end--
  return new TextDecoder().decode(buf.subarray(p, end))
}

// header: an element's id and size at p of buf (null: the bytes end before it does)
export interface Header { id: number; size: number; len: number }
export function header(buf: Uint8Array, p: number): Header | null {
  const a = readId(buf, p)
  if (!a) return null
  const b = readSize(buf, p + a.len)
  if (!b) return null
  return { id: a.id, size: b.size, len: a.len + b.len }
}

// children: each child of the element whose body is buf[start, end) — its id, where its body starts, its size
export function children(buf: Uint8Array, start: number, end: number, each: (id: number, p: number, size: number) => void) {
  let p = start
  while (p < end) {
    const h = header(buf, p)
    if (!h || h.size === UNKNOWN) return
    const body = p + h.len
    if (body + h.size > end) return // cut off: the rest is not in these bytes
    each(h.id, body, h.size)
    p = body + h.size
  }
}

// ---- the head ----

export interface MkvTrack {
  number: number
  type: number // 1 video, 2 audio, 17 subtitles
  codecId: string
  codecPrivate?: Uint8Array
  lang: string
  name: string
  default: boolean
  forced: boolean
  defaultDuration: number // nanoseconds a frame, 0: not given
  codecDelay: number // nanoseconds
  width: number
  height: number
  bitDepth: number // a video's bits per channel (Colour) or an audio's sample bits
  rate: number // an audio's samples a second
  channels: number
  stripped?: Uint8Array // header stripping: the bytes cut from every frame's start
  encrypted: boolean
  zlib: boolean // its frames compressed: not playable
  dvProfile: number // Dolby Vision's profile (its dvcC/dvvC), 0: none
  dvCompat: number // its base layer's compatibility (0: none — profile 5's colours are its own)
}

export interface MkvHead {
  segment: number // where the Segment's body starts: the positions in it count from there
  timescale: number // nanoseconds a tick
  duration: number // seconds, 0: not given
  tracks: MkvTrack[]
  cues: number // where the Cues are (absolute), -1: not said
  firstCluster: number // absolute
}

function parseTrack(buf: Uint8Array, start: number, end: number): MkvTrack {
  const t: MkvTrack = {
    number: 0, type: 0, codecId: '', lang: 'eng', name: '', default: true, forced: false, defaultDuration: 0, codecDelay: 0,
    width: 0, height: 0, bitDepth: 0, rate: 8000, channels: 1, encrypted: false, zlib: false, dvProfile: 0, dvCompat: 0,
  }
  let bcp = ''
  children(buf, start, end, (id, p, n) => {
    switch (id) {
      case ID.TrackNumber: t.number = readUint(buf, p, n); break
      case ID.TrackType: t.type = readUint(buf, p, n); break
      case ID.CodecID: t.codecId = readString(buf, p, n); break
      case ID.CodecPrivate: t.codecPrivate = buf.slice(p, p + n); break
      case ID.Language: t.lang = readString(buf, p, n); break
      case ID.LanguageBCP47: bcp = readString(buf, p, n); break
      case ID.Name: t.name = readString(buf, p, n); break
      case ID.FlagDefault: t.default = readUint(buf, p, n) !== 0; break
      case ID.FlagForced: t.forced = readUint(buf, p, n) !== 0; break
      case ID.DefaultDuration: t.defaultDuration = readUint(buf, p, n); break
      case ID.CodecDelay: t.codecDelay = readUint(buf, p, n); break
      case ID.Video:
        children(buf, p, p + n, (vid, vp, vn) => {
          if (vid === ID.PixelWidth) t.width = readUint(buf, vp, vn)
          else if (vid === ID.PixelHeight) t.height = readUint(buf, vp, vn)
          else if (vid === ID.Colour) children(buf, vp, vp + vn, (cid, cp, cn) => { if (cid === ID.BitsPerChannel) t.bitDepth = readUint(buf, cp, cn) })
        })
        break
      case ID.Audio: {
        let out = 0
        children(buf, p, p + n, (aid, ap, an) => {
          if (aid === ID.SamplingFrequency) t.rate = readFloat(buf, ap, an)
          else if (aid === ID.OutputSamplingFrequency) out = readFloat(buf, ap, an)
          else if (aid === ID.Channels) t.channels = readUint(buf, ap, an)
          else if (aid === ID.BitDepth) t.bitDepth = readUint(buf, ap, an)
        })
        if (out) t.rate = out // HE-AAC: the rate heard (the core's is half)
        break
      }
      case ID.ContentEncodings:
        children(buf, p, p + n, (eid, ep, en) => {
          if (eid !== ID.ContentEncoding) return
          children(buf, ep, ep + en, (cid, cp, cn) => {
            if (cid === ID.ContentEncryption) t.encrypted = true
            if (cid !== ID.ContentCompression) return
            let algo = 0, settings: Uint8Array | undefined
            children(buf, cp, cp + cn, (xid, xp, xn) => {
              if (xid === ID.ContentCompAlgo) algo = readUint(buf, xp, xn)
              else if (xid === ID.ContentCompSettings) settings = buf.slice(xp, xp + xn)
            })
            if (algo === 3) t.stripped = settings
            else t.zlib = true
          })
        })
        break
      case ID.BlockAdditionMapping: {
        let type = 0, extra: Uint8Array | undefined
        children(buf, p, p + n, (bid, bp, bn) => {
          if (bid === ID.BlockAddIDType) type = readUint(buf, bp, bn)
          else if (bid === ID.BlockAddIDExtraData) extra = buf.subarray(bp, bp + bn)
        })
        // dvcC / dvvC / dvwC: version (2 bytes), profile (7 bits), level, flags, compatibility id (4 bits)
        if ((type === 0x64766343 || type === 0x64767643 || type === 0x64767743) && extra && extra.length >= 5) {
          t.dvProfile = extra[2] >> 1
          t.dvCompat = extra[4] >> 4
        }
        break
      }
    }
  })
  if (bcp) t.lang = bcp
  return t
}

// Reader: bytes of the file by their place (the head, the index; the clusters come by Stream)
export type Reader = (pos: number, len: number) => Promise<Uint8Array>

// readHead: the file's head — read in pieces from the start, as far as the first cluster
export async function readHead(read: Reader, size: number): Promise<MkvHead> {
  let buf = await read(0, Math.min(size, 64 * 1024))
  let base = 0 // buf's place in the file
  const at = async (pos: number, len: number): Promise<Uint8Array> => {
    if (pos >= base && pos + len <= base + buf.length) return buf.subarray(pos - base, pos - base + len)
    buf = await read(pos, Math.max(len, Math.min(64 * 1024, size - pos)))
    base = pos
    return buf.subarray(0, len)
  }
  const headAt = async (pos: number): Promise<Header | null> => header(await at(pos, Math.min(12, size - pos)), 0)

  const ebml = await headAt(0)
  if (!ebml || ebml.id !== ID.EBML) throw new Error('не Matroska')
  let pos = ebml.len + ebml.size
  const seg = await headAt(pos)
  if (!seg || seg.id !== ID.Segment) throw new Error('нет сегмента Matroska')
  const segment = pos + seg.len
  const head: MkvHead = { segment, timescale: 1e6, duration: 0, tracks: [], cues: -1, firstCluster: -1 }
  let durTicks = 0
  let gotTracks = false
  pos = segment
  for (let n = 0; n < 256 && pos < size; n++) {
    const h = await headAt(pos)
    if (!h) break
    const body = pos + h.len
    if (h.id === ID.Cluster) {
      head.firstCluster = pos
      break
    }
    if (h.size === UNKNOWN) break
    if (h.id === ID.SeekHead || h.id === ID.Info || h.id === ID.Tracks) {
      const b = await at(body, h.size)
      if (h.id === ID.SeekHead) {
        children(b, 0, b.length, (id, p, n) => {
          if (id !== ID.Seek) return
          let sid = 0, spos = -1
          children(b, p, p + n, (cid, cp, cn) => {
            if (cid === ID.SeekID) sid = readUint(b, cp, cn)
            else if (cid === ID.SeekPosition) spos = readUint(b, cp, cn)
          })
          if (sid === ID.Cues && spos >= 0) head.cues = segment + spos
        })
      } else if (h.id === ID.Info) {
        children(b, 0, b.length, (id, p, n) => {
          if (id === ID.TimecodeScale) head.timescale = readUint(b, p, n)
          else if (id === ID.Duration) durTicks = readFloat(b, p, n)
        })
      } else {
        children(b, 0, b.length, (id, p, n) => { if (id === ID.TrackEntry) head.tracks.push(parseTrack(b, p, p + n)) })
        gotTracks = true
      }
    } else if (h.id === ID.Cues) head.cues = pos
    pos = body + h.size
  }
  if (!gotTracks) throw new Error('в файле нет списка дорожек')
  if (head.firstCluster < 0) throw new Error('не найдено начало видео в файле')
  head.duration = (durTicks * head.timescale) / 1e9
  return head
}

// ---- the index of keyframes ----

export interface Cue { time: number; pos: number } // ticks; the cluster's absolute place

export async function readCues(read: Reader, head: MkvHead, size: number, track: number): Promise<Cue[]> {
  if (head.cues < 0 || head.cues >= size) return []
  const hb = await read(head.cues, Math.min(12, size - head.cues))
  const h = header(hb, 0)
  if (!h || h.id !== ID.Cues || h.size === UNKNOWN) return []
  const b = await read(head.cues + h.len, Math.min(h.size, size - head.cues - h.len))
  const out: Cue[] = []
  children(b, 0, b.length, (id, p, n) => {
    if (id !== ID.CuePoint) return
    let time = -1
    children(b, p, p + n, (cid, cp, cn) => {
      if (cid === ID.CueTime) time = readUint(b, cp, cn)
      else if (cid === ID.CueTrackPositions) {
        let tr = 0, cl = -1
        children(b, cp, cp + cn, (xid, xp, xn) => {
          if (xid === ID.CueTrack) tr = readUint(b, xp, xn)
          else if (xid === ID.CueClusterPosition) cl = readUint(b, xp, xn)
        })
        if (time >= 0 && cl >= 0 && (!track || tr === track)) out.push({ time, pos: head.segment + cl })
      }
    })
  })
  out.sort((a, b) => a.time - b.time)
  return out
}

// clusterNear: the first cluster at or after pos, by its id and a Timecode right inside — for files without an
// index (a binary search by the clusters' times). null: none in the bytes looked at.
export async function clusterNear(read: Reader, pos: number, size: number): Promise<{ pos: number; time: number } | null> {
  const len = Math.min(512 * 1024, size - pos)
  if (len < 16) return null
  const b = await read(pos, len)
  for (let i = 0; i + 12 < b.length; i++) {
    if (b[i] !== 0x1f || b[i + 1] !== 0x43 || b[i + 2] !== 0xb6 || b[i + 3] !== 0x75) continue
    const s = readSize(b, i + 4)
    if (!s) continue
    const c = header(b, i + 4 + s.len)
    if (!c || c.id !== ID.Timecode || c.size < 1 || c.size > 8 || i + 4 + s.len + c.len + c.size > b.length) continue
    return { pos: pos + i, time: readUint(b, i + 4 + s.len + c.len, c.size) }
  }
  return null
}

// ---- the stream of clusters ----

// Pull: the next bytes of the stream (null: it ended)
export type Pull = () => Promise<Uint8Array | null>

// Stream: bytes as they come, read in order — kept only until taken
export class Stream {
  pos: number // the file's place of the next byte not taken
  private chunks: Uint8Array[] = []
  private off = 0 // in chunks[0]
  private avail = 0
  private ended = false
  private pull: Pull
  constructor(pos: number, pull: Pull) {
    this.pos = pos
    this.pull = pull
  }
  async need(n: number): Promise<boolean> {
    while (this.avail < n && !this.ended) {
      const c = await this.pull()
      if (!c) this.ended = true
      else if (c.length) {
        this.chunks.push(c)
        this.avail += c.length
      }
    }
    return this.avail >= n
  }
  get done() {
    return this.ended && this.avail === 0
  }
  // peek: the next n bytes (at most what is in), not taken
  peek(n: number): Uint8Array {
    n = Math.min(n, this.avail)
    const c = this.chunks[0]
    if (c && c.length - this.off >= n) return c.subarray(this.off, this.off + n)
    return this.copy(n, false)
  }
  take(n: number): Uint8Array {
    const c = this.chunks[0]
    if (c && c.length - this.off >= n) {
      const r = c.subarray(this.off, this.off + n)
      this.drop(n)
      return r
    }
    return this.copy(n, true)
  }
  async skip(n: number): Promise<boolean> {
    while (n > 0) {
      if (!this.avail && !(await this.need(1))) return false
      const k = Math.min(n, this.avail)
      this.drop(k)
      n -= k
    }
    return true
  }
  private copy(n: number, consume: boolean): Uint8Array {
    const out = new Uint8Array(n)
    let w = 0, i = 0, off = this.off
    while (w < n) {
      const c = this.chunks[i]
      const k = Math.min(n - w, c.length - off)
      out.set(c.subarray(off, off + k), w)
      w += k
      i++
      off = 0
    }
    if (consume) this.drop(n)
    return out
  }
  private drop(n: number) {
    this.avail -= n
    this.pos += n
    while (n > 0) {
      const c = this.chunks[0]
      const left = c.length - this.off
      if (n < left) {
        this.off += n
        return
      }
      n -= left
      this.chunks.shift()
      this.off = 0
    }
  }
}

export interface Frame {
  track: number
  time: number // ticks
  key: boolean
  data: Uint8Array
  duration: number // ticks, 0: not given (a BlockGroup's BlockDuration, else the next one tells)
  laced: number // the frames this one's block held (its time is the block's when 1)
}

// splitBlock: a (Simple)Block's frames — the lacing undone. Frames of a block share its time: the next block's says
// how long they last together (the muxer spreads it).
export function splitBlock(b: Uint8Array, clusterTime: number, simple: boolean, tracks: Map<number, MkvTrack>, out: Frame[], duration = 0, refs = false) {
  const tn = readSize(b, 0)
  if (!tn) return
  const track = tracks.get(tn.size)
  if (!track) return
  let p = tn.len
  if (p + 3 > b.length) return
  const rel = ((b[p] << 8) | b[p + 1]) << 16 >> 16
  const flags = b[p + 2]
  p += 3
  const key = simple ? (flags & 0x80) !== 0 : !refs
  const time = clusterTime + rel
  const lacing = (flags >> 1) & 3
  const sizes: number[] = []
  if (lacing) {
    const count = b[p++] + 1
    if (lacing === 1) { // Xiph
      for (let i = 0; i < count - 1; i++) {
        let s = 0, v
        do { v = b[p++]; s += v } while (v === 255 && p < b.length)
        sizes.push(s)
      }
    } else if (lacing === 3) { // EBML
      const first = readSize(b, p)
      if (!first) return
      p += first.len
      sizes.push(first.size)
      for (let i = 1; i < count - 1; i++) {
        const d = readSize(b, p)
        if (!d) return
        p += d.len
        const bias = Math.pow(2, 7 * d.len - 1) - 1
        sizes.push(sizes[i - 1] + d.size - bias)
      }
    } else { // fixed
      const each = Math.floor((b.length - p) / count)
      for (let i = 0; i < count - 1; i++) sizes.push(each)
    }
    let used = 0
    for (const s of sizes) used += s
    sizes.push(b.length - p - used)
  } else sizes.push(b.length - p)
  for (const s of sizes) {
    if (s < 0 || p + s > b.length) return
    let data = b.subarray(p, p + s)
    if (track.stripped && track.stripped.length) {
      const d = new Uint8Array(track.stripped.length + s)
      d.set(track.stripped)
      d.set(data, track.stripped.length)
      data = d
    }
    out.push({ track: track.number, time, key, data, duration: sizes.length === 1 ? duration : 0, laced: sizes.length })
    p += s
  }
}

// readClusters: the frames of the clusters from the stream's place on (a cluster's start), as they come, a cluster's
// worth at a time; ends at the file's end or when stop() says so. Only the tracks asked for.
export async function* readClusters(s: Stream, tracks: Map<number, MkvTrack>): AsyncGenerator<Frame[]> {
  let clusterEnd = -1 // where the cluster being read ends (Infinity: its size not given)
  let clusterTime = 0
  let out: Frame[] = []
  for (;;) {
    if (clusterEnd >= 0 && s.pos >= clusterEnd) {
      clusterEnd = -1
      if (out.length) { yield out; out = [] }
    }
    if (!(await s.need(2))) break
    const first = s.peek(1)[0]
    const il = vintLength(first)
    if (!il || il > 4 || !(await s.need(il + 1))) {
      // not an element: a broken place — look for the next cluster's id
      if (!(await resync(s))) break
      clusterEnd = -1
      continue
    }
    const sl = vintLength(s.peek(il + 1)[il])
    if (!sl || !(await s.need(il + sl))) break
    const h = header(s.peek(il + sl), 0)
    if (!h) break
    if (h.id === ID.Cluster) {
      if (out.length) { yield out; out = [] }
      s.take(h.len)
      clusterEnd = h.size === UNKNOWN ? Infinity : s.pos + h.size
      continue
    }
    if (clusterEnd === Infinity && TOP.has(h.id)) clusterEnd = -1 // a cluster of unknown size ends where another top one starts
    if (clusterEnd < 0) {
      // between clusters: skipped whole (Cues, Tags at the end)
      s.take(h.len)
      if (h.size === UNKNOWN) continue
      if (!(await s.skip(h.size))) break
      continue
    }
    if (h.id === ID.Timecode || h.id === ID.SimpleBlock || h.id === ID.BlockGroup) {
      if (h.size === UNKNOWN || !(await s.need(h.len + h.size))) break
      s.take(h.len)
      const body = s.take(h.size)
      if (h.id === ID.Timecode) clusterTime = readUint(body, 0, h.size)
      else if (h.id === ID.SimpleBlock) splitBlock(body, clusterTime, true, tracks, out)
      else {
        let block: Uint8Array | undefined, dur = 0, refs = false
        children(body, 0, body.length, (id, p, n) => {
          if (id === ID.Block) block = body.subarray(p, p + n)
          else if (id === ID.BlockDuration) dur = readUint(body, p, n)
          else if (id === ID.ReferenceBlock) refs = true
        })
        if (block) splitBlock(block, clusterTime, false, tracks, out, dur, refs)
      }
      continue
    }
    s.take(h.len)
    if (h.size === UNKNOWN) continue
    if (!(await s.skip(h.size))) break
  }
  if (out.length) yield out
}

// resync: past broken bytes to the next cluster's id
async function resync(s: Stream): Promise<boolean> {
  for (;;) {
    if (!(await s.need(4))) return false
    const b = s.peek(4)
    if (b[0] === 0x1f && b[1] === 0x43 && b[2] === 0xb6 && b[3] === 0x75) return true
    s.take(1)
  }
}
