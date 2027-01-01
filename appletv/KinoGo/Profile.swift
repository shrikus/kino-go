import SwiftUI

// Settings → Профиль (client/src/screens/settings.tsx, devices.tsx, ui/avatar.tsx, ui/pair.tsx) and → Трекеры.

/// A user's role, said short.
func role(_ admin: Bool?, _ kids: Bool?, _ guest: Bool? = false) -> String { guest == true ? "гость" : admin == true ? "админ" : kids == true ? "детский" : "обычный" }

struct AccountPage: View {
    @EnvironmentObject private var app: AppState
    @EnvironmentObject private var shell: Shell

    var body: some View {
        let u = app.auth?.user, guest = u?.guest == true, name = guest ? "Гость" : u?.name ?? "", mine = !guest && !app.kids
        let home = app.auth?.lan == true && app.auth?.lan_trusted == true
        Params {
            Press(start: true, action: { if !guest { picture(u) } }) { on in
                HStack(spacing: rem(1.2)) {
                    Avatar(spec: u?.avatar, name: name, size: 4.5)
                    VStack(alignment: .leading, spacing: rem(0.3)) {
                        HStack(spacing: rem(0.7)) {
                            Text(name).font(.kg(1.5, 700))
                            Text(role(u?.admin, u?.kids, u?.guest)).font(.kg(0.85, 600)).padding(.horizontal, rem(0.5)).padding(.vertical, rem(0.1)).background(Color.veil.opacity(on ? 0.2 : 0.1), in: RoundedRectangle(cornerRadius: rem(0.35)))
                        }
                        Text(guest ? "Только публичные трекеры; настройки и история — на этом устройстве" : "Настройки, закладки, история и трекеры — свои, на всех устройствах · нажмите, чтобы сменить картинку")
                            .font(.kg(0.88)).foregroundStyle(on ? Color.onFocusSoft : .muted)
                    }
                    Spacer(minLength: 0)
                }
                .padding(rem(1.2)).frame(width: rem(60)).foregroundStyle(on ? Color.onFocus : Color.ink).background(on ? Color.ink : .surface, in: RoundedRectangle(cornerRadius: rem(0.6)))
            }
            Param(name: "Сменить пользователя", descr: app.kids ? "Нужен родительский PIN" : home ? "Дома — без пароля" : "Кто уже входил на этом устройстве — без пароля, другой — с паролем") {
                shell.open { if (app.auth?.accounts ?? []).count > 1 || !home { WhoWatches(other: !home) } else { Self.another(app) } }
            }
            if mine {
                let first = u?.no_pass == true
                Param(name: first ? "Задать пароль" : "Сменить пароль", descr: first ? "Вы входили через Telegram, своего пароля ещё нет. С ним можно войти на новом устройстве и без Telegram" : "") { password(name, first) }
            }
            if !home, !app.kids {
                Param(name: "Выйти на этом устройстве", descr: (app.auth?.accounts ?? []).count > 1 ? "Останутся другие, кто входил здесь" : "") {
                    shell.ask("Выйти на этом устройстве?", yes: "Выйти") { shell.run { try await app.logout(pin: nil) } }
                }
            }
            ToAdmin(page: .users, descr: "Все пользователи, их трекеры и устройства; заявки через Telegram")
            if u?.kids_device == true {
                Param(name: "Детское устройство · до \(u?.age ?? 12)+", descr: "Выключить — нужен родительский PIN") {
                    shell.open { PinWindow(note: "Выключить детский режим этого устройства") { pin in
                        await Device.shared.load()
                        var b: [String: Any] = ["kids": false]
                        b["pin"] = pin
                        try await API.shared.send("POST", "/api/devices/" + Device.shared.id, body: b)
                        await app.start()
                    } }
                }
            }
        }
        if mine { DeviceList(of: nil) }
    }

    /// The login of somebody who has not been here.
    static func another(_ app: AppState) -> some View {
        Blank(title: "Войти другим пользователем", entries: [Entry(id: "name", hint: "Имя"), Entry(id: "password", hint: "Пароль", secret: true)], yes: "Войти") {
            try await app.enter(($0["name"] ?? "").trimmingCharacters(in: .whitespaces), $0["password"] ?? "")
        }
    }

    private func picture(_ u: AuthState.User?) {
        shell.open { AvatarPicker(title: "Ваша картинка", current: u?.avatar, name: u?.name ?? "") { s in
            shell.run {
                try await API.shared.send("POST", "/api/auth/avatar", body: ["avatar": s])
                await app.start()
            }
        } }
    }

    private func password(_ name: String, _ first: Bool) {
        shell.open {
            Blank(title: first ? "Задать пароль" : "Сменить пароль", note: first ? "Имя для входа: \(name). Запомните его вместе с паролем." : "",
                  entries: first ? [Entry(id: "new", hint: "Новый пароль", secret: true, note: "От 6 символов"), Entry(id: "again", hint: "Ещё раз", secret: true)]
                      : [Entry(id: "old", hint: "Текущий пароль", secret: true), Entry(id: "new", hint: "Новый пароль", secret: true, note: "От 6 символов")], yes: first ? "Сохранить" : "Сменить") { v in
                if first, v["new"] != v["again"] { throw APIError(message: "Пароли не совпадают", status: 0) }
                try await API.shared.send("POST", "/api/auth/password", body: ["old": v["old"] ?? "", "new": v["new"] ?? ""])
                shell.say("Пароль сохранён")
                await app.start()
            }
        }
    }
}

