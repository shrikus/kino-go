import SwiftUI

/// A title: what it is, its episodes, its people and the way to its releases (client/src/screens/card.tsx).
struct CardView: View {
    var item: Item
    @EnvironmentObject private var lib: Library
    @EnvironmentObject private var shell: Shell
    @State private var card: Card?
    @State private var season = 0
    @State private var episodes: [Int: [Episode]] = [:]
    @State private var error = ""
    @State private var ratings: Ratings?
    @State private var trailer: API.Trailer?
    @State private var facts: [Fact] = []
    @State private var reactions: API.Reactions?
    @State private var coming = ""
    @State private var fresh: Release? // the last release as the index lists it now: updated in place it holds the next episode
    @State private var logo: Bool? // came, or not
    @State private var rated = false // the ratings answered
    @State private var scheduled = false // the next episode is known, or that there is none
    @State private var named = false // the head was shown before its logo: the title stays in words
    @State private var late = false // …before the next episode: it goes under the buttons
    @State private var zone = Zone.above
    @State private var stops = false // the plot is cut: a stop of the remote
    @State private var plotTop: CGFloat = 0
    @FocusState private var spot: Spot? // never read here: the card would be drawn anew at every step
    @State private var guessed: Set<Int> = [] // the seasons the releases name: their episodes are numbers alone
    @State private var whole = false
    @State private var deep = false // below the head: the frame behind goes dark
    @StateObject private var idle = Idle()
    @Environment(\.shown) private var shown
    @Environment(\.scenePhase) private var phase

    private enum Spot: Hashable { case go, plot, tab(Int) }
    /// Where the remote is: over the episodes (the head, the seasons), in them, in the rows under them.
    fileprivate enum Zone { case above, line, below }

    /// The frame behind: the first one stays, whatever the card brings.
    private var backdrop: String? { (item.backdrop ?? "").isEmpty ? card?.backdrop : item.backdrop }

    private var now: Item {
        var i = card?.item ?? item
        if let p = item.poster, !p.isEmpty, !p.hasPrefix("/m/") { i.poster = p } // the one it was opened with stays
        return i
    }

    @State private var lines = Rows()
    @State private var framed = false // its frame is loaded
    @State private var light = 0.0 // the frame's, 0…1

    private var seasons: [SeasonInfo] { card?.seasons ?? [] }

    var body: some View {
        ScrollViewReader { to in
            ScrollView(showsIndicators: false) {
                VStack(alignment: .leading, spacing: rem(1)) {
                    head.row("head", lines)
                    if card != nil { rows { id in
                        deep = true
                        if id != "seasons" { zone = .below }
                        lines.at(id, to)
                    } }
                }
                .padding(.bottom, rem(3)).page(lines)
            }
            .leads(lines)
            .environment(\.up, { up in
                if up {
                    deep = false
                    zone = .above
                    lines.at("head", to)
                }
            })
        }
        .safeAreaPadding(.top, rem(4.5))
        .mask { // what goes under the top bar fades
            LinearGradient(stops: [.init(color: .clear, location: 0), .init(color: .clear, location: rem(3.6) / 1080), .init(color: .black, location: rem(5) / 1080)], startPoint: .top, endPoint: .bottom)
        }
        .background { back }
        .frame(width: 1920, height: 1080)
        .task { if card == nil { await load() } }
        .task(id: season) { await loadSeason() }
        .task(id: lastPlayed) { await refind() }
        .onReceive(shell.stirred) {
            guard shown else { return }
            idle.hide()
            rest()
        }
        .onChange(of: trailer) { rest() }
        .onChange(of: shown) { _, s in if s { rest() } else { idle.stop() } }
        .onChange(of: phase) { _, p in if p == .active { rest() } else { idle.stop() } }
        .onDisappear { idle.stop() }
    }

    /// The trailer behind the card: after a while with no key pressed, at the card's head, no window over it.
    private func rest() {
        guard trailer != nil, shown else { return }
        idle.rest(Double(lib.trailerDelay), quiet: !lib.setting("cardTrailerSound", false)) {
            shown && phase == .active && !deep && shell.windows.isEmpty && !shell.side ? trailer : nil
        }
    }

    private var back: some View {
        // till the frame is loaded the blurred one of the rows is behind (Glow.swift), not the dark
        let dim = Double(lib.setting("cardDim", 100)) / 100, most = 1 - 0.8 * dim
        return ZStack {
            Color.page
            if lib.setting("backdrops", true) {
                Picture(url: API.shared.image(backdrop, Look.backdrop), align: .top) { ok in
                    guard ok else { return }
                    light = Picture.kept(API.shared.image(backdrop, Look.backdrop)).map(Glow.light) ?? 0.5
                    withAnimation(.easeInOut(duration: 0.4)) { framed = true }
                }
                .opacity(idle.shown ? 0 : light > most ? max(0.15, most / light) : 1) // no brighter than 20% on average
            }
            if idle.on { StreamView(player: idle.stream.player, fill: true).opacity(idle.shown ? 1 - 0.65 * dim : 0) }
            LinearGradient(stops: [.init(color: .page.opacity(0.78 * dim), location: 0), .init(color: .page.opacity(0.45 * dim), location: 0.35), .init(color: .page.opacity(0.12 * dim), location: 0.7), .init(color: .page.opacity(0.05 * dim), location: 1)],
                           startPoint: .leading, endPoint: .trailing)
            LinearGradient(stops: [.init(color: .page.opacity(0.85), location: 0), .init(color: .page.opacity(0.35), location: 0.35), .init(color: .page.opacity(0), location: 0.6)], startPoint: .bottom, endPoint: .top)
            Color.page.opacity(deep ? 0.8 : 0).animation(.easeInOut(duration: 0.4), value: deep)
        }
        .compositingGroup().opacity(framed || idle.shown ? 1 : 0)
    }

    // MARK: the first screen

    private var head: some View {
        HStack(alignment: .top, spacing: 0) {
            if let p = now.poster, !p.isEmpty, lib.setting("cardPoster", true) { poster(p).opacity(idle.shown && lib.setting("cardTrailerHidePoster", false) ? 0 : 1) }
            VStack(alignment: .leading, spacing: 0) {
                if card != nil || !error.isEmpty { about.opacity(whole ? 1 : 0.02) // at none the remote passes it by
                    .animation(.easeOut(duration: 0.15), value: whole) } else { Wait() }
            }
            .padding(EdgeInsets(top: rem(3.5), leading: rem(3), bottom: rem(1), trailing: rem(3)))
            .frame(maxWidth: rem(52), alignment: .leading)
            Spacer(minLength: 0)
        }
        .frame(minHeight: 1080 - rem(4.5), alignment: .top)
        .focusSection()
        .defaultFocus($spot, stops ? Spot.plot : Spot.go, priority: .userInitiated) // up from below: not to the poster
    }

    private func poster(_ p: String) -> some View {
        Group {
            if card == nil { face(p, false) } else { // «Смотреть» is the first to take the remote
                Head { _, focus in
                    Press(action: { shell.open(bare: true) { PictureView(small: API.shared.image(p, "w342"), big: API.shared.image(p, "original")) } }, focus: focus) { face(p, $0) }
                }
            }
        }
        .padding(.top, rem(3)).padding(.leading, rem(3))
    }

