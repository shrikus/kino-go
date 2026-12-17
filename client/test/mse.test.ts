// The browser's own remux (src/mse): the Matroska reader and the MP4 writer on small files made here, byte by byte.
// Run: npm test (node --test; no browser — MSE itself is checked by hand, see docs/concepts.md).

import { test } from 'node:test'
import assert from 'node:assert/strict'
import { ID, readClusters, readCues, readHead, readSize, splitBlock, Stream, type Frame, type MkvTrack } from '../src/mse/ebml.ts'
import { dvStrip, frameSamples, hevcCodec, mapTrack, opusSamples } from '../src/mse/codecs.ts'
import { fragment, initSegment } from '../src/mse/mp4.ts'
import { AudioMux, VideoMux } from '../src/mse/remux.ts'
import { stereo } from '../src/mse/transcode.ts'

// ---- a small Matroska writer ----

function idBytes(id: number): number[] {
  const out: number[] = []
  while (id > 0) { out.unshift(id & 0xff); id = Math.floor(id / 256) }
  return out
}
function sizeBytes(n: number, len = 0): number[] {
  if (n < 0) return [0x01, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff] // unknown
  if (!len) { len = 1; while (n >= Math.pow(2, 7 * len) - 1) len++ }
  const out: number[] = []
  let v = n
  for (let i = 0; i < len; i++) { out.unshift(v & 0xff); v = Math.floor(v / 256) }
  out[0] |= 0x80 >> (len - 1)
  return out
}
const el = (id: number, body: number[] | Uint8Array, unknown = false): number[] => [...idBytes(id), ...sizeBytes(unknown ? -1 : body.length), ...body]
const uint = (id: number, v: number) => { const b: number[] = []; do { b.unshift(v & 0xff); v = Math.floor(v / 256) } while (v > 0); return el(id, b) }
const str = (id: number, s: string) => el(id, [...new TextEncoder().encode(s)])
const float = (id: number, v: number) => { const b = new Uint8Array(8); new DataView(b.buffer).setFloat64(0, v); return el(id, b) }
const block = (track: number, rel: number, flags: number, ...frames: number[][]) => [0x80 | track, (rel >> 8) & 0xff, rel & 0xff, flags, ...frames.flat()]

// an AVC config: version, profile 100, compat 0, level 31, 4-byte lengths, no parameter sets
const avcC = [1, 100, 0, 31, 0xff, 0xe0, 0]

