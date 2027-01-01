import Foundation

/// The viewer's TorrServer: the app talks to it itself, as the web client does (client/src/torr.ts); the server only
/// says where it is and picks the file.
@MainActor
final class TorrServer {
    static let shared = TorrServer()

    private struct Place: Decodable {
        var url: String
        var stream: String
        var auth: String?
        var rented: Bool?
    }

    private struct Where: Decodable {
        var url: String
        var stream: String
        var auth: String?
        var rented: Bool?
        var save_db: Bool?
        var backup: Place?
    }

    struct Target {
        var url: String
        var stream: String // the players' address, the login inside
        var auth: String?
        var rented = false // ts-gate stands before it
        var save = false
        var backup = false
    }

    struct State: Decodable {
        var hash: String
        var title: String?
        var poster: String?
        var torrent_size: Int64?
        var stat_string: String?
        var active_peers: Int?
        var connected_seeders: Int?
        var download_speed: Double?
        var preloaded_bytes: Double?
        var preload_size: Double?
        var loaded_size: Double?
        var file_stats: [File]?
    }

    struct File: Codable {
        var id: Int
        var path: String
        var length: Int64
    }

    /// Several big videos and no episode named: the viewer chooses.
    struct Choice: Error {
        var hash: String
        var files: [TorrentFile]
    }

    struct Playing {
        var hash: String
        var files: [TorrentFile]
        var file: TorrentFile
    }

    private let session: URLSession = {
        let c = URLSessionConfiguration.ephemeral
        c.timeoutIntervalForRequest = 60
        return URLSession(configuration: c)
    }()
    private var target: Target?
    private var chosen = Date.distantPast
    private var checked: Set<String> = []

    func reset() { target = nil }

    /// An answer that is not TorrServer's: another program stands at the address.
    private static func read<T: Decodable>(_ type: T.Type, from d: Data) throws -> T {
        do { return try JSONDecoder().decode(type, from: d) } catch { throw APIError(message: "TorrServer ответил непонятно", status: 0) }
    }

    // MARK: where it is

    /// This device's own one (set from the web client: Настройки → Устройства), else the user's; their backup when the
    /// first does not answer.
    func find() async throws -> Target {
        if let t = target, !t.backup || Date().timeIntervalSince(chosen) < 600 { return t }
        if let own = try? await deviceOwn() {
            target = own
            return own
        }
        let w: Where = try await API.shared.get("/m/torrserver/where")
        if w.url.isEmpty { throw APIError(message: "TorrServer не задан: задайте свой в Настройках → TorrServer", status: 503) }
        var t = Target(url: trim(w.url), stream: trim(w.stream), auth: w.auth, rented: w.rented ?? false, save: w.save_db ?? false)
        if let b = w.backup, !(await answers(t)) {
            let second = Target(url: trim(b.url), stream: trim(b.stream), auth: b.auth, rented: b.rented ?? false, save: t.save, backup: true)
            if await answers(second) { t = second }
        }
        target = t
        chosen = Date()
        return t
    }

    private func trim(_ s: String) -> String { s.hasSuffix("/") ? String(s.dropLast()) : s }

    private func deviceOwn() async throws -> Target? {
        await Device.shared.load()
        guard let ts = Device.shared.settings["device_ts"] as? [String: Any], let url = ts["url"] as? String, !url.isEmpty else { return nil }
        let user = ts["user"] as? String ?? "", password = ts["password"] as? String ?? ""
        let player = ts["player"] as? String ?? ""
        var c = URLComponents(string: player.isEmpty ? url : player)
        if !user.isEmpty {
            c?.user = user
            c?.password = password
        }
        return Target(url: trim(url), stream: trim(c?.string ?? url),
                      auth: user.isEmpty ? nil : "Basic " + Data("\(user):\(password)".utf8).base64EncodedString())
    }

    /// It is there: its version, or it asks for a login.
    private func answers(_ t: Target) async -> Bool {
        guard let r = request(t, "/echo", timeout: 3), let (_, h) = try? await session.data(for: r) else { return false }
        let code = (h as? HTTPURLResponse)?.statusCode ?? 0
        return code == 200 || code == 401
    }

