import SwiftUI

/// A release to play.
struct Launch: Identifiable {
    let id = UUID()
    var item: Item
    var release: Release
    var season: Int?
    var episode: Int?
    var file: Int?
    var fileOf: String?
    var runtime: Double = 0 // by the card, seconds
    var hash: String? // in TorrServer already
    var logo: String?
}

/// From a release to Infuse: TorrServer gets it, fills its buffer, and the player opens (client/src/screens/player.tsx
/// Launcher).
struct LaunchView: View {
    var launch: Launch
    @EnvironmentObject private var lib: Library
    @EnvironmentObject private var shell: Shell
    @Environment(\.scenePhase) private var phase
    @State private var step = 0 // the torrent, its peers, the buffer, Infuse
    @State private var stat: TorrServer.State?
    @State private var speeds: [Double] = []
    @State private var progress = 0.0
    @State private var failed: APIError?
    @State private var files: [TorrentFile] = []
    @State private var hash: String?
    @State private var file: Int?
    @State private var picked = false // by hand, from the files' list
    @State private var pulse = false
    @State private var round = 0
    @State private var handed = false
    @State private var logo: String?

    private var place: String { launch.season.map { "Сезон \($0)" + (launch.episode.map { ", серия \($0)" } ?? "") } ?? "" }

    var body: some View {
        ZStack {
            Color.black
            if Library.shared.setting("backdrops", true) { Picture(url: API.shared.image(launch.item.backdrop, Look.backdrop)).opacity(0.58) }
            LinearGradient(stops: [.init(color: Color(0x040408).opacity(0.3), location: 0), .init(color: Color(0x040408).opacity(0.58), location: 0.6), .init(color: Color(0x040408).opacity(0.82), location: 1)],
                           startPoint: .top, endPoint: .bottom)
            if !files.isEmpty {
                FilePick(item: launch.item, hash: hash ?? "", files: files, season: launch.season,
                         from: [launch.release.tracker, (launch.release.badges ?? []).prefix(3).joined(separator: " ")].filter { !$0.isEmpty }.joined(separator: " · "), asked: !place.isEmpty) { f in
                    picked = true
                    file = f
                    files = []
                    round += 1
                }
            } else { wait }
        }
        .frame(width: 1920, height: 1080)
        .foregroundStyle(Color.ink).environment(\.colorScheme, .dark) // as the player, dark in the light look too
        .task {
            logo = launch.logo
            if logo == nil, launch.item.known { logo = try? await API.shared.card(launch.item).logo }
        }
        .task(id: round) { await go() }
        // back from Infuse: to the title, not to this wait
        .onChange(of: phase) { _, p in if p == .active, handed { shell.close() } }
    }

    private var wait: some View {
        VStack(spacing: rem(0.9)) {
            mark
            Text("\(Int((progress * 100).rounded()))%").font(.kg(1.3, 800)).monospacedDigit().foregroundStyle(Color.accent).padding(.horizontal, rem(0.8)).padding(.vertical, rem(0.15)).background(.black.opacity(0.55), in: Capsule())
            if !place.isEmpty { Text(place).font(.kg(1.2)).foregroundStyle(Color.soft) }
            Badges(list: launch.release.badges ?? [])
            VStack(alignment: .leading, spacing: rem(0.35)) {
                let peers = stat?.active_peers ?? 0
                line(0, "Раздача добавлена", "Добавляю раздачу")
                line(1, "Найдено пиров: \(peers)", peers > 0 ? "Пиров: \(peers), получаю список файлов" : "Ищу пиров")
                line(2, "Готово", "Буферизация \(Int((progress * 100).rounded()))%")
                line(3, "Открыто в Infuse", "Открываю Infuse")
            }
            .font(.kg(1.1)).frame(width: rem(26), alignment: .leading).padding(.top, rem(0.6))
            HStack(spacing: rem(1.6)) {
                HStack(spacing: rem(0.4)) {
                    Circle().fill((stat?.active_peers ?? 0) > 0 ? Color.good : .accent).frame(width: rem(0.7), height: rem(0.7))
                    Text("\(stat?.active_peers ?? 0) пиров · \(stat?.connected_seeders ?? 0) сидов")
                }
                Text("▼ " + Say.speed(stat?.download_speed ?? 0))
                Text(Say.size(Int64((stat?.loaded_size ?? 0) > 0 ? stat!.loaded_size! : stat?.preloaded_bytes ?? 0)) + " загружено")
            }
            .font(.kg(1.05)).monospacedDigit().foregroundStyle(Color.soft2)
            Path { p in
                let top = max(1, speeds.max() ?? 1)
                let wide: CGFloat = rem(26) / 39, tall: CGFloat = rem(2.8), edge: CGFloat = rem(0.1)
                p.addLines(speeds.enumerated().map { n, v -> CGPoint in
                    let part = CGFloat(v / top)
                    return CGPoint(x: wide * CGFloat(n), y: tall * (1 - part) + edge)
                })
            }
            .stroke(Color.accent, lineWidth: 3).frame(width: rem(26), height: rem(3))
            Text([launch.release.tracker, launch.release.title].filter { !$0.isEmpty }.joined(separator: " · ")).font(.kg(0.9)).foregroundStyle(Color.muted).multilineTextAlignment(.center).lineLimit(3).frame(maxWidth: rem(50))
        }
    }