    private func face(_ p: String, _ on: Bool) -> some View {
        let h = min(1080 * 0.62, rem(42))
        return Picture(url: API.shared.image(p, Look.poster(26))).background(Color.surface)
            .overlay(alignment: .bottomTrailing) {
                HStack(spacing: rem(0.4)) {
                    ForEach(ages, id: \.self) { a in
                        Text(a).font(.kg(1.15, 700)).foregroundStyle(.white).padding(.horizontal, rem(0.5)).padding(.vertical, rem(0.1))
                            .background(.black.opacity(0.6), in: RoundedRectangle(cornerRadius: rem(0.35)))
                            .overlay { RoundedRectangle(cornerRadius: rem(0.35)).strokeBorder(.white.opacity(0.55), lineWidth: 1.5) }
                    }
                }
                .padding(rem(0.7))
            }
            .frame(width: h * 2 / 3, height: h).clipShape(RoundedRectangle(cornerRadius: rem(0.6)))
            .overlay { if on { RoundedRectangle(cornerRadius: rem(0.85)).strokeBorder(Color.accent, lineWidth: rem(0.25)).padding(-rem(0.25)) } }
            .shadow(color: .black.opacity(0.6), radius: 40, y: 20)
            .scaleEffect(on ? 1.03 : 1)
    }

    private var ages: [String] { [card?.kp?.mpaa ?? "", card?.kp?.age.map { $0 >= 0 ? "\($0)+" : "" } ?? ""].filter { !$0.isEmpty } }

    @ViewBuilder private var about: some View {
        if let l = card?.logo, !l.isEmpty, logo != false, !named {
            LogoPicture(path: l, wide: 26, tall: 9) { logo = $0 }
        } else {
            Text(now.title).font(.kg(3, 800)).kerning(-rem(0.07)).lineLimit(3).fixedSize(horizontal: false, vertical: true)
            if let o = now.original, !o.isEmpty { plate(Text(o).font(.kg(1.1)).foregroundColor(.white.opacity(0.72))).padding(.top, rem(0.4)) }
        }
        let marks = ((now.poster ?? "").isEmpty || !lib.setting("cardPoster", true) ? ages : []) + badges // no poster to put the ages on
        if !line.isEmpty || !marks.isEmpty {
            HStack(spacing: rem(0.8)) {
                ForEach(marks, id: \.self) { b in
                    Text(b).font(.kg(0.98)).padding(.horizontal, rem(0.4)).overlay { RoundedRectangle(cornerRadius: rem(0.3)).strokeBorder(Color.soft2, lineWidth: 1.5) }
                }
                Text(line).font(.kg(1.15)).lineLimit(1)
            }
            .foregroundStyle(Color(0xe8eaee)).modifier(Behind()).padding(.top, rem(0.9))
        }
        if !coming.isEmpty, !late { plate(Text(coming).font(.kg(1)).foregroundColor(.accent)).padding(.top, rem(0.5)) }
        RatingChips(all: ratings, tmdb: item.id.kp == nil ? card?.rating : nil, votes: card?.votes).padding(.top, rem(0.7))
        Head { _, focus in ReactionLine(item: now, state: $reactions, focus: focus) }.padding(.top, rem(0.9))
        Head { _, focus in
            HStack(spacing: rem(0.8)) {
                if let g = goOn { Pill(text: g.label, sign: .play, primary: true, clear: true, start: true, focus: focus, action: g.run).focused($spot, equals: .go) }
                Pill(text: "Смотреть", sign: goOn == nil ? .play : nil, primary: goOn == nil, clear: true, start: goOn == nil, focus: focus) { watch(now.isSeries && season > 0 ? season : nil, nil) }
                    .modifier(Focused(on: goOn == nil, spot: $spot))
                Pill(sign: lib.isBookmarked(now) ? .bookmark : .bookmarkEmpty, clear: true, focus: focus) { lib.bookmark(now, !lib.isBookmarked(now)) }
                if lib.setting("cardPlot", "") == "button", !(card?.overview ?? "").isEmpty { Pill(text: "Описание", sign: .info, clear: true, focus: focus, action: plot) }
                if let t = trailer { Pill(text: "🎬  Трейлер", clear: true, focus: focus) { shell.open(bare: true) { TrailerView(trailer: t) } } }
            }
        }
        .padding(.top, rem(1.6)).frame(maxWidth: .infinity, alignment: .leading).focusSection()
        if !coming.isEmpty, late { plate(Text(coming).font(.kg(1)).foregroundColor(.accent)).padding(.top, rem(0.5)) }
        if let t = card?.tagline, !t.isEmpty { Text(t).font(.kg(1)).italic().foregroundStyle(Color.soft).lineLimit(2).padding(.top, rem(1.4)) }
        if let o = card?.overview, !o.isEmpty, lib.setting("cardPlot", true), lib.setting("cardPlot", "") != "button" {
            Head { _, focus in Clamped(text: o, lines: room, focus: focus, cuts: { stops = $0 }, open: plot) }.focused($spot, equals: .plot).padding(.top, rem(1))
                .onGeometryChange(for: CGFloat.self) { $0.frame(in: .named("rows")).minY } action: { plotTop = $0 }
        }
        if !error.isEmpty { Trouble(text: error) { Task { await load() } } }
    }

    /// The plot's lines, 2 to 4: as many as fit over the screen's bottom with the page at its top.
    private var room: Int {
        guard plotTop > 0 else { return 4 }
        let line = rem(1.12) * 1.366 + rem(0.28)
        return max(2, min(4, Int((1080 - rem(4.5) - plotTop - rem(1) - max(line * 0.75, 1080 * 0.06)) / line)))
    }

    private struct Focused: ViewModifier {
        var on: Bool
        var spot: FocusState<Spot?>.Binding
        func body(content: Content) -> some View { if on { content.focused(spot, equals: .go) } else { content } }
    }

    private func plate(_ t: Text) -> some View { t.lineLimit(1).modifier(Behind()) }

    private struct Behind: ViewModifier {
        func body(content: Content) -> some View {
            content.foregroundStyle(.white).padding(.horizontal, rem(0.6)).padding(.vertical, rem(0.2)).background(.black.opacity(0.45), in: RoundedRectangle(cornerRadius: rem(0.45)))
        }
    }

    private func plot() {
        let t = now.title, o = card?.overview ?? ""
        shell.open { Reading(title: t, text: o) }
    }

    private var badges: [String] { [card?.kp?.imax == true ? "IMAX" : "", card?.kp?.three_d == true ? "3D" : ""].filter { !$0.isEmpty } }

    private var line: String {
        var years = now.year ?? ""
        if !years.isEmpty, let e = card?.kp?.year_end, String(e) != years { years += "–\(e)" }
        let m = card?.runtime ?? 0
        return [years, (card?.genres ?? []).prefix(3).joined(separator: ", "), m > 0 ? String(format: "%02d:%02d", m / 60, m % 60) : "", (card?.countries ?? []).prefix(2).joined(separator: ", ")]
            .filter { !$0.isEmpty }.joined(separator: " · ")
    }