    /// Whether it answers now.
    func alive() async -> Bool {
        guard let t = try? await find() else { return false }
        return await answers(t)
    }

    /// For the settings: its address and version, or what is wrong.
    func status() async -> String {
        do {
            let t = try await find()
            let host = URL(string: t.url)?.host ?? t.url
            guard let r = request(t, "/echo", timeout: 6), let (d, h) = try? await session.data(for: r) else { return "\(host) — не отвечает" }
            switch (h as? HTTPURLResponse)?.statusCode ?? 0 {
            case 200: return "\(host) — \(String(decoding: d, as: UTF8.self).trimmingCharacters(in: .whitespacesAndNewlines).prefix(40))"
            case 401: return "\(host) — просит логин и пароль"
            case let c: return "\(host) — HTTP \(c)"
            }
        } catch {
            return error.localizedDescription
        }
    }

    /// How one is seen from here.
    struct Seen {
        var url = ""
        var version = ""
        var error = ""
        var backup = false
        var words: String { error.isEmpty ? "Работает, " + version : "Не отвечает отсюда: " + error }
    }

    func look() async -> Seen {
        do { return await look(at: try await find()) } catch { return Seen(error: error.localizedDescription) }
    }

    /// The user's backup one (nil: none set).
    func lookBackup() async -> Seen? {
        guard let w: Where = try? await API.shared.get("/m/torrserver/where"), let b = w.backup else { return nil }
        return await look(at: Target(url: trim(b.url), stream: trim(b.stream), auth: b.auth, rented: b.rented ?? false, backup: true))
    }

    private func look(at t: Target) async -> Seen {
        var s = Seen(url: t.url, backup: t.backup)
        guard let r = request(t, "/echo", timeout: 6), let (d, h) = try? await session.data(for: r) else {
            s.error = "нет ответа"
            return s
        }
        switch (h as? HTTPURLResponse)?.statusCode ?? 0 {
        case 200: s.version = String(String(decoding: d, as: UTF8.self).trimmingCharacters(in: .whitespacesAndNewlines).prefix(40))
        case 401: s.error = "просит логин и пароль"
        case let c: s.error = "HTTP \(c)"
        }
        return s
    }

    /// Its own settings (the cache, the limits).
    func sets() async throws -> [String: Any] {
        guard let s = try JSONSerialization.jsonObject(with: await call(find(), "/settings", ["action": "get"])) as? [String: Any] else { throw APIError(message: "Ответ TorrServer не разобран", status: 0) }
        return s
    }

    func change(_ patch: [String: Any]) async throws -> [String: Any] {
        let t = try await find()
        guard let was = try JSONSerialization.jsonObject(with: await call(t, "/settings", ["action": "get"])) as? [String: Any] else { throw APIError(message: "Ответ TorrServer не разобран", status: 0) }
        _ = try await call(t, "/settings", ["action": "set", "sets": was.merging(patch) { _, b in b }])
        return try await sets()
    }

    // MARK: looking for one

    /// Its version when a TorrServer answers there; "" — it asks for a login; nil — none.
    nonisolated private static func echo(_ base: String, _ timeout: Double, _ s: URLSession) async -> String? {
        guard let u = URL(string: base + "/echo"), let (d, h) = try? await s.data(for: URLRequest(url: u, timeoutInterval: timeout)) else { return nil }
        let code = (h as? HTTPURLResponse)?.statusCode ?? 0, v = String(decoding: d.prefix(200), as: UTF8.self).trimmingCharacters(in: .whitespacesAndNewlines)
        if code == 401 { return "" }
        return code == 200 && !v.isEmpty && v.count < 64 && !v.hasPrefix("<") ? v : nil
    }

    /// An address as typed; without a scheme: the one where TorrServer answers.
    func scheme(_ typed: String) async -> String {
        var s = typed.trimmingCharacters(in: .whitespacesAndNewlines)
        while s.hasSuffix("/") { s.removeLast() }
        if s.isEmpty || s.contains("://") { return s }
        for u in ["http://" + s, "https://" + s] { if await Self.echo(u, 4, session) != nil { return u } }
        return "http://" + s
    }

