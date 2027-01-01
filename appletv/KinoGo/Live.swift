import AVFoundation
import MediaPlayer
import SwiftUI

// Live TV (client/src/screens/tv.tsx) and radio (radio.tsx).

private let favourites = "★", everything = "*"

struct ChannelsView: View {
    @EnvironmentObject private var lib: Library
    @EnvironmentObject private var shell: Shell
    @Environment(\.layer) private var layer
    @Environment(\.shown) private var shown
    @State private var groups: [String] = []
    @State private var list: [Channel] = []
    @State private var air: [String: API.OnAir] = [:]
    @State private var keys: [String] = []
    @State private var group = ""
    @State private var error = ""
    @State private var loaded = false
    @State private var picked: Channel? // told of above
    @State private var guide: [Programme] = []
    @State private var opened = false
    @State private var watching: String? // full screen, or was
    @State private var tiles = false // the focus is in them
    @StateObject private var shots = Shots()
    @FocusState private var toGroup: String?
    @FocusState private var toTile: String?

    private var fav: Set<String> { Set(lib.favourites) }
    private var previews: Bool { lib.setting("tvPreviews", false) }

    private func inside(_ g: String) -> [Channel] {
        switch g {
        case everything: return list
        case favourites: return lib.favourites.compactMap { id in list.first { $0.id == id } }
        default: return list.filter { $0.group == g }
        }
    }

    private static func name(_ g: String) -> String { g == favourites ? "★ Избранное" : g == everything ? "Все каналы" : g }

    var body: some View {
        screen.task { if !loaded { await load() } }
    }

    @ViewBuilder private var screen: some View {
        if !loaded { Page { Wait() } } else if list.isEmpty {
            Page(title: "ТВ") {
                Text(error.isEmpty ? "Каналов нет: добавьте плейлист этого устройства в Настройках → ТВ." : "Плейлист не загрузился: " + error).foregroundStyle(Color.muted).padding(.bottom, rem(1.2))
                Pill(text: "Открыть настройки", primary: true, start: true) { shell.go(.page(.television)) }
            }
            .onChange(of: shown) { _, s in if s { Task { await load() } } } // back from the settings
        } else {
            guideView.onChange(of: fav.isEmpty) { _, none in if none, group == favourites { group = groups.first ?? everything } } // its last one was taken out
        }
    }

    private var guideView: some View {
        let l = inside(group), last = lib.lastChannel.flatMap { id in l.first { $0.id == id } }, on = picked ?? last ?? l.first
        return HStack(alignment: .top, spacing: rem(1.5)) {
            ScrollView(showsIndicators: false) {
                VStack(spacing: rem(0.15)) { ForEach((fav.isEmpty ? [] : [favourites]) + groups + [everything], id: \.self) { g in category(g) } }.padding(rem(0.2)).padding(.bottom, rem(2))
            }
            .frame(width: rem(14)).focusSection()
            VStack(alignment: .leading, spacing: 0) {
                if let on { hero(on) }
                HStack(alignment: .firstTextBaseline, spacing: rem(1)) {
                    Text(Self.name(group)).font(.kg(1.3, 700))
                    Text("OK — смотреть · долгое OK — в избранное или из него").font(.kg(0.85)).foregroundStyle(Color.muted)
                }
                .padding(.top, rem(1.2)).padding(.bottom, rem(0.6)).padding(.horizontal, rem(0.2))
                ScrollViewReader { scroll in ScrollView(showsIndicators: false) {
                    LazyVGrid(columns: Array(repeating: GridItem(.fixed(rem(14.3)), spacing: rem(1)), count: 5), alignment: .leading, spacing: rem(1.1)) {
                        ForEach(Array(l.enumerated()), id: \.element.id) { n, c in tile(n + 1, c, l, start: last.map { $0.id == c.id } ?? (n == 0)) }
                    }
                    .padding(rem(0.6)).padding(.bottom, rem(3))
                }
                .id(group)
                // the last channel may be below the screen, where the tiles are not made yet
                .onAppear { if !opened, let last { DispatchQueue.main.async { scroll.scrollTo(last.id, anchor: .center) } }; opened = true }
                .onChange(of: watching) { _, id in
                    guard let id else { return }
                    scroll.scrollTo(id, anchor: .center)
                    layer?.aim = {
                        if toTile == id { return true }
                        toTile = id
                        return false
                    }
                }
                }
            }
            .focusSection() // the whole height: a step right from any group comes to the channels
        }
        .padding(EdgeInsets(top: rem(5.5), leading: rem(1.5), bottom: 0, trailing: rem(2)))
        .frame(width: 1920, height: 1080, alignment: .topLeading)
        .task(id: keys) { await follow() }
        .task(id: on?.id) {
            guide = []
            guard let on else { return }
            try? await Task.sleep(for: .milliseconds(300))
            if !Task.isCancelled, let g = try? await API.shared.guide(on.id), !Task.isCancelled { guide = g }
        }
        .onAppear {
            layer?.back = { // from the tiles to the categories first
                guard tiles else { return false }
                toGroup = group
                return true
            }
        }
        .onChange(of: group) { picked = nil }
    }

