import Foundation

/// A title's id: TMDB's number, or another catalog's with its prefix ("kp-123": Kinopoisk).
enum ItemID: Hashable, Codable, CustomStringConvertible {
    case number(Int)
    case text(String)

    init(from decoder: Decoder) throws {
        let c = try decoder.singleValueContainer()
        if let n = try? c.decode(Int.self) { self = .number(n) } else { self = .text(try c.decode(String.self)) }
    }

    func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        switch self {
        case .number(let n): try c.encode(n)
        case .text(let s): try c.encode(s)
        }
    }

    init?(any: Any?) {
        if let n = any as? Int { self = .number(n) } else if let s = any as? String { self = .text(s) } else { return nil }
    }

    var any: Any {
        switch self {
        case .number(let n): return n
        case .text(let s): return s
        }
    }

    var description: String {
        switch self {
        case .number(let n): return String(n)
        case .text(let s): return s
        }
    }

    /// Kinopoisk's number of a "kp-…" id.
    var kp: String? {
        if case .text(let s) = self, s.hasPrefix("kp-") { return String(s.dropFirst(3)) }
        return nil
    }
}

struct Item: Codable, Hashable {
    var id: ItemID
    var type: String
    var title: String
    var original: String?
    var year: String?
    var poster: String?
    var backdrop: String?
    var rating: Double?
    var role: String? // a filmography's: whom they played, what they did there

    var isSeries: Bool { type == "tv" }
    /// A title of the catalog, not a torrent opened by itself: only those have a history.
    var known: Bool { id != .number(0) }
    var key: String { type + ":" + id.description }

    /// As the user's documents keep it (client/src/store.ts strip).
    var dict: [String: Any] {
        var d: [String: Any] = ["id": id.any, "type": type, "title": title]
        d["original"] = original
        d["year"] = year
        d["poster"] = poster
        d["backdrop"] = backdrop
        d["rating"] = rating
        return d
    }

    init(id: ItemID, type: String, title: String, original: String? = nil, year: String? = nil, poster: String? = nil,
         backdrop: String? = nil, rating: Double? = nil, role: String? = nil) {
        self.id = id
        self.type = type
        self.title = title
        self.original = original
        self.year = year
        self.poster = poster
        self.backdrop = backdrop
        self.rating = rating
        self.role = role
    }

    init?(dict: [String: Any]?) {
        guard let d = dict, let id = ItemID(any: d["id"]), let type = d["type"] as? String else { return nil }
        self.init(id: id, type: type, title: d["title"] as? String ?? "", original: d["original"] as? String, year: d["year"] as? String,
                  poster: d["poster"] as? String, backdrop: d["backdrop"] as? String, rating: d["rating"] as? Double)
    }
}

struct Row: Decodable, Identifiable {
    var id: String
    var title: String
    var items: [Item]
    var more: Bool?
    var photo: String? // a person's row: theirs, before the name
    var wide: Bool? // frames, not posters
}

struct HomePage: Decodable {
    var rows: [Row]
    var more: Bool
}

struct ItemsPage: Decodable {
    var items: [Item]
    var more: Bool
    var pages: Int?
}

struct SeasonInfo: Decodable, Hashable {
    var n: Int
    var name: String
    var episodes: Int
    var year: String?
}

struct Card: Decodable {
    var id: ItemID
    var type: String
    var title: String
    var original: String?
    var year: String?
    var poster: String?
    var backdrop: String?
    var rating: Double?
    var overview: String?
    var tagline: String?
    var genres: [String]?
    var countries: [String]?
    var runtime: Int?
    var imdb: String?
    var seasons: [SeasonInfo]?
    var cast: [String]?
    var directors: [String]?
    var related: [Item]?
    var actors: [Cast]?
    var makers: [Cast]?
    var kp: KPInfo?
    var logo: String?
    var votes: Int?
    var shots: [String]?
    var more: Bool? // the base's card: TMDB's brings the rest

