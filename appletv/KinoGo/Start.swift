import SwiftUI

// «Как начать смотреть» (client/src/screens/start.tsx, start.ts): what a newcomer without a TorrServer sees, in plain
// words: the server's own for rent (its free day starts right here, the Telegram it asks for is linked on the way) or
// one's own.

extension Shell {
    /// address: asks for one's own right there, instead of Settings → TorrServer; ready: the free day is on; closed:
    /// however else the window went away.
    func start(address: (() -> Void)? = nil, ready: (() -> Void)? = nil, closed: (() -> Void)? = nil) { open { StartWindow(address: address, ready: ready, closed: closed) } }
}

struct RentOffer: Decodable {
    struct Plan: Decodable {
        var period: String
        var price: String
    }

    var on: Bool
    var price: String?
    var plans: [Plan]?
    var `try`: String? // how long the free access lasts, in words
}

struct StartWindow: View {
    /// What the free day is for this viewer; no: nothing is sold to them.
    private enum Way { case login, trial, used, full, active, no }

    var address: (() -> Void)?
    var ready: (() -> Void)?
    var closed: (() -> Void)?
    @EnvironmentObject private var app: AppState
    @EnvironmentObject private var shell: Shell
    @EnvironmentObject private var health: Health
    @Environment(\.layer) private var layer
    @State private var offer: RentOffer?
    @State private var me: RentMe?
    @State private var known = false
    @State private var done = false
    @State private var busy = false
    @State private var error = ""

    private var way: Way {
        guard let offer, offer.on, let u = app.auth?.user, u.kids != true else { return .no }
        if u.guest == true { return .login }
        guard let me else { return .no }
        if me.active { return .active }
        guard let s = me.sale else { return .no }
        if !(s.full ?? "").isEmpty { return .full }
        return (s.try_days ?? 0) > 0 ? .trial : .used
    }

