// The browser's own remux, the page's side: an MKV from TorrServer played through Media Source Extensions — the
// video copied as it is, one audio track copied (or decoded and encoded again: transcode.ts), all in a worker
// (worker.ts). The page fetches the bytes itself (a home TorrServer lets the page's own requests through: Chrome's
// Local Network Access), appends the worker's fragments, keeps about half a minute ahead and a little behind.
// Desktop browsers only: the TV and Android apps play the file themselves.

import type { FromWorker, HeadInfo, Piece, ToWorker } from './protocol.ts'

const AHEAD = 40 // seconds read ahead
const BEHIND = 20 // seconds kept behind
const CHUNK = 1 << 20 // the most bytes handed to the worker at once

export type { HeadInfo, AudioInfo } from './protocol.ts'

// mseSupported: this browser plays through Media Source Extensions, with workers
export function mseSupported(): boolean {
  return typeof window !== 'undefined' && typeof (window as any).MediaSource !== 'undefined' && typeof Worker !== 'undefined'
    && typeof MediaSource.isTypeSupported === 'function' && !(window as any).AndroidJS
}

const can = (kind: 'video' | 'audio', codec: string) => !!codec && MediaSource.isTypeSupported(`${kind}/mp4; codecs="${codec}"`)

interface Queue { sb: SourceBuffer; ops: (() => void)[] }

export class MseSession {
  head!: HeadInfo
  private url: string
  private init: RequestInit
  private size: number
  private worker: Worker
  private streams = new Map<number, { reader?: ReadableStreamDefaultReader<Uint8Array>; stop: AbortController; buf: Uint8Array[]; ended: boolean; wait?: () => void }>()
  private pendingMore = new Map<number, number>() // a stream's request for bytes not answered yet: its id
  private ms: MediaSource | null = null
  private objectUrl = ''
  private queues: { video?: Queue; audio?: Queue } = {}
  private el: HTMLVideoElement | null = null
  private gen = 0
  private target = 0 // where the current run was asked to start
  private ended = false
  private ownSeek = false
  private asked = false // a pull is out
  private headWait: ((h: HeadInfo) => void) | null = null
  private headFail: ((e: Error) => void) | null = null
  closed = false
  onSpeed: (x: number) => void = () => {}
  onError: (message: string) => void = () => {}

  constructor(url: string, init: RequestInit, size: number) {
    this.url = url
    this.init = init
    this.size = size
    this.worker = new Worker(new URL('./worker.ts', import.meta.url), { type: 'module' })
    this.worker.onmessage = (e: MessageEvent<FromWorker>) => this.message(e.data)
    this.worker.onerror = (e) => this.fail(e.message || 'сбой в обработчике')
  }

  private send(m: ToWorker, transfer: Transferable[] = []) {
    if (!this.closed) this.worker.postMessage(m, transfer)
  }

  // open: the file's head — its tracks, what of them this browser plays
  open(): Promise<HeadInfo> {
    return new Promise((ok, no) => {
      this.headWait = ok
      this.headFail = no
      this.send({ t: 'head', size: this.size })
    })
  }

  // ---- what plays ----
  videoOk(): boolean {
    return !!this.head.video && can('video', this.head.video.codec)
  }
  copyable(n: number): boolean {
    const a = this.head.audio[n]
    return !!a && can('audio', a.codec)
  }
  // transcodeTo: what the sound would be encoded to, '' when it cannot be
  transcodable(n: number): string {
    const a = this.head.audio[n]
    if (!a || !a.transcode) return ''
    return this.head.outputs.find((c) => can('audio', c)) || ''
  }

  // start: the MediaSource's address for <video>, playing audio track n from `at` seconds (transcode: encoded
  // again to that codec)
  start(n: number, at: number, transcode = ''): string {
    this.reset()
    const ms = new MediaSource()
    this.ms = ms
    this.objectUrl = URL.createObjectURL(ms)
    ms.addEventListener('sourceopen', () => {
      if (this.head.duration) ms.duration = this.head.duration
      this.gen++
      this.target = at
      this.send({ t: 'start', audio: n, transcode: transcode || undefined, at, gen: this.gen })
    }, { once: true })
    return this.objectUrl
  }

  // bind: the <video> that plays it (its seeks and its time drive the reading)
  bind(el: HTMLVideoElement | null) {
    if (this.el === el) return
    if (this.el) {
      this.el.removeEventListener('seeking', this.onSeeking)
      this.el.removeEventListener('timeupdate', this.onTime)
    }
    this.el = el
    if (el) {
      el.addEventListener('seeking', this.onSeeking)
      el.addEventListener('timeupdate', this.onTime)
    }
  }

  private reset() {
    this.closeStreams()
    for (const q of [this.queues.video, this.queues.audio]) if (q) q.ops = []
    this.queues = {}
    if (this.objectUrl) URL.revokeObjectURL(this.objectUrl)
    this.objectUrl = ''
    this.ms = null
    this.ended = false
  }

  close() {
    if (this.closed) return
    this.send({ t: 'stop' })
    this.closed = true
    this.bind(null)
    this.reset()
    this.worker.terminate()
  }

