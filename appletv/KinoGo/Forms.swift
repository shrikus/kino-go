import SwiftUI

// What the settings' pages are made of (client/src/ui/parts.tsx, the lines of screens/settings.tsx).

struct Params<Content: View>: View {
    var title = ""
    @ViewBuilder var content: Content

    var body: some View {
        VStack(alignment: .leading, spacing: rem(0.35)) {
            if !title.isEmpty { Caps(title).padding(.leading, rem(0.2)).padding(.vertical, rem(0.2)) }
            content
        }
        .frame(width: rem(60), alignment: .leading).padding(.bottom, rem(1.1))
        .focusSection()
    }
}

/// A word to the lines.
struct Hint: View {
    var text: String
    var bad = false
    init(_ t: String, bad: Bool = false) {
        text = t
        self.bad = bad
    }

    var body: some View {
        Text(text).font(.kg(0.92)).foregroundStyle(bad ? Color.bad : .muted).fixedSize(horizontal: false, vertical: true).frame(maxWidth: rem(60), alignment: .leading).padding(.leading, rem(0.2)).padding(.bottom, rem(0.4))
    }
}

struct SwitchMark: View {
    var on: Bool
    var size: CGFloat = 1

    var body: some View {
        Capsule().fill(on ? Color.accent : .surface2).overlay { if !on { Capsule().strokeBorder(Color.muted, lineWidth: 2) } }
            .overlay(alignment: on ? .trailing : .leading) { Circle().fill(on ? Color.page : .muted).padding(rem(0.2 * size)) }
            .frame(width: rem(2.6 * size), height: rem(1.45 * size))
    }
}

/// A setting: its name, its value or a switch, and what it does.
struct Param: View {
    var name: String
    var value = ""
    var on: Bool?
    var descr = ""
    var lead: (text: String, tone: Color)? // the description's first words, in a colour of their own
    var warn = false
    var alert = false // a red dot after the name
    var tone: Color?
    var speed: Double? // Mbit/s: what it is enough for
    var width: CGFloat = 60
    var start = false
    var hold: (() -> Void)?
    var action: () -> Void

    init(name: String, value: String = "", on: Bool? = nil, descr: String = "", lead: (text: String, tone: Color)? = nil, warn: Bool = false, alert: Bool = false, tone: Color? = nil, speed: Double? = nil, width: CGFloat = 60,
         start: Bool = false, hold: (() -> Void)? = nil, action: @escaping () -> Void) {
        self.name = name
        self.value = value
        self.on = on
        self.descr = descr
        self.lead = lead
        self.warn = warn
        self.alert = alert
        self.tone = tone
        self.speed = speed
        self.width = width
        self.start = start
        self.hold = hold
        self.action = action
    }

    var body: some View {
        Press(start: start, action: action, hold: hold) { f in
            HStack(spacing: rem(1.5)) {
                VStack(alignment: .leading, spacing: rem(0.2)) {
                    HStack(spacing: rem(1.5)) {
                        HStack(spacing: rem(0.6)) {
                            Text(name).font(.kg(1.15)).lineLimit(1)
                            if alert { Circle().fill(Color.bad).frame(width: rem(0.6), height: rem(0.6)) }
                        }
                        .layoutPriority(1)
                        Spacer(minLength: 0)
                        if !value.isEmpty { Text(value).font(.kg(1.05)).lineLimit(1).foregroundStyle(warn ? Color(0xff5a4e) : f ? .onFocusSoft : tone ?? .said) }
                    }
                    if lead != nil || !descr.isEmpty {
                        (Text(lead?.text ?? "").foregroundColor(f ? nil : lead?.tone) + Text(descr)).font(.kg(0.85)).multilineTextAlignment(.leading).fixedSize(horizontal: false, vertical: true)
                            .foregroundStyle(f ? Color.onFocusSoft : .muted)
                    }
                    if let speed { SpeedMarks(mbps: speed).padding(.top, rem(0.3)) }
                }
                if let on { SwitchMark(on: on) }
            }
            .padding(.horizontal, rem(1.2)).padding(.vertical, rem(0.9)).frame(width: rem(width), alignment: .leading)
            .foregroundStyle(f ? Color.onFocus : Color.ink).background(f ? Color.ink : .surface, in: RoundedRectangle(cornerRadius: rem(0.6)))
        }
    }
}