    private func watch(_ s: Int?, _ e: Int?) {
        shell.go(.watch(ReleaseQuery(item: now, imdb: card?.imdb, season: s, episode: e, runtime: runtime(s, e), seasons: seasons.filter { $0.episodes > 0 }, logo: card?.logo)))
    }

    private func play(_ l: Launch) { shell.open(bare: true) { LaunchView(launch: l) } }

    /// The main button from the history (card.tsx continueOf): the release where it was left, or the next episode.
    private var goOn: (label: String, run: () -> Void)? {
        guard card != nil, let w = lib.last(now), let r = w.release else { return nil }
        if !w.done {
            let at = lib.setting("resume", true) ? lib.resume(now, hash: w.hash, file: w.file, season: w.season, episode: w.episode) : 0
            let ep = Say.episode(w.season, w.episode)
            guard at > 0 || (now.isSeries && !ep.isEmpty) else { return nil }
            let l = Launch(item: now, release: r, season: w.season, episode: w.episode, file: w.file, fileOf: w.hash, runtime: runtime(w.season, w.episode), logo: card?.logo)
            return (at > 0 ? ["Продолжить", ep, "с " + Say.clock(at)].filter { !$0.isEmpty }.joined(separator: " ") : "Смотреть " + ep, { play(l) })
        }
        guard now.isSeries, let n = nextUp else { return nil }
        let have = fresh ?? r, s = have.features?.seasons ?? []
        let holds = have.holds(season: n.0, episode: n.1) && (s.first ?? 0 > 0 || w.season == n.0)
        return ("Смотреть " + Say.episode(n.0, n.1), {
            if holds { play(Launch(item: now, release: r, season: n.0, episode: n.1, runtime: runtime(n.0, n.1), logo: card?.logo)) } else { watch(n.0, n.1) }
        })
    }

    /// The episode after the last one watched.
    private var nextUp: (Int, Int)? {
        guard let w = lib.last(now), w.done, let e = w.episode else { return nil }
        let s = w.season ?? 1
        if let c = seasons.first(where: { $0.n == s }), c.episodes > 0, e >= c.episodes { return seasons.contains { $0.n == s + 1 } ? (s + 1, 1) : nil }
        return (s, e + 1)
    }

    private func runtime(_ s: Int?, _ e: Int?) -> Double {
        let own = s.flatMap { episodes[$0] }?.first { $0.n == e }?.runtime
        return Double(own ?? card?.runtime ?? 0) * 60
    }

    // MARK: below it

    @ViewBuilder private func rows(_ at: @escaping (String) -> Void) -> some View {
        if now.isSeries, !seasons.isEmpty { seasonsView(at).row("seasons", lines) }
        if lib.setting("cardPeople", true) {
            let own = makers, crew = own.isEmpty ? staff(Self.crew) : [], dub = staff(Self.dub), all = own + crew + dub
            if !all.isEmpty {
                Strip(title: own.isEmpty && crew.isEmpty ? "Дубляж" : "Персоны", gap: 2.2) {
                    ForEach(Array(all.enumerated()), id: \.element.title) { k, g in
                        let from = all[..<k].reduce(0) { $0 + $1.list.count }
                        VStack(alignment: .leading, spacing: rem(0.6)) {
                            Caps(g.title).padding(.leading, rem(0.2))
                            HStack(alignment: .top, spacing: rem(1.3)) {
                                ForEach(Array(g.list.enumerated()), id: \.offset) { n, p in PersonTile(ref: p.ref, photo: p.photo, note: p.role) { at("people") }.stop(from + n) }
                            }
                        }
                    }
                }
                .row("people", lines)
            }
        }
        if lib.setting("cardFacts", true) {
            factRow("Знаете ли вы, что…", facts.filter { $0.blooper != true }) { at("facts") }.row("facts", lines)
            factRow("Ошибки в фильме", facts.filter { $0.blooper == true }) { at("bloopers") }.row("bloopers", lines)
        }
        if lib.setting("cardStills", true), let l = card?.kp?.stills, !l.isEmpty {
            Strip(title: "Кадры", gap: 1) {
                ForEach(Array(l.enumerated()), id: \.offset) { n, s in
                    Press(action: { shell.open(bare: true) { PictureView(small: API.shared.image(s.small, "w500"), big: API.shared.image(s.big, "original")) } }, focus: { if $0 { at("stills") } }) { on in
                        Picture(url: API.shared.image(s.small, Look.still(18))).frame(width: rem(18), height: rem(18) * 9 / 16).background(Color.surface).clipShape(RoundedRectangle(cornerRadius: rem(0.6))).ring(on)
                    }
                    .stop(n)
                }
            }
            .row("stills", lines)
        }
        if lib.setting("cardAwards", true), let l = card?.kp?.awards, !l.isEmpty {
            Strip(title: "Награды и номинации", gap: 1) {
                ForEach(Array((l.filter { $0.win == true } + l.filter { $0.win != true }).enumerated()), id: \.offset) { n, a in award(a) { at("awards") }.stop(n) }
            }
            .row("awards", lines)
        }
        if lib.setting("cardDetails", true), !details.isEmpty {
            Strip(title: "Подробности", gap: 1) {
                ForEach(Array(details.enumerated()), id: \.element.0) { i, d in
                    let (n, v) = d
                    Press(action: {}, focus: { if $0 { at("details") } }) { on in
                        VStack(alignment: .leading, spacing: rem(0.35)) {
                            Caps(n, on: on)
                            Text(v).font(.kg(1.1)).lineLimit(2).foregroundStyle(on ? Color.onFocus : Color.ink)
                        }
                        .padding(.horizontal, rem(1.1)).padding(.vertical, rem(0.8)).frame(minWidth: rem(11), maxWidth: rem(26), alignment: .leading)
                        .background(on ? Color.ink : .surface, in: RoundedRectangle(cornerRadius: rem(0.6)))
                    }
                    .stop(i)
                }
            }
            .row("details", lines)
        }
        if lib.setting("cardRelated", true) {
            let rel = card?.kp?.relations ?? [], linked = rel.filter { $0.rel != "SIMILAR" }.map(\.item)
            let like = card?.related ?? [], keys = Set(like.map(\.key)), more = rel.filter { $0.rel == "SIMILAR" && !keys.contains($0.item.key) }.map(\.item)
            if !linked.isEmpty { PosterRow(title: "Сиквелы, приквелы и ремейки", items: linked) { at("linked") }.row("linked", lines) }
            if !like.isEmpty { PosterRow(title: "Похожие", items: like) { at("like") }.row("like", lines) }
            if !more.isEmpty { PosterRow(title: "Похожие на Кинопоиске", items: more) { at("more") }.row("more", lines) }
        }
    }

    private struct Who {
        var ref: PersonRef
        var photo: String?
        var role = ""
    }

    private struct Crew {
        var title: String
        var list: [Who]
    }

