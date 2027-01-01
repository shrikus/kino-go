import SwiftUI

// Settings → Администрирование → Аренда TorrServer (client/src/screens/rent.tsx).

private struct RentState: Decodable {
    struct Server: Decodable, Identifiable {
        struct Report: Decodable {
            var up: Bool
            var videos: Int
            var users: Int
            var mbps: Double
        }

        struct Cert: Decodable {
            var until: Double?
            var error: String?
            var soon: Bool?
        }

        var id: Int
        var name: String
        var url: String
        var on: Bool
        var up: Bool
        var seen: Double
        var report: Report?
        var cert: Cert?
    }

    struct Sale: Decodable {
        var on: Bool
        var plans: [RentPlan]?
        var try_days: Int
        var seats: Int
        var rub: Double
        var ahead: Int
        var card_soon: Bool?
        var no_stars: Bool?
        var word: String?
    }

    struct Payment: Decodable {
        var charge: String
        var user: String
        var days: Int
        var stars: Int
        var roubles: Int?
        var name: String
        var at: Double
        var refunded: Double?
    }

    struct Term: Decodable {
        var user: String
        var until: Double
        var streams: Int
        var ips: Int
        var use: Bool
        var server: Int
        var trial: Bool?
    }

    struct Rolly: Decodable {
        var on: Bool
        var key: Bool
        var secret: Bool
        var tested: Double
    }

    var servers: [Server]?
    var terms: [Term]?
    var sale: Sale
    var payments: [Payment]?
    var month: Int
    var month_roubles: Int
    var rolly: Rolly
    var bot: Bool
}

struct RentAdminPage: View {
    private struct Deed: Identifiable {
        var p: RentState.Payment
        var back: Bool
        var at: Double
        var id: String { p.charge + (back ? "-" : "+") }
    }

    private static let terms = [(1, "1 день (попробовать)"), (30, "1 месяц"), (91, "3 месяца"), (182, "6 месяцев"), (365, "1 год")]
    @EnvironmentObject private var shell: Shell
    @State private var a: RentState?
    @State private var users: [String] = []
    @State private var past = false
    @State private var page = 0

    var body: some View {
        Loaded(value: $a, every: 15) {
            do { return try await API.shared.get("/m/rent/admin") } catch let e as APIError where e.status == 404 { throw APIError(message: "Модуль аренды выключен в конфиге сервера", status: 404) }
        } content: { a in
            servers(a)
            sale(a)
            stars(a)
            rolly(a)
            payments(a)
            who(a)
        }
        .task { users = (try? await API.shared.get("/api/users") as Users)?.users.map(\.name) ?? [] }
    }

    private func load() async throws { a = try await API.shared.get("/m/rent/admin") }

    private func run(_ done: String, _ method: String, _ path: String, _ b: [String: Any]? = nil) {
        shell.run(done) {
            try await API.shared.send(method, path, body: b)
            try await load()
        }
    }

    // MARK: the servers

    private func servers(_ a: RentState) -> some View {
        Params(title: "Серверы") {
            Hint("Отдельные машины с TorrServer, которыми пользуются те, кто купил срок или получил его от вас. Как поставить — docs/rent.md в репозитории KinoGo. IP сервера виден в раздачах: не ставьте его на машину с самим KinoGo.")
            ForEach(a.servers ?? []) { s in
                let bad = !(s.cert?.error ?? "").isEmpty, soon = s.cert?.soon == true
                Param(name: s.name, value: !s.on ? "выключен" : s.up ? bad ? "https не работает" : soon ? "сертификат кончается" : "работает" : s.seen == 0 ? "ещё не выходил на связь" : s.report?.up == false ? "TorrServer не отвечает" : "не на связи",
                      descr: descr(s), warn: s.on && (!s.up || bad || soon), start: s.id == a.servers?.first?.id) { open(s) }
            }
            Param(name: "Добавить сервер", descr: "Дадим ключ, его нужно вписать в .env на сервере", start: (a.servers ?? []).isEmpty) {
                shell.type("Адрес сервера", "", hint: "https://ts1.example.com", note: "Имя уже указывает на сервер", keys: .URL) { v in
                    let r: Key = try await API.shared.post("/m/rent/servers", ["url": v])
                    try? await load()
                    show(v, r.key)
                }
            }
        }
    }