/// A line with a switch of its own beside it.
struct SwitchParam: View {
    var name: String
    var value = ""
    var descr = ""
    var warn = false
    var on: Bool
    var start = false
    var action: () -> Void
    var flip: () -> Void

    var body: some View {
        HStack(spacing: rem(0.35)) {
            Param(name: name, value: value, descr: descr, warn: warn, width: 54.65, start: start, action: action)
            Press(action: flip) { f in
                SwitchMark(on: on).frame(width: rem(5)).frame(maxHeight: .infinity).background(f ? Color.ink : .surface, in: RoundedRectangle(cornerRadius: rem(0.6)))
            }
        }
        .fixedSize(horizontal: false, vertical: true)
    }
}

/// What a link carries, with room for the peaks: remuxes in 8K and 4K, 1080p, 720p.
struct SpeedMarks: View {
    var mbps: Double

    var body: some View {
        HStack(spacing: rem(0.4)) {
            ForEach([("8K", 250.0), ("4K", 120), ("1080p", 40), ("720p", 10)], id: \.0) { q, need in
                Text(q).font(.kg(0.8, 700)).foregroundStyle(mbps >= need ? .black : Color.muted).padding(.horizontal, rem(0.45)).padding(.vertical, rem(0.08))
                    .background(mbps >= need ? Color.accent : .surface2, in: RoundedRectangle(cornerRadius: rem(0.35)))
            }
        }
    }
}

/// A setting that is on or off.
struct Toggled: View {
    var name: String
    var key: String
    var none = true
    var descr = ""
    var start = false
    @EnvironmentObject private var lib: Library

    var body: some View {
        let v = lib.setting(key, none)
        Param(name: name, on: v, descr: descr, start: start) { lib.set(key, !v) }
    }
}

/// A setting out of a few.
struct Chosen<T: Hashable>: View {
    var name: String
    var key: String
    var options: [(T, String)]
    var none: T
    var descr = ""
    var start = false
    var flips = false // OK takes the next one, no list
    var said: ((T, String) -> String)? // the value's words, where the list says more
    @EnvironmentObject private var lib: Library
    @EnvironmentObject private var shell: Shell

    var body: some View {
        let v = lib.setting(key, none)
        let n = options.firstIndex { $0.0 == v }, word = n.map { options[$0].1 } ?? "\(v)"
        Param(name: name, value: said?(v, word) ?? word, descr: descr, start: start) {
            if flips { lib.set(key, options[((n ?? -1) + 1) % options.count].0) } else { shell.pick(name, options, v) { lib.set(key, $0) } }
        }
    }
}

// MARK: windows

extension Shell {
    /// Does it and says how it went.
    func run(_ done: String = "", _ act: @escaping () async throws -> Void) {
        Task {
            do {
                try await act()
                if !done.isEmpty { say(done) }
            } catch { if !Task.isCancelled { say(error.localizedDescription) } }
        }
    }

    func pick<T: Hashable>(_ title: String, _ options: [(T, String)], _ value: T? = nil, note: String = "", _ choose: @escaping (T) -> Void) {
        open { Pick(title: title, note: note, options: options, value: value, choose: choose) }
    }

    func ask(_ title: String, _ note: String = "", yes: String, _ act: @escaping () -> Void) { open { Ask(title: title, note: note, yes: yes, action: act) } }

    /// One line to type.
    func type(_ title: String, _ value: String, hint: String = "", note: String = "", secret: Bool = false, keys: UIKeyboardType = .default, clear: String? = nil,
              _ save: @escaping (String) async throws -> Void) {
        open { Blank(title: title, note: note, entries: [Entry(id: "v", hint: hint, value: value, secret: secret, keys: keys)], clear: clear) { try await save($0["v"] ?? "") } }
    }