function makeMkv(opts: { unknownCluster?: boolean; cues?: boolean } = {}): Uint8Array {
  const tracks = el(ID.Tracks, [
    ...el(ID.TrackEntry, [...uint(ID.TrackNumber, 1), ...uint(ID.TrackType, 1), ...str(ID.CodecID, 'V_MPEG4/ISO/AVC'), ...el(ID.CodecPrivate, avcC),
      ...uint(ID.DefaultDuration, 40000000), ...el(ID.Video, [...uint(ID.PixelWidth, 320), ...uint(ID.PixelHeight, 240)])]),
    ...el(ID.TrackEntry, [...uint(ID.TrackNumber, 2), ...uint(ID.TrackType, 2), ...str(ID.CodecID, 'A_AAC'), ...el(ID.CodecPrivate, [0x11, 0x90]),
      ...str(ID.Language, 'rus'), ...str(ID.Name, 'Дубляж'), ...el(ID.Audio, [...float(ID.SamplingFrequency, 48000), ...uint(ID.Channels, 2)])]),
    ...el(ID.TrackEntry, [...uint(ID.TrackNumber, 3), ...uint(ID.TrackType, 2), ...str(ID.CodecID, 'A_TRUEHD'), ...uint(ID.FlagDefault, 0),
      ...el(ID.Audio, [...float(ID.SamplingFrequency, 48000), ...uint(ID.Channels, 8)])]),
  ])
  const info = el(ID.Info, [...uint(ID.TimecodeScale, 1000000), ...float(ID.Duration, 400)])
  // video: I P B B in decode order (times 0, 120, 40, 80), then a keyframe at 160; audio: a laced block of 2 frames
  const c1 = [
    ...uint(ID.Timecode, 0),
    ...el(ID.SimpleBlock, block(1, 0, 0x80, [0, 0, 0, 1, 0x65])),
    ...el(ID.SimpleBlock, block(2, 0, 0x80 | 0x02, [1, 3], [0xa1, 0xa2, 0xa3], [0xb1, 0xb2])), // Xiph: 2 frames, first 3 bytes
    ...el(ID.SimpleBlock, block(1, 120, 0, [0, 0, 0, 1, 0x41])),
    ...el(ID.SimpleBlock, block(1, 40, 0, [0, 0, 0, 1, 0x01])),
    ...el(ID.BlockGroup, [...el(ID.Block, block(1, 80, 0, [0, 0, 0, 1, 0x01])), ...el(ID.ReferenceBlock, [0x28])]),
  ]
  const c2 = [
    ...uint(ID.Timecode, 160),
    ...el(ID.SimpleBlock, block(1, 0, 0x80, [0, 0, 0, 1, 0x65])),
    ...el(ID.SimpleBlock, block(2, 0, 0x80 | 0x06, [1, 0x82], [0xc1, 0xc2], [0xd1])), // EBML lacing: 2 frames, first 2 bytes
  ]
  const cl1 = el(ID.Cluster, c1, opts.unknownCluster)
  const cl2 = el(ID.Cluster, c2, opts.unknownCluster)
  // the Segment: [SeekHead,] Info, Tracks, the clusters[, Cues] — positions count from the Segment's body
  const be4 = (v: number) => [(v >>> 24) & 0xff, (v >>> 16) & 0xff, (v >>> 8) & 0xff, v & 0xff]
  const seekHead = (cuesAt: number) => el(ID.SeekHead, el(ID.Seek, [...el(ID.SeekID, idBytes(ID.Cues)), ...el(ID.SeekPosition, be4(cuesAt))]))
  let segBody = [...info, ...tracks, ...cl1, ...cl2]
  if (opts.cues) {
    const sh = seekHead(0).length // a fixed size: the position in four bytes
    const at = sh + info.length + tracks.length
    const cues = el(ID.Cues, [
      ...el(ID.CuePoint, [...uint(ID.CueTime, 0), ...el(ID.CueTrackPositions, [...uint(ID.CueTrack, 1), ...uint(ID.CueClusterPosition, at)])]),
      ...el(ID.CuePoint, [...uint(ID.CueTime, 160), ...el(ID.CueTrackPositions, [...uint(ID.CueTrack, 1), ...uint(ID.CueClusterPosition, at + cl1.length)])]),
    ])
    segBody = [...seekHead(sh + segBody.length), ...segBody, ...cues]
  }
  const ebml = el(ID.EBML, str(0x4282, 'matroska'))
  return new Uint8Array([...ebml, ...el(ID.Segment, segBody, opts.unknownCluster)])
}

const reader = (b: Uint8Array) => async (pos: number, len: number) => b.slice(pos, pos + len)
function streamOf(b: Uint8Array, pos: number, chunk = 7) {
  let p = pos
  return new Stream(pos, async () => {
    if (p >= b.length) return null
    const c = b.slice(p, p + chunk)
    p += chunk
    return c
  })
}
async function allFrames(b: Uint8Array, from: number, tracks: MkvTrack[]): Promise<Frame[]> {
  const out: Frame[] = []
  for await (const fs of readClusters(streamOf(b, from), new Map(tracks.map((t) => [t.number, t])))) out.push(...fs)
  return out
}

// ---- the reader ----

test('EBML sizes: marker bits, unknown', () => {
  assert.deepEqual(readSize(new Uint8Array([0x81]), 0), { size: 1, len: 1 })
  assert.deepEqual(readSize(new Uint8Array([0x40, 0x02]), 0), { size: 2, len: 2 })
  assert.equal(readSize(new Uint8Array([0xff]), 0)!.size, -1)
  assert.equal(readSize(new Uint8Array([0x01, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff]), 0)!.size, -1)
})