    private var makers: [Crew] {
        var m = (card?.makers ?? []).map { ($0.role ?? "", Who(ref: PersonRef(id: $0.id ?? 0, kp: $0.kp, name: $0.name), photo: $0.photo)) }
        if m.isEmpty { m = (card?.directors ?? []).map { ("director", Who(ref: PersonRef(id: 0, name: $0))) } }
        var a = (card?.actors ?? []).map { Who(ref: PersonRef(id: $0.id ?? 0, kp: $0.kp, name: $0.name), photo: $0.photo, role: $0.role ?? "") }
        if a.isEmpty { a = (card?.cast ?? []).map { Who(ref: PersonRef(id: 0, name: $0)) } }
        let l = [("creator", "Создатель", "Создатели"), ("director", "Режиссёр", "Режиссёры"), ("writer", "Сценарист", "Сценаристы")].map { r, one, many in
            let l = Array(m.filter { $0.0 == r }.map(\.1).prefix(4))
            return Crew(title: l.count > 1 ? many : one, list: l)
        }
        return (l + [Crew(title: "Актёры", list: a)]).filter { !$0.list.isEmpty }
    }

    private static let crew = [("Режиссёры", ["DIRECTOR"]), ("Сценаристы", ["WRITER"]), ("Актёры", ["ACTOR"]), ("Продюсеры", ["PRODUCER"]), ("Операторы", ["OPERATOR"]),
                               ("Композиторы", ["COMPOSER"]), ("Художники", ["DESIGN"]), ("Монтаж", ["EDITOR"])]
    private static let dub = [("Роли озвучивали", ["VOICE_MALE", "VOICE_FEMALE"]), ("Режиссёры дубляжа", ["VOICE_DIRECTOR"]), ("Перевод", ["TRANSLATOR"])]

    private func staff(_ groups: [(String, [String])]) -> [Crew] {
        let all = card?.kp?.staff ?? []
        return groups.map { t, jobs in
            Crew(title: t, list: all.filter { jobs.contains($0.job) }.prefix(30).map { Who(ref: PersonRef(id: 0, kp: $0.id, name: $0.name), photo: $0.photo, role: $0.role ?? "") })
        }.filter { !$0.list.isEmpty }
    }

    private var details: [(String, String)] {
        guard let k = card?.kp else { return [] }
        let p = k.premieres
        var firms: [String] = []
        for f in k.distributors ?? [] where !firms.contains(f.name) { firms.append(f.name) }
        let critics = (k.critics ?? 0) > 0 ? String(format: "%.1f", k.critics!).replacingOccurrences(of: ".", with: ",") + (k.critics_votes.map { " · \($0) " + Say.plural($0, "оценка", "оценки", "оценок") } ?? "") : ""
        let good = (k.good ?? 0) > 0 ? "\(Say.short(k.good!))% положительных" + (k.good_votes.map { " из \($0)" } ?? "") : (k.reviews ?? 0) > 0 ? "\(k.reviews!)" : ""
        return [("Бюджет", k.budget?.text ?? ""), ("Сборы в мире", k.gross_world?.text ?? ""), ("Сборы в США", k.gross_us?.text ?? ""), ("Сборы в России", k.gross_ru?.text ?? ""),
                ("Премьера в мире", Day.plain(p?.world)), ("Премьера в России", Day.plain(p?.ru)), ("Цифровой релиз", Day.plain(p?.digital)), ("DVD", Day.plain(p?.dvd)), ("Blu-ray", Day.plain(p?.bluray)),
                ("Критики в России", critics), ("Рецензии", good), ("Дистрибьюторы", firms.prefix(4).joined(separator: ", "))].filter { !$0.1.isEmpty }
    }

    @ViewBuilder private func factRow(_ title: String, _ l: [Fact], _ at: @escaping () -> Void) -> some View {
        if !l.isEmpty { Strip(title: title, gap: 1) { ForEach(Array(l.enumerated()), id: \.offset) { n, f in FactTile(fact: f, focus: at).stop(n) } } }
    }

    private func award(_ a: KPInfo.Award, _ at: @escaping () -> Void) -> some View {
        Press(action: {
            let s = (a.win == true ? "Победа" : "Номинация") + (a.year.map { ", \($0)" } ?? "") + (a.nomination.map { ": " + $0 } ?? "")
            shell.open { Reading(title: a.name, text: [s, (a.people ?? []).joined(separator: ", ")].filter { !$0.isEmpty }.joined(separator: "\n\n")) }
        }, focus: { if $0 { at() } }) { on in
            VStack(alignment: .leading, spacing: rem(0.3)) {
                Text((a.win == true ? "🏆 " : "") + a.name + (a.year.map { ", \($0)" } ?? "")).font(.kg(0.98, 700)).foregroundStyle(on ? Color.onFocus : Color.ink)
                if let n = a.nomination, !n.isEmpty { Text(n).font(.kg(0.98)).lineLimit(3).foregroundStyle(on ? Color.onFocus : Color.soft2) }
                if let p = a.people, !p.isEmpty { Text(p.prefix(3).joined(separator: ", ")).font(.kg(0.9)).lineLimit(2).foregroundStyle(on ? Color.onFocus : Color.muted) }
            }
            .modifier(TileBox(on: on))
        }
    }

    private func seasonsView(_ at: @escaping (String) -> Void) -> some View {
        VStack(alignment: .leading, spacing: rem(0.2)) {
            let tabs = lib.setting("seasonsNewFirst", false) ? seasons.reversed() : seasons
            // a season begun: down from the head goes past the tabs, straight to the episode to land on
            let past = !deep && lib.last(now)?.season == season && episodes[season]?.isEmpty == false
            Flow(gap: rem(0.5), line: rem(0.5)) {
                ForEach(tabs, id: \.n) { s in
                    TabPill(text: s.name.isEmpty ? "Сезон \(s.n)" : s.name, chosen: s.n == season, focus: {
                        if $0 {
                            zone = .above
                            at("seasons")
                        }
                    }) { season = s.n }
                    .focused($spot, equals: .tab(s.n)).disabled(seasons.count == 1 || past)
                }
            }
            .padding(.horizontal, rem(3)).padding(.top, rem(0.5)).frame(maxWidth: .infinity, alignment: .leading).focusSection()
            .defaultFocus($spot, Spot.tab(season), priority: .userInitiated) // from any episode: the chosen one
            if let l = episodes[season] {
                EpisodeLine(list: lib.setting("episodesNewFirst", false) ? l.reversed() : l, land: landing(l), zone: zone) { e, took in
                    episode(e) {
                        took()
                        zone = .line
                        at("seasons")
                    }
                }
                .id(season)
            } else {
                Wait().padding(.horizontal, rem(3)).frame(height: rem(16))
            }
        }
    }

    /// The first episode not watched through, else the one watched last.
    private func landing(_ l: [Episode]) -> Int {
        let l = l.sorted { $0.n < $1.n }
        if let e = l.first(where: { lib.part(now, season, $0.n) < 1 }) { return e.n }
        if let w = lib.last(now), w.season == season, let e = w.episode, l.contains(where: { $0.n == e }) { return e }
        return l.first?.n ?? 1
    }

