import SwiftUI

// Settings (client/src/screens/settings.tsx): the list of the pages and the plain ones. TorrServer's page is in
// Server.swift, the user's in Profile.swift, the admins' in Admin.swift, Users.swift and RentAdmin.swift.

enum SettingsPage: String, Hashable {
    case interface, player, releases, torrserver, trackers, television, radio, pictures, account, telegram, admin, about
    case users, sync, tgbot, brand, analytics, sites, walk, shared, stations, rent, tuning // the admins'

    static let own: [SettingsPage] = [.interface, .player, .releases, .torrserver, .trackers, .television, .radio, .pictures, .account, .telegram, .admin, .about]
    static let admins: [SettingsPage] = [.users, .sync, .tgbot, .brand, .analytics, .sites, .walk, .shared, .stations, .rent, .tuning]

    var title: String {
        switch self {
        case .interface: "Интерфейс"
        case .player: "Плеер"
        case .releases: "Раздачи"
        case .torrserver: "TorrServer"
        case .trackers: "Трекеры"
        case .television: "ТВ"
        case .radio: "Радио"
        case .pictures: "Картинки"
        case .account: "Профиль"
        case .telegram: "Telegram"
        case .admin: "Администрирование"
        case .about: "О программе"
        case .users: "Пользователи"
        case .sync: "Мастер-база"
        case .tgbot: "Telegram-бот"
        case .brand: "Название и логотип"
        case .analytics: "Аналитика"
        case .sites: "Адреса трекеров"
        case .walk: "Обход дорожек"
        case .shared: "Общие плейлисты ТВ"
        case .stations: "Радио сервера"
        case .rent: "Аренда TorrServer"
        case .tuning: "Таймауты и перезапуск"
        }
    }

    var hint: String {
        switch self {
        case .interface: "Вид, тема, размер, анимация"
        case .player: "Infuse, буфер перед стартом, серии подряд"
        case .releases: "Качество, сиды, оригинальная озвучка, 3D"
        case .torrserver: "Через что идут фильмы: подключить, проверить, продлить"
        case .trackers: "Какие включены, аккаунты; индекс в поиске"
        case .television: "Плейлисты IPTV этого устройства: каналы и программа передач"
        case .radio: "Станции интернет-радио сервера"
        case .pictures: "Качество постеров и кадров"
        case .account: "Кто смотрит, картинка, пароль, мои устройства"
        case .telegram: "Свой Telegram: вход через бота сервера"
        case .admin: "Всё, что настраивает администратор: пользователи и заявки, мастер-база, бот, название, аналитика, трекеры, таймауты"
        case .about: "Версия, сервер, сброс настроек"
        case .users: "Все пользователи, их трекеры и устройства; заявки через Telegram"
        case .sync: "Откуда сервер берёт каталог, раздачи и дорожки: адрес мастер-базы и ключ API"
        case .tgbot: "Свой бот сервера для входа через Telegram: токен, кто привязан"
        case .brand: "Как называется этот сервер: название во вкладке, в меню и на экране входа, свой логотип"
        case .analytics: "Счётчики посещений на странице сервера: Google Analytics, Яндекс Метрика, свой код"
        case .sites: "С какого адреса (зеркала) сервер ходит на каждый трекер"
        case .walk: "Сервер сам читает дорожки раздач через мой TorrServer: когда, сколько, трафик"
        case .shared: "Мои плейлисты ТВ, общие для пользователей, с которыми вы делитесь ТВ"
        case .stations: "Список станций сервера: очистить; загрузить — с компьютера"
        case .rent: "Ваши серверы TorrServer для пользователей: адреса, загрузка, сроки"
        case .tuning: "Ожидание трекеров и мастер-базы, кеш сервера, перезапуск сервера"
        }
    }
}

struct SettingsView: View {
    @EnvironmentObject private var app: AppState
    @EnvironmentObject private var shell: Shell
    @EnvironmentObject private var health: Health
    @StateObject private var waits = AdminWaits()
    @ObservedObject private var device = Device.shared
    @Environment(\.shown) private var shown

