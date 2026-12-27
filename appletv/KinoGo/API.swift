import Foundation

struct APIError: LocalizedError {
    var message: String
    var status: Int
    var body: Data = Data()

    var errorDescription: String? { message }
}

extension Notification.Name {
    /// The session is gone, or another user's: who this device is now is asked again (AppState).
    static let kinoAuth = Notification.Name("kino-auth")
}

/// The KinoGo server's API: the same one the web client uses. The session and the device live in cookies.
final class API {
    static let shared = API()
    static let defaultServer = "https://kinom.net"
    static var version: String { Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "0" }

    private let session: URLSession
    private(set) var base: URL

    private init() {
        let c = URLSessionConfiguration.default
        c.timeoutIntervalForRequest = 40
        c.requestCachePolicy = .useProtocolCachePolicy
        c.urlCache = URLCache(memoryCapacity: 64 << 20, diskCapacity: 300 << 20)
        // by this name the server knows a TV's app (core/devices.go)
        c.httpAdditionalHeaders = ["User-Agent": "KinoGo/\(API.version) (Apple TV; tvOS)", "X-KinoGo": "1", "Accept-Language": "ru"]
        session = URLSession(configuration: c)
        base = URL(string: UserDefaults.standard.string(forKey: "server") ?? "") ?? URL(string: API.defaultServer)!
    }

    /// The address as typed («kino.example.com», «192.168.1.20:9118»): the first of https and http where KinoGo answers.
    func use(server typed: String) async throws {
        var s = typed.trimmingCharacters(in: .whitespacesAndNewlines)
        while s.hasSuffix("/") { s.removeLast() }
        guard !s.isEmpty else { throw APIError(message: "Впишите адрес сервера", status: 0) }
        let tries = s.contains("://") ? [s] : ["https://" + s, "http://" + s]
        for t in tries {
            guard let u = URL(string: t), u.host != nil else { continue }
            var r = URLRequest(url: u.appendingPathComponent("api/auth"))
            r.timeoutInterval = 8
            guard let (data, _) = try? await session.data(for: r), (try? JSONDecoder().decode(AuthState.self, from: data)) != nil else { continue }
            base = u
            UserDefaults.standard.set(t, forKey: "server")
            return
        }
        throw APIError(message: "По этому адресу KinoGo не отвечает", status: 0)
    }

    func url(_ path: String, _ query: [String: String] = [:]) -> URL {
        var c = URLComponents(string: base.absoluteString + path)!
        if !query.isEmpty {
            c.queryItems = (c.queryItems ?? []) + query.sorted { $0.key < $1.key }.map { URLQueryItem(name: $0.key, value: $0.value) }
            // a «+» in a query is a space to the server
            c.percentEncodedQuery = c.percentEncodedQuery?.replacingOccurrences(of: "+", with: "%2B")
        }
        return c.url!
    }

    /// A link of the server's as others take it (TorrServer gets whole addresses).
    func absolute(_ link: String) -> String {
        link.hasPrefix("/") ? base.absoluteString + link : link
    }

    /// A picture through the server; path: TMDB's («/abc.jpg») or the server's own («/m/…»).
    func image(_ path: String?, _ size: String) -> URL? {
        guard let path, !path.isEmpty else { return nil }
        if path.hasPrefix("/m/") { return url(path) }
        if path.hasPrefix("http") { return URL(string: path) }
        return url("/img/\(size)\(path)")
    }

    func raw(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        do {
            let (data, r) = try await session.data(for: request)
            return (data, r as! HTTPURLResponse)
        } catch let e as URLError where e.code != .cancelled {
            throw APIError(message: "Сервер KinoGo не отвечает: " + e.localizedDescription, status: 0)
        }
    }

    @discardableResult
    func send(_ method: String, _ path: String, query: [String: String] = [:], body: Any? = nil) async throws -> Data {
        var r = URLRequest(url: url(path, query))
        r.httpMethod = method
        if let body {
            r.httpBody = try JSONSerialization.data(withJSONObject: body)
            r.setValue("application/json", forHTTPHeaderField: "Content-Type")
        }
        let (data, h) = try await raw(r)
        try API.check(data, h, path)
        return data
    }

    static func check(_ data: Data, _ h: HTTPURLResponse, _ path: String) throws {
        guard !(200..<300).contains(h.statusCode) else { return }
        if h.statusCode == 401 && !path.hasPrefix("/api/auth") { NotificationCenter.default.post(name: .kinoAuth, object: nil) }
        let said = (try? JSONSerialization.jsonObject(with: data) as? [String: Any])?["error"] as? String
        throw APIError(message: said ?? "Сервер ответил: HTTP \(h.statusCode)", status: h.statusCode, body: data)
    }

