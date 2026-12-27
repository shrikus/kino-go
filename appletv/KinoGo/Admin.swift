import SwiftUI

// Settings → Администрирование (client/src/screens/settings.tsx). The users are in Users.swift, the rental in RentAdmin.swift.

struct TgAdmin: Decodable {
    struct Pre: Decodable {
        var user: String
        var username: String
        var expires: Double
        var expired: Bool
    }

    var enabled: Bool
    var token: Bool
    var auto: Bool
    var bot: String
    var error: String
    var requests: [TgPerson]?
    var rejected: [TgPerson]?
    var linked: [TgPerson]?
    var pre: [Pre]?
}

struct Master: Decodable {
    struct Status: Decodable {
        var at: Double?
        var error: String?
    }

    var url: String
    var key: Bool
    var on: Bool
    var status: Status?
}

struct AdminPage: View {
    @EnvironmentObject private var shell: Shell
    @StateObject private var waits = AdminWaits()
    @Environment(\.shown) private var shown

    var body: some View {
        Params {
            ForEach(SettingsPage.admins, id: \.self) { p in
                Param(name: p.title, value: p == .users && waits.requests > 0 ? "заявок: \(waits.requests)" : "", descr: p.hint, alert: p == .users && waits.requests > 0 || p == .sync && waits.master,
                      start: p == .users) { shell.go(.page(p)) }
            }
        }
        .task(id: shown) { if shown { await waits.look() } }
    }
}

/// A page whose data come first: the wait, then the page or the server's word of what is wrong.
struct Loaded<T, Content: View>: View {
    @Binding var value: T?
    var every = 0.0 // seconds
    var load: () async throws -> T
    @ViewBuilder var content: (T) -> Content
    @Environment(\.shown) private var shown
    @State private var error = ""

    var body: some View {
        Group { if let value { content(value) } else if !error.isEmpty { Hint(error, bad: true) } else { Wait() } }
            .task(id: shown) {
                guard shown else { return }
                repeat {
                    do {
                        let v = try await load()
                        if Task.isCancelled { return }
                        value = v
                        error = ""
                    } catch { if !Task.isCancelled { self.error = error.localizedDescription } }
                    if every > 0 { try? await Task.sleep(for: .seconds(every)) }
                } while every > 0 && !Task.isCancelled
            }
    }
}

struct MasterPage: View {
    @EnvironmentObject private var shell: Shell
    @State private var m: Master?

    var body: some View {
        Loaded(value: $m, every: 10) { try await API.shared.get("/m/kinoapi/settings") } content: { m in
            let error = m.status?.error ?? "", at = m.status?.at ?? 0
            Hint("Каталог фильмов и сериалов, рейтинги, раздачи трекеров и дорожки сервер берёт из мастер-базы (api.kinom.net); ключей TMDB, Кинопоиска и других сайтов ему не нужно.")
            Params {
                Param(name: "Состояние", value: !m.on ? "не настроена" : !error.isEmpty ? "ошибка" : at > 0 ? "работает" : "ещё не спрашивал",
                      descr: !m.on ? "Нажмите, чтобы указать адрес мастер-базы и ключ API" : !error.isEmpty ? error : at > 0 ? "Последний ответ " + Self.ago(at) : "", warn: !m.on || !error.isEmpty, start: true) {
                    if m.on { shell.run { self.m = try await API.shared.get("/m/kinoapi/settings") } } else { edit(m) }
                }
                Param(name: "Адрес мастер-базы", value: TrackerAccount.host(m.url).nonempty ?? "нет", descr: "https://api.kinom.net", warn: m.url.isEmpty) { edit(m) }
                Param(name: "Ключ API", value: m.key ? "есть" : "нет", descr: "kino_live_… — создаётся на сайте мастер-базы, в личном кабинете", warn: !m.key) { edit(m) }
            }
        }
    }

    private static func ago(_ t: Double) -> String {
        let s = Date().timeIntervalSince1970 - t
        return s < 90 ? "только что" : s < 5400 ? "\(Int((s / 60).rounded())) мин назад" : "\(Int((s / 3600).rounded())) ч назад"
    }