    private func category(_ g: String) -> some View {
        Press(action: {
            group = g
            lib.chose(group: g)
        }, focus: { if $0 { tiles = false } }) { on in
            HStack(spacing: rem(0.5)) {
                Text(Self.name(g)).font(.kg(1, g == group ? 600 : 400)).lineLimit(1)
                Spacer(minLength: 0)
                Text(String(inside(g).count)).font(.kg(0.8)).monospacedDigit().opacity(0.7)
            }
            .padding(.horizontal, rem(0.8)).padding(.vertical, rem(0.6)).foregroundStyle(on ? Color.onFocus : g == group ? Color.said : .muted)
            .background(on ? Color.ink : g == group ? .surface : .clear, in: RoundedRectangle(cornerRadius: rem(0.5)))
        }
        .focused($toGroup, equals: g)
    }

    private func hero(_ c: Channel) -> some View {
        let now = Date().timeIntervalSince1970, here = guide.first { $0.start <= now && $0.stop > now }, p = air[c.id]?.now ?? here
        let later = guide.filter { $0.start > now }.prefix(4)
        return HStack(alignment: .top, spacing: rem(1.8)) {
            Picture(url: c.logo.flatMap { URL(string: API.shared.absolute($0)) }, mode: .fit).id(c.id).padding(rem(1)).frame(width: rem(11), height: rem(9.1)).background(Color.veil.opacity(0.05), in: RoundedRectangle(cornerRadius: rem(0.7)))
            VStack(alignment: .leading, spacing: rem(0.35)) {
                HStack(spacing: rem(0.4)) {
                    Text(c.name).font(.kg(1, 600)).foregroundStyle(Color.muted)
                    if fav.contains(c.id) { Icon(.star, 1.1).foregroundStyle(Color.accent) }
                }
                if let p {
                    Text(p.title).font(.kg(1.6, 800)).lineLimit(1)
                    HStack(spacing: rem(0.7)) {
                        Text(Day.clock(p.start))
                        AirBar(part: p.part, height: 0.25)
                        Text(Day.clock(p.stop))
                    }
                    .font(.kg(0.9)).monospacedDigit().foregroundStyle(Color.muted).frame(maxWidth: rem(34))
                    if let d = here?.desc, !d.isEmpty { Text(d).font(.kg(0.9)).lineSpacing(rem(0.15)).foregroundStyle(Color.muted).lineLimit(2) }
                } else {
                    Text("Программы передач нет").foregroundStyle(Color.muted)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            if !later.isEmpty {
                VStack(alignment: .leading, spacing: rem(0.3)) {
                    Text("ДАЛЬШЕ").font(.kg(0.8)).kerning(rem(0.04)).foregroundStyle(Color.muted)
                    ForEach(later, id: \.start) { x in
                        HStack(spacing: rem(0.7)) {
                            Text(Day.clock(x.start)).monospacedDigit().foregroundStyle(Color.muted)
                            Text(x.title).lineLimit(1)
                        }
                        .font(.kg(0.95))
                    }
                }
                .padding(.leading, rem(1.4)).frame(width: rem(22), alignment: .leading).frame(maxHeight: .infinity, alignment: .top)
                .overlay(alignment: .leading) { Rectangle().fill(Color.surface2).frame(width: 2) }
            }
        }
        .padding(.horizontal, rem(1.4)).padding(.vertical, rem(1.2)).frame(height: rem(11.5)).background(Color.surface, in: RoundedRectangle(cornerRadius: rem(1)))
    }

    private func tile(_ n: Int, _ c: Channel, _ l: [Channel], start: Bool) -> some View {
        let p = air[c.id]?.now, mine = fav.contains(c.id)
        return Press(start: start, action: { watch(c, l) }, hold: { lib.favourite(c.id, !mine) }, focus: { if $0 {
            tiles = true
            picked = c
        } }) { on in
            VStack(alignment: .leading, spacing: rem(0.3)) {
                let shot = previews ? shots.got[c.id] : nil
                ZStack {
                    on || c.id == lib.lastChannel ? Color.surface2 : .surface
                    if let shot { Image(uiImage: shot).resizable().scaledToFill().transition(.opacity) } else if (c.logo ?? "").isEmpty { Text(c.name).font(.kg(1, 700)).foregroundStyle(Color.muted).multilineTextAlignment(.center).padding(rem(0.8)) }
                    Picture(url: c.logo.flatMap { URL(string: API.shared.absolute($0)) }, mode: .fit).padding(.horizontal, rem(shot == nil ? 1.6 : 0.3)).padding(.vertical, rem(shot == nil ? 1.1 : 0.2))
                        .frame(width: shot == nil ? nil : rem(3.6), height: shot == nil ? nil : rem(2))
                        .background { if shot != nil, !(c.logo ?? "").isEmpty { RoundedRectangle(cornerRadius: rem(0.35)).fill(.black.opacity(0.55)) } }
                        .padding(.leading, rem(shot == nil ? 0 : 0.5)).padding(.bottom, rem(shot == nil ? 0 : 0.45))
                        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: shot == nil ? .center : .bottomLeading)
                }
                .task(id: previews && shown ? shots.bucket : 0) { if previews, shown { await shots.want(c.id) } }
                .overlay(alignment: .topLeading) { Text(String(n)).font(.kg(0.75)).monospacedDigit().foregroundStyle(shot == nil ? Color.muted : .white).shadow(color: .black.opacity(shot == nil ? 0 : 1), radius: 6).padding(.leading, rem(0.5)).padding(.top, rem(0.35)) }
                .overlay(alignment: .topTrailing) { if mine { Icon(.star, 0.95).foregroundStyle(Color.accent).padding(rem(0.45)) } }
                .frame(width: rem(14.3), height: rem(14.3 * 9 / 16)).clipShape(RoundedRectangle(cornerRadius: rem(0.6)))
                .overlay { if on { RoundedRectangle(cornerRadius: rem(0.6)).strokeBorder(Color.accent, lineWidth: rem(0.22)) } }
                .scaleEffect(on ? 1.04 : 1)
                Text(c.name).font(.kg(0.95, 600)).lineLimit(1).padding(.top, rem(0.15))
                Text(p?.title ?? " ").font(.kg(0.8)).foregroundStyle(Color.muted).lineLimit(1)
                AirBar(part: p?.part ?? 0, height: 0.18)
            }
            .frame(width: rem(14.3), alignment: .leading)
        }
        .focused($toTile, equals: c.id)
    }

    private func watch(_ c: Channel, _ l: [Channel]) {
        let g = Self.name(group), a = air, k = keys
        watching = nil
        shell.open(bare: true) { ChannelPlayer(channel: c, list: l, group: g, keys: k, air: a) { watching = $0 } }
    }

    /// The playlists here (the account's and this device's), opened on the server, and the ones an admin shares.
    private func load() async {
        error = ""
        await Device.shared.load()
        var k: [String] = [], bad: [String] = []
        for p in Device.shared.playlists where p.on {
            do {
                let s = try await API.shared.openPlaylist(p.url, p.epg)
                k.append(s.key)
                if let e = s.error, !e.isEmpty { bad.append(e) }
            } catch { bad.append(error.localizedDescription) }
        }
        for s in (try? await API.shared.sharedPlaylists()) ?? [] where !k.contains(s) { k.append(s) }
        do {
            let a = k.isEmpty ? ([], []) : try await API.shared.channels(k)
            groups = a.0
            list = a.1
            let all = (fav.isEmpty ? [] : [favourites]) + groups + [everything]
            if group.isEmpty { group = lib.channelGroup ?? "" }
            if !all.contains(group) { group = all[0] }
            if list.isEmpty { error = bad.joined(separator: "; ") }
            keys = k
        } catch {
            if Task.isCancelled { return }
            self.error = error.localizedDescription
        }
        loaded = true
    }

    /// What is on: every minute, sooner while the server is still reading the guide.
    private func follow() async {
        while !keys.isEmpty, !Task.isCancelled {
            if let a = try? await API.shared.onAir(keys) { air = a }
            try? await Task.sleep(for: .seconds(air.isEmpty ? 10 : 60))
        }
    }
}

/// Frames of what the channels show, over their tiles: two are asked for at a time, only for the tiles on the screen
/// (each costs the server a piece of the stream), new ones every ten minutes.
@MainActor private final class Shots: ObservableObject {
    @Published var got: [String: UIImage] = [:]
    @Published var bucket = Shots.now
    private var at: [String: Int] = [:]
    private var running = 0
    private var line: [CheckedContinuation<Void, Never>] = []
    private static var now: Int { Int(Date().timeIntervalSince1970) / 600 }