    func get<T: Decodable>(_ path: String, _ query: [String: String] = [:]) async throws -> T {
        try JSONDecoder().decode(T.self, from: await send("GET", path, query: query))
    }

    func post<T: Decodable>(_ path: String, _ body: Any) async throws -> T {
        try JSONDecoder().decode(T.self, from: await send("POST", path, body: body))
    }

    // MARK: the catalog

    func home(_ cat: String, genre: String = "", page: Int) async throws -> HomePage {
        try await get("/m/tmdb/home", ["cat": cat, "page": String(page)].merging(genre.isEmpty ? [:] : ["genre": genre]) { a, _ in a })
    }

    func row(_ cat: String, _ id: String, genre: String = "", page: Int) async throws -> ItemsPage {
        try await get("/m/tmdb/row", ["cat": cat, "genre": genre, "id": id, "page": String(page)])
    }

    func card(_ i: Item) async throws -> Card {
        if let kp = i.id.kp { return try await get("/m/ratings/kp/card/\(kp)", ["v": "2"]) }
        return try await get("/m/tmdb/card/\(i.type)/\(i.id)")
    }

    /// TMDB's card of a title whose card came from the base.
    func rest(_ i: Item) async throws -> Card { try await get("/m/tmdb/card/\(i.type)/\(i.id)", ["src": "tmdb"]) }

    func season(_ i: Item, _ n: Int) async throws -> [Episode] {
        let p: SeasonPage = try await get(i.id.kp.map { "/m/ratings/kp/season/\($0)/\(n)" } ?? "/m/tmdb/season/\(i.id)/\(n)")
        return p.episodes
    }

    func search(_ text: String) async throws -> [Item] {
        let l: [FoundTitle] = try await get("/m/kinodb/search", ["limit": "60", "q": text])
        return l.compactMap(\.item)
    }

    func next(_ ids: [ItemID]) async throws -> [String: NextEpisode] {
        ids.isEmpty ? [:] : try await get("/m/kinodb/next", ["ids": ids.map(\.description).joined(separator: ",")])
    }

    func markers(_ i: Item, season: Int?, episode: Int?, duration: Double) async throws -> Markers {
        var q = ["kind": i.isSeries ? "tv" : "movie", "season": String(season ?? 0), "episode": String(episode ?? 0), "duration": String(Int(duration))]
        if let kp = i.id.kp { q["kp"] = kp } else { q["tmdb"] = i.id.description }
        return try await get("/m/kinodb/markers", q)
    }

    func discover(_ kind: String, _ q: [String: String], page: Int) async throws -> ItemsPage {
        try await get("/m/tmdb/discover/" + kind, q.merging(["page": String(page)]) { a, _ in a })
    }

    func genres() async throws -> [String: [Genre]] { try await get("/m/tmdb/genres") }

    func collection(_ name: String, limit: Int) async throws -> [Item] {
        struct Answer: Decodable { var items: [Item] }
        let a: Answer = try await get("/m/ratings/kp/collection/" + name, ["limit": String(limit)])
        return a.items
    }

    struct Coming: Decodable {
        var item: Item
        var date: String

        private enum Keys: String, CodingKey { case date }

        init(from decoder: Decoder) throws {
            item = try Item(from: decoder)
            date = try decoder.container(keyedBy: Keys.self).decode(String.self, forKey: .date)
        }
    }

    func calendar(days: Int) async throws -> [Coming] { try await get("/m/kinodb/calendar", ["days": String(days), "known": "1"]) }

    func persons(page: Int) async throws -> Listed<Person> {
        struct Answer: Decodable {
            var persons: [Person]
            var more: Bool
            var pages: Int?
        }
        let a: Answer = try await get("/m/tmdb/persons", ["page": String(page)])
        return Listed(list: a.persons, more: a.more, pages: a.pages ?? 0)
    }

    func people(_ text: String) async throws -> [Person] {
        struct Found: Decodable {
            var tmdb: Int
            var ru: String?
            var en: String?
            var photo: String?
        }
        let l: [Found] = try await get("/m/kinodb/people", ["q": text])
        return l.map { Person(id: $0.tmdb, name: ($0.ru ?? "").isEmpty ? $0.en ?? "" : $0.ru!, photo: $0.photo) }
    }

