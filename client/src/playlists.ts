// The IPTV playlists of this device and of the user's account, as one list (store.ts tvPlaylists). One of the account's
// (all) is on all the user's devices. A device's own copy of the same address stays where it is, unseen: others who watch
// on the device have it from there.
export interface TvPlaylist {
  id: string // the server's key for the address
  name: string
  url: string
  epg: string
  on: boolean
  all?: boolean // the account's: on every device of the user
}

const addresses = (l: TvPlaylist[]) => new Set(l.map((p) => p.url))

export function joined(account: TvPlaylist[], device: TvPlaylist[]): TvPlaylist[] {
  const has = addresses(account)
  return [...account.map((p) => ({ ...p, all: true })), ...device.filter((p) => !has.has(p.url))]
}

// parted: the list as changed, back in its two parts. was — the parts before: a copy the account's playlist hid goes
// with it when that one is deleted, and is not there twice when it becomes this device's alone
export function parted(list: TvPlaylist[], was: { account: TvPlaylist[]; device: TvPlaylist[] }): { account: TvPlaylist[]; device: TvPlaylist[] } {
  const strip = ({ all, ...p }: TvPlaylist): TvPlaylist => p
  const account = list.filter((p) => p.all).map(strip)
  const had = addresses(was.account), has = addresses(account)
  return { account, device: [...list.filter((p) => !p.all).map(strip), ...was.device.filter((p) => had.has(p.url) && has.has(p.url))] }
}

// samePlaylist: the same one of the list, which may have been read anew meanwhile
export const samePlaylist = (a: TvPlaylist, b: TvPlaylist) => a.url === b.url && (a.epg || '') === (b.epg || '') && !a.all === !b.all