extension Shell {
    /// Out of a children's profile: the parents' PIN first.
    func locked(_ kids: Bool, _ note: String, _ act: @escaping (String?) async throws -> Void) {
        if kids { return open { PinWindow(note: note, act: act) } }
        run { try await act(nil) }
    }
}

/// «Кто смотрит?»: the users of this device by their pictures, and another one.
struct WhoWatches: View {
    var other = true // at home everybody is here already
    @EnvironmentObject private var app: AppState
    @EnvironmentObject private var shell: Shell

    var body: some View {
        let me = app.auth?.user?.name ?? "", l = app.auth?.accounts ?? [], names = l.contains(me) || me.isEmpty ? l : [me] + l
        Box(title: "Кто смотрит?", width: 46) {
            Fit(max: 34) {
                Flow(gap: rem(1), line: rem(1)) {
                    ForEach(names, id: \.self) { n in
                        tile(n == "guest" ? "Гость" : n, n == me, start: n == me) { Avatar(spec: app.auth?.avatars?[n] ?? (n == me ? app.auth?.user?.avatar : nil), name: n, size: 5) } act: {
                            shell.close()
                            if n != me { shell.locked(app.kids, "Выйти из детского профиля: смотреть как " + n) { try await app.change(to: n, pin: $0) } }
                        }
                    }
                    if other {
                        tile("Другой…", false, start: false) { Text("+").font(.kg(2.6)).frame(width: rem(5), height: rem(5)).background(Color.surface2, in: Circle()) } act: {
                            shell.close()
                            shell.locked(app.kids, "Выйти из детского профиля: войти другим пользователем") { pin in
                                if app.kids { return try await app.logout(pin: pin) } // to the login screen
                                shell.open { AccountPage.another(app) }
                            }
                        }
                    }
                }
                .padding(rem(0.4))
            }
            BoxButton(text: "Отмена") { shell.close() }
        }
    }

    private func tile<P: View>(_ name: String, _ mine: Bool, start: Bool, @ViewBuilder _ picture: @escaping () -> P, act: @escaping () -> Void) -> some View {
        Press(start: start, action: act) { f in
            VStack(spacing: rem(0.5)) {
                picture()
                Text(name).font(.kg(1, mine ? 700 : 500)).lineLimit(1).foregroundStyle(f ? Color.onFocus : mine ? .said : .ink)
            }
            .frame(width: rem(8.6)).padding(.vertical, rem(0.8)).background(f ? Color.ink : .clear, in: RoundedRectangle(cornerRadius: rem(0.8)))
        }
    }
}

/// Twenty pictures; «Другие» draws new ones.
struct AvatarPicker: View {
    var title: String
    var current: String?
    var name: String
    var choose: (String) -> Void
    @EnvironmentObject private var shell: Shell
    @State private var l = AvatarPicker.some()

    private static func some() -> [String] { (0..<20).map { _ in "avataaars:" + String((0..<8).map { _ in "abcdefghijklmnopqrstuvwxyz0123456789".randomElement()! }) } }

    var body: some View {
        let has = !(current ?? "").isEmpty
        Box(title: title, width: 43) {
            LazyVGrid(columns: Array(repeating: GridItem(.fixed(rem(5.4)), spacing: rem(0.7)), count: 7), spacing: rem(0.7)) {
                if has { face(current, start: true, mine: true) { shell.close() } }
                ForEach(Array(l.enumerated()), id: \.element) { n, s in
                    face(s, start: !has && n == 0, mine: false) {
                        shell.close()
                        choose(s)
                    }
                }
            }
            .focusSection()
            BoxButton(text: "Другие") { l = Self.some() }
            BoxButton(text: "Отмена") { shell.close() }
        }
    }

    private func face(_ s: String?, start: Bool, mine: Bool, _ act: @escaping () -> Void) -> some View {
        Press(start: start, action: act) { f in
            Avatar(spec: s, name: name, size: 4.6).padding(rem(0.25)).overlay { if f || mine { Circle().strokeBorder(f ? Color.accent : .muted, lineWidth: rem(f ? 0.25 : 0.12)) } }.scaleEffect(f ? 1.08 : 1)
        }
    }
}

// MARK: devices

struct DeviceInfo: Identifiable {
    var id: String
    var name: String
    var auto: String
    var kind: String
    var ip: String
    var seen: Double
    var users: [String]
    var current: Bool
    var kids: Bool
    var age: Int
    var settings: [String: Any]

    init(_ d: [String: Any]) {
        id = d["id"] as? String ?? ""
        auto = d["auto"] as? String ?? ""
        name = (d["name"] as? String ?? "").nonempty ?? auto
        kind = (d["kind"] as? String ?? "").nonempty ?? (auto.contains("iPhone") ? "phone" : auto.contains("iPad") ? "tablet" : auto.range(of: "приложение|Android", options: [.regularExpression, .caseInsensitive]) != nil ? "tv" : "computer")
        ip = d["ip"] as? String ?? ""
        seen = d["seen"] as? Double ?? 0
        users = d["users"] as? [String] ?? []
        current = d["current"] as? Bool ?? false
        kids = d["kids"] as? Bool ?? false
        age = d["age"] as? Int ?? (kids ? 0 : 12) // the server leaves a zero out: 0+
        settings = d["settings"] as? [String: Any] ?? [:]
    }

