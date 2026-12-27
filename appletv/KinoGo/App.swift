import SwiftUI

@main
struct KinoGoApp: App {
    init() { Look.take(Library.shared) }

    @StateObject private var app = AppState()
    @Environment(\.scenePhase) private var phase

    var body: some Scene {
        WindowGroup {
            RootView()
                .modifier(Theme()) // inside the objects' reach: it reads the library
                .environmentObject(app)
                .environmentObject(Library.shared)
                .task { await app.start() }
                .onOpenURL { u in Task { await app.back(u) } }
                .onReceive(NotificationCenter.default.publisher(for: .kinoAuth)) { _ in Task { await app.recheck() } }
                .onChange(of: phase) { _, p in
                    Task {
                        if p == .active { await app.woke() } else { await Library.shared.flush() }
                    }
                }
        }
    }
}

/// Dark, light or the system's.
private struct Theme: ViewModifier {
    @EnvironmentObject private var lib: Library

    func body(content: Content) -> some View {
        let t = lib.setting("theme", "dark")
        return content.preferredColorScheme(t == "auto" ? nil : t == "light" ? .light : .dark)
    }
}

/// Who uses the app now.
@MainActor
final class AppState: ObservableObject {
    enum Stage: Equatable {
        case loading, login, ready
        case failed(String)
    }

    @Published var stage = Stage.loading
    @Published var auth: AuthState?
    @Published var notice: String?
    private var opened = ""
    private var waiting: URL?
    private var left: Date?

    var kids: Bool { auth?.user?.kids ?? false }

    /// quietly: what is on the screen stays till there is an answer.
    func start(quietly: Bool = false) async {
        if stage != .ready, !quietly { stage = .loading }
        do {
            let a = try await API.shared.auth()
            auth = a
            guard a.authed, let u = a.user else {
                opened = ""
                Library.shared.close()
                stage = .login
                return
            }
            let who = API.shared.base.absoluteString + "|" + u.name
            if opened != who {
                TorrServer.shared.reset()
                HomeView.forget()
                await Library.shared.open(user: u.name, guest: u.guest ?? false)
                opened = who
                left = Date()
            }
            stage = .ready
            if let u = waiting { // Infuse opened a KinoGo that tvOS had closed
                waiting = nil
                notice = Infuse.back(u)
            }
        } catch {
            let now = Stage.failed(error.localizedDescription)
            if stage != .ready, stage != now { stage = now }
        }
    }

    /// A refused request: the session is gone, or another user's.
    func recheck() async {
        guard stage == .ready else { return }
        await start()
    }

    func woke() async {
        guard stage == .ready else { return }
        // what other devices wrote; not on every short look away
        if let l = left, Date().timeIntervalSince(l) < 30 { return }
        left = Date()
        await Library.shared.refresh()
    }

    func back(_ u: URL) async {
        if stage == .ready { notice = Infuse.back(u) } else { waiting = u }
    }

    func change(to name: String, pin: String?) async throws {
        await Library.shared.flush()
        try await API.shared.change(to: name, pin: pin)
        await start()
    }

    /// Another user on this device, by the name and the password.
    func enter(_ name: String, _ password: String) async throws {
        await Library.shared.flush()
        try await API.shared.login(name, password)
        await start()
    }

    func logout(pin: String?) async throws {
        await Library.shared.flush()
        try await API.shared.logout(pin: pin)
        await start()
    }
}

struct RootView: View {
    @EnvironmentObject private var app: AppState

    var body: some View {
        ZStack {
            Color.page.ignoresSafeArea()
            switch app.stage {
            case .loading: Wait()
            case .login: Bare { LoginView() }
            case .ready: ShellView()
            case .failed(let why):
                Bare { FailedView(why: why) }.task {
                    while !Task.isCancelled {
                        try? await Task.sleep(for: .seconds(5))
                        if !Task.isCancelled { await app.start(quietly: true) }
                    }
                }
            }
        }
    }
}