    private struct Key: Decodable { var key: String? }

    private func show(_ name: String, _ key: String?) {
        guard let key, !key.isEmpty else { return }
        Task { @MainActor in
            try? await Task.sleep(for: .milliseconds(250)) // the window it came from is gone by then
            shell.open { Shown(title: "Ключ (KINO_KEY) для " + name, note: "Больше он не покажется. Наведите камеру телефона, чтобы скопировать", lines: [("", key)], code: key) }
        }
    }

    private func descr(_ s: RentState.Server) -> String {
        var l = [s.url.replacingOccurrences(of: "https://", with: "")]
        if s.up, let r = s.report { l.append("видео: \(r.videos), зрителей: \(r.users), отдаёт " + Rent.speed(r.mbps)) }
        if !s.up, s.seen > 0 { l.append("последний раз " + When.time(s.seen)) }
        if s.on, let c = s.cert {
            if let e = c.error, !e.isEmpty { l.append(e) } else if let u = c.until { l.append("сертификат до " + When.day(u) + (c.soon == true ? " и не продлился сам" : "")) }
        }
        return l.joined(separator: " · ")
    }

    private func open(_ s: RentState.Server) {
        let path = "/m/rent/servers/\(s.id)"
        shell.pick(s.name, [("on", s.on ? "Выключить" : "Включить"), ("name", "Название"), ("url", "Адрес"), ("key", "Новый ключ"), ("drop", "Убрать сервер")], note: s.url) { v in
            switch v {
            case "on": run(s.on ? "Сервер выключен" : "Сервер включён", "POST", path, ["on": !s.on])
            case "key":
                shell.ask("Новый ключ для «\(s.name)»?", "Старый перестанет действовать: впишите новый в .env на сервере", yes: "Выдать новый") {
                    shell.run {
                        let r: Key = try await API.shared.post(path, ["new_key": true])
                        show(s.name, r.key)
                        try await load()
                    }
                }
            case "drop": shell.ask("Убрать «\(s.name)»?", "Те, кто на нём, перейдут на другой сервер", yes: "Убрать") { run("Сервер убран", "DELETE", path) }
            default:
                shell.type(v == "name" ? "Название сервера" : "Адрес сервера", v == "name" ? s.name : s.url, hint: v == "name" ? "Москва" : "https://ts1.example.com", note: v == "name" ? "Его видят пользователи: «Москва», «Европа»" : "", keys: v == "name" ? .default : .URL) {
                    try await API.shared.send("POST", path, body: [v: $0])
                    try await load()
                }
            }
        }
    }

    // MARK: the sale

    private func sale(_ a: RentState) -> some View {
        let s = a.sale, plans = s.plans ?? [], stars = a.bot && s.no_stars != true, card = a.rolly.on && a.rolly.key && a.rolly.secret
        return Params(title: "Продажа") {
            Param(name: "Продавать", on: s.on, descr: stars || card ? "Принимаем: " + [card ? "СБП и криптовалюту" : "", stars ? "звёзды Telegram" : ""].filter { !$0.isEmpty }.joined(separator: ", ") + ". Дни прибавляются сами" : "Платить сейчас нечем: включите ниже СБП и криптовалюту или звёзды Telegram") {
                run(s.on ? "Продажа выключена" : "Продажа включена", "POST", "/m/rent/sale", ["on": !s.on])
            }
            Param(name: "Тарифы", value: "Изменить", descr: plans.map { Rent.period($0.days) + " — \($0.stars) ⭐" + (($0.roubles ?? 0) > 0 ? " / \($0.roubles!) ₽" : "") }.joined(separator: " · ")) { edit(plans) }
            Param(name: "Бесплатный тест", value: s.try_days > 0 ? Rent.days(s.try_days) : "Нет", descr: "Один раз каждому пользователю") { number("Бесплатный тест, дней", Double(s.try_days), "0 — без теста") { ["try_days": Int($0.rounded())] } }
            Param(name: "Мест на сервер", value: s.seats > 0 ? "\(s.seats)" : "Без ограничения", descr: "Когда всё занято, новым не продаём; продлить можно всегда") {
                number("Мест на один сервер", Double(s.seats), "0 — без ограничения") { ["seats": Int($0.rounded())] }
            }
            Param(name: "Оплата вперёд", value: s.ahead > 0 ? "не больше " + (s.ahead == 91 ? "3 месяцев" : Rent.days(s.ahead)) : "Без ограничения", descr: "На сколько всего можно оплатить; продлить на весь срок можно за неделю до конца") {
                number("Оплата вперёд, дней", Double(s.ahead), "91 — три месяца, 0 — без ограничения. Не меньше самого длинного тарифа") { ["ahead": Int($0.rounded())] }
            }
            Param(name: "Рублей за звезду", value: s.rub > 0 ? Self.text(s.rub) : "Не показывать", descr: "Для подписи «около 300 ₽» рядом со звёздами. У тарифов с ценой в рублях показывается она, а не эта") {
                number("Рублей за звезду", s.rub, "0 — рубли не показывать") { ["rub": $0] }
            }
        }
    }

