import AVKit
import SwiftUI

/// The app's own player of streams: television and trailers. The films are Infuse's.
@MainActor
final class Stream: ObservableObject {
    @Published private(set) var waiting = true
    @Published private(set) var failed = false
    @Published private(set) var paused = false
    @Published private(set) var at = 0.0
    @Published private(set) var length = 0.0
    @Published private(set) var over = false // played to its end
    private var loops = false
    let player = AVPlayer()
    private var urls: [URL] = []
    private var watch: [NSKeyValueObservation] = []
    private var clock: Any?
    private var ended: NSObjectProtocol?
    private var late: Task<Void, Never>?

    /// The server's streams take the session's cookies.
    static func item(_ u: URL) -> AVPlayerItem {
        let ours = u.host == API.shared.base.host
        let cookies = ours ? HTTPCookieStorage.shared.cookies(for: u) ?? [] : []
        return AVPlayerItem(asset: AVURLAsset(url: u, options: cookies.isEmpty ? nil : [AVURLAssetHTTPCookiesKey: cookies]))
    }

    /// The addresses are tried in turn. quiet: behind a card, without its sound; loops: again from its start.
    func play(_ l: [URL], quiet: Bool = false, loops: Bool = false) {
        player.isMuted = quiet
        player.volume = 1
        self.loops = loops
        over = false
        if !quiet {
            Radio.shared.stop()
            try? AVAudioSession.sharedInstance().setCategory(.playback, mode: .moviePlayback)
        }
        urls = l
        failed = false
        paused = false
        if clock == nil {
            clock = player.addPeriodicTimeObserver(forInterval: CMTime(seconds: 0.5, preferredTimescale: 600), queue: .main) { [weak self] t in
                MainActor.assumeIsolated {
                    guard let self else { return }
                    self.at = t.seconds
                    let d = self.player.currentItem?.duration.seconds ?? 0
                    if d.isFinite { self.length = d }
                }
            }
        }
        attempt()
    }

    private func attempt() {
        waiting = true
        guard !urls.isEmpty else {
            failed = true
            waiting = false
            return
        }
        let i = Self.item(urls.removeFirst())
        watch = [
            i.observe(\.status) { [weak self] i, _ in if i.status == .failed { Task { @MainActor in self?.attempt() } } },
            player.observe(\.timeControlStatus) { [weak self] p, _ in
                let w = p.timeControlStatus == .waitingToPlayAtSpecifiedRate
                Task { @MainActor in self?.waiting = w }
            },
        ]
        ended.map(NotificationCenter.default.removeObserver)
        ended = NotificationCenter.default.addObserver(forName: AVPlayerItem.didPlayToEndTimeNotification, object: i, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated {
                guard let self else { return }
                if self.loops {
                    self.player.seek(to: .zero)
                    self.player.play()
                } else { self.over = true }
            }
        }
        player.replaceCurrentItem(with: i)
        player.play()
        // one that never starts (a stream without its sound's part): the next address
        late?.cancel()
        late = Task { [weak self] in
            try? await Task.sleep(for: .seconds(20))
            guard !Task.isCancelled, let self, self.player.currentItem === i, i.currentTime().seconds < 0.1, !self.paused else { return }
            self.attempt()
        }
    }

    func fadeOut() {
        guard !player.isMuted else { return }
        Task {
            for n in (0..<10).reversed() {
                player.volume = Float(n) / 10
                try? await Task.sleep(for: .milliseconds(100))
            }
        }
    }

    func toggle() {
        paused.toggle()
        if paused { player.pause() } else { player.play() }
    }

    func step(_ s: Double) { player.seek(to: CMTime(seconds: max(0, min(at + s, max(0, length - 1))), preferredTimescale: 600)) }

    func stop() {
        watch = []
        late?.cancel()
        ended.map(NotificationCenter.default.removeObserver)
        ended = nil
        if let c = clock { player.removeTimeObserver(c) }
        clock = nil
        player.pause()
        player.replaceCurrentItem(with: nil)
    }
}

/// Its picture.
struct StreamView: UIViewRepresentable {
    var player: AVPlayer
    var fill = false

    final class Box: UIView {
        override class var layerClass: AnyClass { AVPlayerLayer.self }
    }

    func makeUIView(context: Context) -> Box {
        let v = Box()
        v.backgroundColor = fill ? .clear : .black
        (v.layer as? AVPlayerLayer)?.player = player
        if fill { (v.layer as? AVPlayerLayer)?.videoGravity = .resizeAspectFill }
        return v
    }

