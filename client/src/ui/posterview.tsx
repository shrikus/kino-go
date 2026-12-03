// PosterView: a picture full screen (a card's poster, a person's photo) — from the screen's top edge to its bottom
// one, over itself blurred (as behind the rows); OK, a tap or Back closes it. Progressive: a picture shown at once in a size already
// loaded (lo), the size the screen wants (hi) fading in over it once it comes.
import { useEffect, useRef, useState } from 'preact/hooks'
import { img } from '../api'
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

// PosterBlur: under the full-screen picture, the same picture blurred and dimmed across the screen, as behind the
// rows (the small size, already loaded): drawn into a tiny canvas and stretched up smoothed — soft in every browser,
// and cheap on a TV box (no CSS blur over the whole screen)
function PosterBlur({ src }: { src: string }) {
  const [on, setOn] = useState(false)
  const ref = useRef<HTMLCanvasElement>(null)
  useEffect(() => {
    let live = true
    const im = new Image()
    im.onload = () => {
      const c = ref.current
      const x = c && c.getContext('2d')
      if (!live || !c || !x) return
      const w = c.width, h = c.height
      const k = Math.max(w / im.width, h / im.height) // cover: the middle of the poster across the screen
      x.imageSmoothingEnabled = true
      x.imageSmoothingQuality = 'high'
      x.drawImage(im, (w - im.width * k) / 2, (h - im.height * k) / 2, im.width * k, im.height * k)
      setOn(true)
    }
    im.src = src
    return () => { live = false }
  }, [src])
  return (
    <div class={'posterview__bg' + (on ? ' posterview__bg--on' : '')}>
      <canvas ref={ref} width={24} height={14} />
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