    /// The window of that layer, if it is still the top one.
    func close(_ l: Layer?) { if let l, windows.last?.layer === l { close() } }
}

extension Error {
    /// The server asks for the parents' PIN.
    var needsPin: Bool { (self as? APIError).map { $0.status == 403 && $0.message.contains("PIN") } ?? false }
}

struct Entry: Identifiable {
    var id: String
    var label = ""
    var hint = ""
    var value = ""
    var secret = false
    var keys = UIKeyboardType.default
    var note = ""
}

/// A window to fill in: it stays, with the reason, till the server takes it.
struct Blank: View {
    var title: String
    var note = ""
    var entries: [Entry]
    var yes = "Сохранить"
    var clear: String? // everything empty
    var save: ([String: String]) async throws -> Void
    @EnvironmentObject private var shell: Shell
    @Environment(\.layer) private var layer
    @State private var typed: [String: String] = [:]
    @State private var error = ""
    @State private var busy = false

    var body: some View {
        Box(title: title, note: note, width: 44) {
            Fit(max: 27) {
                VStack(alignment: .leading, spacing: rem(0.6)) {
                    ForEach(entries) { e in
                        if !e.label.isEmpty { Text(e.label).font(.kg(0.92)).foregroundStyle(Color.muted).padding(.leading, rem(0.4)) }
                        Field(text: Binding { typed[e.id] ?? e.value } set: { typed[e.id] = $0 }, hint: e.hint, secret: e.secret, keys: e.keys, width: 43.4, start: e.id == entries.first?.id)
                        if !e.note.isEmpty { Text(e.note).font(.kg(0.85)).foregroundStyle(Color.muted).fixedSize(horizontal: false, vertical: true).padding(.leading, rem(0.4)) }
                    }
                }
                .padding(rem(0.3))
            }
            if !error.isEmpty { Text(error).foregroundStyle(Color.bad).fixedSize(horizontal: false, vertical: true) }
            BoxButton(text: busy ? "Сохраняю…" : yes, primary: true) { go(Dictionary(uniqueKeysWithValues: entries.map { ($0.id, typed[$0.id] ?? $0.value) })) }
            if let clear { BoxButton(text: clear) { go(Dictionary(uniqueKeysWithValues: entries.map { ($0.id, "") })) } }
            BoxButton(text: "Отмена") { shell.close(layer) }
        }
    }

    private func go(_ v: [String: String]) {
        guard !busy else { return }
        busy = true
        error = ""
        Task {
            do {
                try await save(v)
                shell.close(layer)
            } catch { self.error = error.localizedDescription }
            busy = false
        }
    }
}

struct PinWindow: View {
    var note: String
    var act: (String?) async throws -> Void

    var body: some View {
        Blank(title: "Родительский PIN", note: note, entries: [Entry(id: "pin", hint: "PIN", secret: true, keys: .numberPad)], yes: "Готово") { try await act($0["pin"] ?? "") }
    }
}

/// A line of a window with a switch; it turns when the server has taken it.
struct ToggleRow: View {
    var name: String
    var descr = ""
    var off: String? // the description while it is off
    var on: Bool
    var start = false
    var flip: (Bool) async throws -> Void
    @EnvironmentObject private var shell: Shell
    @State private var turned: Bool? // here, till the one who gave it says otherwise

    var body: some View {
        let on = turned ?? on, descr = on ? descr : off ?? descr
        Press(start: start, action: { shell.run {
            try await flip(!on)
            turned = !on
        } }) { f in
            HStack(spacing: rem(1.2)) {
                VStack(alignment: .leading, spacing: rem(0.15)) {
                    Text(name).font(.kg(1.1, 600)).lineLimit(1)
                    if !descr.isEmpty { Text(descr).font(.kg(0.85)).foregroundStyle(f ? Color.onFocusSoft : .muted).multilineTextAlignment(.leading).fixedSize(horizontal: false, vertical: true) }
                }
                Spacer(minLength: 0)
                SwitchMark(on: on)
            }
            .padding(.horizontal, rem(1.1)).padding(.vertical, rem(0.7)).foregroundStyle(f ? Color.onFocus : .ink).background(f ? Color.ink : .windowSurface, in: RoundedRectangle(cornerRadius: rem(0.8)))
        }
        .onChange(of: self.on) { turned = nil }
    }
}

