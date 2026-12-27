import Combine
import SwiftUI

/// Where the viewer can be.
enum Route: Hashable {
    case home, section(String), persons, catalog, releases, live, radio, bookmarks, history, torrents, settings, status, search
    case find(String) // the search with its words
    case page(SettingsPage), card(Item), watch(ReleaseQuery), list(Listing), person(PersonRef, String?), genre(String, String, String)

    var isSettings: Bool { if case .page = self { true } else { self == .settings } }
    var isSearch: Bool { if case .find = self { true } else { self == .search } }
}

/// What the remote moves in: a screen, the side menu, the top bar, a window. It knows what was focused in it last.
@MainActor
final class Layer: ObservableObject, Identifiable {
    let id = UUID()
    /// Nothing to focus yet: a hidden stop holds the remote meanwhile.
    @Published private(set) var empty = true
    private(set) var steps = 0
    var walked = false // the viewer has moved in it
    var back: (() -> Bool)? // the screen's own step back, before the shell's
    var opened = false // the first focus was given
    var claimed: UUID? // to whom
    private var presses = 0
    private var last: (id: UUID, again: () -> Void)?
    private var here: UUID? // focused now
    private var lost = false // the last one is gone
    /// Where to come back instead of the last one: puts the focus there, answers whether it is there already.
    var aim: (() -> Bool)?

    func came() {
        presses += 1
        if empty { DispatchQueue.main.async { self.empty = self.presses == 0 } }
    }

    /// Nothing was focused here yet, or what was is gone from the screen (a list that came anew).
    var free: Bool { (here == nil && (last == nil || lost)) || (!opened && steps < 2) }

    func gone(_ id: UUID) {
        presses -= 1
        if here == id { here = nil }
        if last?.id == id { lost = true }
        if presses == 0 {
            DispatchQueue.main.async { self.empty = self.presses == 0 }
            last = nil
        }
    }

    func took(_ id: UUID, _ again: @escaping () -> Void) {
        steps += 1
        last = (id, again)
        lost = false
        here = id
    }

    func left(_ id: UUID) { if here == id { here = nil } }

    var scrolled: () -> Bool = { false } // its page is not at the top: «up» may only be scrolling yet
    fileprivate var first: (() -> Void)? // puts the focus on the place the screen opens on
    /// Something to stop at, and the remote is at nothing.
    fileprivate var astray: Bool { presses > 0 && here == nil }

    /// The engine lost the focus (a row left while it was moving there): back to the last place, else to the first.
    fileprivate func rescue() {
        guard astray else { return }
        if let l = last, !lost { l.again() } else { first?() }
    }

    /// Back on what was focused, as it is known now: the views may not take the focus again yet, and the system puts it
    /// on the first one meanwhile. A few tries.
    func restore() {
        if let there = aim {
            aim = nil
            Task {
                for wait in [0, 60, 150, 300] {
                    try? await Task.sleep(for: .milliseconds(wait))
                    if there() { return }
                }
            }
            return
        }
        guard let t = last else { return }
        Task {
            for wait in [0, 60, 150, 300] {
                try? await Task.sleep(for: .milliseconds(wait))
                if here == t.id { return }
                t.again()
            }
        }
    }
    /// The first place is another one now and the viewer has not moved yet: the focus goes there.
    func restart() {
        guard !walked else { return }
        forget()
    }

    /// The next opening starts from its own place again.
    func forget() {
        walked = false
        here = nil
        lost = false
        last = nil
        opened = false
        steps = 0
    }
}

@MainActor
final class Shell: ObservableObject {
    @MainActor
    final class Step: Identifiable {
        let id = UUID()
        let route: Route
        let layer = Layer()
        init(_ r: Route) { route = r }
    }

    @MainActor struct Window: Identifiable {
        let id = UUID()
        let layer = Layer()
        var bare = false // no box: the view's own whole screen
        var view: AnyView
    }

    @Published private(set) var stack: [Step]
    @Published private(set) var side = false
    @Published private(set) var bar = false
    @Published private(set) var windows: [Window] = []
    @Published private(set) var said: String?
    let sideLayer: Layer, barLayer: Layer
    /// Any key of the remote.
    let stirred = PassthroughSubject<Void, Never>()
    private var saying: Task<Void, Never>?

