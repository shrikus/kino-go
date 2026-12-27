import SwiftUI

/// A picture through the server, kept in memory: a row walked back is drawn at once.
struct Picture: View {
    private static let memory: NSCache<NSURL, UIImage> = {
        let c = NSCache<NSURL, UIImage>()
        c.totalCostLimit = 320 << 20
        return c
    }()

    var url: URL?
    var mode: ContentMode = .fill
    var align = Alignment.center
    var came: (Bool) -> Void = { _ in }
    @State private var image: UIImage?

    var body: some View {
        // the picture fills the place it is given and never widens it
        Color.clear.overlay(alignment: align) {
            if let image { Image(uiImage: image).resizable().aspectRatio(contentMode: mode) }
        }
        .clipped()
        .task(id: url) { await load() }
    }

    /// Fetched before it is shown.
    static func warm(_ u: URL) async {
        guard memory.object(forKey: u as NSURL) == nil, let (d, h) = try? await API.shared.raw(URLRequest(url: u)), h.statusCode == 200,
              let i = await UIImage(data: d)?.byPreparingForDisplay() else { return }
        memory.setObject(i, forKey: u as NSURL, cost: Int(i.size.width * i.size.height * 4))
    }

    static func kept(_ u: URL?) -> UIImage? { u.flatMap { memory.object(forKey: $0 as NSURL) } }

    private func load() async {
        guard let url else {
            image = nil
            return
        }
        if let hit = Self.memory.object(forKey: url as NSURL) {
            image = hit
            return came(true)
        }
        guard let (d, h) = try? await API.shared.raw(URLRequest(url: url)), h.statusCode == 200,
              let i = await UIImage(data: d)?.byPreparingForDisplay(), !Task.isCancelled else {
            if !Task.isCancelled { came(false) }
            return
        }
        Self.memory.setObject(i, forKey: url as NSURL, cost: Int(i.size.width * i.size.height * 4))
        withAnimation(.easeOut(duration: 0.2)) { image = i }
        came(true)
    }
}

/// The frame of the focus: a line around the picture with a gap.
struct Ring: ViewModifier {
    var on: Bool
    var radius: CGFloat = 0.6

    func body(content: Content) -> some View {
        content.overlay {
            if on { RoundedRectangle(cornerRadius: rem(radius + 0.36)).strokeBorder(Color.accent, lineWidth: rem(0.22)).padding(-rem(0.47)) }
        }
    }
}

extension View {
    func ring(_ on: Bool, radius: CGFloat = 0.6) -> some View { modifier(Ring(on: on, radius: radius)) }
}

/// «Просмотрено»: a green disc with a tick.
struct SeenMark: View {
    var small = false
    var body: some View {
        Icon(.check, small ? 1 : 1.25).foregroundStyle(Color.page).frame(width: rem(small ? 1.5 : 1.9), height: rem(small ? 1.5 : 1.9)).background(Color.good, in: Circle())
    }
}

/// A small dark plate on a picture.
struct Plate: View {
    var text: String
    var size: CGFloat = 0.75
    var hot = false
    var body: some View {
        Text(text).font(.kg(size, 700)).lineLimit(1).foregroundStyle(hot ? .black : .white).padding(.horizontal, rem(0.45)).padding(.vertical, rem(0.12))
            .background(hot ? Color.accent : .black.opacity(0.74), in: RoundedRectangle(cornerRadius: rem(0.35)))
    }
}

/// What a long OK offers for a poster besides its row's own.
enum PosterMenu { case plain, continuing, history, bookmark }

struct PosterTile: View {
    /// Whole ones in a row, as many as come nearest at 11.5 rem (client/src/platform.ts fitPosters): seven at the usual size.
    @MainActor static var width: CGFloat { fit(max(3, ((1920 / rem(1) - 3 + 1.3) / 12.8).rounded()), 1.3) }
    /// In a grid: as many as fit, none narrower than that.
    @MainActor static var many: Int { columns(11.5) }
    @MainActor static var cell: CGFloat { fit(CGFloat(many), 1.2) }