    /// Lasts while the tile is there.
    func want(_ id: String) async {
        while !Task.isCancelled {
            bucket != Self.now ? bucket = Self.now : ()
            if at[id] != bucket {
                let b = bucket
                if running >= 2 { await withCheckedContinuation { line.append($0) } } else { running += 1 }
                let later = Task.isCancelled ? true : await ask(id, b)
                if line.isEmpty { running -= 1 } else { line.removeFirst().resume() } // the place goes to the next
                if !later { at[id] = b }
            }
            try? await Task.sleep(for: .seconds(30))
        }
    }

    /// Whether to ask again: the server takes none while a channel is playing.
    private func ask(_ id: String, _ b: Int) async -> Bool {
        var r = URLRequest(url: API.shared.url("/m/iptv/thumb/" + id.inPath, ["t": String(b)]))
        r.timeoutInterval = 8
        guard let (d, h) = try? await API.shared.raw(r) else { return Task.isCancelled }
        if h.statusCode == 503 { return true }
        if h.statusCode == 200, let i = await UIImage(data: d)?.byPreparingForDisplay() { withAnimation(.easeOut(duration: 0.3)) { got[id] = i } }
        return false
    }
}

/// How far what is on has gone.
struct AirBar: View {
    var part: Double
    var height: CGFloat

