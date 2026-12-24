const glowCache = new Map<string, string>()

// glowOf: a picture's two main colours (its upper-left and lower-right parts) as a background, dimmed and a little
// richer; '' when it cannot be read (a mirror without CORS)
export function glowOf(src: string): Promise<string> {
  const kept = glowCache.get(src)
  if (kept !== undefined) return Promise.resolve(kept)
  return new Promise((resolve) => {
    const im = new Image()
    im.crossOrigin = 'anonymous'
    im.onload = () => {
      let out = ''
      try {
        const c = document.createElement('canvas')
        c.width = 8
        c.height = 12
        const x = c.getContext('2d', { willReadFrequently: true })!
        x.drawImage(im, 0, 0, 8, 12)
        const d = x.getImageData(0, 0, 8, 12).data
        const avg = (x0: number, y0: number, x1: number, y1: number) => {
          let r = 0, g = 0, b = 0, n = 0
          for (let y = y0; y < y1; y++) for (let xx = x0; xx < x1; xx++) {
            const i = (y * 8 + xx) * 4
            r += d[i]; g += d[i + 1]; b += d[i + 2]; n++
          }
          return tone(r / n, g / n, b / n)
        }
        const a = avg(0, 0, 5, 6), b = avg(3, 6, 8, 12)
        out = `radial-gradient(ellipse at 12% 0%, ${a}, transparent 70%), radial-gradient(ellipse at 92% 100%, ${b}, transparent 70%)`
      } catch { /* a picture from elsewhere without CORS: no colours */ }
      glowCache.set(src, out)
      resolve(out)
    }
    im.onerror = () => resolve('')
    im.src = src
  })
}

// tone: a colour for the glow — its hue, a little more saturation, dark enough under white text
function tone(r: number, g: number, b: number): string {
  r /= 255; g /= 255; b /= 255
  const max = Math.max(r, g, b), min = Math.min(r, g, b), l = (max + min) / 2
  let h = 0, s = 0
  if (max !== min) {
    const dd = max - min
    s = l > 0.5 ? dd / (2 - max - min) : dd / (max + min)
    h = max === r ? (g - b) / dd + (g < b ? 6 : 0) : max === g ? (b - r) / dd + 2 : (r - g) / dd + 4
    h *= 60
  }
  return `hsla(${Math.round(h)}, ${Math.round(Math.min(70, s * 100 + 10))}%, ${Math.round(Math.min(30, l * 100 * 0.6 + 6))}%, 0.85)`
}

// lumaOf: a loaded picture's mean luminance, 0..1 (null: it cannot be read — another site's without CORS)
export function lumaOf(im: HTMLImageElement): number | null {
  try {
    const c = document.createElement('canvas')
    c.width = 32
    c.height = 18
    const x = c.getContext('2d', { willReadFrequently: true })!
    x.drawImage(im, 0, 0, 32, 18)
    const d = x.getImageData(0, 0, 32, 18).data
    let sum = 0
    for (let i = 0; i < d.length; i += 4) sum += 0.2126 * d[i] + 0.7152 * d[i + 1] + 0.0722 * d[i + 2]
    return sum / (d.length / 4) / 255
  } catch {
    return null
  }
}

// dimTo: a backdrop over the dark page no brighter than luma on average — its opacity lowered so (cheaper on a TV
// box than a filter); one that cannot be read gets a fixed share
export function dimTo(im: HTMLImageElement, luma: number) {
  const src = im.src
  const dim = () => {
    if (im.src !== src) return // another picture meanwhile: its own load dims it
    const l = lumaOf(im)
    im.style.opacity = String(l === null ? 0.4 : l > luma ? Math.max(0.15, luma / l) : 1)
  }
  // unpacked aside first: reading its pixels (and drawing it) unpacked it at once, a TV stood still meanwhile
  if (im.decode) im.decode().then(dim, dim)
  else dim()
}
