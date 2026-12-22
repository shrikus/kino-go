// The health the top bar shows (trackers answering, TorrServer reachable), shared: the top bar's dots, the gear's red
// dot on a phone, and Settings (what is wrong and where to fix it). Asked every minute and when Settings changes
// the TorrServer or the trackers (the "kg-health" event).
import { useEffect, useState } from 'preact/hooks'
import { api } from './api'
import { NOT_SET, torr } from './torr'

export type Health = {
  trackers: { ok: number; all: number; down: string[] } | null
  ts: 'ok' | 'bad' | 'none' | null // none: no TorrServer set
  tsError?: string
  rent?: string // no TorrServer set, and one may be rented here: how to, in words
}

// wayOut: what to do without a TorrServer — rent one while that is sold to this user, or install one's own
export const wayOut = () => (state.rent || 'Поставьте свой по инструкции') + ': Настройки → TorrServer'

let state: Health = { trackers: null, ts: null }
const listeners = new Set<() => void>()
let started = false

function load() {
  if (document.hidden) return // a page nobody looks at asks nothing (the next minute or the page shown again does)
  api.trackers().then((all) => {
    const list = all.filter((t) => t.enabled) // the switched-off ones are not counted
    state = { ...state, trackers: { ok: list.filter((t) => t.healthy).length, all: list.length, down: list.filter((t) => !t.healthy).map((t) => t.name) } }
    listeners.forEach((l) => l())
  }, () => {})
  torr.status().then((s) => {
    state = { ...state, ts: !s.error ? 'ok' : s.error === NOT_SET ? 'none' : 'bad', tsError: s.error }
    listeners.forEach((l) => l())
    if (state.ts === 'none') {
      api.rentMe().then((me) => {
        const s = me.sale
        const rent = !s || s.full ? undefined
          : me.until ? 'Аренда закончилась, продлите её или поставьте свой'
          : 'Арендуйте готовый' + (s.try_days ? ' (есть бесплатный тест)' : '') + ' или поставьте свой'
        if (rent === state.rent) return
        state = { ...state, rent }
        listeners.forEach((l) => l())
      }, () => {}) // the module off
    }
  }, () => {
    state = { ...state, ts: 'bad' }
    listeners.forEach((l) => l())
  })
}

export function useHealth(): Health {
  const [, set] = useState(0)
  useEffect(() => {
    const l = () => set((n) => n + 1)
    listeners.add(l)
    if (!started) {
      started = true
      load()
      setInterval(load, 60000)
      window.addEventListener('kg-health', load)
      document.addEventListener('visibilitychange', () => { if (!document.hidden) load() })
    }
    return () => {
      listeners.delete(l)
    }
  }, [])
  return state
}

export const trackersDot = (h: Health) => (!h.trackers ? '' : h.trackers.ok === h.trackers.all ? 'ok' : h.trackers.ok > 0 ? 'warn' : 'bad')
export const tsRed = (h: Health) => h.ts === 'bad' || h.ts === 'none'
// red: something needed is down (the gear shows a dot where the status lines are hidden: a phone)
export const healthRed = (h: Health) => tsRed(h) || trackersDot(h) === 'bad'
