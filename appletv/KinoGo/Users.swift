import SwiftUI

// Settings → Администрирование → Пользователи (client/src/screens/users.tsx, userlist.ts).

struct Users: Decodable {
    struct One: Decodable, Identifiable, Hashable {
        var name: String
        var admin: Bool
        var created: Double
        var seen: Double?
        var no_pass: Bool?
        var me: Bool
        var owner: Bool?
        var avatar: String?
        var kids: Bool?
        var age: Int?
        var limit: Int { age ?? 0 } // the server leaves a zero out: 0+
        var id: String { name }
    }

    var guest: Bool
    var signup: Bool?
    var pin: Bool
    var users: [One]
}

private struct Switched: Decodable { var on: Bool }

/// Everything the pages of users know; the list and a user's window read the same.
@MainActor
final class People: ObservableObject {
    enum Kind { case none, own, rent, trial }

    @Published var list: Users?
    @Published var error = ""
    @Published var servers: [String: TsSettings] = [:]
    @Published var lent: [String: Bool] = [:]
    @Published var devices: [DeviceInfo] = []
    @Published var tg: TgAdmin? // nil: the module is off
    @Published var guestRadio: Bool? // nil: not known yet

    var admins: Int { list?.users.filter(\.admin).count ?? 0 }

    func load() async {
        do { list = try await API.shared.get("/api/users") } catch {
            self.error = error.localizedDescription
            return
        }
        guard let l = list?.users else { return }
        async let d = try? DeviceInfo.all(everybody: true)
        async let t: Void = loadTelegram() // the requests are shown at once, not after everybody's servers
        async let g: Void = loadRadio()
        // a few at a time: a long list must not flood the server
        await withTaskGroup(of: (String, TsSettings?, Bool?).self) { all in
            var next = l.makeIterator()
            func add() {
                guard let u = next.next() else { return }
                all.addTask {
                    let ts: TsSettings? = try? await API.shared.get("/m/torrserver/settings", u.me ? [:] : ["user": u.name])
                    let on: Switched? = u.admin || u.kids == true ? nil : try? await API.shared.get("/m/trackers/lend", ["user": u.name])
                    return (u.name, ts, on?.on)
                }
            }
            for _ in 0..<8 { add() }
            for await (n, ts, on) in all {
                servers[n] = ts
                lent[n] = on
                add()
            }
        }
        devices = await d ?? devices
        _ = await (t, g)
    }

    private func loadTelegram() async { tg = try? await API.shared.get("/m/telegram/admin") }
    private func loadRadio() async { if let r: Switched = try? await API.shared.get("/m/radio/share", ["user": "guest"]) { guestRadio = r.on } }

    /// A user's devices with a TorrServer of their own, in words ("" — none).
    func own(_ name: String) -> String {
        let mine = devices.filter { $0.users.contains(name) }, urls = mine.filter { !$0.tsURL.isEmpty }, apps = mine.filter { $0.tsURL.isEmpty && $0.byApp }.count
        var l: [String] = []
        if let u = urls.first { l.append(mine.count == 1 ? "свой на устройстве, " + u.tsURL : "свой на устройствах: \(urls.count) из \(mine.count)") }
        if apps > 0 { l.append(mine.count == 1 ? "приложение TorrServe на устройстве" : "приложение TorrServe на устройствах: \(apps) из \(mine.count)") }
        return l.joined(separator: ", ")
    }

    func kind(_ name: String) -> Kind? {
        guard let t = servers[name] else { return nil }
        if (t.rented_until ?? 0) > 0 { return t.rented_trial == true ? .trial : .rent }
        return !(t.url ?? "").isEmpty || !own(name).isEmpty ? .own : Kind.none
    }

    static func rent(_ t: TsSettings) -> String {
        (t.rented_trial == true ? "бесплатный тест" : "аренда") + (t.rented_until.map { " до " + (t.rented_trial == true ? When.hour($0) : When.day($0)) } ?? "")
    }

    /// A user's Telegram: what is shown, and what is typed.
    func telegram(_ name: String) -> (text: String, value: String)? {
        guard let tg else { return nil }
        if let l = tg.linked?.first(where: { $0.user == name }) { return ((l.username ?? "").isEmpty ? (l.name ?? "").nonempty ?? "id \(l.id)" : "@" + l.username!, "\(l.id)") }
        if let p = tg.pre?.first(where: { $0.user == name }) {
            return ("@" + p.username + (p.expired ? " — привязка истекла: сохраните снова, чтобы продлить" : " — ожидает первого входа до " + When.short(p.expires)), "@" + p.username)
        }
        return ("", "")
    }
}