    private var price: String {
        let p = offer?.plans?.first.map { $0.price + " за " + $0.period } ?? offer?.price ?? ""
        return p.hasSuffix(" за 1 месяц") ? String(p.dropLast(11)) + " в месяц" : p
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) { // not a group: its going away is told once
            if done {
                Box(title: "Готово, можно смотреть", width: 40) {
                    Text("Бесплатный доступ включён на всех ваших устройствах." + (ready == nil ? " Откройте любой фильм и нажмите «Смотреть»." : "")).fixedSize(horizontal: false, vertical: true)
                    BoxButton(text: ready == nil ? "Понятно" : "Смотреть", start: true, primary: true) { shell.close(layer) }
                }
            } else if known { ways } else { Box(title: "Как начать смотреть", width: 54) { Wait() } }
        }
        .task { await load() }
        .onDisappear { if done, let ready { ready() } else { closed?() } }
    }

    private var ways: some View {
        let ours = way != .no
        return Box(title: "Как начать смотреть", width: 54) {
            Text("Здесь вы выбираете фильм, а показывает его TorrServer — программа, которая превращает раздачу в видео." + (ours ? " Без неё не посмотреть. Есть два варианта:" : " Подключить её нужно один раз."))
                .lineSpacing(rem(0.2)).fixedSize(horizontal: false, vertical: true)
            HStack(alignment: .top, spacing: rem(1)) {
                if ours { card("Наш готовый") { rented } }
                card("Свой, бесплатно") { own(first: !ours) }
            }
            .fixedSize(horizontal: false, vertical: true).padding(.vertical, rem(0.4))
            BoxButton(text: "Закрыть", start: !ours && app.kids) { shell.close(layer) }
        }
    }

    private func card(_ title: String, @ViewBuilder _ content: () -> some View) -> some View {
        VStack(alignment: .leading, spacing: rem(0.6)) {
            Text(title).font(.kg(1.2, 700))
            content()
        }
        .padding(rem(1.3)).frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .background(Color.surface2, in: RoundedRectangle(cornerRadius: rem(1)))
        .focusSection()
    }

    private func text(_ t: String, muted: Bool = false) -> some View {
        Text(t).lineSpacing(rem(0.2)).foregroundStyle(muted ? Color.muted : .ink).fixedSize(horizontal: false, vertical: true)
    }

    @ViewBuilder private var rented: some View {
        let free = offer?.try ?? ""
        text("Ничего ставить не нужно: включили — и смотрите на телевизоре, телефоне и компьютере.")
        Text((!free.isEmpty && (way == .trial || way == .login) ? free + " бесплатно, потом " : "") + price).font(.kg(1.3, 700)).fixedSize(horizontal: false, vertical: true)
        switch way {
        case .full: text(me?.sale?.full ?? "", muted: true)
        case .active:
            text(me?.use == true ? "Уже включён у вас." : "Уже есть у вас, но выключен.", muted: true)
            CardButton(text: "Открыть настройки", start: true, primary: true, action: settings)
        case .used: CardButton(text: me?.until == nil ? "Купить" : "Продлить", start: true, primary: true, action: settings)
        case .trial:
            CardButton(text: busy ? "Включаю…" : "Попробовать бесплатно — " + free, start: true, primary: true, action: attempt)
            text("Платить и вводить карту не нужно. Если Telegram ещё не привязан, попросим привязать: бесплатный доступ даётся один раз.", muted: true)
        case .login:
            if !free.isEmpty {
                text("Сейчас вы зашли гостем, а бесплатный доступ включается в своём аккаунте. Войдите через Telegram — дальше покажем, что нажать.", muted: true)
                CardButton(text: "Войти и попробовать", start: true, primary: true, action: login)
            }
        case .no: EmptyView()
        }
        if !error.isEmpty { Text(error).foregroundStyle(Color.bad).fixedSize(horizontal: false, vertical: true) }
    }

    @ViewBuilder private func own(first: Bool) -> some View {
        text("Программу нужно один раз поставить на приставку, компьютер или домашний сервер. Подойдёт, если вы немного разбираетесь в технике.")
        if app.kids { text("Попросите взрослых помочь.", muted: true) } else {
            text("Инструкция: откройте на телефоне " + TorrServerPage.host + "/apps", muted: true)
            // the first place too where the other column has no button
            CardButton(text: "Уже поставили — указать адрес", start: first || way == .full || (way == .login && (offer?.try ?? "").isEmpty)) {
                guard let address else { return settings() }
                shell.close(layer)
                address()
            }
        }
    }

    private func settings() {
        shell.close(layer)
        shell.settings(.torrserver)
    }

    private func load() async {
        guard !known else { return }
        offer = try? await API.shared.get("/api/rent/offer")
        if offer?.on == true, let u = app.auth?.user, u.guest != true { me = try? await API.shared.get("/m/rent/me") }
        known = true
    }

    /// One free day per Telegram: it is linked first.
    private func attempt() {
        struct Linked: Decodable { var linked: TgPerson? }
        guard !busy else { return }
        busy = true
        error = ""
        Task {
            defer { busy = false }
            do {
                let t: Linked = try await API.shared.get("/m/telegram/me")
                guard t.linked != nil else {
                    return shell.open { TgWait(title: "Привязать Telegram", start: { _ in try await API.shared.post("/m/telegram/link", [String: String]()) }, poll: "/m/telegram/link/") { attempt() } }
                }
                try await API.shared.send("POST", "/m/rent/try", body: [String: String]())
                TorrServer.shared.reset()
                layer?.forget() // the same window with another button
                done = true
                await health.check()
            } catch { self.error = error.localizedDescription }
        }
    }

    private func login() {
        guard !busy else { return }
        busy = true
        error = ""
        StartBack.at = Date().timeIntervalSince1970
        Task {
            do { try await app.logout(pin: nil) } catch { self.error = error.localizedDescription }
            busy = false
        }
    }
}

/// A button of a card: the card is of the usual button's colour.
private struct CardButton: View {
    var text: String
    var start = false
    var primary = false
    var action: () -> Void

    var body: some View {
        Press(start: start, action: action) { on in
            Text(text).font(.kg(1.1, 600)).lineLimit(2).multilineTextAlignment(.center).padding(.horizontal, rem(1)).padding(.vertical, rem(0.85)).frame(maxWidth: .infinity)
                .foregroundStyle(on ? (primary ? .black : Color.onFocus) : primary ? Color.said : .ink)
                .background(on ? (primary ? Color.accent : .ink) : primary ? Color.accent.opacity(0.18) : .veil.opacity(0.14), in: RoundedRectangle(cornerRadius: rem(0.8)))
        }
    }
}

/// A guest sent to log in from the window: it comes back by itself after the login (an hour at most), while there is
/// still no TorrServer.
struct StartBack: ViewModifier {
    static var at: Double {
        get { UserDefaults.standard.double(forKey: "start-back") }
        set { UserDefaults.standard.set(newValue, forKey: "start-back") }
    }

    @EnvironmentObject private var app: AppState
    @EnvironmentObject private var shell: Shell
    @EnvironmentObject private var health: Health

    func body(content: Content) -> some View {
        content.onChange(of: health.torrserver) { _, works in
            guard let works, Self.at > 0, let u = app.auth?.user, u.guest != true else { return }
            let late = Date().timeIntervalSince1970 - Self.at > 3600
            Self.at = 0
            if !works, !late, health.trouble.contains("не задан") { shell.start() }
        }
    }
}