    var body: some View {
        GeometryReader { g in
            ZStack(alignment: .leading) {
                Capsule().fill(Color.gray.opacity(0.28))
                Capsule().fill(Color.accent).frame(width: g.size.width * min(1, max(0, part)))
            }
        }
        .frame(height: rem(height))
    }
}

/// A channel full screen: up and down — the next ones, OK — what is on, Back — the tiles.
struct ChannelPlayer: View {
    @State var channel: Channel
    var list: [Channel]
    var group: String
    var keys: [String]
    @State var air: [String: API.OnAir]
    var stepped: (String) -> Void // on to another channel
    @EnvironmentObject private var shell: Shell
    @StateObject private var stream = Stream()
    @State private var error = ""
    @State private var banner = true
    @State private var told = 0
    @FocusState private var on: Bool

    var body: some View {
        ZStack {
            Color.black
            StreamView(player: stream.player)
            if !error.isEmpty || stream.failed {
                Text(error.isEmpty ? "Канал не отвечает" : error).font(.kg(1.2)).multilineTextAlignment(.center).padding(rem(1))
            } else if stream.waiting { Wait() }
            if banner { plate.transition(.opacity) }
        }
        .frame(width: 1920, height: 1080)
        .foregroundStyle(Color.ink).environment(\.colorScheme, .dark)
        .focusable().focused($on).focusEffectDisabled()
        .onTapGesture { told += 1 }
        .onMoveCommand { d in
            switch d {
            case .up: step(-1)
            case .down: step(1)
            default: told += 1
            }
        }
        .onPlayPauseCommand { told += 1 }
        .task { // a view just come may not take the focus yet: a few tries
            for wait in [0, 60, 150, 300, 600] {
                try? await Task.sleep(for: .milliseconds(wait))
                if on || Task.isCancelled { return }
                on = true
            }
        }
        .onDisappear { stream.stop() }
        .task(id: channel.id) {
            told += 1
            error = ""
            do {
                let u = try await API.shared.stream(channel.id)
                guard !Task.isCancelled else { return }
                stream.play(u)
                Library.shared.watched(channel: channel.id)
            } catch {
                if !Task.isCancelled { self.error = error.localizedDescription }
            }
        }
        .task(id: told) {
            withAnimation(.easeOut(duration: 0.15)) { banner = true }
            try? await Task.sleep(for: .seconds(4.5))
            if !Task.isCancelled { withAnimation(.easeIn(duration: 0.3)) { banner = false } }
        }
        .task {
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(60))
                if let a = try? await API.shared.onAir(keys), !a.isEmpty { air = a }
            }
        }
    }

    private var plate: some View {
        let a = air[channel.id]
        return VStack {
            Spacer()
            HStack(alignment: .bottom, spacing: rem(1.8)) {
                if let l = channel.logo, !l.isEmpty { Picture(url: URL(string: API.shared.absolute(l)), mode: .fit).id(channel.id).frame(width: rem(8), height: rem(4.5)) }
                VStack(alignment: .leading, spacing: rem(0.3)) {
                    HStack(alignment: .firstTextBaseline, spacing: rem(0.7)) {
                        Text(String((list.firstIndex(of: channel) ?? 0) + 1)).font(.kg(1.2, 800)).monospacedDigit().foregroundStyle(Color.accent)
                        Text(channel.name).font(.kg(1.8, 800)).lineLimit(1)
                    }
                    if let p = a?.now {
                        line(p).font(.kg(1.1))
                        AirBar(part: p.part, height: 0.3).frame(maxWidth: rem(34)).padding(.vertical, rem(0.2))
                    }
                    if let p = a?.next { line(p).font(.kg(1.1)).foregroundStyle(Color(0xb8bec8)) }
                }
                .frame(maxWidth: rem(50), alignment: .leading)
                Spacer()
                Text(group + " · ↑ ↓ — каналы").font(.kg(0.95)).foregroundStyle(Color(0xb8bec8))
            }
            .padding(.horizontal, rem(3)).padding(.top, rem(6)).padding(.bottom, rem(2.4))
            .background(LinearGradient(colors: [.black.opacity(0), .black.opacity(0.85)], startPoint: .top, endPoint: .bottom))
        }
    }

    private func line(_ p: Programme) -> some View {
        HStack(spacing: rem(0.7)) {
            Text(Day.clock(p.start)).monospacedDigit().foregroundStyle(Color(0xb8bec8))
            Text(p.title).lineLimit(1)
        }
    }

    private func step(_ by: Int) {
        guard let n = list.firstIndex(of: channel) else { return }
        channel = list[(n + by + list.count) % list.count]
        stepped(channel.id)
    }
}

