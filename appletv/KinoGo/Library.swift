import Foundation

/// One change of the viewer's data. Changes, not whole documents, are what waits to be sent: a document another
/// device wrote meanwhile is read again and the changes are made on it once more, so nothing of either is lost.
struct Change: Codable {
    enum What: String, Codable { case start, position, finish, hide, forget, bookmark, search, forgetSearches, fastDone, setting, mark, unmark, seen, tv, freshen }

    var id = UUID()
    var what: What
    var at: Double // ms
    var item: Item?
    var season: Int?
    var episode: Int?
    var release: Data? // the history's release, as JSON
    var ref: String?
    var hash: String?
    var file: Int?
    var time: Double = 0
    var duration: Double = 0
    var credits: Double?
    var on = false
    var text = ""

    init(_ what: What) {
        self.what = what
        at = (Date().timeIntervalSince1970 * 1000).rounded()
    }
}

/// A history entry as the app reads it.
struct Watched {
    var item: Item
    var season: Int?
    var episode: Int?
    var at: Double
    var release: Release?
    var hash: String?
    var file: Int?
    var done: Bool
    var hidden: Bool
    var outside: Bool?

    init?(_ d: [String: Any]) {
        guard let i = Item(dict: d["item"] as? [String: Any]) else { return nil }
        item = i
        season = d["season"] as? Int
        episode = d["episode"] as? Int
        at = d["at"] as? Double ?? 0
        release = Release(stored: d["release"] as? [String: Any])
        hash = d["hash"] as? String
        file = d["file"] as? Int
        done = d["done"] as? Bool ?? false
        hidden = d["hidden"] as? Bool ?? false
        outside = d["outside"] as? Bool
    }
}

/// Rules of the viewer's documents, the same as the web client's (client/src/store.ts): what it writes here it reads there.
enum Rules {
    typealias Doc = [String: Any]

    /// A position that counts as watched through (store.ts nearEnd).
    static func nearEnd(_ t: Double, _ d: Double, _ credits: Double?) -> Bool {
        guard t > 0, d > 0 else { return false }
        if t >= d - max(90, d * 0.04) { return true }
        if let c = credits, c >= d * 0.67, c < d { return t >= c }
        return t >= d - min(600, d * 0.1)
    }

    static func episodeKey(_ i: Item, _ s: Int, _ e: Int) -> String { "\(i.key):\(s):\(e)" }

    private static func latest(_ all: Doc, _ keep: Int, _ at: (Any) -> Double) -> Doc {
        guard all.count > keep else { return all }
        let old = all.sorted { at($0.value) < at($1.value) }.prefix(all.count - keep).map(\.key)
        return all.filter { !old.contains($0.key) }
    }

    /// Its latest part: the defaults hold little.
    static func cut(_ d: Doc, _ part: Int) -> Doc {
        var o = d
        for (k, n) in [("episodes", 3000), ("seen", 2000), ("timecodes", 500)] { if let all = d[k] as? Doc { o[k] = latest(all, n / part, time) } }
        if let all = d["started"] as? Doc { o["started"] = latest(all, 500 / part) { $0 as? Double ?? 0 } }
        if let l = d["history"] as? [Doc] { o["history"] = Array(l.prefix(200 / part)) }
        return o
    }

    private static func time(_ v: Any) -> Double { (v as? Doc)?["at"] as? Double ?? 0 }

    static func kinds(_ w: Change.What) -> [String] {
        switch w {
        case .start, .hide, .search, .forgetSearches: return ["history"]
        case .position, .finish: return ["history", "timecodes"]
        case .bookmark: return ["bookmarks"]
        case .fastDone, .setting: return ["settings"]
        case .forget: return ["history"]
        case .seen: return ["history"]
        case .mark, .unmark: return ["history", "timecodes"]
        case .tv: return ["tv"]
        case .freshen: return ["history", "bookmarks"]
        }
    }

