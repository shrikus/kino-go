import SwiftUI

// Settings → TorrServer (client/src/screens/settings.tsx) and the rented one (rent.tsx MyRent).

/// The user's TorrServer as the server keeps it.
struct TsSettings: Decodable {
    var url: String?
    var default_url: String?
    var public_url: String?
    var default_public_url: String?
    var backup_url: String?
    var backup_public_url: String?
    var away: Bool?
    var backup_user: String?
    var backup_has_password: Bool?
    var user: String?
    var has_password: Bool?
    var save_db: Bool?
    var rented: String?
    var rented_trial: Bool?
    var rented_until: Double?
}

struct TorrServerPage: View {
    private static let mb = 1 << 20
    private static let numbers: [(String, String, String, [(Int, String)])] = [
        ("CacheSize", "Размер кеша", "Сколько видео TorrServer держит в памяти", [64, 128, 256, 512, 1024, 2048].map { ($0 * mb, $0 >= 1024 ? "\($0 / 1024) ГБ" : "\($0) МБ") }),
        ("PreloadCache", "Предзагрузка", "Какая часть кеша заполняется до старта", [0, 10, 25, 50, 75, 95].map { ($0, "\($0)%") }),
        ("ReaderReadAHead", "Упреждающее чтение", "Какая часть кеша читается впереди просмотра", [50, 70, 85, 95].map { ($0, "\($0)%") }),
        ("ConnectionsLimit", "Соединений на раздачу", "", [15, 25, 50, 100, 200].map { ($0, "\($0)") }),
        ("TorrentDisconnectTimeout", "Держать раздачу после остановки", "", [10, 30, 60, 120, 300].map { ($0, $0 < 60 ? "\($0) с" : "\($0 / 60) мин") }),
        ("DownloadRateLimit", "Ограничение загрузки", "", [0, 2500, 5000, 10000, 25000].map { ($0, $0 > 0 ? "\($0 / 125) Мбит/с" : "Без ограничения") }),
        ("UploadRateLimit", "Ограничение раздачи", "", [0, 250, 625, 1250, 2500].map { ($0, $0 > 0 ? "\($0 / 125) Мбит/с" : "Без ограничения") }),
    ]
    @ObservedObject private var device = Device.shared
    @EnvironmentObject private var app: AppState
    @EnvironmentObject private var shell: Shell
    @EnvironmentObject private var health: Health
    @State private var ts: TsSettings?
    @State private var trouble = ""
    @State private var seen: TorrServer.Seen?
    @State private var second: TorrServer.Seen?
    @State private var asked = false // the backup one was
    @State private var sets: [String: Any]?
    @State private var speed: Double?
    @State private var measured = ""
    @State private var finding = false
    @State private var more = false // «Дополнительно» unfolded

    private var own: [String: Any] { device.settings["device_ts"] as? [String: Any] ?? [:] }
    /// A guest has no settings on the server: their TorrServer is this device's, in the same lines as everybody's.
    private var guest: Bool { app.auth?.user?.guest == true }
    private var ownURL: String { own["url"] as? String ?? "" }

    private enum Via { case device, rent, mine, none }

    /// Through what the films go here.
    private var via: Via { !ownURL.isEmpty ? .device : !(ts?.rented ?? "").isEmpty ? .rent : !(ts?.url ?? "").isEmpty ? .mine : .none }
    private var name: String {
        switch via {
        case .device: (guest ? "ваш TorrServer, " : "TorrServer только этого устройства, ") + Self.plain(ownURL)
        case .rent: "арендованный сервер «\(ts?.rented ?? "")»"
        case .mine: "ваш TorrServer, " + Self.plain(ts?.url ?? "")
        case .none: ""
        }
    }

    private var failed: Bool { !(seen?.error ?? "").isEmpty }
    private var locked: Bool { failed && (seen?.error ?? "").contains("логин") } // it asks for a login: those lines come up
    static var host: String { let b = API.shared.base; return (b.host ?? "") + (b.port.map { ":\($0)" } ?? "") }
    static func plain(_ u: String) -> String { u.replacingOccurrences(of: "^https?://", with: "", options: .regularExpression) }