    private func stars(_ a: RentState) -> some View {
        let off = a.sale.no_stars == true
        return Params(title: "Звёзды Telegram — через бота") {
            Param(name: "Принимать звёзды", on: !off, descr: !a.bot ? "Бот сервера сейчас не работает, поэтому звёзды не предлагаются: Администрирование → Telegram-бот" : off ? "Ни сайт, ни бот не предлагают звёзды" : "Счёт выставляет бот, на сайте и в самом Telegram") {
                run(off ? "Оплата звёздами включена" : "Оплата звёздами выключена", "POST", "/m/rent/sale", ["no_stars": !off])
            }
        }
    }

    private static func text(_ n: Double) -> String { (n == n.rounded() ? "\(Int(n))" : "\(n)").replacingOccurrences(of: ".", with: ",") }

    private func number(_ title: String, _ value: Double, _ hint: String, _ body: @escaping (Double) -> [String: Any]) {
        shell.type(title, Self.text(value), hint: hint, note: hint, keys: .numbersAndPunctuation) { v in
            guard let n = Double(v.trimmingCharacters(in: .whitespaces).replacingOccurrences(of: ",", with: ".")), n.isFinite, abs(n) < 1e9 else { throw APIError(message: "Нужно число", status: 0) }
            try await API.shared.send("POST", "/m/rent/sale", body: body(n))
            try await load()
        }
    }

