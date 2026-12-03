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
  const [s, setS] = useState<State | null>(null)
  const key = item.type + '_' + item.id
  const [mine, setMine] = useState<string>(() => (settings.get().reacted || {})[key] || '')
  const [sending, setSending] = useState(false)
  // what an OK did, in words for a moment: sent, already given, CUB silent (a press never does nothing)
  const [note, setNote] = useState('')
  const say = (t: string) => {
    setNote(t)
    window.setTimeout(() => setNote((x) => (x === t ? '' : x)), 3500)
  }
  useEffect(() => {
    setS(null)
    setMine((settings.get().reacted || {})[key] || '')
    fetch(`/m/reactions/${item.type}/${item.id}`).then((r) => (r.ok ? r.json() : null)).then(setS, () => {})
  }, [key])
  if (!s) return null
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
        setS({ ...s, cub: { ...s.cub, [type]: (s.cub[type] || 0) + 1 } })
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