    /// In plain words for somebody who never heard of it: does it work and through what, then the two ways to have one —
    /// the rented and one's own; all the rest is folded in «Дополнительно» (as the web client's page).
    var body: some View {
        if ts == nil && trouble.isEmpty && !guest { Wait() } else {
            now
            if !ownURL.isEmpty { here }
            if guest { if ownURL.isEmpty { mine(TsSettings()) } } else if let ts {
                let has = !(ts.url ?? "").isEmpty
                // moved, not made anew, when the rented one is switched: the focus stays on its line
                ForEach(has && via != .rent ? [false, true] : [true, false], id: \.self) { rented in
                    if rented { rent } else if has || via != .rent { mine(ts) }
                }
            } else { Hint(trouble, bad: true) }
            Params(title: "Остальное") {
                Param(name: "Дополнительно", value: more ? "Свернуть" : "Показать", descr: "Для тех, кто разбирается. Если всё работает, сюда можно не заходить") { more.toggle() }
            }
            if more {
                if let ts {
                    details(ts)
                    backup(ts)
                }
                if !guest || !ownURL.isEmpty { another }
                tuning
            }
        }
        Color.clear.frame(height: 1).task { await reload() }
    }

    private var rent: some View { MyRent(onDevice: !ownURL.isEmpty, address: { if let ts { address(ts) } }) { await reload() } }

    @ViewBuilder private var now: some View {
        Params {
            if via == .none {
                Param(name: "Пока не подключён", value: "Выбрать", descr: "TorrServer — программа, которая превращает раздачу в видео: без неё фильмы не идут. Подключается один раз. Нажмите — поможем выбрать", warn: true, alert: true, start: true) {
                    shell.start(address: { if guest { ownAddress() } else if let ts { address(ts) } }, closed: { Task { await reload() } })
                }
            } else if let seen {
                if failed {
                    Param(name: "TorrServer не отвечает", value: "Проверить ещё раз",
                          descr: (locked ? "Он просит логин и пароль: впишите их ниже. " : via == .rent ? "Проверьте интернет на этой Apple TV или подождите немного. " : "Проверьте, включено ли устройство, на котором он стоит. ")
                              + "Сейчас выбран \(name). Причина: \(seen.error)", warn: true, alert: true, start: true) { again() }
                } else {
                    Param(name: "Всё работает, можно смотреть", value: "Подключено",
                          descr: seen.backup ? "Основной не отвечает, поэтому фильмы пока идут через запасной, " + Self.plain(ts?.backup_url ?? "") : "Фильмы идут через " + name, tone: .good, start: true) { again() }
                }
            } else { Param(name: "Проверяю…", descr: "Фильмы идут через " + name, start: true) {} }
            if sets?["ResponsiveMode"] as? Bool == true, via != .rent {
                Param(name: "Видео может ломаться после перемотки", value: "Исправить", descr: "В TorrServer включён быстрый режим чтения: он отдаёт ещё не скачанные куски пустыми. Нажмите, чтобы выключить", warn: true, alert: true) { put("ResponsiveMode", false) }
            }
            if via != .none, !failed {
                Param(name: "Проверить скорость", descr: measured.isEmpty ? "Хватит ли её для 4K на этом устройстве. Займёт несколько секунд" : measured, speed: speed) { measure() }
            }
        }
    }

    private func again() { Task { await look() } }

    // MARK: the user's

    @ViewBuilder private func mine(_ ts: TsSettings) -> some View {
        let url = ts.url ?? ""
        Params(title: url.isEmpty ? "Свой TorrServer — бесплатно" : "Свой TorrServer") {
            if url.isEmpty {
                find
                Param(name: "Ввести адрес вручную", descr: "Если вы его знаете: например, 192.168.1.5:8090") { if guest { ownAddress() } else { address(ts) } }
                guide
            } else {
                Param(name: "Адрес", value: Self.plain(url), descr: via == .rent ? "Сейчас вместо него — арендованный" : "Работает на всех ваших устройствах. Нажмите, чтобы изменить") { address(ts) }
                if locked, via == .mine { login(ts) }
            }
        }
    }

    private func address(_ ts: TsSettings) {
        let d = ts.default_url ?? ""
        shell.type("Адрес TorrServer", ts.url ?? "", hint: "192.168.1.5:8090", note: d.isEmpty ? "Например, 192.168.1.5:8090. Его показывает сам TorrServer" : "Пусто — по умолчанию (\(d))", keys: .URL,
                   clear: Self.clear(ts.url, d)) {
            try await save(["url": await TorrServer.shared.scheme($0)])
        }
    }

    /// The button that empties a line, where there is something to empty.
    private static func clear(_ value: String?, _ none: String? = nil) -> String? { (value ?? "").isEmpty ? nil : (none ?? "").isEmpty ? "Очистить" : "По умолчанию" }

    @ViewBuilder private func login(_ ts: TsSettings) -> some View {
        Param(name: "Логин", value: (ts.user ?? "").nonempty ?? "Нет", descr: "Нужен, только если вы сами закрыли свой TorrServer паролем") {
            shell.type("Логин TorrServer", ts.user ?? "", note: "Пусто — без пароля", clear: Self.clear(ts.user)) { try await save(["user": $0]) }
        }
        if !(ts.user ?? "").isEmpty {
            Param(name: "Пароль", value: ts.has_password == true ? "••••••" : "Нет") { shell.type("Пароль TorrServer", "", hint: "Новый пароль", secret: true, clear: "Очистить") { try await save(["password": $0]) } }
        }
    }

