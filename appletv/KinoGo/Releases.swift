import SwiftUI

struct ReleaseQuery: Hashable {
    var item: Item
    var imdb: String?
    var season: Int?
    var episode: Int?
    var runtime: Double = 0
    var seasons: [SeasonInfo] = []
    var logo: String?

    var place: String { season.map { "Сезон \($0)" + (episode.map { ", серия \($0)" } ?? "") } ?? "" }
}

/// One torrent with its copies on every tracker; the first is the one played.
struct ReleaseSet: Identifiable {
    var id: String
    var copies: [Release]
    var best: Release { copies[0] }
    var score: Double { copies.compactMap(\.score).max() ?? 0 }

    static func merge(_ list: [Release]) -> [ReleaseSet] {
        var out: [ReleaseSet] = []
        for r in list {
            if let n = out.firstIndex(where: { $0.copies.contains { $0.same(r) } }) { out[n].copies.append(r) } else { out.append(ReleaseSet(id: r.ref, copies: [r])) }
        }
        for n in out.indices { out[n].copies.sort { ($0.seeders ?? 0) > ($1.seeders ?? 0) } }
        return out
    }

    /// The file's own once read (a wide 4K is 4K by its width), else what the title says.
    func resolution(_ p: Probe?) -> Int {
        let n = (p?.video ?? "").split { !"0123456789×".contains($0) }.first { $0.contains("×") }?.split(separator: "×").compactMap { Int($0) } ?? []
        guard n.count == 2 else { return best.features?.res ?? 0 }
        return n[0] >= 3200 || n[1] >= 2000 ? 2160 : n[0] >= 1800 || n[1] >= 1000 ? 1080 : n[0] >= 1200 || n[1] >= 700 ? 720 : 480
    }

    /// The episodes it holds, when that can be told.
    func episodes(_ p: Probe?, _ card: [SeasonInfo]) -> [(Int, Int)] {
        let f = best.features, own = p?.seasons ?? [], s = own.first ?? 0 > 0 ? own : f?.seasons ?? []
        guard let a = s.first, a > 0 else { return [] }
        let b = max(a, s.last ?? a), l = [p?.episodes, f?.episodes].compactMap { $0 }.filter { $0.first ?? 0 > 0 }
        if a == b, let from = l.map({ $0[0] }).min(), let to = l.map({ max($0[0], $0.last!) }).max() { return (from...to).prefix(500).map { (a, $0) } }
        var out: [(Int, Int)] = []
        for n in a...min(b, a + 60) {
            guard let c = card.first(where: { $0.n == n }), c.episodes > 0 else { return [] }
            out += (1...c.episodes).map { (n, $0) }
        }
        return out
    }
}

/// What the list is narrowed by; a group's value is one of its own (client/src/screens/watch.tsx groups).
enum ReleaseGroup: String, CaseIterable {
    case res, src, hdr, edition, voice, studio, season, tracker, threeD = "3d"

    var title: String {
        ["res": "Качество", "src": "Источник", "hdr": "HDR", "edition": "Версия", "voice": "Перевод", "studio": "Озвучка", "season": "Сезон", "tracker": "Трекер", "3d": "3D"][rawValue]!
    }

    func named(_ v: String) -> String { self == .season ? "Сезон " + v : v }

    static let sources = ["remux": "Remux", "webdl": "WEB-DL", "bdrip": "BDRip", "webrip": "WEBRip", "hdtv": "HDTV", "disc": "Диск", "dvd": "DVD", "hdrip": "HDRip", "cam": "CAM"]
    private static let kinds = ["dub": "Дубляж", "mvo": "Многоголосый", "dvo": "Двухголосый", "avo": "Авторский", "vo": "Одноголосый", "orig": "Оригинал"]
    private static let notStudio: Set<String> = ["дубляж", "english", "eng", "оригинал", "original", "русский", "rus", "многоголосый", "одноголосый", "двухголосый", "авторский", ""]