    private func edit(_ m: Master) { shell.open { MasterWindow(m: m) { self.m = $0 } } }
}

/// The address and the key in one form, saved together; an empty key keeps the one set, a new address needs its own
/// (the server drops the old key with the old address).
private struct MasterWindow: View {
    var m: Master
    var saved: (Master) -> Void
    @EnvironmentObject private var shell: Shell
    @Environment(\.layer) private var layer
    @State private var url: String
    @State private var key = ""
    @State private var error = ""
    @State private var busy = false

    init(m: Master, saved: @escaping (Master) -> Void) {
        self.m = m
        self.saved = saved
        _url = State(initialValue: m.url)
    }

    private var address: String { url.trimmingCharacters(in: .whitespacesAndNewlines) }
    private var same: Bool { address.replacingOccurrences(of: "/+$", with: "", options: .regularExpression) == m.url }

    var body: some View {
        Box(title: "Мастер-база", note: "Адрес мастер-базы и ключ API. Ключ создаётся на её сайте в личном кабинете, для api.kinom.net нужна подписка.", width: 44) {
            label("Адрес мастер-базы")
            Field(text: $url, hint: "https://api.kinom.net", keys: .URL, width: 44, start: true)
            label("Ключ API")
            Field(text: $key, hint: m.key && same ? "задан — пусто, чтобы оставить" : "kino_live_…", secret: true, width: 44)
            if !error.isEmpty { Text(error).foregroundStyle(Color.bad).fixedSize(horizontal: false, vertical: true) }
            BoxButton(text: busy ? "Проверяю…" : "Сохранить", primary: true) { save() }
            if !m.url.isEmpty {
                BoxButton(text: "Отключить") { shell.ask("Отключить мастер-базу?", "Каталог, рейтинги и раздачи из неё пропадут, пока не впишете адрес и ключ снова.", yes: "Отключить") { send(["url": "", "key": ""]) } }
            }
            BoxButton(text: "Отмена") { shell.close(layer) }
        }
        .onChange(of: url) { error = "" }
        .onChange(of: key) { error = "" }
    }

    private func label(_ t: String) -> some View { Text(t).font(.kg(0.92)).foregroundStyle(Color.muted).padding(.leading, rem(0.4)) }

    private func save() {
        let k = key.trimmingCharacters(in: .whitespacesAndNewlines)
        if address.range(of: "^https?://", options: .regularExpression) == nil { return error = "Адрес — https://…" }
        if !m.key || !same, k.isEmpty { return error = "Нужен ключ API" }
        if !k.isEmpty, !k.hasPrefix("kino_live_") { return error = "Ключ API начинается с kino_live_" }
        send(k.isEmpty ? ["url": address] : ["url": address, "key": k])
    }

    private func send(_ b: [String: String]) {
        guard !busy else { return }
        busy = true
        error = ""
        Task {
            do {
                saved(try await API.shared.post("/m/kinoapi/settings", b))
                shell.close(layer)
                shell.say("Сохранено")
            } catch { self.error = error.localizedDescription }
            busy = false
        }
    }
}

struct BotPage: View {
    @EnvironmentObject private var shell: Shell
    @State private var a: TgAdmin?
    @State private var text = ""
    @State private var page = 0

