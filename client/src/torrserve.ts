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

// keyedURL: a rented TorrServer's address with the viewer's key in it (the gate takes it, gate/gate.go keyed): for
// programs that hand their player a link without the login (the TorrServe app)
export const keyedURL = (url: string, password: string): string => url.replace(/\/+$/, '') + '/' + password

// canShare: our app on this box can show TorrServe an address by itself (an older one cannot: it is typed there)
export const canShare = (): boolean => typeof (window as any).AndroidJS?.shareTorrServer === 'function' && boxTorrServe()

// shareTorrServer: TorrServe opened, its search finds this server under the name. The port is told: to an address
// without one TorrServe adds its own, 8090
export function shareTorrServer(name: string, link: string): boolean {
  try {
    const u = new URL(link)
    return !!(window as any).AndroidJS.shareTorrServer(name, u.protocol + '//' + u.hostname + ':' + (u.port || 443) + u.pathname)
  } catch {
    return false
  }
}

// byTorrServe: this box hands releases to the TorrServe app («Клиент TorrServer: внешний», handoff.ts). It needs no
// TorrServer set in KinoGo, so nothing here says one is missing or silent
export const byTorrServe = (): boolean => settings.get().tsClient === 'app' && boxTorrServe()
