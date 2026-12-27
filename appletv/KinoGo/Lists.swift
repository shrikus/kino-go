import SwiftUI

// The side menu's lists (client/src/screens/lists.tsx, filter.tsx, other.tsx): rows opened whole, releases, bookmarks,
// persons, a person, the catalog and the search.

/// One screen's page of a paged list: a few of the server's.
struct Listed<T> {
    var list: [T]
    var more = false
    var pages = 0 // 0: not known
    var notes: [String: String] = [:]
}

/// per of the server's pages from `from` as one of the screen's: the first says how many there are, the rest are asked
/// together; a title twice (a list moving between pages) shown once.
@MainActor func gather<T: Sendable>(_ from: Int, _ per: Int, _ load: @escaping @MainActor (Int) async throws -> Listed<T>, key: (T) -> String, offset: Int = 0) async throws -> Listed<T> {
    let first = try await load(from)
    let last = first.pages > 0 ? min(from + per, first.pages) : from + per
    var got: [Int: Listed<T>] = [from: first]
    if first.more, last > from + 1 {
        try await withThrowingTaskGroup(of: (Int, Listed<T>).self) { g in
            for n in from + 1..<last { g.addTask { @MainActor in (n, try await load(n)) } }
            for try await (n, l) in g { got[n] = l }
        }
    }
    let all = got.keys.sorted().map { got[$0]! }
    var seen = Set<String>(), out: [T] = [], notes: [String: String] = [:]
    for l in all {
        out += l.list.filter { seen.insert(key($0)).inserted }
        notes.merge(l.notes) { a, _ in a }
    }
    return Listed(list: out, more: all.last?.more ?? false, pages: first.pages > 0 ? (first.pages - offset + per - 1) / per : 0, notes: notes)
}

/// The pages of a list, one on the screen; the next one is fetched while this one is looked at.
@MainActor
final class Pages<T: Sendable>: ObservableObject {
    @Published private(set) var n = 0
    @Published private(set) var shown: Listed<T>?
    @Published private(set) var error = ""
    @Published private(set) var at = 0 // the page shown: the one before stays, faded, till the next is here
    private var ahead: (Int, Task<Listed<T>, Error>)?
    private var kept: [Int: Listed<T>] = [:] // the ones beside it
    private var warming: Task<Void, Never>?
    private let load: @MainActor (Int) async throws -> Listed<T>
    private let picture: @MainActor (T) -> URL?

    init(picture p: @escaping @MainActor (T) -> URL?, _ l: @escaping @MainActor (Int) async throws -> Listed<T>) {
        load = l
        picture = p
    }

    deinit { warming?.cancel() }

    var waiting: Bool { shown != nil && at != n }

    /// layer: the focus starts anew on the page that comes.
    func open(_ k: Int, _ layer: Layer? = nil) async {
        guard !waiting || !error.isEmpty else { return }
        error = ""
        n = k
        do {
            let l: Listed<T>
            if let a = kept[k] { l = a } else if let a = ahead, a.0 == k { l = try await a.1.value } else { l = try await load(k) }
            guard n == k else { return }
            if at != k { layer?.forget() }
            at = k
            shown = l
            kept[k] = l
            kept = kept.filter { abs($0.key - k) < 2 }
            warm(l.more ? k + 1 : nil)
        } catch {
            ahead = nil
            if !Task.isCancelled, n == k { self.error = error.localizedDescription }
        }
    }

    /// The next page and the pictures of its first lines.
    private func warm(_ k: Int?) {
        warming?.cancel()
        guard let k else { return ahead = nil }
        let load = load, picture = picture, have = kept[k]
        let t = Task { if let have { have } else { try await load(k) } }
        ahead = (k, t)
        warming = Task {
            guard let l = try? await t.value else { return }
            for u in l.list.prefix(28).compactMap(picture) { if !Task.isCancelled { await Picture.warm(u) } }
        }
    }

    var hint: String { n > 0 || shown?.more == true ? "страница \(n + 1)" + ((shown?.pages ?? 0) > 1 ? " из \(shown!.pages)" : "") : "" }
}

/// «← Назад», «Дальше →» in a grid.
struct MoreFace: View {
    var text: String
    var arrow: String
    var on: Bool