    func updateUIView(_ v: Box, context: Context) {}
}

/// A trailer on the whole screen: OK — pause, left and right — ten seconds.
struct TrailerView: View {
    var trailer: API.Trailer
    @EnvironmentObject private var shell: Shell
    @StateObject private var stream = Stream()
    @State private var shown = Date.distantPast
    @State private var bar = false

    var body: some View {
        Press(start: true, action: { stream.failed ? shell.close() : show { stream.toggle() } }) { _ in
            ZStack(alignment: .bottom) {
                StreamView(player: stream.player)
                if stream.failed { Text("Трейлер не открылся").font(.kg(1.2)).frame(maxHeight: .infinity) } else if stream.waiting { Wait().frame(maxHeight: .infinity) }
                if (bar || stream.paused) && !stream.failed {
                    VStack(alignment: .leading, spacing: rem(0.6)) {
                        Text(trailer.name).font(.kg(1.3, 700))
                        HStack(spacing: rem(1)) {
                            Text(Say.clock(stream.at))
                            Capsule().fill(.white.opacity(0.25)).overlay(alignment: .leading) {
                                GeometryReader { g in Capsule().fill(Color.accent).frame(width: g.size.width * (stream.length > 0 ? min(1, stream.at / stream.length) : 0)) }
                            }
                            .frame(height: rem(0.35))
                            Text(Say.clock(stream.length))
                        }
                        .font(.kg(1)).monospacedDigit()
                    }
                    .padding(.horizontal, rem(3)).padding(.top, rem(4)).padding(.bottom, rem(2.4))
                    .background(LinearGradient(colors: [.clear, .black.opacity(0.85)], startPoint: .top, endPoint: .bottom))
                }
            }
            .frame(width: 1920, height: 1080).foregroundStyle(Color.ink).environment(\.colorScheme, .dark)
        }
        .onMoveCommand { d in
            if d == .left { show { stream.step(-10) } }
            if d == .right { show { stream.step(10) } }
        }
        .onPlayPauseCommand { show { stream.toggle() } }
        .onAppear { stream.play(trailer.urls) }
        .onChange(of: stream.over) { _, o in if o { shell.close() } }
        .onDisappear { stream.stop() }
    }

    private func show(_ act: () -> Void) {
        act()
        bar = true
        let now = Date()
        shown = now
        Task {
            try? await Task.sleep(for: .seconds(3))
            if shown == now { bar = false }
        }
    }
}

extension API.Trailer {
    /// With its sound's own part when it has one; the older server's.
    var urls: [URL] { ["master", "index"].map { API.shared.url("/m/ratings/kp/trailer/\(id)/\($0).m3u8") } }
}

/// The trailer behind a card: it comes when the remote has been still for a while and goes at any key
/// (client/src/screens/card.tsx).
@MainActor
final class Idle: ObservableObject {
    @Published private(set) var on = false // there, seen or not yet
    @Published private(set) var shown = false
    let stream = Stream()
    private var wait: Task<Void, Never>?
    private var gone: Task<Void, Never>?

    /// Waits again; ready tells the trailer when the time has come and nothing is in its way.
    func rest(_ seconds: Double, quiet: Bool, _ ready: @escaping () -> API.Trailer?) {
        wait?.cancel()
        guard seconds > 0 else { return }
        wait = Task {
            try? await Task.sleep(for: .seconds(seconds))
            guard !Task.isCancelled, !shown, let t = ready() else { return }
            gone?.cancel()
            on = true
            stream.play(t.urls, quiet: quiet, loops: true)
            for _ in 0..<300 { // till its first frame
                if Task.isCancelled || stream.failed { return hide() }
                if stream.at > 0.05 { break }
                try? await Task.sleep(for: .milliseconds(100))
            }
            withAnimation(.easeInOut(duration: 2)) { shown = true }
        }
    }

    func hide() {
        guard on else { return }
        withAnimation(.easeInOut(duration: 2)) { shown = false }
        stream.fadeOut()
        gone?.cancel()
        gone = Task {
            try? await Task.sleep(for: .seconds(2))
            guard !Task.isCancelled else { return }
            stream.stop()
            on = false
        }
    }

    func stop() {
        wait?.cancel()
        gone?.cancel()
        stream.stop()
        on = false
        shown = false
    }
}