    struct Found: Hashable {
        var url: String
        var version: String // "": it asks for a login
    }

    /// The ones in the home network: every address of this device's own /24.
    func scan() async -> [Found] {
        guard let own = Self.address(), let dot = own.lastIndex(of: ".") else { return [] }
        let c = URLSessionConfiguration.ephemeral
        c.httpMaximumConnectionsPerHost = 2
        let s = URLSession(configuration: c), net = own[..<dot]
        var bases = (1..<255).flatMap { ["http://\(net).\($0):8090", "http://\(net).\($0):8091"] }[...], out: [Found] = []
        await withTaskGroup(of: Found?.self) { g in
            func next() { if let b = bases.popFirst() { g.addTask { await Self.echo(b, 1.5, s).map { Found(url: b, version: $0) } } } }
            for _ in 0..<64 { next() }
            for await f in g {
                if let f { out.append(f) }
                next()
            }
        }
        s.invalidateAndCancel()
        return out.sorted { $0.url.localizedStandardCompare($1.url) == .orderedAscending }
    }

    /// This device's address at home.
    private static func address() -> String? {
        var l: UnsafeMutablePointer<ifaddrs>?
        guard getifaddrs(&l) == 0 else { return nil }
        defer { freeifaddrs(l) }
        var found: String?
        for p in sequence(first: l, next: { $0?.pointee.ifa_next }) {
            guard let i = p?.pointee, let a = i.ifa_addr, a.pointee.sa_family == UInt8(AF_INET), String(cString: i.ifa_name).hasPrefix("en") else { continue }
            var host = [CChar](repeating: 0, count: Int(NI_MAXHOST))
            guard getnameinfo(a, socklen_t(a.pointee.sa_len), &host, socklen_t(host.count), nil, 0, NI_NUMERICHOST) == 0 else { continue }
            let s = String(cString: host)
            if !s.hasPrefix("169.254.") { found = found ?? s }
        }
        return found
    }

    // MARK: its speed

    /// Mbit/s from it to this device, along the video's way.
    func speed() async throws -> Double {
        let t = try await find()
        return try await Self.speed(t.url, t.auth)
    }

    nonisolated static func speed(_ base: String, _ auth: String?) async throws -> Double {
        guard let u = URL(string: base + "/download/1000") else { throw APIError(message: "адрес не разобран", status: 0) }
        var r = URLRequest(url: u, cachePolicy: .reloadIgnoringLocalCacheData, timeoutInterval: 9)
        if let auth { r.setValue(auth, forHTTPHeaderField: "Authorization") }
        return try await Meter().run(r)
    }

    /// Counts what comes for seven seconds.
    private final class Meter: NSObject, URLSessionDataDelegate, @unchecked Sendable {
        private var bytes = 0.0, start: Date?, code = 0, said = Data() // the session's own queue is serial
        private var done: CheckedContinuation<Double, Error>?

        func run(_ r: URLRequest) async throws -> Double {
            let s = URLSession(configuration: .ephemeral, delegate: self, delegateQueue: nil), task = s.dataTask(with: r)
            defer { s.invalidateAndCancel() }
            return try await withTaskCancellationHandler {
                try await withCheckedThrowingContinuation { c in
                    done = c
                    task.resume()
                }
            } onCancel: { task.cancel() }
        }

        func urlSession(_ s: URLSession, dataTask: URLSessionDataTask, didReceive h: URLResponse, completionHandler: @escaping (URLSession.ResponseDisposition) -> Void) {
            code = (h as? HTTPURLResponse)?.statusCode ?? 0
            start = Date()
            completionHandler(.allow)
        }

        func urlSession(_ s: URLSession, dataTask: URLSessionDataTask, didReceive d: Data) {
            if code != 200 { return said.append(d) }
            bytes += Double(d.count)
            if let t = start, Date().timeIntervalSince(t) >= 7 { dataTask.cancel() }
        }