    init() {
        sideLayer = Layer()
        barLayer = Layer()
        stack = [Step(.home)]
    }

    var top: Step { stack[stack.count - 1] }
    var layer: Layer { windows.last?.layer ?? (side ? sideLayer : bar ? barLayer : top.layer) }

    private func settle() { layer.restore() }

    func go(_ r: Route) {
        side = false
        bar = false
        guard top.route != r else { return settle() }
        stack.append(Step(r))
    }

    /// A section of the menu: a new way from its own screen, the one shown too.
    func section(_ r: Route) {
        side = false
        bar = false
        stack = [Step(r)]
    }

    /// Settings, or a page of them, never one over another (client/src/router.ts openSettings).
    func settings(_ page: SettingsPage? = nil) {
        let now = top.route, r = page.map { Route.page($0) } ?? .settings
        guard now != r, now.isSettings, now != .settings else { return go(r) }
        side = false
        bar = false
        if page == nil, stack.count > 1, stack[stack.count - 2].route == .settings {
            stack.removeLast()
            return settle()
        }
        stack[stack.count - 1] = Step(r)
    }

    var root: Route { stack[0].route }

    /// Back: a window, the menu, a screen (from the bar too); then the menu, and out of the app from it.
    var leaves: Bool { windows.isEmpty && side && stack.count == 1 }

    func back() {
        stirred.send()
        if !windows.isEmpty { return close() }
        if side {
            side = false
            return settle()
        }
        if bar { bar = false } else if top.layer.back?() == true { return }
        if stack.count > 1 {
            stack.removeLast()
            return settle()
        }
        openSide()
    }

    func openSide() {
        sideLayer.forget()
        bar = false
        side = true
    }

    /// The remote went no further that way.
    func edge(_ d: MoveCommandDirection) {
        guard windows.isEmpty else { return }
        switch d {
        case .left: if !side { openSide() }
        case .right: if side { back() }
        case .up: if !side, !bar { bar = true }
        case .down: if bar { leaveBar() }
        @unknown default: break
        }
    }

    func leaveBar() {
        bar = false
        settle()
    }

    func open(bare: Bool = false, @ViewBuilder _ v: () -> some View) { windows.append(Window(bare: bare, view: AnyView(v()))) }

    func close() {
        guard !windows.isEmpty else { return }
        windows.removeLast()
        settle()
    }

    /// A line at the screen's corner that goes away by itself.
    func say(_ text: String) {
        said = text
        saying?.cancel()
        saying = Task {
            try? await Task.sleep(for: .seconds(4))
            if !Task.isCancelled { said = nil }
        }
    }

    func reset() {
        windows = []
        side = false
        bar = false
        stack = [Step(.home)]
    }
}

private struct LayerKey: EnvironmentKey { static let defaultValue: Layer? = nil }

extension EnvironmentValues {
    var layer: Layer? {
        get { self[LayerKey.self] }
        set { self[LayerKey.self] = newValue }
    }
}

/// What the remote stops at and presses. label draws it by whether it is focused; hold — a long OK.
struct Press<Label: View>: View {
    var start = false // the screen opens on it
    var action: () -> Void
    var hold: (() -> Void)?
    var focus: ((Bool) -> Void)?
    @ViewBuilder var label: (Bool) -> Label
    @Environment(\.isEnabled) private var enabled
    @Environment(\.layer) private var layer
    @EnvironmentObject private var shell: Shell
    @FocusState private var on: Bool
    @State private var id = UUID()
    @State private var claiming: Task<Void, Never>?

    init(start: Bool = false, action: @escaping () -> Void, hold: (() -> Void)? = nil, focus: ((Bool) -> Void)? = nil, @ViewBuilder label: @escaping (Bool) -> Label) {
        self.start = start
        self.action = action
        self.hold = hold
        self.focus = focus
        self.label = label
    }

    var body: some View {
        label(on)
            .contentShape(Rectangle())
            .focusable(enabled)
            .focused($on)
            .focusEffectDisabled()
            .onLongPressGesture(minimumDuration: 0.6) {
                shell.stirred.send()
                (hold ?? action)()
            }
            .onTapGesture {
                shell.stirred.send()
                action()
            }
            .onMoveCommand(perform: moved)
            .onChange(of: on) { _, o in
                if o { layer?.took(id) { on = true } } else { layer?.left(id) }
                focus?(o)
            }
            .onAppear {
                layer?.came()
                claim()
            }
            .onDisappear { layer?.gone(id) }
            .onChange(of: enabled) { _, e in if e { claim() } }
            .onChange(of: start) { _, s in if s { claim() } else { claiming?.cancel() } } // another place is the first now
    }

