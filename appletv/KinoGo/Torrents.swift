import SwiftUI

// The torrents TorrServer holds (client/src/screens/lists.tsx Torrents) and the status (other.tsx Status).

struct TorrentsView: View {
    static let words = ["Torrent added": "добавлен", "Torrent getting info": "получает данные", "Torrent preload": "предзагрузка", "Torrent working": "работает",
                                "Torrent closed": "закрыт", "Torrent in db": "в списке"]
    @EnvironmentObject private var lib: Library
    @EnvironmentObject private var shell: Shell
    @Environment(\.shown) private var shown
    @State private var list: [TorrServer.State]?
    @State private var guessed: [String: Item] = [:] // for the poster only: a wrong one would go into the history
    @State private var error = ""

    var body: some View {
        Page(title: "Торренты", hint: "Что лежит в вашем TorrServer") {
            if !error.isEmpty {
                VStack(alignment: .leading, spacing: rem(1.2)) {
                    Text(error).foregroundStyle(Color.bad)
                    HStack(spacing: rem(0.8)) {
                        Pill(text: "Настройки TorrServer", primary: true, start: true) { shell.settings(.torrserver) }
                        Pill(text: "Повторить") { Task { await load() } }
                    }
                }
            } else if let list {
                if list.isEmpty { Text("TorrServer пуст").foregroundStyle(Color.muted) }
                VStack(alignment: .leading, spacing: rem(0.5)) { ForEach(Array(list.enumerated()), id: \.element.hash) { n, t in line(t, n == 0) } }.frame(width: rem(70), alignment: .leading)
            } else { Wait() }
        }
        .task(id: shown) { if shown { await load() } }
    }

    private func line(_ t: TorrServer.State, _ start: Bool) -> some View {
        let title = (t.title ?? "").isEmpty ? t.hash : t.title!.replacingOccurrences(of: "[KinoGo] ", with: ""), known = lib.history.first { $0.hash?.lowercased() == t.hash.lowercased() }
        let live = !["Torrent in db", "Torrent closed", nil].contains(t.stat_string)
        let own = (t.poster ?? "").hasPrefix("/img/") || (t.poster ?? "").hasPrefix("http") ? URL(string: API.shared.absolute(t.poster!)) : nil
        return HStack(spacing: rem(0.6)) {
            Press(start: start, action: {
                shell.open(bare: true) { LaunchView(launch: Launch(item: known?.item ?? Item(id: .number(0), type: "movie", title: title),
                                                                  release: Release(hash: t.hash, title: title), season: known?.season, episode: known?.episode, hash: t.hash)) }
            }) { on in
                HStack(spacing: rem(1)) {
                    Picture(url: own ?? API.shared.image((known?.item ?? guessed[t.hash])?.poster, "w185")).frame(width: rem(3), height: rem(4.5)).background(Color.surface2).clipShape(RoundedRectangle(cornerRadius: rem(0.35)))
                    VStack(alignment: .leading, spacing: rem(0.3)) {
                        Text(title).font(.kg(1.05)).lineLimit(1)
                        HStack(spacing: rem(0.4)) {
                            Circle().fill(live ? Color.good : .muted).frame(width: rem(0.6), height: rem(0.6))
                            Text([Self.words[t.stat_string ?? ""] ?? t.stat_string ?? "", (t.torrent_size ?? 0) > 0 ? Say.size(t.torrent_size!) : "", live && (t.active_peers ?? 0) > 0 ? "пиров \(t.active_peers!)" : ""]
                                .filter { !$0.isEmpty }.joined(separator: " · ")).font(.kg(0.9)).foregroundStyle(on ? Color.onFocusSoft : .muted)
                        }
                    }
                    Spacer(minLength: 0)
                }
                .padding(.horizontal, rem(1)).padding(.vertical, rem(0.6)).foregroundStyle(on ? Color.onFocus : Color.ink).background(on ? Color.ink : .surface, in: RoundedRectangle(cornerRadius: rem(0.6)))
            }
            Pill(text: "Удалить") {
                shell.open {
                    Ask(title: "Удалить из TorrServer?", note: title + "\nРаздача уйдёт из вашего TorrServer.", yes: "Удалить") {
                        Task {
                            do { try await TorrServer.shared.remove(t.hash) } catch { shell.say("Не удалилось: " + error.localizedDescription) }
                            await load()
                        }
                    }
                }
            }
        }
        .focusSection()
    }