    @MainActor static func columns(_ least: CGFloat) -> Int { max(1, Int((1920 / rem(1) - 6 + 1.2) / (least + 1.2))) }
    @MainActor static func fit(_ n: CGFloat, _ gap: CGFloat) -> CGFloat { (1920 / rem(1) - 6 + gap) / n - gap }

    var item: Item
    var note = ""
    var hot = false // the note is news
    var menu = PosterMenu.plain
    var width: CGFloat = PosterTile.width
    var wide = false // a frame, 16:9
    var start = false
    var focus: () -> Void = {}
    @EnvironmentObject private var lib: Library
    @EnvironmentObject private var shell: Shell
    @EnvironmentObject private var glow: Glow
    @State private var bare = false // its poster did not come

    var body: some View {
        let seen = lib.isSeen(item), frame = (item.backdrop ?? "").isEmpty ? item.poster : item.backdrop, picture = wide ? frame : item.poster
        Press(start: start, action: { shell.go(.card(item)) }, hold: hold, focus: { if $0 { glow.show(item); focus() } }) { on in
            VStack(alignment: .leading, spacing: 0) {
                ZStack {
                    LinearGradient(colors: [.surface2, .surface], startPoint: .topLeading, endPoint: .bottomTrailing)
                    if bare || (picture ?? "").isEmpty {
                        VStack(spacing: rem(0.8)) {
                            Icon(.film, 2.6).opacity(0.45).foregroundStyle(Color.muted)
                            Text(item.title).font(.kg(0.95, 600)).foregroundStyle(Color.soft).multilineTextAlignment(.center).lineLimit(3)
                        }
                        .padding(rem(1))
                    }
                    Picture(url: API.shared.image(picture, wide ? Look.still(width) : Look.poster(width))) { bare = !$0 }.opacity(seen && !on ? 0.65 : 1)
                }
                .frame(width: rem(width), height: rem(width * (wide ? 0.5625 : 1.5)))
                .overlay(alignment: .topLeading) { if let r = item.rating, r > 0 { Plate(text: String(format: "%.1f", r), size: 0.8).padding(rem(0.5)) } }
                .overlay(alignment: .topTrailing) { if seen { SeenMark().padding(rem(0.5)) } }
                .overlay(alignment: .bottomLeading) {
                    if !note.isEmpty { Plate(text: note, hot: hot).padding(rem(0.5)) } else if item.isSeries { Plate(text: "Сериал", size: 0.72).padding(rem(0.5)) }
                }
                .clipShape(RoundedRectangle(cornerRadius: rem(0.6)))
                .ring(on)
                Text(item.title).font(.kg(0.98, 600)).foregroundStyle(on ? Color.ink : .strong).lineLimit(2).multilineTextAlignment(.leading).fixedSize(horizontal: false, vertical: true).padding(.top, rem(0.9))
                if let y = item.year, !y.isEmpty { Text(y).font(.kg(0.85, 500)).foregroundStyle(Color.muted).padding(.top, rem(0.1)) }
                if let r = item.role, !r.isEmpty { Text(r).font(.kg(0.82)).foregroundStyle(Color.soft).lineLimit(2).multilineTextAlignment(.leading).padding(.top, rem(0.2)) }
            }
            .frame(width: rem(width), alignment: .topLeading)
        }
    }

    private func hold() {
        let i = item, m = menu
        shell.open { PosterWindow(item: i, menu: m) }
    }
}

private struct PosterWindow: View {
    var item: Item
    var menu: PosterMenu
    @EnvironmentObject private var lib: Library
    @EnvironmentObject private var shell: Shell

    var body: some View {
        let seen = lib.isSeen(item)
        Box(title: item.title) {
            if menu == .continuing { line("Убрать из «Продолжить просмотр»", true) { lib.hide(item) } }
            if menu == .history { line("Удалить из истории", true) { lib.forget(item) } }
            if menu == .bookmark { line("Убрать из закладок", true) { lib.bookmark(item, false) } }
            line(seen ? "Снять отметку «просмотрено»" : "Отметить просмотренным", menu == .plain, seen ? nil : .check) { lib.see(item, !seen) }
            if menu == .continuing { line("Удалить из истории", false) { lib.forget(item) } }
        }
    }