    var ts: [String: Any] { settings["device_ts"] as? [String: Any] ?? [:] }
    var tsURL: String { ts["url"] as? String ?? "" }
    var byApp: Bool { (settings["device"] as? [String: Any])?["tsClient"] as? String == "app" } // the TorrServe app on it plays
    var syncs: Bool { settings["device_sync"] as? String != "off" }
    var playlists: [[String: Any]] { settings["tv_playlists"] as? [[String: Any]] ?? [] }
    var sign: Sign { kind == "phone" ? .phone : kind == "tablet" ? .tablet : kind == "tv" ? .tv : .laptop }

    static func all(everybody: Bool) async throws -> [DeviceInfo] {
        let d = try await API.shared.send("GET", "/api/devices", query: everybody ? ["all": "1"] : [:])
        return (try JSONSerialization.jsonObject(with: d) as? [[String: Any]] ?? []).map(DeviceInfo.init)
    }
}

/// of: nil — the viewer's own; a user's (an admin looks); "*" — everybody's, by user.
struct DeviceList: View {
    var of: String?
    @EnvironmentObject private var app: AppState
    @EnvironmentObject private var shell: Shell
    @State private var all: [DeviceInfo]?

    var body: some View {
        let whose = of ?? app.auth?.user?.name ?? "", l = all ?? []
        let groups = of == "*" ? Set(l.flatMap(\.users)).sorted().map { u in (u, l.filter { $0.users.contains(u) }) } : [(whose, l.filter { $0.users.contains(whose) })]
        VStack(alignment: .leading, spacing: rem(0.35)) {
            if of == nil {
                Caps("Мои устройства").padding(.leading, rem(0.2)).padding(.vertical, rem(0.2))
                Hint("Где вы входили. Нажмите на устройство: свой TorrServer, плейлисты ТВ, синхронизация просмотров.")
            }
            if of != "*" {
                line(.next, of.map { "Подключить устройство для " + $0 } ?? "Подключить по коду", "Код с экрана входа другого устройства", [], start: of != nil) { pair() }
            }
            if all == nil { Wait() } else if groups.allSatisfy({ $0.1.isEmpty }) { Hint(of == nil || of == "*" ? "Устройств нет" : whose + " ещё нигде не входил(а)") }
            ForEach(groups, id: \.0) { u, items in
                if of == "*" { Caps(u).padding(.leading, rem(0.2)).padding(.top, rem(0.6)) }
                ForEach(items) { d in
                    let others = d.users.filter { $0 != u }
                    line(d.sign, d.name, here: d.current,
                         [d.name != d.auto ? d.auto : "", When.ago(d.seen), d.ip, others.isEmpty ? "" : "ещё: " + others.joined(separator: ", ")].filter { !$0.isEmpty }.joined(separator: " · "),
                         tags(d), start: of == "*" && u == groups.first?.0 && d.id == items.first?.id) {
                        shell.open { DeviceWindow(d: d, all: l, of: of) { await load() } }
                    }
                }
            }
        }
        .frame(width: rem(60), alignment: .leading).focusSection()
        .task { await load() }
    }

    private struct Tag: Hashable {
        var text: String
        var ink: Color?
        var back: Color?
    }

    private func tags(_ d: DeviceInfo) -> [Tag] {
        var l: [Tag] = []
        if d.kids { l.append(Tag(text: "детское \(d.age)+", ink: Color(0x0e1014), back: Color(0x66bb6a))) }
        if !d.syncs { l.append(Tag(text: "без синхронизации", ink: .said, back: Color(0xf2c230).opacity(0.18))) }
        if !d.tsURL.isEmpty { l.append(Tag(text: "свой TorrServer")) } else if d.byApp { l.append(Tag(text: "приложение TorrServe")) }
        if !d.playlists.isEmpty { l.append(Tag(text: "ТВ: \(d.playlists.count)")) }
        return l
    }

    private func line(_ s: Sign, _ name: String, here: Bool = false, _ meta: String, _ tags: [Tag], start: Bool, _ act: @escaping () -> Void) -> some View {
        Press(start: start, action: act) { f in
            HStack(spacing: rem(1)) {
                Icon(s, 1.8).foregroundStyle(f ? Color.onFocus : .muted)
                VStack(alignment: .leading, spacing: rem(0.1)) {
                    HStack(spacing: rem(0.6)) {
                        Text(name).font(.kg(1.05, 600)).lineLimit(1)
                        if here { Text("ЭТО УСТРОЙСТВО").font(.kg(0.7, 800)).kerning(rem(0.035)).lineLimit(1).fixedSize().foregroundStyle(Color(0x0e1014)).padding(.horizontal, rem(0.45)).padding(.vertical, rem(0.05)).background(Color.accent, in: RoundedRectangle(cornerRadius: rem(0.3))) }
                    }
                    if !meta.isEmpty { Text(meta).font(.kg(0.85)).foregroundStyle(f ? Color.onFocusSoft : .muted).lineLimit(1) }
                }
                Spacer(minLength: 0)
                ForEach(tags, id: \.self) { t in
                    // over the focused line, which is light, the thin yellow is lost: there it takes the line's colours
                    let own = t.back != nil && !(f && t.ink == .said)
                    Text(t.text).font(.kg(0.75, 700)).lineLimit(1).fixedSize().foregroundStyle(own ? t.ink! : f ? Color.onFocus : .muted).padding(.horizontal, rem(0.5)).padding(.vertical, rem(0.15))
                        .background(own ? t.back! : f ? Color.veil.opacity(0.25) : .surface2, in: RoundedRectangle(cornerRadius: rem(0.35)))
                }
            }
            .padding(.horizontal, rem(1.2)).padding(.vertical, rem(0.7)).frame(width: rem(60)).foregroundStyle(f ? Color.onFocus : .ink).background(f ? Color.ink : .surface, in: RoundedRectangle(cornerRadius: rem(0.6)))
        }
    }