    private func claim() {
        guard start, enabled, let l = layer else { return }
        l.first = { on = true }
        let was = l.steps
        // a view just come may not be in the focus engine yet, and the one it replaces may still be there: a few tries,
        // till the focus moves
        claiming?.cancel()
        claiming = Task {
            for wait in [0, 60, 150, 300, 600] {
                try? await Task.sleep(for: .milliseconds(wait))
                if Task.isCancelled || on || l.steps > was + 1 { return }
                guard l.free || l.claimed == id else { continue }
                l.opened = true
                l.claimed = id
                on = true
            }
        }
    }

    /// The focus did not move: the edge.
    private func moved(_ d: MoveCommandDirection) {
        shell.stirred.send()
        guard let l = layer else { return }
        l.walked = true
        let was = l.steps
        // a page under way up: the row above takes the focus only when it is in sight
        let wait = d == .up && l.scrolled() ? 0.7 : 0.12
        DispatchQueue.main.asyncAfter(deadline: .now() + wait) { if l.steps == was, on, shell.layer === l { shell.edge(d) } }
    }
}

/// A layer's content: only the active one takes the remote.
struct Lay<Content: View>: View {
    @ObservedObject var layer: Layer
    var active: Bool
    @ViewBuilder var content: Content
    @EnvironmentObject private var shell: Shell
    @FocusState private var held: Bool

    var body: some View {
        ZStack {
            if layer.empty {
                Color.clear.frame(width: 4, height: 4).focusable(active).focused($held).focusEffectDisabled()
                    .onMoveCommand { d in if d == .left || d == .up { shell.edge(d) } }
                    .onAppear { if active { DispatchQueue.main.async { held = true } } }
            }
            content
        }
        .environment(\.layer, layer)
        .disabled(!active)
    }
}

// MARK: the frame of it all

struct ShellView: View {
    @EnvironmentObject private var app: AppState
    @EnvironmentObject private var lib: Library
    @StateObject private var shell = Shell()
    @StateObject private var glow = Glow()
    @StateObject private var health = Health()

    var body: some View {
        ZStack(alignment: .topLeading) {
            if lib.setting("beauty", true) { GlowView() } else { Color.page }
            ForEach(shell.stack) { e in
                let on = e.id == shell.top.id
                Lay(layer: e.layer, active: on && shell.layer === e.layer) { ScreenView(route: e.route).environment(\.shown, on) }
                    .opacity(on ? 1 : 0)
            }
            TopBar()
            RadioBar()
            SideMenu()
            ForEach(shell.windows) { w in WindowView(window: w, active: shell.windows.last?.id == w.id) }
            if let s = shell.said {
                Text(s).font(.kg(1)).padding(.horizontal, rem(1.2)).padding(.vertical, rem(0.8)).background(Color.surface2, in: RoundedRectangle(cornerRadius: rem(0.6)))
                    .padding(.trailing, rem(3)).padding(.bottom, rem(2)).frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .bottomTrailing)
            }
        }
        .id(lib.setting("scale", 1.0)) // drawn anew at another size
        .font(.kg(1))
        .foregroundStyle(Color.ink)
        .ignoresSafeArea()
        .transaction { if !lib.setting("animation", true) { $0.animation = nil } }
        .onExitCommand(perform: shell.leaves ? nil : { shell.back() })
        .modifier(StartBack())
        .environmentObject(shell)
        .environmentObject(glow)
        .environmentObject(health)
        .task { await health.watch() }
        .task(id: lib.finished) { await lib.learn() }
        .task {
            var seen: ObjectIdentifier?
            while !Task.isCancelled {
                try? await Task.sleep(for: .milliseconds(500))
                let l = shell.layer
                let now = l.astray ? ObjectIdentifier(l) : nil
                if let now, now == seen { l.rescue() } // twice in a row: not a move under way
                seen = now
            }
        }
        .onChange(of: app.auth?.user?.name) { shell.reset() }
        .onChange(of: app.notice) { _, n in
            guard let n else { return }
            app.notice = nil
            shell.open { Notice(text: n) }
        }
    }
}