    var body: some View {
        let u = app.auth?.user, admin = u?.admin == true, guest = u?.guest == true
        let pages = SettingsPage.own.filter { app.kids ? $0 == .interface || $0 == .account : !(guest && ($0 == .television || $0 == .telegram)) && ($0 != .admin || admin) }
        Page(title: "Настройки") {
            if !device.refused.isEmpty, !guest { Hint("Настройки этого устройства не сохранились на сервере: " + device.refused, bad: true).padding(.bottom, rem(0.6)) }
            if !app.kids, !notes.isEmpty {
                VStack(alignment: .leading, spacing: rem(0.35)) {
                    ForEach(notes, id: \.0) { t, p in
                        Press(action: { if let p { shell.go(.page(p)) } else { shell.start(closed: { Task { await health.check() } }) } }) { f in
                            HStack(spacing: rem(0.7)) {
                                Circle().fill(Color.bad).frame(width: rem(0.6), height: rem(0.6))
                                Text(t).font(.kg(1.05)).multilineTextAlignment(.leading).fixedSize(horizontal: false, vertical: true)
                                Spacer(minLength: 0)
                            }
                            .padding(.horizontal, rem(1.2)).padding(.vertical, rem(0.8)).frame(width: rem(60))
                            .foregroundStyle(f ? Color.onFocus : .ink).background(f ? Color.ink : .bad.opacity(0.14), in: RoundedRectangle(cornerRadius: rem(0.6)))
                        }
                    }
                }
                .padding(.bottom, rem(1)).focusSection()
            }
            Params {
                ForEach(pages, id: \.self) { p in
                    Param(name: p.title, descr: p.hint, alert: alert(p), start: p == .interface) { shell.go(.page(p)) }
                }
            }
        }
        .task(id: shown) { if shown, admin { await waits.look() } }
    }

    private var down: [Health.Tracker] { health.trackers.filter { $0.enabled != false && $0.healthy != true } }

    private func alert(_ p: SettingsPage) -> Bool {
        switch p {
        case .torrserver: health.torrserver == false
        case .trackers: !down.isEmpty
        case .admin: waits.any
        default: false
        }
    }

    /// What is wrong, in words; no page: «Как начать смотреть».
    private var notes: [(String, SettingsPage?)] {
        var l: [(String, SettingsPage?)] = []
        if health.torrserver == false {
            l.append(health.trouble.contains("не задан") ? ("Чтобы смотреть фильмы, осталось подключить TorrServer. Нажмите — покажем, как", nil)
                : ("TorrServer не отвечает: " + health.trouble + " — проверьте адрес в «TorrServer»", .torrserver))
        }
        if !down.isEmpty {
            let all = health.trackers.filter { $0.enabled != false }.count
            l.append(((down.count < all ? "Не отвечают трекеры: " : "Ни один трекер не отвечает: ") + down.map(\.name).joined(separator: ", "), .trackers))
        }
        return l
    }
}

/// What waits for an admin: Telegram's requests, a master not set or failing.
@MainActor
final class AdminWaits: ObservableObject {
    @Published private(set) var requests = 0
    @Published private(set) var master = false
    var any: Bool { requests > 0 || master }

    func look() async {
        async let t: TgAdmin? = try? API.shared.get("/m/telegram/admin")
        async let m: Master? = try? API.shared.get("/m/kinoapi/settings")
        requests = await t?.requests?.count ?? 0
        if let m = await m { master = !m.on || !(m.status?.error ?? "").isEmpty }
    }
}

struct SettingsPageView: View {
    var page: SettingsPage
    @EnvironmentObject private var app: AppState
    @EnvironmentObject private var shell: Shell

    private var admins: Bool { SettingsPage.admins.contains(page) || page == .admin }

    var body: some View {
        Page(title: "Настройки · " + (SettingsPage.admins.contains(page) ? "Администрирование · " : "") + page.title) {
            if app.kids, page != .interface, page != .account {
                Hint("Недоступно в детском профиле. Попросите взрослого.")
                Params { Param(name: "К настройкам", start: true) { shell.go(.settings) } }
            } else if admins, app.auth?.user?.admin != true {
                Hint("Только для администратора")
            } else { content }
        }
    }

    @ViewBuilder private var content: some View {
        switch page {
        case .interface: InterfacePage()
        case .player: PlayerPage()
        case .releases: ReleasesPage()
        case .torrserver: TorrServerPage()
        case .trackers: TrackersPage()
        case .television: TelevisionPage()
        case .radio: RadioPage()
        case .pictures: PicturesPage()
        case .account: AccountPage()
        case .telegram: TelegramPage()
        case .admin: AdminPage()
        case .about: AboutPage()
        case .users: UsersPage()
        case .sync: MasterPage()
        case .tgbot: BotPage()
        case .brand: BrandPage()
        case .analytics: AnalyticsPage()
        case .sites: SitesPage()
        case .walk: WalkPage()
        case .shared: SharedPage()
        case .stations: StationsPage()
        case .rent: RentAdminPage()
        case .tuning: TuningPage()
        }
    }
}