private enum UserFilter: String, CaseIterable {
    case never = "Не входили", away = "Не заходили 30 дней", new = "Новые за 7 дней", nots = "Без TorrServer", rent = "Аренда", trial = "Бесплатный тест"
    case notg = "Без Telegram", nopass = "Без пароля", admin = "Администраторы", kids = "Детские"

    @MainActor func passes(_ u: Users.One, _ p: People) -> Bool {
        let now = Date().timeIntervalSince1970, seen = u.seen ?? 0
        switch self {
        case .never: return !u.me && seen == 0
        case .away: return !u.me && (seen > 0 ? seen : u.created) < now - 30 * 86400
        case .new: return u.created > now - 7 * 86400
        case .nots: return p.kind(u.name) == People.Kind.none
        case .rent: return p.kind(u.name) == .rent
        case .trial: return p.kind(u.name) == .trial
        case .notg: return p.telegram(u.name)?.text.isEmpty == true && u.kids != true
        case .nopass: return u.no_pass == true
        case .admin: return u.admin
        case .kids: return u.kids == true
        }
    }
}

private enum UserOrder: String, CaseIterable { case seen = "По входу", created = "По регистрации", name = "По имени" }

struct UsersPage: View {
    @StateObject private var people = People()
    @EnvironmentObject private var app: AppState
    @EnvironmentObject private var shell: Shell
    @Environment(\.shown) private var shown
    @State private var text = ""
    @State private var filters: Set<UserFilter> = []
    @State private var order = UserOrder.seen
    @State private var desc = true
    @State private var page = 0

    var body: some View {
        Group {
            if let list = people.list {
                requests
                if let a = app.auth, a.lan_trusted == true, a.lan_foreign_host == true {
                    Hint("Вы дома, но открыли сервер по имени \(a.host ?? ""), которое не считается его адресом: по нему без пароля не пускает. Если это ваше имя сервера — добавьте его: «Вход и доступ» → «Адреса сервера».", bad: true)
                }
                bar(list)
                rows(list)
            } else if !people.error.isEmpty { Hint(people.error, bad: true) } else { Wait() }
            Color.clear.frame(height: 1).task(id: shown) { await follow() } // on the group itself it would run once per part
        }
    }

    private func follow() async {
            guard shown else { return }
            await people.load()
            while !Task.isCancelled { // requests come while the page is open
                try? await Task.sleep(for: .seconds(15))
                if !Task.isCancelled, people.tg != nil, let t: TgAdmin = try? await API.shared.get("/m/telegram/admin") { people.tg = t }
            }
    }

    @ViewBuilder private var requests: some View {
        if let l = people.tg?.requests, !l.isEmpty {
            Params(title: "Заявки через Telegram · \(l.count)") {
                ForEach(l, id: \.id) { q in
                    Param(name: q.said, value: "Решить", descr: "Заявка от " + When.time(q.at ?? 0), alert: true) {
                        shell.pick(q.said, [("approve", "Пустить"), ("reject", "Отклонить")], note: "Заявка от " + When.time(q.at ?? 0)) { v in
                            shell.run(v == "approve" ? "Пользователь создан" : "Заявка отклонена") {
                                people.tg = try await API.shared.post("/m/telegram/requests/\(q.id)", ["action": v])
                                await people.load()
                            }
                        }
                    }
                }
            }
        }
    }

    @ViewBuilder private func bar(_ list: Users) -> some View {
        VStack(alignment: .leading, spacing: rem(0.9)) {
            HStack(spacing: rem(0.7)) {
                Field(text: Binding { text } set: { text = $0; page = 0 }, hint: "Найти по имени или Telegram", width: 34)
                Spacer(minLength: 0)
            }
            Flow {
                TabPill(text: "Добавить", start: true) { shell.open { NewUser { await people.load() } } }
                TabPill(text: "Вход и доступ") { shell.open { Access(people: people) } }
                TabPill(text: "Все устройства") { shell.open { DevicesWindow(of: "*") } }
            }
            Flow {
                TabPill(text: "Все", note: "\(list.users.count)", chosen: filters.isEmpty) { filters = []; page = 0 }
                ForEach(UserFilter.allCases, id: \.self) { f in
                    let n = list.users.filter { f.passes($0, people) }.count, on = filters.contains(f)
                    if n > 0 || on {
                        TabPill(text: f.rawValue, note: "\(n)", chosen: on) {
                            if on { filters.remove(f) } else { filters.insert(f) }
                            page = 0
                        }
                    }
                }
            }
            HStack(spacing: rem(0.6)) {
                ForEach(UserOrder.allCases, id: \.self) { o in
                    TabPill(text: o.rawValue + (o == order ? desc ? " ↓" : " ↑" : ""), chosen: o == order) {
                        desc = o == order ? !desc : o != .name
                        order = o
                        page = 0
                    }
                }
            }
        }
        .padding(rem(0.3)).padding(.bottom, rem(1)).frame(width: rem(60), alignment: .leading).focusSection()
    }