        func urlSession(_ s: URLSession, task: URLSessionTask, didCompleteWithError e: Error?) {
            let secs = start.map { Date().timeIntervalSince($0) } ?? 0
            if code == 200, bytes > 0, secs > 0 { done?.resume(returning: bytes * 8 / secs / 1e6) } else {
                let why = (try? JSONSerialization.jsonObject(with: said) as? [String: Any])?["error"] as? String // a rented server says why
                done?.resume(throwing: APIError(message: code == 401 ? "просит логин" : why ?? (code == 0 ? "не достать отсюда" : code == 200 ? "нет данных" : "HTTP \(code)"), status: code))
            }
            done = nil
        }
    }

    // MARK: requests

    private func request(_ t: Target, _ path: String, timeout: Double = 60) -> URLRequest? {
        guard let u = URL(string: t.url + path) else { return nil }
        var r = URLRequest(url: u, timeoutInterval: timeout)
        if let a = t.auth { r.setValue(a, forHTTPHeaderField: "Authorization") }
        return r
    }

    private func call(_ t: Target, _ path: String, _ body: [String: Any]) async throws -> Data {
        guard var r = request(t, path) else { throw APIError(message: "Адрес TorrServer не разобран", status: 0) }
        r.httpMethod = "POST"
        r.setValue("application/json", forHTTPHeaderField: "Content-Type")
        r.httpBody = try JSONSerialization.data(withJSONObject: body)
        let data: Data, h: URLResponse
        do {
            (data, h) = try await session.data(for: r)
        } catch let e as URLError where e.code != .cancelled {
            target = nil // the next try chooses again (the backup)
            throw APIError(message: "TorrServer не отвечает: " + e.localizedDescription, status: 0)
        }
        let code = (h as? HTTPURLResponse)?.statusCode ?? 0
        if code == 401 {
            target = nil // its login was changed: asked anew
            throw APIError(message: "TorrServer просит логин и пароль: задайте их в настройках KinoGo", status: 401)
        }
        let text = String(decoding: data.prefix(200), as: UTF8.self)
        if text.contains("BT client not connected") {
            throw APIError(message: "Торрент-клиент TorrServer не запущен: перезапустите TorrServer", status: code)
        }
        guard (200..<300).contains(code) else { throw APIError(message: "TorrServer: HTTP \(code) \(text)", status: code) }
        return data
    }

    /// TorrServer's fast reading breaks the video after a seek (client/src/torr.ts fastOff): turned off once.
    private func fastOff(_ t: Target) async {
        guard !checked.contains(t.url), !Library.shared.fastDone(t.url) else { return }
        checked.insert(t.url)
        guard let d = try? await call(t, "/settings", ["action": "get"]), var sets = try? JSONSerialization.jsonObject(with: d) as? [String: Any],
              sets["ResponsiveMode"] as? Bool == true else { return }
        sets["ResponsiveMode"] = false
        if (try? await call(t, "/settings", ["action": "set", "sets": sets])) != nil { Library.shared.setFastDone(t.url) }
    }

    func list() async throws -> [State] {
        let l = try Self.read([State]?.self, from: await call(find(), "/torrents", ["action": "list"]))
        return l ?? []
    }

    func remove(_ hash: String) async throws { _ = try await call(find(), "/torrents", ["action": "rem", "hash": hash]) }

    /// Kept in TorrServer's list, whatever the user's setting: added by hand, not to play now.
    func keep(_ r: Release, _ i: Item) async throws {
        var t = try await find()
        t.save = true
        _ = try await add(t, r, i, name: i.title + " — " + r.title)
    }