    static func make(_ c: Change, on doc: inout Doc, kind: String) {
        switch (kind, c.what) {
        case ("history", .start): start(c, &doc)
        case ("history", .position):
            guard let i = c.item, let s = c.season, let e = c.episode, s > 0, e > 0 else { return }
            var all = doc["episodes"] as? Doc ?? [:]
            let k = episodeKey(i, s, e)
            let done = nearEnd(c.time, c.duration, c.credits)
            let was = all[k] as? Doc
            // a watched one started again by mistake stays watched
            if !done && c.time < 180 && was?["done"] as? Bool == true { return }
            all[k] = ["t": c.time, "d": c.duration, "done": done, "at": c.at] as Doc
            doc["episodes"] = latest(all, 3000, time)
        case ("history", .finish):
            guard let i = c.item else { return }
            if let s = c.season, let e = c.episode, s > 0, e > 0 {
                var all = doc["episodes"] as? Doc ?? [:]
                let k = episodeKey(i, s, e)
                let d = (all[k] as? Doc)?["d"] as? Double ?? c.duration
                all[k] = ["t": d, "d": d, "done": true, "at": c.at] as Doc
                doc["episodes"] = latest(all, 3000, time)
            }
            entry(i, &doc) { w in
                // only of what was finished: another device may be at the next episode already
                if (w["episode"] as? Int ?? 0) == (c.episode ?? 0) && (w["season"] as? Int ?? 0) == (c.season ?? 0) { w["done"] = true }
            }
        case ("history", .hide):
            if let i = c.item { entry(i, &doc) { $0["hidden"] = true } }
        case ("history", .forget):
            guard let i = c.item else { return }
            doc["history"] = (doc["history"] as? [Doc] ?? []).filter { Item(dict: $0["item"] as? Doc)?.key != i.key }
        case ("history", .mark), ("history", .unmark):
            guard let i = c.item, let s = c.season, let e = c.episode else { return }
            var all = doc["episodes"] as? Doc ?? [:]
            let k = episodeKey(i, s, e)
            let d = (all[k] as? Doc)?["d"] as? Double ?? 0
            all[k] = c.what == .mark ? ["t": d, "d": d, "done": true, "at": c.at] as Doc : nil
            doc["episodes"] = latest(all, 3000, time)
        case ("history", .seen):
            guard let i = c.item else { return }
            var all = doc["seen"] as? Doc ?? [:]
            var m: Doc = ["on": c.on, "at": c.at]
            if !c.text.isEmpty { m["until"] = c.text }
            all[i.key] = m
            doc["seen"] = latest(all, 2000, time)
            if c.on {
                entry(i, &doc) {
                    $0["done"] = true
                    $0["hidden"] = true
                }
            }
        case ("timecodes", .mark), ("timecodes", .unmark):
            guard let h = c.hash, let f = c.file else { return }
            var all = doc["timecodes"] as? Doc ?? [:]
            all["\(h)_\(f)"] = nil
            doc["timecodes"] = all
        case ("settings", .setting):
            guard let d = c.release, let v = try? JSONSerialization.jsonObject(with: d, options: .fragmentsAllowed) else { return }
            var s = doc["settings"] as? Doc ?? [:]
            s[c.text] = v is NSNull ? nil : v
            doc["settings"] = s
        case ("tv", .tv):
            var t = doc["tv"] as? Doc ?? [:]
            if c.season == 3 { // a playlist of the account's: text — the address it was under, release — as it is now (none: deleted)
                var l = t["playlists"] as? [Doc] ?? []
                let n = l.firstIndex { $0["url"] as? String == c.text }
                let p = c.release.flatMap { try? JSONSerialization.jsonObject(with: $0) as? Doc }
                if let n, let p { l[n] = p } else if let n { l.remove(at: n) } else if let p { l.append(p) }
                t["playlists"] = l
            } else if c.season == 1 { t["last"] = c.text } else if c.season == 2 { t["group"] = c.text } else {
                let list = (t["fav"] as? [String] ?? []).filter { $0 != c.text }
                t["fav"] = c.on ? list + [c.text] : list
            }
            if t["fav"] == nil { t["fav"] = [String]() }
            doc["tv"] = t
        case ("history", .search):
            let list = doc["searches"] as? [String] ?? []
            doc["searches"] = Array(([c.text] + list.filter { $0.lowercased() != c.text.lowercased() }).prefix(20))
        case ("history", .forgetSearches): doc["searches"] = [String]()
        case ("timecodes", .position):
            guard let h = c.hash, let f = c.file else { return }
            var all = doc["timecodes"] as? Doc ?? [:]
            all["\(h)_\(f)"] = ["t": c.time, "d": c.duration, "at": c.at] as Doc
            doc["timecodes"] = latest(all, 500, time)
        case ("timecodes", .finish):
            guard let h = c.hash, let f = c.file else { return }
            var all = doc["timecodes"] as? Doc ?? [:]
            all["\(h)_\(f)"] = nil
            doc["timecodes"] = all
        case ("bookmarks", .bookmark):
            guard let i = c.item else { return }
            let list = (doc["bookmarks"] as? [Doc] ?? []).filter { Item(dict: $0)?.key != i.key }
            doc["bookmarks"] = c.on ? [i.dict] + list : list
        case ("history", .freshen):
            if let i = c.item { entry(i, &doc) { $0["item"] = fresher($0["item"] as? Doc ?? [:], i) } }
        case ("bookmarks", .freshen):
            guard let i = c.item, let list = doc["bookmarks"] as? [Doc] else { return }
            doc["bookmarks"] = list.map { Item(dict: $0)?.key == i.key ? fresher($0, i) : $0 }
        case ("settings", .fastDone):
            var s = doc["settings"] as? Doc ?? [:]
            let list = (s["tsFastDone"] as? [String] ?? []).filter { $0 != c.text }
            s["tsFastDone"] = Array((list + [c.text]).suffix(20))
            doc["settings"] = s
        default: break
        }
    }

    /// A kept title with its names and year as they are now; not its pictures (store.ts fresher).
    private static func fresher(_ old: Doc, _ now: Item) -> Doc {
        var out = old
        for (k, v) in [("title", now.title), ("original", now.original ?? ""), ("year", now.year ?? "")] where !v.isEmpty { out[k] = v }
        return out
    }

    private static func entry(_ i: Item, _ doc: inout Doc, _ change: (inout Doc) -> Void) {
        var list = doc["history"] as? [Doc] ?? []
        guard let n = list.firstIndex(where: { Item(dict: $0["item"] as? Doc)?.key == i.key }) else { return }
        change(&list[n])
        doc["history"] = list
    }

