import SwiftUI

/// The home screen's rows, in the order and with the ones hidden as the user set them (client/src/menu.ts).
struct HomeRow: Identifiable, Hashable {
    var id: String
    var title: String

    static let all = [("continue", "Продолжить просмотр"), ("bookmarks", "Закладки"), ("trending", "Сейчас смотрят"), ("digital", "Новинки в цифре"),
                      ("tv_new", "Сериалы: новые сезоны"), ("calendar", "Скоро выйдет"), ("movies", "Популярные фильмы"), ("tv", "Популярные сериалы"),
                      ("week", "В тренде за неделю"), ("upcoming", "Смотрите в кинозалах"), ("top", "Топ фильмы"), ("top_tv", "Топ сериалы"),
                      ("kp:top250-movies", "Топ-250 Кинопоиска: фильмы"), ("kp:top250-tv", "Топ-250 Кинопоиска: сериалы"),
                      ("kp:popular", "Популярное на Кинопоиске"), ("mix", "Подборки: актёры, темы, жанры")].map { HomeRow(id: $0.0, title: $0.1) }

    @MainActor static func arranged(_ lib: Library, whole: Bool = false) -> [HomeRow] {
        let ids = arrange(all.map(\.id), lib.setting("homeOrder", [String]())), hidden = whole ? [] : lib.setting("homeHidden", [String]())
        return ids.filter { !hidden.contains($0) }.compactMap { id in all.first { $0.id == id } }
    }
}

/// The home screen, or a section (cat): rows of posters, the next ones as the viewer nears the end.
struct HomeView: View {
    var cat: String
    var genre: String
    @EnvironmentObject private var lib: Library
    @EnvironmentObject private var shell: Shell
    @Environment(\.shown) private var shown
    @State private var rows: [Row]
    @State private var page: Int
    @State private var at = Rows(whole: false)
    @State private var more: Bool
    @State private var busy = false
    @State private var error = ""
    @State private var slow = false // the wait is one to notice
    @State private var late = false // the answer on the series is not waited for any longer
    @Environment(\.layer) private var layer
    @State private var soon: [API.Coming]
    @State private var lists: [String: [Item]]

    /// A screen's first rows as they last came, for this run: one opened again draws them at once.
    private struct First {
        var rows: [Row] = []
        var page = 0
        var more = true
        var soon: [API.Coming] = []
        var lists: [String: [Item]] = [:]
        var at = Date()
        var fresh: Bool { Date().timeIntervalSince(at) < 1800 }
    }

    @MainActor private static var firsts: [String: First] = [:]
    @MainActor static func forget() { firsts = [:] }
    private var key: String { cat + "|" + genre }

    init(cat: String, genre: String = "") {
        self.cat = cat
        self.genre = genre
        let f = Self.firsts[cat + "|" + genre].flatMap { $0.fresh ? $0 : nil } ?? First()
        _rows = State(initialValue: f.rows)
        _page = State(initialValue: f.page)
        _more = State(initialValue: f.more)
        _soon = State(initialValue: f.soon)
        _lists = State(initialValue: f.lists)
    }

    var body: some View {
        ScrollViewReader { to in
            Page(inset: false, rows: at) {
                LazyVStack(alignment: .leading, spacing: 0) {
                    let l = lines, first = l.first.map { $0.id + ($0.items.first?.key ?? "") }
                    ForEach(Array(l.enumerated()), id: \.element.id) { n, x in
                        PosterRow(title: x.title, items: x.items, notes: x.notes, menu: x.menu, more: x.more, start: n == 0, photo: x.photo, wide: x.wide) {
                            at.line = x.id
                            at.at(n == 0 ? "top" : x.id, to)
                        }
                        .padding(.top, n == 0 ? 0 : rem(1.8)) // the row's own: at the page's top its title stands clear of the shade there
                        .row(x.id, at)
                        .onAppear { if n >= l.count - 3 { Task { await load() } } }
                    }
                    if !error.isEmpty {
                        Trouble(text: error) { Task { await load() } }.padding(.horizontal, rem(3))
                    } else if l.isEmpty, slow {
                        Wait(text: "Загружаю каталог").padding(.horizontal, rem(3))
                    }
                    // the viewer's own rows came after the others: the focus goes up to them, unless they have walked on
                    Color.clear.frame(height: 0).onChange(of: first) { was, _ in
                        guard was != nil, let layer else { return }
                        if layer.walked { at.stay(l.first?.id, to) } else {
                            at.free()
                            layer.restart()
                        }
                    }
                }
            }
        }
        .task {
            if rows.isEmpty { await load() }
            await others()
        }
        .task(id: shown ? lib.recentSeries : []) { if shown, cat.isEmpty { await lib.learn() } }
        .task {
            try? await Task.sleep(for: .seconds(0.4))
            slow = true
        }
        .task {
            try? await Task.sleep(for: .seconds(2.5))
            late = true
        }
    }