private struct ShownKey: EnvironmentKey { static let defaultValue = true }

extension EnvironmentValues {
    /// The screen is the top one of the stack.
    var shown: Bool {
        get { self[ShownKey.self] }
        set { self[ShownKey.self] = newValue }
    }
}

// MARK: the side menu

struct MenuItem: Identifiable {
    var id: String
    var title: String
    var sign: Sign
    var route: Route
    var group = 0
    var kids = false

    static let all: [MenuItem] = [
        .init(id: "search", title: "Поиск", sign: .search, route: .search, kids: true),
        .init(id: "home", title: "Главная", sign: .home, route: .home, kids: true),
        .init(id: "movie", title: "Фильмы", sign: .movie, route: .section("movie")),
        .init(id: "tv", title: "Сериалы", sign: .tv, route: .section("tv")),
        .init(id: "cartoons", title: "Мультфильмы", sign: .cartoon, route: .section("cartoons"), kids: true),
        .init(id: "anime", title: "Аниме", sign: .star, route: .section("anime")),
        .init(id: "persons", title: "Персоны", sign: .person, route: .persons),
        .init(id: "catalog", title: "Каталог", sign: .catalog, route: .catalog),
        .init(id: "releases", title: "Релизы", sign: .release, route: .releases),
        .init(id: "live", title: "ТВ", sign: .live, route: .live, kids: true),
        .init(id: "radio", title: "Радио", sign: .radio, route: .radio, kids: true),
        .init(id: "bookmarks", title: "Закладки", sign: .bookmark, route: .bookmarks, group: 1, kids: true),
        .init(id: "history", title: "История", sign: .history, route: .history, group: 1, kids: true),
        .init(id: "torrents", title: "Торренты", sign: .torrent, route: .torrents, group: 1),
        .init(id: "settings", title: "Настройки", sign: .settings, route: .settings, group: 2, kids: true),
        .init(id: "status", title: "Состояние", sign: .pulse, route: .status, group: 2),
    ]

    /// In the user's order, without the ones they hid (client/src/menu.ts).
    @MainActor static func arranged(_ lib: Library, whole: Bool = false) -> [MenuItem] {
        let ids = arrange(all.map(\.id), lib.setting("menuOrder", [String]()))
        let hidden = whole ? [] : lib.setting("menuHidden", [String]())
        return ids.filter { $0 == "settings" || !hidden.contains($0) }.compactMap { id in all.first { $0.id == id } }
    }
}

/// all in the user's order; one the order does not know stays after the one before it (menu.ts arrangeBy).
func arrange(_ all: [String], _ order: [String]) -> [String] {
    func place(_ id: String) -> Double {
        if let i = order.firstIndex(of: id) { return Double(i) }
        let d = all.firstIndex(of: id) ?? 0
        for x in all[..<d].reversed() { if let k = order.firstIndex(of: x) { return Double(k) + 0.5 + Double(d) / 1000 } }
        return -1 + Double(d) / 1000
    }
    return all.sorted { place($0) < place($1) }
}

private struct SideMenu: View {
    @EnvironmentObject private var shell: Shell
    @EnvironmentObject private var app: AppState
    @EnvironmentObject private var lib: Library
    @EnvironmentObject private var health: Health
    @ObservedObject private var brand = Brand.shared

    private var items: [(MenuItem, Bool)] {
        let l = MenuItem.arranged(lib).filter { (!app.kids || $0.kids) && ($0.id != "live" || (health.television && app.auth?.user?.guest != true)) }
        // the gaps only while each group stands in one piece
        let groups = l.map(\.group), whole = zip(groups, groups.dropFirst()).allSatisfy { $0 <= $1 }
        return l.enumerated().map { n, m in (m, whole && n > 0 && l[n - 1].group != m.group) }
    }