/// A line of one's own page that leads to the admins' part of it.
struct ToAdmin: View {
    var page: SettingsPage
    var descr: String
    @EnvironmentObject private var app: AppState
    @EnvironmentObject private var shell: Shell

    var body: some View {
        if app.auth?.user?.admin == true { Param(name: "Администрирование · " + page.title, descr: descr) { shell.go(.page(page)) } }
    }
}

// MARK: the look

private struct InterfacePage: View {
    private static let sites = [("kp", "КП", "Кинопоиск"), ("imdb", "IMDb", "IMDb"), ("tmdb", "TMDB", "TMDB"), ("rt", "RT", "Rotten Tomatoes"), ("mc", "MC", "Metacritic")]
    private static let dims = [100, 90, 80, 70, 60, 50, 40, 30, 20, 0].map { ($0, "\($0)%" + ($0 == 100 ? " (как задумано)" : $0 == 0 ? " (без затемнения)" : "")) }
    @EnvironmentObject private var lib: Library
    @EnvironmentObject private var shell: Shell
    @EnvironmentObject private var app: AppState

    var body: some View {
        let menu = lib.setting("menuHidden", [String]()).count, home = lib.setting("homeHidden", [String]()).count
        let order = lib.setting("homeOrder", [String]()), off = lib.setting("ratingsHidden", [String]())
        Params(title: "Экран и меню") {
            Chosen(name: "Тема", key: "theme", options: [("dark", "Тёмная"), ("light", "Светлая"), ("auto", "Как в системе")], none: "dark", start: true)
            Chosen(name: "Размер интерфейса", key: "scale", options: [(0.9, "Меньше"), (1.0, "Обычный"), (1.1, "Больше")], none: 1.0, descr: "На этом устройстве")
            Param(name: "Меню", value: menu > 0 ? "скрыто \(menu)" : "все пункты", descr: "Что показывать в боковом меню и в каком порядке · ваше, на всех ваших устройствах") {
                shell.open { OrderWindow(title: "Меню", note: "Переключатель — показывать; стрелки — выше и ниже. «Настройки» остаются всегда.", items: MenuItem.all.filter { !app.kids || $0.kids }.map { ($0.id, $0.title) }, order: "menuOrder", hidden: "menuHidden", keep: "settings") }
            }
            Param(name: "Главная", value: home > 0 ? "скрыто рядов: \(home)" : !order.isEmpty && order != HomeRow.all.map(\.id) ? "свой порядок" : "как есть",
                  descr: "Какие ряды показывать на главной и в каком порядке · ваше, на всех ваших устройствах") {
                shell.open { OrderWindow(title: "Главная", note: "Переключатель — показывать; стрелки — выше и ниже. «Подборки» — бесконечные ряды в конце.", items: HomeRow.all.map { ($0.id, $0.title) }, order: "homeOrder", hidden: "homeHidden") }
            }
        }
        Params(title: "Оформление") {
            let bg = lib.setting("bg", "blur")
            Chosen(name: "Фон главной", key: "bg", options: [("blur", "Кадр фильма"), ("poster", "Постер"), ("gradient", "Градиент"), ("dark", "Тёмный")], none: "blur",
                   descr: "Под рядами главной и разделов — размытый кадр или постер фильма в фокусе (плавно сменяется), тёплый градиент или просто тёмный · на этом устройстве", said: { $1.lowercased() })
            if bg == "blur" || bg == "poster" {
                Chosen(name: "Затемнение фона", key: "bgDim", options: Self.dims, none: 100,
                       descr: "Насколько притемнять кадр или постер под рядами главной и разделов: 100% — как задумано, меньше — фон ярче. Размытие остаётся · на этом устройстве", said: { v, _ in "\(v)%" })
            }
            Chosen(name: "Фон меню", key: "sideBg", options: [("dark", "Тёмный"), ("glass", "Полупрозрачный"), ("blur", "Размытый")], none: "dark",
                   descr: "Боковое меню поверх экрана: тёмное, полупрозрачное (экран просвечивает) или размытое (просвечивает размытым) · на этом устройстве")
            Chosen(name: "Затемнение в карточке", key: "cardDim", options: Self.dims, none: 100,
                   descr: "Насколько притемнять кадр и трейлер за карточкой фильма или сериала: 100% — как задумано, меньше — ярче. Текст ниже шапки остаётся на тёмном · на этом устройстве", said: { v, _ in "\(v)%" })
            Toggled(name: "Красота", key: "beauty", descr: "Градиенты и полупрозрачность: фон под рядами, полупрозрачные кнопки, градиент главной · на этом устройстве")
            Toggled(name: "Анимация", key: "animation", descr: "Плавные переходы · на этом устройстве")
        }
        Params(title: "Карточка фильма") {
            Toggled(name: "Фоновые картинки", key: "backdrops", descr: "Кадр из фильма за карточкой (и за заставкой) · на этом устройстве")
            let plot = lib.setting("cardPlot", "") == "button" ? "button" : lib.setting("cardPlot", true) ? "on" : "off", plots = [("on", "Под кнопками"), ("button", "Кнопкой"), ("off", "Не показывать")]
            Param(name: "Описание", value: plot == "off" ? "Выкл" : plots.first { $0.0 == plot }!.1, descr: "Описание фильма на карточке: под кнопками, кнопкой «Описание» рядом с закладками (откроется окном) или не показывать") {
                shell.open { Pick(title: "Описание", options: plots, value: plot) { lib.set("cardPlot", $0 == "button" ? "button" : $0 == "on") } }
            }
            Toggled(name: "Персоны", key: "cardPeople", descr: "Режиссёры и актёры ниже на карточке")
            Toggled(name: "Знаете ли вы, что…", key: "cardFacts", descr: "Факты и ошибки в фильме с Кинопоиска на карточке, факты об актёрах и режиссёрах на их странице")
            Toggled(name: "Похожие", key: "cardRelated", descr: "Ряды похожих фильмов, сиквелов и приквелов внизу карточки")
            Toggled(name: "Кадры", key: "cardStills", descr: "Кадры из фильма с Кинопоиска на карточке")
            Toggled(name: "Награды", key: "cardAwards", descr: "Награды и номинации фильма с Кинопоиска")
            Toggled(name: "Подробности", key: "cardDetails", descr: "Бюджет и сборы, премьеры и дистрибьюторы, оценки критиков и рецензии с Кинопоиска")
            Chosen(name: "Порядок серий", key: "episodesNewFirst", options: [(false, "С первой"), (true, "Сначала новые")], none: false,
                   descr: "Серии сезона на карточке сериала: с первой или с новых (сразу видно, когда выйдет следующая)", flips: true)
            Chosen(name: "Порядок сезонов", key: "seasonsNewFirst", options: [(false, "С первого"), (true, "Сначала новые")], none: false,
                   descr: "Сезоны на карточке сериала: с первого или с нового. Сначала новые — карточка открывается на последнем сезоне, если вы ещё ничего не смотрели", flips: true)
            Toggled(name: "Постер на карточке", key: "cardPoster", descr: "Постер слева на карточке фильма — с «Смотреть» влево и OK, на весь экран · на этом устройстве")
            Param(name: "Рейтинги", value: off.isEmpty ? "все" : Self.sites.filter { !off.contains($0.0) }.map(\.1).joined(separator: ", ").nonempty ?? "никаких", descr: "Какие рейтинги показывать в карточке фильма · на этом устройстве") {
                shell.open { RatingsWindow(sites: Self.sites.map { ($0.0, $0.2) }) }
            }
        }
        Params(title: "Трейлер на фоне карточки") {
            let delays = [(5, "Через 5 секунд"), (10, "Через 10 секунд"), (15, "Через 15 секунд"), (30, "Через 30 секунд"), (0, "Не показывать")], delay = lib.trailerDelay
            Param(name: "Когда запускать", value: delays.first { $0.0 == delay }?.1 ?? "Через \(delay) с",
                  descr: "Если карточку столько не трогать, за описанием идёт трейлер, затемнённый; любое нажатие его убирает · на этом устройстве") {
                shell.pick("Трейлер на фоне карточки", delays, delay) { lib.set("cardTrailerDelay", $0) }
            }
            if delay > 0 {
                Chosen(name: "Звук", key: "cardTrailerSound", options: [(false, "Без звука"), (true, "Со звуком")], none: false, descr: "На этом устройстве", flips: true)
                Toggled(name: "Скрывать постер", key: "cardTrailerHidePoster", none: false, descr: "Пока идёт трейлер, постер слева на карточке плавно исчезает; иначе остаётся на месте · на этом устройстве")
            }
            Hint("Здесь идут трейлеры Кинопоиска: ролики YouTube приложение на Apple TV показать не может.")
        }
    }
}

