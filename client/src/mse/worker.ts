/// <reference lib="webworker" />
// The browser's own remux, in a worker: the MKV's head and index, then its clusters from a place on — the video and
// one audio track as MP4 fragments for the page's SourceBuffers. The bytes come from the page (session.ts fetches
// them from TorrServer: the page's own request is the one a home TorrServer is allowed for, mse/README in
// session.ts). The sound either copied as it is or, when the browser has no decoder for it, decoded and encoded
// again (transcode.ts).

import { clusterNear, readClusters, readCues, readHead, Stream, type Cue, type MkvHead, type MkvTrack } from './ebml.ts'
import { mapTrack } from './codecs.ts'
import { initSegment } from './mp4.ts'
import { AudioMux, VideoMux } from './remux.ts'
import { canTranscode, makeOutput, outputs, Transcoder, type Output } from './transcode.ts'
import type { FromWorker, ToWorker, HeadInfo } from './protocol.ts'

const ctx = self as unknown as DedicatedWorkerGlobalScope
const post = (m: FromWorker, transfer: Transferable[] = []) => ctx.postMessage(m, transfer)

// ---- bytes from the page ----
let nextId = 1
const waiting = new Map<number, { ok: (b: Uint8Array | null) => void; no: (e: Error) => void }>()
function ask(m: { t: 'read'; pos: number; len: number } | { t: 'more'; stream: number }): Promise<Uint8Array | null> {
  const id = nextId++
  return new Promise((ok, no) => {
    waiting.set(id, { ok, no })
    post({ ...m, id })
  })
}
const read = async (pos: number, len: number): Promise<Uint8Array> => {
  const b = await ask({ t: 'read', pos, len })
  if (!b) throw new Error('файл кончился раньше')
  return b
}

// ---- state ----
let size = 0
let head: MkvHead | null = null
let cues: Cue[] | null = null
let video: MkvTrack | null = null
let audio: MkvTrack | null = null
let out: Output | null = null // the sound encoded again: in what
let gen = 0 // the current run (a start or a seek); a run that is not current stops at its next step
let credit = 0
let creditWake: (() => void) | null = null

function grant() {
  credit++
  if (creditWake) { const w = creditWake; creditWake = null; w() }
}
async function waitCredit(g: number) {
  while (credit <= 0 && g === gen) await new Promise<void>((r) => { creditWake = r })
  credit--
}

async function openHead(): Promise<HeadInfo> {
  head = await readHead(read, size)
  const tick = head.timescale
  const v = head.tracks.find((t) => t.type === 1)
  const audios = head.tracks.filter((t) => t.type === 2)
  const vm = v ? mapTrack(v) : null
  return {
    duration: head.duration,
    tick,
    video: v ? { codec: vm ? vm.codec : '', id: v.codecId, width: v.width, height: v.height, dv: v.dvProfile } : null,
    audio: await Promise.all(audios.map(async (t, i) => {
      const m = mapTrack(t)
      return {
        n: i, number: t.number, id: t.codecId, codec: m ? m.codec : '', lang: t.lang, name: t.name, channels: t.channels,
        rate: t.rate, default: t.default, transcode: await canTranscode(t),
      }
    })),
    outputs: await outputs(),
  }
}

// where: the place to read from for the time at (seconds): the cluster of the last keyframe before it
async function where(at: number): Promise<number> {
  if (!head || !video) return 0
  if (at <= 0.5) return head.firstCluster
  if (!cues) cues = await readCues(read, head, size, video.number).catch(() => [])
  const ticks = (at * 1e9) / head.timescale
  if (cues.length) {
    let pos = cues[0].pos
    for (const c of cues) {
      if (c.time > ticks) break
      pos = c.pos
    }
    return pos
  }
  // no index: a binary search by the clusters' own times, a little before the time asked (a keyframe comes after)
  const want = Math.max(0, ticks - (5e9 / head.timescale))
  let lo = head.firstCluster, hi = size, best = head.firstCluster
  for (let i = 0; i < 24 && hi - lo > 1024 * 1024; i++) {
    const mid = Math.floor((lo + hi) / 2)
    const c = await clusterNear(read, mid, size)
    if (!c || c.time > want) hi = mid
    else { best = c.pos; lo = c.pos + 1 }
  }
  return best
}