    var body: some View {
        VStack(spacing: rem(0.4)) {
            Text(text).font(.kg(1.3, 700))
            Text(arrow).font(.kg(2))
        }
        .foregroundStyle(on ? Color.ink : .muted)
    }
}

struct ListingView: View {
    var listing: Listing
    @StateObject private var pages: Pages<Item>
    @Environment(\.layer) private var layer

    init(listing l: Listing) {
        listing = l
        _pages = StateObject(wrappedValue: Pages(picture: { API.shared.image($0.poster, Look.poster(PosterTile.cell)) }) { try await l.page($0) })
    }

    var body: some View {
        let order: String = { if case .filter(let f) = listing { return Filter.sorts.first { $0.0 == f.sort }?.1 ?? "" } else { return listing == .releases ? "Вышли в цифре за последние три месяца — их уже раздают в хорошем качестве" : "" } }()
        let hint = [order, pages.hint].filter { !$0.isEmpty }.joined(separator: " · ")
        Page(title: listing.title, hint: hint.prefix(1).uppercased() + hint.dropFirst()) {
            if !pages.error.isEmpty {
                Trouble(text: pages.error) { Task { await pages.open(pages.n) } }
            } else if let l = pages.shown {
                if l.list.isEmpty, pages.n == 0 {
                    Text({ if case .filter = listing { return true } else { return false } }() ? "Ничего не нашлось — попробуйте убрать часть условий" : "Ничего не нашлось").foregroundStyle(Color.muted)
                } else {
                    PosterGrid(items: l.list, notes: l.notes, back: pages.at > 0 ? { turn(-1) } : nil, next: l.more ? { turn(1) } : nil).opacity(pages.waiting ? 0.5 : 1)
                }
            } else {
                Wait()
            }
        }
        .id(pages.at) // a page opens at its top
        .task { if pages.shown == nil { await pages.open(0) } }
    }

    private func turn(_ by: Int) { Task { await pages.open(pages.at + by, layer) } }
}

// MARK: bookmarks, history

struct LibraryView: View {
    var past: Bool
    @EnvironmentObject private var lib: Library
    @Environment(\.shown) private var shown
    @State private var notes: [String: String] = [:]
    @State private var hot: Set<String> = []

    private var items: [Item] { past ? lib.history.map(\.item) : lib.bookmarks }

    var body: some View {
        let l = items
        Page(title: past ? "История" : "Закладки") {
            if l.isEmpty { Text(past ? "Пока ничего не смотрели" : "Закладок пока нет").foregroundStyle(Color.muted) } else {
                PosterGrid(items: l, notes: notes, hot: hot, menu: past ? .history : .bookmark)
            }
        }
        .task(id: shown ? l.filter(\.isSeries).map(\.id) : []) { await ask(l.filter(\.isSeries).map(\.id)) }
    }

    /// When a series goes on (a new episode out: lit), or that it is over.
    private func ask(_ ids: [ItemID]) async {
        guard !ids.isEmpty, let r = try? await API.shared.next(ids) else { return }
        var out: [String: String] = [:], lit: Set<String> = []
        for (id, n) in r {
            let k = "tv:" + id, e = Say.episode(n.s, n.e)
            if let d = n.date, !d.isEmpty {
                if d <= Day.today { lit.insert(k) }
                out[k] = d <= Day.today ? "Новая серия " + e : e + " · " + Day.short(d)
            } else if n.ended == true { out[k] = "Завершён" }
        }
        notes = out
        hot = lit
    }
}

// MARK: people

struct PersonRef: Hashable {
    var id: Int
    var kp: String?
    var name: String
}

struct PersonTile: View {
    static let width: CGFloat = 10.1 // in a row; in a grid as many as fit
    var ref: PersonRef
    var photo: String?
    var note: String?
    var cell = PersonTile.width
    var start = false
    var focus: () -> Void = {}
    @EnvironmentObject private var shell: Shell

