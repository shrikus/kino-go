import CoreImage.CIFilterBuiltins
import SwiftUI

// The login (client/src/screens/login.tsx): the name and the password, and beside them a QR code for a phone.

/// The screens before the user is known: they have the windows and the focus of the others, no menu.
struct Bare<Content: View>: View {
    @ViewBuilder var content: Content
    @StateObject private var shell = Shell()

    var body: some View {
        ZStack {
            Color.page
            Lay(layer: shell.top.layer, active: shell.windows.isEmpty) { content }
            ForEach(shell.windows) { w in WindowView(window: w, active: shell.windows.last?.id == w.id) }
        }
        .frame(width: 1920, height: 1080)
        .font(.kg(1)).foregroundStyle(Color.ink)
        .ignoresSafeArea()
        .onExitCommand(perform: shell.windows.isEmpty ? nil : { shell.close() })
        .environmentObject(shell)
    }
}

struct LoginView: View {
    @EnvironmentObject private var app: AppState
    @EnvironmentObject private var shell: Shell
    @ObservedObject private var brand = Brand.shared
    @Environment(\.layer) private var layer
    @State private var code: PairCode?
    @State private var locked = false // a children's profile is on: the parents' PIN first
    @State private var pin: String?
    @State private var given: PairCode? // the code the PIN's own request got
    @State private var telegram: API.TgState? // the server's bot
    @State private var signing = false // making an account of one's own
    @State private var again = "" // the password once more
    @State private var visitors = false // the setup's guest login
    @State private var pairError = ""
    @State private var name = ""
    @State private var password = ""
    @State private var error = ""
    @State private var busy = false

    var body: some View {
        HStack(alignment: .center, spacing: rem(4)) {
            form.frame(width: rem(30)).focusSection()
            if !setup { pairing.frame(width: rem(30), alignment: .leading).focusSection() }
        }
        .task { await brand.load() }
        .task {
            if setup {
                if name.isEmpty { name = "admin" }
                return
            }
            guard let t = try? await API.shared.telegram() else { return }
            // the bot's answer comes after the name took the focus: its button takes it, unless the viewer has moved
            if t.on, !signing, name.isEmpty { layer?.restart() }
            telegram = t
        }
        .task(id: shell.windows.isEmpty) { if shell.windows.isEmpty, !setup { await pair() } }
    }

    private var setup: Bool { app.auth?.setup == true }
    private var bot: Bool { telegram?.on == true }

    private var form: some View {
        VStack(alignment: .leading, spacing: rem(bot || signing || setup ? 0.7 : 1)) {
            HStack(spacing: rem(1)) {
                Logo(size: 3)
                brand.text.font(.kg(1.65, 800)).kerning(-rem(0.05)).lineLimit(1)
            }
            .padding(.bottom, rem(0.5))
            if setup { first } else if signing { fresh } else {
                known
                WidePill(text: "Другой сервер") { shell.open { ServerWindow() } }
                Text("Сервер: " + (API.shared.base.host ?? "")).font(.kg(0.9)).foregroundStyle(Color.muted)
            }
        }
    }

    private func title(_ t: String) -> some View { Text(t).font(.kg(2, 700)) }
    private func hint(_ t: String) -> some View { Text(t).font(.kg(0.92)).foregroundStyle(Color.muted).fixedSize(horizontal: false, vertical: true) }
    @ViewBuilder private var wrong: some View { if !error.isEmpty { Text(error).foregroundStyle(Color.bad).fixedSize(horizontal: false, vertical: true) } }
    private var typed: String { name.trimmingCharacters(in: .whitespaces) }

    @ViewBuilder private var known: some View {
        let guest = app.auth?.guest == true, signup = app.auth?.signup == true
        title("Вход")
        if bot {
            WidePill(text: "Войти через Telegram", primary: true, start: true) {
                shell.open { TgWait(title: "Вход через Telegram", start: { try await API.shared.telegramCode(pin: $0) }, poll: "/api/auth/telegram/") { Task { await app.start() } } }
            }
            hint("Нет аккаунта? " + (telegram?.auto == true ? "Войдите через Telegram, и он появится сам." : "Войдите через Telegram — администратор одобрит заявку, и аккаунт появится сам."))
            HStack(spacing: rem(1)) {
                Rectangle().fill(Color.surface2).frame(height: 2)
                Text("или по паролю").foregroundStyle(Color.muted).fixedSize()
                Rectangle().fill(Color.surface2).frame(height: 2)
            }
        }
        if telegram?.down == true {
            hint("Вход через Telegram временно не работает. Войдите по паролю" + (guest ? " или гостем" : "") + (signup ? (guest ? ", " : " ") + "либо создайте аккаунт" : "") + ".")
        }
        Field(text: $name, hint: "Имя", width: 30, start: !bot)
        Field(text: $password, hint: "Пароль", secret: true, width: 30)
        wrong
        WidePill(text: busy ? "…" : "Войти", primary: !bot) {
            guard !name.isEmpty, !password.isEmpty else { return }
            enter { try await API.shared.login(typed, password) }
        }
        if signup { WidePill(text: "Создать аккаунт") { sign(true) } }
        if guest { WidePill(text: "Войти гостем") { enter { try await visit() } } }
    }

