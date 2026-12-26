// The TorrServe app on this box (our Android app tells of it): installed, opened, and whether it is what plays here.
import { settings } from './store'

// boxTorrServe: the TorrServe app is installed on this box (our Android app tells)
export function boxTorrServe(): boolean {
  const a = (window as any).AndroidJS
  if (!a || typeof a.torrServe !== 'function' || typeof a.openTorrServe !== 'function') return false
  try {
    return JSON.parse(a.torrServe()).installed >= 0
  } catch {
    return false
  }
}

// openTorrServe: the TorrServe app opened (false: it could not be)
export const openTorrServe = (): boolean => {
  try {
    return !!(window as any).AndroidJS.openTorrServe()
  } catch {
    return false
  }
}

// byTorrServe: this box hands releases to the TorrServe app («Клиент TorrServer: внешний», handoff.ts). It needs no
// TorrServer set in KinoGo, so nothing here says one is missing or silent
export const byTorrServe = (): boolean => settings.get().tsClient === 'app' && boxTorrServe()
