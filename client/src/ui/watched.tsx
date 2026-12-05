// How far something was watched, shown and changed by hand: the bar under an episode's frame (the card's episodes,
// a release's files) and the window a long press opens (mark it watched, or take it out of the watched).
import { Button, Modal } from './parts'

// WatchBar: the share watched — yellow while started, green once watched through; nothing when not started
export function WatchBar({ part }: { part: number }) {
  if (!(part > 0)) return null
  return <div class="wbar"><i class={part >= 1 ? 'wbar--done' : ''} style={{ width: Math.max(4, Math.min(100, part * 100)) + '%' }} /></div>
}

// Check: a watched one's mark in its picture's top right corner — a poster, an episode's frame, a release's file
export function Check({ small }: { small?: boolean }) {
  return (
    <span class={'wcheck' + (small ? ' wcheck--small' : '')} title="Просмотрено">
      <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M9 16.2 4.8 12l-1.4 1.4L9 19 21 7l-1.4-1.4z" /></svg>
    </span>
  )
}

// MarkMenu: a long press on an episode — watched, or not watched (its progress and resume point gone)
export function MarkMenu({ title, part, onDone, onClear, onClose }: {
  title: string; part: number; onDone?: () => void; onClear: () => void; onClose: () => void
}) {
  return (
    <Modal title={title} onClose={onClose}>
      {onDone && part < 1 ? <Button autofocus icon="✓" onClick={() => { onDone(); onClose() }}>Отметить просмотренной</Button> : null}
      {part > 0 ? <Button autofocus={!onDone || part >= 1} onClick={() => { onClear(); onClose() }}>Удалить из просмотренного</Button> : null}
      {part <= 0 && !onDone ? <div class="muted">Ещё не смотрели</div> : null}
    </Modal>
  )
}

// longPress: a ref callback that hangs the remote's long OK (nav.ts "longpress") on an element once
export function longPress(f: () => void) {
  return (el: HTMLElement | null) => {
    if (!el) return
    const any = el as HTMLElement & { __long?: () => void }
    if (!any.__long) el.addEventListener('longpress', () => any.__long && any.__long())
    any.__long = f // the latest handler (the element is kept across renders)
  }
}