    private func line(_ t: String, _ start: Bool, _ sign: Sign? = nil, _ act: @escaping () -> Void) -> some View {
        BoxButton(text: t, start: start, sign: sign) {
            shell.close()
            act()
        }
    }
}

/// A row's title.
struct RowTitle: View {
    var text: String
    var photo: String? // a person's
    var body: some View {
        HStack(spacing: rem(0.8)) {
            if let photo, !photo.isEmpty { Picture(url: API.shared.image(photo, Look.poster(2.6))).background(Color.surface).frame(width: rem(2.6), height: rem(2.6)).clipShape(Circle()) }
            Text(text).font(.kg(1.4, 800)).kerning(-rem(0.02)).lineLimit(1)
        }
        .padding(.leading, rem(3))
    }
}

struct PosterRow: View {
    @FocusState private var at: String?
    @State private var last: String? // come back to where the row was left
    var title: String
    var items: [Item]
    var notes: [String: String] = [:]
    var menu = PosterMenu.plain
    var more: (() -> Void)?
    var start = false
    var photo: String?
    var wide = false
    var focus: () -> Void = {}

    var body: some View {
        let width = wide ? 20 : PosterTile.width
        VStack(alignment: .leading, spacing: rem(0.4)) {
            if !title.isEmpty { RowTitle(text: title, photo: photo) }
            ScrollView(.horizontal, showsIndicators: false) {
                LazyHStack(alignment: .top, spacing: rem(1.3)) {
                    ForEach(Array(items.enumerated()), id: \.element.key) { n, i in
                        PosterTile(item: i, note: notes[i.key] ?? "", menu: menu, width: width, wide: wide, start: start && n == 0) {
                            last = i.key
                            focus()
                        }
                        .focused($at, equals: i.key)
                    }
                    if let more {
                        Press(action: more, focus: { if $0 { focus() } }) { MorePoster(width: width, wide: wide, on: $0) }
                    }
                }
                .padding(.horizontal, rem(3)).padding(.vertical, rem(0.8))
            }
            .scrollClipDisabled()
        }
        .focusSection()
        .defaultFocus($at, last ?? items.first?.key, priority: .userInitiated)
    }
}

/// Posters by seven in a line; the pages before and after as tiles.
struct PosterGrid: View {
    var items: [Item]
    var notes: [String: String] = [:]
    var hot: Set<String> = []
    var menu = PosterMenu.plain
    var back: (() -> Void)?
    var next: (() -> Void)?

    var body: some View {
        LazyVGrid(columns: Array(repeating: GridItem(.fixed(rem(PosterTile.cell)), spacing: rem(1.2), alignment: .topLeading), count: PosterTile.many), alignment: .leading, spacing: rem(1.6)) {
            if let back { more("Назад", "←", back) }
            ForEach(Array(items.enumerated()), id: \.element.key) { n, i in PosterTile(item: i, note: notes[i.key] ?? "", hot: hot.contains(i.key), menu: menu, width: PosterTile.cell, start: n == 0) }
            if let next { more("Дальше", "→", next) }
        }
        .focusSection()
    }

    private func more(_ t: String, _ a: String, _ act: @escaping () -> Void) -> some View { Press(action: act) { MorePoster(text: t, arrow: a, width: PosterTile.cell, on: $0) } }
}

struct MorePoster: View {
    var text = "Ещё"
    var arrow = "→"
    var width: CGFloat = PosterTile.width
    var wide = false
    var on: Bool

    var body: some View {
        MoreFace(text: text, arrow: arrow, on: on).frame(width: rem(width), height: rem(width * (wide ? 0.5625 : 1.5)))
            .background(on ? Color.surface2 : Color.veil.opacity(0.06), in: RoundedRectangle(cornerRadius: rem(0.6))).ring(on)
    }
}

/// A screen that scrolls under the top bar.
struct Page<Content: View>: View {
    var title = ""
    var hint = ""
    var inset = true
    var rows: Rows?
    @ViewBuilder var content: Content
    @State private var down = Down()