    private var guide: some View {
        Param(name: "Как поставить TorrServer", value: Self.host + "/apps", descr: "Откройте этот адрес на телефоне или компьютере: там всё по шагам") {
            shell.open { Shown(title: "Как поставить TorrServer", note: "На приставку, компьютер или NAS — по шагам", lines: [("Наведите камеру телефона или откройте адрес", Self.host + "/apps")], code: API.shared.base.absoluteString + "/apps") }
        }
    }

    private var find: some View {
        Param(name: "Найти автоматически", value: finding ? "Ищу…" : "", descr: "Если TorrServer уже стоит дома — найдём его сами") { search() }
    }

    // MARK: folded

    @ViewBuilder private func details(_ ts: TsSettings) -> some View {
        let url = ts.url ?? ""
        if url.isEmpty, via == .rent { mine(ts) }
        Params(title: url.isEmpty ? "" : "Свой TorrServer") {
            if !url.isEmpty {
                if !(locked && via == .mine) { login(ts) }
                if ts.away != true || !(ts.public_url ?? "").isEmpty || !(ts.default_public_url ?? "").isEmpty {
                    Param(name: "Адрес вне дома", value: (ts.public_url ?? "").nonempty ?? (ts.default_public_url ?? "").nonempty ?? "Нет", descr: "Чтобы смотреть не из домашней сети. Пусто — везде один адрес") {
                        shell.type("Адрес TorrServer вне дома", ts.public_url ?? "", hint: "https://torr.example.com", note: (ts.default_public_url ?? "").nonempty.map { "Пусто — по умолчанию (\($0))" } ?? "", keys: .URL,
                                   clear: Self.clear(ts.public_url, ts.default_public_url)) { try await save(["public_url": $0]) }
                    }
                }
                Param(name: "Хранить раздачи в списке TorrServer", on: ts.save_db == true, descr: "Иначе раздача уходит из TorrServer после просмотра") { shell.run { try await save(["save_db": ts.save_db != true]) } }
                guide
            }
            ToAdmin(page: .walk, descr: "Сервер сам читает дорожки раздач через мой TorrServer")
        }
    }

    @ViewBuilder private func backup(_ ts: TsSettings) -> some View {
        let url = ts.backup_url ?? ""
        Params(title: "Запасной — если основной не отвечает") {
            Param(name: "Адрес", value: url.isEmpty ? "Нет" : Self.plain(url),
                  descr: url.isEmpty ? "Другой компьютер или сервер у друзей: включится сам"
                      : (!asked ? "Проверяю…" : second?.words ?? "Не проверить отсюда") + (seen?.backup == true ? " · сейчас вместо основного" : ""),
                  warn: !url.isEmpty && !(second?.error ?? "").isEmpty) {
                shell.type("Запасной TorrServer", url, hint: "192.168.1.6:8090", note: "Пусто — без запасного", keys: .URL, clear: Self.clear(url)) { try await save(["backup_url": await TorrServer.shared.scheme($0)]) }
            }
            if !url.isEmpty {
                Param(name: "Логин", value: (ts.backup_user ?? "").nonempty ?? "Нет", descr: "Нужен, только если он закрыт паролем") {
                    shell.type("Логин запасного TorrServer", ts.backup_user ?? "", note: "Пусто — без пароля", clear: Self.clear(ts.backup_user)) { try await save(["backup_user": $0]) }
                }
                if !(ts.backup_user ?? "").isEmpty {
                    Param(name: "Пароль", value: ts.backup_has_password == true ? "••••••" : "Нет") { shell.type("Пароль запасного TorrServer", "", hint: "Новый пароль", secret: true, clear: "Очистить") { try await save(["backup_password": $0]) } }
                }
                if ts.away != true || !(ts.backup_public_url ?? "").isEmpty {
                    Param(name: "Адрес вне дома", value: (ts.backup_public_url ?? "").nonempty ?? "Нет", descr: "Пусто — везде один адрес") {
                        shell.type("Запасной TorrServer вне дома", ts.backup_public_url ?? "", hint: "https://torr2.example.com", keys: .URL, clear: Self.clear(ts.backup_public_url)) { try await save(["backup_public_url": $0]) }
                    }
                }
            }
        }
    }

    // MARK: this device's