    private func found(_ list: Users) -> [Users.One] {
        var q = text.trimmingCharacters(in: .whitespaces).lowercased()
        if q.hasPrefix("@") { q.removeFirst() }
        func name(_ a: Users.One, _ b: Users.One) -> Bool { a.name.localizedStandardCompare(b.name) == .orderedAscending }
        return list.users.filter { u in (q.isEmpty || (u.name + "\n" + (people.telegram(u.name)?.text ?? "")).lowercased().contains(q)) && filters.allSatisfy { $0.passes(u, people) } }
            .sorted { a, b in
                if order == .name { return desc ? name(b, a) : name(a, b) }
                let x = order == .seen ? a.seen ?? 0 : a.created, y = order == .seen ? b.seen ?? 0 : b.created
                return x == y ? name(a, b) : desc ? x > y : x < y
            }
    }

    private func rows(_ list: Users) -> some View {
        let l = found(list)
        return VStack(alignment: .leading, spacing: rem(0.35)) {
            Hint(ListPages.said(l.count, page))
            ForEach(ListPages.cut(l, page)) { u in row(u) }
            ListPages(count: l.count, at: $page)
        }
        .frame(width: rem(60), alignment: .leading).focusSection()
    }

    private func row(_ u: Users.One) -> some View {
        let t = people.servers[u.name], own = people.own(u.name), tg = people.telegram(u.name)?.text ?? ""
        let server = t == nil ? "…" : (t!.rented_until ?? 0) > 0 ? People.rent(t!) + " (\(t!.rented ?? "сейчас не используется"))" : (t!.url ?? "").nonempty ?? own.nonempty ?? "не задан"
        let meta = [u.kids == true ? "до \(u.limit)+" : "", people.lent[u.name] == true ? "делится аккаунтами" : "", tg.isEmpty ? "" : "Telegram: " + tg].filter { !$0.isEmpty }
        let visits = (u.me ? "сейчас здесь" : (u.seen ?? 0) > 0 ? "вход " + When.ago(u.seen!) : "входов не видно") + " · регистрация " + When.short(u.created)
        let none = people.kind(u.name) == People.Kind.none
        return Press(action: { shell.open { UserWindow(name: u.name, people: people) } }) { f in
            HStack(spacing: rem(1)) {
                Avatar(spec: u.avatar, name: u.name, size: 2.6)
                VStack(alignment: .leading, spacing: rem(0.1)) {
                    Text(u.name + (u.me ? " · вы" : "")).font(.kg(1.1, 600)).lineLimit(1)
                    (Text("TorrServer: " + server).foregroundColor(f ? .onFocusSoft : none ? .bad : .muted) + Text(meta.map { " · " + $0 }.joined())).font(.kg(0.85)).lineLimit(1).foregroundStyle(f ? Color.onFocusSoft : .muted)
                    Text(visits).font(.kg(0.85)).lineLimit(1).foregroundStyle(f ? Color.onFocusSoft : .muted)
                }
                Spacer(minLength: 0)
                if u.admin || u.kids == true { Text(role(u.admin, u.kids)).font(.kg(0.8, 600)).padding(.horizontal, rem(0.5)).padding(.vertical, rem(0.12)).background(Color.veil.opacity(f ? 0.25 : 0.1), in: RoundedRectangle(cornerRadius: rem(0.35))) }
            }
            .padding(.horizontal, rem(1.2)).padding(.vertical, rem(0.7)).frame(width: rem(60)).foregroundStyle(f ? Color.onFocus : .ink).background(f ? Color.ink : .surface, in: RoundedRectangle(cornerRadius: rem(0.6)))
        }
    }
}

private struct DevicesWindow: View {
    var of: String
    @EnvironmentObject private var shell: Shell

    var body: some View {
        Box(title: of == "*" ? "Все устройства" : "Устройства: " + of, note: "Здесь — то, что у каждого устройства своё: TorrServer поверх пользовательского, плейлисты ТВ и синхронизация. Устройство возьмёт их в течение пары минут.", width: 60) {
            Fit(max: 32) { DeviceList(of: of) }
            BoxButton(text: "Готово") { shell.close() }
        }
    }
}