    /// What the base's card lacks, from TMDB's (client/src/api.ts fillCard).
    mutating func fill(_ t: Card) {
        related = t.related
        more = false
        if (logo ?? "").isEmpty { logo = t.logo }
        if (runtime ?? 0) == 0 { runtime = t.runtime }
        if (backdrop ?? "").isEmpty { backdrop = t.backdrop }
        if (poster ?? "").isEmpty { poster = t.poster }
        if (overview ?? "").isEmpty { overview = t.overview }
        if (actors ?? []).isEmpty, (makers ?? []).isEmpty {
            actors = t.actors
            makers = t.makers
        }
    }

    var item: Item {
        Item(id: id, type: type, title: title, original: original, year: year, poster: poster, backdrop: backdrop, rating: rating)
    }
}

struct Cast: Decodable, Hashable {
    var id: Int?
    var kp: String?
    var name: String
    var photo: String?
    var role: String?
}

/// Kinopoisk's part of a card.
struct KPInfo: Decodable {
    struct Still: Decodable, Hashable {
        var small: String
        var big: String
    }

    struct Money: Decodable {
        var amount: Double
        var currency: String?

        var text: String {
            guard amount > 0 else { return "" }
            let sign = ["USD": "$", "EUR": "€", "RUB": "₽", "GBP": "£", "JPY": "¥", "CNY": "¥", "INR": "₹", "KRW": "₩"][currency ?? ""] ?? currency ?? ""
            let n = amount >= 1e9 ? Say.short(amount / 1e9) + " млрд" : amount >= 1e6 ? "\(Int((amount / 1e6).rounded())) млн"
                : amount.formatted(.number.precision(.fractionLength(0)).locale(Locale(identifier: "ru_RU")))
            return sign.isEmpty ? n : n + " " + sign
        }
    }

    struct Premieres: Decodable {
        var world: String?
        var ru: String?
        var digital: String?
        var dvd: String?
        var bluray: String?
    }

    struct Award: Decodable, Hashable {
        var name: String
        var nomination: String?
        var year: Int?
        var win: Bool?
        var people: [String]?
    }

    struct Relation: Decodable {
        var item: Item
        var rel: String?

        init(from d: Decoder) throws {
            item = try Item(from: d)
            rel = try d.container(keyedBy: K.self).decodeIfPresent(String.self, forKey: .rel)
        }

        private enum K: String, CodingKey { case rel }
    }

    struct Staff: Decodable {
        var id: String
        var name: String
        var photo: String?
        var job: String
        var role: String?
    }

    struct Firm: Decodable { var name: String }

    var age: Int?
    var mpaa: String?
    var imax: Bool?
    var three_d: Bool?
    var year_end: Int?
    var critics: Double?
    var critics_votes: Int?
    var good: Double?
    var good_votes: Int?
    var reviews: Int?
    var gross_us: Money?
    var relations: [Relation]?
    var staff: [Staff]?
    var distributors: [Firm]?
    var stills: [Still]?
    var budget: Money?
    var gross_world: Money?
    var gross_ru: Money?
    var premieres: Premieres?
    var awards: [Award]?
}

struct Ratings: Decodable {
    var kp: Double?
    var kp_votes: Int?
    var kp_id: Int?
    var imdb: Double?
    var imdb_votes: Int?
    var rt: Double?
    var rt_fresh: Bool?
    var rt_audience: Double?
    var mc: Double?
    var letterboxd: Double?
}

struct Fact: Decodable, Hashable {
    var text: String
    var blooper: Bool?
    var spoiler: Bool?
}

struct Person: Decodable, Hashable {
    var id: Int
    var name: String
    var photo: String?
    var known: String?
}

struct PersonPage: Decodable {
    var name: String
    var original: String?
    var photo: String?
    var bio: String?
    var born: String?
    var died: String?
    var place: String?
    var gender: Int?
    var rows: [Row]?
    var roles: [Row]?
}

/// A Kinopoisk person (a card TMDB does not know).
struct KPPerson: Decodable {
    struct Spouse: Decodable {
        var name: String?
        var children: Int?
        var divorced: Bool?
        var reason: String?
    }

    struct Film: Decodable {
        var kp: Int
        var ru: String?
        var en: String?
        var year: Int?
        var rating: Double?
        var poster: String?
        var type: String?
        var tmdb: Int?
        var job: String?
        var role: String?
    }