    /// «30=150=300, 91=450=900»: days = Stars = roubles, which may be left out.
    private func edit(_ plans: [RentPlan]) {
        let was = plans.map { "\($0.days)=\($0.stars)" + (($0.roubles ?? 0) > 0 ? "=\($0.roubles!)" : "") }.joined(separator: ", ")
        shell.type("Тарифы", was, hint: "30=150=300, 91=450=900", note: "Дни=звёзды=рубли через запятую: 30=150=300, 91=450=900. Рубли можно не писать") { v in
            let l = v.split { ",;".contains($0) }.map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }.map { x -> [Int] in
                let p = x.split(separator: "=", omittingEmptySubsequences: false).map { Int($0.trimmingCharacters(in: .whitespaces)) }
                return p.contains(nil) || !(2...3).contains(p.count) ? [] : p.compactMap { $0 }
            }
            guard !l.isEmpty, !l.contains(where: \.isEmpty) else { throw APIError(message: "Напишите так: 30=150=300, 91=450=900", status: 0) }
            try await API.shared.send("POST", "/m/rent/sale", body: ["plans": l.map { ["days": $0[0], "stars": $0[1], "roubles": $0.count > 2 ? $0[2] : 0] }])
            try await load()
        }
    }

    private func rolly(_ a: RentState) -> some View {
        let r = a.rolly, ready = r.key && r.secret, hook = API.shared.absolute("/api/rent/rollypay"), word = a.sale.word ?? "", soon = a.sale.card_soon == true
        return Params(title: "СБП и криптовалюта — RollyPay") {
            Param(name: "Принимать оплату", on: r.on, descr: !ready ? "Впишите ниже API-ключ и секрет подписи кассы" : r.tested > 0 ? "Связь проверена " + When.time(r.tested) : "Ключи есть, связь ещё не проверена: сделайте тестовый платёж") {
                run(r.on ? "Оплата в рублях выключена" : "Оплата в рублях включена", "POST", "/m/rent/rolly", ["on": !r.on])
            }
            Param(name: "Callback URL", value: "Показать", descr: hook + " · впишите в настройках кассы") { shell.open { Shown(title: "Callback URL", note: "Впишите в настройках кассы. Наведите камеру телефона, чтобы скопировать", lines: [("", hook)], code: hook) } }
            Param(name: "API-ключ", value: r.key ? "Есть" : "Нет", descr: "Касса → api_key. После сохранения не показывается") { secret("key", "API-ключ RollyPay") }
            Param(name: "Секрет подписи", value: r.secret ? "Есть" : "Нет", descr: "Касса → signing_secret. Им проверяется, что об оплате сообщил сам RollyPay") { secret("secret", "Секрет подписи RollyPay") }
            if ready {
                Param(name: "Тестовый платёж", value: "Открыть", descr: "Без денег. На странице нажмите «Симулировать успешную оплату»: здесь появится время проверки") {
                    struct Link: Decodable { var url: String }
                    shell.run {
                        let l: Link = try await API.shared.post("/m/rent/rolly/test", [String: Any]())
                        shell.open { Shown(title: "Тестовый платёж", note: "Откройте страницу оплаты камерой телефона", lines: [("", l.url)], code: l.url) }
                    }
                }
            }
            if !(r.on && ready) {
                Param(name: "Пометка «скоро»", on: soon, descr: "Цены в рублях и пометка на странице /rent и в боте. Нужна, пока оплата в рублях не включена") { run(soon ? "Пометка убрана" : "Пометка показана", "POST", "/m/rent/sale", ["card_soon": !soon]) }
            }
            Param(name: "Проверочное слово", value: word.nonempty ?? "Нет", descr: "Платёжная система просит слово на сайте, чтобы убедиться, что он ваш. Видно внизу главной и страниц аренды, после проверки сотрите") {
                shell.type("Проверочное слово", word, hint: "Пусто — не показывать", clear: word.isEmpty ? nil : "По умолчанию") { v in
                    let w = v.trimmingCharacters(in: .whitespaces)
                    try await API.shared.send("POST", "/m/rent/sale", body: ["word": w])
                    shell.say(w.isEmpty ? "Слово убрано" : "Слово показано на сайте")
                    try await load()
                }
            }
        }
    }

    private func secret(_ field: String, _ title: String) {
        shell.type(title, "", hint: "Пусто — стереть", note: "Длинную строку удобнее вводить с iPhone. Пусто — стереть", secret: true) {
            try await API.shared.send("POST", "/m/rent/rolly", body: [field: $0.trimmingCharacters(in: .whitespaces)])
            try await load()
        }
    }

    // MARK: the payments and the terms

    private func payments(_ a: RentState) -> some View {
        let l = a.payments ?? []
        var deeds = l.map { Deed(p: $0, back: false, at: $0.at) }
        for p in l { if let r = p.refunded, r > 0 { deeds.append(Deed(p: p, back: true, at: r)) } }
        deeds.sort { $0.at != $1.at ? $0.at > $1.at : $0.back && !$1.back }
        return Params(title: "Оплаты") {
            Hint("За 30 дней: \(a.month) ⭐" + (a.month_roubles > 0 ? " и \(a.month_roubles) ₽" : "") + ". " + (l.isEmpty ? "Оплат пока нет" : "Нажмите на оплату, чтобы вернуть звёзды; рубли возвращаются в кабинете RollyPay"))
            ForEach(ListPages.cut(deeds, page)) { d in
                let p = d.p, sum = (p.roubles ?? 0) > 0 ? "\(p.roubles!) ₽" : "\(p.stars) ⭐"
                Param(name: p.user, value: (d.back ? "−" : "+") + sum, descr: When.time(d.at) + (d.back ? " · возврат, снято: " : " · оплата, добавлено: ") + Rent.period(p.days)
                    + (p.name.isEmpty ? "" : " · " + (d.back ? "вернули " : "платил ") + p.name) + (!d.back && (p.refunded ?? 0) > 0 ? " · позже возвращена" : ""), tone: d.back ? .bad : .good) { refund(p) }
            }
            ListPages(count: deeds.count, at: $page)
        }
    }

    private func refund(_ p: RentState.Payment) {
        if (p.refunded ?? 0) > 0 { return }
        if (p.roubles ?? 0) > 0 { return shell.say("Верните деньги в кабинете RollyPay: дни снимутся сами") }
        shell.ask("Вернуть \(p.stars) ⭐?", "\(p.user), \(Rent.period(p.days)). Звёзды вернутся тому, кто платил (\(p.name)), а неиспользованные дни этой оплаты снимутся", yes: "Вернуть") {
            run("Звёзды возвращены", "POST", "/m/rent/payments/refund", ["charge": p.charge])
        }
    }

    private func who(_ a: RentState) -> some View {
        let l = a.terms ?? [], now = l.filter { When.left($0.until) > 0 }.sorted { $0.until < $1.until }, gone = l.filter { When.left($0.until) <= 0 }.sorted { $0.until > $1.until }
        let free = users.filter { u in !now.contains { $0.user == u } }
        return Params(title: "У кого аренда") {
            if now.isEmpty { Hint("Сейчас ни у кого") }
            ForEach(now, id: \.user) { t in
                Param(name: t.user, value: t.trial == true ? "тест" : Rent.days(When.left(t.until)), descr: Rent.lasts(t.until, t.trial) + " · видео: \(t.streams), мест: \(t.ips)"
                    + (!t.use ? " · смотрит через свой" : a.servers?.first { $0.id == t.server }.map { " · " + $0.name } ?? ""), tone: Rent.tone(t.until, t.trial)) { open(t) }
            }
            if !(a.servers ?? []).isEmpty {
                Param(name: "Дать аренду", descr: free.isEmpty ? "У всех уже есть" : "Выберите пользователя и срок") { if !free.isEmpty { shell.pick("Кому", free.map { ($0, $0) }) { give($0) } } }
            }
            if !gone.isEmpty {
                Param(name: "Закончилась: \(gone.count)", value: past ? "Свернуть" : "Показать", descr: "Доступа у них нет и мест они не занимают. Нажмите на имя, чтобы выдать новый срок") { past.toggle() }
                if past { ForEach(gone, id: \.user) { t in Param(name: t.user, value: t.trial == true ? "был тест" : "была аренда", descr: "До " + When.day(t.until)) { give(t.user) } } }
            }
        }
    }

    private func give(_ user: String) { shell.pick("Срок для " + user, Self.terms) { run("Аренда выдана: " + user, "POST", "/m/rent/terms/" + user.inPath, ["days": $0]) } }

    private func open(_ t: RentState.Term) {
        let path = "/m/rent/terms/" + t.user.inPath
        shell.pick(t.user, [("more", "Продлить"), ("streams", "Видео одновременно: \(t.streams)"), ("ips", "Из разных мест: \(t.ips)"), ("end", "Закончить сейчас")]) { v in
            switch v {
            case "more": give(t.user)
            case "end": shell.ask("Закончить аренду \(t.user)?", "Просмотр прервётся, логин и пароль удалятся, оставшийся срок пропадёт", yes: "Закончить") { run("Аренда закончена", "DELETE", path) }
            default:
                shell.type(v == "streams" ? "Видео одновременно" : "Из разных мест одновременно", "\(v == "streams" ? t.streams : t.ips)", hint: "От 1 до 100", keys: .numberPad) {
                    try await API.shared.send("POST", path, body: [v: Int($0) ?? 0])
                    try await load()
                }
            }
        }
    }
}