    private struct Line: Identifiable {
        var id: String
        var title: String
        var items: [Item]
        var notes: [String: String] = [:]
        var menu = PosterMenu.plain
        var more: (() -> Void)?
        var photo: String?
        var wide = false
    }

    private func line(_ r: Row) -> Line {
        // a person's row opens the person, another one the row whole
        if let m = r.id.range(of: #"_p\d+$"#, options: .regularExpression), let id = Int(r.id[m].dropFirst(2)) {
            return Line(id: r.id, title: r.title, items: r.items, more: { shell.go(.person(PersonRef(id: id, name: r.title), nil)) }, photo: r.photo)
        }
        return Line(id: r.id, title: r.title, items: r.items, more: r.more == true ? { shell.go(.list(.row(cat: cat, id: r.id, title: r.title, genre: genre))) } : nil, photo: r.photo, wide: r.wide == true)
    }

    private static func notes(_ l: [(Item, String)]) -> [String: String] { Dictionary(l.map { ($0.0.key, $0.1) }, uniquingKeysWith: { a, _ in a }) }

    /// The rows in the viewer's order; one not here yet holds the ones after it: they do not jump down under the remote.
    private var lines: [Line] {
        guard cat.isEmpty else { return rows.map(line) }
        var out: [Line] = []
        for h in HomeRow.arranged(lib) {
            switch h.id {
            case "continue":
                // which of the finished series go on is not known yet: a row that came over the others would leave the focus below it
                if !late, lib.asked.isEmpty, lib.history.contains(where: { $0.item.isSeries && $0.done && !$0.hidden }) { return out.filter { !$0.items.isEmpty } }
                let on = lib.continuing
                out.append(Line(id: h.id, title: h.title, items: on.map(\.item), notes: Self.notes(on.map { ($0.item, lib.note($0)) }), menu: .continuing))
            case "bookmarks": out.append(Line(id: h.id, title: h.title, items: Array(lib.bookmarks.prefix(20))))
            case "calendar": out.append(Line(id: h.id, title: h.title, items: soon.map(\.item), notes: Self.notes(soon.map { ($0.item, Day.short($0.date)) })))
            case "mix": out += rows.filter { r in !HomeRow.all.contains { $0.id == r.id } }.map(line)
            default:
                if h.id.hasPrefix("kp:") { out.append(Line(id: h.id, title: h.title, items: lists[h.id] ?? [])) } else if let r = rows.first(where: { $0.id == h.id }) {
                    out.append(line(r))
                } else if page < 2, more { return out.filter { !$0.items.isEmpty } }
            }
        }
        return out.filter { !$0.items.isEmpty }
    }

    /// What the home screen has besides the server's rows.
    private func others() async {
        guard cat.isEmpty else { return }
        if soon.isEmpty, let l = try? await API.shared.calendar(days: 45) { soon = Array(l.prefix(40)) }
        for h in HomeRow.arranged(lib) where h.id.hasPrefix("kp:") && lists[h.id] == nil {
            lists[h.id] = try? await API.shared.collection(String(h.id.dropFirst(3)), limit: 40)
        }
        Self.firsts[key]?.soon = soon
        Self.firsts[key]?.lists = lists
    }

    private func load() async {
        guard more, !busy else { return }
        busy = true
        defer { busy = false }
        error = ""
        let first = page == 0
        do {
            let p = try await API.shared.home(cat, genre: genre, page: page)
            let have = Set(rows.map(\.id))
            rows += p.rows.filter { !have.contains($0.id) && !$0.items.isEmpty }
            page += 1
            more = p.more
            // the fixed rows come in the first two pages: both before the viewer walks
            if cat.isEmpty, page == 1, more {
                let q = try await API.shared.home(cat, genre: genre, page: page)
                let have = Set(rows.map(\.id))
                rows += q.rows.filter { !have.contains($0.id) && !$0.items.isEmpty }
                page += 1
                more = q.more
            }
            if first {
                if Self.firsts.count > 12, let old = Self.firsts.min(by: { $0.value.at < $1.value.at })?.key { Self.firsts[old] = nil }
                Self.firsts[key] = First(rows: rows, page: page, more: more, soon: soon, lists: lists)
            }
        } catch is CancellationError {
        } catch {
            if (error as? URLError)?.code != .cancelled { self.error = error.localizedDescription }
        }
    }
}