    var kp: Int?
    var ru: String?
    var en: String?
    var photo: String?
    var birthday: String?
    var birth_place: String?
    var sex: String?
    var death: String?
    var death_place: String?
    var growth: Int?
    var profession: String?
    var spouses: [Spouse]?
    var facts: [String]?
    var films: [Film]?

    private static let jobs = ["ACTOR": "Актёр", "DIRECTOR": "Режиссёр", "WRITER": "Сценарист", "PRODUCER": "Продюсер", "OPERATOR": "Оператор", "COMPOSER": "Композитор",
                               "DESIGN": "Художник", "EDITOR": "Монтажёр", "VOICE_MALE": "Озвучка", "VOICE_FEMALE": "Озвучка", "VOICE_DIRECTOR": "Режиссёр дубляжа",
                               "TRANSLATOR": "Переводчик", "HIMSELF": "Играет себя", "HERSELF": "Играет себя", "HRONO_TITR_MALE": "В хронике", "HRONO_TITR_FEMALE": "В хронике"]

    /// What TMDB does not say of a person (client/src/screens/lists.tsx kpLine).
    var lines: [String] {
        var out: [String] = []
        if let p = profession, !p.isEmpty { out.append(p) }
        if let g = growth, g > 0 { out.append("Рост " + String(format: "%.2f", Double(g) / 100).replacingOccurrences(of: ".", with: ",") + " м") }
        let l = (spouses ?? []).filter { !($0.name ?? "").isEmpty }.map { s in
            let why = (s.reason ?? "").trimmingCharacters(in: CharacterSet(charactersIn: "() "))
            let n = s.children ?? 0
            return s.name! + (s.divorced == true ? " (\(why.isEmpty ? "развод" : why))" : "") + (n > 0 ? ", \(n) " + Say.plural(n, "ребёнок", "ребёнка", "детей") : "")
        }
        if !l.isEmpty { out.append((l.count > 1 ? "Супруги" : sex == "FEMALE" ? "Супруг" : "Супруга") + ": " + l.joined(separator: "; ")) }
        return out
    }

    var page: PersonPage {
        var order: [String] = [], by: [String: [Item]] = [:]
        for f in films ?? [] {
            guard let title = [f.ru, f.en].compactMap({ $0 }).first(where: { !$0.isEmpty }) else { continue }
            let job = Self.jobs[f.job ?? ""] ?? ((f.job ?? "").isEmpty ? "Другое" : f.job!)
            let i = Item(id: (f.tmdb ?? 0) > 0 && f.type != nil ? .number(f.tmdb!) : .text("kp-\(f.kp)"), type: f.type ?? "movie", title: title, original: f.en == title ? nil : f.en,
                         year: (f.year ?? 0) > 0 ? String(f.year!) : nil, poster: f.poster?.hasPrefix("/") == true ? f.poster : "/m/ratings/kp/poster/\(f.kp)", rating: f.rating, role: f.role)
            if by[job] == nil { order.append(job) }
            if by[job]?.contains(where: { $0.key == i.key }) != true { by[job, default: []].append(i) }
        }
        let roles = order.map { j in Row(id: j, title: j, items: by[j]!.sorted { Int($0.year ?? "") ?? 0 > Int($1.year ?? "") ?? 0 }) }
        return PersonPage(name: ru ?? en ?? "", original: ru == nil || en == ru ? nil : en, photo: kp.map { "/m/ratings/kp/staff/\($0)" } ?? photo, born: birthday, died: death,
                          place: birth_place, gender: sex == nil ? nil : sex == "FEMALE" ? 1 : 2, rows: [], roles: roles)
    }
}

struct Genre: Decodable, Hashable {
    var id: String
    var title: String
    var backdrop: String?
}

struct Channel: Decodable, Hashable {
    var id: String
    var name: String
    var logo: String?
    var group: String
}

struct Programme: Decodable, Hashable {
    var start: Double
    var stop: Double
    var title: String
    var desc: String?