    private func load() async {
        do {
            let l = try await TorrServer.shared.list()
            list = l
            error = ""
            for t in l where (t.poster ?? "").isEmpty && guessed[t.hash] == nil && !lib.history.contains(where: { $0.hash?.lowercased() == t.hash.lowercased() }) {
                let g = Self.guess(t.title ?? "")
                guard g.0.count >= 2, let found = try? await API.shared.search(g.0).filter({ $0.poster != nil }) else { continue }
                guessed[t.hash] = found.first { $0.isSeries == g.1 } ?? found.first
            }
        } catch {
            if !Task.isCancelled { self.error = error.localizedDescription }
        }
    }

    /// A release's name as a search: cut before its season, year or quality; and whether it reads as a series.
    private static func guess(_ title: String) -> (String, Bool) {
        let t = title.replacingOccurrences(of: #"^\[KinoGo\]\s*"#, with: "", options: .regularExpression).replacingOccurrences(of: #"[._]+"#, with: " ", options: .regularExpression)
        let way: String.CompareOptions = [.regularExpression, .caseInsensitive]
        let tv = t.range(of: #"\bS\d{1,2}(E\d{1,3})?\b|сезон|\bseason\b"#, options: way) != nil
        var q = t.components(separatedBy: " / ")[0]
        if let sp = q.firstIndex(of: " "), // past the first word: a title may be a year itself
           let r = q.range(of: #"[\[(]|\bS\d{1,2}(E\d{1,3})?\b|\b(19|20)\d{2}\b|\b(2160|1080|720|480)[pi]\b|\b(WEB|BDRip|BluRay|HDTV|Remux|UHD|4K)\b|сезон|\bseason\b"#, options: way, range: sp..<q.endIndex) {
            q = String(q[..<r.lowerBound])
        }
        return (q.trimmingCharacters(in: CharacterSet(charactersIn: " -–:,")), tv)
    }
}

// MARK: the status

struct StatusView: View {
    private static let widths: [CGFloat] = [10, 16, 12.5, 12, 10, 7.5]
    @EnvironmentObject private var health: Health
    @EnvironmentObject private var app: AppState
    @Environment(\.shown) private var shown
    @State private var list: [TorrServer.State] = []
    @State private var asked = false

    var body: some View {
        Page {
            head("Трекеры")
            let l = health.trackers.filter { $0.enabled != false }
            if l.isEmpty { if !asked { Wait() } } else {
                VStack(alignment: .leading, spacing: rem(0.35)) {
                    cells(["Трекер", "Адрес", "Состояние", "Последний успех", "В мастер-базе", "Здесь", "Ошибка"]).foregroundStyle(Color.muted).padding(.horizontal, rem(0.9))
                    ForEach(Array(l.enumerated()), id: \.element.id) { n, t in
                        let s = t.state
                        row(n == 0) { on in
                            cells([t.name, (t.site ?? "").replacingOccurrences(of: #"^https?://|/$"#, with: "", options: .regularExpression), s.0, t.last_ok.map(Self.ago) ?? "ещё не было", t.master.map(Self.number) ?? "—",
                                   Self.number(t.kept ?? 0), (t.consecutive_fails ?? 0) > 0 ? Self.said(t.last_error ?? "") : ""], [1: .muted, 2: s.1, 6: .muted], on).padding(.vertical, rem(0.35))
                        }
                    }
                }
            }
            head("TorrServer").padding(.top, rem(1.5))
            if let s = health.server {
                Text(s.error.isEmpty ? s.url + " · " + s.version : s.error).foregroundStyle(s.error.isEmpty ? Color.muted : .bad).padding(.bottom, rem(0.8))
            } else { Wait() }
            VStack(alignment: .leading, spacing: rem(0.35)) {
                ForEach(list.prefix(10), id: \.hash) { t in
                    row(false) { _ in
                        HStack(spacing: rem(1)) {
                            Text(t.title ?? t.hash)
                            Spacer(minLength: 0)
                            Text(TorrentsView.words[t.stat_string ?? ""] ?? t.stat_string ?? "").frame(width: rem(12), alignment: .leading)
                            Text((t.active_peers ?? 0) > 0 ? "пиров \(t.active_peers!)" : "").frame(width: rem(8), alignment: .leading)
                            Text((t.download_speed ?? 0) > 0 ? Say.speed(t.download_speed!) : "").frame(width: rem(9), alignment: .leading)
                        }
                    }
                }
            }
            if app.auth?.user?.admin == true, !health.trackers.isEmpty || asked { ServerStatus() }
        }
        .task(id: shown) {
            while shown, !Task.isCancelled {
                await health.check()
                asked = true
                list = ((try? await TorrServer.shared.list()) ?? []).filter { !["Torrent in db", "Torrent closed", nil].contains($0.stat_string) }
                try? await Task.sleep(for: .seconds(5))
            }
        }
    }

    private func head(_ t: String) -> some View { Text(t).font(.kg(1.4, 700)).padding(.bottom, rem(0.8)) }

    private func row<C: View>(_ start: Bool, @ViewBuilder _ c: @escaping (Bool) -> C) -> some View {
        Press(start: start, action: {}) { on in
            c(on).lineLimit(1).padding(.horizontal, rem(0.9)).frame(minHeight: rem(2.55)).frame(maxWidth: .infinity, alignment: .leading)
                .foregroundStyle(on ? Color.onFocus : Color.ink).background(on ? Color.ink : Color.veil.opacity(0.04), in: RoundedRectangle(cornerRadius: rem(0.7)))
        }
    }

    private func cells(_ t: [String], _ colors: [Int: Color] = [:], _ on: Bool = false) -> some View {
        HStack(spacing: 0) {
            ForEach(Array(t.enumerated()), id: \.offset) { n, x in
                let c = Text(x).foregroundStyle(on ? Color.onFocus : colors[n] ?? .primary).lineLimit(n == 6 ? 3 : 1)
                if n < Self.widths.count { c.frame(width: rem(Self.widths[n]), alignment: .leading) } else { c.frame(maxWidth: .infinity, alignment: .leading) }
            }
        }
    }

    /// A tracker's error as a viewer reads it.
    private static func said(_ e: String) -> String {
        let l = e.lowercased()
        for (p, s) in [("captcha: the site", "сайт просит код с картинки: сутки ищем только по базе"),
                       (#"connection reset|broken pipe|eof\b"#, "сайт оборвал соединение"),
                       ("timeout|deadline exceeded", "сайт не ответил вовремя"),
                       ("no such host|server misbehaving", "адрес сайта не находится (DNS)"),
                       ("connection refused", "сайт отказал в соединении"),
                       ("session rejected|cookie expired|login|авториз", "сайт не принял вход — обновите cookie или пароль в «Настройки → Трекеры»"),
                       ("x509|certificate|tls", "ошибка сертификата сайта"),
                       ("cloudflare|challenge|firefox", "Cloudflare не пропустил браузер сервера"),
                       ("http 429|too many", "сайт просит подождать: слишком много запросов"),
                       ("http 403|forbidden", "сайт закрыл доступ (403)"),
                       (#"http 5\d\d"#, "ошибка на стороне сайта")] where l.range(of: p, options: .regularExpression) != nil { return s }
        return e
    }

    private static func number(_ n: Int) -> String { n.formatted(.number.locale(Locale(identifier: "ru_RU"))) }

    private static func ago(_ iso: String) -> String {
        let f = ISO8601DateFormatter()
        let d = f.date(from: iso.replacingOccurrences(of: #"\.\d+"#, with: "", options: .regularExpression))
        guard let s = d.map({ -$0.timeIntervalSinceNow }) else { return "—" }
        if s < 90 { return "только что" }
        if s < 5400 { return "\(Int((s / 60).rounded())) мин назад" }
        if s < 129600 { return "\(Int((s / 3600).rounded())) ч назад" }
        return "\(Int((s / 86400).rounded())) дн назад"
    }
}

private extension Health.Tracker {
    /// Works · fails now and then · does not answer · not asked yet.
    var state: (String, Color) {
        let n = consecutive_fails ?? 0
        if let r = rest_until, let d = ISO8601DateFormatter().date(from: r.replacingOccurrences(of: #"\.\d+"#, with: "", options: .regularExpression)), d > Date() { return ("на паузе", .accent) }
        if n >= 3 { return ("не отвечает", .bad) }
        if n > 0 { return ("сбоит", .accent) }
        return last_ok == nil && (searches ?? 0) == 0 ? ("ещё не спрашивали", .muted) : ("работает", .good)
    }
}

/// The server's own part, an admin's: the cache, the tracks, the catalog, the times.
private struct ServerStatus: View {
    private struct Cache: Decodable {
        struct Space: Decodable {
            var namespace: String
            var entries: Double?
            var bytes: Double?
            var hits: Double?
            var stale: Double?
            var fallback: Double?
            var fetches: Double?
            var errors: Double?
        }

        var memory_bytes: Double?
        var memory_entries: Double?
        var disk_quota: Double?
        var data_bytes: Double?
        var free_bytes: Double?
        var parts: [String: Double]?
        var namespaces: [Space]?
    }

    private struct Counts: Decodable {
        var probes: Double?
        var audio: Double?
        var subs: Double?
    }

    private struct Probes: Decodable {
        var probes: Double?
        var audio: Double?
        var subs: Double?
        var master: Counts?
        var here: Counts { Counts(probes: probes, audio: audio, subs: subs) }
    }

    private struct Base: Decodable {
        var movies: Double?
        var shows: Double?
        var seasons: Double?
        var episodes: Double?
        var people: Double?
        var markers: Double?
        var error: String?
    }

    private struct Times: Decodable {
        struct Call: Decodable {
            var name: String
            var n: Double
            var p50: Double
            var p95: Double
            var max: Double
            var slow: Double?
        }

        var since: Double
        var routes: [Call]?
        var calls: [Call]?
    }

    private struct Tile: Identifiable {
        var id: String
        var value: String
        var note: String
        var bar: (part: Double, all: Double, note: String)?
        var warn = false
    }

    @Environment(\.shown) private var shown
    @EnvironmentObject private var shell: Shell
    @State private var cache: Cache?
    @State private var probes: Probes?
    @State private var base: Base?
    @State private var master: Master?
    @State private var times: Times?
    @State private var refused: Set<String> = [] // what the server does not show: its place goes

    var body: some View {
        VStack(alignment: .leading, spacing: rem(0.8)) {
            head("Кеш")
            if let c = cache {
                Text("Сверх предела кеша удаляется то, что давно не открывали; «отдано из кеша» и «скачано» — с запуска сервера.").foregroundStyle(Color.muted)
                let t = Self.parts(c), g = Self.spaces(c)
                tiles(t, t.count)
                tiles(g, g.count <= 6 ? g.count : (g.count + 1) / 2)
            } else { Wait() }
            head("Дорожки")
            if let p = probes {
                if (p.probes ?? 0) == 0, (p.master?.probes ?? 0) == 0 { Text("Дорожки ещё не разбирались").foregroundStyle(Color.muted) } else { tiles(Self.tracks(p), 3) }
            } else { Wait() }
            head("Каталог")
            if let b = base {
                tiles([Tile(id: "Фильмы", value: Self.n(b.movies), note: "в мастер-базе"),
                       Tile(id: "Сериалы", value: Self.n(b.shows), note: "сезонов " + Self.n(b.seasons)),
                       Tile(id: "Серии", value: Self.n(b.episodes), note: "названия, описания, даты"),
                       Tile(id: "Персоны", value: Self.n(b.people), note: "актёры и создатели"),
                       Tile(id: "Тайминги заставок", value: Self.n(b.markers), note: "для «Пропустить заставку»")], 3)
                if master != nil || refused.contains("master") { source(b) }
            } else if !refused.contains("base") { Wait() }
            head("Скорость")
            if let t = times {
                Text("С запуска сервера или сброса (\(Self.ago(t.since))), больше всего времени — сверху; медленные — дольше 2 с").foregroundStyle(Color.muted)
                Pill(text: "Сбросить") {
                    Task {
                        do {
                            try await API.shared.send("DELETE", "/api/timings")
                            times = try await API.shared.get("/api/timings")
                        } catch { shell.say("Не удалось сбросить: " + error.localizedDescription) }
                    }
                }
                table("Ответы сервера", t.routes ?? [])
                table("Запросы наружу", t.calls ?? [])
            } else { Wait() }
        }
        .task(id: shown) {
            while shown, !Task.isCancelled {
                await load()
                try? await Task.sleep(for: .seconds(5))
            }
        }
    }

    private func load() async {
        async let c: Cache? = try? await API.shared.get("/api/cache/stats")
        async let p: Probes? = try? await API.shared.get("/m/torrserver/probes/count")
        async let t: Times? = try? await API.shared.get("/api/timings")
        async let b: Base? = ask("base", "/m/kinodb/status")
        async let m: Master? = ask("master", "/m/kinoapi/settings")
        // one that failed keeps what came last
        if let c = await c { cache = c }
        if let p = await p { probes = p }
        if let t = await t { times = t }
        let nb = await b, nm = await m
        if nb != nil || refused.contains("base") { base = nb }
        if nm != nil || refused.contains("master") { master = nm }
    }

    private func ask<T: Decodable>(_ k: String, _ path: String) async -> T? {
        do {
            let v: T = try await API.shared.get(path)
            refused.remove(k)
            return v
        } catch {
            if let s = (error as? APIError)?.status, (400..<500).contains(s) { refused.insert(k) }
            return nil
        }
    }

    // MARK: what is told

    private static func parts(_ c: Cache) -> [Tile] {
        let p = c.parts ?? [:], data = c.data_bytes ?? 0, free = c.free_bytes ?? 0
        var out = [Tile(id: "Папка данных", value: size(data), note: "всё, что хранит сервер", bar: free > 0 ? (data, data + free, "свободно " + size(free)) : nil)]
        for (k, l, note) in [("users", "Пользователи", "закладки, история, устройства, настройки"), ("trackers", "Индекс раздач", "раздачи трекеров"), ("kinodb", "KinoDB", "база фильмов и сериалов")] {
            if let v = p[k], v > 0 { out.append(Tile(id: l, value: size(v), note: note)) }
        }
        if let v = p["cache"], v > 0 {
            let q = c.disk_quota ?? 0
            out.append(Tile(id: "Кеш на диске", value: size(v), note: "картинки, .torrent, ответы сайтов — удалится без потерь", bar: q > 0 ? (v, q, "предел " + size(q)) : nil))
        }
        return out + [Tile(id: "Кеш в памяти", value: size(c.memory_bytes ?? 0), note: n(c.memory_entries) + " записей · самое частое")]
    }

    /// The cache by what it keeps: a tracker's searches or .torrent files counted together.
    private static func spaces(_ c: Cache) -> [Tile] {
        var got: [String: (entries: Double, bytes: Double, served: Double, fetched: Double, errors: Double)] = [:]
        for s in c.namespaces ?? [] {
            var g = got[group(s.namespace)] ?? (0, 0, 0, 0, 0)
            g.entries += s.entries ?? 0
            g.bytes += s.bytes ?? 0
            g.served += (s.hits ?? 0) + (s.stale ?? 0) + (s.fallback ?? 0)
            g.fetched += s.fetches ?? 0
            g.errors += s.errors ?? 0
            got[group(s.namespace)] = g
        }
        return got.filter { $0.value.entries > 0 || $0.value.served > 0 || $0.value.fetched > 0 }.sorted { ($0.value.bytes, $1.key) > ($1.value.bytes, $0.key) }.map { k, g in
            let note = ["записей " + n(g.entries), "скачано " + n(g.fetched), g.errors > 0 ? "ошибок " + n(g.errors) : ""].filter { !$0.isEmpty }.joined(separator: " · ")
            return Tile(id: k, value: size(g.bytes), note: note, bar: g.served + g.fetched > 0 ? (g.served, g.served + g.fetched, "отдано из кеша " + n(g.served)) : nil, warn: g.errors > 0)
        }
    }

    private static func group(_ s: String) -> String {
        if s.hasPrefix("trackers/search/") { return "Поиск по трекерам" }
        if s.hasPrefix("trackers/files/") { return ".torrent-файлы раздач" }
        return ["tmdb/img": "Картинки TMDB", "tmdb/api": "Ответы TMDB", "ratings/kp": "Кинопоиск: карточки и рейтинги", "ratings/kpimg": "Кинопоиск: картинки", "radio/logo": "Логотипы радио"][s] ?? s
    }

    /// The master's counts big, this server's in the note; without a master, this server's own.
    private static func tracks(_ p: Probes) -> [Tile] {
        func per(_ v: Double?, _ c: Counts) -> String {
            guard let all = c.probes, all > 0 else { return "" }
            return " · в среднем " + String(format: "%.1f", (v ?? 0) / all).replacingOccurrences(of: ".", with: ",") + " на раздачу"
        }
        func tile(_ l: String, _ what: String, _ f: KeyPath<Counts, Double?>, _ mean: Bool) -> Tile {
            let here = p.here
            if let m = p.master { return Tile(id: l, value: n(m[keyPath: f]), note: "в мастер-базе · здесь " + n(here[keyPath: f]) + (mean ? per(m[keyPath: f], m) : "")) }
            return Tile(id: l, value: n(here[keyPath: f]), note: what + (mean ? per(here[keyPath: f], here) : ""))
        }
        return [tile("Раздачи", "с разобранными дорожками", \.probes, false), tile("Звук", "озвучки и языки", \.audio, true), tile("Субтитры", "дорожки субтитров", \.subs, true)]
    }

    // MARK: how it looks

    private func head(_ t: String) -> some View { Text(t).font(.kg(1.4, 700)).padding(.top, rem(1.5)) }

    private func tiles(_ l: [Tile], _ cols: Int) -> some View {
        let w = PosterTile.fit(CGFloat(max(1, cols)), 0.8)
        return VStack(alignment: .leading, spacing: rem(0.8)) {
            ForEach(Array(stride(from: 0, to: l.count, by: max(1, cols))), id: \.self) { n in
                HStack(alignment: .top, spacing: rem(0.8)) { ForEach(l[n..<min(n + cols, l.count)]) { tile($0, w) } }.fixedSize(horizontal: false, vertical: true).focusSection()
            }
        }
    }

    private func tile(_ t: Tile, _ w: CGFloat) -> some View {
        Press(action: {}) { on in
            VStack(alignment: .leading, spacing: rem(0.3)) {
                Text(t.id.uppercased()).font(.kg(0.8, 600)).foregroundStyle(on ? Color.onFocusSoft : .muted).lineLimit(2)
                Text(t.value).font(.kg(1.7, 800)).lineLimit(1).minimumScaleFactor(0.6)
                if let b = t.bar {
                    let part = b.all > 0 ? min(1, b.part / b.all) : 0
                    Capsule().fill((on ? Color.onFocus : .veil).opacity(0.15)).frame(height: rem(0.4))
                        .overlay(alignment: .leading) { GeometryReader { g in Capsule().fill(Color.accent).frame(width: g.size.width * part) } }
                    HStack(alignment: .top) {
                        Text(b.note)
                        Spacer(minLength: rem(0.4))
                        Text(Self.share(b.part, b.all)).fixedSize()
                    }
                    .font(.kg(0.82)).foregroundStyle(on ? Color.onFocusSoft : .muted)
                }
                Text(t.note).font(.kg(0.82)).foregroundStyle(t.warn && !on ? Color.accent : on ? .onFocusSoft : .muted).fixedSize(horizontal: false, vertical: true)
            }
            .multilineTextAlignment(.leading).padding(.horizontal, rem(1.1)).padding(.vertical, rem(0.9)).frame(width: rem(w), alignment: .leading).frame(maxHeight: .infinity, alignment: .topLeading)
            .foregroundStyle(on ? Color.onFocus : .ink).background(on ? Color.ink : .surface, in: RoundedRectangle(cornerRadius: rem(0.9)))
        }
    }

    /// Where the catalog comes from; OK opens its settings.
    private func source(_ b: Base) -> some View {
        let set = master?.on == true, error = (master?.status?.error ?? "").nonempty ?? (b.error ?? "").nonempty, good = set && error == nil
        return Press(action: { shell.settings(.sync) }) { on in
            HStack(spacing: rem(1)) {
                Text("Мастер-база").font(.kg(1, 700)).frame(width: rem(12), alignment: .leading)
                Text(!set ? "не настроена" : good ? "работает" : "ошибка").foregroundStyle(on ? Color.onFocus : good ? .good : .bad).frame(width: rem(10), alignment: .leading)
                Text(!set ? "Администрирование → Мастер-база: адрес и ключ API" : error ?? (master?.url ?? "").replacingOccurrences(of: "^https?://", with: "", options: .regularExpression))
                    .foregroundStyle(on ? Color.onFocusSoft : .muted).lineLimit(2)
                Spacer(minLength: 0)
                Text("Настроить").font(.kg(1, 600))
            }
            .padding(.horizontal, rem(1.1)).padding(.vertical, rem(0.7)).frame(maxWidth: .infinity, alignment: .leading)
            .foregroundStyle(on ? Color.onFocus : .ink).background(on ? Color.ink : .surface, in: RoundedRectangle(cornerRadius: rem(0.9)))
        }
    }

    @ViewBuilder private func table(_ title: String, _ l: [Times.Call]) -> some View {
        if !l.isEmpty {
            VStack(alignment: .leading, spacing: rem(0.35)) {
                line([title, "Запросов", "Медиана", "95%", "Дольше всех", "Медленных"]).foregroundStyle(Color.muted).padding(.horizontal, rem(0.9))
                ForEach(l.prefix(15), id: \.name) { r in
                    let slow = r.slow ?? 0
                    Press(action: {}) { on in
                        line([r.name, Self.n(r.n), Self.time(r.p50), Self.time(r.p95), Self.time(r.max), slow > 0 ? Self.n(slow) : "—"], on ? [:] : [3: r.p95 >= 2000 ? .accent : .ink, 5: slow > 0 ? .accent : .muted])
                            .padding(.horizontal, rem(0.9)).frame(height: rem(2.55)).foregroundStyle(on ? Color.onFocus : .ink)
                            .background(on ? Color.ink : Color.veil.opacity(0.04), in: RoundedRectangle(cornerRadius: rem(0.7)))
                    }
                }
            }
            .padding(.top, rem(0.6))
        }
    }

    private func line(_ t: [String], _ colors: [Int: Color] = [:]) -> some View {
        HStack(spacing: 0) {
            ForEach(Array(t.enumerated()), id: \.offset) { n, x in
                let c = Text(x).foregroundStyle(colors[n].map { AnyShapeStyle($0) } ?? AnyShapeStyle(.primary)).lineLimit(1)
                if n == 0 { c.frame(maxWidth: .infinity, alignment: .leading) } else { c.frame(width: rem(9.5), alignment: .leading) }
            }
        }
    }

    private static func n(_ v: Double?) -> String { Int(v ?? 0).formatted(.number.locale(Locale(identifier: "ru_RU"))) }

    private static func size(_ b: Double) -> String {
        let mb = b / 1_048_576
        return mb >= 1024 ? String(format: "%.1f ГБ", mb / 1024) : mb >= 10 ? String(format: "%.0f МБ", mb) : mb >= 1 ? String(format: "%.1f МБ", mb) : String(format: "%.0f КБ", b / 1024)
    }

    private static func share(_ a: Double, _ b: Double) -> String {
        guard b > 0 else { return "0 %" }
        let p = a / b * 100
        return (p < 1 ? String(format: "%.1f", p).replacingOccurrences(of: ".", with: ",") : String(Int(p.rounded()))) + " %"
    }

    private static func time(_ x: Double) -> String { x >= 1000 ? String(format: "%.1f с", x / 1000).replacingOccurrences(of: ".", with: ",") : "\(Int(x.rounded())) мс" }

    private static func ago(_ t: Double) -> String {
        let s = Date().timeIntervalSince1970 - t
        return s < 90 ? "только что" : s < 5400 ? "\(Int((s / 60).rounded())) мин назад" : s < 129600 ? "\(Int((s / 3600).rounded())) ч назад" : "\(Int((s / 86400).rounded())) дн назад"
    }
}