// MARK: radio

@MainActor
final class Radio: ObservableObject {
    static let shared = Radio()
    @Published private(set) var on: Station?
    @Published private(set) var failed = false
    @Published private(set) var waiting = false
    private let player = AVPlayer()
    private var watch: [NSKeyValueObservation] = []
    var list: [Station] = [] // to step through

    /// A live station has no pause: it is stopped (client/src/radio.ts).
    private init() {
        let c = MPRemoteCommandCenter.shared()
        for k in [c.pauseCommand, c.stopCommand, c.togglePlayPauseCommand] { take(k) { $0.stop() } }
        take(c.nextTrackCommand) { $0.step(1) }
        take(c.previousTrackCommand) { $0.step(-1) }
    }

    private func take(_ c: MPRemoteCommand, _ act: @escaping (Radio) -> Void) {
        c.addTarget { [weak self] _ in
            guard let self, self.on != nil else { return .noActionableNowPlayingItem } // a channel or a trailer plays
            act(self)
            return .success
        }
    }

    private func step(_ by: Int) {
        guard let on, !list.isEmpty else { return }
        let n = list.firstIndex { $0.id == on.id } ?? (by > 0 ? -1 : 0)
        play(list[(n + by + list.count) % list.count])
    }

    func play(_ s: Station) {
        guard let u = URL(string: API.shared.absolute(s.stream)) else { return }
        try? AVAudioSession.sharedInstance().setCategory(.playback)
        try? AVAudioSession.sharedInstance().setActive(true)
        failed = false
        waiting = true
        let i = Stream.item(u)
        watch = [i.observe(\.status) { [weak self] i, _ in
            if i.status == .failed { DispatchQueue.main.async { self?.failed = true } }
        }, player.observe(\.timeControlStatus) { [weak self] p, _ in
            let w = p.timeControlStatus == .waitingToPlayAtSpecifiedRate
            DispatchQueue.main.async { self?.waiting = w }
        }]
        player.replaceCurrentItem(with: i)
        player.play()
        on = s
        MPNowPlayingInfoCenter.default().nowPlayingInfo = [MPMediaItemPropertyTitle: s.title, MPMediaItemPropertyArtist: s.tooltip ?? "", MPNowPlayingInfoPropertyIsLiveStream: true]
    }