test('the head: tracks, timescale, length', async () => {
  const b = makeMkv()
  const h = await readHead(reader(b), b.length)
  assert.equal(h.timescale, 1e6)
  assert.equal(h.duration, 0.4)
  assert.equal(h.tracks.length, 3)
  const [v, a, thd] = h.tracks
  assert.equal(v.codecId, 'V_MPEG4/ISO/AVC')
  assert.equal(v.width, 320)
  assert.equal(a.lang, 'rus')
  assert.equal(a.name, 'Дубляж')
  assert.equal(a.channels, 2)
  assert.equal(thd.default, false)
  assert.equal(mapTrack(v)!.codec, 'avc1.64001F')
  assert.equal(mapTrack(a)!.codec, 'mp4a.40.2')
  assert.equal(mapTrack(thd), null) // no TrueHD in fragmented MP4: transcoded or another track
  assert.ok(h.firstCluster > 0)
})

for (const unknownCluster of [false, true]) {
  test('clusters' + (unknownCluster ? ' of unknown size' : '') + ': blocks, lacing, keyframes', async () => {
    const b = makeMkv({ unknownCluster })
    const h = await readHead(reader(b), b.length)
    const f = await allFrames(b, h.firstCluster, h.tracks)
    const video = f.filter((x) => x.track === 1)
    const audio = f.filter((x) => x.track === 2)
    assert.deepEqual(video.map((x) => x.time), [0, 120, 40, 80, 160])
    assert.deepEqual(video.map((x) => x.key), [true, false, false, false, true])
    assert.deepEqual(audio.map((x) => [...x.data]), [[0xa1, 0xa2, 0xa3], [0xb1, 0xb2], [0xc1, 0xc2], [0xd1]])
    assert.deepEqual(audio.map((x) => x.time), [0, 0, 160, 160])
  })
}

test('cues: the clusters of keyframes by time', async () => {
  const b = makeMkv({ cues: true })
  const h = await readHead(reader(b), b.length)
  assert.ok(h.cues > 0)
  const cues = await readCues(reader(b), h, b.length, 1)
  assert.deepEqual(cues.map((c) => c.time), [0, 160])
  assert.equal(cues[0].pos, h.firstCluster)
  // reading from the second cue starts at the keyframe at 160
  const f = await allFrames(b, cues[1].pos, h.tracks)
  assert.equal(f[0].time, 160)
  assert.equal(f[0].key, true)
})

test('header stripping: the bytes go back in front of every frame', () => {
  const t = { number: 1, stripped: new Uint8Array([0x0b, 0x77]) } as MkvTrack
  const out: Frame[] = []
  splitBlock(new Uint8Array(block(1, 5, 0x80 | 0x04, [1], [1, 2], [3, 4])), 100, true, new Map([[1, t]]), out) // fixed lacing
  assert.deepEqual(out.map((x) => [...x.data]), [[0x0b, 0x77, 1, 2], [0x0b, 0x77, 3, 4]])
  assert.equal(out[0].time, 105)
})

// ---- the writer ----

// boxes: an MP4's boxes as [type, size], nested ones flattened in order
function boxes(b: Uint8Array, start = 0, end = b.length, out: [string, number][] = []): [string, number][] {
  const dv = new DataView(b.buffer, b.byteOffset)
  for (let p = start; p + 8 <= end;) {
    const size = dv.getUint32(p)
    const type = String.fromCharCode(...b.subarray(p + 4, p + 8))
    out.push([type, size])
    if (size < 8) break
    if (['moov', 'trak', 'mdia', 'minf', 'stbl', 'mvex', 'moof', 'traf', 'dinf'].includes(type)) boxes(b, p + 8, p + size, out)
    p += size
  }
  return out
}