private struct RatingsWindow: View {
    var sites: [(String, String)]
    @EnvironmentObject private var lib: Library
    @EnvironmentObject private var shell: Shell

    var body: some View {
        Box(title: "Показывать рейтинги", width: 36) {
            VStack(spacing: rem(0.35)) {
                ForEach(sites, id: \.0) { id, name in
                    ToggleRow(name: name, on: !lib.setting("ratingsHidden", [String]()).contains(id), start: id == sites.first?.0) { on in
                        let rest = lib.setting("ratingsHidden", [String]()).filter { $0 != id }
                        lib.set("ratingsHidden", on ? rest : rest + [id])
                    }
                }
            }
            Text("В карточке фильма · на этом устройстве").foregroundStyle(Color.muted)
            BoxButton(text: "Готово", primary: true) { shell.close() }
        }
    }
}

/// What to show, and in what order.
private struct OrderWindow: View {
    var title: String
    var note: String
    var items: [(String, String)]
    var order: String // the settings; none: the order is not the user's
    var hidden: String
    var keep = ""
    @EnvironmentObject private var lib: Library

    var body: some View {
        let l = order.isEmpty ? items.map(\.0) : arrange(items.map(\.0), lib.setting(order, [String]())), off = lib.setting(hidden, [String]())
        Box(title: title, note: note, width: 40) {
            Fit(max: 32) {
                VStack(spacing: rem(0.35)) {
                    ForEach(Array(l.enumerated()), id: \.element) { n, id in
                        HStack(spacing: rem(0.35)) {
                            Press(start: n == 0, action: { lib.set(hidden, off.contains(id) ? off.filter { $0 != id } : off + [id]) }) { on in
                                HStack(spacing: rem(0.6)) {
                                    SwitchMark(on: !off.contains(id), size: 0.92)
                                    Text(items.first { $0.0 == id }?.1 ?? id).strikethrough(off.contains(id)).lineLimit(1)
                                    Spacer(minLength: 0)
                                }
                                .foregroundStyle(on ? Color.onFocus : off.contains(id) ? Color.muted : .ink).modifier(Cell(on: on))
                            }
                            .disabled(id == keep).opacity(id == keep ? 0.4 : 1)
                            if !order.isEmpty {
                                arrow("↑", n > 0) { move(l, n, -1) }
                                arrow("↓", n < l.count - 1) { move(l, n, 1) }
                            }
                        }
                        .focusSection()
                    }
                }
                .padding(rem(0.2))
            }
            BoxButton(text: "По умолчанию") {
                if !order.isEmpty { lib.set(order, [String]()) }
                lib.set(hidden, [String]())
            }
        }
    }