    var body: some View {
        Loaded(value: $a) {
            do { return try await API.shared.get("/m/telegram/admin") } catch let e as APIError where e.status == 404 { throw APIError(message: "Модуль Telegram выключен в конфиге сервера", status: 404) }
        } content: { a in
            Hint("Создайте бота в Telegram у @BotFather командой /newbot и вставьте его токен. Новый человек открывает бота с экрана входа, и вам приходит заявка. Пускать всех сразу: Пользователи → «Вход и доступ».")
            Params(title: "Бот") {
                Param(name: "Вход через Telegram", on: a.enabled, descr: a.token ? "" : "Сначала токен бота", start: true) { if a.token { shell.run("Сохранено") { try await save(["enabled": !a.enabled]) } } }
                Param(name: "Токен бота", value: a.token ? "есть" : "нет", descr: !a.bot.isEmpty ? "Бот @" + a.bot : !a.error.isEmpty ? a.error : a.token ? "Бот ещё не ответил" : "Выдаёт @BotFather: вида 123456789:AA…", warn: !a.token) {
                    shell.type("Токен бота", "", hint: a.token ? "Пусто — убрать бота" : "123456789:AA…", note: "Токен из @BotFather. Хранится только на сервере и сюда не возвращается. Пусто — убрать бота\nОткрыть @BotFather: t.me/BotFather", secret: true, clear: a.token ? "По умолчанию" : nil) {
                        try await save(["token": $0.trimmingCharacters(in: .whitespaces)])
                        shell.say("Сохранено")
                    }
                }
                if !a.error.isEmpty, !a.bot.isEmpty { Hint(a.error, bad: true) }
            }
            linked(a.linked ?? [])
        }
    }

    @ViewBuilder private func linked(_ all: [TgPerson]) -> some View {
        let q = text.trimmingCharacters(in: .whitespaces).lowercased()
        let l = all.filter { q.isEmpty || "\($0.user ?? "")\n\($0.said)\n\($0.id)".lowercased().contains(q) }.sorted { ($0.user ?? "").localizedStandardCompare($1.user ?? "") == .orderedAscending }
        Params(title: "Привязаны" + (all.isEmpty ? "" : " · \(all.count)")) {
            if all.isEmpty { Hint("Никто ещё не привязал Telegram") }
            if all.count > ListPages.per {
                Field(text: Binding { text } set: { text = $0; page = 0 }, hint: "Найти по имени или Telegram", width: 60)
                Hint(ListPages.said(l.count, page))
            }
            ForEach(ListPages.cut(l, page), id: \.id) { p in Param(name: p.user ?? "", value: p.said) {} }
            ListPages(count: l.count, at: $page)
        }
    }

    private func save(_ b: [String: Any]) async throws { a = try await API.shared.post("/m/telegram/admin", b) }
}

/// The pages of a long list (client/src/ui/pager.tsx).
struct ListPages: View {
    static let per = 20
    var count: Int
    @Binding var at: Int

    static func cut<T>(_ l: [T], _ at: Int) -> [T] { Array(l.dropFirst(min(at, max(0, (l.count - 1) / per)) * per).prefix(per)) }

    /// How many, over the list.
    static func said(_ count: Int, _ at: Int) -> String {
        let from = min(at, max(0, (count - 1) / per)) * per
        return count == 0 ? "Никого не нашлось" : count > per ? "\(from + 1)–\(min(from + per, count)) из \(count)" : "Найдено: \(count)"
    }

    var body: some View {
        let last = max(0, (count - 1) / Self.per), p = min(at, last)
        if last > 0 {
            HStack(spacing: rem(0.6)) {
                ForEach((0...last).filter { last < 7 || $0 == 0 || $0 == last || abs($0 - p) <= 1 }, id: \.self) { n in
                    if last >= 7, n == last && p < last - 2 || n == p - 1 && p > 2 { Text("…").foregroundStyle(Color.muted) }
                    TabPill(text: "\(n + 1)", chosen: n == p) { at = n }
                }
            }
            .padding(rem(0.3)).padding(.top, rem(0.6)).focusSection()
        }
    }
}

struct BrandPage: View {
    private struct Conf: Decodable {
        var name: String?
        var logo: String?
    }

    private static let product = "KinoGo"
    @EnvironmentObject private var shell: Shell
    @State private var b: Conf?