    var body: some View {
        let items = items
        let here = items.first { $0.0.route == shell.root }?.0.id ?? items.first?.0.id
        Lay(layer: shell.sideLayer, active: shell.side && shell.windows.isEmpty) {
            VStack(alignment: .leading, spacing: 0) {
                HStack(spacing: rem(1)) {
                    Logo(size: 3)
                    brand.text.font(.kg(1.65, 800)).kerning(-rem(0.05)).lineLimit(1)
                }
                .frame(height: rem(4.5)).padding(.leading, rem(0.35)).padding(.bottom, rem(0.4))
                ScrollView(showsIndicators: false) {
                    VStack(alignment: .leading, spacing: rem(0.3)) {
                        ForEach(items, id: \.0.id) { m, gap in
                            Press(start: m.id == here, action: { shell.section(m.route) }) { on in
                                HStack(spacing: rem(1)) {
                                    Icon(m.sign, 2)
                                    Text(m.title).font(.kg(1.2)).lineLimit(1)
                                    Spacer(minLength: 0)
                                }
                                .padding(.horizontal, rem(0.85)).frame(height: rem(3))
                                .foregroundStyle(on ? Color.onFocus : m.id == here ? Color.said : .ink)
                                .background(on ? Color.ink : .clear, in: RoundedRectangle(cornerRadius: rem(0.8)))
                            }
                            .padding(.top, gap ? rem(1.2) : 0)
                        }
                    }
                    .padding(.bottom, rem(1.2))
                }
            }
            .padding(.horizontal, rem(0.9))
            .frame(width: rem(16), alignment: .leading)
            .frame(maxHeight: .infinity, alignment: .top)
            .background(alignment: .leading) {
                let way = lib.setting("sideBg", "dark"), a = way == "dark" ? 1 : 0.86
                if way == "blur" { Rectangle().fill(.ultraThinMaterial).overlay { Color.page.opacity(0.5) } } else {
                    LinearGradient(stops: [.init(color: .page.opacity(a), location: 0), .init(color: .page.opacity(a), location: 0.72), .init(color: .page.opacity(0), location: 1)], startPoint: .leading, endPoint: .trailing)
                        .frame(width: rem(21))
                }
            }
            .id(shell.side) // opened anew: on the section the viewer is in
        }
        .offset(x: shell.side ? 0 : -rem(22))
        .animation(.easeOut(duration: 0.2), value: shell.side)
    }
}

/// The server's own name (client/src/brand.tsx): the page has it.
@MainActor
final class Brand: ObservableObject {
    static let shared = Brand()
    @Published private(set) var name = "KinoGo"
    @Published private(set) var logo = "" // the picture's address; empty: the app's own

    /// «Go» lit as the icon's doorway; an own name is plain.
    @ViewBuilder var text: some View {
        if name == "KinoGo" {
            HStack(spacing: 0) {
                Text("Kino")
                Text("Go").foregroundStyle(LinearGradient(stops: [.init(color: Color(0xff4d1a), location: 0), .init(color: Color(0xff8a1a), location: 0.45), .init(color: Color(0xffd22e), location: 1)],
                                                          startPoint: .leading, endPoint: .trailing))
            }
        } else { Text(name) }
    }

    func load() async {
        guard let (d, _) = try? await API.shared.raw(URLRequest(url: API.shared.url("/"))) else { return }
        let page = String(decoding: d, as: UTF8.self)
        guard let a = page.range(of: "KG_BRAND="), let b = page.range(of: "}", range: a.upperBound..<page.endIndex),
              let j = try? JSONSerialization.jsonObject(with: Data(page[a.upperBound..<b.upperBound].utf8)) as? [String: Any] else { return }
        take(j["name"] as? String, logo: j["logo"] as? String ?? "")
    }

    func take(_ n: String?, logo l: String? = nil) {
        if let n, !n.isEmpty { name = n }
        if let l { logo = l }
    }
}

// MARK: the top bar

/// The trackers and TorrServer at a glance, every minute.
@MainActor
final class Health: ObservableObject {
    struct Tracker: Decodable, Identifiable {
        var id: String
        var name: String
        var site: String?
        var healthy: Bool?
        var enabled: Bool?
        var last_ok: String?
        var master: Int?
        var kept: Int?
        var last_error: String?
        var consecutive_fails: Int?
        var rest_until: String?
        var searches: Int?
    }

    @Published private(set) var trackers: [Tracker] = []
    @Published private(set) var torrserver: Bool? // nil: not known yet
    @Published private(set) var trouble = "" // why it does not
    @Published private(set) var server: TorrServer.Seen?
    @Published var television = false

    func watch() async {
        await Brand.shared.load()
        while !Task.isCancelled {
            await check()
            try? await Task.sleep(for: .seconds(60))
        }
    }