    private struct Cell: ViewModifier {
        var on: Bool

        func body(content: Content) -> some View {
            content.font(.kg(1)).padding(.horizontal, rem(0.9)).frame(height: rem(2.5)).background(on ? Color.ink : .surface2, in: RoundedRectangle(cornerRadius: rem(0.6)))
        }
    }

    private func arrow(_ t: String, _ can: Bool, _ act: @escaping () -> Void) -> some View {
        Press(action: { if can { act() } }) { on in Text(t).foregroundStyle(on ? Color.onFocus : Color.ink).frame(width: rem(0.8)).modifier(Cell(on: on)) }.opacity(can ? 1 : 0.4)
    }

    private func move(_ l: [String], _ n: Int, _ by: Int) {
        var o = l
        o.swapAt(n, n + by)
        // what this app does not list keeps its place, after the one it stood after
        let was = lib.setting(order, [String]())
        for (i, id) in was.enumerated() where !o.contains(id) { o.insert(id, at: i == 0 ? 0 : (o.firstIndex(of: was[i - 1]) ?? o.count - 1) + 1) }
        lib.set(order, o)
    }
}

// MARK: watching

private struct PlayerPage: View {
    @EnvironmentObject private var shell: Shell

    var body: some View {
        Params {
            Param(name: "Плеер", value: Infuse.installed ? "Infuse" : "Infuse не установлен", descr: Infuse.installed ? "Infuse сам играет MKV, HEVC, HDR, Dolby Vision и переключает дорожки и субтитры" : "Поставьте Infuse из App Store на этой Apple TV: фильмы открываются в нём",
                  warn: !Infuse.installed, start: true) { shell.open { Notice(text: "Фильмы и серии открывает Infuse. Дорожку, субтитры и скорость выбирают в нём; досмотренное место возвращается в KinoGo, когда вы выходите из Infuse кнопкой «Назад».") } }
            Toggled(name: "Ждать буфер перед стартом", key: "preload", descr: "Перед стартом TorrServer набирает буфер, пока заливается логотип — потом без подтормаживаний")
            Toggled(name: "Продолжать с места", key: "resume", descr: "Открывать там, где остановились")
            Param2()
        }
    }