private struct NewUser: View {
    var done: () async -> Void
    @EnvironmentObject private var shell: Shell
    @Environment(\.layer) private var layer
    @State private var name = ""
    @State private var password = ""
    @State private var kind = 0
    @State private var error = ""
    @State private var busy = false

    var body: some View {
        Box(title: "Новый пользователь", width: 44) {
            Field(text: $name, hint: "Имя", width: 44, start: true)
            Field(text: $password, hint: "Пароль: от 6 символов", secret: true, width: 44)
            HStack(spacing: rem(0.6)) { ForEach([(0, "Обычный"), (1, "Администратор"), (2, "Детский профиль")], id: \.0) { k, t in TabPill(text: t, chosen: kind == k, boxed: true) { kind = k } } }.padding(rem(0.2)).focusSection()
            Text(["Смотрит, хранит свои закладки и историю", "Управляет пользователями и общими настройками", "Мультфильмы и семейное, выход по родительскому PIN"][kind]).foregroundStyle(Color.muted)
            if !error.isEmpty { Text(error).foregroundStyle(Color.bad).fixedSize(horizontal: false, vertical: true) }
            BoxButton(text: busy ? "Добавляю…" : "Добавить", primary: true) {
                guard !busy else { return }
                busy = true
                Task {
                    defer { busy = false }
                    do {
                        try await API.shared.send("POST", "/api/users", body: ["name": name.trimmingCharacters(in: .whitespaces), "password": password, "admin": kind == 1, "kids": kind == 2])
                        shell.close(layer)
                        shell.say("Пользователь добавлен")
                        await done()
                    } catch { self.error = error.localizedDescription }
                }
            }
            BoxButton(text: "Отмена") { shell.close() }
        }
    }
}

/// «Вход и доступ»: who gets in, and how.
private struct Access: View {
    @ObservedObject var people: People
    @EnvironmentObject private var app: AppState
    @EnvironmentObject private var shell: Shell

    var body: some View {
        let home = app.auth?.lan_trusted == true, hosts = app.auth?.hosts ?? []
        Box(title: "Вход и доступ", width: 46) {
            Fit(max: 36) {
                VStack(alignment: .leading, spacing: rem(0.4)) {
                    Caps("Новые пользователи")
                    ToggleRow(name: "Регистрация по паролю", descr: "Кнопка «Создать аккаунт» на экране входа", on: people.list?.signup == true, start: true) { try await flag("/api/users/signup", $0) }
                    if let t = people.tg, t.enabled {
                        ToggleRow(name: "Одобрять новых автоматически", descr: "Пришедший через Telegram получает аккаунт сразу, бот напишет вам о нём. Больше 30 новых за час — остальные ждут вас", off: "Каждого, кто пришёл через Telegram, пускаете вы", on: t.auto) {
                            people.tg = try await API.shared.post("/m/telegram/admin", ["auto": $0])
                        }
                    }
                    Caps("Без аккаунта").padding(.top, rem(0.6))
                    ToggleRow(name: "Гостевой вход", descr: "Без пароля, только публичные трекеры", on: people.list?.guest == true) { try await flag("/api/users/guest", $0) }
                    if people.list?.guest == true, let radio = people.guestRadio {
                        ToggleRow(name: "Радио гостям", descr: "Станции сервера", on: radio) {
                            let r: Switched = try await API.shared.post("/m/radio/share", ["user": "guest", "on": $0])
                            people.guestRadio = r.on
                        }
                    }
                    ToggleRow(name: "Без пароля дома", descr: "Устройства домашней сети входят сами, как владелец", on: home) {
                        try await API.shared.send("POST", "/api/auth/lan", body: ["trusted": $0])
                        await app.start()
                    }
                    if home {
                        MoreRow(name: "Адреса сервера", descr: "Имена, по которым дома пускает без пароля", value: hosts.isEmpty ? "нет" : "\(hosts.count)") {
                            shell.type("Адреса сервера", hosts.joined(separator: ", "), hint: "kino.example.com, media.home.net",
                                       note: "Имена, по которым сервер открывают из дома, кроме IP-адреса, одного слова (kino) и домашних окончаний (.local, .lan, .home): дома без пароля пускает только по ним. Адрес из public_url считается и так. Сейчас вы открыли сервер как «\(app.auth?.host ?? "")».") { v in
                                try await API.shared.send("POST", "/api/auth/lan", body: ["hosts": v.split { " ,\n".contains($0) }.map(String.init)])
                                await app.start()
                                shell.say("Сохранено")
                            }
                        }
                    }
                    Caps("Дети").padding(.top, rem(0.6))
                    MoreRow(name: "Родительский PIN", descr: "Без него из детского профиля не выйти", value: people.list?.pin == true ? "задан" : "не задан") {
                        shell.open { Blank(title: "Родительский PIN", note: "От 4 до 8 цифр. Им выходят из детского профиля и переключаются из него на другого пользователя.", entries: [Entry(id: "pin", hint: "PIN", secret: true, keys: .numberPad)]) {
                            try await API.shared.send("POST", "/api/users/pin", body: ["pin": $0["pin"] ?? ""])
                            shell.say("PIN задан")
                            await people.load()
                        } }
                    }
                    if let l = people.tg?.rejected, !l.isEmpty {
                        Caps("Отклонённые заявки").padding(.top, rem(0.6))
                        ForEach(l, id: \.id) { q in
                            MoreRow(name: q.said, descr: "Отклонил \((q.by ?? "").nonempty ?? "администратор"), \(When.short(q.at ?? 0)). «Забыть» — сможет подать заявку снова", value: "Забыть") {
                                shell.run { people.tg = try await API.shared.post("/m/telegram/requests/\(q.id)", ["action": "clear"]) }
                            }
                        }
                    }
                }
                .padding(rem(0.2))
            }
            BoxButton(text: "Готово") { shell.close() }
        }
    }

