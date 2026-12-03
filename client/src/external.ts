// External players for a browser (Settings → Плеер → Внешний плеер, this device's): the stream goes to an app by its
// link scheme — on a phone, a tablet or a computer, whatever this one has; or the link is copied. Our Android app has
// its own way (the box's player), so this is for browsers only.

export type External = 'none' | 'copy' | 'infuse' | 'vlc' | 'nplayer' | 'outplayer' | 'android' | 'mx' | 'just' | 'mpv' | 'iina' | 'potplayer'

const ua = navigator.userAgent
const ios = /iPhone|iPad|iPod/.test(ua) || (navigator.platform === 'MacIntel' && navigator.maxTouchPoints > 1)
const isAndroid = /Android/.test(ua)
const mac = !ios && /Macintosh|Mac OS X/.test(ua)
const windows = /Windows/.test(ua)

// externals: the ones that make sense on this device
export function externals(): { value: External; label: string }[] {
  const out: { value: External; label: string }[] = [{ value: 'none', label: 'Нет — встроенный KinoGo' }]
  if (ios) {
    out.push({ value: 'infuse', label: 'Infuse' }, { value: 'vlc', label: 'VLC' }, { value: 'nplayer', label: 'nPlayer' },
      { value: 'outplayer', label: 'Outplayer' })
  } else if (isAndroid) {
    out.push({ value: 'android', label: 'Выбрать приложение (спросит)' }, { value: 'vlc', label: 'VLC' },
      { value: 'mx', label: 'MX Player' }, { value: 'just', label: 'Just Player' }, { value: 'mpv', label: 'mpv' })
  } else if (mac) {
    out.push({ value: 'iina', label: 'IINA' }, { value: 'infuse', label: 'Infuse' }, { value: 'vlc', label: 'VLC (нужен обработчик ссылок vlc://)' })
  } else if (windows) {
    out.push({ value: 'potplayer', label: 'PotPlayer' }, { value: 'vlc', label: 'VLC (нужен обработчик ссылок vlc://)' })
  } else {
    out.push({ value: 'vlc', label: 'VLC (нужен обработчик ссылок vlc://)' })
  }
  out.push({ value: 'copy', label: 'Скопировать ссылку — открыть в любом плеере' })
  return out
}

// externalUrl: the link that opens url in the app ("" — none: copy it instead)
export function externalUrl(kind: External, url: string, title = ''): string {
  const enc = encodeURIComponent(url)
  // Android: an intent — intent://host/path#Intent;scheme=http;…
  const intent = (pkg = '') => {
    const m = /^(https?):\/\/(.*)$/.exec(url)
    if (!m) return url
    return `intent://${m[2]}#Intent;action=android.intent.action.VIEW;scheme=${m[1]};type=video/*;` +
      (pkg ? `package=${pkg};` : '') + (title ? `S.title=${encodeURIComponent(title)};` : '') + 'end'
  }
  switch (kind) {
    case 'infuse': return `infuse://x-callback-url/play?url=${enc}` + (title ? `&filename=${encodeURIComponent(title)}` : '')
    case 'nplayer': return 'nplayer-' + url
    case 'outplayer': return 'outplayer://' + url
    case 'vlc': return ios ? `vlc-x-callback://x-callback-url/stream?url=${enc}` : isAndroid ? intent('org.videolan.vlc') : 'vlc://' + url
    case 'android': return intent()
    case 'mx': return intent('com.mxtech.videoplayer.ad')
    case 'just': return intent('com.brouken.player')
    case 'mpv': return intent('is.xyz.mpv')
    case 'iina': return `iina://weblink?url=${enc}`
    case 'potplayer': return 'potplayer://' + url
  }
  return ''
}

// externalName: the app's name as Settings lists it ("" — none)
export function externalName(kind: External): string {
  return externals().find((x) => x.value === kind)?.label.replace(/ \(.*\)$/, '') || ''
}

// openExternal: hand the stream over (the page stays where it is); false — no app for it ("copy"): the player shows
// the link with a button to copy it (a clipboard write needs the viewer's own tap, not the end of a preload)
export function openExternal(kind: External, url: string, title = ''): boolean {
  const link = externalUrl(kind, url, title)
  if (!link) return false
  window.location.href = link
  return true
}

// copyText: to the clipboard (from a tap); false — the browser did not let it
export async function copyText(text: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(text)
    return true
  } catch {
    return false
  }
}

// openLink: a site outside KinoGo (IMDb, a key's page) — in our Android app the box's browser opens it (a WebView
// would open it in place of KinoGo), elsewhere a new tab
export function openLink(url: string) {
  const a = (window as any).AndroidJS
  if (a && typeof a.openUrl === 'function') a.openUrl(url)
  else window.open(url, '_blank', 'noopener')
}

// canOpenLinks: there is a way to open a site from here (a TV box's app without openUrl has none: show the address)
export const canOpenLinks = () => {
  const a = (window as any).AndroidJS
  return !a || typeof a.openUrl === 'function'
}