    private struct Param2: View {
        @EnvironmentObject private var lib: Library

        var body: some View {
            let on = lib.setting("afterEpisode", "next") != "stop"
            Param(name: "Серии подряд", on: on, descr: "Infuse получает и следующие серии сезона из той же раздачи и включает их одну за другой") { lib.set("afterEpisode", on ? "stop" : "next") }
        }
    }
}

private struct ReleasesPage: View {
    @EnvironmentObject private var lib: Library

    var body: some View {
        Params {
            Chosen(name: "Где искать раздачи", key: "watchFrom", options: [("index", "В индексе"), ("live", "На трекерах")], none: "index",
                   descr: lib.setting("watchFrom", "index") == "live" ? "Каждый раз на всех трекерах: сиды точные, но ответ ждёт самый медленный трекер (до 15 секунд)"
                       : "Сразу из индекса сервера, трекеры опрашиваются в фоне для следующего раза; сиды могут быть не самые свежие. Если в индексе ничего нет — ищет на трекерах", start: true, flips: true)
            Chosen(name: "Максимальное качество", key: "maxRes", options: [(2160, "4K"), (1080, "1080p"), (720, "720p")], none: 2160, descr: "Выше — не предлагать первыми")
            Chosen(name: "Минимум сидов", key: "minSeeders", options: [1, 3, 5, 10].map { ($0, String($0)) }, none: 3, descr: "Меньше — раздача может не пойти")
            Toggled(name: "Оригинальная озвучка подходит", key: "original", none: false, descr: "Иначе раздачи без русской дорожки ниже")
            Toggled(name: "3D-проектор", key: "threeD", none: false, descr: "3D-раздачи первыми")
            Chosen(name: "Названия раздач", key: "titles", options: Titles.levels, none: 2,
                   descr: "Как на трекере, без озвучек (они плашками), без лишнего (ещё без режиссёров, стран, жанров и форматов: качество и звук видны отдельно) или только название")
            Chosen(name: "Сведения о раздаче", key: "releaseInfo", options: [("both", "С обеих сторон"), ("left", "Слева")], none: "both",
                   descr: "Размер, сиды, трекер и качество: по обе стороны от названия или обе колонки слева, перед ним · на этом устройстве")
        }
    }
}

private struct PicturesPage: View {
    var body: some View {
        Params {
            Chosen(name: "Качество картинок", key: "imgQuality", options: [("low", "Низкое"), ("mid", "Среднее (по экрану)"), ("high", "Высокое (по умолчанию)")], none: "high",
                   descr: "Постеры и фоны: низкое — быстрее и меньше трафика, высокое — чётче на большом экране · на этом устройстве", start: true)
        }
    }
}

private struct RadioPage: View {
    @EnvironmentObject private var app: AppState
    @EnvironmentObject private var shell: Shell
    @State private var count: Int?

    var body: some View {
        Params {
            Param(name: "Станции", value: count.map(String.init) ?? "…", descr: "Список станций сервера, один на всех пользователей · открыть Радио", start: true) { shell.go(.radio) }
            ToAdmin(page: .stations, descr: "Очистить список станций")
            if app.auth?.user?.admin != true { Hint("Список станций загружает администратор.") }
        }
        .task { count = (try? await API.shared.stations().list.count) ?? 0 }
    }
}

// MARK: television

private struct TelevisionPage: View {
    private struct Shared: Decodable {
        var key: String
        var name: String
    }

    @ObservedObject private var device = Device.shared
    @ObservedObject private var lib = Library.shared // the account's playlists
    @EnvironmentObject private var app: AppState
    @EnvironmentObject private var shell: Shell
    @EnvironmentObject private var health: Health
    @State private var states: [String: API.Source] = [:]
    @State private var shared: [Shared] = []

