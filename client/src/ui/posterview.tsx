// PosterView: a picture full screen (a card's poster, a person's photo) — from the screen's top edge to its bottom
// one, over itself blurred (as behind the rows); OK, a tap or Back closes it. Progressive: a picture shown at once in a size already
// loaded (lo), the size the screen wants (hi) fading in over it once it comes.
import { useEffect, useRef, useState } from 'preact/hooks'
import { img } from '../api'
import { blurFrame } from './blurframe'
import { Modal } from './parts'

export function Progressive({ path, lo, hi, alt = '' }: { path: string; lo: string; hi: string; alt?: string }) {
  const [ready, setReady] = useState(false)
  return (
    <span class="progressive">
      <img src={img(lo, path)} alt={alt} />
      {hi !== lo ? <img class={'progressive__hi' + (ready ? ' progressive__hi--on' : '')} src={img(hi, path)} alt="" onLoad={() => setReady(true)} /> : null}
    </span>
  )
}

// PosterBlur: under the full-screen picture, the same picture as the frame behind the rows is drawn (blurframe.ts:
// blurred and dimmed small), then up to the screen's size once, smoothed; with the rows' shade over it (style.css)
function PosterBlur({ src }: { src: string }) {
  const [on, setOn] = useState(false)
  const ref = useRef<HTMLCanvasElement>(null)
  useEffect(() => {
    let live = true
    const im = new Image()
    im.onload = () => {
      const big = ref.current
      if (!live || !big) return
      const sw = Math.max(1, window.innerWidth), sh = Math.max(1, window.innerHeight)
      const c = blurFrame(im, sw, sh)
      const bx = big.getContext('2d')
      if (!c || !bx) return
      big.width = sw
      big.height = sh
      bx.imageSmoothingEnabled = true
      bx.imageSmoothingQuality = 'high'
      bx.drawImage(c, 0, 0, sw, sh)
      setOn(true)
    }
    im.src = src
    return () => { live = false }
  }, [src])
  return (
    <div class={'posterview__bg' + (on ? ' posterview__bg--on' : '')}>
      <canvas ref={ref} />
    </div>
  )
}

// PosterView: glow — the small size its colours are read from (already loaded); lo — the size shown at once
export function PosterView({ path, glow, lo, hi, alt, onClose }: { path: string; glow: string; lo: string; hi: string; alt?: string; onClose: () => void }) {
  return (
    <Modal bare onClose={onClose}>
      <PosterBlur src={img(glow, path)} />
      <button class="posterview" data-f tabIndex={-1} data-autofocus="" onClick={onClose}>
        <Progressive path={path} lo={lo} hi={hi} alt={alt} />
      </button>
    </Modal>
  )
}
