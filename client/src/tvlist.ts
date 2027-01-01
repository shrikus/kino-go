// The IPTV playlists here (the account's and this device's), opened on the server: it loads each (once, cached by address) and answers with its
// key; the channels of the device are those of the keys of its switched-on playlists.
import { api, type TvSource } from './api'
import type { TvPlaylist } from './playlists'
import { tv, tvPlaylists } from './store'

// openAll: the server's state of each switched-on playlist of the list (loaded there now if it is not yet). A key
// the server gives anew (the channels' ids start with it) is kept: persist — renamed in this device's own list (and
// in the favourites), never more than that: a list given here may be another device's, or one with everything on
// just to look at it (Settings → ТВ); the caller saves the renames of such a list itself.
export async function openAll(list = tvPlaylists.list(), persist = true): Promise<{ keys: string[]; sources: Record<string, TvSource>; renames: Record<string, string> }> {
  const on = list.filter((p) => p.on)
  const out: Record<string, TvSource> = {}
  await Promise.all(on.map(async (p) => {
    try {
      out[p.id] = await api.tvOpen(p.url, p.epg)
    } catch (e) {
      out[p.id] = { key: p.id, channels: 0, groups: 0, error: String((e as Error).message || e) }
    }
  }))
  const renames: Record<string, string> = {}
  for (const p of on) {
    const s = out[p.id]
    if (s && s.key && s.key !== p.id) {
      renames[p.id] = s.key
      out[s.key] = s
    }
  }
  if (persist && Object.keys(renames).length) {
    const mine = tvPlaylists.list()
    if (mine.some((p) => renames[p.id])) {
      tvPlaylists.set(mine.map((p) => (renames[p.id] ? { ...p, id: renames[p.id] } : p)))
      renameChannels(renames)
    }
  }
  return { keys: on.map((p) => renames[p.id] || p.id), sources: out, renames }
}

// renameChannels: the favourites and the last channel follow their playlist's new key
export function renameChannels(rename: Record<string, string>) {
  const re = (id?: string) => {
    if (!id) return id
    const [pl, ...rest] = id.split('.')
    return rename[pl] ? [rename[pl], ...rest].join('.') : id
  }
  const s = tv.get()
  tv.set({ fav: (s.fav || []).map((id) => re(id)!), last: re(s.last) })
}

// dropCopies: an account's playlist deleted, or kept on this device alone: the user's other devices lose the copies of
// it they had of their own (hidden by it till now: playlists.ts) — else they would show them again
export async function dropCopies(url: string) {
  for (const d of await api.devices(false)) {
    const has = (s?: Record<string, any> | null) => ((s && s.tv_playlists) || []).some((p: TvPlaylist) => p.url === url)
    if (!d.current && has(d.settings)) await api.editDevice(d.id, false, (s) => { s.tv_playlists = s.tv_playlists.filter((p: TvPlaylist) => p.url !== url) })
  }
}

// importLegacy: the playlists the server kept for this user before they became the device's come here once (with
// the favourites and the last channel renamed to the new ids)
export async function importLegacy() {
  if (localStorage.getItem('kg_tv_imported') || tvPlaylists.list().length) return
  let old: { id: string; name?: string; url: string; epg?: string; on: boolean }[] = []
  try {
    old = await api.tvLegacy()
  } catch {
    return
  }
  localStorage.setItem('kg_tv_imported', '1')
  if (!old.length) return
  const list: TvPlaylist[] = []
  const rename: Record<string, string> = {}
  for (const p of old) {
    let key = p.id
    try {
      key = (await api.tvOpen(p.url, p.epg || '')).key
    } catch { /* kept under the old id: the next opening fixes it */ }
    rename[p.id] = key
    list.push({ id: key, name: p.name || 'IPTV', url: p.url, epg: p.epg || '', on: p.on })
  }
  tvPlaylists.set(list)
  renameChannels(rename)
}