  private fail(message: string) {
    if (this.closed) return
    if (this.headFail) {
      this.headFail(new Error(message))
      this.headFail = null
      this.headWait = null
      return
    }
    this.onError(message)
  }

  // ---- bytes for the worker ----
  private async readRange(id: number, pos: number, len: number) {
    try {
      const r = await fetch(this.url, { ...this.init, headers: { ...(this.init.headers as Record<string, string> || {}), Range: `bytes=${pos}-${pos + len - 1}` } })
      if (r.status !== 206 && !(r.status === 200 && pos === 0)) throw new Error('TorrServer ответил HTTP ' + r.status + ' на чтение с места')
      let b = new Uint8Array(await r.arrayBuffer())
      if (b.length > len) b = b.slice(0, len)
      this.send({ t: 'bytes', id, buf: b }, [b.buffer])
    } catch (e) {
      this.send({ t: 'bytes', id, error: String((e as Error).message || e) })
    }
  }
  private async openStream(stream: number, pos: number) {
    const st = { stop: new AbortController(), buf: [] as Uint8Array[], ended: false } as { reader?: ReadableStreamDefaultReader<Uint8Array>; stop: AbortController; buf: Uint8Array[]; ended: boolean; wait?: () => void }
    this.streams.set(stream, st)
    try {
      const r = await fetch(this.url, { ...this.init, signal: st.stop.signal, headers: { ...(this.init.headers as Record<string, string> || {}), Range: `bytes=${pos}-` } })
      if (r.status !== 206 && !(r.status === 200 && pos === 0)) throw new Error('TorrServer ответил HTTP ' + r.status + ' на чтение с места')
      st.reader = r.body!.getReader()
    } catch (e) {
      st.ended = true
      if (!st.stop.signal.aborted) this.fail(String((e as Error).message || e))
    }
    st.wait?.()
  }
  private async more(id: number, stream: number) {
    const st = this.streams.get(stream)
    if (!st) return this.send({ t: 'bytes', id, buf: null })
    this.pendingMore.set(stream, id)
    while (!st.reader && !st.ended) await new Promise<void>((r) => { st.wait = r })
    let out: Uint8Array | null = null
    try {
      if (st.reader) {
        const parts: Uint8Array[] = []
        let n = 0
        while (n < 64 * 1024) {
          const { value, done } = await st.reader.read()
          if (done || !value) break
          parts.push(value)
          n += value.length
          if (n >= CHUNK) break
        }
        if (parts.length === 1) out = parts[0]
        else if (parts.length) {
          out = new Uint8Array(n)
          let o = 0
          for (const p of parts) { out.set(p, o); o += p.length }
        }
      }
    } catch (e) {
      if (!st.stop.signal.aborted) this.fail('поток оборвался: ' + String((e as Error).message || e))
    }
    if (this.pendingMore.get(stream) !== id) return // answered already (closed)
    this.pendingMore.delete(stream)
    this.send({ t: 'bytes', id, buf: out }, out ? [out.buffer] : [])
  }
  private closeStreams() {
    for (const [stream, st] of this.streams) {
      st.ended = true
      st.stop.abort()
      st.wait?.()
      const id = this.pendingMore.get(stream)
      if (id !== undefined) {
        this.pendingMore.delete(stream)
        this.send({ t: 'bytes', id, buf: null })
      }
    }
    this.streams.clear()
  }

  // ---- the worker's answers ----
  private message(m: FromWorker) {
    if (this.closed) return
    switch (m.t) {
      case 'head':
        this.head = m.head
        this.headWait?.(m.head)
        this.headWait = null
        this.headFail = null
        return
      case 'read':
        this.readRange(m.id, m.pos, m.len)
        return
      case 'open':
        this.openStream(m.stream, m.pos)
        return
      case 'more':
        this.more(m.id, m.stream)
        return
      case 'close': {
        const st = this.streams.get(m.stream)
        if (st) { st.stop.abort(); this.streams.delete(m.stream) }
        return
      }
      case 'init':
        if (m.gen !== this.gen) return
        this.setup(m.video.codec, m.video.data, m.audio.codec, m.audio.data)
        return
      case 'started':
        if (m.gen !== this.gen || !this.el) return
        // the run starts at a keyframe after the time asked (a file without an index): the video goes there
        if (m.at > this.target + 0.1) this.jump(m.at)
        else if (Math.abs(this.el.currentTime - this.target) > 0.5) this.jump(this.target)
        return
      case 'media':
        if (m.gen !== this.gen) return
        this.asked = false
        if (m.video) this.append('video', m.video)
        for (const a of m.audio) this.append('audio', a)
        if (m.speed) this.onSpeed(m.speed)
        this.check()
        return
      case 'end':
        if (m.gen !== this.gen) return
        this.ended = true
        this.whenIdle(() => {
          if (this.ms && this.ms.readyState === 'open' && this.ended) try { this.ms.endOfStream() } catch { /* updating */ }
        })
        return
      case 'error':
        this.fail(m.message)
        return
    }
  }