    /// The logo filling with the progress.
    private var mark: some View {
        ZStack {
            face.colorMultiply(Color(white: 0.5))
            face.mask(alignment: .leading) { GeometryReader { g in Rectangle().frame(width: g.size.width * progress) } }.animation(.easeOut(duration: 0.4), value: progress)
        }
        .frame(width: rem(40), height: rem(12))
        .animation(.easeInOut(duration: 1).repeatForever(autoreverses: true)) { $0.opacity(pulse ? 0.82 : 1) } // the opacity alone: the logo coming in place of the title must not repeat with it
        .onAppear { pulse = true }
    }

    @ViewBuilder private var face: some View {
        if let l = logo ?? launch.logo, !l.isEmpty { LogoPicture(path: l, wide: 40, tall: 12) } else {
            Text(launch.item.title).font(.kg(3.6, 800)).kerning(-rem(0.07)).multilineTextAlignment(.center).lineLimit(2).minimumScaleFactor(0.5)
        }
    }

    private func line(_ n: Int, _ done: String, _ doing: String) -> some View {
        HStack(spacing: 0) {
            Text(n < step ? "✓" : n == step ? "•" : "").foregroundStyle(n < step ? Color.good : .accent).frame(width: rem(1.5), alignment: .leading)
            Text(n < step ? done : doing).fontWeight(n == step ? .semibold : .regular).foregroundStyle(n < step ? Color.soft : n == step ? .ink : .white.opacity(0.35))
        }
    }