    func values(_ s: ReleaseSet, _ p: Probe?) -> [String] {
        var out: [String] = []
        for r in s.copies {
            let f = r.features
            switch self {
            case .res:
                let n = s.resolution(p)
                out.append(n >= 2160 ? "4K" : n >= 1080 ? "1080p" : n >= 720 ? "720p" : n > 0 ? "SD" : "Неизвестно")
            case .src: if let v = Self.sources[f?.source ?? ""] { out.append(v) }
            case .hdr: out.append(f?.hdr == "dv" ? "Dolby Vision" : f?.hdr == "hdr10+" ? "HDR10+" : (f?.hdr ?? "").isEmpty ? "Без HDR" : "HDR10")
            case .edition:
                let e = (f?.editions ?? []).filter { $0 != "Hybrid" }
                out += e.isEmpty ? ["Обычная"] : e
            case .voice: if let v = Self.kinds[f?.voice ?? ""] { out.append(v) }
            case .studio:
                out += ((f?.voices ?? []) + (p?.audio ?? []).compactMap(\.voice)).map { $0.replacingOccurrences(of: #"\s+studios?$"#, with: "", options: [.regularExpression, .caseInsensitive]).trimmingCharacters(in: .whitespaces) }
                    .filter { !Self.notStudio.contains($0.lowercased()) }
            case .season:
                if let a = f?.seasons?.first, a > 0 { out += (a...min(max(a, f?.seasons?.last ?? a), a + 50)).map(String.init) }
            case .tracker: out.append(r.tracker)
            case .threeD: out.append((f?.threeD ?? "").isEmpty ? "Обычное" : "3D")
            }
        }
        var seen: Set<String> = []
        return out.filter { seen.insert($0.lowercased()).inserted }
    }

    var order: [String] {
        switch self {
        case .res: return ["4K", "1080p", "720p", "SD", "Неизвестно"]
        case .src: return ["Remux", "WEB-DL", "BDRip", "WEBRip", "HDRip", "HDTV", "DVD", "Диск", "CAM"]
        case .hdr: return ["Dolby Vision", "HDR10+", "HDR10", "Без HDR"]
        case .edition: return ["Обычная", "Театральная", "Режиссёрская", "Финальная", "Расширенная", "IMAX", "Open Matte", "Remastered", "Без цензуры", "Колоризация"]
        case .voice: return ["Дубляж", "Многоголосый", "Двухголосый", "Авторский", "Одноголосый", "Оригинал"]
        case .threeD: return ["3D", "Обычное"]
        default: return []
        }
    }
}

/// The releases of a title or an episode, and what is known of their files.
@MainActor
final class Found: ObservableObject {
    let query: ReleaseQuery
    @Published private(set) var sets: [ReleaseSet] = []
    @Published private(set) var probes: [String: Probe] = [:] // by the release's ref
    @Published private(set) var reading: [String: String] = [:] // '' — its file is being read, else why it could not be
    @Published private(set) var searching = true
    @Published private(set) var live = false
    @Published private(set) var similar = false
    @Published private(set) var error = ""
    @Published private(set) var sources: [SourceState] = [] // the trackers as they answered last
    @Published private(set) var fresh = false // the live search came to its end
    private(set) var all = 0, took = 0.0
    @Published private var accounts: [TrackerAccount] = []
    private var list: [Release] = []
    private var asked: Set<String> = []

    init(_ q: ReleaseQuery) { query = q }

    func probe(_ s: ReleaseSet) -> Probe? { s.copies.lazy.compactMap { self.probes[$0.ref] }.first }
    func state(_ s: ReleaseSet) -> String? { s.copies.lazy.compactMap { self.reading[$0.ref] }.first }

    /// The trackers that gave nothing, and why (client/src/screens/watch.tsx whyNot).
    var failed: [String] {
        let told = Set(accounts.filter { !$0.enabled || $0.call != nil }.map(\.id)) // said by the lines, closed or switched off there
        return sources.filter { !told.contains($0.id) }.filter { !($0.error ?? "").isEmpty && ($0.results ?? 0) == 0 }.map { Release.tracker($0.id) + Self.why($0.error ?? "") }
    }

    private static func why(_ e: String) -> String {
        func has(_ p: String) -> Bool { e.range(of: p, options: [.regularExpression, .caseInsensitive]) != nil }
        if has("deadline exceeded|timeout|timed out") { return " не ответил вовремя" }
        if has("connection refused|connection reset|no such host|no route to host|network is unreachable|broken pipe|\\bEOF\\b|tls:|x509") { return " недоступен" }
        if let r = e.range(of: "\\b(HTTP|status)\\s*:?\\s*\\d{3}\\b", options: [.regularExpression, .caseInsensitive]) { return " ответил ошибкой " + String(e[r].suffix(3)) }
        return ": " + e
    }

    /// The trackers that wait for the viewer, by reason; not the ones they closed the line of.
    func waiting(_ lib: Library) -> [(why: TrackerAccount.Call, trackers: [TrackerAccount])] {
        let hushed = lib.setting("trackerHush", [String: String]())
        return TrackerAccount.Call.allCases.compactMap { w in
            let l = accounts.filter { $0.call == w && hushed[$0.id] != w.rawValue }
            return l.isEmpty ? nil : (w, l)
        }
    }

    func ask(_ lib: Library) async {
        guard let l = try? await TrackerAccount.all() else { return }
        accounts = l
        // one that worked since is told of again when it stops (18+ ones are not in this app: theirs are kept)
        let was = lib.setting("trackerHush", [String: String]())
        let now = was.filter { k, v in l.first { $0.id == k }.map { $0.call?.rawValue == v } ?? true }
        if now != was { lib.set("trackerHush", now) }
    }

    func took(_ a: TrackerAccount) { accounts = accounts.map { $0.id == a.id ? a : $0 } }

    private func told(_ l: [SourceState]?) {
        guard let l, !l.isEmpty else { return }
        let ids = Set(l.map(\.id))
        sources = sources.filter { !ids.contains($0.id) } + l
    }

    func search(_ lib: Library) async {
        searching = true
        error = ""
        fresh = false
        var indexed = false
        let prefs = lib.prefs, q = query, began = Date()
        if lib.setting("watchFrom", "index") != "live" {
            do {
                let p = try await API.shared.releases(q.item, imdb: q.imdb, season: q.season, episode: q.episode, prefs: prefs)
                all = p.found ?? 0
                took = (p.took_ms ?? 0) / 1000
                told(p.sources)
                take(p.items ?? [])
                searching = list.isEmpty
                indexed = true
            } catch {
                if Task.isCancelled { return }
                self.error = error.localizedDescription
            }
        }
        live = true
        do {
            for try await p in API.shared.live(q.item, imdb: q.imdb, season: q.season, episode: q.episode, prefs: prefs) {
                if list.isEmpty { took = Date().timeIntervalSince(began) }
                all = max(all, p.found ?? 0)
                told(p.sources)
                take(p.items ?? [])
                if !list.isEmpty { searching = false }
            }
            fresh = !Task.isCancelled
        } catch {
            if !Task.isCancelled, !indexed, list.isEmpty, self.error.isEmpty { self.error = error.localizedDescription }
        }
        if !list.isEmpty { error = "" }
        live = false
        searching = false
    }

    /// The ones that only look like it: another year, another name.
    func alike(_ lib: Library) async {
        searching = true
        defer { searching = false }
        let q = query
        do {
            take(try await API.shared.releases(q.item, imdb: q.imdb, season: q.season, episode: q.episode, prefs: lib.prefs, all: true).items ?? [])
            similar = true
        } catch { self.error = error.localizedDescription }
    }

    /// The seeders in place, what was not there after the rest (client/src/live.ts).
    private func take(_ more: [Release]) {
        let now = Dictionary(more.map { ($0.ref, $0) }, uniquingKeysWith: { a, _ in a })
        var have: Set<String> = []
        for n in list.indices {
            have.insert(list[n].ref)
            if let l = now[list[n].ref] {
                list[n].seeders = l.seeders
                list[n].leechers = l.leechers
            }
        }
        list += more.filter { have.insert($0.ref).inserted }
        sets = ReleaseSet.merge(list)
        let fresh = list.filter { asked.insert($0.ref).inserted }
        guard !fresh.isEmpty else { return }
        Task {
            guard let p = try? await API.shared.probes(fresh) else { return }
            var got = probes
            for r in fresh { if let x = r.hash.flatMap({ p.hash?[$0.lowercased()] }) ?? p.ref?[r.ref] { got[r.ref] = x } }
            probes = got
        }
    }

    // MARK: reading the files

    /// A copy whose file may be read: not one whose tracker counts the downloads.
    static func readable(_ c: Release, _ lib: Library) -> Bool {
        lib.setting("probe", [String: Bool]())[c.source] ?? (c.source != "kinozal") || (c.link.isEmpty && !(c.magnet ?? "").isEmpty)
    }

    func unread(_ l: [ReleaseSet], _ lib: Library) -> [(ReleaseSet, Release)] {
        l.compactMap { s in
            guard probe(s) == nil, let c = s.copies.first(where: { ($0.seeders ?? 0) > 0 && Self.readable($0, lib) }) else { return nil }
            return (s, c)
        }
    }

    @discardableResult func read(_ s: ReleaseSet, _ c: Release) async -> Bool {
        reading[c.ref] = ""
        do {
            let p = try await TorrServer.shared.probe(c, query.item, season: query.season, episode: query.episode)
            for x in s.copies { probes[x.ref] = p }
            reading[c.ref] = nil
            return true
        } catch {
            reading[c.ref] = Task.isCancelled ? nil : error.localizedDescription
            return (error as? APIError)?.status != 0 // TorrServer itself is away: no use reading on
        }
    }

}

/// «Узнать озвучки»: one queue over the app. It outlives the screen that began it: the server keeps what is read.
@MainActor
final class Batch: ObservableObject {
    static let shared = Batch()
    @Published private(set) var going: (done: Int, total: Int)?
    @Published private(set) var stopping = false
    private var work: Task<Void, Never>?

    func stop() {
        guard work != nil else { return }
        stopping = true
        work?.cancel()
    }

    /// Up to twenty, three at a time; pressed again — stop.
    func press(_ found: Found, _ l: [ReleaseSet], _ lib: Library) {
        if work != nil { return stop() }
        var queue = Array(found.unread(l, lib).prefix(20))
        guard !queue.isEmpty else { return }
        going = (0, queue.count)
        work = Task {
            await withTaskGroup(of: Bool.self) { g in
                for _ in 0..<min(3, queue.count) {
                    let n = queue.removeFirst()
                    g.addTask { await found.read(n.0, n.1) }
                }
                while let on = await g.next() {
                    going?.done += 1
                    if !on { queue = [] }
                    if Task.isCancelled || queue.isEmpty { continue }
                    let n = queue.removeFirst()
                    g.addTask { await found.read(n.0, n.1) }
                }
            }
            going = nil
            stopping = false
            work = nil
        }
    }
}

/// The releases: the server's index at once, the trackers' own answers over it as they come.
struct ReleasesView: View {
    static let sorts = [("best", "Лучшие первыми"), ("seeders", "Больше сидов"), ("size", "Больше размер"), ("small", "Меньше размер"), ("date", "Новее")]

    @EnvironmentObject private var lib: Library
    @EnvironmentObject private var shell: Shell
    @StateObject private var found: Found
    @StateObject private var picks = Picks()
    @ObservedObject private var batch = Batch.shared
    @State private var logo: String?
    @AppStorage("releaseSort") private var sort = "best"
    private var query: ReleaseQuery { found.query }

    init(query: ReleaseQuery) {
        _found = StateObject(wrappedValue: Found(query))
        _logo = State(initialValue: query.logo)
    }

    /// The filter's choice, shared with its window.
    @MainActor
    final class Picks: ObservableObject {
        @Published var by: [ReleaseGroup: String] = [:]

        func set(_ g: ReleaseGroup, _ v: String?, _ lib: Library) {
            by[g] = v
            keep(lib)
        }

        func clear(_ lib: Library) {
            by = [:]
            keep(lib)
        }

        /// Kept for the next title, but the season.
        private func keep(_ lib: Library) {
            lib.set("releaseFilter", Dictionary(uniqueKeysWithValues: by.filter { $0.key != .season }.map { ($0.key.rawValue, $0.value) }))
        }

        func open(_ lib: Library) {
            for (k, v) in lib.setting("releaseFilter", [String: String]()) { if let g = ReleaseGroup(rawValue: k), !v.isEmpty { by[g] = v } }
        }

        func passes(_ s: ReleaseSet, _ p: Probe?, but skip: ReleaseGroup? = nil) -> Bool {
            by.allSatisfy { g, v in g == skip || g.values(s, p).contains { $0.lowercased() == v.lowercased() } }
        }
    }

    private var shown: [ReleaseSet] {
        var l = found.sets.filter { picks.passes($0, found.probe($0)) }
        if let t = picks.by[.tracker] { // the copy of the tracker asked for is the one played
            for n in l.indices { l[n].copies = l[n].copies.filter { $0.tracker == t } + l[n].copies.filter { $0.tracker != t } }
        }
        func by<T: Comparable>(_ key: (ReleaseSet) -> T, _ up: Bool = false) -> [ReleaseSet] {
            l.enumerated().sorted { a, b in
                let x = key(a.element), y = key(b.element)
                return x == y ? a.offset < b.offset : up ? x < y : x > y
            }.map(\.element)
        }
        switch sort {
        case "seeders": return by { $0.best.seeders ?? 0 }
        case "size": return by { $0.best.size ?? 0 }
        case "small": return by({ $0.best.size ?? 0 }, true)
        case "date": return by { $0.best.date ?? "" }
        default: return by { $0.score }
        }
    }

    var body: some View {
        let l = shown
        Page {
            HStack(alignment: .bottom, spacing: rem(1.5)) {
                if let p = query.item.poster, !p.isEmpty {
                    Picture(url: API.shared.image(p, Look.poster(7))).frame(width: rem(7), height: rem(10.5)).clipShape(RoundedRectangle(cornerRadius: rem(0.6)))
                }
                VStack(alignment: .leading, spacing: rem(0.3)) {
                    Text(query.item.title).font(.kg(2.2, 700)).lineLimit(2)
                    Text([query.item.year ?? "", query.place].filter { !$0.isEmpty }.joined(separator: " · ")).font(.kg(1.15)).foregroundStyle(Color.soft)
                    if !found.sets.isEmpty || (!found.searching && !found.live && found.error.isEmpty) {
                        Text("Найдено \(found.sets.count) подходящих из \(max(found.all, found.sets.count)) за \(String(format: "%.1f", found.took)) с" + (found.live ? " · обновляю сиды на трекерах…" : found.fresh ? " · сиды свежие" : ""))
                            .foregroundStyle(Color.muted)
                    }
                    if !found.sets.isEmpty, !found.failed.isEmpty { Text(found.failed.joined(separator: " · ")).foregroundStyle(Color.muted).lineLimit(3) }
                }
            }
            .padding(.bottom, rem(1.5))
            ForEach(found.waiting(lib), id: \.why) { calling($0.why, $0.trackers) }
            if !found.sets.isEmpty { bar(l) }
            if batch.going != nil, !batch.stopping {
                Text("TorrServer открывает раздачи и читает их файлы. Под каждой появятся её озвучки и субтитры, выбирать и смотреть можно уже сейчас.").foregroundStyle(Color.muted).padding(.bottom, rem(1))
            }
            if found.sets.isEmpty { nothing } else if l.isEmpty { Text("С этим фильтром ничего нет").foregroundStyle(Color.muted) }
            LazyVStack(alignment: .leading, spacing: rem(0.6)) {
                ForEach(l) { s in
                    let p = found.probe(s)
                    ReleaseRow(set: s, probe: p, state: found.state(s), part: part(s, p), level: lib.setting("titles", 2), left: lib.setting("releaseInfo", "both") == "left", start: s.id == l.first?.id, action: { play(s.best) }) {
                        shell.open { ReleaseWindow(set: s, found: found, level: lib.setting("titles", 2)) { play($0) } }
                    }
                }
            }
            .focusSection()
        }
        .task {
            guard found.sets.isEmpty else { return }
            picks.open(lib)
            async let first: Void = found.ask(lib)
            await found.search(lib)
            await first
            await found.ask(lib) // the live search told who was refused
        }
        .task { // the launch shows it at once
            if logo == nil, query.item.known { logo = (try? await API.shared.card(query.item))?.logo }
            if let u = API.shared.image(logo, Look.logo) { await Picture.warm(u) }
        }
    }

    /// «Kinozal: нужен вход» and what to do about it.
    private func calling(_ why: TrackerAccount.Call, _ l: [TrackerAccount]) -> some View {
        let names = l.map(\.name).joined(separator: ", "), one = l.count == 1
        let text = switch why {
        case .code: names + ": сайт просит код с картинки. Пока его не ввели, раздачи берутся только из базы"
        case .lost: names + ": сайт больше не принимает вход. Войдите снова, чтобы раздачи оттуда находились"
        case .login: names + ": нужен вход. " + (one ? "Без вашего аккаунта этот трекер не ищет" : "Без ваших аккаунтов эти трекеры не ищут")
        }
        return VStack(alignment: .leading, spacing: rem(0.6)) {
            Text(text).fixedSize(horizontal: false, vertical: true)
            HStack(spacing: rem(0.5)) {
                TabPill(text: why == .code ? "Как ввести код" : "Войти", boxed: true) {
                    if one { window(l[0]) } else { shell.pick("Какой трекер", l.map { ($0, $0.name) }) { window($0) } }
                }
                if why == .login {
                    TabPill(text: one ? "Выключить трекер" : "Выключить их", boxed: true) {
                        shell.run { for a in l { found.took(try await API.shared.post("/m/trackers/enabled", ["id": a.id, "on": false])) } }
                    }
                }
                TabPill(text: "Скрыть", boxed: true) {
                    lib.set("trackerHush", lib.setting("trackerHush", [String: String]()).merging(l.map { ($0.id, why.rawValue) }) { _, b in b })
                }
            }
        }
        .padding(.horizontal, rem(1)).padding(.vertical, rem(0.8)).frame(maxWidth: .infinity, alignment: .leading)
        .background(Color.surface, in: RoundedRectangle(cornerRadius: rem(0.8)))
        .padding(.bottom, rem(1)).focusSection()
    }

    private func window(_ a: TrackerAccount) { shell.open { TrackerWindow(a: a) { found.took($0) } } }

    private func bar(_ l: [ReleaseSet]) -> some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: rem(0.5)) {
                TabPill(text: "Фильтр", note: "\(l.count)" + (picks.by.isEmpty ? "" : " из \(found.sets.count)"), chosen: !picks.by.isEmpty) { shell.open { FilterWindow(found: found, picks: picks) } }
                ForEach(ReleaseGroup.allCases.filter { picks.by[$0] != nil }, id: \.self) { g in TabPill(text: g.named(picks.by[g]!), note: "✕") { picks.set(g, nil, lib) } }
                TabPill(text: Self.sorts.first { $0.0 == sort }?.1 ?? "", sign: .sort) { shell.open { Pick(title: "Сортировка", options: Self.sorts, value: sort) { sort = $0 } } }
                if let b = batch.going {
                    TabPill(text: batch.stopping ? "Останавливаю…" : "Узнаю озвучки: \(b.done) из \(b.total) · стоп", chosen: true) { batch.press(found, l, lib) }
                } else if !found.unread(l, lib).isEmpty {
                    TabPill(text: "Узнать озвучки", sign: .mic) { batch.press(found, l, lib) }
                }
            }
            .padding(rem(0.3))
        }
        .scrollClipDisabled().padding(.horizontal, -rem(0.3)).padding(.bottom, rem(0.9)).focusSection()
    }

    @ViewBuilder private var nothing: some View {
        if found.searching || found.live { Wait(text: "Ищу на трекерах") } else if !found.error.isEmpty {
            Trouble(text: found.error) { Task { await found.search(lib) } }
        } else {
            VStack(alignment: .leading, spacing: rem(1)) {
                Text("Раздач этого " + (query.item.isSeries ? "сериала" : "фильма") + " на трекерах пока нет").font(.kg(1.5, 700))
                if found.all > 0 {
                    Text("Нашлось \(found.all) раздач с похожими названиями — другие фильмы, сиквелы или другой год.").foregroundStyle(Color.muted)
                    if !found.similar { Pill(text: "Показать похожие (\(found.all))", start: true) { Task { await found.alike(lib) } } }
                } else {
                    let failed = found.failed
                    if found.sources.isEmpty { Text("Ни один трекер не включён.").foregroundStyle(Color.muted) } else if failed.count == found.sources.count {
                        Text((["Ни один трекер не ответил:"] + failed).joined(separator: "\n")).foregroundStyle(Color.muted)
                    } else {
                        Text((["Ни один трекер ничего не нашёл по названию."] + (failed.isEmpty ? [] : [failed.joined(separator: " · ")])).joined(separator: "\n")).foregroundStyle(Color.muted)
                    }
                    Pill(text: "Настройки → Трекеры", start: true) { shell.settings(.trackers) }
                }
            }
            .padding(.vertical, rem(1))
        }
    }

    /// How far the viewer went in it: a series' by its episodes, a film's by its file.
    private func part(_ s: ReleaseSet, _ p: Probe?) -> Double {
        guard let was = s.copies.lazy.compactMap({ lib.share($0) }).first else { return 0 }
        guard query.item.isSeries else { return was }
        let e = s.episodes(p, query.seasons)
        return e.isEmpty ? was : e.reduce(0) { $0 + lib.part(query.item, $1.0, $1.1) } / Double(e.count)
    }

    private func play(_ r: Release) {
        let l = Launch(item: query.item, release: r, season: query.season, episode: query.episode, runtime: found.probes[r.ref]?.duration ?? query.runtime, logo: logo)
        shell.open(bare: true) { LaunchView(launch: l) }
    }
}