test('init segment: one track, its sample entry inside', () => {
  const init = initSegment({ kind: 'video', timescale: 90000, entry: mapTrack({ codecId: 'V_MPEG4/ISO/AVC', codecPrivate: new Uint8Array(avcC), type: 1, width: 320, height: 240 } as MkvTrack)!.entry(), width: 320, height: 240, duration: 10 })
  const types = boxes(init).map((x) => x[0])
  for (const t of ['ftyp', 'moov', 'mvhd', 'trak', 'tkhd', 'mdhd', 'hdlr', 'stsd', 'mvex', 'mehd', 'trex']) assert.ok(types.includes(t), t)
  const total = boxes(init).filter(([t]) => t === 'ftyp' || t === 'moov').reduce((n, [, s]) => n + s, 0)
  assert.equal(total, init.length)
  assert.ok(new TextDecoder().decode(init).includes('avcC'))
})

test('fragment: moof + mdat, the data offset pointing at the first sample', () => {
  const f = fragment(1234, [
    { data: new Uint8Array([1, 2, 3]), duration: 10, cto: -5, key: true },
    { data: new Uint8Array([4, 5]), duration: 10, cto: 7, key: false },
  ])
  const list = boxes(f)
  assert.deepEqual(list.map((x) => x[0]), ['moof', 'mfhd', 'traf', 'tfhd', 'tfdt', 'trun', 'mdat'])
  const moof = list[0][1]
  const dv = new DataView(f.buffer)
  const at = (type: string) => { for (let p = 0; p + 4 < f.length; p++) if (String.fromCharCode(...f.subarray(p, p + 4)) === type) return p - 4; return -1 }
  const t = at('trun')
  assert.equal(dv.getUint32(t + 12), 2) // samples
  assert.equal(dv.getUint32(t + 16), moof + 8) // data offset: past the moof and mdat's header
  assert.equal(dv.getInt32(t + 20 + 12), -5) // the first composition offset, signed
  assert.equal(Number(dv.getBigUint64(at('tfdt') + 12)), 1234)
  assert.deepEqual([...f.subarray(moof + 8)], [1, 2, 3, 4, 5])
})

test('video: decode times from presentation times — rising, never after their frame shows', () => {
  const v = new VideoMux({ codecId: 'V_MPEG4/ISO/AVC', defaultDuration: 40000000 } as MkvTrack, 1e6)
  // a GOP with B-frame pyramids: decode order I P B b b P B b b …, times in ms
  const order = [0, 160, 80, 40, 120, 320, 240, 200, 280, 480, 400, 360, 440]
  const frames: { pts: number; dts: number }[] = []
  for (let i = 0; i < 40; i++) {
    const base = Math.floor(i / order.length) * 520
    v.push({ track: 1, time: base + order[i % order.length], key: i % order.length === 0, data: new Uint8Array([i]), duration: 0, laced: 1 })
  }
  const parsed = (piece: Uint8Array | undefined) => {
    if (!piece) return
    const dv = new DataView(piece.buffer)
    const at = (type: string) => { for (let p = 0; p + 4 < piece.length; p++) if (String.fromCharCode(...piece.subarray(p, p + 4)) === type) return p - 4; return -1 }
    let dts = Number(dv.getBigUint64(at('tfdt') + 12))
    const t = at('trun'), n = dv.getUint32(t + 12)
    for (let i = 0; i < n; i++) {
      const o = t + 20 + i * 16
      frames.push({ dts, pts: dts + dv.getInt32(o + 12) })
      dts += dv.getUint32(o)
    }
  }
  parsed(v.take()?.data)
  parsed(v.take(true)?.data)
  assert.equal(frames.length, 40)
  for (let i = 1; i < frames.length; i++) assert.ok(frames[i].dts > frames[i - 1].dts, 'rising at ' + i)
  // every presentation time comes back exactly (90 kHz)
  const want = Array.from({ length: 40 }, (_, i) => (Math.floor(i / order.length) * 520 + order[i % order.length]) * 90)
  assert.deepEqual(frames.map((x) => x.pts), want)
})