    private func load() async { do { all = try await DeviceInfo.all(everybody: of != nil) } catch {
        all = all ?? []
        shell.say(error.localizedDescription)
    } }

    private func pair() {
        shell.type("Подключить устройство", "", hint: "Код с экрана устройства", keys: .numberPad) { typed in
            struct Asker: Decodable {
                var auto: String
                var kind: String?
                var ip: String
                var age: Int
            }
            let code = typed.filter(\.isNumber)
            guard code.count == 6 else { throw APIError(message: "В коде шесть цифр", status: 0) }
            let a: Asker = try await API.shared.get("/api/pair/" + code)
            var known = all ?? []
            if of == nil, app.auth?.user?.admin == true, let l = try? await DeviceInfo.all(everybody: true) { known = l } // an admin may take anybody's
            let from = known.filter { !$0.settings.isEmpty }
            let kind = ["tv": "Телевизор / приставка", "phone": "Телефон", "tablet": "Планшет", "computer": "Компьютер"][a.kind ?? ""] ?? "Устройство"
            Task { @MainActor in
                try? await Task.sleep(for: .milliseconds(200)) // this window is gone by then
                shell.open {
                    Pair(code: code, asker: "\(kind): \(a.auto)\nадрес \(a.ip) · код запрошен \(a.age < 60 ? "\(a.age) с" : "\(Int((Double(a.age) / 60).rounded())) мин") назад", from: from, user: of) {
                        shell.say("Устройство подключено")
                        try? await Task.sleep(for: .seconds(1.5))
                        await load()
                    }
                }
            }
        }
    }
}

/// Whose device it will be, and whose settings it takes.
private struct Pair: View {
    var code: String
    var asker: String
    var from: [DeviceInfo]
    @State var user: String?
    var done: () async -> Void
    @EnvironmentObject private var app: AppState
    @EnvironmentObject private var shell: Shell
    @State private var users: [String] = []
    @State private var source = ""

    var body: some View {
        let mine = app.auth?.user?.name ?? ""
        Box(title: "Подключить устройство", note: asker, width: 46) {
            Text("Это ваше устройство? Если код прислал кто-то другой — не подтверждайте.").foregroundStyle(Color.soft).fixedSize(horizontal: false, vertical: true)
            if users.count > 1 {
                MoreRow(name: "Войдёт как", value: user ?? mine) { shell.pick("Войдёт как", users.map { ($0, $0) }, user ?? mine) { user = $0 } }
            } else { Text("Устройство войдёт под вашим именем.").foregroundStyle(Color.muted) }
            MoreRow(name: "Настройки взять с", descr: "TorrServer, плейлисты ТВ, плеер", value: from.first { $0.id == source }?.name ?? "Не переносить") {
                shell.pick("Настройки взять с", [("", "Не переносить")] + from.map { ($0.id, $0.name + ($0.current ? " (это)" : $0.users.isEmpty || $0.users.contains(mine) ? "" : " · " + $0.users.joined(separator: ", "))) }, source) { source = $0 }
            }
            BoxButton(text: "Подключить", primary: true) {
                shell.run {
                    try await API.shared.send("POST", "/api/pair", body: ["code": code, "from": source, "as": user ?? ""])
                    shell.close()
                    await done()
                }
            }
            BoxButton(text: "Отмена", start: true) { shell.close() }
        }
        .task { if app.auth?.user?.admin == true { users = (try? await API.shared.get("/api/users") as Users)?.users.map(\.name) ?? [] } }
    }
}

private struct DeviceWindow: View {
    @State var d: DeviceInfo
    var all: [DeviceInfo]
    var of: String?
    var changed: () async -> Void
    @EnvironmentObject private var app: AppState
    @EnvironmentObject private var shell: Shell
    @Environment(\.layer) private var layer