    func check() async {
        if let l: [Tracker] = try? await API.shared.get("/m/trackers/status") { trackers = l }
        let ts = await TorrServer.shared.look()
        server = ts
        torrserver = ts.error.isEmpty
        trouble = ts.error
        await Device.shared.load()
        let shared = (try? await API.shared.sharedPlaylists()) ?? []
        television = Device.shared.playlists.contains { $0.on } || !shared.isEmpty
    }

    var trackersColor: Color {
        let l = trackers.filter { $0.enabled != false }
        guard !l.isEmpty else { return .muted }
        let ok = l.filter { $0.healthy == true }.count
        return ok == l.count ? .good : ok > 0 ? .accent : .bad
    }
}

private struct TopBar: View {
    @EnvironmentObject private var shell: Shell
    @EnvironmentObject private var app: AppState
    @EnvironmentObject private var health: Health

    var body: some View {
        let r = shell.top.route
        Lay(layer: shell.barLayer, active: shell.bar && shell.windows.isEmpty) {
            HStack(spacing: rem(1.2)) {
                Spacer()
                icon(.search, r.isSearch, start: true) { if r.isSearch { shell.leaveBar() } else { shell.go(.search) } }
                icon(.settings, r.isSettings, start: false) { shell.settings() }
                Press(action: { shell.settings(.account) }) { on in
                    HStack(spacing: rem(0.5)) {
                        Avatar(spec: app.auth?.user?.avatar, name: name, size: 2.2)
                        Text(name).font(.kg(0.95, 700)).lineLimit(1)
                    }
                    .padding(EdgeInsets(top: rem(0.25), leading: rem(0.3), bottom: rem(0.25), trailing: rem(0.7)))
                    .background(on ? Color.veil.opacity(0.14) : .clear, in: Capsule())
                }
                Press(action: dots) { on in
                    VStack(spacing: rem(0.45)) {
                        Circle().fill(health.trackersColor).frame(width: rem(0.7), height: rem(0.7))
                        Circle().fill(health.torrserver.map { $0 ? Color.good : .bad } ?? .muted).frame(width: rem(0.7), height: rem(0.7))
                    }
                    .padding(rem(0.55)).background(on ? Color.ink : .clear, in: RoundedRectangle(cornerRadius: rem(0.6)))
                }
                Clock()
            }
            .padding(.horizontal, rem(3)).frame(height: rem(4.5))
        }
        .frame(height: rem(4.5))
        .background { if Look.beauty { LinearGradient(colors: [.page.opacity(0.5), .page.opacity(0)], startPoint: .top, endPoint: .bottom) } else { Color.page } }
    }

    private func dots() {
        if health.trouble.contains("не задан") { shell.start() } else if health.torrserver == false { shell.settings(.torrserver) } else { shell.go(.status) }
    }

    private var name: String { app.auth?.user?.guest == true ? "Гость" : app.auth?.user?.name ?? "" }

    private func icon(_ s: Sign, _ here: Bool, start: Bool, _ act: @escaping () -> Void) -> some View {
        Press(start: start, action: act) { on in
            Icon(s, 1.8).foregroundStyle(on ? Color.onFocus : here ? Color.said : .ink).padding(rem(0.55)).background(on ? Color.ink : .clear, in: Circle())
        }
    }
}

private struct Clock: View {
    private static func text(_ d: Date, _ f: String) -> String {
        let x = DateFormatter()
        x.locale = Locale(identifier: "ru_RU")
        x.dateFormat = f
        return x.string(from: d)
    }

    var body: some View {
        TimelineView(.periodic(from: .now, by: 15)) { t in
            HStack(spacing: rem(0.8)) {
                Text(Self.text(t.date, "HH:mm")).font(.kg(2.2, 700)).monospacedDigit()
                VStack(alignment: .leading, spacing: 0) {
                    Text(Self.text(t.date, "d MMMM"))
                    Text(Self.text(t.date, "EEEE").capitalized)
                }
                .font(.kg(0.95)).foregroundStyle(Color.soft)
            }
        }
    }
}

// MARK: windows

struct WindowView: View {
    @ObservedObject var layer: Layer
    var window: Shell.Window
    var active: Bool

    init(window: Shell.Window, active: Bool) {
        self.window = window
        self.active = active
        layer = window.layer
    }