    /// A release's real tracks, read without playing it; the torrent goes away after, unless it was there before.
    func probe(_ r: Release, _ i: Item, season: Int?, episode: Int?) async throws -> Probe {
        var t = try await find()
        t.save = false
        let had = Set(try await list().map(\.hash))
        let hash = try await add(t, r, i, name: r.title)
        defer { if !had.contains(hash) { Task { _ = try? await call(t, "/torrents", ["action": "rem", "hash": hash]) } } }
        let deadline = Date().addingTimeInterval(45)
        var files: [File] = []
        while files.isEmpty {
            if Date() > deadline { throw APIError(message: "Раздача не отвечает: нет пиров", status: 504) }
            files = try Self.read(State.self, from: await call(t, "/torrents", ["action": "get", "hash": hash])).file_stats ?? []
            if files.isEmpty { try await Task.sleep(for: .seconds(1)) }
        }
        let l = files.map { ["id": $0.id, "path": $0.path, "length": $0.length] as [String: Any] }
        var body: [String: Any] = ["files": l]
        body["season"] = season
        body["episode"] = episode
        let p: Picked = try await API.shared.post("/m/torrserver/pick", body)
        while true {
            if let q = request(t, "/ffp/\(hash)/\(p.file)", timeout: 30), let (d, _) = try? await session.data(for: q),
               let j = try? JSONSerialization.jsonObject(with: d) as? [String: Any], j["streams"] != nil {
                return try await API.shared.post("/m/torrserver/probe", ["hash": hash, "ref": r.ref, "file": p.files.first { $0.id == p.file }?.name ?? "",
                                                                         "probe": j, "files": l])
            }
            if Date() > deadline { throw APIError(message: "Файл раздачи не читается", status: 504) }
            try await Task.sleep(for: .seconds(2.5))
        }
    }

    private func add(_ t: Target, _ r: Release, _ i: Item, name: String? = nil) async throws -> String {
        let link = r.link.isEmpty ? r.magnet ?? "" : API.shared.absolute(r.link)
        let d = try await call(t, "/torrents", ["action": "add", "link": link, "title": "[KinoGo] " + (name ?? i.title),
                                                "poster": API.shared.image(i.poster, "w342")?.absoluteString ?? "", "save_to_db": t.save])
        return try Self.read(State.self, from: d).hash
    }

    // MARK: playing

    /// Adds the release, waits for its files and picks the one to play. hash: a torrent added already; file: a choice
    /// made in fileOf's torrent.
    func open(_ r: Release, item: Item, season: Int?, episode: Int?, hash known: String? = nil, file: Int? = nil, fileOf: String? = nil,
              progress: (State) -> Void) async throws -> Playing {
        let t = try await find()
        await fastOff(t)
        let name = item.title + (season.map { " — Сезон \($0)" + (episode.map { ", серия \($0)" } ?? "") } ?? "")
        var hash = ""
        if let known { hash = known } else { hash = try await add(t, r, item, name: name) }
        var again = known == nil
        let deadline = Date().addingTimeInterval(45)
        var files: [File] = []
        while true {
            do {
                let s = try Self.read(State.self, from: await call(t, "/torrents", ["action": "get", "hash": hash]))
                progress(s)
                if let f = s.file_stats, !f.isEmpty {
                    files = f
                    break
                }
            } catch let e as APIError where !again && (e.status == 404 || e.status == 400) {
                again = true // it forgets a torrent nobody reads
                hash = try await add(t, r, item, name: name)
                continue
            }
            if Date() > deadline {
                _ = try? await call(t, "/torrents", ["action": "drop", "hash": hash])
                throw APIError(message: "Раздача не отвечает: нет пиров", status: 504)
            }
            try await Task.sleep(for: .milliseconds(700))
        }
        var body: [String: Any] = ["files": files.map { ["id": $0.id, "path": $0.path, "length": $0.length] as [String: Any] }, "ask": true]
        body["season"] = season
        body["episode"] = episode
        if let file, fileOf == nil || fileOf?.lowercased() == hash.lowercased() { body["file"] = file }
        do {
            let p: Picked = try await API.shared.post("/m/torrserver/pick", body)
            guard let f = p.files.first(where: { $0.id == p.file }) else { throw APIError(message: "В раздаче нет видео", status: 0) }
            return Playing(hash: hash, files: p.files, file: f)
        } catch let e as APIError {
            struct Offered: Decodable { var files: [TorrentFile] }
            let offered = (try? JSONDecoder().decode(Offered.self, from: e.body))?.files.filter(\.video) ?? []
            if !offered.isEmpty { throw Choice(hash: hash, files: offered.sorted(by: TorrentFile.byName)) }
            throw e
        }
    }