    var body: some View {
        let sources = all.filter { $0.id != d.id && !$0.settings.isEmpty }
        Box(title: d.name, note: [d.name != d.auto ? d.auto : "", When.ago(d.seen), d.ip, d.users.joined(separator: ", ")].filter { !$0.isEmpty }.joined(separator: " · "), width: 46) {
            Fit(max: 36) {
                VStack(spacing: rem(0.4)) {
                    MoreRow(name: "Синхронизация просмотров", descr: d.syncs ? "История и таймкоды в аккаунте" : "История и таймкоды остаются на устройстве", value: d.syncs ? "Вкл" : "Выкл", start: true) { save { $0["device_sync"] = d.syncs ? "off" : "on" } }
                    MoreRow(name: "Детское устройство", descr: d.kids ? "Кто бы ни вошёл здесь — только мультфильмы и семейное, фильмы до \(d.age)+; выключить — родительский PIN" : "Любой аккаунт на этом устройстве станет детским профилем",
                            value: d.kids ? "\(d.age)+" : "Нет") {
                        shell.pick("Детское устройство", [(-1, "Нет"), (0, "0+"), (6, "6+"), (12, "12+"), (16, "16+")], d.kids ? d.age : -1) { kids($0, nil) }
                    }
                    MoreRow(name: "TorrServer", value: d.tsURL.isEmpty ? "Как у пользователя" : d.tsURL) { server() }
                    MoreRow(name: "Плейлисты ТВ", value: d.playlists.isEmpty ? "Нет" : d.playlists.map { ($0["name"] as? String ?? "") + ($0["on"] as? Bool == false ? " (выкл)" : "") }.joined(separator: ", ")) {
                        shell.open { DevicePlaylists(list: d.playlists) { l in try await edit { $0["tv_playlists"] = l } } }
                    }
                    MoreRow(name: "Переименовать") { shell.type("Имя устройства", d.name, hint: "Например: Зида в зале, Проектор") { n in
                        try await API.shared.send("POST", "/api/devices/" + d.id, body: ["name": n])
                        await renew()
                    } }
                    if !sources.isEmpty {
                        MoreRow(name: "Взять настройки с…", descr: "TorrServer, плейлисты ТВ, синхронизация просмотров, вид и плеер — как там") {
                            shell.pick("Настройки для «\(d.name)» взять с", sources.map { ($0.id, $0.name + ($0.current ? " (это устройство)" : $0.users.isEmpty ? "" : " · " + $0.users.joined(separator: ", "))) }, note: "Станет как там всё, что у устройства своё: TorrServer, плейлисты ТВ, синхронизация просмотров, картинки и API ключи — и то, что меняют на самом устройстве (Настройки → Интерфейс и Плеер): плеер, внешний плеер, размер интерфейса, анимация и фоновые картинки.") { id in
                                shell.run("Настройки перенесены") {
                                    try await API.shared.send("POST", "/api/devices/" + d.id, body: ["copy_from": id])
                                    await renew()
                                }
                            }
                        }
                    }
                    MoreRow(name: d.current ? "Выйти здесь" : "Отвязать") {
                        shell.ask(d.current ? "Выйти на этом устройстве?" : "Отвязать «\(d.name)»?", "Оно спросит имя и пароль при следующем запуске" + (d.current ? "" : " (дома тоже)") + ". Его настройки останутся.", yes: d.current ? "Выйти" : "Отвязать") { unlink(nil) }
                    }
                }
                .padding(rem(0.2))
            }
            BoxButton(text: "Закрыть") { shell.close() }
        }
    }

    /// Changed over what the server has now: the device may have written meanwhile.
    private func edit(_ f: (inout [String: Any]) -> Void) async throws {
        guard var s = try await DeviceInfo.all(everybody: of != nil).first(where: { $0.id == d.id })?.settings else { throw APIError(message: "Этого устройства больше нет в списке", status: 0) }
        f(&s)
        try await API.shared.send("POST", "/api/devices/" + d.id, body: ["settings": s])
        shell.say(d.current ? "Сохранено" : "Сохранено — устройство возьмёт в течение пары минут")
        await renew()
    }

    private func save(_ f: @escaping (inout [String: Any]) -> Void) { shell.run { try await edit(f) } }

    private func renew() async {
        if let n = try? await DeviceInfo.all(everybody: of != nil).first(where: { $0.id == d.id }) { d = n }
        if d.current {
            await Device.shared.load()
            TorrServer.shared.reset()
        }
        await changed()
    }

    private func kids(_ age: Int, _ pin: String?) {
        shell.run {
            do { try await setKids(age, pin) } catch where error.needsPin && pin == nil {
                shell.open { PinWindow(note: age >= 0 ? "Поднять возрастное ограничение устройства" : "Выключить детский режим устройства") { try await setKids(age, $0) } }
            }
        }
    }

    private func setKids(_ age: Int, _ pin: String?) async throws {
        var b: [String: Any] = ["kids": age >= 0]
        if age >= 0 { b["age"] = age }
        b["pin"] = pin
        try await API.shared.send("POST", "/api/devices/" + d.id, body: b)
        shell.say(age >= 0 ? "Детское устройство: до \(age)+" : "Устройство больше не детское")
        if d.current { await app.start() } else { await renew() }
    }

    private func server() { shell.open { DeviceServer(d: d) { ts in try await edit { $0["device_ts"] = ts } } } }

    private func unlink(_ pin: String?) {
        shell.run {
            do { try await drop(pin) } catch where error.needsPin && pin == nil { shell.open { PinWindow(note: "Выйти из детского профиля на этом устройстве") { try await drop($0) } } }
        }
    }