    var body: some View {
        Press(start: start, action: open, focus: { if $0 { focus() } }) { on in
            VStack(spacing: 0) {
                ZStack {
                    Color.surface
                    Text(ref.name.split { " -".contains($0) }.prefix(2).map { $0.prefix(1) }.joined().uppercased()).font(.kg(2.2, 700)).foregroundStyle(Color.muted)
                    Picture(url: API.shared.image(photo, Look.poster(9)))
                }
                .frame(width: rem(9), height: rem(9)).clipShape(Circle())
                .overlay { if on { Circle().strokeBorder(Color.accent, lineWidth: rem(0.22)).padding(-rem(0.47)) } }
                Text(ref.name).font(.kg(1, 600)).foregroundStyle(on ? Color.ink : .strong).multilineTextAlignment(.center).lineLimit(2).fixedSize(horizontal: false, vertical: true).padding(.top, rem(0.9))
                if let n = note, !n.isEmpty { Text(n).font(.kg(0.85)).foregroundStyle(Color.muted).multilineTextAlignment(.center).lineLimit(2).padding(.top, rem(0.2)) }
            }
            .frame(width: rem(cell), alignment: .top)
        }
    }

    private func open() {
        // Kinopoisk's person may be told by their photo's address alone; one without any is looked for by the name
        let own = photo.flatMap { p in p.hasPrefix("/m/ratings/kp/staff/") ? p.split(separator: "/").last.map { "kp-" + $0 } : nil }
        if ref.id > 0 || ref.kp != nil { shell.go(.person(ref, photo)) } else if let own { shell.go(.person(PersonRef(id: 0, kp: own, name: ref.name), photo)) } else { shell.go(.find(ref.name)) }
    }
}

struct PersonsGrid: View {
    var list: [Person]
    var back: (() -> Void)?
    var next: (() -> Void)?
    var start = true
    @EnvironmentObject private var glow: Glow

    private var many: Int { PosterTile.columns(10) }
    private var cell: CGFloat { PosterTile.fit(CGFloat(many), 1.2) }

    var body: some View {
        LazyVGrid(columns: Array(repeating: GridItem(.fixed(rem(cell)), spacing: rem(1.2), alignment: .top), count: many), alignment: .leading, spacing: rem(1.8)) {
            if let back { more("Назад", "←", back) }
            ForEach(Array(list.enumerated()), id: \.element.id) { n, p in
                PersonTile(ref: PersonRef(id: p.id, name: p.name), photo: p.photo, note: p.known, cell: cell, start: start && n == 0) {
                    if p.photo != nil { glow.show(Item(id: .number(p.id), type: "movie", title: p.name, poster: p.photo)) }
                }
            }
            if let next { more("Дальше", "→", next) }
        }
        .focusSection()
    }

    private func more(_ t: String, _ a: String, _ act: @escaping () -> Void) -> some View {
        Press(action: act) { on in
            MoreFace(text: t, arrow: a, on: on).scaleEffect(0.8).frame(width: rem(9), height: rem(9)).background(on ? Color.surface2 : Color.veil.opacity(0.06), in: Circle())
                .overlay { if on { Circle().strokeBorder(Color.accent, lineWidth: rem(0.22)).padding(-rem(0.47)) } }
                .frame(width: rem(cell))
        }
    }
}

struct PersonsView: View {
    @Environment(\.layer) private var layer
    @StateObject private var pages = Pages<Person>(picture: { API.shared.image($0.photo, Look.poster(9)) }) { k in
        try await gather(k * 4, 4, { try await API.shared.persons(page: $0) }, key: { String($0.id) })
    }

    var body: some View {
        Page(title: "Персоны", hint: pages.hint.prefix(1).uppercased() + pages.hint.dropFirst()) {
            if !pages.error.isEmpty { Trouble(text: pages.error) { Task { await pages.open(pages.n) } } } else if let l = pages.shown {
                PersonsGrid(list: l.list, back: pages.at > 0 ? { turn(-1) } : nil, next: l.more ? { turn(1) } : nil).opacity(pages.waiting ? 0.5 : 1)
            } else { Wait() }
        }
        .id(pages.at)
        .task { if pages.shown == nil { await pages.open(0) } }
    }

    private func turn(_ by: Int) { Task { await pages.open(pages.at + by, layer) } }
}

struct PersonView: View {
    var ref: PersonRef
    var photo: String?
    @EnvironmentObject private var lib: Library
    @EnvironmentObject private var shell: Shell
    @State private var page: PersonPage?
    @State private var kp: KPPerson?
    @State private var facts: [String] = []
    @State private var at = Rows()
    @State private var error = ""
    @State private var role = ""

