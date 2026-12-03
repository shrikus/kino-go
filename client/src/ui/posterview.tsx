// PosterView: a picture full screen (a card's poster, a person's photo) — from the screen's top edge to its bottom
// one, over its own colours; OK, a tap or Back closes it. Progressive: a picture shown at once in a size already
// loaded (lo), the size the screen wants (hi) fading in over it once it comes.
import { useEffect, useState } from 'preact/hooks'
import { img } from '../api'
import { glowOf } from '../glow'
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

// PosterGlow: under the full-screen picture, its own colours (read from the small one, already loaded)
function PosterGlow({ src }: { src: string }) {
  const [bg, setBg] = useState('')
  useEffect(() => {
    let live = true
    glowOf(src).then((g) => live && setBg(g))
    return () => { live = false }
  }, [src])
  return <div class={'posterview__bg' + (bg ? ' posterview__bg--on' : '')} style={bg ? { backgroundImage: bg } : undefined} />
}

// PosterView: glow — the small size its colours are read from (already loaded); lo — the size shown at once
export function PosterView({ path, glow, lo, hi, alt, onClose }: { path: string; glow: string; lo: string; hi: string; alt?: string; onClose: () => void }) {
  return (
    <Modal bare onClose={onClose}>
      <PosterGlow src={img(glow, path)} />
      <button class="posterview" data-f tabIndex={-1} data-autofocus="" onClick={onClose}>
        <Progressive path={path} lo={lo} hi={hi} alt={alt} />
      </button>
    </Modal>
  )
}