    var body: some View {
        ScrollView(showsIndicators: false) {
            VStack(alignment: .leading, spacing: 0) {
                if !title.isEmpty { Text(title).font(.kg(2.2, 700)).padding(.bottom, rem(hint.isEmpty ? 1.4 : 0.4)) }
                if !hint.isEmpty { Text(hint).foregroundStyle(Color.muted).padding(.bottom, rem(1.4)) }
                content
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.horizontal, inset ? rem(3) : 0).padding(.top, rem(1.5)).padding(.bottom, rem(3))
            .modifier(Top(rows: rows, down: down))
        }
        .modifier(Leads(rows: rows))
        .padding(.top, rem(4.5))
        .frame(width: 1920, height: 1080)
        .overlay(alignment: .top) { Shade(down: down) }
    }
}

/// Whether the page has left its top.
@MainActor private final class Down: ObservableObject { @Published var on = false }

/// What goes under the top bar darkens away there (style.css .screen__view::before).
private struct Shade: View {
    @ObservedObject var down: Down

    var body: some View {
        LinearGradient(stops: [.init(color: .page, location: 0), .init(color: .page, location: 3.2 / 6.5), .init(color: .page.opacity(0.72), location: 4.6 / 6.5), .init(color: .page.opacity(0), location: 1)],
                       startPoint: .top, endPoint: .bottom)
            .frame(height: rem(6.5)).opacity(down.on ? 1 : 0).animation(.easeInOut(duration: 0.2), value: down.on).allowsHitTesting(false)
    }
}

private struct Top: ViewModifier {
    var rows: Rows?
    var down: Down
    @Environment(\.layer) private var layer

    func body(content: Content) -> some View {
        Group { if let rows { content.id("top").page(rows) } else { content.id("top") } }
            .onGeometryChange(for: Bool.self) { $0.frame(in: .scrollView).minY < -4 } action: { if down.on != $0 { down.on = $0 } }
            .onAppear { layer?.scrolled = { [down] in down.on } }
    }
}

private struct Leads: ViewModifier {
    var rows: Rows?
    func body(content: Content) -> some View { if let rows { content.leads(rows) } else { content } }
}

struct Wait: View {
    var text = ""
    @State private var turn = false

    var body: some View {
        HStack(spacing: rem(1)) {
            Circle().stroke(Color.surface2, lineWidth: rem(0.25))
                .overlay { Circle().trim(from: 0, to: 0.25).stroke(Color.accent, lineWidth: rem(0.25)) }
                .frame(width: rem(1.75), height: rem(1.75)).rotationEffect(.degrees(turn ? 360 : 0))
                .animation(.linear(duration: 0.8).repeatForever(autoreverses: false), value: turn)
            if !text.isEmpty { Text(text).foregroundStyle(Color.muted) }
        }
        .padding(.vertical, rem(2))
        .onAppear { turn = true }
    }
}

/// What went wrong in words (client/src/ui/errors.tsx), and another try.
struct Trouble: View {
    var text: String
    var again: () -> Void

    var body: some View {
        let x = Self.explain(text)
        VStack(alignment: .leading, spacing: rem(0.6)) {
            Text(x.title).font(.kg(1.5, 700)).foregroundStyle(Color.bad)
            Said(x: x)
            Pill(text: "Повторить", start: true, action: again).padding(.top, rem(0.6))
        }
        .fixedSize(horizontal: false, vertical: true).frame(maxWidth: rem(44), alignment: .leading).padding(.vertical, rem(1))
    }

    struct Explained {
        var title: String, text: String, hint: String
        var detail = "" // the technical words
        var settings = false // the fix is in Settings → TorrServer

        init(_ title: String, _ text: String, _ hint: String, _ detail: String = "", settings: Bool = false) {
            self.title = title
            self.text = text
            self.hint = hint
            self.detail = detail
            self.settings = settings
        }
    }

    /// An explained error under its title.
    struct Said: View {
        var x: Explained

        var body: some View {
            Text(x.text).font(.kg(1.15)).lineSpacing(rem(0.2))
            if !x.hint.isEmpty { Text(x.hint).font(.kg(1.05)).lineSpacing(rem(0.2)).foregroundStyle(Color.soft) }
            if !x.detail.isEmpty { Text("Подробности: " + x.detail).font(.kg(0.85)).foregroundStyle(Color.muted) }
        }
    }