    var body: some View {
        Loaded(value: $b) { try await API.shared.get("/m/web/brand") } content: { b in
            let name = (b.name ?? "").nonempty ?? Self.product
            Hint("Так этот сервер называется у всех, кто его открывает: во вкладке браузера, в меню, на экране входа и на иконке «На экран „Домой“». В «О программе» остаётся KinoGo. Логотип выбирается файлом — это делается в браузере на компьютере или телефоне, не с пульта.")
            Params {
                Param(name: "Название", value: name, descr: "Не длиннее 32 знаков. Пусто — " + Self.product, start: true) {
                    shell.type("Название сервера", name == Self.product ? "" : name, hint: Self.product, note: "Как называется этот сервер. Пусто — " + Self.product, clear: name == Self.product ? nil : "По умолчанию") { try await save(["name": $0]) }
                }
                HStack(spacing: rem(0.35)) {
                    Param(name: "Логотип", value: (b.logo ?? "").isEmpty ? "встроенный" : "свой", descr: "Квадратная картинка PNG, JPEG, WebP или GIF, не больше 512 КБ; лучше от 192×192", width: 54.65) { shell.say("Логотип выбирается в браузере на компьютере или телефоне") }
                    Group { if let u = API.shared.image(b.logo, "") { Picture(url: u, mode: .fit).frame(width: rem(3), height: rem(3)).clipShape(RoundedRectangle(cornerRadius: rem(0.8))) } else { Logo(size: 3) } }
                        .frame(width: rem(5)).frame(maxHeight: .infinity).background(Color.surface, in: RoundedRectangle(cornerRadius: rem(0.6)))
                }
                .fixedSize(horizontal: false, vertical: true)
                if !(b.logo ?? "").isEmpty {
                    Param(name: "Вернуть встроенный логотип") { shell.ask("Вернуть встроенный логотип?", "Свой придётся загрузить заново.", yes: "Вернуть") { shell.run { try await save(["logo": ""]) } } }
                }
            }
        }
    }

    private func save(_ body: [String: Any]) async throws {
        let c: Conf = try await API.shared.post("/m/web/brand", body)
        b = c
        Brand.shared.take((c.name ?? "").nonempty ?? Self.product, logo: c.logo ?? "")
        shell.say("Сохранено")
    }
}

struct AnalyticsPage: View {
    private struct Conf: Decodable {
        var google: String?
        var yandex: String?
        var webvisor: Bool?
        var head_html: String?
    }

    @EnvironmentObject private var shell: Shell
    @State private var a: Conf?

    var body: some View {
        Loaded(value: $a) { try await API.shared.get("/m/web/analytics") } content: { a in
            let google = a.google ?? "", yandex = a.yandex ?? "", head = a.head_html ?? ""
            Hint("Счётчики посещений на странице этого сервера — в браузере, на приставках и телевизорах, которые открывают его клиент. Приложение для Apple TV их не выполняет.")
            Params {
                Param(name: "Google Analytics", value: google.nonempty ?? "нет", descr: "Идентификатор потока данных GA4: G-XXXXXXXXXX", start: true) {
                    shell.type("Google Analytics", google, hint: "G-XXXXXXXXXX", note: "Идентификатор потока GA4 вида G-XXXXXXXXXX. Пусто — выключить", clear: google.isEmpty ? nil : "По умолчанию") { try await save(["google": $0]) }
                }
                Param(name: "Яндекс Метрика", value: yandex.nonempty ?? "нет", descr: "Номер счётчика: только цифры") {
                    shell.type("Яндекс Метрика", yandex, hint: "12345678", note: "Номер счётчика, например 12345678. Пусто — выключить", keys: .numberPad, clear: yandex.isEmpty ? nil : "По умолчанию") { try await save(["yandex": $0]) }
                }
                if !yandex.isEmpty {
                    Param(name: "Вебвизор", on: a.webvisor == true, descr: "Запись действий посетителей в Метрике, как видео. Поля ввода, окна настроек и раздел Администрирование скрыты от записи; остальные экраны записываются как есть") {
                        shell.run { try await save(["webvisor": a.webvisor != true]) }
                    }
                }
                Param(name: "Свой код", value: head.isEmpty ? "нет" : "есть", descr: "Любой другой счётчик: код вставляется в <head> страницы как есть. Он выполняется у каждого, кто открывает сервер, и у администраторов тоже — с их правами: вставляйте только код, которому доверяете",
                      warn: !head.isEmpty) {
                    if head.isEmpty { shell.say("Код вставляется в браузере на компьютере") } else {
                        shell.ask("Убрать свой код?", "Он перестанет вставляться в страницу. Вставить снова можно в браузере на компьютере.", yes: "Убрать") { shell.run { try await save(["head_html": ""]) } }
                    }
                }
            }
        }
    }