  private jump(t: number) {
    if (!this.el) return
    this.ownSeek = true
    this.el.currentTime = t
  }

  private setup(vcodec: string, vinit: Uint8Array, acodec: string, ainit: Uint8Array) {
    const ms = this.ms
    if (!ms || ms.readyState === 'closed') return
    if (!this.queues.video) {
      if (ms.readyState !== 'open') return
      try {
        this.queues.video = this.queue(ms.addSourceBuffer(`video/mp4; codecs="${vcodec}"`))
        this.queues.audio = this.queue(ms.addSourceBuffer(`audio/mp4; codecs="${acodec}"`))
      } catch (e) {
        this.fail('браузер не принял поток: ' + String((e as Error).message || e))
        return
      }
    } else {
      // a new run (a seek out of what is buffered): what was there goes
      for (const q of [this.queues.video!, this.queues.audio!]) this.op(q, () => q.sb.remove(0, Infinity))
    }
    this.op(this.queues.video!, () => this.queues.video!.sb.appendBuffer(vinit as BufferSource))
    this.op(this.queues.audio!, () => this.queues.audio!.sb.appendBuffer(ainit as BufferSource))
  }

  private queue(sb: SourceBuffer): Queue {
    const q: Queue = { sb, ops: [] }
    sb.addEventListener('updateend', () => this.runOps(q))
    sb.addEventListener('error', () => this.fail('браузер не смог разобрать поток'))
    return q
  }
  private op(q: Queue, f: () => void) {
    q.ops.push(f)
    this.runOps(q)
  }
  private runOps(q: Queue) {
    if (this.closed || !this.ms || this.ms.readyState === 'closed') return
    while (!q.sb.updating && q.ops.length) {
      const f = q.ops.shift()!
      try {
        f()
      } catch (e) {
        if ((e as DOMException).name === 'QuotaExceededError') {
          // full: what was played goes, and the same again a moment later
          q.ops.unshift(f)
          const t = this.el ? this.el.currentTime : 0
          if (t > 3) try { q.sb.remove(0, t - 2) } catch { /* updating */ }
          else setTimeout(() => this.runOps(q), 1000)
          return
        }
        if ((e as DOMException).name !== 'InvalidStateError') this.fail(String((e as Error).message || e))
        return
      }
    }
  }
  private whenIdle(f: () => void) {
    const qs = [this.queues.video, this.queues.audio].filter(Boolean) as Queue[]
    const wait = () => {
      if (qs.every((q) => !q.sb.updating && !q.ops.length)) f()
      else setTimeout(wait, 200)
    }
    wait()
  }

  private append(kind: 'video' | 'audio', p: Piece) {
    const q = this.queues[kind]
    if (!q) return
    this.op(q, () => q.sb.appendBuffer(p.data as BufferSource))
  }

  // ahead: seconds buffered past the current time (the lesser of video and audio)
  private ahead(): number {
    if (!this.el) return 0
    const t = this.el.currentTime
    let least = Infinity
    for (const q of [this.queues.video, this.queues.audio]) {
      if (!q) return 0
      let a = 0
      const b = q.sb.buffered
      for (let i = 0; i < b.length; i++) if (t >= b.start(i) - 0.5 && t <= b.end(i)) a = b.end(i) - t
      least = Math.min(least, a)
    }
    return least === Infinity ? 0 : least
  }
  private inBuffer(t: number): boolean {
    for (const q of [this.queues.video, this.queues.audio]) {
      if (!q) return false
      const b = q.sb.buffered
      let ok = false
      for (let i = 0; i < b.length; i++) if (t >= b.start(i) && t < b.end(i) - 0.3) ok = true
      if (!ok) return false
    }
    return true
  }

  // check: more asked when less than AHEAD is buffered; what was played long ago goes
  private check() {
    if (this.closed || this.ended || this.asked) return
    const q = [this.queues.video, this.queues.audio]
    const queued = q.reduce((n, x) => n + (x ? x.ops.length : 0), 0)
    if (this.ahead() < AHEAD && queued < 8) {
      this.asked = true
      this.send({ t: 'pull', gen: this.gen })
    }
  }
  private onTime = () => {
    this.check()
    const t = this.el ? this.el.currentTime : 0
    for (const x of [this.queues.video, this.queues.audio]) {
      if (!x || x.sb.updating || x.ops.length) continue
      const b = x.sb.buffered
      if (b.length && b.start(0) < t - BEHIND - 10) this.op(x, () => x.sb.remove(0, t - BEHIND))
    }
  }
  private onSeeking = () => {
    if (!this.el || this.closed) return
    const t = this.el.currentTime
    if (this.ownSeek) { this.ownSeek = false; return }
    if (this.inBuffer(t)) return
    // the run under way reaches it soon: a little ahead of where it started
    if (t >= this.target && t - this.target < 3 && this.ahead() === 0 && !this.ended) return
    this.gen++
    this.target = t
    this.ended = false
    this.asked = false
    this.closeStreams()
    this.send({ t: 'seek', at: t, gen: this.gen })
  }
}