    private func ownAddress() {
        shell.type(guest ? "Адрес TorrServer" : "TorrServer этого устройства", ownURL, hint: "192.168.1.5:8090", note: guest ? "Например, 192.168.1.5:8090. Его показывает сам TorrServer" : "Как его видит эта Apple TV. Пусто — общий для всех устройств", keys: .URL, clear: Self.clear(ownURL)) { try await setOwn(["url": await TorrServer.shared.scheme($0)]) }
    }

    @ViewBuilder private var ownLogin: some View {
        Param(name: "Логин", value: (own["user"] as? String ?? "").nonempty ?? "Нет", descr: "Нужен, только если этот TorrServer закрыт паролем") {
            shell.type("Логин TorrServer", own["user"] as? String ?? "", note: "Пусто — без пароля", clear: Self.clear(own["user"] as? String)) { try await setOwn(["user": $0]) }
        }
        Param(name: "Пароль", value: (own["password"] as? String ?? "").isEmpty ? "Нет" : "••••••") { shell.type("Пароль TorrServer", "", hint: "Новый пароль", secret: true, clear: "Очистить") { try await setOwn(["password": $0]) } }
    }

    private var here: some View {
        Params(title: guest ? "Свой TorrServer" : "Только на этом устройстве") {
            Param(name: "Адрес", value: Self.plain(ownURL), descr: guest ? "Запомнен на этой Apple TV. Нажмите, чтобы изменить" : "На других ваших устройствах — общий") { ownAddress() }
            if locked { ownLogin }
            if !guest {
                Param(name: "Вернуть общий", descr: "Смотреть здесь так же, как на остальных ваших устройствах") {
                    shell.ask("Забыть TorrServer этого устройства и вернуться к общему?", yes: "Вернуть") { shell.run("Теперь общий TorrServer") { try await setOwn(["url": ""]) } }
                }
            }
        }
    }

    private var another: some View {
        Params(title: guest ? "Свой TorrServer" : "Другой TorrServer только на этом устройстве") {
            if ownURL.isEmpty {
                Param(name: "Адрес", value: "Нет", descr: "Нужен редко: например, для приставки в другом доме") { ownAddress() }
                if !(ts?.url ?? "").isEmpty { find }
            } else {
                if !locked { ownLogin }
                Param(name: "Адрес для плееров", value: (own["player"] as? String ?? "").nonempty ?? "Тот же", descr: "Если Infuse видит TorrServer по другому адресу, чем KinoGo") {
                    shell.type("Адрес для плееров", own["player"] as? String ?? "", hint: "192.168.1.5:8090", note: "Пусто — тот же", keys: .URL, clear: Self.clear(own["player"] as? String)) { try await setOwn(["player": await TorrServer.shared.scheme($0)]) }
                }
                find
            }
        }
    }

    /// Another server gets neither the old one's login nor its address for players.
    private func setOwn(_ patch: [String: String]) async throws {
        var t = ["url": "", "user": "", "password": "", "player": ""]
        for (k, v) in own { if let s = v as? String { t[k] = s } }
        let was = URL(string: t["url"] ?? "")
        t.merge(patch) { _, b in b }
        let now = URL(string: t["url"] ?? "")
        if was?.host != nil, was?.host != now?.host || was?.port != now?.port || was?.scheme != now?.scheme { for k in ["user", "password", "player"] where patch[k] == nil { t[k] = "" } }
        try await device.set("device_ts", (t["url"] ?? "").isEmpty ? nil : t)
        speed = nil
        measured = ""
        await reload()
    }

    private func search() {
        guard !finding else { return }
        finding = true
        Task {
            let l = await TorrServer.shared.scan()
            finding = false
            if l.isEmpty { return shell.say("TorrServer в сети не найден") }
            shell.pick(l.count == 1 ? "Найден TorrServer — взять его?" : "Найдено \(l.count) — какой взять?", l.map { ($0, $0.url + " · " + ($0.version.isEmpty ? "с паролем" : $0.version)) }, l.first { $0.url == ownURL }) { f in
                shell.run {
                    // none yet: the one found becomes the user's on all their devices
                    if let ts, (ts.url ?? "").isEmpty, (ts.rented ?? "").isEmpty, ownURL.isEmpty {
                        try await save(["url": f.url])
                        return shell.say(f.version.isEmpty ? "Подключили. Он просит логин и пароль: впишите их ниже" : "Готово, можно смотреть")
                    }
                    try await setOwn(["url": f.url])
                    if f.version.isEmpty { shell.type("Логин TorrServer", "", note: "TorrServer просит логин и пароль") { try await setOwn(["user": $0]) } }
                }
            }
        }
    }

    private func measure() {
        measured = "Меряю…"
        speed = nil
        Task {
            do {
                let v = try await TorrServer.shared.speed()
                speed = v
                measured = "Это устройство ↔ TorrServer: \(Int(v.rounded())) Мбит/с"
            } catch { measured = "Это устройство ↔ TorrServer: " + error.localizedDescription }
        }
    }

