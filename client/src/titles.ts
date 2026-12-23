// How a release's title is shown (Settings → Раздачи → Названия раздач, the user's): the tracker's title as it is,
// or without what is shown apart anyway — the voice-overs (their studios are chips), then also the people, countries,
// genres (the film's card has them) and the formats (quality, source, HDR, codecs: the card's left column, badges and
// track shields), or only the names.

export type TitleLevel = 1 | 2 | 3 | 4

export const titleLevels: { value: TitleLevel; label: string }[] = [
  { value: 1, label: 'Как на трекере' },
  { value: 2, label: 'Без озвучек' },
  { value: 3, label: 'Без лишнего' },
  { value: 4, label: 'Только название' },
]

const kinds = '(?:dub|mvo|dvo|avo|vo|sub|subs|original)'
const langs = '(?:rus|ukr|eng|kaz|bel|multi)'
// one voice-over of a chain: "4x Dub (Bravo Records, RHS)", "Sub (Rus, Eng)", "Original Eng", "Dub Ukr"
const voiceItem = `(?:\\d{1,2}\\s*[xх×]\\s*)?${kinds}\\b(?:\\s+${langs}\\b(?:\\s*,\\s*${langs}\\b(?:\\s*\\d+)?)*)?(?:\\s*\\([^()]*\\))?`
const chain = new RegExp(`(?:^|\\s)${voiceItem}(?:\\s*\\+\\s*${voiceItem})*(?=\\s*(?:\\||$|\\[|\\/))`, 'gi')
// RuTor's codes after a bar ("| D, P, P2, A, L") and the names that follow them ("| Red Head Sound, Jaskier")
const rutorCodes = /\|\s*(?:[DPLAO]\d?|Sub)(?:\s*,\s*(?:[DPLAO]\d?|Sub))*\s*(?:\|[^|]*)?(?=\||$)/g
// Kinozal's codes between slashes: "/ ДБ, 5 х ПМ, ПД, АП, ЛМ, СТ /", "/ ПМ (Lostfilm) /"
const kinozalCodes = /\/\s*(?:(?:\d{1,2}\s*[xх×]\s*)?(?:ДБ|ПМ|ЛМ|ПД|ЛД|АП|ПО|ЛО|СТ)(?:\s*\([^()]*\))?\s*,?\s*)+(?=\/|$)/g
// a translation written out: "| Профессиональный (дублирование): Videofilm Int."
const writtenOut = /\|\s*(?:Профессиональн|Любительск|Авторск|Полное дублирование|Дублирован)[^|]*/gi

const escape = (x: string) => x.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')

// withoutVoices: the title without its voice-overs — chains, codes, written-out kinds, and the studios the release
// list shows as chips (voices: the names the server found in this title)
function withoutVoices(t: string, voices: string[] = []): string {
  let s = t.replace(rutorCodes, '').replace(kinozalCodes, '').replace(writtenOut, '')
  for (const v of voices) {
    // a name with the separator after it ("LostFilm, "), else the name alone
    s = s.replace(new RegExp(`(^|[^\\p{L}\\d])${escape(v)}(?![\\p{L}\\d])\\s*[,;&]?`, 'giu'), '$1')
  }
  // a bracket that is all voice-overs: "[Dub|RHS + MVO + DVO|Кубик в Кубе + VO]"
  s = s.replace(/\[[^\[\]]*\]/g, (b) => (new RegExp(`^\\[\\s*${kinds}\\b`, 'i').test(b) && /\+/.test(b) ? '' : b))
  s = s.replace(chain, '')
  return tidy(s)
}

const techWord = /(?:19|20)\d{2}|web-?dl\w*|web-?rip|bd-?remux|bd-?rip|blu-?ray|uhd|hdtv\w*|hdrip|dvd\w*|remux|\d{3,4}[pi]\b|4k|hevc|h\.?26[45]|x26[45]|avc|av1|xvid|\d+-?bit|hdr\w*|dolby\s*vision|\bdv\b|\bp\d\b|sdr|imax|open\s*matte|hybrid|\d+\s*x\s*\d+/i

const seasonWord = /сезон|серии|серия|season|episode|\d+\s*x\s*\d+|из\s*\d+/i