    private func go() async {
        guard files.isEmpty, !handed else { return }
        Radio.shared.stop()
        Batch.shared.stop() // TorrServer's way is the video's now
        step = 0
        progress = 0.03
        do {
            guard Infuse.installed else { throw APIError(message: "Видео показывает приложение Infuse, на этой Apple TV его нет. Установите Infuse из App Store и вернитесь сюда.", status: -1) }
            let p = try await TorrServer.shared.open(launch.release, item: launch.item, season: launch.season, episode: launch.episode, hash: hash ?? launch.hash,
                                                     file: file ?? launch.file, fileOf: file == nil ? launch.fileOf : hash) { s in
                step = 1
                tell(s)
            }
            hash = p.hash
            let fill = lib.setting("preload", true)
            step = 2
            progress = fill ? 0.2 : 1
            let places = Places(series: launch.item.isSeries, season: launch.season, episode: launch.episode, first: p.file, files: p.files, picked: picked), at = places.of(p.file)
            let ref = launch.release.source.isEmpty ? "" : launch.release.ref
            Task { await TorrServer.shared.remember(p, ref: ref) }
            let known = Known(), asking = Task { await known.ask(p, launch.item, season: at.season, episode: at.episode) }
            defer { asking.cancel() }
            let watch = Task {
                while !Task.isCancelled {
                    if let s = try? await TorrServer.shared.state(p.hash) { tell(s) }
                    try? await Task.sleep(for: .seconds(1))
                }
            }
            defer { watch.cancel() }
            if fill { try await filled(p) }
            progress = 1
            // the length and the markers: no film waits for them long
            let until = Date().addingTimeInterval(fill ? 2 : 6)
            while !known.done, Date() < until { try await Task.sleep(for: .milliseconds(100)) }
            try Task.checkCancellation()
            step = 3
            handed = true
            do {
                try await Infuse.play(launch.item, launch.release, p, places,
                                      from: !lib.setting("resume", true) ? 0 : lib.resume(launch.item, hash: p.hash, file: p.file.id, season: at.season, episode: at.episode),
                                      duration: known.length ?? launch.runtime, credits: known.credits)
            } catch {
                handed = false
                throw error
            }
        } catch let c as TorrServer.Choice {
            hash = c.hash
            files = c.files
        } catch {
            guard !Task.isCancelled else { return }
            let e = error as? APIError ?? APIError(message: error.localizedDescription, status: 0)
            if e.message.hasPrefix("TorrServer не задан") {
                shell.start(ready: { round += 1 }, closed: { shell.close() })
            } else {
                shell.open { FailedWindow(error: e) { round += 1 } }
            }
        }
    }

    /// The buffer is full enough: at 95%, when TorrServer says so, or after 30 s with nothing new. Its error fails nothing.
    private func filled(_ p: TorrServer.Playing) async throws {
        let known = Known()
        let ask = Task { if (try? await TorrServer.shared.preload(p)) != nil { known.done = true } }
        defer { ask.cancel() }
        var had = 0.0, since = Date()
        while !known.done {
            try await Task.sleep(for: .milliseconds(200))
            let now = stat?.preloaded_bytes ?? 0, all = stat?.preload_size ?? 0
            if now > had {
                had = now
                since = Date()
            }
            if (all > 0 && now / all >= 0.95) || Date().timeIntervalSince(since) > 30 { return }
        }
    }

    /// What is asked while the buffer fills.
    @MainActor
    private final class Known {
        var done = false
        var length: Double?
        var credits: Double?

        /// ffprobe reads the file once its head is in.
        func ask(_ p: TorrServer.Playing, _ i: Item, season: Int?, episode: Int?) async {
            while length == nil, !Task.isCancelled {
                length = await TorrServer.shared.duration(p.hash, p.file.id)
                if length == nil { try? await Task.sleep(for: .seconds(2)) }
            }
            if let d = length, d > 0, !Task.isCancelled { credits = (try? await API.shared.markers(i, season: season, episode: episode, duration: d))?.credits?.first }
            done = true
        }
    }

    private func tell(_ s: TorrServer.State) {
        stat = s
        speeds = (speeds + [s.download_speed ?? 0]).suffix(40)
        if step == 1 { progress = 0.05 + Double(min(s.active_peers ?? 0, 20)) / 200 }
        if step == 2, let a = s.preloaded_bytes, let b = s.preload_size, b > 0 { progress = max(progress, 0.2 + 0.8 * min(1, a / b)) }
    }
}

/// Why it did not start, and what to do (client/src/ui/errors.tsx).
private struct FailedWindow: View {
    var error: APIError
    var again: () -> Void
    @EnvironmentObject private var shell: Shell

    var body: some View {
        let x = error.status == -1 ? Trouble.Explained("Нужен Infuse", error.message, "") : Trouble.explain(error.message, status: error.status)
        Box(title: x.title, width: 44) {
            VStack(alignment: .leading, spacing: rem(0.6)) { Trouble.Said(x: x) }.fixedSize(horizontal: false, vertical: true).padding(.bottom, rem(0.4))
            if x.settings {
                BoxButton(text: "Настройки → TorrServer", start: true) {
                    leave()
                    shell.settings(.torrserver)
                }
            }
            BoxButton(text: "Выбрать другую раздачу", start: !x.settings, action: leave)
            BoxButton(text: "Ещё раз") {
                shell.close()
                again()
            }
        }
        .onExitCommand(perform: leave)
    }