    // MARK: its own settings

    @ViewBuilder private var tuning: some View {
        Params(title: "Настройки самого TorrServer") {
            if ownURL.isEmpty, !(ts?.rented ?? "").isEmpty { Hint("Настройки арендованного TorrServer задаёт администратор") } else if let sets {
                let fast = sets["ResponsiveMode"] as? Bool == true
                if !fast { // on: said at the top, with the way out
                    Param(name: "Быстрый режим чтения", on: false, descr: "Отдаёт данные, не дожидаясь докачки кусков: недокачанное приходит нулями, и видео после перемотки ломается. KinoGo выключает его сам один раз; включите, только если знаете зачем") { put("ResponsiveMode", true) }
                }
                ForEach(Self.numbers, id: \.0) { key, name, descr, options in
                    let v = sets[key] as? Int ?? 0
                    Param(name: name, value: options.first { $0.0 == v }?.1 ?? (key == "CacheSize" ? "\(v / Self.mb) МБ" : "\(v)"), descr: descr) { shell.pick(name, options, v) { put(key, $0) } }
                }
                ForEach([("DisableUpload", "Не раздавать", "Только качать (некоторые трекеры за это режут скорость)"), ("RemoveCacheOnDrop", "Чистить кеш при удалении раздачи", "")], id: \.0) { key, name, descr in
                    let v = sets[key] as? Bool == true
                    Param(name: name, on: v, descr: descr) { put(key, !v) }
                }
            } else { Hint(via == .none ? "Появятся, когда TorrServer будет подключён" : failed ? "Недоступны: TorrServer не отвечает отсюда" : "Читаю настройки…") }
        }
    }

    private func put(_ key: String, _ v: Any) {
        let was = sets
        sets?[key] = v // at once: TorrServer takes seconds over a write
        Task { do { sets = try await TorrServer.shared.change([key: v]) } catch {
            sets = was
            shell.say(error.localizedDescription)
        } }
    }

    private func save(_ body: [String: Any]) async throws {
        ts = try await API.shared.post("/m/torrserver/settings", body)
        await look()
    }

    private func reload() async {
        if !guest { do { ts = try await API.shared.get("/m/torrserver/settings") } catch { trouble = error.localizedDescription } }
        await look()
    }

    private func look() async {
        TorrServer.shared.reset()
        seen = nil
        asked = false
        let s = await TorrServer.shared.look()
        seen = s
        sets = s.error.isEmpty ? try? await TorrServer.shared.sets() : nil
        second = (ts?.backup_url ?? "").isEmpty ? nil : await TorrServer.shared.lookBackup()
        asked = true
        await health.check()
    }
}

extension String {
    var nonempty: String? { isEmpty ? nil : self }
    var inPath: String { addingPercentEncoding(withAllowedCharacters: .plain) ?? self }
}

// MARK: the rented one

struct RentPlan: Decodable, Hashable {
    var days: Int
    var stars: Int
    var roubles: Int?
}

struct RentMe: Decodable {
    struct Machine: Decodable, Hashable {
        var id: Int
        var name: String
        var up: Bool
        var url: String?
    }

    struct Sale: Decodable {
        var plans: [RentPlan]
        var try_days: Int?
        var rub: Double
        var full: String?
    }

    var active: Bool
    var trial: Bool?
    var until: Double?
    var streams: Int?
    var ips: Int?
    var use: Bool?
    var servers: [Machine]?
    var server: Int?
    var auto: Bool?
    var url: String?
    var login: String?
    var password: String?
    var card_soon: Bool?
    var card: Bool?
    var stars_off: Bool?
    var sale: Sale?
}

enum Rent {
    static func count(_ n: Int, _ one: String, _ few: String, _ many: String) -> String { "\(n) " + Say.plural(n, one, few, many) }
    static func days(_ n: Int) -> String { count(n, "день", "дня", "дней") }

    /// A plan's days as words, as the server names them.
    static func period(_ n: Int) -> String {
        n % 365 == 0 ? count(n / 365, "год", "года", "лет") : n >= 28 && n < 365 && n % 30 <= n / 30 ? count(n / 30, "месяц", "месяца", "месяцев") : days(n)
    }

    static func price(_ p: RentPlan, _ rub: Double) -> String { "\(p.stars) ⭐" + (rub > 0 ? " (около \(Int((Double(p.stars) * rub / 10).rounded()) * 10) ₽)" : "") }

    static func lasts(_ until: Double, _ trial: Bool?) -> String {
        trial == true ? "Тест до " + When.day(until) : "До \(When.day(until)) (\(days(When.left(until))))" + (When.left(until) <= 3 ? ", скоро закончится" : "")
    }