    var body: some View {
        Params {
            ForEach(device.playlists) { p in
                let s = states[p.id], bad = !(s?.error ?? "").isEmpty
                Param(name: Self.name(p), value: !p.on ? "выключен" : s == nil ? "…" : (s?.channels ?? 0) > 0 ? "\(s!.channels!) каналов" : bad ? "ошибка" : "загружается…",
                      descr: [p.all ? "На всех ваших устройствах" : "Только на этом устройстве", bad ? s!.error! : (s?.loaded ?? 0) > 0 ? "обновлён " + When.hour(s!.loaded!) : ""].filter { !$0.isEmpty }.joined(separator: " · "), start: p.id == device.playlists.first?.id) { open(p) }
            }
            Param(name: "Добавить плейлист", descr: "Ссылка M3U от IPTV-провайдера. Можно сразу на все ваши устройства или только на это", start: device.playlists.isEmpty) {
                shell.pick("Где показывать плейлист", [(true, "На всех моих устройствах"), (false, "Только на этом устройстве")], true) { edit(nil, all: $0) }
            }
        }
        if !shared.isEmpty {
            Params(title: "От администратора") {
                ForEach(shared, id: \.key) { Param(name: $0.name, value: "общий", descr: "Плейлист администратора: его каналы есть в разделе ТВ на всех ваших устройствах") {} }
            }
        }
        Params {
            Toggled(name: "Кадры из эфира", key: "tvPreviews", none: false, descr: "Плитки каналов показывают кадр того, что идёт сейчас (обновляется раз в 10 минут)")
            ToAdmin(page: .shared, descr: "Какие из моих плейлистов общие для пользователей")
        }
        .task {
            await look()
            if app.auth?.user?.admin != true { shared = (try? await API.shared.get("/m/iptv/shared")) ?? [] }
            while !Task.isCancelled { // the server may still be reading one
                try? await Task.sleep(for: .seconds(3))
                for p in device.playlists where states[p.id]?.loading == true { if let s = try? await API.shared.openPlaylist(p.url, p.epg) { states[p.id] = s } }
            }
        }
    }

    private static func name(_ p: Device.Playlist) -> String { p.name.isEmpty ? URL(string: p.url)?.host ?? "Плейлист" : p.name }

    private func open(_ p: Device.Playlist) {
        shell.pick(Self.name(p), [(0, "Изменить"), (4, p.all ? "Оставить только на этом устройстве" : "Показывать на всех моих устройствах"), (1, p.on ? "Выключить" : "Включить"), (2, "Обновить"), (3, "Удалить плейлист")], note: p.url) { v in
            switch v {
            case 0: edit(p)
            case 1, 4: shell.run("Сохранено") {
                var x = p
                if v == 1 { x.on.toggle() } else { x.all.toggle() }
                try await put(x, was: p)
            }
            case 2: shell.run("Обновлён") {
                let s: API.Source = try await API.shared.post("/m/iptv/refresh", ["key": p.id])
                if let e = s.error, !e.isEmpty { throw APIError(message: e, status: 0) }
                await look()
            }
            default: shell.ask("Удалить «\(Self.name(p))»?", "Его каналы пропадут из раздела ТВ " + (p.all ? "на всех ваших устройствах." : "на этом устройстве."), yes: "Удалить") { shell.run("Плейлист удалён") { try await put(nil, was: p) } }
            }
        }
    }

    private func edit(_ p: Device.Playlist?, all: Bool = true) {
        shell.open {
            Blank(title: p.map(Self.name) ?? "Новый плейлист", note: (p == nil ? "Каналы по запросу (фильмы, сериалы) из плейлиста пока не показываются — только эфир. " : "") + "Длинный адрес удобнее вводить с iPhone: рядом с Apple TV на нём появится клавиатура.", entries: PlaylistWindow.entries(p), yes: p == nil ? "Добавить" : "Сохранить") { v in
                var n = try await PlaylistWindow.opened(v)
                if let twin = device.playlists.first(where: { $0.url == n.url && $0.url != p?.url }) { throw APIError(message: "Этот плейлист уже есть: «\(Self.name(twin))»", status: 0) }
                n.on = p?.on ?? true
                n.all = p?.all ?? all
                try await put(n, was: p)
                shell.say("Сохранено")
            }
        }
    }

    private func look() async {
        await device.load()
        for p in device.playlists { if let s = try? await API.shared.openPlaylist(p.url, p.epg) { states[p.id] = s } }
        await health.check()
    }

    private func put(_ p: Device.Playlist?, was: Device.Playlist?) async throws {
        try await device.put(p, was: was)
        await look()
    }
}

enum PlaylistWindow {
    static func entries(_ p: Device.Playlist?) -> [Entry] {
        [Entry(id: "name", label: "Название", hint: "Например, имя провайдера", value: p?.name ?? ""), Entry(id: "url", label: "Ссылка на плейлист", hint: "https://….m3u", value: p?.url ?? "", keys: .URL),
         Entry(id: "epg", label: "Программа передач (XMLTV)", hint: "Пусто — из плейлиста", value: p?.epg ?? "", keys: .URL)]
    }