    func person(_ id: Int) async throws -> PersonPage { try await get("/m/tmdb/person/\(id)") }
    func person(kp: String) async throws -> KPPerson { try await get("/m/ratings/kp/person/" + kp.replacingOccurrences(of: "kp-", with: "")) }

    struct About: Decodable {
        var facts: [Fact]?
        var person: KPPerson?
    }

    /// Kinopoisk's facts of a TMDB person, and their page there.
    func about(person id: Int) async throws -> About { try await get("/m/ratings/person-facts", ["tmdb": String(id), "name": "", "born": ""]) }

    private func ids(_ i: Item) -> [String: String] {
        var q = ["kind": i.isSeries ? "tv" : "movie"]
        if let kp = i.id.kp { q["kp"] = kp } else { q["tmdb"] = i.id.description }
        return q
    }

    func ratings(_ i: Item, imdb: String?) async throws -> Ratings {
        var q = ["v": "2"]
        if let imdb, !imdb.isEmpty { q["imdb"] = imdb }
        return try await get("/m/ratings/\(i.type)/\(i.id)", q)
    }

    func facts(_ i: Item, imdb: String?, kp: String? = nil) async throws -> [Fact] {
        struct Answer: Decodable { var facts: [Fact]? }
        var q = ids(i)
        if q["kp"] == nil { q["kp"] = kp }
        q["imdb"] = imdb
        let a: Answer = try await get("/m/ratings/facts", q)
        return a.facts ?? []
    }

    struct Trailer: Decodable, Hashable, Identifiable {
        var id: Int
        var name: String
    }

    func trailers(kp: String) async throws -> [Trailer] {
        struct Answer: Decodable { var trailers: [Trailer]? }
        let a: Answer = try await get("/m/ratings/kp/trailers/" + kp)
        return a.trailers ?? []
    }

    struct Reactions: Decodable {
        var cub: [String: Int]?
        var send: String?
    }

    func reactions(_ i: Item) async throws -> Reactions { try await get("/m/reactions/\(i.type)/\(i.id)") }
    func react(_ i: Item, _ kind: String, uid: String) async throws { try await send("POST", "/m/reactions/\(i.type)/\(i.id)/\(kind)", body: ["uid": uid]) }

    // MARK: live TV and radio

    func stations() async throws -> (list: [Station], genres: [String], off: Bool) {
        struct Answer: Decodable {
            var stations: [Station]?
            var genres: [String]?
            var off: Bool? // an admin has not let this user have it
        }
        let a: Answer = try await get("/m/radio/stations")
        return (a.stations ?? [], a.genres ?? [], a.off ?? false)
    }

    func channels(_ keys: [String]) async throws -> (groups: [String], list: [Channel]) {
        struct Answer: Decodable {
            var groups: [String]?
            var channels: [Channel]?
        }
        let a: Answer = try await get("/m/iptv/channels", ["keys": keys.joined(separator: ",")])
        return (a.groups ?? [], a.channels ?? [])
    }

    struct OnAir: Decodable {
        var now: Programme?
        var next: Programme?
    }

    func onAir(_ keys: [String]) async throws -> [String: OnAir] { try await get("/m/iptv/now", ["keys": keys.joined(separator: ",")]) }
    func guide(_ channel: String) async throws -> [Programme] { try await get("/m/iptv/guide/" + enc(channel)) }

    /// A channel's addresses, the ones to try in turn: the provider's own, then through the server.
    func stream(_ channel: String) async throws -> [URL] {
        struct Answer: Decodable {
            var url: String
            var direct: String?
        }
        let a: Answer = try await get("/m/iptv/play/" + enc(channel))
        var out: [URL] = []
        for s in [a.direct ?? "", a.url] where !s.isEmpty { if let u = URL(string: absolute(s)), !out.contains(u) { out.append(u) } }
        return out
    }

    private func enc(_ s: String) -> String { s.inPath }

    struct Source: Decodable {
        var key: String
        var channels: Int?
        var error: String?
        var loaded: Double?
        var loading: Bool?
    }

    func openPlaylist(_ url: String, _ epg: String) async throws -> Source { try await post("/m/iptv/open", ["url": url, "epg": epg]) }

    func sharedPlaylists() async throws -> [String] {
        struct Shared: Decodable {
            var key: String
            var url: String?
        }
        let l: [Shared] = try await get("/m/iptv/shared")
        return l.filter { ($0.url ?? "").isEmpty }.map(\.key)
    }

    // MARK: releases