    private static func start(_ c: Change, _ doc: inout Doc) {
        guard let i = c.item else { return }
        var w: Doc = ["item": i.dict, "at": c.at, "outside": true] // played in Infuse: it may never say how far
        w["season"] = c.season
        w["episode"] = c.episode
        w["hash"] = c.hash
        w["file"] = c.file
        if let r = c.release { w["release"] = try? JSONSerialization.jsonObject(with: r) }
        let rest = (doc["history"] as? [Doc] ?? []).filter { Item(dict: $0["item"] as? Doc)?.key != i.key }
        doc["history"] = Array(([w] + rest).prefix(200))
        var all = doc["started"] as? Doc ?? [:]
        if let r = c.ref { all["r:" + r] = c.at }
        if let h = c.hash?.lowercased() {
            all["h:" + h] = c.at
            if let r = c.ref { all["x:\(h):\(r)"] = c.at }
        }
        doc["started"] = latest(all, 500) { $0 as? Double ?? 0 }
    }
}

/// The viewer's data: history, resume points, bookmarks, settings — the server's documents (/api/me/{kind}), the same
/// on every device of theirs. A guest's stay on this device.
@MainActor
final class Library: ObservableObject {
    static let shared = Library()
    private static let kinds = ["history", "timecodes", "bookmarks", "settings", "tv"]

    @Published private(set) var docs: [String: [String: Any]] = [:]
    private var server: [String: [String: Any]] = [:] // as the server has them
    private var versions: [String: String] = [:]
    private var pending: [Change] = []
    private var left: [UUID: Set<String>] = [:] // which documents a change is still to reach
    private var user = ""
    private var guest = true
    private var flushing = false
    private var timer: Task<Void, Never>?
    private var fails = 0
    // syncing off on this device (client/src/store.ts deviceSync): what is watched here stays here, each user's own
    private static let watching = ["history", "timecodes"]
    private var alone = UserDefaults.standard.bool(forKey: "sync-off")
    private var local: [String: [String: Any]] = [:]

    init() { recall() }

    // MARK: whose

    func open(user: String, guest: Bool) async {
        self.user = user
        self.guest = guest
        Device.shared.open(guest: guest)
        docs = [:]
        server = [:]
        versions = [:]
        fails = 0
        let kept = read()
        pending = kept.changes
        local = keptLocal()
        left = Dictionary(uniqueKeysWithValues: pending.map { ($0.id, kept.left[$0.id.uuidString].map(Set.init) ?? Set(Rules.kinds($0.what))) })
        for k in Self.kinds {
            server[k] = kept.docs[k] ?? [:]
            rebuild(k)
        }
        if guest { return }
        await Device.shared.load() // whether it syncs, before anything is read or sent
        guard user == self.user else { return }
        await refresh()
        if waits { schedule(1) }
    }

    func close() {
        timer?.cancel()
        user = ""
        docs = [:]
        count()
        server = [:]
        versions = [:]
        pending = []
        left = [:]
        local = [:]
    }

    // MARK: syncing off

    private func apart(_ kind: String) -> Bool { alone && !guest && Self.watching.contains(kind) }
    private var shared: [String] { Self.kinds.filter { !apart($0) } }
    /// Something to send now; what is held back while syncing is off waits for it to come back.
    private var waits: Bool { pending.contains { left[$0.id]?.contains { !apart($0) } == true } }

    func sync(off: Bool) {
        guard !guest, !user.isEmpty, off != alone else { return }
        // it starts from what the device had; a copy nothing was added to is dropped when syncing is back
        if off { for k in Self.watching where local[k] == nil { local[k] = (docs[k] ?? [:]).merging(["untouched": true]) { a, _ in a } } }
        else { local = local.filter { $0.value["untouched"] == nil } }
        alone = off
        UserDefaults.standard.set(off, forKey: "sync-off")
        keepLocal()
        for k in Self.watching { rebuild(k) }
        if off { return }
        Task {
            await refresh()
            if waits { schedule(1) }
        }
    }

    private func keepLocal() {
        guard !local.isEmpty else { return UserDefaults.standard.removeObject(forKey: "local-" + name) }
        for part in [1, 2, 4, 8, 16] {
            guard let d = try? JSONSerialization.data(withJSONObject: local.mapValues { Rules.cut($0, part) }), let z = try? (d as NSData).compressed(using: .zlib) else { return }
            if z.length < 60_000 || part == 16 { return UserDefaults.standard.set(z as Data, forKey: "local-" + name) }
        }
    }

    private func keptLocal() -> [String: [String: Any]] {
        guard let z = UserDefaults.standard.data(forKey: "local-" + name), let d = try? (z as NSData).decompressed(using: .zlib),
              let l = try? JSONSerialization.jsonObject(with: d as Data) as? [String: [String: Any]] else { return [:] }
        return alone ? l : l.filter { $0.value["untouched"] == nil }
    }

    // MARK: with the server

    func refresh() async {
        guard !guest, !user.isEmpty else { return }
        await withTaskGroup(of: Void.self) { g in
            for k in shared { g.addTask { _ = try? await self.pull(k) } }
        }
        save()
    }

    private func request(_ method: String, _ kind: String, _ version: String?) -> URLRequest {
        var r = URLRequest(url: API.shared.url("/api/me/" + kind), cachePolicy: .reloadIgnoringLocalCacheData)
        r.httpMethod = method
        r.setValue("application/json", forHTTPHeaderField: "Content-Type")
        // whose document it is: a session that became another user's is refused
        r.setValue(user.addingPercentEncoding(withAllowedCharacters: .plain), forHTTPHeaderField: "X-KinoGo-User")
        if let version { r.setValue(version, forHTTPHeaderField: "X-KinoGo-Version") }
        return r
    }