    /// The server loads it first: a wrong address says so now.
    static func opened(_ v: [String: String]) async throws -> Device.Playlist {
        func t(_ k: String) -> String { (v[k] ?? "").trimmingCharacters(in: .whitespaces) }
        let s = try await API.shared.openPlaylist(t("url"), t("epg"))
        if let e = s.error, !e.isEmpty, (s.channels ?? 0) == 0 { throw APIError(message: e, status: 0) }
        return Device.Playlist(id: s.key, name: t("name").nonempty ?? "IPTV", url: t("url"), epg: t("epg"), on: true)
    }
}

// MARK: about

private struct AboutPage: View {
    private static let sources: [(String, UInt32, String, String)] = [
        ("TMDB", 0x01b4e4, "Данные о фильмах и сериалах и картинки — The Movie Database (themoviedb.org).", "This product uses the TMDB API but is not endorsed or certified by TMDB."),
        ("Кинопоиск", 0xff6600, "Описания, рейтинги и кадры на русском (kinopoisk.ru)", ""),
        ("IMDb", 0xf5c518, "Рейтинги IMDb", "Information courtesy of IMDb (imdb.com). Used with permission."),
        ("OMDb", 0x8d95a3, "Оценки Rotten Tomatoes и Metacritic — OMDb API (omdbapi.com)", "CC BY-NC 4.0"),
        ("Shikimori", 0x4a90d9, "Аниме — Shikimori (shikimori.one)", ""),
        ("MAL", 0x5b8def, "Аниме — MyAnimeList (myanimelist.net)", ""),
        ("TheXEM", 0x8d95a3, "Нумерация серий (thexem.info)", ""),
        ("IntroDB", 0x4caf50, "«Пропустить заставку» и титры — тайминги TheIntroDB, IntroDB, SkipDB и AniSkip", "Contains data from IntroDB (introdb.app), available under the ODbL."),
    ]
    @EnvironmentObject private var lib: Library
    @EnvironmentObject private var shell: Shell
    @State private var server = ""

    var body: some View {
        Params {
            Param(name: "Версия приложения", value: API.version, descr: "Новые версии — на странице KinoGo на GitHub, файл kinogo-appletv.ipa", start: true) {}
            Param(name: "Сервер", value: (API.shared.base.host ?? "") + (server.isEmpty ? "" : " · " + server), descr: "Адрес KinoGo, к которому подключено приложение") { shell.open { ServerWindow() } }
            Param(name: "Сбросить настройки", descr: "Ваши настройки — на всех ваших устройствах, и вид этого устройства — по умолчанию. Закладки и история остаются") {
                shell.ask("Сбросить настройки?", "По умолчанию станут ваши настройки на всех ваших устройствах (тема, раздачи: качество, сиды, 3D) и настройки этого устройства: размер интерфейса, анимация, фоновые картинки. Закладки, история, места остановки, TorrServer, трекеры и плейлисты ТВ останутся.",
                          yes: "Сбросить") {
                    lib.resetSettings()
                    shell.say("Настройки сброшены")
                }
            }
        }
        Hint("Свободная программа, лицензия MIT.")
        Hint("KinoGo не хранит и не раздаёт фильмы и сериалы и не держит для этого своих серверов: он ищет по источникам, которые вы сами настроили, вашими аккаунтами, и показывает через ваш сервер воспроизведения. Сведения о фильмах — открытые данные (источники ниже). За то, что вы ищете, скачиваете и смотрите, и за соблюдение законов своей страны отвечаете вы.")
        Press(action: {}) { f in // the remote gets down to it
            VStack(alignment: .leading, spacing: rem(0.8)) {
                ForEach(Self.sources, id: \.0) { mark, color, text, note in
                    HStack(alignment: .top, spacing: rem(1)) {
                        Text(mark).font(.kg(0.85, 800)).foregroundStyle(Color(color)).frame(width: rem(7), alignment: .leading)
                        VStack(alignment: .leading, spacing: rem(0.1)) {
                            Text(text).font(.kg(0.95))
                            if !note.isEmpty { Text(note).font(.kg(0.85)).foregroundStyle(Color.muted) }
                        }
                    }
                }
            }
            .padding(rem(1.2)).frame(width: rem(60), alignment: .leading).background(f ? Color.surface2 : .surface, in: RoundedRectangle(cornerRadius: rem(0.6)))
        }
        .task {
            struct Answer: Decodable { var version: String }
            let a: Answer? = try? await API.shared.get("/api/health")
            server = a?.version ?? ""
        }
    }
}