// a format, as a word of its own: what the card shows apart (resolution, source, HDR, video and audio codecs). The
// character before it is matched too, not looked back at: Safari before 16.4 knows no lookbehind, and one such
// expression stops the whole script
const formatWord = new RegExp('(^|[^\\p{L}\\d])(?:' + [
  'uhd', 'full\\s*hd', 'hd',
  '(?:bd|hd|web|dvd|tv|sat)?-?(?:remux|rip|dl)(?:-?rip)?(?:\\s*\\d{3,4}[pi])?', 'blu-?ray(?:\\s*disc)?', 'hdtv(?:rip)?', 'web(?:-?dlrip)?', 'avc', 'mvc',
  '\\d{3,4}[pi]', '[48]k', 'hevc', 'h\\.?26[45]', 'x26[45]', 'av1', 'xvid', 'divx', '\\d{1,2}-?bit',
  'hdr(?:10\\+?|10plus)?', 'sdr', 'hlg', 'dolby\\s*vision(?:\\s*(?:profile\\s*\\d|p\\d))?', 'dv(?:\\s*p?\\d)?', 'p\\d',
  'dolby\\s*atmos', 'atmos', 'truehd', 'dts(?:-?hd|-?x|-?ma)?(?:\\s*ma)?', 'e?-?ac-?3', 'dd\\+?(?:\\s*\\d\\.\\d)?', 'aac', 'flac', 'lpcm', '\\d\\.\\d',
  'open\\s*matte', 'hybrid', 'bdrip', 'hdrip', 'dvdrip',
].join('|') + ')(?![\\p{L}\\d])', 'giu')

function withoutFormats(s: string): string {
  let out = '', from = 0
  formatWord.lastIndex = 0
  for (let m; (m = formatWord.exec(s)); ) {
    out += s.slice(from, m.index + m[1].length)
    from = formatWord.lastIndex
    // one that ends with a sign ("HDR10+DV"): the sign is what stands before the next
    if (/[^\p{L}\d]$/u.test(m[0])) formatWord.lastIndex--
  }
  return out + s.slice(from)
}

function withoutExtras(t: string, voices: string[] = []): string {
  let s = withoutVoices(t, voices)
  // "[2025, США, криминал, драма, HDR10+, WEB-DL 2160p, 4k]" → "[2025]"; a season stays: "[2025, 1 сезон, 1-8 из 8]"
  s = s.replace(/\[([^\[\]]*)\]/g, (_, inner: string) => {
    const keep = inner.split(',').map((x) => x.trim()).filter((x) => /^(?:19|20)\d{2}$/.test(x) || seasonWord.test(x))
    return keep.length ? '[' + keep.join(', ') + ']' : ''
  })
  // people in brackets before the year: "(Энтони Бирн, Лоуренс Гоф, Гай Ричи)", "(Peter Hoar)"
  s = s.replace(/\(([^()]*)\)/g, (m, inner: string) => (/\d/.test(inner) || techWord.test(inner) ? m : ''))
  // an uploader's group tail: "| RG Зарубежные сериалы"
  s = s.replace(/\|\s*RG\b[^|]*/gi, '')
  // the formats after the year (before it is the name: a film may be called «4K»): "(2026) UHD BDRemux 2160p от
  // TORRNADO | 4K | HDR | Dolby Vision Profile 7" → "(2026) от TORRNADO"
  const y = /(?:^|[\s(\[\/])(?:19|20)\d{2}(?:[\s)\],\/]|$)/.exec(s)
  const at = y ? y.index + y[0].length : 0
  s = s.slice(0, at) + withoutFormats(s.slice(at)).replace(/\(\s*[,/|+]*\s*\)/g, '').replace(/^\s*[-–—]+(?=\s)/, '')
  return tidy(s)
}

function tidy(s: string): string {
  return s.replace(/\s+/g, ' ')
    .replace(/\s*([|/,+])(?:\s*[|,+])+/g, ' $1') // separators left with nothing between them: "| | |" → "|"
    .replace(/\s*\|\s*(?=\||$)/g, '').replace(/(?:\s*[|/+,])+\s*$/, '').replace(/\[\s*[,]?\s*\]|\(\s*\)/g, '')
    .replace(/\s+/g, ' ').trim()
}

// showTitle: a release's title at the user's level (4 — the names the server found, else as at 3); voices — the
// studios shown as chips
export function showTitle(title: string, level: TitleLevel, name?: string, voices?: string[]): string {
  switch (level) {
    case 1:
      return title
    case 2:
      return withoutVoices(title, voices) || title
    case 3:
      return withoutExtras(title, voices) || title
    default:
      return name || withoutExtras(title, voices) || title
  }
}