    static func explain(_ m: String, status: Int = 0) -> Explained {
        func has(_ p: String) -> Bool { m.range(of: p, options: [.regularExpression, .caseInsensitive]) != nil }
        if has("^TorrServer не задан") {
            return Explained("Нужен TorrServer", "Фильм показывает TorrServer — программа, которая превращает раздачу в видео. Пока она не подключена.", "Подключите её в Настройках → TorrServer.", settings: true)
        }
        if has("^TorrServer просит логин") {
            return Explained("TorrServer просит логин и пароль", "На TorrServer включена защита паролем, а здесь он не задан или неверный.", "Впишите логин и пароль в Настройках → TorrServer.", settings: true)
        }
        if status == 401 { return Explained("Нужно войти снова", "Вход на этом устройстве закончился (сеанс истёк или устройство отвязали).", "Войдите снова — экран входа откроется сам.", m) }
        if has("^TorrServer не отвечает") {
            return Explained("TorrServer не отвечает", "До TorrServer не достучаться с этого устройства: он выключен, адрес неверный или устройство в другой сети.",
                             "Проверьте, что TorrServer запущен, и его адрес в Настройках → TorrServer.", m, settings: true)
        }
        if has("^TorrServer ответил непонятно") {
            return Explained("TorrServer отвечает не так", "По его адресу отвечает что-то другое, не TorrServer.", "Проверьте адрес в Настройках → TorrServer.", settings: true)
        }
        if has("нет пиров") {
            return Explained("Нет пиров", "За отведённое время не нашлось ни одного раздающего: раздача неживая, или её раздают слишком мало людей.",
                             "Выберите раздачу с большим числом сидов (▲ справа в списке).", m)
        }
        if has("файл.*(начало|не читается)") {
            return Explained("Файл не загружается", "Раздающие есть, но начало файла от них не приходит — скорее всего, они медленные или ушли.", "Попробуйте ещё раз или выберите другую раздачу.", m)
        }
        if has("^TorrServer: HTTP 5\\d\\d.*(torrent|link|tracker|get)") {
            return Explained("TorrServer не получил торрент", "Трекер не отдал файл .torrent: закончился дневной лимит скачиваний (у Kinozal — 30 в сутки), слетел вход или трекер недоступен.",
                             "Выберите раздачу с другого трекера или попробуйте позже.", m)
        }
        if has("^TorrServer: HTTP 404") {
            return Explained("Раздача пропала из TorrServer", "TorrServer её уже не знает — его перезапустили или очистили.", "Нажмите «Ещё раз»: раздача добавится заново.", m)
        }
        if has("^TorrServer: HTTP 5") {
            let gate = has("^TorrServer: HTTP 5\\d\\d.*(\\b50[234]\\b|gateway)")
            return Explained("Ошибка TorrServer", gate ? "TorrServer (или программа, через которую он открыт) не достучался туда, откуда берёт раздачу." : "TorrServer не справился с раздачей.",
                             "Нажмите «Ещё раз» или выберите другую раздачу. Если так с любой — перезапустите TorrServer.", m)
        }
        if has("мастер-база не настроена") {
            return Explained("Мастер-база не настроена", "Каталог фильмов, постеры и описания KinoGo берёт из мастер-базы, а она ещё не задана.",
                    "Администратору: Настройки → Администрирование → Мастер-база (адрес kinoapi и ключ API этого сервера — ключ создаётся в kinoapi, «Управление ключами»).")
        }
        if has("мастер-база не отвечает|^tmdb: http 5") {
            return Explained("Мастер-база не отвечает", "Сервер KinoGo не достучался до мастер-базы, откуда берётся каталог.",
                    "Попробуйте позже. Если так всё время — администратору: Настройки → Администрирование → Мастер-база (её состояние и учётная запись).", m)
        }
        if has("^Сервер KinoGo не отвечает") { return Explained("Нет связи", "Запрос не дошёл: пропал интернет или сервер недоступен.", "Проверьте сеть и попробуйте ещё раз.", m) }
        if status >= 500 || has("^Сервер ответил: HTTP 5") { return Explained("Ошибка на сервере", "Сервер KinoGo не справился с запросом.", "Попробуйте ещё раз; если повторяется — это к администратору.", m) }
        return Explained("Не получилось", m.isEmpty ? "Неизвестная ошибка." : m, "")
    }
}