    /// With the launch under it.
    private func leave() {
        shell.close()
        shell.close()
    }
}

/// A release of several videos: which one (client/src/screens/filepick.tsx).
private struct FilePick: View {
    var item: Item
    var hash: String
    var files: [TorrentFile]
    var season: Int?
    var from: String
    var asked: Bool // an episode was, and none of the names said it
    var choose: (Int) -> Void
    @EnvironmentObject private var lib: Library
    @EnvironmentObject private var shell: Shell
    @State private var known: [Int: [Episode]] = [:]
    @State private var tab: Int?

    private struct Line: Identifiable {
        var file: TorrentFile
        var s: Int, e: Int
        var episode: Episode?
        var part: Double, t: Double, d: Double, at: Double
        var id: Int { file.id }

        var bare: String { ((file.path as NSString).lastPathComponent as NSString).deletingPathExtension }
        var title: String { episode.map { "\(e). \($0.name)" } ?? (e > 0 ? "Серия \(e)" : bare) }
    }

    private var lines: [Line] {
        files.map { f in
            let s = item.isSeries ? f.season ?? season ?? 0 : 0, e = item.isSeries ? f.episode ?? 0 : 0
            let ep = known[s]?.first { $0.n == e }, w = lib.point(item, s, e, hash: hash, file: f.id)
            return Line(file: f, s: s, e: e, episode: ep, part: w.part, t: w.t, d: w.d > 0 ? w.d : Double(ep?.runtime ?? 0) * 60, at: w.at)
        }
    }

    var body: some View {
        let l = lines, tabs = Set(l.map(\.s)).sorted { ($0 == 0 ? 9999 : $0) < ($1 == 0 ? 9999 : $1) }
        let half = l.filter { $0.part > 0 && $0.part < 1 && $0.t > 30 }.max { $0.at < $1.at }, done = l.lastIndex { $0.part >= 1 }
        let next = half == nil ? done.flatMap { $0 + 1 < l.count ? l[$0 + 1] : nil } : nil
        let at = tab ?? (half ?? next)?.s ?? tabs.first ?? 0
        ScrollView(showsIndicators: false) {
            VStack(alignment: .leading, spacing: 0) {
                Text(item.title + (tabs.count == 1 && tabs[0] > 0 ? " · Сезон \(tabs[0])" : "")).font(.kg(2, 700)).padding(.bottom, rem(0.3))
                Text(["\(files.count) видео в раздаче", from].filter { !$0.isEmpty }.joined(separator: " · ")).foregroundStyle(Color.muted)
                if asked { Text("Не нашёл нужную серию по именам файлов — выберите сами").foregroundStyle(Color.muted) }
                if let x = half ?? next {
                    Pill(text: half != nil ? "Продолжить: \(x.title) с \(Say.clock(x.t))" : "Дальше: \(x.title)", sign: .play, primary: true, start: true) { choose(x.id) }
                        .padding(.top, rem(1.2)).frame(maxWidth: .infinity, alignment: .leading).focusSection()
                }
                if tabs.count > 1 {
                    Flow(gap: rem(0.5), line: rem(0.5)) {
                        ForEach(tabs, id: \.self) { n in TabPill(text: n > 0 ? "Сезон \(n)" : "Другое", note: "\(l.filter { $0.s == n }.count)", chosen: n == at) { tab = n } }
                    }
                    .padding(.top, rem(1.2)).frame(maxWidth: .infinity, alignment: .leading).focusSection()
                }
                LazyVStack(spacing: rem(0.4)) {
                    let shown = l.filter { tabs.count < 2 || $0.s == at }
                    ForEach(shown) { x in row(x, start: half == nil && next == nil && x.id == shown.first?.id) }
                }
                .padding(.top, rem(1.2)).focusSection()
            }
            .frame(width: rem(80), alignment: .leading).padding(.vertical, rem(3)).frame(maxWidth: .infinity)
        }
        .task {
            guard item.isSeries, item.known else { return }
            for s in Set(files.map { $0.season ?? season ?? 0 }) where s > 0 { known[s] = try? await API.shared.season(item, s) }
        }
    }