/// A line of a window that opens something, its value at the right.
struct MoreRow: View {
    var name: String
    var descr = ""
    var value = ""
    var start = false
    var action: () -> Void

    var body: some View {
        Press(start: start, action: action) { f in
            HStack(spacing: rem(1.2)) {
                VStack(alignment: .leading, spacing: rem(0.15)) {
                    Text(name).font(.kg(1.1, 600)).lineLimit(1)
                    if !descr.isEmpty { Text(descr).font(.kg(0.85)).foregroundStyle(f ? Color.onFocusSoft : .muted).multilineTextAlignment(.leading).fixedSize(horizontal: false, vertical: true) }
                }
                Spacer(minLength: 0)
                if !value.isEmpty { Text(value).font(.kg(1)).lineLimit(1).foregroundStyle(f ? Color.onFocusSoft : .said) }
            }
            .padding(.horizontal, rem(1.1)).padding(.vertical, rem(0.7)).foregroundStyle(f ? Color.onFocus : .ink).background(f ? Color.ink : .windowSurface, in: RoundedRectangle(cornerRadius: rem(0.8)))
        }
    }
}

/// A code for the phone's camera.
struct Code: View {
    var text: String
    var size: CGFloat = 13

    var body: some View {
        ZStack {
            RoundedRectangle(cornerRadius: rem(1)).fill(.white)
            if let q = QR.image(text) { Image(uiImage: q).interpolation(.none).resizable().padding(rem(0.8)) }
        }
        .frame(width: rem(size), height: rem(size))
    }
}

/// Something to read off the screen: an address, a key; a phone takes it by the code.
struct Shown: View {
    var title: String
    var note = ""
    var lines: [(String, String)]
    var code: String?
    @EnvironmentObject private var shell: Shell

    var body: some View {
        Box(title: title, note: note, width: 48) {
            HStack(alignment: .top, spacing: rem(1.6)) {
                if let code { Code(text: code) }
                VStack(alignment: .leading, spacing: rem(0.8)) {
                    ForEach(lines, id: \.0) { n, v in
                        VStack(alignment: .leading, spacing: rem(0.1)) {
                            if !n.isEmpty { Text(n).font(.kg(0.9)).foregroundStyle(Color.muted) }
                            Text(v).font(.kg(1.15, 600)).fixedSize(horizontal: false, vertical: true)
                        }
                    }
                }
            }
            BoxButton(text: "Закрыть", start: true) { shell.close() }
        }
    }
}

enum When {
    private static func text(_ t: Double, _ f: String) -> String {
        let x = DateFormatter()
        x.locale = Locale(identifier: "ru_RU")
        x.dateFormat = f
        return x.string(from: Date(timeIntervalSince1970: t))
    }

    static func day(_ t: Double) -> String { text(t, "d MMMM yyyy") + " г." }
    static func short(_ t: Double) -> String { text(t, "dd.MM.yy") }
    static func time(_ t: Double) -> String { text(t, "dd.MM.yyyy, HH:mm") }
    static func hour(_ t: Double) -> String { text(t, "d MMMM, HH:mm") }
    static func left(_ until: Double) -> Int { Int(((until - Date().timeIntervalSince1970) / 86400).rounded(.up)) }

    static func ago(_ t: Double) -> String {
        let s = Date().timeIntervalSince1970 - t
        if s < 300 { return "сейчас" }
        if s < 3600 { return "\(Int((s / 60).rounded())) мин назад" }
        if s < 86400 { return "\(Int((s / 3600).rounded())) ч назад" }
        return text(t, "d MMM")
    }
}