    private func drop(_ pin: String?) async throws {
        for u in of == "*" ? d.users.map({ Optional($0) }) : [of] {
            var b: [String: Any] = [:]
            b["user"] = u
            b["pin"] = pin
            try await API.shared.send("POST", "/api/devices/\(d.id)/unlink", body: b)
        }
        shell.say("Отвязано")
        shell.close(layer)
        if d.current { await app.start() } else { await changed() }
    }
}

/// A device's own TorrServer.
private struct DeviceServer: View {
    var d: DeviceInfo
    var save: ([String: Any]?) async throws -> Void
    @EnvironmentObject private var shell: Shell
    @Environment(\.layer) private var layer
    @State private var url: String
    @State private var user: String
    @State private var password: String
    @State private var error = ""
    @State private var busy = false
    @State private var moved = false // another server named: the old login was taken out of the fields

    init(d: DeviceInfo, save: @escaping ([String: Any]?) async throws -> Void) {
        self.d = d
        self.save = save
        _url = State(initialValue: d.tsURL)
        _user = State(initialValue: d.ts["user"] as? String ?? "")
        _password = State(initialValue: d.ts["password"] as? String ?? "")
    }

    var body: some View {
        Box(title: "TorrServer: " + d.name, note: "Пусто — TorrServer пользователя (на всех его устройствах). Адрес — как его видит это устройство (дома: http://192.168.x.x:8090)", width: 44) {
            label("Адрес")
            Field(text: $url, hint: "http://…:8090", keys: .URL, width: 44, start: true)
            label("Логин")
            Field(text: $user, hint: "Если есть", width: 44)
            label("Пароль")
            Field(text: $password, hint: "Если есть", secret: true, width: 44)
            if !error.isEmpty { Text(error).foregroundStyle(Color.bad).fixedSize(horizontal: false, vertical: true) }
            BoxButton(text: busy ? "Сохраняю…" : "Сохранить", primary: true) { go() }
            BoxButton(text: "Отмена") { shell.close(layer) }
        }
    }

    private func label(_ t: String) -> some View { Text(t).font(.kg(0.92)).foregroundStyle(Color.muted).padding(.leading, rem(0.4)) }

    private static func origin(_ s: String) -> [String] {
        guard let u = URL(string: s), let h = u.host else { return [s] }
        return [u.scheme ?? "", h.lowercased(), String(u.port ?? (u.scheme == "https" ? 443 : 80))]
    }

    private func go() {
        guard !busy else { return }
        busy = true
        error = ""
        Task {
            defer { busy = false }
            let to = await TorrServer.shared.scheme(url), was = d.ts, name = user.trimmingCharacters(in: .whitespaces)
            let same = d.tsURL.isEmpty || Self.origin(to) == Self.origin(d.tsURL)
            if !to.isEmpty, !moved, !same, !(name + password).isEmpty, name == was["user"] as? String ?? "", password == was["password"] as? String ?? "" {
                moved = true
                user = ""
                password = ""
                return error = "Это другой TorrServer: прежний логин убран. Введите его логин или оставьте пусто и сохраните ещё раз"
            }
            do {
                try await save(to.isEmpty ? nil : ["url": to, "user": name, "password": password, "player": same ? was["player"] as? String ?? "" : ""])
                shell.close(layer)
            } catch { self.error = error.localizedDescription }
        }
    }
}

/// Another device's playlists.
private struct DevicePlaylists: View {
    @State var list: [[String: Any]]
    var save: ([[String: Any]]) async throws -> Void
    @EnvironmentObject private var shell: Shell
    @State private var states: [String: API.Source] = [:]

    var body: some View {
        Box(title: "Плейлисты ТВ", note: "Свои у этого устройства", width: 44) {
            Fit(max: 30) {
                VStack(spacing: rem(0.4)) {
                    ForEach(Array(list.enumerated()), id: \.offset) { n, p in
                        let on = p["on"] as? Bool != false, s = states[p["id"] as? String ?? ""], bad = !(s?.error ?? "").isEmpty
                        MoreRow(name: Self.name(p), descr: bad ? s!.error! : (s?.loaded ?? 0) > 0 ? "Обновлён " + When.hour(s!.loaded!) : "",
                                value: !on ? "выключен" : s == nil ? "…" : (s?.channels ?? 0) > 0 ? "\(s!.channels!) каналов" : bad ? "ошибка" : "загружается…", start: n == 0) { open(n, p, on) }
                    }
                    MoreRow(name: "Добавить плейлист", descr: "Ссылка M3U от IPTV-провайдера. Только для этого устройства; общий для всех добавляют в «Настройки → ТВ»", start: list.isEmpty) { edit(nil) }
                }
                .padding(rem(0.2))
            }
            BoxButton(text: "Готово") { shell.close() }
        }
        .task { await look() }
    }

    private static func name(_ p: [String: Any]) -> String { (p["name"] as? String ?? "").nonempty ?? "Плейлист" }