private struct ReleaseRow: View {
    var set: ReleaseSet
    var probe: Probe?
    var state: String?
    var part: Double
    var level: Int
    var left = false // the quality before the name too
    var start: Bool
    var action: () -> Void
    var hold: () -> Void

    var body: some View {
        let r = set.best
        Press(start: start, action: action, hold: hold) { on in
            HStack(spacing: rem(1.2)) {
                numbers
                line(on)
                if left {
                    quality
                    line(on)
                    naming
                } else {
                    naming
                    line(on)
                    quality
                }
            }
            .fixedSize(horizontal: false, vertical: true)
            .padding(EdgeInsets(top: rem(0.9), leading: rem(1.2), bottom: rem(0.9), trailing: rem(1.4))).frame(width: rem(80), alignment: .leading)
            .background(alignment: .topTrailing) { if let f = r.freeleech, !f.isEmpty { corner(f == "silver") } }
            .background(on ? Color.surface2 : .surface).clipShape(RoundedRectangle(cornerRadius: rem(0.6)))
            .overlay { if on { RoundedRectangle(cornerRadius: rem(0.8)).strokeBorder(Color.accent, lineWidth: rem(0.2)).padding(-rem(0.2)) } }
        }
    }

    private var numbers: some View {
        let r = set.best
        return VStack(alignment: .leading, spacing: rem(0.15)) {
            Text((r.size ?? 0) > 0 ? Say.size(r.size!) : "—").font(.kg(1.45, 800)).kerning(-rem(0.03))
            Peers(release: r).font(.kg(0.95))
            VStack(alignment: .leading, spacing: rem(0.05)) {
                ForEach(Array(set.copies.enumerated()), id: \.element.ref) { n, c in Text(c.tracker).foregroundStyle(n == 0 ? Color.soft : .muted) }
            }
            .font(.kg(0.9, 700)).padding(.top, rem(0.15))
            Text(Day.plain(r.date)).font(.kg(0.85)).foregroundStyle(Color.muted.opacity(0.8))
            if probe == nil, let state {
                Text(state.isEmpty ? "читаю файл…" : "не прочитать").font(.kg(0.8, 700)).foregroundStyle(state.isEmpty ? Color.soft : .bad).padding(.horizontal, rem(0.45)).padding(.vertical, rem(0.05))
                    .background(state.isEmpty ? Color.veil.opacity(0.08) : .bad.opacity(0.14), in: RoundedRectangle(cornerRadius: rem(0.35)))
            }
        }
        .frame(width: rem(7.2), alignment: .leading)
    }

