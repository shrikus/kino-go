import Foundation

/// How a release's title is shown (client/src/titles.ts): 1 — as on the tracker, 2 — without the voice-overs, 3 —
/// without what the row shows apart anyway, 4 — the names alone.
@MainActor
enum Titles {
    static let levels = [(1, "Как на трекере"), (2, "Без озвучек"), (3, "Без лишнего"), (4, "Только название")]

    private static var kept: [String: String] = [:]

    static func show(_ r: Release, _ level: Int) -> String {
        let key = "\(level)|" + r.title
        if let s = kept[key] { return s }
        let voices = r.features?.voices ?? []
        var s = r.title
        switch level {
        case 1: break
        case 2: s = withoutVoices(r.title, voices)
        case 3: s = withoutExtras(r.title, voices)
        default: s = r.features?.name.flatMap { $0.isEmpty ? nil : $0 } ?? withoutExtras(r.title, voices)
        }
        if s.isEmpty { s = r.title }
        if kept.count > 2000 { kept = [:] }
        kept[key] = s
        return s
    }

    private static func re(_ p: String, _ i: Bool = false) -> NSRegularExpression { try! NSRegularExpression(pattern: p, options: i ? .caseInsensitive : []) }

    private static let kinds = "(?:dub|mvo|dvo|avo|vo|sub|subs|original)"
    private static let langs = "(?:rus|ukr|eng|kaz|bel|multi)"
    private static let voice = #"(?:\d{1,2}\s*[xх×]\s*)?"# + kinds + #"\b(?:\s+"# + langs + #"\b(?:\s*,\s*"# + langs + #"\b(?:\s*\d+)?)*)?(?:\s*\([^()]*\))?"#
    private static let chain = re(#"(?:^|\s)"# + voice + #"(?:\s*\+\s*"# + voice + #")*(?=\s*(?:\||$|\[|/))"#, true)
    private static let codes = [
        re(#"\|\s*(?:[DPLAO]\d?|Sub)(?:\s*,\s*(?:[DPLAO]\d?|Sub))*\s*(?:\|[^|]*)?(?=\||$)"#),
        re(#"/\s*(?:(?:\d{1,2}\s*[xх×]\s*)?(?:ДБ|ПМ|ЛМ|ПД|ЛД|АП|ПО|ЛО|СТ)(?:\s*\([^()]*\))?\s*,?\s*)+(?=/|$)"#),
        re(#"\|\s*(?:Профессиональн|Любительск|Авторск|Полное дублирование|Дублирован)[^|]*"#, true),
    ]
    private static let square = re(#"\[([^\[\]]*)\]"#), round = re(#"\(([^()]*)\)"#), voiced = re(#"^\[\s*"# + kinds + #"\b"#, true)
    private static let tech = re(#"(?:19|20)\d{2}|web-?dl\w*|web-?rip|bd-?remux|bd-?rip|blu-?ray|uhd|hdtv\w*|hdrip|dvd\w*|remux|\d{3,4}[pi]\b|4k|hevc|h\.?26[45]|x26[45]|avc|av1|xvid|\d+-?bit|hdr\w*|dolby\s*vision|\bdv\b|\bp\d\b|sdr|imax|open\s*matte|hybrid|\d+\s*x\s*\d+"#, true)
    private static let season = re(#"сезон|серии|серия|season|episode|\d+\s*x\s*\d+|из\s*\d+"#, true)
    private static let year = re(#"^(?:19|20)\d{2}$"#), afterYear = re(#"(?:^|[\s(\[/])(?:19|20)\d{2}(?:[\s)\],/]|$)"#), digit = re(#"\d"#)
    private static let format = re(#"(?<![\p{L}\d])(?:"# + [
        "uhd", #"full\s*hd"#, "hd", #"(?:bd|hd|web|dvd|tv|sat)?-?(?:remux|rip|dl)(?:-?rip)?(?:\s*\d{3,4}[pi])?"#, #"blu-?ray(?:\s*disc)?"#, "hdtv(?:rip)?", "web(?:-?dlrip)?", "avc", "mvc",
        #"\d{3,4}[pi]"#, "[48]k", "hevc", #"h\.?26[45]"#, "x26[45]", "av1", "xvid", "divx", #"\d{1,2}-?bit"#, #"hdr(?:10\+?|10plus)?"#, "sdr", "hlg",
        #"dolby\s*vision(?:\s*(?:profile\s*\d|p\d))?"#, #"dv(?:\s*p?\d)?"#, #"p\d"#, #"dolby\s*atmos"#, "atmos", "truehd", #"dts(?:-?hd|-?x|-?ma)?(?:\s*ma)?"#, "e?-?ac-?3",
        #"dd\+?(?:\s*\d\.\d)?"#, "aac", "flac", "lpcm", #"\d\.\d"#, #"open\s*matte"#, "hybrid", "bdrip", "hdrip", "dvdrip",
    ].joined(separator: "|") + #")(?![\p{L}\d])"#, true)
    private static let group = re(#"\|\s*RG\b[^|]*"#, true)
    private static let tidying: [(NSRegularExpression, String)] = [
        (re(#"\s+"#), " "), (re(#"\s*([|/,+])(?:\s*[|,+])+"#), " $1"), (re(#"\s*\|\s*(?=\||$)"#), ""), (re(#"(?:\s*[|/+,])+\s*$"#), ""),
        (re(#"\[\s*,?\s*\]|\(\s*\)"#), ""), (re(#"\s+"#), " "),
    ]
    private static var studios: [String: NSRegularExpression] = [:]

    private static func cut(_ s: String, _ r: NSRegularExpression, _ by: String = "") -> String {
        r.stringByReplacingMatches(in: s, range: NSRange(s.startIndex..., in: s), withTemplate: by)
    }

    private static func has(_ s: String, _ r: NSRegularExpression) -> Bool { r.firstMatch(in: s, range: NSRange(s.startIndex..., in: s)) != nil }

    /// Each match as f makes it of the whole and of the group inside.
    private static func each(_ s: String, _ r: NSRegularExpression, _ f: (String, String) -> String) -> String {
        var out = s
        for m in r.matches(in: s, range: NSRange(s.startIndex..., in: s)).reversed() {
            guard let a = Range(m.range, in: s), let b = Range(m.range(at: 1), in: s), let o = Range(m.range, in: out) else { continue }
            out.replaceSubrange(o, with: f(String(s[a]), String(s[b])))
        }
        return out
    }

    private static func tidy(_ s: String) -> String { tidying.reduce(s) { cut($0, $1.0, $1.1) }.trimmingCharacters(in: .whitespaces) }

    private static func withoutVoices(_ t: String, _ voices: [String]) -> String {
        var s = codes.reduce(t) { cut($0, $1) }
        for v in voices {
            let r = studios[v] ?? re(#"(?<![\p{L}\d])"# + NSRegularExpression.escapedPattern(for: v) + #"(?![\p{L}\d])\s*[,;&]?"#, true)
            studios[v] = r
            s = cut(s, r)
        }
        s = each(s, square) { all, _ in has(all, voiced) && all.contains("+") ? "" : all }
        return tidy(cut(s, chain))
    }

    private static func withoutExtras(_ t: String, _ voices: [String]) -> String {
        var s = withoutVoices(t, voices)
        s = each(s, square) { _, inner in
            let keep = inner.split(separator: ",").map { $0.trimmingCharacters(in: .whitespaces) }.filter { has($0, year) || has($0, season) }
            return keep.isEmpty ? "" : "[" + keep.joined(separator: ", ") + "]"
        }
        s = each(s, round) { all, inner in has(inner, digit) || has(inner, tech) ? all : "" }
        s = cut(s, group)
        // the formats after the year: before it is the name
        let from = afterYear.firstMatch(in: s, range: NSRange(s.startIndex..., in: s)).flatMap { Range($0.range, in: s) }?.upperBound ?? s.startIndex
        var rest = cut(String(s[from...]), format)
        rest = cut(cut(rest, re(#"\(\s*[,/|+]*\s*\)"#)), re(#"^\s*[-–—]+(?=\s)"#))
        return tidy(s[..<from] + rest)
    }
}