    @ViewBuilder private var fresh: some View {
        title("Новый аккаунт")
        Field(text: $name, hint: "Имя: буквы и цифры, без пробелов", width: 30, start: true)
        Field(text: $password, hint: "Пароль (от 8 символов)", secret: true, width: 30)
        Field(text: $again, hint: "Пароль ещё раз", secret: true, width: 30)
        wrong
        WidePill(text: busy ? "…" : "Создать аккаунт", primary: true) { twice { try await API.shared.signup(typed, password) } }
        WidePill(text: "Назад") { sign(false) }
        hint("Запомните пароль: восстановить его сможет только администратор. Telegram можно привязать позже: «Настройки» → «Telegram».")
        hint("Уже входили через Telegram? Новый аккаунт будет отдельным, без вашей истории и закладок.")
    }

    /// The server's first visit: the admin's password.
    @ViewBuilder private var first: some View {
        if app.auth?.setup_allowed != true {
            title("KinoGo ещё не настроен")
            hint("Откройте его из домашней сети и задайте пароль администратора — тогда здесь можно будет войти.")
            WidePill(text: "Повторить", primary: true, start: true) { Task { await app.start() } }
            WidePill(text: "Другой сервер") { shell.open { ServerWindow() } }
        } else {
            title("Администратор")
            hint("Им входят и управляют пользователями. Дома устройства пускаются без пароля.")
            Field(text: $name, hint: "Имя", width: 30)
            Field(text: $password, hint: "Пароль (от 6 символов)", secret: true, width: 30, start: true)
            Field(text: $again, hint: "Ещё раз", secret: true, width: 30)
            ToggleRow(name: "Гостевой вход", descr: "Без пароля, только публичные трекеры", on: visitors) { visitors = $0 }
            wrong
            WidePill(text: busy ? "…" : "Готово", primary: true) { twice { try await API.shared.setup(typed, password, guest: visitors) } }
            WidePill(text: "Другой сервер") { shell.open { ServerWindow() } }
        }
    }

    private func sign(_ on: Bool) {
        layer?.forget() // the button pressed is gone: the form's first place takes the focus
        signing = on
        error = ""
        password = ""
        again = ""
    }

    private func twice(_ how: @escaping () async throws -> Void) {
        if password != again { error = "Пароли не совпадают" } else { enter(how) }
    }

    /// A guest; out of a children's profile with the parents' PIN.
    private func visit() async throws {
        do { try await API.shared.guest() } catch {
            guard error.needsPin else { throw error }
            shell.open { PinWindow(note: "Выйти из детского профиля и войти гостем") { p in
                try await API.shared.guest(pin: p)
                Task { await app.start() }
            } }
            throw CancellationError() // not in yet, and nothing to say
        }
    }

    private var pairing: some View {
        VStack(alignment: .leading, spacing: rem(1.2)) {
            if locked {
                Text("Войти с телефона").font(.kg(1.5, 700))
                Text("Здесь детский профиль: код для входа — с родительским PIN.").foregroundStyle(Color.muted).fixedSize(horizontal: false, vertical: true)
                Pill(text: "Ввести PIN") {
                    shell.open { PinWindow(note: "Выйти из детского профиля: войти с телефона") { p in
                        given = try await API.shared.pair(pin: p)
                        pin = p
                        locked = false
                    } }
                }
            } else { showing }
        }
    }

    @ViewBuilder private var showing: some View {
        ZStack {
            RoundedRectangle(cornerRadius: rem(1.2)).fill(.white)
            if let code, let q = QR.image(API.shared.base.absoluteString + "/?pair=" + code.code) { Image(uiImage: q).interpolation(.none).resizable().padding(rem(1)) }
        }
        .frame(width: rem(16), height: rem(16)).opacity(code == nil ? 0.15 : 1)
        Text("Войти с телефона").font(.kg(1.5, 700))
        Text(pairError.isEmpty ? "Наведите камеру телефона, где вы уже вошли в \(brand.name), или введите код там: Настройки → Профиль → Мои устройства → «Подключить по коду»." : pairError)
            .foregroundStyle(Color.muted).lineSpacing(rem(0.2)).fixedSize(horizontal: false, vertical: true)
        if let code { Text(code.code.prefix(3) + " " + code.code.suffix(3)).font(.kg(2.4, 800)).kerning(rem(0.36)).monospacedDigit().foregroundStyle(Color.accent) }
    }