    private func episode(_ e: Episode, _ at: @escaping () -> Void) -> some View {
        let part = lib.part(now, season, e.n), w = lib.last(now), last = w?.season == season && w?.episode == e.n, s = season
        return Press(action: { watch(s, e.n) }, hold: { shell.open { MarkWindow(item: now, season: s, episode: e) } }, focus: { if $0 { at() } }) { on in
            VStack(alignment: .leading, spacing: 0) {
                ZStack(alignment: .bottomLeading) {
                    Color.surface
                    if let f = e.still, !f.isEmpty { Picture(url: API.shared.image(f, Look.still(17))) } else if let l = card?.shots, !l.isEmpty { Picture(url: API.shared.image(l[max(0, e.n - 1) % l.count], Look.still(17))) } else {
                        Picture(url: API.shared.image(now.backdrop, "w500")).opacity(0.45)
                    }
                    Text("\(e.n)").font(.kg(1.6, 800)).shadow(color: .black, radius: 6, y: 2).padding(.leading, rem(0.5)).padding(.bottom, rem(part > 0 ? 0.8 : 0.4))
                    if part > 0 { WatchBar(part: part) }
                }
                .frame(width: rem(17), height: rem(17) * 9 / 16)
                .overlay(alignment: .topTrailing) { if part >= 1 { SeenMark(small: true).padding(rem(0.4)) } }
                .clipShape(RoundedRectangle(cornerRadius: rem(0.6)))
                .overlay { if last, !on { RoundedRectangle(cornerRadius: rem(0.75)).strokeBorder(Color.accent.opacity(0.5), lineWidth: rem(0.15)).padding(-rem(0.15)) } }
                .ring(on)
                Text(e.name).font(.kg(1, 600)).foregroundStyle(Color.strong).lineLimit(2).multilineTextAlignment(.leading).padding(.top, rem(0.9))
                if let d = e.date, !d.isEmpty { Text(Day.plain(d)).font(.kg(0.85, 500)).foregroundStyle(Color.muted).padding(.top, rem(0.15)) }
                if let o = e.overview, !o.isEmpty { Text(o).font(.kg(0.85)).foregroundStyle(Color.soft).lineLimit(3).multilineTextAlignment(.leading).padding(.top, rem(0.35)) }
            }
            .frame(width: rem(17), alignment: .topLeading)
        }
    }

    // MARK: where it all comes from

    private func load() async {
        error = ""
        let began = Date()
        do {
            let c = try await API.shared.card(item)
            card = c
            choose()
            lib.freshen(c.item)
            Task { await reveal(began) }
            async let more: Void = fill()
            async let next: Void = schedule()
            async let marks: Void = extras()
            _ = await (more, next, marks)
            await addSeasons()
        } catch {
            whole = true
            if !Task.isCancelled { self.error = error.localizedDescription }
        }
    }

    /// The head shows whole at once: its logo, the ratings and the next episode in, 0.6 s from the opening at most. What
    /// comes after moves nothing.
    private func reveal(_ began: Date) async {
        let until = max(began.addingTimeInterval(0.6), Date().addingTimeInterval(0.3)) // a card that came late: a moment for its logo
        while Date() < until, !(rated && scheduled && (logo != nil || (card?.logo ?? "").isEmpty)) { try? await Task.sleep(for: .milliseconds(30)) }
        named = logo != true
        late = !scheduled
        whole = true
    }

    private func choose() {
        guard season == 0 || !seasons.contains(where: { $0.n == season }), !seasons.isEmpty else { return }
        if let s = lib.last(now)?.season, seasons.contains(where: { $0.n == s }) {
            season = s
            return
        }
        let year = Calendar.current.component(.year, from: Date())
        let newest = lib.setting("seasonsNewFirst", false) ? seasons.filter { $0.episodes > 0 && Int(($0.year ?? "").prefix(4)) ?? 0 <= year }.map(\.n).max() ?? 0 : 0
        season = newest > 0 ? newest : seasons[0].n
    }

    private func fill() async {
        guard card?.more == true, let t = try? await API.shared.rest(item) else { return }
        card?.fill(t)
    }

