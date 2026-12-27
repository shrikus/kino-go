import UIKit

extension TorrentFile {
    /// In the order of their names, numbers as numbers: E2 before E10.
    static func byName(_ a: TorrentFile, _ b: TorrentFile) -> Bool {
        (a.path.isEmpty ? a.name : a.path).localizedStandardCompare(b.path.isEmpty ? b.name : b.path) == .orderedAscending
    }
}

/// Which episode a release's file is (client/src/screens/player.tsx epOf). One with no number in its name goes by its
/// place in the release: picked by hand, the fifth file is episode 5; else counted from the file the launch began with.
struct Places {
    var series: Bool
    var season: Int? // the launch's
    var episode: Int?
    var first: TorrentFile
    var files: [TorrentFile]
    var picked: Bool

    func of(_ f: TorrentFile) -> (season: Int?, episode: Int?) {
        guard series else { return (nil, nil) }
        let s = (f.season ?? 0) > 0 ? f.season : season
        if let e = f.episode, e > 0 { return (s, e) }
        let order = files.filter(\.video).sorted(by: TorrentFile.byName)
        guard let n = order.firstIndex(where: { $0.id == f.id }) else { return (s, f.id == first.id ? episode : nil) }
        if picked { return (s, n + 1) }
        if f.id == first.id { return (s, episode) }
        guard let from = order.firstIndex(where: { $0.id == first.id }), n > from else { return (s, nil) }
        let base = (first.episode ?? 0) > 0 ? first.episode! : episode ?? 0
        return (s, base > 0 ? base + n - from : nil)
    }
}

/// Playing in Infuse (firecore.com), a player with its own app: KinoGo hands it the video's address with the place to
/// start from, and the next episodes after it; when it closes, it opens kinogo://done with the last address played and
/// the second it stopped at. What was handed over is kept: tvOS may have closed KinoGo meanwhile.
/// Its API: support.firecore.com/hc/en-us/articles/215090997
@MainActor
enum Infuse {
    struct Part: Codable {
        var url: String
        var file: Int
        var season: Int?
        var episode: Int?
    }

    struct Handed: Codable {
        var item: Item
        var release: Data
        var hash: String
        var parts: [Part]
        var from: Double
        var duration: Double // of the first part; 0 — not known
        var credits: Double?
        var at: Date
    }

    private static let key = "handed"
    private static let nextEpisodes = 10

    static var installed: Bool { UIApplication.shared.canOpenURL(URL(string: "infuse://")!) }

    private static func enc(_ s: String) -> String { s.addingPercentEncoding(withAllowedCharacters: .plain) ?? "" }

    /// A name Infuse finds the title by, and with it the title's skip markers (client/src/external.ts infuseName):
    /// «Breaking Bad S01E02.mkv», «Dune (2021) {tmdb-438631}.mkv».
    static func name(_ i: Item, _ p: Part, _ file: String) -> String {
        let title = (i.original?.isEmpty == false ? i.original! : i.title).components(separatedBy: CharacterSet(charactersIn: "\\/:*?\"<>|{}"))
            .joined(separator: " ").split(separator: " ").joined(separator: " ")
        var l = [title]
        if i.isSeries {
            // no season known: no number made up
            if let e = p.episode, e > 0 { l.append((p.season ?? 0) > 0 ? String(format: "S%02dE%02d", p.season!, e) : "— серия \(e)") }
        } else {
            let y = (i.year ?? "").prefix(4)
            if y.count == 4 { l.append("(\(y))") }
            if i.known, case .number(let n) = i.id { l.append("{tmdb-\(n)}") }
        }
        let ext = (file as NSString).pathExtension.lowercased()
        return l.joined(separator: " ") + "." + (ext.isEmpty ? "mkv" : ext)
    }

    /// The videos after one in the same release: the order «next» goes in.
    static func after(_ f: TorrentFile, _ files: [TorrentFile]) -> [TorrentFile] {
        guard let e = f.episode, e > 0 else { // no number: by the names
            let l = files.filter(\.video).sorted(by: TorrentFile.byName)
            guard let n = l.firstIndex(where: { $0.id == f.id }) else { return [] }
            return Array(l.dropFirst(n + 1).prefix(nextEpisodes))
        }
        let order = files.filter { $0.video && ($0.episode ?? 0) > 0 }.sorted { ($0.season ?? 0, $0.episode!) < ($1.season ?? 0, $1.episode!) }
        // an episode in two files (another voice, another quality): once
        var seen: Set<String> = ["\(f.season ?? 0):\(e)"]
        return Array(order.filter { ($0.season ?? 0, $0.episode!) > (f.season ?? 0, e) && seen.insert("\($0.season ?? 0):\($0.episode!)").inserted }.prefix(nextEpisodes))
    }