    /// A file's address for the player. A rented TorrServer takes the login as ?auth= (client/src/torr.ts videoSrc),
    /// a plain one in the address.
    func stream(_ hash: String, _ file: TorrentFile) async throws -> URL {
        let t = try await find()
        let name = file.name.addingPercentEncoding(withAllowedCharacters: .plain) ?? "video"
        var s = "/stream/\(name)?link=\(hash)&index=\(file.id)&play"
        if t.rented, let a = t.auth {
            let key = a.replacingOccurrences(of: "Basic ", with: "").replacingOccurrences(of: "+", with: "-")
                .replacingOccurrences(of: "/", with: "_").replacingOccurrences(of: "=", with: "")
            s = t.url + s + "&auth=" + key
        } else {
            s = t.stream + s
        }
        guard let u = URL(string: s) else { throw APIError(message: "Адрес видео не разобран", status: 0) }
        return u
    }

    /// The file's length, seconds, as TorrServer's ffprobe reads it (nil: it has none, or the file is slow).
    func duration(_ hash: String, _ file: Int) async -> Double? {
        struct Probe: Decodable {
            struct Format: Decodable { var duration: String? }
            var format: Format?
        }
        guard let t = try? await find(), let r = request(t, "/ffp/\(hash)/\(file)", timeout: 12), let (d, _) = try? await session.data(for: r),
              let p = try? JSONDecoder().decode(Probe.self, from: d) else { return nil }
        return p.format?.duration.flatMap(Double.init)
    }

    /// The tracks of what is being played, read in the background and kept on the server for everybody, unless somebody
    /// has done it already (client/src/torr.ts remember).
    func remember(_ p: Playing, ref: String) async {
        let hash = p.hash.lowercased()
        guard let had: Probes = try? await API.shared.post("/m/torrserver/probes", ["hashes": [hash], "refs": ref.isEmpty ? [] : [ref]]),
              had.hash?[hash] == nil, let t = try? await find() else { return }
        for n in 0..<24 {
            try? await Task.sleep(for: .seconds(n > 0 ? 5 : 3))
            guard let q = request(t, "/ffp/\(p.hash)/\(p.file.id)", timeout: 30), let (d, _) = try? await session.data(for: q),
                  let j = try? JSONSerialization.jsonObject(with: d) as? [String: Any], (j["streams"] as? [Any])?.isEmpty == false else { continue }
            let files = ((try? await state(p.hash))?.file_stats ?? []).map { ["id": $0.id, "path": $0.path, "length": $0.length] as [String: Any] }
            _ = try? await API.shared.send("POST", "/m/torrserver/probe", body: ["hash": p.hash, "ref": ref, "file": p.file.name, "probe": j, "files": files] as [String: Any])
            return
        }
    }

    /// The head of the file into TorrServer's buffer; answers when it is full. How long to wait is the caller's to say.
    func preload(_ p: Playing) async throws {
        let t = try await find()
        guard let r = request(t, "/stream/file?link=\(p.hash)&index=\(p.file.id)&preload", timeout: 600) else { return }
        let (_, h) = try await session.data(for: r)
        let code = (h as? HTTPURLResponse)?.statusCode ?? 0
        guard (200..<300).contains(code) else { throw APIError(message: "TorrServer: HTTP \(code)", status: code) }
    }

    func state(_ hash: String) async throws -> State {
        try Self.read(State.self, from: await call(find(), "/torrents", ["action": "get", "hash": hash]))
    }

    /// The torrent stops downloading; it stays in the list when the user keeps them.
    func drop(_ hash: String) async {
        guard let t = target else { return }
        _ = try? await call(t, "/torrents", ["action": "drop", "hash": hash])
    }
}

/// This device's own settings on the server (/api/device), as the web client keeps them: its TorrServer (device_ts), its
/// TV playlists (tv_playlists). A user can change them from another device too. The server keeps none of a guest's: they
/// stay here.
@MainActor
final class Device: ObservableObject {
    static let shared = Device()

    struct Playlist: Identifiable {
        var id: String
        var name: String
        var url: String
        var epg: String
        var on: Bool
        var all = false // the account's: on all the user's devices

        init(id: String, name: String, url: String, epg: String, on: Bool, all: Bool = false) {
            (self.id, self.name, self.url, self.epg, self.on, self.all) = (id, name, url, epg, on, all)
        }