test('video: after a seek, frames before the first keyframe and leading pictures go', () => {
  const v = new VideoMux({ codecId: 'V_MPEG4/ISO/AVC', defaultDuration: 40000000 } as MkvTrack, 1e6)
  const push = (time: number, key: boolean) => v.push({ track: 1, time, key, data: new Uint8Array([1]), duration: 0, laced: 1 })
  assert.equal(push(960, false), false)
  assert.equal(push(1000, true), true)
  assert.equal(push(920, false), false) // an open GOP's leading picture
  assert.equal(push(1040, false), true)
  assert.equal(v.first, 1)
})

test('audio: frames laid end to end at their codec size, anew after a jump', () => {
  const a = new AudioMux('A_AAC', 48000, 1e6)
  // AAC at 48 kHz: 21.333 ms a frame — the file's millisecond times round each way
  for (let i = 0; i < 10; i++) a.push({ track: 2, time: Math.round(i * 21.333), key: true, data: new Uint8Array([i]), duration: 0, laced: 1 })
  a.push({ track: 2, time: 5000, key: true, data: new Uint8Array([99]), duration: 0, laced: 1 }) // a cut
  const pieces = a.take(true)
  assert.equal(pieces.length, 2)
  assert.equal(pieces[0].start, 0)
  assert.equal(pieces[0].end, (10 * 1024) / 48000)
  assert.equal(pieces[1].start, 5)
})

test('codec strings and frame sizes', () => {
  // an HEVC Main 10 config as x265 writes it: hvc1.2.4.L120.90
  const hvcC = new Uint8Array(23)
  hvcC.set([1, 0x02, 0x20, 0, 0, 0, 0x90, 0, 0, 0, 0, 0, 120])
  assert.equal(hevcCodec(hvcC), 'hvc1.2.4.L120.90')
  assert.equal(frameSamples('A_AC3', new Uint8Array(8), 48000), 1536)
  assert.equal(frameSamples('A_EAC3', new Uint8Array([0x0b, 0x77, 0, 0, 0x30]), 48000), 1536) // fscod 0, 6 blocks
  assert.equal(frameSamples('A_EAC3', new Uint8Array([0x0b, 0x77, 0, 0, 0x00]), 48000), 256)
  assert.equal(opusSamples(new Uint8Array([0xfc])), 960) // CELT 20 ms, one frame
  assert.equal(opusSamples(new Uint8Array([0xfd])), 1920) // two frames
})

test('Dolby Vision: its NAL units go, the base layer stays', () => {
  const nal = (type: number, ...body: number[]) => [0, 0, 0, body.length + 2, type << 1, 1, ...body]
  const f = new Uint8Array([...nal(1, 7, 7), ...nal(62, 9), ...nal(63, 8, 8, 8), ...nal(1, 6)])
  assert.deepEqual([...dvStrip(f, 4)], [...nal(1, 7, 7), ...nal(1, 6)])
  const plain = new Uint8Array(nal(1, 5))
  assert.equal(dvStrip(plain, 4), plain)
})

test('mixing down to stereo: centre and surrounds in, LFE out, no clipping', () => {
  const n = 4
  const one = () => new Float32Array(n).fill(1)
  const zero = () => new Float32Array(n)
  const [l, r] = stereo([one(), zero(), zero(), zero(), zero(), zero()]) // 5.1, left only
  assert.ok(l[0] > 0.3 && r[0] === 0)
  const [l2, r2] = stereo([zero(), zero(), zero(), one(), zero(), zero()]) // the LFE alone: silence
  assert.equal(l2[0], 0)
  assert.equal(r2[0], 0)
  const [l3] = stereo(Array.from({ length: 8 }, one)) // 7.1, everything at full: at most full
  assert.ok(l3[0] <= 1)
  // by FFmpeg's mask: 5.1(side) = FL FR FC LFE SL SR; the right side channel goes right only
  const [l4, r4] = stereo([zero(), zero(), zero(), zero(), zero(), one()], 0x60f)
  assert.ok(r4[0] > 0.3 && l4[0] === 0)
})