    private func enter(_ how: @escaping () async throws -> Void) {
        guard !busy else { return }
        busy = true
        error = ""
        Task {
            do {
                try await how()
                await app.start()
            } catch {
                if !(error is CancellationError) { self.error = error.localizedDescription }
            }
            busy = false
        }
    }

    /// The code and the wait for the phone; a code lives 10 minutes, then a new one.
    private func pair() async {
        while !Task.isCancelled, app.stage == .login {
            do {
                pairError = ""
                let c: PairCode
                if let given { c = given } else { c = try await API.shared.pair(pin: pin) }
                given = nil
                code = c
                while !Task.isCancelled, Date().timeIntervalSince1970 < c.expires - 30 {
                    try await Task.sleep(for: .seconds(2))
                    let s = (try? await API.shared.paired(c.token)) ?? "wait"
                    if s == "ok" { return await app.start() }
                    if s == "gone" { break }
                }
            } catch {
                if Task.isCancelled { return }
                code = nil
                if error.needsPin {
                    pin = nil
                    locked = true
                    return
                }
                pairError = error.localizedDescription
                try? await Task.sleep(for: .seconds(60))
            }
        }
    }
}

struct Logo: View {
    @ObservedObject private var brand = Brand.shared
    private static let image = Bundle.main.path(forResource: "logo", ofType: "png").flatMap(UIImage.init(contentsOfFile:)) ?? UIImage()
    var size: CGFloat
    var body: some View {
        Group {
            if brand.logo.isEmpty { Image(uiImage: Self.image).resizable() } else { Picture(url: URL(string: API.shared.absolute(brand.logo)), mode: .fit) } // the owner's own: whole
        }
        .frame(width: rem(size), height: rem(size)).clipShape(RoundedRectangle(cornerRadius: rem(size * 0.27)))
    }
}

/// A button as wide as its column.
struct WidePill: View {
    var text: String
    var primary = false
    var start = false
    var action: () -> Void

    var body: some View {
        Press(start: start, action: action) { on in
            Text(text).font(.kg(1.15, 600)).lineLimit(1).frame(maxWidth: .infinity).frame(height: rem(3.1))
                .foregroundStyle(on ? (primary ? .black : Color.onFocus) : primary ? Color.said : .ink)
                .background(on ? (primary ? Color.accent : .ink) : primary ? Color.accent.opacity(0.18) : .surface2, in: Capsule())
        }
    }
}

enum QR {
    static func image(_ text: String) -> UIImage? {
        let f = CIFilter.qrCodeGenerator()
        f.message = Data(text.utf8)
        f.correctionLevel = "M"
        guard let o = f.outputImage, let c = CIContext().createCGImage(o, from: o.extent) else { return nil }
        return UIImage(cgImage: c)
    }
}

/// Another KinoGo: one's own server.
struct ServerWindow: View {
    @EnvironmentObject private var app: AppState
    @EnvironmentObject private var shell: Shell
    @State private var address = API.shared.base.absoluteString
    @State private var error = ""
    @State private var busy = false

    var body: some View {
        Box(title: "Адрес сервера KinoGo", note: "Например, kino.example.com или 192.168.1.20:9118 в домашней сети", width: 44) {
            Field(text: $address, hint: "Адрес", keys: .URL, width: 44, start: true)
            if !error.isEmpty { Text(error).foregroundStyle(Color.bad).fixedSize(horizontal: false, vertical: true) }
            BoxButton(text: busy ? "Проверяю…" : "Подключиться", primary: true) {
                busy = true
                error = ""
                Task {
                    do {
                        try await API.shared.use(server: address)
                        shell.close()
                        await app.start()
                        await Brand.shared.load()
                    } catch {
                        self.error = error.localizedDescription
                    }
                    busy = false
                }
            }
            .disabled(busy)
            BoxButton(text: "Отмена") { shell.close() }
        }
    }
}

/// The server did not answer: again, or another address.
struct FailedView: View {
    @EnvironmentObject private var app: AppState
    @EnvironmentObject private var shell: Shell
    var why: String

    var body: some View {
        VStack(alignment: .leading, spacing: rem(1.2)) {
            Text("Сервер не отвечает").font(.kg(2.2, 700))
            Text(why).foregroundStyle(Color.muted).fixedSize(horizontal: false, vertical: true)
            Text(API.shared.base.absoluteString).foregroundStyle(Color.muted)
            Text("Пробую ещё раз каждые 5 секунд…").foregroundStyle(Color.muted)
            HStack(spacing: rem(0.8)) {
                Pill(text: "Повторить", primary: true, start: true) { Task { await app.start() } }
                Pill(text: "Другой сервер") { shell.open { ServerWindow() } }
            }
        }
        .frame(width: rem(50), alignment: .leading)
    }
}