    var part: Double { min(1, max(0, (Date().timeIntervalSince1970 - start) / max(1, stop - start))) }
    var hours: String { Day.clock(start) + "–" + Day.clock(stop) }
}

struct Station: Decodable, Hashable {
    var id: String
    var title: String
    var tooltip: String?
    var genres: [String]?
    var logo: String?
    var stream: String
}

struct Track: Decodable, Hashable {
    var n: Int
    var lang: String?
    var title: String?
    var voice: String?
    var codec: String?
    var channels: Int?
    var profile: String?
    var forced: Bool?
    var kbps: Int?

    /// «RUS · Jaskier», «DD+ 5.1»
    var said: (what: String, how: String) {
        let l = (lang ?? "").uppercased()
        var name = l == "ENG" && (voice ?? "").isEmpty ? "" : (voice ?? title ?? "").trimmingCharacters(in: .whitespaces)
        if name.count > 24 { name = name.prefix(23) + "…" }
        let names = ["eac3": "DD+", "ac3": "AC3", "truehd": "TrueHD", "dts": "DTS", "aac": "AAC", "flac": "FLAC", "opus": "Opus", "mp3": "MP3"]
        var c = names[codec ?? ""] ?? (codec ?? "").uppercased()
        if let p = profile {
            if p.contains("DTS-HD") || p.contains("DTS:X") { c = p } else if p.lowercased().contains("atmos") { c += " Atmos" }
        }
        let ch = [1: "1.0", 2: "2.0", 6: "5.1", 8: "7.1"][channels ?? 0] ?? ""
        return ([l, name].filter { !$0.isEmpty }.joined(separator: " · "), [c, ch].filter { !$0.isEmpty }.joined(separator: " "))
    }

    var rate: String {
        guard let k = kbps, k > 0 else { return "" }
        return k >= 1000 ? String(format: "%.1f Мбит", Double(k) / 1000).replacingOccurrences(of: ".", with: ",") : "\(k) кбит"
    }
}

/// A release's real tracks, read from its file by somebody's TorrServer.
struct Probe: Decodable, Hashable {
    var hash: String
    var duration: Double?
    var video: String?
    var audio: [Track]?
    var subs: [Track]?
    var videos: Int?
    var seasons: [Int]?
    var episodes: [Int]?
    var ep_count: Int?
}

struct Probes: Decodable {
    var hash: [String: Probe]?
    var ref: [String: Probe]?
}

struct Episode: Decodable, Hashable {
    var n: Int
    var name: String
    var overview: String?
    var still: String?
    var date: String?
    var runtime: Int?

    /// Not on air yet: nothing to look for.
    var ahead: Bool { !(date ?? "").isEmpty && date! > Day.today }
}

struct SeasonPage: Decodable {
    var episodes: [Episode]
}

struct FoundTitle: Decodable {
    struct IDs: Decodable {
        var tmdb: Int?
        var kp: Int?
    }

    var kind: String
    var ru: String?
    var en: String?
    var orig: String?
    var year: Int?
    var poster: String?
    var rating: Double?
    var ids: IDs

    var item: Item? {
        let id: ItemID
        if let t = ids.tmdb, t > 0 { id = .number(t) } else if let k = ids.kp, k > 0 { id = .text("kp-\(k)") } else { return nil }
        let names = [ru, en, orig].compactMap { $0 }.filter { !$0.isEmpty }
        return Item(id: id, type: kind, title: names.first ?? "", original: orig, year: (year ?? 0) > 0 ? String(year!) : nil, poster: poster, rating: rating)
    }
}

struct Features: Codable, Hashable {
    var res: Int?
    var hdr: String?
    var source: String?
    var voice: String?
    var seasons: [Int]?
    var episodes: [Int]?
    var name: String?
    var voices: [String]?
    var editions: [String]?
    var threeD: String?
    var ep_total: Int?

    private enum CodingKeys: String, CodingKey {
        case res, hdr, source, voice, seasons, episodes, name, voices, editions, ep_total
        case threeD = "3d"
    }
}