    private func pull(_ kind: String) async throws {
        let who = user
        let (data, h) = try await API.shared.raw(request("GET", kind, versions[kind]))
        guard who == user else { throw CancellationError() }
        if h.statusCode == 204 { return }
        try API.check(data, h, "/api/me/" + kind)
        guard let v = h.value(forHTTPHeaderField: "X-KinoGo-Version"),
              let got = try? JSONSerialization.jsonObject(with: data, options: .fragmentsAllowed) else {
            throw APIError(message: "Ответ сервера не разобран", status: 0) // a hotel's login page, a cut one
        }
        server[kind] = got as? [String: Any] ?? [:]
        versions[kind] = v
        rebuild(kind)
    }

    private func rebuild(_ kind: String) {
        docs[kind] = apart(kind) ? local[kind] ?? whole(kind) : whole(kind)
        if kind == "history" { count() }
    }

    /// The account's, with what is not sent yet.
    private func whole(_ kind: String) -> [String: Any] {
        var d = server[kind] ?? [:]
        for c in pending where left[c.id]?.contains(kind) == true { Rules.make(c, on: &d, kind: kind) }
        return d
    }

    private func push(_ kind: String) async throws {
        let who = user
        for _ in 0..<4 {
            let sent = pending.filter { left[$0.id]?.contains(kind) == true }.map(\.id)
            if sent.isEmpty { return }
            if versions[kind] == nil { try await pull(kind) } // never written before it was read
            if apart(kind) { return } // switched off meanwhile
            let doc = docs[kind] ?? [:]
            var r = request("PUT", kind, versions[kind])
            r.httpBody = try JSONSerialization.data(withJSONObject: doc, options: .withoutEscapingSlashes)
            let (data, h) = try await API.shared.raw(r)
            guard who == user else { throw CancellationError() }
            if h.statusCode == 412 { // another device wrote meanwhile
                versions[kind] = nil
                continue
            }
            if h.statusCode == 409 { NotificationCenter.default.post(name: .kinoAuth, object: nil) }
            try API.check(data, h, "/api/me/" + kind)
            server[kind] = doc
            versions[kind] = h.value(forHTTPHeaderField: "X-KinoGo-Version")
            for id in sent {
                left[id]?.remove(kind)
                if left[id]?.isEmpty == true { left[id] = nil }
            }
            pending.removeAll { left[$0.id] == nil }
            return
        }
        throw APIError(message: "Документ всё время меняется", status: 0)
    }

    /// Everything not sent yet goes now.
    func flush() async {
        guard !guest, !user.isEmpty, !flushing else { return }
        flushing = true
        timer?.cancel()
        timer = nil
        var failed = false
        for k in shared {
            do { try await push(k) } catch { failed = true }
        }
        flushing = false
        save()
        fails = failed ? fails + 1 : 0
        if waits { schedule(failed ? min(300, 5 * pow(2, Double(fails - 1))) : 2) }
    }

    private func schedule(_ seconds: Double) {
        guard timer == nil else { return }
        timer = Task { [weak self] in
            try? await Task.sleep(for: .seconds(seconds))
            guard !Task.isCancelled else { return }
            self?.timer = nil
            await self?.flush()
        }
    }

    private func add(_ c: Change) {
        let kinds = Rules.kinds(c.what)
        if kinds.allSatisfy(apart) {
            for k in kinds {
                var d = local[k] ?? whole(k)
                d["untouched"] = nil
                Rules.make(c, on: &d, kind: k)
                local[k] = d
                rebuild(k)
            }
            return keepLocal()
        }
        // the last position is the one that matters
        if c.what == .position, let n = pending.lastIndex(where: { $0.what == .position && $0.hash == c.hash && $0.file == c.file }), n == pending.count - 1 {
            left[pending[n].id] = nil
            pending.remove(at: n)
        }
        if guest {
            for k in kinds { Rules.make(c, on: &server[k, default: [:]], kind: k) }
        } else {
            pending.append(c)
            left[c.id] = Set(kinds)
        }
        for k in kinds { rebuild(k) }
        save()
        if !guest { schedule(1.5) }
    }

    // MARK: on this device. tvOS keeps no files for good but the caches, and little in the defaults: the documents'
    // copies are a cache (the server has them), what is not sent yet goes to the defaults

    private struct Kept {
        var docs: [String: [String: Any]] = [:]
        var changes: [Change] = []
        var left: [String: [String]] = [:]
    }

    private var name: String {
        let host = API.shared.base.host ?? ""
        return Data((host + "|" + user).utf8).map { String(format: "%02x", $0) }.joined()
    }

