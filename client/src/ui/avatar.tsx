// Users' pictures, drawn here from "avataaars:seed" (the server keeps only that) with DiceBear's Avataaars
// (THIRD-PARTY.md). A user without one gets a picture from their name.
import { useEffect, useMemo, useState } from 'preact/hooks'
import { Button, Modal } from './parts'

// the drawing (DiceBear, ~130 KB) loads only when a picture is first shown
let drawer: Promise<typeof import('./avatar-draw')> | null = null
const draw = () => (drawer ??= import('./avatar-draw'))
let drawn: ((spec: string | undefined, name: string) => string) | null = null

export function Avatar({ spec, name, size = 3 }: { spec?: string; name: string; size?: number }) {
  const [src, setSrc] = useState(() => (drawn ? drawn(spec, name) : ''))
  useEffect(() => {
    let alive = true
    draw().then((m) => {
      drawn = m.avatarURI
      if (alive) setSrc(m.avatarURI(spec, name))
    })
    return () => { alive = false }
  }, [spec, name])
  const box = { width: size + 'rem', height: size + 'rem' }
  return src ? <img class="avatar" src={src} alt="" style={box} /> : <span class="avatar avatar--blank" style={box} />
}

const seed = () => Math.random().toString(36).slice(2, 10)

// AvatarPicker: twenty pictures; "Другие" draws new ones
export function AvatarPicker({ title, current, name, onPick, onClose }: {
  title: string; current?: string; name: string; onPick: (spec: string) => void; onClose: () => void
}) {
  const [round, setRound] = useState(0)
  const options = useMemo(() => Array.from({ length: 20 }, () => 'avataaars:' + seed()), [round])
  return (
    <Modal title={title} onClose={onClose}>
      <div class="avatar-grid">
        {current ? (
          <button class="avatar-pick avatar-pick--current" data-f data-autofocus tabIndex={-1} onClick={onClose} title="Оставить">
            <Avatar spec={current} name={name} size={4} />
          </button>
        ) : null}
        {options.map((o, i) => (
          <button key={o} class="avatar-pick" data-f data-autofocus={!current && i === 0 ? true : undefined} tabIndex={-1} onClick={() => onPick(o)}>
            <Avatar spec={o} name={name} size={4} />
          </button>
        ))}
      </div>
      <div class="settings__buttons">
        <Button onClick={() => setRound(round + 1)}>Другие</Button>
        <Button onClick={onClose}>Отмена</Button>
      </div>
    </Modal>
  )
}

// WhoWatches: "Кто смотрит?" — the users to switch to, by their pictures; "Другой…" asks for a name and a password
export function WhoWatches({ names, avatars, current, other, onPick, onOther, onClose }: {
  names: string[]; avatars: Record<string, string>; current: string; other: boolean
  onPick: (name: string) => void; onOther: () => void; onClose: () => void
}) {
  return (
    <Modal title="Кто смотрит?" onClose={onClose}>
      <div class="who-grid">
        {names.map((n, i) => (
          <button key={n} class={'who-tile' + (n === current ? ' who-tile--current' : '')} data-f data-autofocus={i === 0 || undefined}
            tabIndex={-1} onClick={() => (n === current ? onClose() : onPick(n))}>
            <Avatar spec={avatars[n]} name={n} size={5} />
            <span class="who-tile__name">{n === 'guest' ? 'Гость' : n}</span>
          </button>
        ))}
        {other ? (
          <button class="who-tile" data-f tabIndex={-1} onClick={onOther}>
            <span class="who-tile__plus">+</span>
            <span class="who-tile__name">Другой…</span>
          </button>
        ) : null}
      </div>
    </Modal>
  )
}