    var body: some View {
        ScrollViewReader { to in
            Page(inset: false, rows: at) {
                if let p = page {
                    VStack(alignment: .leading, spacing: 0) {
                        head(p) { at.at("top", to) }.row("head", at)
                        if !facts.isEmpty, lib.setting("cardFacts", true) {
                            Strip(title: "Знаете ли вы, что…", gap: 0.8) { ForEach(facts, id: \.self) { f in FactTile(fact: Fact(text: f)) { at.at("facts", to) } } }.padding(.top, rem(1.4)).row("facts", at)
                        }
                        ForEach(p.rows ?? []) { r in
                            if !r.items.isEmpty { PosterRow(title: r.title, items: r.items, start: r.id == p.rows?.first?.id && p.photo == nil) { at.at(r.id, to) }.padding(.top, rem(1.4)).row(r.id, at) }
                        }
                        if let l = p.roles, !l.isEmpty { filmography(l) { at.at("roles", to) }.padding(.top, rem(1.4)).row("roles", at) }
                    }
                } else if !error.isEmpty {
                    Trouble(text: error) { Task { await load() } }.padding(.horizontal, rem(3))
                } else {
                    Wait().padding(.horizontal, rem(3))
                }
            }
        }
        .task { if page == nil { await load() } }
    }

    private func head(_ p: PersonPage, _ at: @escaping () -> Void) -> some View {
        HStack(alignment: .top, spacing: rem(2.5)) {
            if let f = p.photo ?? photo {
                Press(start: true, action: { shell.open(bare: true) { PictureView(small: API.shared.image(f, "w342"), big: API.shared.image(f, "original")) } }, focus: { if $0 { at() } }) { on in
                    Picture(url: API.shared.image(f, Look.poster(14))).background(Color.surface).frame(width: rem(14), height: rem(21)).clipShape(RoundedRectangle(cornerRadius: rem(0.6))).ring(on)
                }
            }
            VStack(alignment: .leading, spacing: rem(0.4)) {
                Text(p.name).font(.kg(2.6, 700)).lineLimit(2)
                if let o = p.original, !o.isEmpty, o != p.name { Text(o).font(.kg(1.15)).foregroundStyle(Color.soft2) }
                Group {
                    if !life(p).isEmpty { Text(life(p)) }
                    ForEach(kp?.lines ?? [], id: \.self) { Text($0) }
                }
                .foregroundStyle(Color.muted)
                if let b = p.bio, !b.isEmpty {
                    Clamped(text: b, lines: 7, focus: { if $0 { at() } }, more: true) { shell.open { Reading(title: p.name, text: b) } }.frame(maxWidth: rem(60), alignment: .leading).padding(.top, rem(0.6))
                }
            }
            .focusSection()
        }
        .padding(.horizontal, rem(3))
        .focusSection()
    }

    private func life(_ p: PersonPage) -> String {
        let she = p.gender == 1, he = p.gender == 2
        var l: [String] = []
        if let b = p.born, !b.isEmpty { l.append((she ? "Родилась " : he ? "Родился " : "Дата рождения: ") + Day.plain(b)) }
        if let d = p.died, !d.isEmpty { l.append((she ? "умерла " : he ? "умер " : "дата смерти: ") + Day.plain(d)) }
        if let w = [kp?.birth_place, p.place].compactMap({ $0 }).first(where: { !$0.isEmpty }) { l.append(w) }
        if let w = kp?.death_place, !w.isEmpty, !(p.died ?? "").isEmpty { l.append("место смерти: " + w) }
        return l.joined(separator: " · ")
    }

    private func filmography(_ l: [Row], _ at: @escaping () -> Void) -> some View {
        let cur = l.first { $0.id == role } ?? l[0]
        return VStack(alignment: .leading, spacing: rem(0.6)) {
            RowTitle(text: "Фильмография")
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: rem(0.5)) { ForEach(l) { r in TabPill(text: r.title, note: String(r.items.count), chosen: r.id == cur.id, focus: { if $0 { at() } }) { role = r.id } } }
                    .padding(.horizontal, rem(3)).padding(.vertical, rem(0.3))
            }
            .scrollClipDisabled()
            .focusSection()
            PosterRow(title: "", items: cur.items, focus: at).id(cur.id)
        }
    }

    private func load() async {
        error = ""
        do {
            if let id = ref.kp {
                let k = try await API.shared.person(kp: id)
                kp = k
                facts = k.facts ?? []
                page = k.page
                return
            }
            // together with the page: their lines came in under a page already drawn; Kinopoisk slow — the page first
            let more = Task { try? await API.shared.about(person: ref.id) }
            let p = try await API.shared.person(ref.id)
            let late = Task { try? await Task.sleep(for: .seconds(2.5)); more.isCancelled ? () : (page = page ?? p) }
            let m = await more.value
            late.cancel()
            kp = m?.person
            facts = (m?.facts ?? []).map(\.text)
            page = p
        } catch {
            if !Task.isCancelled { self.error = error.localizedDescription }
        }
    }
}