    private var naming: some View {
        let r = set.best
        return VStack(alignment: .leading, spacing: rem(0.45)) {
            Badges(list: (r.badges ?? []).filter { !["4K", "1080p", "720p", "Remux", "WEB-DL"].contains($0) } + seasons + (r.features?.editions ?? []))
            if let m = r.match, m.ok == false { Text("не тот тайтл: " + (Self.why[m.reason ?? ""] ?? m.reason ?? "")).font(.kg(0.9)).foregroundStyle(Color.bad) }
            Text(Titles.show(r, level)).font(.kg(1.12, 600)).multilineTextAlignment(.leading).fixedSize(horizontal: false, vertical: true)
            tracks
        }
        .frame(width: rem(60), alignment: .leading)
    }

    private var quality: some View {
        let res = set.resolution(probe)
        return VStack(spacing: rem(0.15)) {
            Text(res >= 2160 ? "4K" : res >= 1080 ? "1080" : res >= 720 ? "720" : res > 0 ? "SD" : "—").font(.kg(1.6, 800)).kerning(-rem(0.05)).foregroundStyle(res >= 2160 ? Color.accent : .ink)
            Text((ReleaseGroup.sources[set.best.features?.source ?? ""] ?? "").uppercased()).font(.kg(0.7, 700)).foregroundStyle(Color.muted)
            if part > 0 { ring }
        }
        .frame(width: rem(5))
    }