struct Release: Decodable, Hashable, Identifiable {
    var source: String
    var title: String
    var link: String
    var magnet: String?
    var hash: String?
    var ref: String
    var size: Int64?
    var seeders: Int?
    var leechers: Int?
    var date: String?
    var score: Double?
    var badges: [String]?
    var features: Features?
    var freeleech: String?
    var match: Match?

    struct Match: Codable, Hashable {
        var ok: Bool?
        var reason: String?
    }

    var id: String { ref }

    /// A release the history keeps: enough to start it again.
    init?(stored d: [String: Any]?) {
        guard let d, let source = d["source"] as? String else { return nil }
        self.source = source
        title = d["title"] as? String ?? ""
        link = d["link"] as? String ?? ""
        magnet = d["magnet"] as? String
        ref = source + "|" + link
        badges = d["badges"] as? [String]
        features = Features(seasons: d["seasons"] as? [Int], episodes: d["episodes"] as? [Int])
        if link.isEmpty && (magnet ?? "").isEmpty { return nil }
    }

    /// A torrent known by its hash alone.
    init(hash: String, title: String) {
        source = ""
        self.title = title
        link = ""
        magnet = "magnet:?xt=urn:btih:" + hash
        self.hash = hash
        ref = "|" + hash
    }

    /// The same torrent on another tracker (client/src/screens/watch.tsx sameCopy).
    func same(_ b: Release) -> Bool {
        if let x = hash, let y = b.hash, !x.isEmpty, !y.isEmpty { return x.lowercased() == y.lowercased() }
        guard source != b.source, let x = size, let y = b.size, x > 0, y > 0, abs(Double(x - y)) <= Double(max(x, y)) * 0.002 else { return false }
        let f = features, g = b.features
        return f?.res == g?.res && f?.seasons == g?.seasons && f?.episodes == g?.episodes && f?.source == g?.source && f?.hdr == g?.hdr
    }

    var tracker: String { Self.tracker(source) }

    static func tracker(_ id: String) -> String {
        ["rutracker": "RuTracker", "kinozal": "Kinozal", "rutor": "RuTor", "noname-club": "NNM", "tapochek": "Tapochek", "teamhd": "TeamHD",
         "lostfilm": "LostFilm", "megapeer": "MegaPeer", "bitru": "Bitru", "selezen": "SeleZen", "torrentby": "torrent.by", "ultradox": "UltraDox"][id] ?? id
    }

    var stored: [String: Any] {
        var d: [String: Any] = ["source": source, "title": title, "link": link, "badges": badges ?? []]
        d["magnet"] = magnet
        d["seasons"] = features?.seasons
        d["episodes"] = features?.episodes
        return d
    }

    /// Whether it holds an episode, by what its title says (nothing said: maybe).
    func holds(season: Int, episode: Int) -> Bool {
        if let s = features?.seasons, s.count == 2, s[1] > 0, season < s[0] || season > s[1] { return false }
        if let e = features?.episodes, e.count == 2, e[1] > 0, episode < e[0] || episode > e[1] { return false }
        return true
    }
}

struct SourceState: Decodable {
    var id: String
    var results: Int?
    var error: String?
}

struct WatchPart: Decodable {
    var items: [Release]?
    var sources: [SourceState]?
    var found: Int?
    var took_ms: Double?
    var done: Bool?
}

struct TorrentFile: Codable, Hashable, Identifiable {
    var id: Int
    var name: String
    var path: String
    var size: Int64
    var video: Bool
    var season: Int?
    var episode: Int?
}

struct Picked: Decodable {
    var files: [TorrentFile]
    var file: Int
}

struct Markers: Decodable {
    var intro: [Double]?
    var recap: [Double]?
    var credits: [Double]?
}

struct NextEpisode: Codable {
    var date: String?
    var s: Int?
    var e: Int?
    var name: String?
    var ended: Bool?
}

struct AuthState: Decodable {
    struct User: Decodable {
        var name: String
        var guest: Bool?
        var kids: Bool?
        var admin: Bool?
        var avatar: String?
        var kids_device: Bool? // the device is a children's one
        var age: Int?
        var no_pass: Bool? // came by Telegram, never had a password
    }

