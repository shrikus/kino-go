import SwiftUI

/// The catalog's filter (client/src/screens/filter.tsx).
struct Filter: Hashable, Codable {
    var kind = "movie"
    var genre = ""
    var genreTitle = ""
    var year = "" // «1996», a decade «1990s»
    var country = ""
    var sort = "pop"
    var min = 0

    static let kinds = [("movie", "Фильмы"), ("tv", "Сериалы")]
    static let sorts = [("pop", "Популярные"), ("rating", "С высоким рейтингом"), ("new", "Сначала новые"), ("old", "Сначала старые")]
    static let mins = [(0, "Любой"), (6, "6+"), (7, "7+"), (8, "8+")]
    static let countries = [("", "Любая"), ("RU", "Россия"), ("SU", "СССР"), ("US", "США"), ("GB", "Великобритания"), ("FR", "Франция"), ("DE", "Германия"),
                            ("IT", "Италия"), ("ES", "Испания"), ("CA", "Канада"), ("AU", "Австралия"), ("JP", "Япония"), ("KR", "Южная Корея"), ("CN", "Китай"),
                            ("IN", "Индия"), ("TR", "Турция"), ("SE", "Швеция"), ("DK", "Дания"), ("NO", "Норвегия"), ("UA", "Украина"), ("BY", "Беларусь"),
                            ("KZ", "Казахстан")]

    static func name(year y: String) -> String { y.isEmpty ? "Любой" : y.hasSuffix("s") ? y.dropLast() + "-е" : y }

    /// As TMDB's discover asks it.
    var query: [String: String] {
        let day = kind == "movie" ? "primary_release_date" : "first_air_date"
        var q = ["sort_by": ["rating": "vote_average.desc", "new": day + ".desc", "old": day + ".asc"][sort] ?? "popularity.desc"]
        if !genre.isEmpty { q["with_genres"] = genre }
        if !country.isEmpty { q["with_origin_country"] = country }
        if let y = Int(year.prefix(4)) {
            q[day + ".gte"] = "\(y)-01-01"
            q[day + ".lte"] = "\(year.hasSuffix("s") ? y + 9 : y)-12-31"
        }
        if sort == "new", (q[day + ".lte"] ?? "9") > Day.today { q[day + ".lte"] = Day.today }
        if min > 0 { q["vote_average.gte"] = String(min) }
        if sort == "rating" || min > 0 { q["vote_count.gte"] = kind == "movie" ? "100" : "50" } else if sort != "pop" { q["vote_count.gte"] = "5" }
        return q
    }

    var title: String {
        var l = [Self.kinds.first { $0.0 == kind }?.1 ?? ""]
        if !genre.isEmpty { l.append(genreTitle) }
        if !year.isEmpty { l.append(Self.name(year: year)) }
        if !country.isEmpty { l.append(Self.countries.first { $0.0 == country }?.1 ?? country) }
        if min > 0 { l.append("рейтинг \(min)+") }
        return l.joined(separator: " · ")
    }
}

/// A list of titles opened whole.
enum Listing: Hashable {
    case row(cat: String, id: String, title: String, genre: String = "")
    case filter(Filter)
    case collection(String, String)
    case releases

    var title: String {
        switch self {
        case .row(_, _, let t, _), .collection(_, let t): return t
        case .filter(let f): return f.title
        case .releases: return ""
        }
    }

    /// A page of it (from 0): 80 titles, four of the server's pages. A row goes on from what the screen before showed.
    @MainActor func page(_ k: Int) async throws -> Listed<Item> {
        switch self {
        case .row(let cat, let id, _, let genre):
            return try await gather(1 + k * 4, 4, { n in
                let p = try await API.shared.row(cat, id, genre: genre, page: n)
                return Listed(list: p.items, more: p.more, pages: p.pages ?? 0)
            }, key: \.key, offset: 1)
        case .filter(let f): return try await Self.discover(f.kind, f.query, k)
        case .releases:
            let from = Calendar.current.date(byAdding: .month, value: -3, to: Date()) ?? Date()
            return try await Self.discover("movie", ["with_release_type": "4", "region": "US", "release_date.gte": Day.iso(from), "release_date.lte": Day.today,
                                                     "sort_by": "popularity.desc", "vote_count.gte": "10"], k)
        case .collection(let name, _): return Listed(list: try await API.shared.collection(name, limit: 250))
        }
    }

    @MainActor private static func discover(_ kind: String, _ q: [String: String], _ k: Int) async throws -> Listed<Item> {
        try await gather(k * 4, 4, { n in
            let p = try await API.shared.discover(kind, q, page: n)
            return Listed(list: p.items, more: p.more, pages: p.pages ?? 0)
        }, key: \.key)
    }
}