    private func schedule() async {
        defer { scheduled = true }
        guard item.isSeries, let n = try? await API.shared.next([item.id])[item.id.description] else { return }
        if n.ended == true { coming = "Сериал завершён" } else if let d = n.date, !d.isEmpty {
            let ep = [(n.s ?? 0) > 0 ? "\(n.s!) сезон" : "", (n.e ?? 0) > 0 ? "\(n.e!) серия" : ""].filter { !$0.isEmpty }.joined(separator: ", ")
            let name = n.name.flatMap { $0.isEmpty || $0.range(of: #"^(Эпизод|Episode|Серия) \d+$"#, options: .regularExpression) != nil ? nil : " «\($0)»" } ?? ""
            coming = (d <= Day.today ? "Новая серия сегодня: " : "Следующая серия \(Day.long(d)): ") + ep + name
        }
    }

    /// What the card does not wait for.
    private func extras() async {
        let i = now, imdb = card?.imdb
        async let r = try? API.shared.ratings(i, imdb: imdb)
        async let c = try? API.shared.reactions(i)
        async let f = try? API.shared.facts(i, imdb: imdb)
        ratings = await r
        rated = true
        reactions = await c
        facts = await f ?? []
        // some are known only by Kinopoisk's own number
        if facts.isEmpty, i.id.kp == nil, let k = ratings?.kp_id, k > 0 { facts = (try? await API.shared.facts(i, imdb: imdb, kp: String(k))) ?? [] }
        if let kp = i.id.kp ?? ratings?.kp_id.map(String.init) { trailer = (try? await API.shared.trailers(kp: kp))?.first }
    }

    /// Kinopoisk learns of a new season late: the ones the releases name join its own (card.tsx releaseSeasons).
    private func addSeasons() async {
        guard item.isSeries, item.id.kp != nil, let l = try? await API.shared.releases(now, imdb: card?.imdb, season: nil, episode: nil, prefs: lib.prefs).items else { return }
        join(l)
        var more: [Release] = [] // a season out since the index's last look
        do { for try await p in API.shared.live(now, imdb: card?.imdb, season: nil, episode: nil, prefs: lib.prefs) { more += p.items ?? [] } } catch {}
        join(more)
    }

    private func join(_ l: [Release]) {
        var out: [Int: Int] = [:]
        for r in l where r.match?.ok != false {
            let s = r.features?.seasons ?? [], a = s.first ?? 0 > 0 ? s[0] : 1, b = s.last ?? 0 > 0 ? s.last! : a
            let e = r.features?.episodes?.last ?? 0, n = e > 0 ? e : r.features?.ep_total ?? 0
            if a == b, n > 0, n < 500 { out[a] = max(out[a] ?? 0, n) }
        }
        let own = Set(seasons.map(\.n)), new = out.filter { !own.contains($0.key) }
        guard !new.isEmpty else { return }
        guessed.formUnion(new.keys)
        card?.seasons = (seasons + new.map { SeasonInfo(n: $0.key, name: "Сезон \($0.key)", episodes: $0.value) }).sorted { $0.n < $1.n }
        choose()
    }

    private func loadSeason() async {
        guard season > 0 || seasons.contains(where: { $0.n == 0 }), card != nil, episodes[season] == nil else { return }
        if guessed.contains(season), let s = seasons.first(where: { $0.n == season }) {
            episodes[season] = (1...s.episodes).map { Episode(n: $0, name: "Серия \($0)") }
            return
        }
        let n = season
        let l = try? await API.shared.season(item, n)
        if !Task.isCancelled { episodes[n] = l ?? [] }
    }

    private var lastPlayed: String { lib.last(now).map { "\($0.done) \($0.release?.ref ?? "") \($0.episode ?? 0) \(card == nil)" } ?? "" }

    private func refind() async {
        fresh = nil
        guard now.isSeries, card != nil, let w = lib.last(now), w.done, let r = w.release else { return }
        func path(_ s: String) -> Substring { s.prefix { $0 != "?" } }
        let l = try? await API.shared.releases(now, imdb: card?.imdb, season: nil, episode: nil, prefs: lib.prefs).items
        fresh = l?.first { $0.source == r.source && path($0.link) == path(r.link) }
    }
}

// MARK: what the screens with rows share

/// The rows of a screen: the focused one comes to the top. The focus engine scrolls by itself at every step, and only as
/// far as the focused view needs: it is told where to go instead, so the page moves once, and not at all along a row.
@MainActor final class Rows {
    struct Span: Equatable { var top, mid: CGFloat }

    fileprivate var spans: [String: Span] = [:]
    fileprivate var now: String?
    fileprivate let whole: Bool
    private var turn = 0
    fileprivate var y: CGFloat = 0 // how far the page is scrolled
    fileprivate var end = CGFloat.infinity // the furthest it goes

    /// whole: every row is there from the start. In a lazy stack a row out of sight cannot take the focus till the engine
    /// has scrolled to it.
    init(whole: Bool = true) { self.whole = whole }

    /// Where the page stands for a row: the first one shows what is above it too.
    fileprivate func top(_ id: String) -> CGFloat? {
        if id == "top" { return 0 }
        guard let s = spans[id] else { return nil }
        return s.top < 100 ? 0 : s.top
    }

    /// The focus is outside the rows: the engine scrolls as it likes.
    func free() {
        now = nil
        line = nil
    }

    var line: String? // the row's own name: the first one is «top» here

    /// Rows came or went over the focused one: it stays where the eye has it.
    func stay(_ first: String?, _ to: ScrollViewProxy) {
        guard let l = line else { return }
        now = l == first ? "top" : l
        turn += 1
        let mine = turn
        Task {
            for wait in [30, 120, 400] { // the lazy rows find their places
                try? await Task.sleep(for: .milliseconds(wait))
                guard turn == mine, let n = now, let y = top(n) else { return }
                if abs(self.y - max(0, min(y, end))) > 2 { to.scrollTo(n, anchor: .top) }
            }
        }
    }

    /// The focus is in this row.
    func at(_ id: String, _ to: ScrollViewProxy) {
        let new = now != id
        now = id
        if whole, new { withAnimation(.easeOut(duration: 0.3)) { to.scrollTo(id, anchor: .top) } }
        // the engine does not scroll to what is in sight already, and may stop short
        turn += 1
        let mine = turn, was = y
        Task {
            for wait in [80, 450] {
                try? await Task.sleep(for: .milliseconds(wait))
                guard turn == mine, now == id, let top = top(id) else { return }
                if abs(y - max(0, min(top, end))) > 2, wait > 100 || y == was { withAnimation(.easeOut(duration: 0.3)) { to.scrollTo(id, anchor: .top) } }
            }
        }
    }
}

private struct ToRow: ScrollTargetBehavior {
    var rows: Rows

    func updateTarget(_ target: inout ScrollTarget, context: TargetContext) {
        MainActor.assumeIsolated {
            rows.end = max(0, context.contentSize.height - context.containerSize.height)
            // asked before the focus moves, so the row meant is the one in the middle of what the engine wants to show
            guard rows.now != nil, abs(target.rect.minY - context.originalTarget.rect.minY) > 1 else { return }
            if rows.whole { return target.rect.origin.y = context.originalTarget.rect.minY } // at scrolls
            guard let row = rows.spans.min(by: { abs($0.value.mid - target.rect.midY) < abs($1.value.mid - target.rect.midY) })?.key,
                  let y = rows.top(row) else { return }
            target.rect.origin.y = max(0, min(y, rows.end))
        }
    }
}

extension View {
    /// The scroll view that keeps the focused row on top.
    func leads(_ rows: Rows) -> some View { scrollTargetBehavior(ToRow(rows: rows)) }

    /// What it scrolls.
    func page(_ rows: Rows) -> some View {
        coordinateSpace(.named("rows")).onGeometryChange(for: CGFloat.self) { -$0.frame(in: .scrollView).minY } action: { rows.y = $0 }
    }

    /// A row of it; its content is the "rows" coordinate space.
    func row(_ id: String, _ rows: Rows) -> some View {
        self.id(id).onGeometryChange(for: Rows.Span.self) {
            let f = $0.frame(in: .named("rows"))
            return Rows.Span(top: f.minY, mid: f.midY)
        } action: { rows.spans[id] = $0 }
    }
}

private struct UpKey: EnvironmentKey { static let defaultValue: (Bool) -> Void = { _ in } }

extension EnvironmentValues {
    /// Told when the focus is in the card's first screen.
    fileprivate var up: (Bool) -> Void {
        get { self[UpKey.self] }
        set { self[UpKey.self] = newValue }
    }
}

private struct Head<Content: View>: View {
    @Environment(\.up) private var up
    @ViewBuilder var content: (Bool, @escaping (Bool) -> Void) -> Content
    var body: some View { content(false, up) }
}

/// A season's episodes. From above the remote comes to the one to land on, from below to the one it left.
private struct EpisodeLine<Tile: View>: View {
    var list: [Episode]
    var land: Int
    var zone: CardView.Zone
    @ViewBuilder var tile: (Episode, @escaping () -> Void) -> Tile
    @FocusState private var at: Int?
    @State private var last: Int?
    @State private var near = Near()

    @MainActor private final class Near { var drawn: Set<Int> = [] }

    var body: some View {
        ScrollViewReader { to in
            ScrollView(.horizontal, showsIndicators: false) {
                LazyHStack(alignment: .top, spacing: rem(1.2)) {
                    ForEach(list, id: \.n) { e in
                        tile(e) { last = e.n }.focused($at, equals: e.n).id(e.n)
                            .onAppear { near.drawn.insert(e.n) }.onDisappear { near.drawn.remove(e.n) }
                    }
                }
                .padding(.horizontal, rem(3)).padding(.vertical, rem(0.9))
            }
            .scrollClipDisabled()
            .onAppear { if land != list.first?.n { show(to) } }
            // the line was walked far away: the one to land on has to be there before the remote comes down
            .onChange(of: zone) { _, z in if z == .above, !near.drawn.contains(land) { show(to) } }
        }
        .focusSection()
        .defaultFocus($at, zone == .above ? land : last ?? land, priority: .userInitiated)
    }

    private func show(_ to: ScrollViewProxy) { to.scrollTo(land, anchor: UnitPoint(x: rem(3) / (1920 - rem(17)), y: 0)) }
}

/// A title's logo at its own proportions, as large as the place lets it (rem).
struct LogoPicture: View {
    var path: String
    var wide: CGFloat
    var tall: CGFloat
    var came: (Bool) -> Void = { _ in }
    @State private var ratio: CGFloat?

    var body: some View {
        let u = API.shared.image(path, Look.logo), r = ratio ?? Self.ratio(u) ?? wide / tall, w = min(rem(wide), rem(tall) * r)
        Picture(url: u, mode: .fit) { ok in
            if ok { ratio = Self.ratio(u) }
            came(ok)
        }
        .frame(width: w, height: w / r)
    }

    private static func ratio(_ u: URL?) -> CGFloat? { Picture.kept(u).flatMap { $0.size.width > 0 && $0.size.height > 0 ? $0.size.width / $0.size.height : nil } }
}

private struct LineKey: EnvironmentKey { static let defaultValue: FocusState<Int?>.Binding? = nil }

extension EnvironmentValues {
    /// The strip's own memory of where the remote is in it.
    fileprivate var line: FocusState<Int?>.Binding? {
        get { self[LineKey.self] }
        set { self[LineKey.self] = newValue }
    }
}

private struct Stop: ViewModifier {
    var n: Int
    @Environment(\.line) private var line
    func body(content: Content) -> some View { if let line { content.focused(line, equals: n) } else { content } }
}

extension View {
    /// The n-th of a Strip: it opens on the first one, then on the one it was left at.
    func stop(_ n: Int) -> some View { modifier(Stop(n: n)) }
}

/// A titled line of anything.
struct Strip<Content: View>: View {
    var title: String
    var gap: CGFloat
    @ViewBuilder var content: Content
    @FocusState private var at: Int?
    @State private var last = 0

    var body: some View {
        VStack(alignment: .leading, spacing: rem(0.2)) {
            if !title.isEmpty { RowTitle(text: title) }
            ScrollView(.horizontal, showsIndicators: false) {
                LazyHStack(alignment: .top, spacing: rem(gap)) { content }.padding(.horizontal, rem(3)).padding(.vertical, rem(0.8))
            }
            .scrollClipDisabled()
        }
        .environment(\.line, $at)
        .focusSection()
        .defaultFocus($at, last, priority: .userInitiated)
        .onChange(of: at) { _, n in if let n { last = n } }
    }
}

/// A small heading in capitals.
struct Caps: View {
    var text: String
    var on = false

    init(_ t: String, on: Bool = false) {
        text = t
        self.on = on
    }

    var body: some View { Text(text.uppercased()).font(.kg(0.8, 700)).kerning(rem(0.05)).foregroundStyle(on ? Color.onFocus : Color.muted).lineLimit(1) }
}

private struct TileBox: ViewModifier {
    var on: Bool

    func body(content: Content) -> some View {
        content.multilineTextAlignment(.leading).padding(.horizontal, rem(1.1)).padding(.vertical, rem(0.9)).frame(width: rem(24), alignment: .topLeading)
            .frame(maxHeight: .infinity, alignment: .topLeading).background(on ? Color.ink : .surface, in: RoundedRectangle(cornerRadius: rem(0.6)))
    }
}

struct FactTile: View {
    var fact: Fact
    var focus: () -> Void = {}
    @EnvironmentObject private var shell: Shell

    var body: some View {
        Press(action: { shell.open { Reading(title: fact.blooper == true ? "Ошибка в фильме" : "Знаете ли вы, что…", text: fact.text) } }, focus: { if $0 { focus() } }) { on in
            Text(fact.text).font(.kg(0.98)).lineSpacing(rem(0.2)).lineLimit(5).foregroundStyle(on ? Color.onFocus : Color.soft2).blur(radius: fact.spoiler == true ? rem(0.4) : 0)
                .modifier(TileBox(on: on))
                .overlay { if fact.spoiler == true { Text("Спойлер — открыть").font(.kg(1, 700)).foregroundStyle(on ? Color.onFocus : Color.ink) } }
                .clipShape(RoundedRectangle(cornerRadius: rem(0.6)))
        }
    }
}

/// A text cut to a few lines: a stop of the remote when it is, opened whole.
struct Clamped: View {
    var text: String
    var lines: Int
    var focus: (Bool) -> Void = { _ in }
    var more = false // «Далее…» under a cut one
    var cuts: (Bool) -> Void = { _ in } // whether it is cut
    var open: () -> Void
    @State private var full: CGFloat = 0
    @State private var cut: CGFloat = 0

    var body: some View {
        Press(action: open, focus: focus) { on in
            line.lineLimit(lines).foregroundStyle(on ? Color.ink : .soft2)
                .background { GeometryReader { g in Color.clear.onAppear { cut = g.size.height }.onChange(of: g.size.height) { cut = $1 } } }
                .background(alignment: .top) { // as tall as it would be whole
                    line.fixedSize(horizontal: false, vertical: true).hidden().background { GeometryReader { g in Color.clear.onAppear { full = g.size.height }.onChange(of: g.size.height) { full = $1 } } }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.bottom, more && full > cut + 2 ? rem(1.6) : 0)
                .overlay(alignment: .bottomTrailing) { if more, full > cut + 2 { Text("Далее…").font(.kg(0.95)).foregroundStyle(on ? Color.accent : .muted) } }
                .background { if on { RoundedRectangle(cornerRadius: rem(0.9)).fill(Color.veil.opacity(0.08)).padding(-rem(0.6)) } }
        }
        .disabled(full <= cut + 2)
        .onChange(of: full > cut + 2, initial: true) { cuts($1) }
    }

    private var line: some View { Text(text).font(.kg(1.12)).lineSpacing(rem(0.28)) }
}

/// A long text in a window: paragraphs the remote walks; a line ending with a colon is a heading.
struct Reading: View {
    var title: String
    var text: String
    @EnvironmentObject private var shell: Shell

    var body: some View {
        let l = text.replacingOccurrences(of: "\r", with: "").components(separatedBy: "\n\n").map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty }
        Box(title: title, width: 66) {
            Fit(max: 36) {
                VStack(alignment: .leading, spacing: rem(0.2)) {
                    ForEach(Array(l.enumerated()), id: \.offset) { n, p in
                        Press(start: n == 0, action: {}) { on in
                            said(p).font(.kg(1.08)).lineSpacing(rem(0.35)).multilineTextAlignment(.leading).foregroundStyle(on ? Color.ink : .soft2)
                                .padding(.horizontal, rem(0.8)).padding(.vertical, rem(0.5)).frame(maxWidth: .infinity, alignment: .leading)
                                .background(on ? Color.veil.opacity(0.06) : .clear, in: RoundedRectangle(cornerRadius: rem(0.6)))
                        }
                    }
                }
            }
        }
    }

    private func said(_ p: String) -> Text {
        guard let n = p.firstIndex(of: "\n"), p[..<n].hasSuffix(":"), p[..<n].count <= 51 else { return Text(p) }
        return Text(p[..<n].dropLast()).font(.kg(1.08, 700)).foregroundColor(.ink) + Text(p[n...])
    }
}

/// Scrolls only when there is more than fits.
struct Fit<Content: View>: View {
    var max: CGFloat // rem
    @ViewBuilder var content: Content
    @State private var tall: CGFloat = 100