    private func minutes(_ s: Double) -> String { "\(max(1, Int((s / 60).rounded()))) мин" }

    private func row(_ x: Line, start: Bool) -> some View {
        Press(start: start, action: { choose(x.id) }, hold: { mark(x) }) { on in
            HStack(spacing: rem(1.2)) {
                ZStack(alignment: .bottomLeading) {
                    Color.surface2
                    if let s = x.episode?.still, !s.isEmpty { Picture(url: API.shared.image(s, Look.still(10))) } else { Picture(url: API.shared.image(item.backdrop, "w300")).opacity(0.45) }
                    if x.part > 0 { WatchBar(part: x.part) }
                }
                .frame(width: rem(10), height: rem(10) * 9 / 16).overlay(alignment: .topTrailing) { if x.part >= 1 { SeenMark(small: true).padding(rem(0.3)) } }
                .clipShape(RoundedRectangle(cornerRadius: rem(0.45)))
                VStack(alignment: .leading, spacing: rem(0.2)) {
                    Text(x.title).font(.kg(1.25, 700)).lineLimit(1)
                    if let o = x.episode?.overview, !o.isEmpty { Text(o).font(.kg(0.95)).foregroundStyle(Color.soft).lineLimit(2).multilineTextAlignment(.leading) }
                    Text(x.bare).font(.kg(0.8)).foregroundStyle(Color.muted).lineLimit(1)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                VStack(alignment: .trailing, spacing: rem(0.1)) {
                    Text(x.d > 0 ? minutes(x.d) : Say.size(x.file.size)).font(.kg(1, 700))
                    Text(x.part >= 1 ? "просмотрено" : x.part > 0 && x.d > 0 ? "осталось " + minutes(x.d - x.t) : x.d > 0 ? Say.size(x.file.size) : "").font(.kg(0.9)).foregroundStyle(Color.muted)
                }
            }
            .padding(EdgeInsets(top: rem(0.55), leading: rem(0.6), bottom: rem(0.55), trailing: rem(0.9)))
            .background(on ? Color.surface2 : .surface.opacity(0.78), in: RoundedRectangle(cornerRadius: rem(0.7)))
            .overlay { if on { RoundedRectangle(cornerRadius: rem(0.9)).strokeBorder(Color.accent, lineWidth: rem(0.2)).padding(-rem(0.2)) } }
        }
    }

    private func mark(_ x: Line) {
        shell.open {
            FileWindow(title: x.title, part: x.part, episode: x.s > 0 && x.e > 0) { on in lib.mark(item, x.s, x.e, on, hash: hash, file: x.id) }
        }
    }
}

/// A file watched, or not; one of no episode can only be forgotten (client/src/ui/watched.tsx MarkMenu).
private struct FileWindow: View {
    var title: String
    var part: Double
    var episode: Bool
    var set: (Bool) -> Void
    @EnvironmentObject private var shell: Shell

    var body: some View {
        Box(title: title) {
            if episode, part < 1 { BoxButton(text: "Отметить просмотренной", start: true, sign: .check) { done(true) } }
            if part > 0 { BoxButton(text: "Удалить из просмотренного", start: !episode || part >= 1) { done(false) } }
            if part <= 0, !episode { Text("Ещё не смотрели").foregroundStyle(Color.muted) }
        }
    }

    private func done(_ on: Bool) {
        shell.close()
        set(on)
    }
}

/// How far it was watched, along a picture's bottom.
struct WatchBar: View {
    var part: Double

    var body: some View {
        Capsule().fill(.white.opacity(0.22)).overlay(alignment: .leading) { GeometryReader { g in Rectangle().fill(part >= 1 ? Color.good : .accent).frame(width: g.size.width * part) } }
            .clipShape(Capsule()).frame(height: rem(0.3)).padding(rem(0.35))
    }
}