    static func tone(_ until: Double, _ trial: Bool?) -> Color { When.left(until) > (trial == true ? 0 : 3) ? .good : .bad }
    static func speed(_ mbps: Double) -> String { mbps >= 1000 ? String(format: "%.1f Гбит/с", mbps / 1000).replacingOccurrences(of: ".", with: ",") : "\(Int(mbps.rounded())) Мбит/с" }
}

private struct MyRent: View {
    var onDevice: Bool
    var address: () -> Void
    var changed: () async -> Void
    @EnvironmentObject private var shell: Shell
    @State private var me: RentMe?
    @State private var apps = false // what other programs need, unfolded

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            if let me, me.until != nil || me.sale != nil {
                Params(title: me.active || me.until != nil ? "Арендованный TorrServer" : "Аренда TorrServer") { if me.active { mine(me) } else { offer(me) } }
            }
            // a view of its own: a modifier of an empty group is never run
            Color.clear.frame(height: 0).task { me = try? await API.shared.get("/m/rent/me") }
        }
    }

    @ViewBuilder private func offer(_ me: RentMe) -> some View {
        Hint(me.until.map { "Аренда закончилась \(When.day($0))." + (me.sale == nil ? " Продлить её может администратор" : "") }
            ?? "Нет своего TorrServer? Смотрите через наш: ставить и настраивать ничего не нужно, он включится на всех ваших устройствах.")
        if let s = me.sale, let d = s.try_days, d > 0, (s.full ?? "").isEmpty { Param(name: "Попробовать бесплатно", value: Rent.days(d), descr: "Один раз, без оплаты") {
            shell.start(address: address, closed: { Task {
                self.me = try? await API.shared.get("/m/rent/me")
                await changed()
            } })
        } }
        buy(me)
    }

    @ViewBuilder private func buy(_ me: RentMe) -> some View {
        if let s = me.sale {
            let noStars = me.stars_off == true, card = me.card == true
            if let f = s.full, !f.isEmpty { Hint(f) } else if noStars && !card { Hint("Оплата временно не работает, попробуйте позже.") } else if let first = s.plans.first {
                Param(name: me.active ? "Продлить" : "Купить", value: "от " + cost(first, me),
                      descr: (noStars ? "По СБП или криптовалютой" : card ? "По СБП, криптовалютой или звёздами Telegram" : me.card_soon == true ? "Звёздами Telegram, скоро — по СБП и криптовалютой" : "Звёздами Telegram")
                          + (me.active ? ". Дни прибавятся к оставшимся" : ". Заработает сразу после оплаты")) {
                    shell.pick(me.active ? "На сколько продлить" : "На сколько", s.plans.map { ($0, Rent.period($0.days) + " — " + cost($0, me)) },
                               note: card ? "Способ оплаты — на следующем шаге: СБП" + (noStars ? " или криптовалюта. Звёзды Telegram временно не принимаются" : ", криптовалюта или звёзды Telegram") : "") { ways($0, me) }
                }
            }
            Param(name: "Описание, соглашение и поддержка", value: TorrServerPage.host + "/rent", descr: "Что входит, условия возврата, политика конфиденциальности. Откройте этот адрес на телефоне или компьютере") {
                shell.open { Shown(title: "Описание, соглашение и поддержка", lines: [("Наведите камеру телефона или откройте адрес", TorrServerPage.host + "/rent")], code: API.shared.base.absoluteString + "/rent") }
            }
        }
    }

    private func cost(_ p: RentPlan, _ me: RentMe) -> String {
        guard let r = p.roubles, r > 0 else { return Rent.price(p, me.sale?.rub ?? 0) }
        return me.stars_off == true ? "\(r) ₽" : me.card_soon == true ? "\(r) ₽ или \(p.stars) ⭐" : Rent.price(p, me.sale?.rub ?? 0)
    }

    private func ways(_ p: RentPlan, _ me: RentMe) {
        func pay(_ by: String?) {
            shell.open {
                PayWindow(plan: p, rub: me.card_soon == true && (p.roubles ?? 0) > 0 ? 0 : me.sale?.rub ?? 0, by: by) {
                    shell.say("Оплачено, спасибо")
                    self.me = try? await API.shared.get("/m/rent/me")
                    await changed()
                }
            }
        }
        guard me.card_soon == true, let r = p.roubles, r > 0 else { return pay(nil) }
        shell.open {
            Box(title: "TorrServer на \(Rent.period(p.days)) — \(r) ₽", note: "Выберите способ оплаты. Доступ включится сам сразу после неё.", width: 38) {
                ForEach([("sbp", "СБП", "Оплатить по СБП — \(r) ₽"), ("crypto", "Криптовалюта", "Криптовалютой — \(r) ₽")], id: \.0) { by, name, text in
                    BoxButton(text: text, start: by == "sbp", primary: true) {
                        guard me.card == true else { return shell.say("Оплата временно недоступна. \(name): этот способ скоро заработает. Деньги не списаны, сейчас можно оплатить звёздами Telegram.") }
                        shell.close()
                        pay(by)
                    }
                }
                if me.stars_off != true { BoxButton(text: "Звёздами Telegram — \(p.stars) ⭐") {
                    shell.close()
                    pay(nil)
                } }
                BoxButton(text: "Закрыть") { shell.close() }
            }
        }
    }

    @ViewBuilder private func mine(_ me: RentMe) -> some View {
        let servers = me.servers ?? [], on = servers.first { $0.id == me.server }
        Param(name: "Смотреть через него", on: me.use == true,
              descr: " · видео одновременно: \(me.streams ?? 1), из разных мест: \(me.ips ?? 1)" + (onDevice ? " · на этом устройстве задан свой TorrServer, он важнее" : ""),
              lead: (Rent.lasts(me.until ?? 0, me.trial), Rent.tone(me.until ?? 0, me.trial))) {
            save(["use": me.use != true], me.use == true ? "Арендованный выключен" : "Теперь арендованный TorrServer")
        }
        buy(me)
        if servers.count > 1 {
            Param(name: "Сервер", value: (on?.name ?? "—") + (me.auto == true ? " (выбран сам)" : ""), descr: "Если выбранный не отвечает, берётся другой") { shell.open { ServerPick(me: me) { save(["server": $0], "Сервер выбран") } } }
        }
        if let url = me.url, let login = me.login, let password = me.password, !url.isEmpty, !password.isEmpty {
            let link = (url.hasSuffix("/") ? String(url.dropLast()) : url) + "/" + password
            Param(name: "Смотреть в другой программе", value: apps ? "Свернуть" : "Показать", descr: "Адрес, логин и пароль для TorrServe и других. В самом KinoGo ничего вводить не нужно") { apps.toggle() }
            if apps {
            Param(name: "Адрес для TorrServe", value: "Показать", descr: "Введите его в приложении вместо адреса сервера, логин и пароль оставьте пустыми. Никому не показывайте: внутри ваш ключ") {
                shell.open { Shown(title: "Адрес для TorrServe", note: "Никому не показывайте: внутри ваш ключ", lines: [("", link)], code: link) }
            }
            Param(name: "Адрес, логин и пароль отдельно", value: "Показать", descr: "Для программ, которые спрашивают их по одному") { shell.open { Shown(title: "Адрес, логин и пароль", lines: [("Адрес", url), ("Логин", login), ("Пароль", password)]) } }
            Param(name: "Сменить адрес и пароль", descr: "Если их узнал кто-то ещё. Прежние перестанут работать: в TorrServe введите новый адрес, KinoGo возьмёт его сам") {
                shell.ask("Сменить адрес и пароль арендованного TorrServer?", "Идущий сейчас просмотр прервётся", yes: "Сменить") { save(["new_password": true], "Адрес новый: заработает в течение минуты") }
            }
            }
        }
    }

    private func save(_ body: [String: Any], _ done: String) {
        shell.run(done) {
            me = try await API.shared.post("/m/rent/me", body)
            await changed()
        }
    }
}