    var body: some View {
        ZStack {
            Color.black.opacity(window.bare ? 1 : 0.72)
            Lay(layer: layer, active: active) {
                if window.bare { window.view } else {
                    window.view.padding(EdgeInsets(top: rem(1.7), leading: rem(1.8), bottom: rem(1.8), trailing: rem(1.8)))
                        .background(Color.window, in: RoundedRectangle(cornerRadius: rem(1.2)))
                        .overlay { RoundedRectangle(cornerRadius: rem(1.2)).strokeBorder(Color.veil.opacity(0.09)) }
                        .frame(maxHeight: rem(48))
                }
            }
        }
    }
}

/// A window with a title and its lines.
struct Box<Content: View>: View {
    var title: String
    var note = ""
    var width: CGFloat = 30
    @ViewBuilder var content: Content

    var body: some View {
        VStack(alignment: .leading, spacing: rem(0.8)) {
            if !title.isEmpty { Text(title).font(.kg(1.5, 700)).lineLimit(4).fixedSize(horizontal: false, vertical: true) }
            if !note.isEmpty { Text(note).font(.kg(1)).foregroundStyle(Color.muted).fixedSize(horizontal: false, vertical: true) }
            content
        }
        .frame(width: rem(width), alignment: .leading)
    }
}

/// A line of a window that does something.
struct BoxButton: View {
    var text: String
    var start = false
    var primary = false
    var sign: Sign?
    var checked = false
    var action: () -> Void

    var body: some View {
        Press(start: start, action: action) { on in
            HStack(spacing: rem(0.6)) {
                if let sign { Icon(sign, 1.4) }
                Text(text).font(.kg(1.15, 600)).lineLimit(1)
                Spacer(minLength: 0)
                if checked { Icon(.check, 1.3) }
            }
            .padding(.horizontal, rem(1.2)).padding(.vertical, rem(0.85))
            .foregroundStyle(on ? (primary ? .black : Color.onFocus) : primary ? Color.said : .ink)
            .background(on ? (primary ? Color.accent : .ink) : primary ? Color.accent.opacity(0.18) : .surface2, in: RoundedRectangle(cornerRadius: rem(0.8)))
        }
    }
}

struct Notice: View {
    var text: String
    @EnvironmentObject private var shell: Shell

    var body: some View { Box(title: "", note: "") {
        Text(text).font(.kg(1.15)).fixedSize(horizontal: false, vertical: true)
        BoxButton(text: "Понятно", start: true) { shell.close() }
    } }
}

/// A yes or no.
struct Ask: View {
    var title: String
    var note = ""
    var yes: String
    var action: () -> Void
    @EnvironmentObject private var shell: Shell

    var body: some View {
        Box(title: title, note: note) {
            Flow {
                Pill(text: yes, primary: true) {
                    shell.close()
                    action()
                }
                Pill(text: "Отмена", start: true) { shell.close() }
            }
            .padding(.top, rem(0.5)).focusSection()
        }
    }
}

/// One of a few values; many of them in columns.
struct Pick<T: Hashable>: View {
    var title: String
    var note = ""
    var options: [(T, String)]
    var value: T?
    var choose: (T) -> Void
    @EnvironmentObject private var shell: Shell

    var body: some View {
        let wide = options.count > 8, none = !options.contains { $0.0 == value }
        Box(title: title, note: note, width: wide ? 54 : 34) {
            Fit(max: 38) {
                LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: rem(0.4)), count: wide ? 3 : 1), spacing: rem(0.4)) {
                    ForEach(options, id: \.0) { v, t in
                        let mine = v == value
                        Press(start: mine || (none && v == options.first?.0), action: {
                            shell.close()
                            choose(v)
                        }) { on in
                            HStack(spacing: rem(1)) {
                                Text(t).font(.kg(1.1, mine ? 600 : 400)).lineLimit(1)
                                Spacer(minLength: 0)
                                if mine { Icon(.check, 1.2) }
                            }
                            .padding(.horizontal, rem(1.1)).padding(.vertical, rem(0.75)).foregroundStyle(on ? Color.onFocus : mine ? Color.said : .ink)
                            .background(on ? Color.ink : mine ? .accent.opacity(0.14) : .windowSurface, in: RoundedRectangle(cornerRadius: rem(0.8)))
                        }
                    }
                }
            }
        }
    }
}