    var body: some View {
        ScrollView(showsIndicators: false) {
            content.background { GeometryReader { g in Color.clear.onAppear { tall = g.size.height }.onChange(of: g.size.height) { tall = $1 } } }
        }
        .frame(height: min(tall, rem(max)))
    }
}

struct MarkWindow: View {
    var item: Item
    var season: Int
    var episode: Episode
    @EnvironmentObject private var lib: Library
    @EnvironmentObject private var shell: Shell

    var body: some View {
        let part = lib.part(item, season, episode.n), plain = episode.name.isEmpty || episode.name == "Серия \(episode.n)"
        Box(title: "Серия \(episode.n)" + (plain ? "" : " · " + episode.name)) {
            if part < 1 { BoxButton(text: "Отметить просмотренной", start: true, sign: .check) { set(true) } }
            if part > 0 { BoxButton(text: "Удалить из просмотренного", start: part >= 1) { set(false) } }
        }
    }

    private func set(_ on: Bool) {
        shell.close()
        lib.mark(item, season, episode.n, on)
    }
}

/// A picture on the whole screen; OK or Back closes it.
struct PictureView: View {
    var small: URL?
    var big: URL?
    @EnvironmentObject private var shell: Shell
    @State private var came = false

    var body: some View {
        Press(start: true, action: { shell.close() }) { _ in
            ZStack {
                Picture(url: small).blur(radius: 60).opacity(0.35)
                Picture(url: small, mode: .fit).opacity(came ? 0 : 1)
                Picture(url: big, mode: .fit) { came = $0 }
            }
            .frame(width: 1920, height: 1080).clipped()
        }
    }
}

// MARK: ratings and reactions

struct RatingChips: View {
    var all: Ratings?
    var tmdb: Double?
    var votes: Int?
    @EnvironmentObject private var lib: Library