/// A plan's invoice: the code for the phone; it waits until it is paid.
private struct PayWindow: View {
    struct Order: Decodable {
        var id: String
        var url: String
        var stars: Int?
        var roubles: Int?
    }

    var plan: RentPlan
    var rub: Double
    var by: String?
    var paid: () async -> Void
    @EnvironmentObject private var shell: Shell
    @Environment(\.layer) private var layer
    @State private var order: Order?
    @State private var error = ""

    var body: some View {
        Box(title: "TorrServer на " + Rent.period(plan.days), width: 50) {
            if !error.isEmpty { Text(error).foregroundStyle(Color.bad).fixedSize(horizontal: false, vertical: true) } else if let o = order {
                HStack(alignment: .top, spacing: rem(1.6)) {
                    Code(text: o.url)
                    VStack(alignment: .leading, spacing: rem(0.7)) {
                        Text(by == nil ? Rent.price(RentPlan(days: plan.days, stars: o.stars ?? 0), rub) : "\(o.roubles ?? 0) ₽").font(.kg(1.4, 800))
                        if by == nil { soft("Наведите камеру телефона на QR-код и оплатите в Telegram звёздами. Если звёзд не хватает, Telegram предложит их купить.") } else {
                            soft("Наведите на QR-код обычную камеру телефона: откроется страница оплаты." + (by == "sbp" ? " На ней выберите свой банк или отсканируйте код СБП." : " На ней будут сумма и адрес для перевода."))
                            if by == "sbp" { Text("Этот код — не для сканера в приложении банка: код СБП будет на странице оплаты.").font(.kg(1, 700)).fixedSize(horizontal: false, vertical: true) }
                        }
                        soft("После оплаты всё включится само. \(by == nil ? "Счёт действует час" : "Счёт действует полчаса"), подписка сама не продлевается.")
                        soft("Оплачивая, вы принимаете пользовательское соглашение: \(TorrServerPage.host)/rent/terms.")
                    }
                }
            } else { Wait() }
            BoxButton(text: "Закрыть", start: true) { shell.close(layer) }
        }
        .task { await wait() }
    }