// MARK: the catalog

struct CatalogView: View {
    @EnvironmentObject private var shell: Shell
    @State private var filter = Self.kept
    @State private var genres: [String: [Genre]] = [:]
    @State private var error = ""
    @State private var at = Rows()

    private static var kept: Filter { UserDefaults.standard.data(forKey: "filter").flatMap { try? JSONDecoder().decode(Filter.self, from: $0) } ?? Filter() }

    var body: some View {
        ScrollViewReader { to in
            Page(rows: at) {
                if !error.isEmpty { Trouble(text: error) { Task { await load() } } } else if genres.isEmpty { Wait() } else {
                    heading("Подборка")
                    bar { at.at("top", to) }.padding(.bottom, rem(2.2))
                    block("movie", "Фильмы")
                    block("tv", "Сериалы")
                }
            }
        }
        .task { if genres.isEmpty { await load() } }
        .onChange(of: filter) { was, now in
            // the genres are the kind's own
            if was.kind != now.kind, !(genres[now.kind] ?? []).contains(where: { $0.id == now.genre }) { filter.genre = "" }
            UserDefaults.standard.set(try? JSONEncoder().encode(filter), forKey: "filter")
        }
    }

    private func heading(_ t: String) -> some View { Text(t).font(.kg(1.4, 700)).padding(.bottom, rem(1)) }

    private func bar(_ at: @escaping () -> Void) -> some View {
        HStack(spacing: rem(0.8)) {
            chip("Что", Filter.kinds, filter.kind, at, start: true) { filter.kind = $0 }
            chip("Жанр", [("", "Любой")] + (genres[filter.kind] ?? []).map { ($0.id, $0.title) }, filter.genre, at) { filter.genre = $0 }
            face("Год", Filter.name(year: filter.year), false, at) { shell.open { YearPick(value: filter.year) { filter.year = $0 } } }
            chip("Страна", Filter.countries, filter.country, at) { filter.country = $0 }
            chip("Рейтинг", Filter.mins, filter.min, at) { filter.min = $0 }
            chip("Порядок", Filter.sorts, filter.sort, at) { filter.sort = $0 }
            Pill(text: "Показать", primary: true, focus: { if $0 { at() } }) {
                var f = filter
                f.genreTitle = genres[f.kind]?.first { $0.id == f.genre }?.title ?? ""
                shell.go(.list(.filter(f)))
            }
        }
        .focusSection()
    }

    private func chip<T: Hashable>(_ name: String, _ options: [(T, String)], _ value: T, _ at: @escaping () -> Void, start: Bool = false, _ choose: @escaping (T) -> Void) -> some View {
        face(name, options.first { $0.0 == value }?.1 ?? options[0].1, start, at) { shell.open { Pick(title: name, options: options, value: value, choose: choose) } }
    }

    private func face(_ name: String, _ value: String, _ start: Bool, _ at: @escaping () -> Void, _ act: @escaping () -> Void) -> some View {
        Press(start: start, action: act, focus: { if $0 { at() } }) { on in
            VStack(alignment: .leading, spacing: rem(0.1)) {
                Text(name.uppercased()).font(.kg(0.75, 700)).kerning(rem(0.045)).foregroundStyle(on ? Color.onFocus : Color.muted)
                Text(value).font(.kg(1.1, 600)).foregroundStyle(on ? Color.onFocus : ["Любой", "Любая"].contains(value) ? Color.ink : .accent)
            }
            .lineLimit(1).padding(.horizontal, rem(1.3)).padding(.vertical, rem(0.55)).frame(minWidth: rem(8), alignment: .leading)
            .background(on ? Color.ink : .surface2, in: RoundedRectangle(cornerRadius: rem(1)))
        }
    }

    private var many: Int { PosterTile.columns(17) }
    private var wide: CGFloat { PosterTile.fit(CGFloat(many), 1.2) }