// run: from the place of `at` on — fragments as the page asks for them (credit), till another run starts
async function run(g: number, at: number) {
  if (!head || !video || !audio) return
  const vmap = mapTrack(video)!
  const vmux = new VideoMux(video, head.timescale)
  let amux: AudioMux
  let tr: Transcoder | null = null
  if (out) {
    tr = new Transcoder(audio, out, head.timescale)
    await tr.ready()
    amux = new AudioMux(audio.codecId, out.timescale, head.timescale)
  } else {
    const am = mapTrack(audio)!
    amux = new AudioMux(audio.codecId, am.timescale, head.timescale)
  }
  const pos = await where(at)
  if (g !== gen) return
  const stream = nextId++
  let opened = false
  const s = new Stream(pos, async () => {
    if (g !== gen) return null
    if (!opened) { opened = true; post({ t: 'open', stream, pos }) }
    return ask({ t: 'more', stream })
  })
  const tracks = new Map([[video.number, video], [audio.number, audio]])
  let inited = false
  let firstAudio: Uint8Array | undefined
  let started = false
  try {
    for await (const frames of readClusters(s, tracks)) {
      if (g !== gen) break
      for (const f of frames) {
        if (f.track === video.number) vmux.push(f)
        else if (tr) tr.push(f)
        else {
          if (!firstAudio) firstAudio = f.data
          amux.push(f)
        }
      }
      if (tr) for (const e of await tr.take()) amux.addAt(e.ts, e.data, e.samples)
      if (g !== gen) break
      if (!inited && (firstAudio || tr) && vmux.first !== null) {
        inited = true
        const am = tr ? null : mapTrack(audio)!
        post({
          t: 'init', gen: g,
          video: { codec: vmap.codec, data: initSegment({ kind: 'video', timescale: vmux.timescale, entry: vmap.entry(), width: video.width, height: video.height, duration: head.duration }) },
          audio: {
            codec: tr ? out!.codec : am!.codec,
            data: initSegment({ kind: 'audio', timescale: amux.timescale, entry: tr ? out!.entry : am!.entry(firstAudio), duration: head.duration }),
          },
        })
      }
      if (!inited) continue
      if (!started && vmux.first !== null) {
        started = true
        post({ t: 'started', gen: g, at: vmux.first })
      }
      const v = vmux.take()
      const a = amux.take()
      if (v || a.length) {
        const transfer: Transferable[] = []
        if (v) transfer.push(v.data.buffer)
        for (const x of a) transfer.push(x.data.buffer)
        post({ t: 'media', gen: g, video: v || undefined, audio: a, speed: tr ? tr.speed() : 0 }, transfer)
        await waitCredit(g)
      }
    }
    if (g !== gen) return
    if (tr) for (const e of await tr.take(true)) amux.addAt(e.ts, e.data, e.samples)
    const v = vmux.take(true)
    const a = amux.take(true)
    post({ t: 'media', gen: g, video: v || undefined, audio: a, speed: 0 })
    post({ t: 'end', gen: g })
  } catch (e) {
    if (g === gen) post({ t: 'error', message: String((e as Error).message || e) })
  } finally {
    if (opened) post({ t: 'close', stream })
    tr?.close()
  }
}

ctx.onmessage = async (ev: MessageEvent<ToWorker>) => {
  const m = ev.data
  try {
    switch (m.t) {
      case 'bytes': {
        const w = waiting.get(m.id)
        waiting.delete(m.id)
        if (!w) return
        if (m.error) w.no(new Error(m.error))
        else w.ok(m.buf || null)
        return
      }
      case 'head':
        size = m.size
        post({ t: 'head', head: await openHead() })
        return
      case 'start': {
        if (!head) return
        video = head.tracks.find((t) => t.type === 1) || null
        audio = head.tracks.filter((t) => t.type === 2)[m.audio] || null
        out = m.transcode ? makeOutput(m.transcode) : null
        gen = m.gen
        credit = 1
        run(m.gen, m.at)
        return
      }
      case 'seek':
        gen = m.gen
        credit = 1
        if (creditWake) { const w = creditWake; creditWake = null; w() }
        run(m.gen, m.at)
        return
      case 'pull':
        if (m.gen === gen) grant()
        return
      case 'stop':
        gen = -1
        if (creditWake) { const w = creditWake; creditWake = null; w() }
        return
    }
  } catch (e) {
    post({ t: 'error', message: String((e as Error).message || e) })
  }
}