    var body: some View {
        let hidden = lib.setting("ratingsHidden", [String]()), r = all
        HStack(spacing: rem(0.45)) {
            if let v = r?.kp, v > 0, !hidden.contains("kp") { chip("КП", 0xff6600, String(format: "%.1f", v), r?.kp_votes) }
            if let v = r?.imdb, v > 0, !hidden.contains("imdb") { chip("IMDb", 0xf5c518, String(format: "%.1f", v), r?.imdb_votes) }
            if let v = tmdb, v > 0, !hidden.contains("tmdb") { chip("TMDB", 0x01b4e4, String(format: "%.1f", v), votes) }
            if !hidden.contains("rt"), (r?.rt ?? 0) > 0 || (r?.rt_audience ?? 0) > 0 {
                chip("RT", 0xfa320a, [(r?.rt ?? 0) > 0 ? (r!.rt! >= 60 ? "🍅" : "🤢") + "\(Int(r!.rt!))%" : "", (r?.rt_audience ?? 0) > 0 ? "🍿\(Int(r!.rt_audience!))%" : ""].filter { !$0.isEmpty }.joined(separator: " "), nil)
            }
            if let v = r?.mc, v > 0, !hidden.contains("mc") {
                HStack(spacing: rem(0.3)) {
                    Text("MC").foregroundStyle(.black).padding(.horizontal, rem(0.25)).background(Color(v >= 61 ? 0x00ce7a : v >= 40 ? 0xffbd3f : 0xff6874), in: RoundedRectangle(cornerRadius: rem(0.2)))
                    Text("\(Int(v))")
                }
                .modifier(ChipBack())
            }
            if let v = r?.letterboxd, v > 0, !hidden.contains("lb") { chip("LB", 0x40bcf4, String(format: "%.1f", v), nil) }
        }
        .frame(minHeight: rem(1.7), alignment: .leading) // their place is held until they come
    }

    private func chip(_ n: String, _ c: UInt32, _ v: String, _ votes: Int?) -> some View {
        HStack(spacing: rem(0.3)) {
            Text(n).foregroundStyle(Color(c))
            Text(v)
            if let votes, votes > 0 { Text(Say.count(votes)).font(.kg(0.9, 600)).opacity(0.7) }
        }
        .modifier(ChipBack())
    }

    private struct ChipBack: ViewModifier {
        func body(content: Content) -> some View {
            content.font(.kg(0.9, 800)).foregroundStyle(.white).lineLimit(1).fixedSize().padding(.horizontal, rem(0.55)).padding(.vertical, rem(0.25)).background(.black.opacity(0.45), in: RoundedRectangle(cornerRadius: rem(0.45)))
        }
    }
}

/// CUB's reactions; one a title, never taken back (client/src/ui/reactions.tsx).
private struct ReactionLine: View {
    private static let kinds = [("fire", "🔥", "Супер"), ("nice", "👍", "Неплохо"), ("think", "🤔", "Смотрибельно"), ("bore", "😴", "Скука"), ("shit", "💩", "Плохо")]
    var item: Item
    @Binding var state: API.Reactions?
    var focus: (Bool) -> Void
    @EnvironmentObject private var lib: Library
    @State private var sending = false
    @State private var note = "" // what an OK did, for a moment

    var body: some View {
        let mine = lib.setting("reacted", [String: String]())[item.type + "_" + item.id.description]
        HStack(spacing: rem(0.45)) {
            if let s = state {
                ForEach(Self.kinds, id: \.0) { k, icon, _ in
                    let n = s.cub?[k] ?? 0
                    Press(action: { send(k, mine) }, focus: focus) { on in
                        HStack(spacing: rem(0.35)) {
                            Text(icon).font(.system(size: rem(1.05)))
                            if n > 0 { Text(Say.count(n)).font(.kg(0.95, 700)) }
                        }
                        .padding(.horizontal, rem(0.65)).frame(height: rem(1.8)).foregroundStyle(on ? Color.onFocus : .white)
                        .background(on ? Color.ink : mine == k ? .accent.opacity(0.28) : .black.opacity(0.45), in: Capsule())
                        .overlay { if mine == k { Capsule().strokeBorder(Color.accent, lineWidth: 3) } }
                    }
                }
                if !note.isEmpty { Text(note).font(.kg(0.9)).foregroundStyle(Color.soft).lineLimit(1).fixedSize().padding(.leading, rem(0.4)) }
            }
        }
        .frame(maxWidth: .infinity, minHeight: rem(1.8), alignment: .leading).focusSection()
    }

    private func say(_ t: String) {
        note = t
        Task {
            try? await Task.sleep(for: .seconds(3.5))
            if note == t { note = "" }
        }
    }

    private func send(_ k: String, _ mine: String?) {
        func name(_ k: String) -> String { Self.kinds.first { $0.0 == k }?.2 ?? k }
        guard !sending else { return }
        if (state?.send ?? "").isEmpty { return say("Гостю реакции недоступны") }
        if let mine { return say("Уже стоит ваша «\(name(mine))» — CUB не даёт её поменять") }
        sending = true
        var uid = lib.setting("cubUid", "")
        if uid.isEmpty {
            uid = String((0..<16).map { _ in "abcdefghijklmnopqrstuvwxyz0123456789".randomElement()! })
            lib.set("cubUid", uid)
        }
        Task {
            defer { sending = false }
            do {
                try await API.shared.react(item, k, uid: uid)
                var all = lib.setting("reacted", [String: String]())
                all[item.type + "_" + item.id.description] = k
                lib.set("reacted", all)
                state?.cub?[k, default: 0] += 1
                say("Ваша реакция «\(name(k))» отправлена в CUB")
            } catch { say("CUB не ответил — попробуйте позже") }
        }
    }
}