    private func watchQuery(_ i: Item, imdb: String?, season: Int?, episode: Int?, prefs: WatchPrefs) -> [String: String] {
        var q = ["title": i.title, "original_title": i.original ?? "", "year": i.year ?? "", "serial": i.isSeries ? "1" : "0",
                 "max_res": String(prefs.maxRes), "min_seeders": String(prefs.minSeeders)]
        if let season { q["season"] = String(season) }
        if let episode { q["episode"] = String(episode) }
        if let kp = i.id.kp { q["kp"] = kp } else { q["tmdb"] = i.id.description }
        if let imdb, !imdb.isEmpty { q["imdb"] = imdb }
        if prefs.original { q["original"] = "1" }
        if prefs.threeD { q["3d"] = "1" }
        return q
    }

    /// The server's index: at once.
    func releases(_ i: Item, imdb: String?, season: Int?, episode: Int?, prefs: WatchPrefs, all: Bool = false) async throws -> WatchPart {
        var q = watchQuery(i, imdb: imdb, season: season, episode: episode, prefs: prefs)
        if all { q["all"] = "1" } // the ones that only look like it too
        return try await get("/m/watch/search", q)
    }

    /// What is known of the releases' files.
    func probes(_ list: [Release]) async throws -> Probes {
        try await post("/m/torrserver/probes", ["hashes": list.compactMap { $0.hash?.lowercased() }.filter { !$0.isEmpty }, "refs": list.map(\.ref)])
    }

    /// The trackers searched now: each one's releases as it answers.
    func live(_ i: Item, imdb: String?, season: Int?, episode: Int?, prefs: WatchPrefs) -> AsyncThrowingStream<WatchPart, Error> {
        var q = watchQuery(i, imdb: imdb, season: season, episode: episode, prefs: prefs)
        q["from"] = "live"
        q["stream"] = "1"
        let request = URLRequest(url: url("/m/watch/search", q), timeoutInterval: 90)
        return AsyncThrowingStream { out in
            let task = Task {
                do {
                    let (bytes, r) = try await session.bytes(for: request)
                    guard (r as? HTTPURLResponse)?.statusCode == 200 else { throw APIError(message: "Трекеры сейчас не отвечают", status: 0) }
                    for try await line in bytes.lines where line.hasPrefix("data: ") {
                        let p = try JSONDecoder().decode(WatchPart.self, from: Data(line.dropFirst(6).utf8))
                        if p.done == true { break }
                        out.yield(p)
                    }
                    out.finish()
                } catch {
                    out.finish(throwing: error)
                }
            }
            out.onTermination = { _ in task.cancel() }
        }
    }

    // MARK: logging in

    func auth() async throws -> AuthState { try await get("/api/auth") }
    // pin: the parents', out of a children's profile
    func pair(pin: String? = nil) async throws -> PairCode { try await post("/api/auth/pair", pin.map { ["pin": $0] } ?? [:]) }

    func paired(_ token: String) async throws -> String {
        struct State: Decodable { var state: String }
        let s: State = try await get("/api/auth/pair/" + token)
        return s.state
    }

    func login(_ name: String, _ password: String) async throws { try await send("POST", "/api/auth/login", body: ["name": name, "password": password]) }
    func guest(pin: String? = nil) async throws { try await send("POST", "/api/auth/guest", body: pin.map { ["pin": $0] } ?? [:]) }
    func signup(_ name: String, _ password: String) async throws { try await send("POST", "/api/auth/signup", body: ["name": name, "password": password]) }
    func setup(_ name: String, _ password: String, guest: Bool) async throws { try await send("POST", "/api/auth/setup", body: ["name": name, "password": password, "guest": guest]) }

    /// The login through the server's bot.
    struct TgState: Decodable {
        var on: Bool
        var auto: Bool? // new people come in without an admin
        var down: Bool? // set up, and Telegram takes it no more
    }

    func telegram() async throws -> TgState { try await get("/api/auth/telegram") }
    func telegramCode(pin: String?) async throws -> TgCode { try await post("/api/auth/telegram", pin.map { ["pin": $0] } ?? [:]) }

    func change(to name: String, pin: String?) async throws {
        var b = ["name": name]
        b["pin"] = pin
        try await send("POST", "/api/auth/switch", body: b)
    }

    func logout(pin: String?) async throws {
        try await send("POST", "/api/auth/logout", body: pin.map { ["pin": $0] } ?? [:])
    }
}

/// What the viewer set for releases (their settings in the web client).
struct WatchPrefs {
    var maxRes = 0
    var minSeeders = 0
    var original = false
    var threeD = false
}