    func stop() {
        guard on != nil else { return }
        watch = []
        player.replaceCurrentItem(with: nil)
        on = nil
        MPNowPlayingInfoCenter.default().nowPlayingInfo = nil
    }
}

struct RadioView: View {
    @ObservedObject private var radio = Radio.shared
    @State private var list: [Station] = []
    @State private var genres: [String] = []
    @State private var genre = ""
    @State private var error = ""
    @State private var loaded = false
    @State private var off = false

    var body: some View {
        Page {
            if !error.isEmpty { Trouble(text: error) { Task { await load() } } } else if !loaded { Wait() } else if list.isEmpty {
                Text(off ? "Радио для вас выключено: его включает администратор (Настройки → Администрирование → Пользователи)."
                    : "Станций пока нет: администратор загружает их список в «Настройки → Администрирование → Радио сервера» (файл JSON).").foregroundStyle(Color.muted).fixedSize(horizontal: false, vertical: true)
            } else {
                if !genres.isEmpty {
                    Flow(gap: rem(0.5), line: rem(0.5)) { ForEach([""] + genres, id: \.self) { g in TabPill(text: g.isEmpty ? "Все" : g, chosen: g == genre) { genre = g } } }.padding(.bottom, rem(1.4)).focusSection()
                }
                let l = list.filter { genre.isEmpty || ($0.genres ?? []).contains(genre) }
                LazyVGrid(columns: Array(repeating: GridItem(.fixed(rem((1920 / rem(1) - 6 + 1.2) / 7 - 1.2)), spacing: rem(1.2)), count: 7), alignment: .leading, spacing: rem(1.2)) {
                    ForEach(Array(l.enumerated()), id: \.element.id) { n, s in station(s, start: radio.on.map { $0 == s } ?? (n == 0)) }
                }
                .padding(.bottom, radio.on == nil ? 0 : rem(4.6))
                .focusSection()
            }
        }
        .task { if !loaded { await load() } }
    }