    static func link(_ i: Item, _ parts: [Part], _ names: [String], from: Double) -> URL? {
        var q: [String] = []
        for (n, p) in parts.enumerated() {
            q.append("url=" + enc(p.url))
            q.append("position=\(n == 0 ? Int(from) : 0)")
            q.append("filename=" + enc(names[n]))
        }
        q.append("x-success=" + enc("kinogo://done"))
        q.append("x-error=" + enc("kinogo://failed"))
        return URL(string: "infuse://x-callback-url/play?" + q.joined(separator: "&"))
    }

    static func play(_ i: Item, _ r: Release, _ p: TorrServer.Playing, _ places: Places, from: Double, duration: Double, credits: Double?) async throws {
        var parts: [Part] = [], names: [String] = []
        let on = Library.shared.setting("afterEpisode", "next") != "stop"
        for f in [p.file] + (on ? after(p.file, p.files) : []) {
            let at = places.of(f)
            let part = Part(url: try await TorrServer.shared.stream(p.hash, f).absoluteString, file: f.id, season: at.season, episode: at.episode)
            parts.append(part)
            names.append(name(i, part, f.name))
        }
        guard let u = link(i, parts, names, from: from) else { throw APIError(message: "Адрес видео не разобран", status: 0) }
        let h = Handed(item: i, release: try JSONSerialization.data(withJSONObject: r.stored), hash: p.hash, parts: parts, from: from,
                       duration: duration, credits: credits, at: Date())
        UserDefaults.standard.set(try JSONEncoder().encode(h), forKey: key)
        Library.shared.start(i, season: parts[0].season, episode: parts[0].episode, release: r, hash: p.hash, file: p.file.id)
        guard await UIApplication.shared.open(u) else {
            throw APIError(message: "Не удалось открыть Infuse. Установите его на Apple TV из App Store", status: 0)
        }
    }

    /// Back from Infuse. The answer: what to tell the viewer (nil — nothing).
    static func back(_ u: URL) -> String? {
        guard u.scheme == "kinogo" else { return nil }
        let q = URLComponents(url: u, resolvingAgainstBaseURL: false)?.queryItems ?? []
        func value(_ n: String) -> String? { q.first { $0.name == n }?.value }
        guard let d = UserDefaults.standard.data(forKey: key), let h = try? JSONDecoder().decode(Handed.self, from: d) else { return nil }
        UserDefaults.standard.removeObject(forKey: key)
        if u.host == "failed" { return "Infuse не смог открыть видео" + (value("errorMessage").map { ": " + $0 } ?? "") }
        guard u.host == "done" else { return nil }
        settle(h, last: value("lastPlayedUrl"), position: value("position").flatMap(Double.init) ?? 0, now: Date())
        return nil
    }

    /// What was watched, by where Infuse stopped: the episodes before the last one played are watched through.
    static func settle(_ h: Handed, last: String?, position: Double, now: Date) {
        let lib = Library.shared
        let at = last.flatMap { l in h.parts.firstIndex { same($0.url, l) } } ?? 0
        for p in h.parts[..<at] { lib.finish(h.item, season: p.season, episode: p.episode, hash: h.hash, file: p.file, duration: 0) }
        let p = h.parts[at]
        if at > 0, let j = try? JSONSerialization.jsonObject(with: h.release) as? [String: Any], let r = Release(stored: j) {
            lib.start(h.item, season: p.season, episode: p.episode, release: r, hash: h.hash, file: p.file)
        }
        // the first one's length stands for the next episodes' too: near enough to tell the end from the middle
        let d = h.duration
        // played out, it may say 0: as long as the video has passed since then
        let out = position < 1 && at == 0 && d > 0 && now.timeIntervalSince(h.at) > (d - h.from) * 0.85
        if out || Rules.nearEnd(position, d, at == 0 ? h.credits : nil) {
            lib.finish(h.item, season: p.season, episode: p.episode, hash: h.hash, file: p.file, duration: d)
        } else if position > 10 {
            // a length not known is not made up: past the position, so the place is kept
            lib.position(h.item, season: p.season, episode: p.episode, hash: h.hash, file: p.file, time: position, duration: max(d, position + 120),
                         credits: at == 0 ? h.credits : nil)
        }
    }

    /// The same video, whatever was encoded on the way: the torrent and the file in the address.
    private static func same(_ a: String, _ b: String) -> Bool {
        func id(_ s: String) -> [String?] {
            let q = URLComponents(string: s)?.queryItems
            return ["link", "index"].map { n in q?.first { $0.name == n }?.value?.lowercased() }
        }
        let x = id(a)
        return a == b || (x[0] != nil && x[1] != nil && x == id(b))
    }
}