    private func flag(_ path: String, _ on: Bool) async throws {
        try await API.shared.send("POST", path, body: ["on": on])
        people.list = try await API.shared.get("/api/users")
    }
}

/// Everything about a user.
private struct UserWindow: View {
    private struct Tracker: Decodable, Hashable {
        var id: String
        var name: String
        var `private`: Bool
        var adult: Bool?
        var allowed: Bool
        var enabled: Bool
        var locked: Bool?
    }

    @State var name: String
    @ObservedObject var people: People
    @EnvironmentObject private var app: AppState
    @EnvironmentObject private var shell: Shell
    @Environment(\.layer) private var layer
    @State private var trackers: [Tracker] = []
    @State private var tv: Bool?
    @State private var radio: Bool?

    var body: some View {
        if let u = people.list?.users.first(where: { $0.name == name }) {
            Box(title: "", width: 62) {
                HStack(spacing: rem(1)) {
                    Avatar(spec: u.avatar, name: u.name, size: 3.2)
                    Text(u.name + (u.me ? " · вы" : "")).font(.kg(1.5, 700)).lineLimit(1)
                    Text(role(u.admin, u.kids)).font(.kg(0.85, 600)).padding(.horizontal, rem(0.5)).padding(.vertical, rem(0.1)).background(Color.veil.opacity(0.1), in: RoundedRectangle(cornerRadius: rem(0.35)))
                }
                Fit(max: 35) {
                    VStack(alignment: .leading, spacing: rem(0.9)) {
                        actions(u)
                        HStack(alignment: .top, spacing: rem(1.4)) {
                            left(u).frame(width: rem(30), alignment: .leading)
                            right(u).frame(width: rem(30), alignment: .leading)
                        }
                    }
                    .padding(rem(0.3))
                }
                BoxButton(text: "Закрыть") { shell.close() }
            }
            .task(id: name) {
                await access()
                if u.admin { return }
                tv = (try? await API.shared.get("/m/iptv/share", ["user": name]) as Switched)?.on
                radio = (try? await API.shared.get("/m/radio/share", ["user": name]) as Switched)?.on
            }
        }
    }

    private func access() async { trackers = ((try? await API.shared.get("/m/trackers/access", ["user": name])) ?? trackers).filter { $0.locked != true && $0.adult != true } }

    private func set(_ b: [String: Any], _ done: String = "Сохранено") async throws {
        try await API.shared.send("POST", "/api/users/" + name.inPath, body: b)
        if !done.isEmpty { shell.say(done) }
        await people.load()
    }