    private func save(_ b: [String: Any]) async throws {
        a = try await API.shared.post("/m/web/analytics", b)
        shell.say("Сохранено: счётчики появятся при следующем открытии страницы")
    }
}

struct SitesPage: View {
    private struct Probe: Decodable {
        var site: String
        var state: String
        var ms: Int?
    }

    @EnvironmentObject private var shell: Shell
    @EnvironmentObject private var health: Health
    @State private var list: [TrackerAccount]?

    var body: some View {
        Loaded(value: $list) { try await TrackerAccount.all() } content: { list in
            Hint("Если сайт ляжет, KinoGo сам переключится на работающее зеркало; здесь адрес выбирается вручную.")
            Params {
                ForEach(list) { a in
                    let bad = a.enabled && a.healthy != true
                    Param(name: a.name, value: a.host, descr: bad ? "Не отвечает — выберите другой адрес" : "Нажмите, чтобы проверить адреса и выбрать другой", warn: bad, start: a.id == list.first?.id) { choose(a) }
                }
            }
        }
    }

    /// Every known address is asked from the server first (where the searches go from).
    private func choose(_ a: TrackerAccount) {
        shell.say("Проверяю адреса \(a.name)…")
        Task {
            let states: [Probe] = (try? await API.shared.get("/m/trackers/\(a.id)/sites")) ?? []
            func mark(_ m: String) -> String {
                guard let s = states.first(where: { $0.site == m }) else { return "" }
                return s.state == "ok" ? " — ✓ \(s.ms ?? 0) мс" : s.state == "cloudflare" ? " — Cloudflare (проверка «я не робот»)" : " — ✗ не отвечает"
            }
            let site = a.site ?? ""
            var l = a.mirrors ?? []
            if !l.contains(site) { l.insert(site, at: 0) }
            shell.pick(a.name + ": адрес сайта", l.map { ($0, TrackerAccount.host($0) + mark($0)) } + [("?", "Свой адрес…"), ("", "По умолчанию")], site) { v in
                if v == "?" {
                    shell.type(a.name + ": свой адрес", site, hint: "https://kinozal.guru/", keys: .URL, clear: site.isEmpty ? nil : "По умолчанию") { try await apply(a, $0) }
                } else { shell.run { try await apply(a, v) } }
            }
        }
    }

    private func apply(_ a: TrackerAccount, _ site: String) async throws {
        let r: TrackerAccount = try await API.shared.post("/m/trackers/\(a.id)/site", ["site": site])
        list = list?.map { $0.id == r.id ? r : $0 }
        shell.say(a.name + ": " + r.host)
        await health.check()
    }
}

struct WalkPage: View {
    private struct Walk: Decodable {
        struct Sets: Decodable {
            var on: Bool
            var per_hour: Int
            var from: Int
            var to: Int
            var day_gb: Int
            var timeout: Int
            var parallel: Int?
        }

        struct State: Decodable {
            var today: Int
            var bytes: Double
            var done: Int
            var failed: Int
            var rounds: Int
            var last: String?
            var err: String?
        }

        var settings: Sets
        var state: State
    }

    private static let windows = [("2-8", "Ночью, 2–8"), ("0-8", "Ночью, 0–8"), ("22-8", "Вечер и ночь, 22–8"), ("10-18", "Днём, 10–18"), ("0-0", "Круглосуточно")]
    @EnvironmentObject private var shell: Shell
    @State private var w: Walk?