    private func station(_ s: Station, start: Bool) -> some View {
        let mine = radio.on == s
        return Press(start: start, action: { mine ? radio.stop() : radio.play(s) }) { on in
            VStack(spacing: rem(0.4)) {
                ZStack {
                    if (s.logo ?? "").isEmpty { Text(s.title).font(.kg(1.2, 800)).multilineTextAlignment(.center) }
                    Picture(url: s.logo.flatMap { URL(string: API.shared.absolute($0)) }, mode: .fit)
                }
                .frame(width: rem(6.5), height: rem(6.5))
                Text((mine ? radio.failed ? "⚠ " : radio.waiting ? "… " : "" : "") + s.title).font(.kg(1.05, 700)).lineLimit(1).foregroundStyle(mine ? Color.accent : .ink)
                Text((s.tooltip ?? "") + "\n ").font(.kg(0.85)).foregroundStyle(Color.muted).multilineTextAlignment(.center).lineLimit(2, reservesSpace: true)
            }
            .padding(.horizontal, rem(0.8)).padding(.vertical, rem(1)).frame(width: rem(11.7))
            .background(mine ? Color.accent.opacity(0.1) : .surface, in: RoundedRectangle(cornerRadius: rem(0.6)))
            .overlay(alignment: .topTrailing) { if mine, !radio.failed, !radio.waiting { Equaliser().padding(.top, rem(0.7)).padding(.trailing, rem(0.8)) } }
            .ring(on)
        }
    }

    private func load() async {
        error = ""
        do {
            let a = try await API.shared.stations()
            list = a.list
            genres = a.genres
            off = a.off
            radio.list = a.list
            loaded = true
        } catch {
            if !Task.isCancelled { self.error = error.localizedDescription }
        }
    }
}

private struct Equaliser: View {
    var body: some View {
        TimelineView(.animation(minimumInterval: 1 / 20)) { t in
            HStack(alignment: .bottom, spacing: rem(0.18)) {
                ForEach([0.9, 0.7, 1.1], id: \.self) { s in
                    Capsule().fill(Color.accent).frame(width: rem(0.22), height: rem(1.1) * (0.3 + 0.7 * abs(sin(t.date.timeIntervalSinceReferenceDate * .pi / s))))
                }
            }
            .frame(height: rem(1.1), alignment: .bottom)
        }
    }
}

/// What plays, along the bottom over every screen.
struct RadioBar: View {
    @ObservedObject private var radio = Radio.shared

    var body: some View {
        if let s = radio.on {
            HStack(spacing: rem(0.9)) {
                if let l = s.logo, !l.isEmpty { Picture(url: URL(string: API.shared.absolute(l)), mode: .fit).id(s.id).frame(width: rem(2.6), height: rem(2.6)) }
                Text(s.title).font(.kg(1.1, 800))
                Text(radio.failed ? "не играет" : radio.waiting ? "подключаюсь…" : (s.tooltip ?? "").isEmpty ? "играет" : s.tooltip!).font(.kg(0.95)).foregroundStyle(Color.muted)
                Spacer()
            }
            .lineLimit(1).padding(.horizontal, rem(3)).frame(height: rem(4.6)).background(Color.surface)
            .frame(maxHeight: .infinity, alignment: .bottom)
        }
    }
}