    private static let why = ["name": "другое название", "year": "другой год", "season": "другой сезон", "episode": "нет этой серии", "serial release for a movie": "это сериал",
                              "movie release for a series": "это фильм"]

    private func line(_ on: Bool) -> some View { Rectangle().fill(on ? Color.veil.opacity(0.08) : .surface2).frame(width: 2).frame(maxHeight: .infinity) }

    /// «S1 · 1–10 из 10»; once its files are known, what it really holds.
    private var seasons: [String] {
        func range(_ a: [Int]?) -> String {
            guard let x = a?.first, x > 0 else { return "" }
            return a!.last! > 0 && a!.last! != x ? "\(x)–\(a!.last!)" : "\(x)"
        }
        let f = set.best.features, own = range(f?.seasons)
        if let p = probe, let n = p.ep_count, n > 0 {
            let s = range(p.seasons), t = s.isEmpty ? own : s
            return [[t.isEmpty ? "" : "S" + t, range(p.episodes), "\(n) " + Say.plural(n, "серия", "серии", "серий")].filter { !$0.isEmpty }.joined(separator: " · ")]
        }
        var l = [own.isEmpty ? "" : "S" + own, range(f?.episodes)].filter { !$0.isEmpty }
        if !range(f?.episodes).isEmpty, let n = f?.ep_total, n > 0 { l[l.count - 1] += " из \(n)" }
        if let v = probe?.videos, v > 1 { l.append("\(v) " + Say.plural(v, "файл", "файла", "файлов")) }
        return l.isEmpty ? [] : [l.joined(separator: " · ")]
    }