    var body: some View {
        Loaded(value: $w, every: 15) { try await API.shared.get("/m/torrserver/probewalk") } content: { w in
            let s = w.settings, win = "\(s.from)-\(s.to)"
            Params(title: "Обход дорожек — сервер через мой TorrServer") {
                Param(name: "Обход дорожек", on: s.on, descr: "Сервер сам добавляет раздачи публичных трекеров в мой TorrServer, читает их дорожки (озвучки, субтитры) и удаляет — список раздач показывает дорожки до того, как их кто-то откроет. Сначала самые раздаваемые; приватные трекеры не трогаются. На машине с TorrServer нужен ffmpeg",
                      start: true) { save(["on": !s.on]) }
                if s.on {
                    Param(name: "Когда", value: Self.windows.first { $0.0 == win }?.1 ?? (s.from == s.to ? "Круглосуточно" : "\(s.from)–\(s.to)"), descr: "По времени сервера") {
                        shell.pick("Когда обходить", Self.windows, win) { v in
                            let p = v.split(separator: "-").compactMap { Int($0) }
                            save(["from": p[0], "to": p[1]])
                        }
                    }
                    number("Раздач в час", "\(s.per_hour)", "Чем больше, тем выше нагрузка на TorrServer и сеть", [10, 20, 30, 60, 120, 240, 360, 600].map { ($0, "\($0)") }, s.per_hour, "per_hour")
                    number("Одновременно", "\(s.parallel ?? 1)", "Сколько раздач TorrServer читает разом: раздача без пиров не держит остальные", [1, 2, 3, 5, 8, 10].map { ($0, "\($0)") }, s.parallel ?? 1, "parallel", title: "Раздач одновременно")
                    number("Трафик в сутки", s.day_gb > 0 ? "до \(s.day_gb) ГБ" : "без ограничения", "Сколько TorrServer скачает для обхода за сутки (начало файла и его буфер, обычно 10–50 МБ на раздачу); дальше — до завтра",
                           [5, 10, 20, 50, 100, 0].map { ($0, $0 > 0 ? "\($0) ГБ" : "Без ограничения") }, s.day_gb, "day_gb")
                    number("Ждать раздачу", "\(s.timeout) с", "Раздача без пиров дольше этого пропускается и месяц не пробуется", [30, 60, 120, 300].map { ($0, "\($0) с") }, s.timeout, "timeout")
                    now(w.state)
                }
            }
        }
    }

    private func now(_ t: Walk.State) -> some View {
        let gb = t.bytes / Double(1 << 30)
        var l = ["всего прочитано \(t.done), без результата \(t.failed)"]
        if let e = t.err, !e.isEmpty { l.insert(e, at: 0) }
        if let x = t.last, !x.isEmpty { l.append("последняя: " + x) }
        if t.rounds > 0 { l.append("кругов пройдено: \(t.rounds)") }
        return Param(name: "Сейчас", value: "сегодня \(t.today) · " + String(format: gb < 10 ? "%.1f ГБ" : "%.0f ГБ", gb), descr: l.joined(separator: " · "), warn: !(t.err ?? "").isEmpty) {
            shell.run { w = try await API.shared.get("/m/torrserver/probewalk") }
        }
    }

    private func number(_ name: String, _ value: String, _ descr: String, _ options: [(Int, String)], _ v: Int, _ key: String, title: String? = nil) -> some View {
        Param(name: name, value: value, descr: descr) { shell.pick(title ?? name, options, v) { save([key: $0]) } }
    }

    private func save(_ b: [String: Any]) { shell.run { w = try await API.shared.post("/m/torrserver/probewalk", b) } }
}

struct SharedPage: View {
    private struct List: Decodable, Hashable {
        var key: String
        var name: String
        var url: String?
        var epg: String?
    }

    @ObservedObject private var device = Device.shared
    @EnvironmentObject private var shell: Shell
    @State private var shared: [List]?