    private func block(_ kind: String, _ title: String) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            heading(title)
            LazyVGrid(columns: Array(repeating: GridItem(.fixed(rem(wide)), spacing: rem(1.2)), count: many), alignment: .leading, spacing: rem(1.2)) {
                ForEach(genres[kind] ?? [], id: \.id) { g in
                    Press(action: { shell.go(.genre(kind, g.id, (kind == "tv" ? "Сериалы: " : "Фильмы: ") + g.title)) }, focus: { if $0 { at.free() } }) { on in
                        ZStack(alignment: .bottomLeading) {
                            Color.surface
                            Picture(url: API.shared.image(g.backdrop, Look.still(21.4)))
                            LinearGradient(stops: [.init(color: .black.opacity(0.85), location: 0), .init(color: .black.opacity(0.1), location: 0.6)], startPoint: .bottom, endPoint: .top)
                            Text(g.title).font(.kg(1.3, 700)).foregroundStyle(.white).padding(.leading, rem(1)).padding(.bottom, rem(0.8))
                        }
                        .frame(width: rem(wide), height: rem(wide * 9 / 16)).clipShape(RoundedRectangle(cornerRadius: rem(0.6))).ring(on)
                    }
                }
            }
        }
        .padding(.bottom, rem(2))
        .focusSection()
    }

    private func load() async {
        error = ""
        do { genres = try await API.shared.genres() } catch {
            if !Task.isCancelled { self.error = error.localizedDescription }
        }
    }
}

/// Any year, a decade, or a year of it: a line a decade, the newest first.
private struct YearPick: View {
    var value: String
    var choose: (String) -> Void
    @EnvironmentObject private var shell: Shell

    var body: some View {
        let now = Calendar.current.component(.year, from: Date())
        Box(title: "Год", width: 62) {
            Fit(max: 38) {
                VStack(alignment: .leading, spacing: rem(0.5)) {
                    button("", "Любой")
                    ForEach(Array(stride(from: now - now % 10, through: 1910, by: -10)), id: \.self) { d in
                        HStack(spacing: rem(0.4)) {
                            button("\(d)s", "\(d)-е").frame(width: rem(7), alignment: .leading)
                            ForEach(d...min(d + 9, now), id: \.self) { button(String($0), String($0)) }
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .focusSection()
                    }
                }
                .padding(rem(0.3))
            }
        }
    }

    private func button(_ v: String, _ t: String) -> some View {
        Press(start: v == value, action: {
            shell.close()
            choose(v)
        }) { on in
            Text(t).font(.kg(1, 600)).foregroundStyle(on ? Color.onFocus : v == value ? Color.said : .ink).padding(.vertical, rem(0.5)).padding(.horizontal, rem(0.8)).frame(minWidth: rem(4.6))
                .background(on ? Color.ink : v == value ? .accent.opacity(0.18) : .surface2, in: Capsule())
        }
    }
}

// MARK: the search

struct SearchView: View {
    @State var text = ""
    @EnvironmentObject private var lib: Library
    @State private var asked = ""
    @State private var items: [Item]?
    @State private var people: [Person] = []
    @State private var persons = false // the tab
    @State private var error = ""

    var body: some View {
        Page {
            Field(text: $text, hint: "Фильм, сериал или актёр", width: 50, start: asked.isEmpty).padding(.bottom, rem(2))
            if text.isEmpty {
                if !lib.searches.isEmpty { past }
            } else if !error.isEmpty {
                Text("Поиск не удался: " + error).foregroundStyle(Color.bad).padding(.bottom, rem(1.2))
                Pill(text: "Повторить", start: true) { Task { await find() } }
            } else if let items {
                let both = !items.isEmpty && !people.isEmpty, who = both ? persons : items.isEmpty
                if both {
                    HStack(spacing: rem(0.5)) {
                        TabPill(text: "Фильмы и сериалы", note: String(items.count), chosen: !persons) { persons = false }
                        TabPill(text: "Персоны", note: String(people.count), chosen: persons) { persons = true }
                    }
                    .focusSection().padding(.bottom, rem(1.3))
                }
                if items.isEmpty, people.isEmpty { Text("Ничего не нашлось").foregroundStyle(Color.muted) } else if who { PersonsGrid(list: people) } else { PosterGrid(items: items) }
            } else {
                Wait()
            }
        }
        .task(id: text) { await find() }
    }