    @ViewBuilder private var tracks: some View {
        if let p = probe {
            let a = p.audio ?? [], s = p.subs ?? []
            Flow(gap: rem(0.5), line: rem(0.35)) {
                if let v = p.video, !v.isEmpty { Shield(sign: .film, what: "Видео", how: v.replacingOccurrences(of: #"\s+(\d+×\d+)"#, with: " · $1", options: .regularExpression), tone: 0x555c66) }
                ForEach(Array(a.prefix(8).enumerated()), id: \.offset) { _, t in
                    let x = t.said, l = x.how.lowercased()
                    Shield(sign: .mic, what: x.what, how: [x.how, t.rate].filter { !$0.isEmpty }.joined(separator: " · "),
                           tone: l.contains("atmos") || l.contains("truehd") || l.contains("dts:x") ? 0xb8860b : l.contains("dts") ? 0x6d4bb5 : 0x1f6fb2)
                }
                if a.count > 8 { Text("ещё \(a.count - 8)").font(.kg(0.9)).foregroundStyle(Color.muted) }
                if !s.isEmpty { Shield(sign: .subs, what: "Субтитры", how: Self.languages(s), tone: 0x555c66) }
            }
            .padding(.top, rem(0.05))
        } else {
            let v = set.best.features?.voices ?? []
            if !v.isEmpty { Flow(gap: rem(0.5), line: rem(0.35)) { ForEach(v, id: \.self) { Shield(sign: .mic, what: $0, how: "", tone: 0) } }.padding(.top, rem(0.05)) }
            if let state, !state.isEmpty { Text("не прочитать: " + state).font(.kg(0.85)).foregroundStyle(Color.bad) }
        }
    }

    private static func languages(_ l: [Track]) -> String {
        var out: [String] = []
        for t in l {
            let s = (t.lang ?? "?") + (t.forced == true ? " форс." : "")
            if !out.contains(s) { out.append(s) }
        }
        return out.prefix(12).joined(separator: " · ") + (out.count > 12 ? " · ещё \(out.count - 12)" : "")
    }

    private var ring: some View {
        let done = part >= 0.9
        return ZStack {
            Circle().stroke(Color.veil.opacity(0.15), lineWidth: rem(0.26))
            Circle().trim(from: 0, to: done ? 1 : max(0.01, part)).stroke(done ? Color.good : .accent, style: StrokeStyle(lineWidth: rem(0.26), lineCap: .round)).rotationEffect(.degrees(-90))
            if done { Icon(.check, 1.1).foregroundStyle(Color.good) } else { Text("\(max(1, Int((part * 100).rounded())))%").font(.kg(0.72, 800)) }
        }
        .frame(width: rem(2.7), height: rem(2.7)).padding(.top, rem(0.5))
    }

    /// The tracker counts none of the download, or half.
    private func corner(_ half: Bool) -> some View {
        let c = half ? Color(0xc9d0da) : Color(0xf2c230)
        return Path { p in
            p.move(to: .zero)
            p.addLine(to: CGPoint(x: rem(4.8), y: 0))
            p.addLine(to: CGPoint(x: rem(4.8), y: rem(4.8)))
            p.closeSubpath()
        }
        .fill(c.opacity(half ? 0.07 : 0.09)).frame(width: rem(4.8), height: rem(4.8))
        .overlay { Text(half ? "½" : "FL").font(.kg(half ? 1.8 : 1.5, 800)).foregroundStyle(c.opacity(half ? 0.7 : 0.75)).fixedSize().rotationEffect(.degrees(45)).position(x: rem(3.35), y: rem(1.65)) }
        .scaleEffect(left ? 1 : 0.72, anchor: .topTrailing) // the quality at the right: clear of it
    }
}

struct Peers: View {
    var release: Release
    var on = false

    var body: some View {
        HStack(spacing: rem(0.3)) {
            Text(verbatim: "▲ \(release.seeders ?? 0)").fontWeight(.bold).foregroundStyle(on ? Color.onFocusSoft : (release.seeders ?? 0) < 3 ? .bad : .good)
            Text(verbatim: "▼ \(release.leechers ?? 0)").foregroundStyle(on ? Color.onFocusSoft : .muted)
        }
        .lineLimit(1).minimumScaleFactor(0.7)
    }
}

struct Badges: View {
    var list: [String]

    var body: some View {
        if !list.isEmpty {
            Flow(gap: rem(0.35), line: rem(0.35)) {
                ForEach(Array(list.enumerated()), id: \.offset) { _, b in
                    let hdr = b == "DV" || b.hasPrefix("HDR")
                    Text(b).font(.kg(0.82, 700)).lineLimit(1).foregroundStyle(b == "4K" ? .black : hdr ? Color(0xe0b400) : .ink).padding(.horizontal, rem(0.5)).padding(.vertical, rem(0.08))
                        .background(tone(b, hdr), in: RoundedRectangle(cornerRadius: rem(0.3)))
                        .overlay { if hdr { RoundedRectangle(cornerRadius: rem(0.3)).strokeBorder(Color(0xe0b400), lineWidth: 1.5) } }
                }
            }
        }
    }

    private func tone(_ b: String, _ hdr: Bool) -> Color {
        if b == "4K" { return Color(0xe0b400) }
        if hdr { return Color(0x2c2c2c) }
        if b.hasPrefix("Atmos") || b.hasPrefix("TrueHD") || b.hasPrefix("DTS") { return Color(0x1d4e89) }
        if b == "Remux" || b == "WEB-DL" { return Color(0x2e7d32) }
        if b.hasPrefix("3D") { return Color(0xd84315) }
        return Color.veil.opacity(["Дубляж", "MVO", "DVO", "AVO"].contains(b) ? 0.24 : 0.14)
    }
}

/// A two-part sticker: what it is, and how it sounds.
private struct Shield: View {
    var sign: Sign
    var what: String
    var how: String
    var tone: UInt32

    var body: some View {
        HStack(spacing: 0) {
            HStack(spacing: rem(0.3)) {
                Icon(sign, 0.95).opacity(0.75)
                if !what.isEmpty { Text(what) }
            }
            .padding(.leading, rem(0.45)).padding(.trailing, rem(what.isEmpty ? 0.45 : 0.55)).padding(.vertical, rem(0.12)).background(Color(0x3a3f48))
            if !how.isEmpty { Text(how).fontWeight(.semibold).padding(.horizontal, rem(0.55)).padding(.vertical, rem(0.12)).background(Color(tone)) }
        }
        .font(.kg(0.84)).lineLimit(1).fixedSize().foregroundStyle(.white).clipShape(RoundedRectangle(cornerRadius: rem(0.4)))
    }
}

/// A release's menu, by a long OK.
private struct ReleaseWindow: View {
    var set: ReleaseSet
    @ObservedObject var found: Found
    var level: Int
    var play: (Release) -> Void
    @EnvironmentObject private var lib: Library
    @EnvironmentObject private var shell: Shell
    @State private var added: String? // '' — adding, "ok", else why not

    var body: some View {
        let r = set.best, n = set.copies.count
        Box(title: Titles.show(r, level), note: Say.size(r.size ?? 0) + " · " + (n > 1 ? "на \(n) " + Say.plural(n, "трекере", "трекерах", "трекерах") : r.tracker), width: 56) {
            BoxButton(text: "Смотреть", start: true, primary: true, sign: .play) { go(r) }
            BoxButton(text: added == "ok" ? "✓  Добавлено в TorrServer" : added == "" ? "Добавляю…" : "+  Добавить в TorrServer") { add(r) }
            if let a = added, a != "", a != "ok" { Text(a).foregroundStyle(Color.bad) }
            if found.probe(set) == nil, found.state(set) != "" {
                BoxButton(text: "Узнать озвучки и субтитры", sign: .mic) {
                    shell.close()
                    let c = set.copies.first { Found.readable($0, lib) } ?? r
                    Task { await found.read(set, c) }
                }
            }
            if n > 1 {
                Caps("Та же раздача").padding(.top, rem(0.4))
                Fit(max: 16) {
                    VStack(spacing: rem(0.35)) {
                        ForEach(Array(set.copies.enumerated()), id: \.element.ref) { i, c in
                            Press(action: { go(c) }) { on in
                                HStack(spacing: rem(1)) {
                                    Text(c.tracker).font(.kg(1, 800)).frame(width: rem(9), alignment: .leading)
                                    Peers(release: c, on: on).frame(width: rem(8), alignment: .leading)
                                    Text(Day.plain(c.date)).foregroundStyle(on ? Color.onFocusSoft : .muted)
                                    Spacer()
                                    if i == 0 { Text("✓ играет эта").font(.kg(0.85, 700)).foregroundStyle(on ? Color.onFocusSoft : .good) } else if (c.hash ?? "").isEmpty || c.hash != r.hash {
                                        Text("≈ по размеру").font(.kg(0.85, 700)).foregroundStyle(on ? Color.onFocusSoft : .accent)
                                    }
                                }
                                .padding(.horizontal, rem(0.9)).padding(.vertical, rem(0.55)).foregroundStyle(on ? Color.onFocus : Color.ink).background(on ? Color.ink : .windowSurface, in: RoundedRectangle(cornerRadius: rem(0.5)))
                            }
                        }
                    }
                }
            }
        }
    }

    private func go(_ r: Release) {
        shell.close()
        play(r)
    }

    private func add(_ r: Release) {
        if added == "ok" { return shell.close() }
        guard added != "" else { return }
        added = ""
        Task {
            do {
                try await TorrServer.shared.keep(r, found.query.item)
                added = "ok"
            } catch { added = error.localizedDescription }
        }
    }
}

private struct FilterWindow: View {
    @ObservedObject var found: Found
    @ObservedObject var picks: ReleasesView.Picks
    @EnvironmentObject private var lib: Library
    @EnvironmentObject private var shell: Shell

    var body: some View {
        let n = found.sets.filter { picks.passes($0, found.probe($0)) }.count
        Box(title: "Фильтр", width: 52) {
            Fit(max: 34) {
                VStack(alignment: .leading, spacing: rem(1)) {
                    ForEach(ReleaseGroup.allCases, id: \.self) { g in
                        let l = options(g)
                        if l.count > 1 || picks.by[g] != nil {
                            VStack(alignment: .leading, spacing: rem(0.5)) {
                                Caps(g.title)
                                Flow(gap: rem(0.4), line: rem(0.4)) {
                                    TabPill(text: "Любое", chosen: picks.by[g] == nil, boxed: true, start: g == .res) { picks.set(g, nil, lib) }
                                    ForEach(l, id: \.0) { v, n in
                                        let on = picks.by[g]?.lowercased() == v.lowercased()
                                        TabPill(text: g.named(v), note: "\(n)", chosen: on, boxed: true) { picks.set(g, on ? nil : v, lib) }
                                    }
                                }
                            }
                            .frame(maxWidth: .infinity, alignment: .leading).focusSection()
                        }
                    }
                }
                .padding(rem(0.3))
            }
            HStack(spacing: rem(0.6)) {
                Pill(text: "Показать \(n)", primary: true) { shell.close() }
                if !picks.by.isEmpty { Pill(text: "Сбросить всё") { picks.clear(lib) } }
            }
            .padding(.top, rem(0.4)).frame(maxWidth: .infinity, alignment: .leading).focusSection()
        }
    }

    /// A group's values with their counts, under the other groups' choices.
    private func options(_ g: ReleaseGroup) -> [(String, Int)] {
        var n: [String: (String, Int)] = [:]
        for s in found.sets {
            let p = found.probe(s)
            guard picks.passes(s, p, but: g) else { continue }
            for v in g.values(s, p) { n[v.lowercased(), default: (v, 0)].1 += 1 }
        }
        if let v = picks.by[g], n[v.lowercased()] == nil { n[v.lowercased()] = (v, 0) }
        let order = g.order
        return n.values.sorted { a, b in
            if g == .season { return Int(a.0) ?? 0 < Int(b.0) ?? 0 }
            let x = order.firstIndex(of: a.0) ?? 99, y = order.firstIndex(of: b.0) ?? 99
            return x != y ? x < y : a.1 != b.1 ? a.1 > b.1 : a.0 < b.0
        }
    }
}