    private func open(_ n: Int, _ p: [String: Any], _ on: Bool) {
        let name = Self.name(p), id = p["id"] as? String ?? ""
        shell.pick(name, [(0, "Изменить"), (1, on ? "Выключить" : "Включить"), (2, "Обновить"), (3, "Удалить плейлист")], note: p["url"] as? String ?? "") { v in
            switch v {
            case 0: edit(n)
            case 1:
                var l = list
                l[n]["on"] = !on
                put(l)
            case 2: shell.run("Обновлён") {
                let s: API.Source = try await API.shared.post("/m/iptv/refresh", ["key": id])
                if let e = s.error, !e.isEmpty { throw APIError(message: e, status: 0) }
                states[id] = s
            }
            default: shell.ask("Удалить «\(name)»?", "Его каналы пропадут из раздела ТВ на этом устройстве.", yes: "Удалить") {
                var l = list
                l.remove(at: n)
                put(l)
            }
            }
        }
    }

    private func edit(_ n: Int?) {
        let p = n.map { list[$0] }
        func t(_ k: String) -> String { p?[k] as? String ?? "" }
        let was = p.map { Device.Playlist(id: t("id"), name: t("name"), url: t("url"), epg: t("epg"), on: $0["on"] as? Bool != false) }
        shell.open {
            Blank(title: p.map(Self.name) ?? "Новый плейлист", note: p == nil ? "Каналы по запросу (фильмы, сериалы) из плейлиста пока не показываются — только эфир." : "", entries: PlaylistWindow.entries(was), yes: p == nil ? "Добавить" : "Сохранить") { v in
                var x = try await PlaylistWindow.opened(v), l = list
                if let was, let n {
                    x.on = was.on
                    l[n] = x.dict
                } else { l = l.filter { $0["id"] as? String != x.id } + [x.dict] }
                try await store(l)
            }
        }
    }

    private func look() async {
        for p in list { if let u = p["url"] as? String, let id = p["id"] as? String, let s = try? await API.shared.openPlaylist(u, p["epg"] as? String ?? "") { states[id] = s } }
    }

    private func store(_ l: [[String: Any]]) async throws {
        try await save(l)
        list = l
        Task { await look() }
    }

    private func put(_ l: [[String: Any]]) { shell.run { try await store(l) } }
}

// MARK: the trackers

struct TrackerAccount: Decodable, Identifiable, Hashable {
    var id: String
    var name: String
    var `private`: Bool
    var login: Bool?
    var enabled: Bool
    var adult: Bool?
    var username: String?
    var password_set: Bool?
    var cookie_set: Bool?
    var user_agent: String?
    var captcha: Bool?
    var captcha_now: Bool?
    var browser: Bool?
    var freeleech: Bool?
    var fl_only: Bool?
    var healthy: Bool?
    var error: String?
    var own: Bool?
    var login_lost: Bool? // there is a login, and the site takes it no more
    var lent: Bool?
    var site: String?
    var mirrors: [String]?

    var noLogin: Bool { `private` && lent != true && (username ?? "").isEmpty && cookie_set != true && (user_agent ?? "").isEmpty }

    /// Why it waits for the viewer, if it does (client/src/calls.ts).
    enum Call: String, CaseIterable { case code, lost, login }
    var call: Call? { !enabled ? nil : captcha_now == true ? .code : noLogin ? .login : login_lost == true ? .lost : nil }