    private func actions(_ u: Users.One) -> some View {
        let more = !u.admin || people.admins > 1, kids = u.kids == true
        return Flow {
            TabPill(text: "Картинка", boxed: true, start: true) {
                shell.open { AvatarPicker(title: "Картинка: " + u.name, current: u.avatar, name: u.name) { s in
                    shell.run {
                        try await set(["avatar": s], "")
                        if u.me { await app.start() }
                    }
                } }
            }
            TabPill(text: "Имя", boxed: true) {
                shell.type("Новое имя: " + u.name, u.name, hint: "Имя") { v in
                    let n = v.trimmingCharacters(in: .whitespaces)
                    try await API.shared.send("POST", "/api/users/" + name.inPath, body: ["name": n])
                    if u.me { await app.start() }
                    await people.load()
                    name = n
                    shell.say("Сохранено")
                }
            }
            TabPill(text: "Пароль", boxed: true) { shell.type("Пароль: " + u.name, "", hint: "Новый пароль: от 6 символов", secret: true) { try await set(["password": $0]) } }
            TabPill(text: "Устройства", boxed: true) { shell.open { DevicesWindow(of: u.name) } }
            TabPill(text: "История", boxed: true) { shell.open { UserHistory(name: u.name) } }
            if more, !kids {
                TabPill(text: u.admin ? "Сделать обычным" : "Сделать админом", boxed: true) {
                    shell.ask(u.admin ? "Сделать \(u.name) обычным?" : "Сделать \(u.name) администратором?", (u.admin ? "Он перестанет управлять пользователями и общими настройками; общий кеш приватных трекеров — только открытых ему."
                            : "Он сможет управлять пользователями и общими настройками; ему откроются все приватные трекеры.") + (u.admin ? owner(u) : ""), yes: "Да") {
                        shell.run {
                            try await API.shared.send("POST", "/api/users/" + name.inPath, body: ["admin": !u.admin])
                            shell.say("Сохранено")
                            if u.me { await app.start() } else { await people.load() }
                        }
                    }
                }
            }
            if !u.admin {
                TabPill(text: kids ? "Сделать взрослым" : "Сделать детским", boxed: true) {
                    shell.ask(kids ? "Сделать \(u.name) взрослым?" : "Сделать \(u.name) детским профилем?", kids ? "Ему снова откроется весь каталог, а выход из профиля больше не будет спрашивать PIN."
                        : "Он увидит только мультфильмы и семейное (по возрасту, который вы зададите), без трекеров 18+; выйти из профиля можно только с родительским PIN.", yes: "Да") { shell.run {
                            try await set(["kids": !kids])
                            await access()
                        } }
                }
            }
            if !u.me, more {
                TabPill(text: "Удалить", boxed: true) {
                    shell.ask("Удалить \(u.name)?", "Вместе с его настройками, историей, закладками и логинами на трекерах." + owner(u), yes: "Удалить") {
                        shell.run("Пользователь удалён") {
                            try await API.shared.send("DELETE", "/api/users/" + name.inPath)
                            shell.close(layer)
                            await people.load()
                        }
                    }
                }
            }
        }
        .focusSection()
    }

    private func owner(_ u: Users.One) -> String { u.owner == true ? "\n\nЭто владелец сервера: его аккаунты трекеров, TorrServer из конфига и домашний вход перейдут к следующему администратору." : "" }
    private func soft(_ t: String) -> some View { Text(t).font(.kg(0.92)).foregroundStyle(Color.muted).fixedSize(horizontal: false, vertical: true) }

    private func left(_ u: Users.One) -> some View {
        VStack(alignment: .leading, spacing: rem(0.5)) {
            if u.kids == true {
                Caps("Возраст")
                HStack(spacing: rem(0.5)) { ForEach([0, 6, 12, 16], id: \.self) { a in TabPill(text: "\(a)+", chosen: u.limit == a, boxed: true) { shell.run { try await set(["age": a], "") } } } }
                soft("Только мультфильмы и семейное; фильмы — до \(u.limit)+ (рейтинг TMDB), 18+ никогда")
            }
            Caps("TorrServer")
            server(u)
            if let t = people.telegram(u.name), u.kids != true {
                Caps("Telegram")
                MoreRow(name: t.text.nonempty ?? "Не привязан", descr: "Нажмите, чтобы задать id или @username: войдёт через бота без заявки") { telegram(u, t.value) }
            }
            if !u.admin {
                Caps("ТВ и радио")
                if let tv {
                    ToggleRow(name: "Делиться плейлистами ТВ", descr: "Общие плейлисты есть на всех его устройствах, ссылка на подписку ему не видна",
                              off: "Общие плейлисты появятся на всех его устройствах, ссылка на подписку останется скрытой", on: tv) { try await share("/m/iptv/share", $0) }
                }
                if let radio { ToggleRow(name: "Радио", descr: "Станции сервера", on: radio) { try await share("/m/radio/share", $0) } }
            }
        }
        .focusSection()
    }

    private func share(_ path: String, _ on: Bool) async throws { try await API.shared.send("POST", path, body: ["user": name, "on": on]) }

