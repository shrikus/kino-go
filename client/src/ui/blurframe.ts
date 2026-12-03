// blurFrame: a picture as the frame behind the rows is drawn (main.tsx Ambient) — blurred and dimmed, small: in the
// screen's proportions (a phone stands upright), 160 px across. Blurred by scaling: the picture drawn into a tiny
// canvas (an eighth), then up into this one smoothed — the same soft picture in every browser (Safari has no canvas
// filter: its frame came out in big squares). Drawn up to the screen by whoever shows it. null — no canvas here.
import { bgDim } from '../platform'

export function blurFrame(im: HTMLImageElement, sw: number, sh: number): HTMLCanvasElement | null {
  const w = 160, h = Math.max(40, Math.min(400, Math.round(160 * sh / sw)))
  const c = document.createElement('canvas')
  c.width = w
  c.height = h
  const cx = c.getContext('2d')
  const t = document.createElement('canvas')
  t.width = Math.max(4, Math.round(w / 8))
  t.height = Math.max(4, Math.round(h / 8))
  const tx = t.getContext('2d')
  if (!cx || !tx) return null
  const k = Math.max(t.width / im.width, t.height / im.height)
  tx.imageSmoothingQuality = 'high'
  tx.drawImage(im, (t.width - im.width * k) / 2, (t.height - im.height * k) / 2, im.width * k, im.height * k)
  cx.imageSmoothingEnabled = true
  cx.imageSmoothingQuality = 'high'
  cx.drawImage(t, 0, 0, w, h)
  dim(cx, w, h)
  return c
}

// dim: a frame behind the rows no brighter than 20% on average — a light one (a sunny Kinopoisk cover) washed the
// titles out; a dark one stays as it is. Black over it in the share that brings the mean luminance down to 20%. A
// picture from another site without CORS cannot be read: a fixed share then, as dark as a bright frame would get
const ambientLuma = 0.2
const ambientPeak = 0.3 // the brightest tenth of the frame at most
// the light theme: the other way — the frame washed with white to a pastel (darkened, under the light shade it came out
// in muddy grey-brown patches): its mean at least 82% light, its darkest tenth at least 70%
const lightLuma = 0.82
const lightFloor = 0.7
function dim(ctx: CanvasRenderingContext2D, w: number, h: number) {
  if (document.documentElement.classList.contains('theme-light')) return lighten(ctx, w, h)
  let a = 0.75
  try {
    // the mean and the brightest tenth (a histogram): a frame dark at its edges and light in its middle has a fair
    // mean and glaring patches — the stricter of the two holds
    const d = ctx.getImageData(0, 0, w, h).data
    const hist = new Uint32Array(256)
    let sum = 0
    for (let i = 0; i < d.length; i += 4) {
      const l = 0.2126 * d[i] + 0.7152 * d[i + 1] + 0.0722 * d[i + 2]
      sum += l
      hist[Math.min(255, Math.round(l))]++
    }
    const n = d.length / 4
    const mean = sum / n / 255
    let seen = 0, p90 = 0
    for (let v = 255; v >= 0; v--) {
      seen += hist[v]
      if (seen >= n * 0.1) { p90 = v / 255; break }
    }
    const k = Math.min(1, mean > 0 ? ambientLuma / mean : 1, p90 > 0 ? ambientPeak / p90 : 1)
    a = 1 - k
  } catch { /* a tainted canvas */ }
  a *= bgDim() // as dark as the viewer set it (Settings → Затемнение фона)
  if (a <= 0) return
  ctx.filter = 'none'
  ctx.fillStyle = `rgba(0,0,0,${a.toFixed(3)})`
  ctx.fillRect(0, 0, w, h)
}

// lighten: dim's light-theme side — white over the frame in the share that brings its mean up to lightLuma and its
// darkest tenth up to lightFloor (the stricter of the two); a picture that cannot be read: a fixed share
function lighten(ctx: CanvasRenderingContext2D, w: number, h: number) {
  let a = 0.8
  try {
    const d = ctx.getImageData(0, 0, w, h).data
    const hist = new Uint32Array(256)
    let sum = 0
    for (let i = 0; i < d.length; i += 4) {
      const l = 0.2126 * d[i] + 0.7152 * d[i + 1] + 0.0722 * d[i + 2]
      sum += l
      hist[Math.min(255, Math.round(l))]++
    }
    const n = d.length / 4
    const mean = sum / n / 255
    let seen = 0, p10 = 0
    for (let v = 0; v <= 255; v++) {
      seen += hist[v]
      if (seen >= n * 0.1) { p10 = v / 255; break }
    }
    // white at a share a: l' = l + a(1 - l)
    const need = (to: number, l: number) => (l >= to ? 0 : (to - l) / (1 - l))
    a = Math.max(need(lightLuma, mean), need(lightFloor, p10))
  } catch { /* a tainted canvas */ }
  a *= bgDim() // the light theme's shade: as strong as the viewer set it
  if (a <= 0) return
  ctx.filter = 'none'
  ctx.fillStyle = `rgba(255,255,255,${a.toFixed(3)})`
  ctx.fillRect(0, 0, w, h)
}