    /// The ones this app shows.
    static func all() async throws -> [TrackerAccount] { (try await API.shared.get("/m/trackers/accounts") as [TrackerAccount]).filter { $0.adult != true } }
    var host: String { TrackerAccount.host(site ?? "") }
    static func host(_ s: String) -> String { s.replacingOccurrences(of: #"^https?://|/$"#, with: "", options: .regularExpression) }
}

struct TrackersPage: View {
    private struct Index: Decodable {
        var releases: Int
        var mine: Bool
    }

    private static let limits = ["kinozal": "30 скачиваний в сутки"]
    @EnvironmentObject private var app: AppState
    @EnvironmentObject private var lib: Library
    @EnvironmentObject private var shell: Shell
    @EnvironmentObject private var health: Health
    @State private var list: [TrackerAccount]?
    @State private var index: Index?

    var body: some View {
        if let list {
            let user = app.auth?.user?.guest != true, reads = list.filter { $0.private && $0.enabled }
            if let i = index, user {
                Params {
                    Param(name: "Индекс в моём поиске", on: i.mine, descr: (i.mine ? "Поиск — живой плюс раздачи мастер-базы; трекер лёг — отвечает индекс" : "Только живой поиск по трекерам — для вас, на всех ваших устройствах")
                        + " · здесь \(i.releases.formatted(.number.locale(Locale(identifier: "ru_RU")))) раздач", start: true) { shell.run { index = try await API.shared.post("/m/trackers/index/mine", ["on": !i.mine]) } }
                }
            }
            Params(title: "Трекеры") {
                ForEach(list) { a in
                    SwitchParam(name: a.name, value: state(a), descr: descr(a), warn: a.enabled && a.captcha_now == true, on: a.enabled, start: (index == nil || !user) && a.id == list.first?.id) {
                        shell.open { TrackerWindow(a: a) { take($0) } }
                    } flip: { shell.run { take(try await API.shared.post("/m/trackers/enabled", ["id": a.id, "on": !a.enabled])) } }
                }
                ToAdmin(page: .sites, descr: "С какого адреса (зеркала) сервер ходит на каждый трекер")
            }
            if !reads.isEmpty {
                Params(title: "Кнопка «Узнать озвучки»") {
                    ForEach(reads) { a in
                        let probe = lib.setting("probe", [String: Bool]()), on = probe[a.id] ?? (Self.limits[a.id] == nil)
                        Param(name: a.name, on: on, descr: "«Узнать озвучки» скачивает .torrent каждой раздачи" + (Self.limits[a.id].map { " — у \(a.name) \($0), поэтому по умолчанию выключено" } ?? "")
                            + "; раздачи, у которых есть только magnet-ссылка, читаются всё равно") { lib.set("probe", probe.merging([a.id: !on]) { _, b in b }) }
                    }
                }
            }
        } else {
            Wait().task {
                if app.auth?.user?.guest != true { index = try? await API.shared.get("/m/trackers/index") }
                do { list = try await TrackerAccount.all() } catch {
                    list = []
                    shell.say(error.localizedDescription)
                }
            }
        }
    }

    private func take(_ a: TrackerAccount) {
        list = list?.map { $0.id == a.id ? a : $0 }
        Task { await health.check() }
    }

    private func state(_ a: TrackerAccount) -> String {
        !a.enabled ? "выключен" : a.captcha_now == true ? "просит код" : a.noLogin ? "нужен вход" : a.login_lost == true ? "войдите снова" : a.healthy == true ? "работает" : "сбоит"
    }

    private func descr(_ a: TrackerAccount) -> String {
        [!a.private ? "аккаунт не нужен" : a.lent == true ? "аккаунт сервера" : !(a.username ?? "").isEmpty ? "аккаунт " + a.username! : a.cookie_set == true ? "вход по cookie из браузера" : !(a.user_agent ?? "").isEmpty ? "вход через браузер сервера" : "аккаунт не задан",
         a.own == true ? "свой: живой поиск, без общего кеша" : "",
         a.enabled && a.captcha_now == true ? "сайт просит код с картинки: введите его в KinoGo на компьютере" : a.enabled && a.healthy != true ? a.error ?? "" : ""].filter { !$0.isEmpty }.joined(separator: " · ")
    }
}

struct TrackerWindow: View {
    @State var a: TrackerAccount
    var changed: (TrackerAccount) -> Void
    @EnvironmentObject private var shell: Shell

    var body: some View {
        Box(title: a.name, width: 46) {
            ToggleRow(name: "Трекер включён", on: a.enabled, start: true) { try await put("/m/trackers/enabled", ["id": a.id, "on": $0]) }
            if a.freeleech == true {
                ToggleRow(name: "Только фрилич", descr: "Брать с этого трекера только раздачи, скачивание которых не идёт в рейтинг (золото, серебро — наполовину). Они и так помечены в списке уголком FL.", on: a.fl_only == true) {
                    try await put("/m/trackers/freeleech", ["id": a.id, "on": $0])
                }
            }
            if !a.private { soft("Открытый трекер — аккаунт не нужен.") }
            if a.lent == true { soft("Работает через аккаунт сервера, его дал администратор. Впишите свой — дальше будет через ваш.") }
            if a.private, a.login == true {
                MoreRow(name: "Логин и пароль", descr: "KinoGo войдёт на сайт сам", value: (a.username ?? "").nonempty ?? "не заданы") {
                    shell.open { Blank(title: a.name, entries: [Entry(id: "username", label: "Логин", value: a.username ?? ""), Entry(id: "password", label: "Пароль", hint: a.password_set == true ? "Задан; пусто — оставить" : "", secret: true)]) { v in try await account(v) } }
                }
            }
            if a.private {
                MoreRow(name: "Войти по cookie", descr: "Если сайт просит капчу, а вы уже вошли в него в своём браузере. Длинную строку удобнее вводить с iPhone", value: a.cookie_set == true ? "задан" : "") {
                    shell.open { Blank(title: a.name + ": cookie", entries: [Entry(id: "cookie", label: "Cookie из браузера", hint: a.cookie_set == true ? "Задан; пусто — оставить" : "name=value; name2=value2"),
                                                                            Entry(id: "user_agent", label: "User-Agent того браузера", hint: "Пусто — свой у сервера", value: a.user_agent ?? "")]) { v in try await account(v) } }
                }
            }
            if a.browser == true || a.captcha == true { soft("Вход с «Я не робот» и код с картинки — в KinoGo на компьютере или телефоне: Настройки → Трекеры.") }
            if let e = a.error, !e.isEmpty, a.enabled { Text(e).foregroundStyle(Color.bad).fixedSize(horizontal: false, vertical: true) }
            BoxButton(text: "Готово") { shell.close() }
        }
    }

    private func soft(_ t: String) -> some View { Text(t).foregroundStyle(Color.muted).fixedSize(horizontal: false, vertical: true) }

    private func put(_ path: String, _ b: [String: Any]) async throws {
        a = try await API.shared.post(path, b)
        changed(a)
    }

    private func account(_ v: [String: String]) async throws {
        var b: [String: Any] = ["id": a.id, "username": v["username"] ?? a.username ?? "", "password": v["password"] ?? "", "user_agent": v["user_agent"] ?? a.user_agent ?? ""]
        if let c = v["cookie"], !c.isEmpty { b["cookie"] = c }
        let r: TrackerAccount = try await API.shared.post("/m/trackers/accounts", b)
        if let e = r.error, !e.isEmpty { throw APIError(message: e, status: 0) }
        a = r
        changed(r)
    }
}