    var body: some View {
        Loaded(value: $shared) {
            await device.load()
            return try await API.shared.get("/m/iptv/shared")
        } content: { shared in
            let mine = device.playlists, others = shared.filter { x in !mine.contains { $0.id == x.key } }
            Hint("Общий плейлист — у пользователей, с которыми вы делитесь ТВ (Администрирование → Пользователи → «Делиться плейлистами ТВ»); ссылка на подписку им не видна, каналы идут через сервер.")
            if mine.isEmpty {
                Hint("На этом устройстве нет плейлистов: добавьте свой в «Настройки → ТВ».")
                Params { Param(name: "Настройки · ТВ", descr: SettingsPage.television.hint, start: others.isEmpty) { shell.go(.page(.television)) } }
            } else {
                Params(title: "Плейлисты этого устройства") {
                    ForEach(mine) { p in
                        let on = shared.contains { $0.key == p.id }
                        Param(name: p.name, value: on ? "общий" : "только мой", on: on, descr: on ? "Нажмите, чтобы перестать делиться" : "Нажмите, чтобы сделать общим", start: p.id == mine.first?.id) { toggle(p.name, p.url, p.epg, !on) }
                    }
                }
            }
            if !others.isEmpty {
                Params(title: "Общие с других ваших устройств") {
                    ForEach(others, id: \.key) { p in
                        Param(name: p.name, value: "общий", descr: "Нажмите, чтобы перестать делиться", start: mine.isEmpty && p == others.first) { if let u = p.url { toggle(p.name, u, p.epg ?? "", false) } }
                    }
                }
            }
        }
    }

    private func toggle(_ name: String, _ url: String, _ epg: String, _ on: Bool) {
        if on { return share(name, url, epg, true) }
        shell.ask("Перестать делиться «\(name)»?", "Пользователи, с которыми вы делитесь ТВ, потеряют его каналы", yes: "Перестать делиться") { share(name, url, epg, false) }
    }

    private func share(_ name: String, _ url: String, _ epg: String, _ on: Bool) {
        shell.run(on ? "Плейлист общий: его увидят пользователи, с которыми вы делитесь ТВ" : "Плейлист больше не общий") {
            try await API.shared.send("POST", "/m/iptv/shared", body: ["url": url, "epg": epg, "name": name, "on": on])
            shared = try await API.shared.get("/m/iptv/shared")
        }
    }
}

struct StationsPage: View {
    private struct Stations: Decodable {
        struct One: Decodable {}
        var stations: [One]?
    }

    @EnvironmentObject private var shell: Shell
    @State private var count: Int?

    var body: some View {
        Loaded(value: $count) { (try await API.shared.get("/m/radio/stations") as Stations).stations?.count ?? 0 } content: { n in
            Params {
                Param(name: "Станции", value: "\(n)", descr: "Список станций сервера, один на всех пользователей · открыть Радио", start: true) { shell.go(.radio) }
                Param(name: "Загрузить список", descr: "Файл JSON выбирается в браузере на компьютере: Настройки → Администрирование → Радио сервера") { shell.say("Список загружается в браузере на компьютере") }
                if n > 0 {
                    Param(name: "Очистить", descr: "Убрать все станции") {
                        shell.ask("Убрать все станции?", "Список пропадёт у всех пользователей; вернуть — загрузить файл заново", yes: "Убрать") {
                            shell.run("Станции убраны") {
                                try await API.shared.send("DELETE", "/m/radio/stations")
                                count = 0
                            }
                        }
                    }
                }
            }
        }
    }
}

struct TuningPage: View {
    private struct Tunable: Decodable, Hashable {
        var key: String
        var group: String
        var name: String
        var hint: String?
        var kind: String
        var `default`: String
        var config: String?
        var value: String
        var set: Bool

        func said(_ v: String) -> String { kind == "int" ? v : TuningPage.spoken(v) }
    }

    private static let titles = ["Трекеры": "Ожидание трекеров и кеш поиска", "Смотреть": "Ожидание «Смотреть»", "Каталог": "Каталог: ожидание мастер-базы и кеш", "ТВ": "Обновление плейлистов", "Кеш": "Кеш сервера"]
    @EnvironmentObject private var shell: Shell
    @State private var list: [Tunable]?
    @State private var changed = false
    @State private var restarting = false

