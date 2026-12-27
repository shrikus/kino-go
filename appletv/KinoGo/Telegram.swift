import SwiftUI

// One's own Telegram (client/src/ui/telegram.tsx, settings.tsx TelegramSettings).

struct TgPerson: Decodable, Hashable {
    var id: Int
    var username: String?
    var name: String?
    var at: Double?
    var by: String?
    var user: String?

    var said: String {
        let l = [name ?? "", (username ?? "").isEmpty ? "" : "@" + username!].filter { !$0.isEmpty }
        return l.isEmpty ? "id \(id)" : l.joined(separator: " · ")
    }
}

struct TgCode: Decodable {
    var token: String
    var url: String
    var check: String?
}

/// The link to the bot, and how it goes: the bot repeats the code of the screen, and only «Да, это я» there counts.
struct TgWait: View {
    private static let texts = [
        "wait": "Откроется чат с ботом. Внизу чата нажмите кнопку «Запустить» (Start): без этого вход не начнётся. Писать боту ничего не нужно.",
        "pending": "Заявка отправлена: ждём, когда администратор её одобрит. Окно можно не закрывать — бот спросит вас, когда её одобрят.",
        "confirm": "Бот спрашивает в Telegram: сверьте код с этим экраном и нажмите «Да, это я».", "ok": "Готово.", "rejected": "Администратор отклонил заявку.",
        "denied": "Вход отклонён в Telegram.", "taken": "Этот Telegram уже привязан к другому пользователю.", "gone": "Ссылка устарела.",
    ]
    var title: String
    var start: (String?) async throws -> TgCode // with the parents' PIN, when a children's profile is on
    var poll: String // the address its token goes to
    var done: () -> Void
    @EnvironmentObject private var shell: Shell
    @Environment(\.layer) private var layer
    @State private var code: TgCode?
    @State private var state = "wait"
    @State private var error = ""
    @State private var round = 0
    @State private var pin: String?
    @State private var given: TgCode? // the link the PIN's own request got: not asked for a second time

    var body: some View {
        let over = !["wait", "pending", "confirm"].contains(state)
        Box(title: title, width: 50) {
            if !error.isEmpty { Text(error).foregroundStyle(Color.bad).fixedSize(horizontal: false, vertical: true) } else if let c = code {
                HStack(alignment: .top, spacing: rem(1.6)) {
                    if state == "wait" { Code(text: c.url) }
                    VStack(alignment: .leading, spacing: rem(0.7)) {
                        if let k = c.check, !k.isEmpty, !over { (Text("Код на экране: ") + Text(k).foregroundColor(.said).fontWeight(.heavy)).font(.kg(1.3, 600)) }
                        Text(Self.texts[state] ?? state).foregroundStyle(over && state != "ok" ? Color.bad : .ink).fixedSize(horizontal: false, vertical: true)
                        if state == "wait" { Text("Наведите камеру телефона на QR-код. Бот покажет тот же код и спросит, вы ли это. Ссылка работает 10 минут и один раз.").foregroundStyle(Color.muted).fixedSize(horizontal: false, vertical: true) }
                    }
                }
            } else { Wait() }
            if over || !error.isEmpty { BoxButton(text: "Ещё раз", primary: true) { round += 1 } }
            BoxButton(text: "Закрыть", start: true) { shell.close(layer) }
        }
        .task(id: round) { await go() }
    }

    private func go() async {
        struct Answer: Decodable { var state: String }
        error = ""
        code = nil
        state = "wait"
        do {
            let c: TgCode
            if let given { c = given } else { c = try await start(pin) }
            given = nil
            code = c
            while !Task.isCancelled {
                try await Task.sleep(for: .seconds(2))
                guard let a: Answer = try? await API.shared.get(poll + c.token) else { continue }
                state = a.state
                if a.state == "ok" {
                    shell.close(layer)
                    return done()
                }
                if !["wait", "pending", "confirm"].contains(a.state) { return }
            }
        } catch {
            if Task.isCancelled { return }
            if error.needsPin { ask() } else { self.error = error.localizedDescription }
        }
    }

    /// Its «Отмена» closes all.
    private func ask() {
        pin = nil
        shell.open {
            PinWindow(note: "Выйти из детского профиля: войти через Telegram") { p in
                given = try await start(p)
                pin = p
                round += 1
            }
            .onDisappear { if pin == nil { shell.close(layer) } }
        }
    }
}

struct TelegramPage: View {
    private struct Me: Decodable {
        var on: Bool
        var bot: String?
        var down: Bool?
        var linked: TgPerson?
        var no_pass: Bool?
    }

    @EnvironmentObject private var app: AppState
    @EnvironmentObject private var shell: Shell
    @State private var me: Me?
    @State private var off = ""

    var body: some View {
        let admin = app.auth?.user?.admin == true
        Params(title: "Мой Telegram") {
            if !off.isEmpty { Hint(off) } else if let me {
                if me.down == true {
                    Hint("Бот сервера временно не работает: войти или привязать Telegram пока нельзя." + (me.linked == nil ? "" : " Ваша привязка сохранена.") + (admin ? " Причина: Администрирование → Telegram-бот." : ""))
                } else if !me.on { Hint(admin ? "Бот ещё не настроен — Администрирование → Telegram-бот." : "Бот на этом сервере не настроен.") } else if let l = me.linked {
                    Param(name: "Привязан", value: l.said, descr: "Входить через Telegram: «Войти через Telegram» на экране входа, бот @" + (me.bot ?? ""), start: true) {}
                    Param(name: "Отвязать", descr: me.no_pass == true ? "Сначала задайте пароль в «Профиле»: пока его нет, без Telegram на новом устройстве не войти" : "Входить через Telegram станет нельзя; пароль остаётся") {
                        if me.no_pass == true {
                            return shell.ask("Сначала задайте пароль", "Вы входите только через Telegram. Без него и без пароля на новом устройстве войти будет нечем", yes: "Открыть профиль") { shell.go(.page(.account)) }
                        }
                        shell.ask("Отвязать Telegram?", "Входить через Telegram станет нельзя, пока не привяжете снова" + (admin ? "; заявки новых людей перестанут приходить вам в бот" : ""), yes: "Отвязать") {
                            shell.run("Отвязан") {
                                try await API.shared.send("POST", "/m/telegram/unlink", body: [String: String]())
                                await load()
                            }
                        }
                    }
                } else {
                    Param(name: "Привязать Telegram", descr: "Тогда на экране входа хватит «Войти через Telegram»" + (admin ? "; администратору бот присылает заявки новых людей" : ""), start: true) {
                        shell.open { TgWait(title: "Привязать Telegram", start: { _ in try await API.shared.post("/m/telegram/link", [String: String]()) }, poll: "/m/telegram/link/") {
                            shell.say("Telegram привязан")
                            Task { await load() }
                        } }
                    }
                }
            } else { Wait() }
            ToAdmin(page: .tgbot, descr: "Токен бота, кто привязан; заявки — в «Пользователи»")
        }
        .task { await load() }
    }

    private func load() async {
        do { me = try await API.shared.get("/m/telegram/me") } catch { off = (error as? APIError)?.status == 404 ? "Модуль Telegram выключен в конфиге сервера" : error.localizedDescription }
    }
}
