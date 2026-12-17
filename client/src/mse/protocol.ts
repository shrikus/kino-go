// The messages between the page (session.ts) and the remux's worker (worker.ts).

export interface AudioInfo {
  n: number // among the file's audio tracks, in order (as the server's probe numbers them)
  number: number // the Matroska track number
  id: string // Matroska's codec id (A_EAC3, A_TRUEHD…)
  codec: string // its MP4 codec string, '' when MP4 has none for it
  lang: string
  name: string
  channels: number
  rate: number
  default: boolean
  transcode: boolean // this browser can decode it in the worker (WebCodecs or our wasm decoders)
}

export interface HeadInfo {
  duration: number // seconds
  tick: number // nanoseconds a tick
  video: { codec: string; id: string; width: number; height: number; dv: number } | null
  audio: AudioInfo[]
  outputs: string[] // what the worker's AudioEncoder encodes to: 'opus', 'mp4a.40.2'
}

export interface Piece { data: Uint8Array; start: number; end: number; bytes: number }

export type ToWorker =
  | { t: 'head'; size: number }
  | { t: 'start'; audio: number; transcode?: string; at: number; gen: number }
  | { t: 'seek'; at: number; gen: number }
  | { t: 'pull'; gen: number }
  | { t: 'stop' }
  | { t: 'bytes'; id: number; buf?: Uint8Array | null; error?: string }

export type FromWorker =
  | { t: 'head'; head: HeadInfo }
  | { t: 'read'; id: number; pos: number; len: number }
  | { t: 'open'; stream: number; pos: number }
  | { t: 'more'; id: number; stream: number }
  | { t: 'close'; stream: number }
  | { t: 'init'; gen: number; video: { codec: string; data: Uint8Array }; audio: { codec: string; data: Uint8Array } }
  | { t: 'started'; gen: number; at: number }
  | { t: 'media'; gen: number; video?: Piece; audio: Piece[]; speed: number }
  | { t: 'end'; gen: number }
  | { t: 'error'; message: string }