        init?(_ d: [String: Any], all: Bool = false) {
            guard let url = d["url"] as? String, !url.isEmpty else { return nil }
            self.init(id: d["id"] as? String ?? url, name: d["name"] as? String ?? "", url: url, epg: d["epg"] as? String ?? "", on: d["on"] as? Bool ?? true, all: all)
        }

        var dict: [String: Any] { ["id": id, "name": name, "url": url, "epg": epg, "on": on] }
    }

    @Published private(set) var settings: [String: Any] = [:]
    @Published private(set) var refused = "" // why the server does not take them
    private(set) var id = ""
    private var guest = false

    func open(guest g: Bool) {
        if g { settings = UserDefaults.standard.dictionary(forKey: "guest-device") ?? [:] } else if guest { settings = [:] }
        if g || guest { refused = "" }
        guest = g
    }

    func load() async {
        if guest { return }
        guard let d = try? await API.shared.send("GET", "/api/device"), let j = try? JSONSerialization.jsonObject(with: d) as? [String: Any] else { return }
        settings = j["settings"] as? [String: Any] ?? [:]
        id = j["id"] as? String ?? ""
        Library.shared.sync(off: settings["device_sync"] as? String == "off")
        if !(j["settings"] is [String: Any]), let l = j["look"] as? [String: Any], Library.shared.adopt(l) { return }
        Library.shared.took(device: settings["device"] as? [String: Any])
    }

    func set(_ key: String, _ value: Any?) async throws {
        if guest {
            settings[key] = value
            return UserDefaults.standard.set(settings, forKey: "guest-device")
        }
        // changed from elsewhere meanwhile
        if let d = try? await API.shared.send("GET", "/api/device"), let j = try? JSONSerialization.jsonObject(with: d) as? [String: Any] { settings = j["settings"] as? [String: Any] ?? [:] }
        var s = settings
        s[key] = value
        do { try await API.shared.send("PUT", "/api/device", body: ["settings": s]) } catch {
            if let e = error as? APIError, 400..<500 ~= e.status { refused = e.message }
            throw error
        }
        refused = ""
        settings = s
        Library.shared.sync(off: s["device_sync"] as? String == "off")
    }

    private var ownPlaylists: [Playlist] { (settings["tv_playlists"] as? [[String: Any]] ?? []).compactMap { Playlist($0) } }

    /// The account's playlists and this device's own; its copy of one of the account's is hidden (client/src/playlists.ts).
    var playlists: [Playlist] {
        let account = Library.shared.playlists.compactMap { Playlist($0, all: true) }
        return account + ownPlaylists.filter { p in !account.contains { $0.url == p.url } }
    }

    /// A playlist added (was: nil), changed, or deleted (p: nil). One no longer the account's under its address goes from
    /// the user's other devices too: they would show the copies it hid.
    func put(_ p: Playlist?, was: Playlist?) async throws {
        let old = ownPlaylists
        var own = old
        if let was, !was.all, let n = own.firstIndex(where: { $0.url == was.url }) {
            if let p, !p.all { own[n] = p } else { own.remove(at: n) }
        } else if let p, !p.all { own = own.filter { $0.url != p.url } + [p] }
        let left = was.map { $0.all && !(p?.all == true && p?.url == $0.url) } ?? false
        if left, let was { own = own.filter { $0.url != was.url || $0.url == p?.url } }
        // the device's part first: it may be refused
        if own.map(\.url) != old.map(\.url) || was?.all == false || p?.all == false { try await set("tv_playlists", own.map(\.dict)) }
        if let was, was.all { Library.shared.playlist(p?.all == true ? p!.dict : nil, under: was.url) } else if let p, p.all { Library.shared.playlist(p.dict, under: p.url) }
        objectWillChange.send()
        guard left, let was else { return }
        for d in try await DeviceInfo.all(everybody: false) where !d.current && d.playlists.contains(where: { $0["url"] as? String == was.url }) {
            var s = d.settings
            s["tv_playlists"] = d.playlists.filter { $0["url"] as? String != was.url }
            try await API.shared.send("POST", "/api/devices/" + d.id, body: ["settings": s])
        }
    }
}

extension CharacterSet {
    /// What goes into an address as it is; all the rest encoded.
    static let plain = CharacterSet(charactersIn: "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~")
}
