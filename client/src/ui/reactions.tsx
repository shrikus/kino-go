// Reactions on a film's card — CUB's (everybody who uses CUB): the server reads the counts and sends a viewer's own
// reaction (the reactions module: CUB is blocked where many viewers are), with the viewer's own CUB id (kept in their
// settings: the same on all their devices). One reaction a title, as CUB keeps them: it cannot be taken back.
import { useEffect, useState } from 'preact/hooks'
import { api, type Item } from '../api'
import { settings } from '../store'

const kinds = [
  { type: 'fire', icon: '🔥', name: 'Супер' },
  { type: 'nice', icon: '👍', name: 'Неплохо' },
  { type: 'think', icon: '🤔', name: 'Смотрибельно' },
  { type: 'bore', icon: '😴', name: 'Скука' },
  { type: 'shit', icon: '💩', name: 'Плохо' },
]

type State = { cub: Record<string, number>; send: string }

// known: the counts asked already (the last 100 titles, half an hour) — ahead of the card (ahead.ts), or by it. off:
// the server has no reactions
const known = new Map<string, { s: State; at: number }>()
let off = false
const keyOf = (item: Pick<Item, 'type' | 'id'>) => item.type + '_' + item.id
const kept = (key: string) => {
  const k = known.get(key)
  return k && Date.now() - k.at < 30 * 60_000 ? k.s : null
}
export async function askReactions(item: Pick<Item, 'type' | 'id'>): Promise<State | null> {
  const r = await fetch(`/m/reactions/${item.type}/${item.id}`).catch(() => null)
  if (r && r.status === 404) off = true
  const s: State | null = r && r.ok ? await r.json().catch(() => null) : null
  if (s) {
    off = false
    known.delete(keyOf(item))
    known.set(keyOf(item), { s, at: Date.now() })
    if (known.size > 100) known.delete(known.keys().next().value as string)
  }
  return s
}

const short = (n: number) => (n >= 1000 ? (n / 1000).toFixed(n >= 10000 ? 0 : 1).replace('.', ',') + ' тыс.' : String(n))

// cubUid: this user's id for CUB (made once, then kept in their settings)
function cubUid(): string {
  const s = settings.get()
  if (s.cubUid) return s.cubUid
  const abc = 'abcdefghijklmnopqrstuvwxyz0123456789'
  const id = Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) => abc[b % abc.length]).join('')
  settings.set({ cubUid: id })
  return id
}

// remember: what this user sent for a title (the last 1000 titles are kept)
function remember(key: string, type: string) {
  const all = { ...(settings.get().reacted || {}) }
  delete all[key]
  all[key] = type
  const keys = Object.keys(all)
  for (const k of keys.slice(0, Math.max(0, keys.length - 1000))) delete all[k]
  settings.set({ reacted: all })
}

export function Reactions({ item }: { item: Pick<Item, 'type' | 'id'> }) {
  const key = keyOf(item)
  const [s, setS] = useState<State | null>(() => kept(key))
  const [mine, setMine] = useState<string>(() => (settings.get().reacted || {})[key] || '')
  const [sending, setSending] = useState(false)
  const [, again] = useState(0)
  // what an OK did, in words for a moment: sent, already given, CUB silent (a press never does nothing)
  const [note, setNote] = useState('')
  const say = (t: string) => {
    setNote(t)
    window.setTimeout(() => setNote((x) => (x === t ? '' : x)), 3500)
  }
  useEffect(() => {
    setS(kept(key))
    setMine((settings.get().reacted || {})[key] || '')
    let gone = false
    askReactions(item).then((x) => { if (!gone) { if (x) setS(x); else again((n) => n + 1) } })
    return () => { gone = true }
  }, [key])
  // their line's place is held until they come: they pushed the buttons down under the eyes
  if (!s) return off ? null : <div class="reactions reactions--wait"><span class="reaction"><span class="reaction__icon">{kinds[0].icon}</span><span>0</span></span></div>
  const can = !!s.send && !mine && !sending
  const nameOf = (type: string) => (kinds.find((k) => k.type === type) || { name: type }).name
  const send = (type: string) => {
    if (sending) return
    if (!s.send) return say('Гостю реакции недоступны')
    if (mine) return say(`Уже стоит ваша «${nameOf(mine)}» — CUB не даёт её поменять`)
    setSending(true)
    const uid = cubUid()
    api.reactionAdd(item.type, item.id, type, uid)
      .then(() => {
        remember(key, type)
        setMine(type)
        const now = { ...s, cub: { ...s.cub, [type]: (s.cub[type] || 0) + 1 } }
        known.set(key, { s: now, at: Date.now() })
        setS(now)
        say(`Ваша реакция «${nameOf(type)}» отправлена в CUB`)
      })
      .catch(() => say('CUB не ответил — попробуйте позже'))
      .finally(() => setSending(false))
  }
  return (
    <div class="reactions" data-line>
      {kinds.map((k) => {
        const n = s.cub[k.type] || 0
        return (
          <button key={k.type} class={'reaction' + (mine === k.type ? ' reaction--mine' : '')} data-f tabIndex={-1}
            title={k.name + (n ? ' — ' + n : '') + (mine === k.type ? ' · ваша' : can ? ' · нажмите, чтобы поставить' : '')}
            onClick={() => send(k.type)}>
            <span class="reaction__icon">{k.icon}</span>
            {n ? <span class="reaction__n">{short(n)}</span> : null}
          </button>
        )
      })}
      {note ? <span class="reactions__note">{note}</span> : null}
    </div>
  )
}