    private var file: URL {
        FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask)[0].appendingPathComponent("me-\(String(name.suffix(120))).json")
    }

    private func read() -> Kept {
        var k = Kept()
        if let d = try? Data(contentsOf: file), let j = try? JSONSerialization.jsonObject(with: d) as? [String: [String: Any]] { k.docs = j }
        if let d = UserDefaults.standard.data(forKey: "pending-" + name), let l = try? JSONDecoder().decode([Change].self, from: d) { k.changes = l }
        k.left = UserDefaults.standard.dictionary(forKey: "left-" + name) as? [String: [String]] ?? [:]
        return k
    }

    private func save() {
        guard !user.isEmpty else { return }
        if let d = try? JSONSerialization.data(withJSONObject: server) { try? d.write(to: file, options: .atomic) }
        if pending.isEmpty {
            UserDefaults.standard.removeObject(forKey: "pending-" + name)
            UserDefaults.standard.removeObject(forKey: "left-" + name)
        } else {
            UserDefaults.standard.set(try? JSONEncoder().encode(Array(pending.suffix(200))), forKey: "pending-" + name)
            UserDefaults.standard.set(Dictionary(uniqueKeysWithValues: left.map { ($0.key.uuidString, Array($0.value)) }), forKey: "left-" + name)
        }
    }

    // MARK: what the screens read

    private(set) var history: [Watched] = [] // read once a change: every poster asks
    var bookmarks: [Item] { (docs["bookmarks"]?["bookmarks"] as? [[String: Any]] ?? []).compactMap { Item(dict: $0) } }
    var searches: [String] { docs["history"]?["searches"] as? [String] ?? [] }

    /// The user's settings (client/src/store.ts Settings), the web client's defaults where nothing is set.
    private static let defaults: [String: Any] = ["maxRes": 2160, "minSeeders": 3, "original": false, "threeD": false, "preload": true, "resume": true,
                                                  "watchFrom": "index", "afterEpisode": "next", "homeHidden": [String](), "homeOrder": [String]()]

    func setting<T>(_ key: String, _ none: T) -> T {
        if Self.device.contains(key) { return own[key] as? T ?? none }
        let s = docs["settings"]?["settings"] as? [String: Any]
        return s?[key] as? T ?? Self.defaults[key] as? T ?? none
    }

    /// The settings that belong to this device, not to the user (client/src/store.ts deviceKeys).
    private static let device: Set = ["scale", "animation", "backdrops", "cardPoster", "cardTrailer", "cardTrailerDelay", "cardTrailerSound", "cardTrailerHidePoster", "cardTrailerVoice", "beauty",
                                      "ratingsHidden", "bg", "bgDim", "cardDim", "imgQuality", "releaseInfo", "sideBg"]
    private var own: [String: Any] = UserDefaults.standard.dictionary(forKey: "look") ?? [:]
    private var unsent = UserDefaults.standard.bool(forKey: "look-unsent")

    private func keepOwn(sent: Bool) {
        unsent = !sent
        UserDefaults.standard.set(own, forKey: "look")
        UserDefaults.standard.set(unsent, forKey: "look-unsent")
        Look.take(self)
    }

    private func sendOwn() {
        guard !guest, !user.isEmpty else { return }
        Task {
            let was = own as NSDictionary
            // what the app does not know of (the players of a box) stays
            let all = (Device.shared.settings["device"] as? [String: Any] ?? [:]).filter { !Self.device.contains($0.key) }.merging(own) { _, b in b }
            if (try? await Device.shared.set("device", all)) != nil, was.isEqual(to: own) { keepOwn(sent: true) }
        }
    }

    /// The device's settings as the server has them: changed from another device, or this one's not sent yet.
    func took(device d: [String: Any]?) {
        if unsent { return sendOwn() }
        guard let d else { return }
        let new = d.filter { Self.device.contains($0.key) && !($0.value is NSNull) }
        guard !(new as NSDictionary).isEqual(to: own) else { return }
        objectWillChange.send()
        own = new
        keepOwn(sent: true)
    }

    /// New to the server and nothing chosen here: as the user set up their last device like this one.
    func adopt(_ look: [String: Any]) -> Bool {
        let l = look.filter { Self.device.contains($0.key) && !($0.value is NSNull) }
        guard !guest, !user.isEmpty, !unsent, own.isEmpty, !l.isEmpty else { return false }
        objectWillChange.send()
        own = l
        keepOwn(sent: false)
        sendOwn()
        return true
    }

    /// Both halves back to the defaults.
    func resetSettings() {
        for k in (docs["settings"]?["settings"] as? [String: Any] ?? [:]).keys where !["cubUid", "reacted", "tsFastDone"].contains(k) { set(k, NSNull()) }
        objectWillChange.send()
        own = [:]
        keepOwn(sent: false)
        sendOwn()
    }

    func set(_ key: String, _ value: Any) {
        if Self.device.contains(key) {
            objectWillChange.send()
            own[key] = value
            keepOwn(sent: false)
            return sendOwn()
        }
        var c = Change(.setting)
        c.text = key
        c.release = try? JSONSerialization.data(withJSONObject: value, options: .fragmentsAllowed)
        add(c)
    }

    /// After how many seconds of a card left alone its trailer starts; 0 — never.
    var trailerDelay: Int { setting("cardTrailerDelay", -1) >= 0 ? setting("cardTrailerDelay", 5) : setting("cardTrailer", true) ? 5 : 0 }

    var prefs: WatchPrefs {
        WatchPrefs(maxRes: setting("maxRes", 2160), minSeeders: setting("minSeeders", 3), original: setting("original", false), threeD: setting("threeD", false))
    }

    var favourites: [String] { (docs["tv"]?["tv"] as? [String: Any])?["fav"] as? [String] ?? [] }
    var lastChannel: String? { (docs["tv"]?["tv"] as? [String: Any])?["last"] as? String }
    /// The account's playlists: on all the user's devices (client/src/playlists.ts).
    var playlists: [[String: Any]] { (docs["tv"]?["tv"] as? [String: Any])?["playlists"] as? [[String: Any]] ?? [] }
    var channelGroup: String? { (docs["tv"]?["tv"] as? [String: Any])?["group"] as? String }

    // MARK: what is watched (client/src/ui/seen.ts)

    private struct End: Codable {
        var last: [Int] // the season and the episode; empty: the card has none
        var at: Double
    }

    private struct Known: Codable {
        var next: [String: NextEpisode]
        var asked: Set<String>
        var ends: [String: End]
    }

    @Published private var seen: Set<String> = []
    private(set) var next: [String: NextEpisode] = [:] // when the series watched lately go on
    private(set) var asked: Set<String> = [] // the ones the answer is of: one not in it has no date and is not over
    private var ends: [String: End] = [:] // the last episode out of those with no date ahead
    private(set) var finished: [String] = [] // the series with a finished episode, and which one: new ones are asked of
    private var learning: Task<Void, Never>?

    /// Marked watched by the viewer, a film played to its end, a series to its last episode out.
    func isSeen(_ i: Item) -> Bool { seen.contains(i.key) }

    /// The history read, and what of it counts as watched.
    private func count() {
        history = (docs["history"]?["history"] as? [[String: Any]] ?? []).compactMap(Watched.init)
        var all: Set<String> = []
        let series = doneSeries
        for w in history where w.done && !w.item.isSeries { all.insert(w.item.key) }
        for w in series where through(w) == true { all.insert(w.item.key) }
        finished = series.map { "\($0.item.key):\($0.season ?? 0):\($0.episode ?? 0)" }
        let at = Dictionary(history.map { ($0.item.key, $0.at) }) { a, _ in a }
        for k in (docs["history"]?["seen"] as? [String: Any] ?? [:]).keys {
            if let on = seenMark(k, since: at[k] ?? 0) { if on { all.insert(k) } else { all.remove(k) } }
        }
        if all != seen { seen = all }
    }

    private var doneSeries: [Watched] { Array(history.lazy.filter { $0.item.isSeries }.map { self.reached($0) }.filter { $0.done }.prefix(60)) }

    /// Every episode out is watched; nil: not known yet.
    private func through(_ w: Watched) -> Bool? {
        let id = w.item.id.description
        guard asked.contains(id) else { return nil }
        if let n = next[id], let d = n.date {
            if d > Day.today { return caughtUp(w, n) }
            // out already, and after the finished one; on its day the schedule may still name the very episode just watched
            if let ns = n.s, let ne = n.e, let e = w.episode {
                let s = w.season ?? ns
                if ns > s || (ns == s && ne > e) { return false }
            }
        }
        guard let l = ends[id]?.last else { return nil }
        guard l.count == 2, let e = w.episode else { return false }
        let s = w.season ?? 1
        return s > l[0] || (s == l[0] && e >= l[1])
    }

    /// Asks when the series watched lately go on, and the last episode of those with no date ahead.
    func learn() async {
        if let l = learning { return await l.value }
        let t = Task {
            var was: [String]
            repeat {
                was = finished
                await ask()
            } while was != finished
        }
        learning = t
        await t.value
        learning = nil
    }

    private func ask() async {
        let done = doneSeries
        var ids = done.map(\.item.id)
        ids = Array((ids + recentSeries.filter { !ids.contains($0) }).prefix(100))
        guard !ids.isEmpty, let n = try? await API.shared.next(ids) else { return }
        objectWillChange.send()
        next = n
        asked = Set(ids.map(\.description))
        ends = ends.filter { asked.contains($0.key) }
        count()
        let now = Date().timeIntervalSince1970
        for w in done {
            let id = w.item.id.description
            if let d = n[id]?.date, d > Day.today { continue }
            if let l = ends[id], now - l.at < 86400 { continue }
            guard let c = try? await API.shared.card(w.item) else { continue }
            let l = c.seasons?.filter { $0.n > 0 && $0.episodes > 0 }.max { $0.n < $1.n }
            ends[id] = End(last: l.map { [$0.n, $0.episodes] } ?? [], at: now)
        }
        objectWillChange.send()
        count()
        UserDefaults.standard.set(try? JSONEncoder().encode(Known(next: next, asked: asked, ends: ends)), forKey: "series")
    }

    /// The last run's answer: «Продолжить просмотр» is there at the start.
    private func recall() {
        guard let k = UserDefaults.standard.data(forKey: "series").flatMap({ try? JSONDecoder().decode(Known.self, from: $0) }) else { return }
        next = k.next
        asked = k.asked
        ends = k.ends
    }

    /// The viewer's own mark, while it holds: not started since, and (a series) its next episode not out yet.
    private func seenMark(_ key: String, since: Double) -> Bool? {
        guard let m = (docs["history"]?["seen"] as? [String: Any])?[key] as? [String: Any], let on = m["on"] as? Bool,
              m["at"] as? Double ?? 0 >= since else { return nil }
        if on, let u = m["until"] as? String, Day.today >= u { return nil }
        return on
    }

    /// How far a file was watched: an episode's by its mark (any release), else by the file's own point.
    func point(_ i: Item, _ s: Int, _ e: Int, hash: String, file: Int) -> (part: Double, t: Double, d: Double, at: Double) {
        let tc = timecode(hash, file)
        if i.isSeries, s > 0, e > 0, let m = mark(i, s, e) {
            let on = m["done"] as? Bool == true
            return (part(i, s, e), on ? 0 : m["t"] as? Double ?? 0, m["d"] as? Double ?? tc?.d ?? 0, max(m["at"] as? Double ?? 0, tc?.at ?? 0))
        }
        guard let tc, tc.d > 0 else { return (0, 0, 0, 0) }
        return (min(1, tc.t / tc.d), tc.t, tc.d, tc.at)
    }

    func fastDone(_ url: String) -> Bool {
        ((docs["settings"]?["settings"] as? [String: Any])?["tsFastDone"] as? [String] ?? []).contains(url)
    }

    func isBookmarked(_ i: Item) -> Bool { bookmarks.contains { $0.key == i.key } }

    /// How far an episode was watched, 0…1.
    func part(_ i: Item, _ s: Int, _ e: Int) -> Double {
        guard let m = mark(i, s, e) else { return 0 }
        if m["done"] as? Bool == true { return 1 }
        let d = m["d"] as? Double ?? 0
        return d > 0 ? min(1, (m["t"] as? Double ?? 0) / d) : 0
    }

    private func mark(_ i: Item, _ s: Int, _ e: Int) -> [String: Any]? {
        (docs["history"]?["episodes"] as? [String: Any])?[Rules.episodeKey(i, s, e)] as? [String: Any]
    }

    private func timecode(_ hash: String?, _ file: Int?) -> (t: Double, d: Double, at: Double)? {
        guard let hash, let file, let tc = (docs["timecodes"]?["timecodes"] as? [String: Any])?["\(hash)_\(file)"] as? [String: Any] else { return nil }
        return (tc["t"] as? Double ?? 0, tc["d"] as? Double ?? 0, tc["at"] as? Double ?? 0)
    }

    /// Where a file goes on from: its resume point, else how far the episode was watched in another release.
    func resume(_ i: Item, hash: String?, file: Int?, season: Int?, episode: Int?) -> Double {
        if let tc = timecode(hash, file), tc.t > 30, tc.t < tc.d - 60 { return tc.t }
        if i.isSeries, let s = season, let e = episode, let m = mark(i, s, e), m["done"] as? Bool != true,
           let t = m["t"] as? Double, let d = m["d"] as? Double, t > 30, t < d - 60 { return t }
        return 0
    }

    /// How far the viewer went in a release's file, 0…1; nil: never started (client/src/store.ts started.index).
    func share(_ r: Release) -> Double? {
        let all = docs["history"]?["started"] as? [String: Any] ?? [:]
        var hash = (r.hash ?? "").lowercased()
        if hash.isEmpty, let k = all.keys.first(where: { $0.hasPrefix("x:") && $0.hasSuffix(":" + r.ref) }) { hash = String(k.dropFirst(2).prefix { $0 != ":" }) }
        guard !hash.isEmpty, all["h:" + hash] != nil else { return all["r:" + r.ref] == nil ? nil : 0 }
        let t = (docs["timecodes"]?["timecodes"] as? [String: Any] ?? [:]).filter { $0.key.lowercased().hasPrefix(hash + "_") }.compactMap { $0.value as? [String: Any] }
            .max { $0["at"] as? Double ?? 0 < $1["at"] as? Double ?? 0 }
        if let w = history.first(where: { $0.hash?.lowercased() == hash }), w.done, w.season == nil, t?["at"] as? Double ?? 0 <= w.at { return 1 }
        guard let t, let d = t["d"] as? Double, d > 0 else { return 0 }
        return min(1, (t["t"] as? Double ?? 0) / d)
    }

    /// A title's history entry, carried on over the episodes marked watched after it (client/src/reached.ts).
    func last(_ i: Item) -> Watched? { history.first { $0.item.key == i.key }.map(reached) }

    private func reached(_ w: Watched) -> Watched {
        guard w.item.isSeries, var e = w.episode, e > 0 else { return w }
        var s = w.season ?? 1
        let own = mark(w.item, s, e)?["done"] as? Bool == true
        if !w.done && !own { return w }
        let since = w.done ? w.at : 0
        func seen(_ s: Int, _ e: Int) -> Bool {
            guard let m = mark(w.item, s, e), m["done"] as? Bool == true else { return false }
            return m["at"] as? Double ?? 0 >= since
        }
        while true {
            if seen(s, e + 1) { e += 1 } else if seen(s + 1, 1) { s += 1; e = 1 } else { break }
        }
        var out = w
        out.done = true
        out.season = w.season != nil || s > 1 ? s : nil
        out.episode = e
        return out
    }

    private func begun(_ i: Item) -> Bool {
        let all = docs["history"]?["episodes"] as? [String: Any] ?? [:]
        return all.contains { $0.key.hasPrefix(i.key + ":") && ($0.value as? [String: Any])?["done"] as? Bool == true }
    }

    /// The series whose next episode has to be known to tell what stays in «Продолжить просмотр».
    var recentSeries: [ItemID] {
        let old = Date().timeIntervalSince1970 * 1000 - 60 * 86_400_000
        return Array(history.filter { $0.item.isSeries && !$0.hidden && $0.at >= old }.map(\.item.id).prefix(60))
    }

    /// «Продолжить просмотр», by the web client's rules (client/src/screens/home.tsx).
    var continuing: [Watched] {
        let old = Date().timeIntervalSince1970 * 1000 - 60 * 86_400_000
        return Array(history.map(reached).filter { w in
            if w.hidden || w.at < old { return false }
            if seenMark(w.item.key, since: w.at) == true { return false }
            if w.done {
                let id = w.item.id.description
                guard w.item.isSeries, asked.contains(id) else { return false }
                return !isSeen(w.item) && through(w) == false // out until it is known that episodes are left
            }
            let tc = timecode(w.hash, w.file)
            if let tc, tc.d > 0, tc.t / tc.d > 0.92, !w.item.isSeries { return false }
            if w.item.isSeries, begun(w.item) { return true }
            if let tc { return tc.t >= 180 }
            return w.outside != false
        }.prefix(20))
    }

    private func caughtUp(_ w: Watched, _ n: NextEpisode) -> Bool {
        guard let date = n.date, date > Day.today, let ns = n.s, let ne = n.e, let e = w.episode else { return false }
        let s = w.season ?? ns
        return s > ns || (s == ns && e >= ne - 1)
    }

    /// «S2E5 · 34 мин» over a poster.
    func note(_ w: Watched) -> String {
        var l: [String] = []
        let e = Say.episode(w.season, w.episode)
        if !e.isEmpty { l.append(w.done ? e + " ✓" : e) }
        if !w.done, let tc = timecode(w.hash, w.file), tc.t > 30, tc.t < tc.d - 60 { l.append("\(Int(tc.t / 60)) мин") }
        return l.joined(separator: " · ")
    }

    // MARK: what the viewer does

    func forget(_ i: Item) {
        var c = Change(.forget)
        c.item = i
        add(c)
    }

    /// An episode watched, or not, by the viewer's word; its resume point goes.
    func mark(_ i: Item, _ s: Int, _ e: Int, _ on: Bool, hash: String? = nil, file: Int? = nil) {
        var c = Change(on ? .mark : .unmark)
        c.item = i
        c.season = s > 0 && e > 0 ? s : nil // a file of no episode: its point alone
        c.episode = s > 0 && e > 0 ? e : nil
        if let hash, let file {
            c.hash = hash
            c.file = file
        } else if let w = history.first(where: { $0.item.key == i.key }), w.season == s, w.episode == e {
            c.hash = w.hash
            c.file = w.file
        }
        add(c)
    }

    /// The names and the year the bookmarks and the history keep, brought up to the open card's (store.ts freshen).
    func freshen(_ i: Item) {
        guard (bookmarks + history.map(\.item)).contains(where: { o in
            o.key == i.key && [(i.title, o.title), (i.original ?? "", o.original ?? ""), (i.year ?? "", o.year ?? "")].contains { !$0.0.isEmpty && $0.0 != $0.1 }
        }) else { return }
        var c = Change(.freshen)
        c.item = i
        add(c)
    }

    /// A title watched, or not; a series marked so holds till its next episode is out.
    func see(_ i: Item, _ on: Bool) {
        Task {
            var c = Change(.seen)
            c.item = i
            c.on = on
            if on, i.isSeries, let n = try? await API.shared.next([i.id])[i.id.description], let d = n.date { c.text = d }
            add(c)
        }
    }

    func favourite(_ channel: String, _ on: Bool) {
        var c = Change(.tv)
        c.text = channel
        c.on = on
        add(c)
    }

    func chose(group: String) {
        guard channelGroup != group else { return }
        var c = Change(.tv)
        c.text = group
        c.season = 2 // the group, not a favourite
        add(c)
    }

    /// A playlist of the account's put in (under: the address it had), or taken out.
    func playlist(_ p: [String: Any]?, under url: String) {
        var c = Change(.tv)
        c.text = url
        c.season = 3
        c.release = p.flatMap { try? JSONSerialization.data(withJSONObject: $0) }
        add(c)
    }

    func watched(channel: String) {
        guard lastChannel != channel else { return }
        var c = Change(.tv)
        c.text = channel
        c.season = 1 // the last one, not a favourite
        add(c)
    }

    func start(_ i: Item, season: Int?, episode: Int?, release: Release, hash: String, file: Int) {
        guard i.known else { return }
        var c = Change(.start)
        c.item = i
        c.season = season
        c.episode = episode
        c.release = try? JSONSerialization.data(withJSONObject: release.stored)
        c.ref = release.ref
        c.hash = hash
        c.file = file
        add(c)
    }

    func position(_ i: Item, season: Int?, episode: Int?, hash: String, file: Int, time: Double, duration: Double, credits: Double?) {
        guard i.known else { return }
        var c = Change(.position)
        c.item = i
        c.season = season
        c.episode = episode
        c.hash = hash
        c.file = file
        c.time = time
        c.duration = duration
        c.credits = credits
        add(c)
    }

    func finish(_ i: Item, season: Int?, episode: Int?, hash: String, file: Int, duration: Double) {
        guard i.known else { return }
        var c = Change(.finish)
        c.item = i
        c.season = season
        c.episode = episode
        c.hash = hash
        c.file = file
        c.duration = duration
        add(c)
    }

    func hide(_ i: Item) {
        var c = Change(.hide)
        c.item = i
        add(c)
    }

    func bookmark(_ i: Item, _ on: Bool) {
        var c = Change(.bookmark)
        c.item = i
        c.on = on
        add(c)
    }

    func searched(_ q: String) {
        let t = q.trimmingCharacters(in: .whitespaces)
        guard t.count >= 2, searches.first != t else { return }
        var c = Change(.search)
        c.text = t
        add(c)
    }

    func clearSearches() { add(Change(.forgetSearches)) }

    func setFastDone(_ url: String) {
        var c = Change(.fastDone)
        c.text = url
        add(c)
    }
}