    private func server(_ u: Users.One) -> some View {
        let t = people.servers[u.name], own = people.own(u.name), url = t?.url ?? "", rented = (t?.rented_until ?? 0) > 0 ? t?.rented ?? "сейчас не используется" : ""
        let title = t == nil ? "Загрузка…" : !rented.isEmpty ? Self.big(People.rent(t!)) + " · " + rented : !url.isEmpty ? url + (u.owner == true && url == t!.default_url ? " (из конфига)" : "") : own.isEmpty ? "Не задан" : Self.big(own)
        let note = !rented.isEmpty ? (url.isEmpty ? "Своего нет, нажмите, чтобы задать" : "Его собственный: " + url) + ". Изменить срок: Администрирование → Аренда TorrServer"
            : !url.isEmpty ? "На всех его устройствах, где не задан свой" + ((t?.backup_url ?? "").isEmpty ? "" : " · запасной: " + t!.backup_url!)
            : !own.isEmpty ? "Общий для всех его устройств не задан: где нет своего, «Смотреть» не работает. Нажмите, чтобы задать" : "Без него «Смотреть» не работает на его устройствах, где не задан свой. Нажмите, чтобы задать"
        return MoreRow(name: title, descr: note) { if let t { editServer(u, t) } }
    }

    private func editServer(_ u: Users.One, _ t: TsSettings) {
        var l = [Entry(id: "url", label: "Адрес", hint: "http://…:8090", value: t.url ?? "", keys: .URL)]
        if t.away != true || !(t.public_url ?? "").isEmpty { l.append(Entry(id: "public_url", label: "Внешний адрес для плееров вне дома", hint: "Если есть", value: t.public_url ?? "", keys: .URL)) }
        l += [Entry(id: "user", label: "Логин", hint: "Если есть", value: t.user ?? ""), Entry(id: "password", label: "Пароль", hint: t.has_password == true ? "Задан; пусто — не менять" : "Если есть", secret: true),
              Entry(id: "backup_url", label: "Запасной — когда основной не отвечает\nАдрес", hint: "http://…:8090", value: t.backup_url ?? "", keys: .URL)]
        if t.away != true || !(t.backup_public_url ?? "").isEmpty { l.append(Entry(id: "backup_public_url", label: "Внешний адрес", hint: "Если есть", value: t.backup_public_url ?? "", keys: .URL)) }
        l += [Entry(id: "backup_user", label: "Логин", hint: "Если есть", value: t.backup_user ?? ""),
              Entry(id: "backup_password", label: "Пароль", hint: t.backup_has_password == true ? "Задан; пусто — не менять" : "Если есть", secret: true)]
        let was = Dictionary(uniqueKeysWithValues: l.map { ($0.id, $0.value) })
        shell.open {
            Blank(title: "TorrServer: " + u.name, note: "Его TorrServer на всех его устройствах, где не задан свой (Устройства). То же, что он задаёт сам в Настройках → TorrServer. Адрес — как его видят его устройства (дома: http://192.168.x.x:8090)." + (u.owner == true ? " Пусто — адрес из конфига сервера." : ""), entries: l) { v in
                // only what changed: the owner's untouched address stays the config's
                var b: [String: Any] = [:]
                for (k, x) in v {
                    let n = k.hasSuffix("url") ? Self.scheme(x) : x
                    if n != was[k] { b[k] = n }
                }
                if u.owner == true, let n = b["url"] as? String, n == t.default_url { b["url"] = "" }
                if b.isEmpty { return }
                let d = try await API.shared.send("POST", "/m/torrserver/settings", query: u.me ? [:] : ["user": u.name], body: b)
                people.servers[u.name] = try JSONDecoder().decode(TsSettings.self, from: d)
                shell.say("Сохранено")
            }
        }
    }

    private static func big(_ s: String) -> String { s.prefix(1).uppercased() + s.dropFirst() }

    private static func scheme(_ s: String) -> String {
        var t = s.trimmingCharacters(in: .whitespaces)
        while t.hasSuffix("/") { t.removeLast() }
        return t.isEmpty || t.lowercased().hasPrefix("http://") || t.lowercased().hasPrefix("https://") ? t : "http://" + t
    }

    private func telegram(_ u: Users.One, _ value: String) {
        shell.type("Telegram: " + u.name, value, hint: "123456789 или @username",
                   note: "Числовой id привязывается сразу: его называет сам бот сервера в ответ на /start. @username ждёт неделю: кто с таким именем первым нажмёт «Запустить» у бота сервера, тот и привяжется к \(u.name) — по id, без заявки, а вам придёт сообщение; вход на устройство он всё равно подтверждает в боте. Сохранить тот же @username снова — продлить ещё на неделю."
                       + (u.admin ? " Администратору — только числовой id." : "") + " Пусто — отвязать.", clear: value.isEmpty ? nil : "Отвязать") { v in
            people.tg = try await API.shared.post("/m/telegram/users/" + u.name.inPath, ["telegram": v.trimmingCharacters(in: .whitespaces)])
            shell.say("Сохранено")
        }
    }