    var body: some View {
        Loaded(value: $list) { try await API.shared.get("/api/tunables") } content: { list in
            let groups = list.map(\.group).reduce(into: [String]()) { if !$0.contains($1) { $0.append($1) } }
            if !list.isEmpty { Hint("Своё значение ложится поверх конфига и значения по умолчанию. Серверные применяются после перезапуска сервера, ожидания клиента — при следующем открытии страницы.") }
            ForEach(groups, id: \.self) { g in
                Params(title: Self.titles[g] ?? g) {
                    ForEach(list.filter { $0.group == g }, id: \.key) { t in Param(name: t.name, value: t.said(t.value), descr: notes(t), warn: t.set, start: t.key == list.first?.key) { edit(t) } }
                }
            }
            Params(title: "Сервер") {
                Param(name: restarting ? "Перезапускается…" : "Перезапустить сервер", descr: changed ? "Есть изменения: применятся после перезапуска" : "Перечитать конфиг и применить таймауты; идущие поиски прервутся на несколько секунд", alert: changed, start: list.isEmpty) {
                    if !restarting { shell.ask("Перезапустить сервер?", "Сервер остановится и сразу запустится снова: идущие поиски прервутся, просмотр через TorrServer продолжится.", yes: "Перезапустить") { restart() } }
                }
            }
        }
    }

    private func notes(_ t: Tunable) -> String {
        var l = [t.hint ?? "", "по умолчанию " + t.said(t.default)]
        if let c = t.config, !c.isEmpty { l.append("в конфиге " + t.said(c)) }
        if t.set { l.append("задано здесь") }
        return l.filter { !$0.isEmpty }.joined(separator: " · ")
    }

    private func edit(_ t: Tunable) {
        let config = t.config ?? ""
        let value = !t.set ? "" : t.value.hasSuffix("h0m0s") ? String(t.value.dropLast(4)) : t.value.hasSuffix("m0s") ? String(t.value.dropLast(2)) : t.value
        let empty = "; пусто — " + (config.isEmpty ? "по умолчанию (\(t.said(t.default)))" : "как в конфиге (\(t.said(config)))")
        shell.type(t.name, value, hint: t.said(t.value), note: (t.kind == "int" ? "Число" : "Время: 30s, 15m, 6h, 168h (просто число — секунды)") + empty, clear: value.isEmpty ? nil : "По умолчанию") { v in
            try await API.shared.send("POST", "/api/tunables", body: ["key": t.key, "value": v.trimmingCharacters(in: .whitespaces)])
            if !t.key.hasPrefix("client.") { changed = true }
            list = try await API.shared.get("/api/tunables")
        }
    }

    /// The server goes down and its service starts it again: waited for.
    private func restart() {
        restarting = true
        Task {
            defer { restarting = false }
            do { try await API.shared.send("POST", "/api/restart", body: [String: Any]()) } catch { return shell.say(error.localizedDescription) }
            let start = Date()
            try? await Task.sleep(for: .seconds(1.5))
            while (try? await API.shared.send("GET", "/api/health")) == nil {
                if Date().timeIntervalSince(start) > 60 { return shell.say("Сервер не поднялся за минуту") }
                try? await Task.sleep(for: .seconds(1))
            }
            changed = false
            list = (try? await API.shared.get("/api/tunables")) ?? list
            shell.say("Сервер перезапущен")
        }
    }

    /// A Go duration («1h30m0s», «500ms») as read: «7 дн», «2 ч 30 мин», «20 с».
    static func spoken(_ d: String) -> String {
        var n = 0.0
        for m in d.matches(of: /([\d.]+)(ms|h|m|s)/) { n += (Double(m.1) ?? 0) * (["h": 3600, "m": 60, "s": 1, "ms": 0.001][String(m.2)] ?? 0) }
        var left = Int(n.rounded()), l: [String] = []
        for (k, w) in [(86400, "дн"), (3600, "ч"), (60, "мин"), (1, "с")] where left >= k {
            l.append("\(left / k) \(w)")
            left %= k
        }
        return l.prefix(2).joined(separator: " ").nonempty ?? "0 с"
    }
}