    private func soft(_ t: String) -> some View { Text(t).foregroundStyle(Color.muted).fixedSize(horizontal: false, vertical: true) }

    private func wait() async {
        struct State: Decodable { var paid: Bool }
        do {
            var b: [String: Any] = ["days": plan.days]
            b["by"] = by
            let o: Order = try await API.shared.post("/m/rent/orders", b)
            order = o
            while !Task.isCancelled {
                try await Task.sleep(for: .seconds(3))
                if let s: State = try? await API.shared.get("/m/rent/orders/" + (o.id.addingPercentEncoding(withAllowedCharacters: .plain) ?? o.id)), s.paid {
                    shell.close(layer)
                    let then = paid
                    Task { await then() } // this window's own task ends with it
                    return
                }
            }
        } catch { if !Task.isCancelled { self.error = error.localizedDescription } }
    }
}

/// Which rented server to watch through; each one's speed is measured from here.
private struct ServerPick: View {
    var me: RentMe
    var choose: (Int) -> Void
    @EnvironmentObject private var shell: Shell
    @State private var got: [Int: Double] = [:]
    @State private var why: [Int: String] = [:]
    @State private var now = 0
    @State private var job: Task<Void, Never>?

    var body: some View {
        let l = me.servers ?? [], mine = me.auto == true ? 0 : me.server ?? 0
        Box(title: "Сервер", width: 44) {
            row("Выбирать автоматически", mine == 0, nil) { pick(0) }
            ForEach(l, id: \.id) { s in
                row(s.name + (!s.up ? " · не отвечает" : now == s.id ? " · замеряю…" : got[s.id].map { " · " + ($0 < 10 ? Say.short($0) + " Мбит/с" : Rent.speed($0)) } ?? why[s.id].map { " · " + $0 } ?? ""), mine == s.id, got[s.id]) { pick(s.id) }
            }
            if !(me.password ?? "").isEmpty, l.contains(where: { $0.up && $0.url != nil }) {
                Text("Скорость от сервера до этого устройства. Замер идёт несколько секунд на каждый сервер; видео на это время лучше остановить").font(.kg(0.92)).foregroundStyle(Color.muted).fixedSize(horizontal: false, vertical: true)
                BoxButton(text: now > 0 ? "Замеряю…" : got.isEmpty ? "Замерить скорость" : "Замерить ещё раз") { measure(l) }
            }
        }
        .onDisappear { job?.cancel() }
    }

    private func pick(_ id: Int) {
        shell.close()
        choose(id)
    }

    private func row(_ t: String, _ mine: Bool, _ speed: Double?, _ act: @escaping () -> Void) -> some View {
        Press(start: mine, action: act) { f in
            HStack(spacing: rem(1)) {
                Text(t).font(.kg(1.1, mine ? 600 : 400)).lineLimit(1)
                Spacer(minLength: 0)
                if let speed { SpeedMarks(mbps: speed) }
                if mine { Icon(.check, 1.2) }
            }
            .padding(.horizontal, rem(1.1)).padding(.vertical, rem(0.75)).foregroundStyle(f ? Color.onFocus : mine ? Color.said : .ink)
            .background(f ? Color.ink : mine ? .accent.opacity(0.14) : .windowSurface, in: RoundedRectangle(cornerRadius: rem(0.8)))
        }
    }

    /// One after another: together they would share this device's link.
    private func measure(_ l: [RentMe.Machine]) {
        guard now == 0 else { return }
        got = [:]
        why = [:]
        let auth = "Basic " + Data("\(me.login ?? ""):\(me.password ?? "")".utf8).base64EncodedString()
        job = Task {
            for s in l where s.up {
                guard let u = s.url, !Task.isCancelled else { continue }
                now = s.id
                do { got[s.id] = try await TorrServer.speed(u, auth) } catch { why[s.id] = error.localizedDescription }
            }
            now = 0
        }
    }
}