    @ViewBuilder private func right(_ u: Users.One) -> some View {
        VStack(alignment: .leading, spacing: rem(0.5)) {
            Caps("Приватные трекеры")
            if u.kids == true { soft("У детского профиля нет приватных трекеров") } else if u.admin {
                soft("Администратору открыты все" + (people.admins == 1 ? " · единственный администратор" : ""))
            } else {
                if let on = people.lent[u.name] {
                    ToggleRow(name: "Делиться аккаунтами сервера", descr: "Отмеченные ниже работают у него через ваши логины: его скачивания идут на ваш рейтинг",
                              off: "Отмеченные ниже заработают у него через ваши логины, а скачивания пойдут на ваш рейтинг", on: on) {
                        let r: Switched = try await API.shared.post("/m/trackers/lend", ["user": u.name, "on": $0])
                        people.lent[u.name] = r.on
                        await access()
                    }
                }
                chips(true)
            }
            Caps("Публичные")
            if u.admin { soft("Открыты все") } else { chips(false) }
            if !u.admin, u.kids != true { soft("Отмеченные открыты. Неотмеченный приватный он может включить со своим логином, но только для живого поиска") }
        }
        .focusSection()
    }

    private func chips(_ priv: Bool) -> some View {
        Flow(gap: rem(0.5), line: rem(0.5)) {
            ForEach(trackers.filter { $0.private == priv }, id: \.id) { t in
                TabPill(text: (t.allowed ? "✓ " : "") + t.name + (t.allowed && !t.enabled ? " · выкл." : ""), chosen: t.allowed, boxed: true) {
                    shell.run {
                        try await API.shared.send("POST", "/m/trackers/access", body: ["user": name, "id": t.id, "allowed": !t.allowed])
                        await access()
                    }
                }
            }
        }
    }
}

/// What a user watched, the newest first, as their account keeps it.
private struct UserHistory: View {
    var name: String
    @EnvironmentObject private var shell: Shell
    @State private var list: [(String, String)]?
    @State private var error = ""

    var body: some View {
        Box(title: "История: " + name, note: "Что он смотрел — с устройств, где включена синхронизация просмотров (Устройства). Только просмотр.", width: 54) {
            if !error.isEmpty { Text(error).foregroundStyle(Color.bad) } else if let list {
                if list.isEmpty { Text("Пока ничего не смотрел").foregroundStyle(Color.muted) } else {
                    Fit(max: 32) {
                        LazyVStack(spacing: rem(0.35)) {
                            ForEach(Array(list.enumerated()), id: \.offset) { n, x in MoreRow(name: x.0, descr: x.1, start: n == 0) {} }
                        }
                        .padding(rem(0.2))
                    }
                }
            } else { Wait() }
            BoxButton(text: "Закрыть") { shell.close() }
        }
        .task {
            do {
                let j = try JSONSerialization.jsonObject(with: try await API.shared.send("GET", "/api/users/\(name.inPath)/history"), options: .fragmentsAllowed) as? [String: Any]
                let l = (j?["history"] as? [[String: Any]] ?? []).filter { ($0["item"] as? [String: Any])?["title"] is String }.sorted { ($0["at"] as? Double ?? 0) > ($1["at"] as? Double ?? 0) }
                list = l.map(Self.line)
            } catch { self.error = error.localizedDescription }
        }
    }

    private static func line(_ w: [String: Any]) -> (String, String) {
        let i = w["item"] as? [String: Any] ?? [:], s = w["season"] as? Int ?? 0, e = w["episode"] as? Int ?? 0, r = w["release"] as? [String: Any]
        var t = i["title"] as? String ?? ""
        if let y = i["year"], "\(y)" != "", !(y is NSNull) { t += " (\(y))" }
        if s > 0 || e > 0 { t += " S\(max(s, 1))E\(max(e, 1))" }
        if w["done"] as? Bool == true { t += " · досмотрено" }
        let at = w["at"] as? Double ?? 0
        return (t, [at > 0 ? When.time(at / 1000) : "", r.map { "\($0["source"] ?? ""): \($0["title"] ?? "")" } ?? "", w["outside"] as? Bool == true ? "во внешнем плеере" : ""].filter { !$0.isEmpty }.joined(separator: " · "))
    }
}