    var setup: Bool?
    var setup_allowed: Bool? // from here: the home network
    var authed: Bool
    var guest: Bool?
    var signup: Bool? // anybody may make an account
    var user: User?
    var accounts: [String]?
    var avatars: [String: String]? // the pictures of the accounts
    var lan: Bool? // at home
    var lan_trusted: Bool?
    var lan_foreign_host: Bool?
    var host: String?
    var hosts: [String]?
    var pin: Bool?
}

struct PairCode: Decodable {
    var code: String
    var token: String
    var expires: Double
}

enum Day {
    private static let format: DateFormatter = {
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_US_POSIX")
        f.dateFormat = "yyyy-MM-dd"
        return f
    }()

    static var today: String { iso(Date()) }
    static func iso(_ d: Date) -> String { format.string(from: d) }

    static func clock(_ unix: Double) -> String {
        let f = DateFormatter()
        f.dateFormat = "HH:mm"
        return f.string(from: Date(timeIntervalSince1970: unix))
    }

    static func full(_ day: String) -> String {
        guard let d = format.date(from: String(day.prefix(10))) else { return day }
        let f = DateFormatter()
        f.locale = Locale(identifier: "ru_RU")
        f.dateFormat = "d MMMM yyyy"
        return f.string(from: d)
    }

    /// "2026-12-26" as «26.12.2026»
    static func plain(_ day: String?) -> String { (day ?? "").prefix(10).split(separator: "-").reversed().joined(separator: ".") }

    /// "2026-12-26" as «26 декабря», with the year when it is another one
    static func long(_ day: String) -> String { day.prefix(4) == today.prefix(4) || (format.date(from: day)?.timeIntervalSinceNow ?? 1e9) < 120 * 86400 ? String(full(day).dropLast(5)) : full(day) }

    /// "2026-12-26" as «26 дек»
    static func short(_ day: String?) -> String {
        guard let day, let d = format.date(from: String(day.prefix(10))) else { return "" }
        let f = DateFormatter()
        f.locale = Locale(identifier: "ru_RU")
        f.dateFormat = "d MMM"
        return f.string(from: d).replacingOccurrences(of: ".", with: "")
    }
}

enum Say {
    /// «1,0», «63»
    static func short(_ v: Double) -> String { v.formatted(.number.precision(.fractionLength(0...1)).locale(Locale(identifier: "ru_RU"))) }

    /// «870 тыс.»
    static func count(_ n: Int) -> String {
        if n >= 1_000_000 { return String(format: "%.1f млн", Double(n) / 1e6).replacingOccurrences(of: ".", with: ",") }
        if n >= 1000 { return String(format: n >= 10_000 ? "%.0f тыс." : "%.1f тыс.", Double(n) / 1000).replacingOccurrences(of: ".", with: ",") }
        return String(n)
    }

    static func plural(_ n: Int, _ one: String, _ few: String, _ many: String) -> String {
        n % 10 == 1 && n % 100 != 11 ? one : (2...4).contains(n % 10) && !(12...14).contains(n % 100) ? few : many
    }

    static func size(_ bytes: Int64) -> String {
        let b = Double(bytes)
        if b >= 1_073_741_824 { return String(format: "%.1f ГБ", b / 1_073_741_824) }
        return String(format: "%.0f МБ", b / 1_048_576)
    }

    static func speed(_ bytes: Double) -> String {
        let b = bytes * 8
        return b >= 1e6 ? String(format: b >= 1e8 ? "%.0f Мбит/с" : "%.1f Мбит/с", b / 1e6) : String(format: "%.0f Кбит/с", b / 1e3)
    }

    static func clock(_ seconds: Double) -> String {
        let s = max(0, Int(seconds))
        return s >= 3600 ? String(format: "%d:%02d:%02d", s / 3600, s / 60 % 60, s % 60) : String(format: "%d:%02d", s / 60, s % 60)
    }

    static func episode(_ season: Int?, _ episode: Int?) -> String {
        guard let e = episode, e > 0 else { return "" }
        if let s = season, s > 0 { return "S\(s)E\(e)" }
        return "серия \(e)"
    }
}