/// A round button; primary: the accent's.
struct Pill: View {
    var text = ""
    var sign: Sign?
    var primary = false
    var clear = false // over a frame: it is seen through
    var start = false
    var focus: ((Bool) -> Void)?
    var action: () -> Void

    var body: some View {
        Press(start: start, action: action, focus: focus) { on in
            HStack(spacing: rem(0.6)) {
                if let sign { Icon(sign, text.isEmpty ? 1.65 : 1.35) }
                if !text.isEmpty { Text(text).font(.kg(1.15, 600)).lineLimit(1).fixedSize() }
            }
            .padding(.horizontal, rem(text.isEmpty ? 0.75 : 1.5)).frame(height: rem(3.1))
            .foregroundStyle(on ? (primary ? .black : Color.onFocus) : primary ? Color.said : .ink)
            .background(on ? (primary ? Color.accent : .ink) : primary ? Color.accent.opacity(clear ? 0.22 : 0.18) : clear && Look.beauty ? Color.veil.opacity(0.12) : .surface2, in: Capsule())
            .scaleEffect(on ? 1.04 : 1)
        }
    }
}

/// One of a line of tabs.
struct TabPill: View {
    var text: String
    var note = "" // a count
    var sign: Sign?
    var chosen = false
    var boxed = false // in a window
    var start = false
    var focus: ((Bool) -> Void)?
    var action: () -> Void

    var body: some View {
        Press(start: start, action: action, focus: focus) { on in
            HStack(spacing: rem(0.35)) {
                if let sign { Icon(sign, 1.15) }
                Text(text).fontWeight(chosen ? .semibold : .regular)
                if !note.isEmpty { Text(note).opacity(0.6) }
            }
            .font(.kg(1.05, chosen ? 600 : 400)).lineLimit(1)
            .foregroundStyle(chosen ? .black : on ? Color.ink : boxed ? .soft : .muted)
            .padding(.horizontal, rem(1.1)).padding(.vertical, rem(0.42))
            .background(chosen ? Color.accent : boxed ? .surface2 : .surface, in: Capsule())
            .overlay { if on { Capsule().strokeBorder(Color.ink, lineWidth: rem(0.18)).padding(-rem(0.18)) } }
        }
    }
}

/// Views in lines, as many as fit in each.
struct Flow: Layout {
    var gap = rem(0.6)
    var line = rem(0.6)

    private func lines(_ width: CGFloat, _ s: Subviews) -> ([[(Int, CGSize)]], CGFloat) {
        var out: [[(Int, CGSize)]] = [[]], x: CGFloat = 0
        for (n, v) in s.enumerated() {
            let z = v.sizeThatFits(ProposedViewSize(width: width, height: nil))
            if x > 0, x + z.width > width + 1 { // the width given back is the longest line's own, rounded
                out.append([])
                x = 0
            }
            out[out.count - 1].append((n, z))
            x += z.width + gap
        }
        return (out, out.reduce(-line) { $0 + ($1.map(\.1.height).max() ?? 0) + line })
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let w = proposal.width ?? .infinity, l = lines(w, subviews)
        let wide = l.0.map { $0.reduce(-gap) { $0 + $1.1.width + gap } }.max() ?? 0
        return CGSize(width: max(0, min(w, wide)), height: max(0, l.1))
    }

    func placeSubviews(in b: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        var y = b.minY
        for l in lines(b.width, subviews).0 {
            var x = b.minX
            let h = l.map(\.1.height).max() ?? 0
            for (n, z) in l {
                subviews[n].place(at: CGPoint(x: x, y: y + (h - z.height) / 2), proposal: ProposedViewSize(z))
                x += z.width + gap
            }
            y += h + line
        }
    }
}