    private var past: some View {
        VStack(alignment: .leading, spacing: rem(1)) {
            Text("Вы искали").font(.kg(1.4, 800))
            Flow {
                ForEach(lib.searches, id: \.self) { q in
                    Press(action: { text = q }) { on in
                        HStack(spacing: rem(0.5)) {
                            Icon(.history, 1.1).foregroundStyle(on ? Color.onFocus : Color.muted)
                            Text(q).lineLimit(1)
                        }
                        .modifier(Past(on: on, clear: false))
                    }
                }
                Press(action: { lib.clearSearches() }) { on in Text("Очистить").foregroundStyle(on ? Color.onFocus : Color.muted).modifier(Past(on: on, clear: true)) }
            }
            .focusSection()
        }
    }

    private struct Past: ViewModifier {
        var on: Bool
        var clear: Bool

        func body(content: Content) -> some View {
            content.font(.kg(1.1)).foregroundStyle(on ? Color.onFocus : Color.ink).padding(.horizontal, rem(1.1)).padding(.vertical, rem(0.55))
                .background(on ? Color.ink : clear ? .clear : .surface, in: Capsule())
        }
    }

    private func find() async {
        let q = text.trimmingCharacters(in: .whitespaces)
        guard q != asked || !error.isEmpty else { return }
        asked = q
        items = nil
        people = []
        persons = false
        error = ""
        guard !q.isEmpty else { return }
        do {
            async let found = q.count >= 2 ? try? API.shared.people(q) : []
            let l = try await API.shared.search(q)
            let p = await found ?? []
            guard !Task.isCancelled else { return }
            people = p
            items = l
            if !l.isEmpty || !p.isEmpty { lib.searched(q) }
        } catch {
            if !Task.isCancelled {
                self.error = error.localizedDescription
                asked = ""
            }
        }
    }
}

/// A line to type in: OK opens the system's keyboard.
struct Field: View {
    @Binding var text: String
    var hint: String
    var secret = false
    var keys = UIKeyboardType.default
    var width: CGFloat = 50
    var start = false
    var done: () -> Void = {}
    @State private var typing = false

    var body: some View {
        Press(start: start, action: { typing = true }) { on in
            Text(text.isEmpty ? hint : secret ? String(repeating: "•", count: text.count) : text).font(.kg(1.4)).lineLimit(1).truncationMode(.head)
                .foregroundStyle(text.isEmpty ? Color.muted : .ink)
                .padding(.horizontal, rem(1.4)).frame(width: rem(width), height: rem(3.9), alignment: .leading)
                .background { Typing(text: $text, on: $typing, hint: hint, secret: secret, keys: keys, done: done).opacity(0.02) }
                .background(Color.surface2, in: Capsule())
                .overlay { if on { Capsule().strokeBorder(Color.accent, lineWidth: rem(0.2)).padding(-rem(0.2)) } }
        }
    }
}

private struct Typing: UIViewRepresentable {
    @Binding var text: String
    @Binding var on: Bool
    var hint: String
    var secret: Bool
    var keys: UIKeyboardType
    var done: () -> Void

    /// Opened by the line it stands behind, never stopped at by itself.
    final class Input: UITextField {
        override var canBecomeFocused: Bool { false }
    }

    final class Pen: NSObject, UITextFieldDelegate {
        var now: Typing
        init(_ t: Typing) { now = t }

        func textFieldShouldReturn(_ f: UITextField) -> Bool {
            f.resignFirstResponder()
            return true
        }

        func textFieldDidEndEditing(_ f: UITextField) {
            now.on = false
            let t = f.text ?? ""
            if t != now.text { now.text = t }
            now.done()
        }
    }

    func makeCoordinator() -> Pen { Pen(self) }

    func makeUIView(context: Context) -> Input {
        let f = Input()
        f.delegate = context.coordinator
        f.placeholder = hint
        f.isSecureTextEntry = secret
        f.keyboardType = keys
        f.autocorrectionType = .no
        f.autocapitalizationType = .none
        f.returnKeyType = .done
        return f
    }

    func updateUIView(_ f: Input, context: Context) {
        context.coordinator.now = self
        if !f.isFirstResponder { f.text = text }
        if on, !f.isFirstResponder { DispatchQueue.main.async { f.becomeFirstResponder() } }
    }
}
