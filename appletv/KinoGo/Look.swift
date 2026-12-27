import CoreText
import SwiftUI

// The look of the client on Tizen and Android (client/src/style.css in its TV mode): its sizes, colours, font and icons.
// There the root is 1.05vw; the Apple TV's screen is 1920 points wide, so the sizes carry over as they are.

/// What of the look the viewer chose for this device (client/src/platform.ts applyLook).
@MainActor
enum Look {
    nonisolated(unsafe) static var scale: CGFloat = 1
    nonisolated(unsafe) static var beauty = true
    nonisolated(unsafe) static var step = 1 // the pictures' quality: a size down, the screen's own, a size up

    static func take(_ lib: Library) {
        scale = CGFloat(min(1.2, max(0.8, lib.setting("scale", 1.0))))
        beauty = lib.setting("beauty", true)
        step = ["low": -1, "mid": 0][lib.setting("imgQuality", "high")] ?? 1
    }

    // TMDB's sizes by the screen: the Apple TV draws two pixels a point on a 4K one
    private static let posters = ["w185", "w342", "w500", "w780", "original"], backdrops = ["w300", "w500", "w780", "w1280", "original"]
    private static let dense = UIScreen.main.scale > 1.5

    /// A poster (or a portrait) shown w rem wide.
    static func poster(_ w: CGFloat) -> String {
        let px = rem(w) * UIScreen.main.scale, own = px <= 200 ? 0 : px <= 360 ? 1 : px <= 520 ? 2 : 3
        return posters[max(0, min(posters.count - 1, own + min(0, step)))]
    }

    /// A frame w rem wide.
    static func still(_ w: CGFloat) -> String {
        let px = rem(w) * UIScreen.main.scale, own = px <= 320 ? 0 : px <= 540 ? 1 : 2
        return backdrops[max(0, own + min(0, step))]
    }

    /// A frame on the whole screen.
    static var backdrop: String { step < 0 ? "w780" : step == 0 ? "w1280" : dense ? "original" : "w1920_and_h1080_bestv2" }
    static var logo: String { step < 0 ? "w500" : dense ? "original" : "w500" }
}

func rem(_ x: CGFloat) -> CGFloat { x * 20.16 * Look.scale }

extension Color {
    init(_ hex: UInt32) { self.init(red: Double(hex >> 16 & 255) / 255, green: Double(hex >> 8 & 255) / 255, blue: Double(hex & 255) / 255) }

    /// Of the dark look and the light one; the player and the wait before it stay dark (colorScheme).
    private static func one(_ dark: UInt32, _ light: UInt32) -> Color {
        func own(_ h: UInt32) -> UIColor { UIColor(red: CGFloat(h >> 16 & 255) / 255, green: CGFloat(h >> 8 & 255) / 255, blue: CGFloat(h & 255) / 255, alpha: 1) }
        let d = own(dark), l = own(light)
        return Color(UIColor { $0.userInterfaceStyle == .light ? l : d })
    }

    static let page = one(0x0e1014, 0xf3f4f6)
    static let surface = one(0x191c22, 0xffffff)
    static let surface2 = one(0x232731, 0xe4e7ec)
    static let ink = one(0xeef0f3, 0x15181d)
    static let muted = one(0x8d95a3, 0x6b7280)
    static let accent = one(0xf2c230, 0xf0b400)
    /// The accent as a text's colour.
    static let said = one(0xf2c230, 0xa86e00)
    static let good = Color(0x4caf50)
    static let bad = Color(0xef5350)
    static let soft = one(0xcfd3da, 0x3d434d)
    static let soft2 = one(0xdde1e7, 0x2a2f37)
    static let strong = one(0xe6e8ec, 0x1d2127)
    static let window = one(0x14171c, 0xf3f4f6)
    static let windowSurface = one(0x1e222a, 0xffffff)
    static let onFocus = one(0x000000, 0xffffff)
    static let onFocusSoft = one(0x333333, 0xd6d9de)
    /// What lies thin over the page: light over the dark one, dark over the light one.
    static let veil = one(0xffffff, 0x000000)
}

/// Manrope, the client's own font files: variable, the Latin and the Cyrillic apart.
enum Manrope {
    private static let weightAxis = 2003265652 // 'wght'
    private static let faces: [CTFontDescriptor] = ["manrope-latin", "manrope-cyrillic"].compactMap { n in
        guard let u = Bundle.main.url(forResource: n, withExtension: "woff2"),
              let l = CTFontManagerCreateFontDescriptorsFromURL(u as CFURL) as? [CTFontDescriptor] else { return nil }
        return l.first
    }
    private static var made: [String: Font] = [:]

    static func font(_ size: CGFloat, _ weight: Int) -> Font {
        let key = "\(size)/\(weight)"
        if let f = made[key] { return f }
        let l = faces.map { CTFontDescriptorCreateCopyWithAttributes($0, [kCTFontVariationAttribute: [weightAxis: weight]] as CFDictionary) }
        guard l.count == 2 else { return .system(size: size, weight: weight >= 700 ? .bold : weight >= 600 ? .semibold : .regular) }
        let d = CTFontDescriptorCreateCopyWithAttributes(l[0], [kCTFontCascadeListAttribute: [l[1]]] as CFDictionary)
        let f = Font(CTFontCreateWithFontDescriptor(d, size, nil))
        made[key] = f
        return f
    }
}

extension Font {
    static func kg(_ size: CGFloat, _ weight: Int = 400) -> Font { Manrope.font(rem(size), weight) }
}

// MARK: icons

/// An icon of the client (client/src/ui/icons.tsx: Google's Material Icons, Apache License 2.0).
enum Sign: String {
    case play = "M8 5.14v13.72a1 1 0 0 0 1.5.86l11-6.86a1 1 0 0 0 0-1.72l-11-6.86A1 1 0 0 0 8 5.14z"
    case next = "M6 5.5v13l9.5-6.5zM16.5 5H19v14h-2.5z"
    case audio = "M12 3v10.55A4 4 0 1 0 14 17V7h4V3z"
    case subs = "M20 4H4a2 2 0 0 0-2 2v12a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2V6a2 2 0 0 0-2-2zM4 12h4v2H4zm10 6H4v-2h10zm6 0h-4v-2h4zm0-4H10v-2h10z"
    case person = "M12 12a4 4 0 1 0 0-8 4 4 0 0 0 0 8zm0 2c-2.67 0-8 1.34-8 4v2h16v-2c0-2.66-5.33-4-8-4z"
    case catalog = "M3 3h8v8H3zm10 0h8v8h-8zM3 13h8v8H3zm10 0h8v8h-8z"
    case release = "M19 3H5a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2V5a2 2 0 0 0-2-2zm-8 12H9.5v-2h-2v2H6V9h1.5v2.5h2V9H11zm7-1a1 1 0 0 1-1 1h-4V9h4a1 1 0 0 1 1 1zm-3.5-.5h2v-3h-2z"
    case torrent = "M5 20h14v-2H5zm7-18-1.4 1.4L11 3.8V14l-3.6-3.6L6 11.8 12 18l6-6.2-1.4-1.4L13 14V3.8l.4-.4z"
    case search = "M15.5 14h-.79l-.28-.27A6.47 6.47 0 0 0 16 9.5 6.5 6.5 0 1 0 9.5 16c1.61 0 3.09-.59 4.23-1.57l.27.28v.79l5 4.99L20.49 19zm-6 0C7.01 14 5 11.99 5 9.5S7.01 5 9.5 5 14 7.01 14 9.5 11.99 14 9.5 14z"
    case home = "M10 20v-6h4v6h5v-8h3L12 3 2 12h3v8z"
    case movie = "M18 4l2 4h-3l-2-4h-2l2 4h-3l-2-4H8l2 4H7L5 4H4a2 2 0 0 0-2 2v12a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2V4z"
    case tv = "M21 3H3a2 2 0 0 0-2 2v12a2 2 0 0 0 2 2h5v2h8v-2h5a2 2 0 0 0 2-2V5a2 2 0 0 0-2-2zm0 14H3V5h18z"
    case radio = "M3.24 6.15C2.51 6.43 2 7.17 2 8v12a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2V8c0-1.11-.89-2-2-2H8.3l8.26-3.34L15.88 1zM7 20a3 3 0 1 1 0-6 3 3 0 0 1 0 6zm13-8h-2v-2h-2v2H4V8h16z"
    case live = "M21 6h-7.59l3.29-3.29L16 2l-4 4-4-4-.71.71L10.59 6H3a2 2 0 0 0-2 2v12a2 2 0 0 0 2 2h18a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2zm0 14H3V8h18z"
    case cartoon = "M12 2a10 10 0 1 0 0 20 10 10 0 0 0 0-20zM8.5 8a1.5 1.5 0 1 1 0 3 1.5 1.5 0 0 1 0-3zm7 0a1.5 1.5 0 1 1 0 3 1.5 1.5 0 0 1 0-3zM12 17.5A5.5 5.5 0 0 1 6.9 14h10.2a5.5 5.5 0 0 1-5.1 3.5z"
    case star = "M12 17.27 18.18 21l-1.64-7.03L22 9.24l-7.19-.61L12 2 9.19 8.63 2 9.24l5.46 4.73L5.82 21z"
    case bookmark = "M17 3H7a2 2 0 0 0-2 2v16l7-3 7 3V5a2 2 0 0 0-2-2z"
    case bookmarkEmpty = "M17 3H7a2 2 0 0 0-2 2v16l7-3 7 3V5a2 2 0 0 0-2-2zm0 15-5-2.18L7 18V5h10z"
    case history = "M13 3a9 9 0 0 0-9 9H1l3.9 3.9L9 12H6a7 7 0 1 1 2.06 4.94l-1.42 1.42A9 9 0 1 0 13 3zm-1 5v5.4l4.3 2.6.8-1.3-3.6-2.1V8z"
    case pulse = "M3 13h4.3l2.2-5.6 4.1 12.3L17 13h4v-2h-5.3l-1.9 4.1L9.6 2.6 6 11H3z"
    case settings = "M19.14 12.94a7.6 7.6 0 0 0 0-1.88l2.03-1.58a.49.49 0 0 0 .12-.61l-1.92-3.32a.49.49 0 0 0-.59-.22l-2.39.96a7 7 0 0 0-1.62-.94l-.36-2.54a.48.48 0 0 0-.48-.41h-3.84a.47.47 0 0 0-.47.41l-.36 2.54a7.4 7.4 0 0 0-1.62.94l-2.39-.96a.48.48 0 0 0-.59.22L2.74 8.87a.47.47 0 0 0 .12.61l2.03 1.58a7.5 7.5 0 0 0 0 1.88l-2.03 1.58a.49.49 0 0 0-.12.61l1.92 3.32c.12.22.37.29.59.22l2.39-.96c.5.38 1.03.7 1.62.94l.36 2.54c.05.24.24.41.48.41h3.84c.24 0 .44-.17.47-.41l.36-2.54a7 7 0 0 0 1.62-.94l2.39.96c.22.08.47 0 .59-.22l1.92-3.32a.48.48 0 0 0-.12-.61zM12 15.6a3.6 3.6 0 1 1 0-7.2 3.6 3.6 0 0 1 0 7.2z"
    case check = "M9 16.17 4.83 12l-1.42 1.41L9 19 21 7l-1.41-1.41z"
    case mic = "M12 14a3 3 0 0 0 3-3V5a3 3 0 0 0-6 0v6a3 3 0 0 0 3 3zm5-3a5 5 0 0 1-10 0H5a7 7 0 0 0 6 6.92V21h2v-3.08A7 7 0 0 0 19 11z"
    case sort = "M16 17.01V10h-2v7.01h-3L15 21l4-3.99zM9 3 5 6.99h3V14h2V6.99h3z"
    case film = "M18 4v2h-2V4H8v2H6V4H4v16h2v-2h2v2h8v-2h2v2h2V4zM8 16H6v-2h2zm0-5H6V9h2zm10 5h-2v-2h2zm0-5h-2V9h2z"
    case info = "M12 2a10 10 0 1 0 0 20 10 10 0 0 0 0-20zm1 15h-2v-6h2zm0-8h-2V7h2z"
    case laptop = "M20 18a2 2 0 0 0 2-2V6a2 2 0 0 0-2-2H4a2 2 0 0 0-2 2v10a2 2 0 0 0 2 2H0v2h24v-2zM4 6h16v10H4z"
    case phone = "M17 1H7a2 2 0 0 0-2 2v18a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V3a2 2 0 0 0-2-2zm0 18H7V5h10z"
    case tablet = "M19 1H5a2 2 0 0 0-2 2v18a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2V3a2 2 0 0 0-2-2zm0 18H5V4h14z"

    @MainActor private static var drawn: [Sign: Path] = [:]

    @MainActor var path: Path {
        if let p = Self.drawn[self] { return p }
        let p = SVG.path(rawValue)
        Self.drawn[self] = p
        return p
    }
}

struct Icon: View {
    var sign: Sign
    var size: CGFloat // rem

    init(_ s: Sign, _ size: CGFloat) {
        sign = s
        self.size = size
    }

    var body: some View {
        sign.path.applying(CGAffineTransform(scaleX: rem(size) / 24, y: rem(size) / 24)).fill(style: FillStyle(eoFill: sign != .play && sign != .audio))
            .frame(width: rem(size), height: rem(size))
    }
}

/// An SVG path's «d» as the icons write it.
enum SVG {
    static func path(_ d: String) -> Path {
        var p = Path(), s = Array(d.utf8)[...], c = CGPoint.zero, start = CGPoint.zero, handle: CGPoint?, op = UInt8(0)
        func skip() { while let x = s.first, x == 32 || x == 44 { s.removeFirst() } }
        func number() -> CGFloat {
            skip()
            var t = "", dot = false
            while let x = s.first {
                if x == 45 || x == 43 { if !t.isEmpty { break } } else if x == 46 {
                    if dot { break }
                    dot = true
                } else if !(48...57).contains(x) { break }
                t.append(Character(UnicodeScalar(x)))
                s.removeFirst()
            }
            return CGFloat(Double(t) ?? 0)
        }
        func flag() -> Bool { // «0 1 0», «01.5»: one digit each
            skip()
            return s.popFirst() == 49
        }
        while true {
            skip()
            guard let x = s.first else { break }
            if (65...122).contains(x) {
                op = x
                s.removeFirst()
                if x | 32 == 122 {
                    p.closeSubpath()
                    c = start
                    handle = nil
                    continue
                }
            }
            let own = op >= 97, o = own ? c : .zero
            func point() -> CGPoint { let x = number(); return CGPoint(x: o.x + x, y: o.y + number()) }
            var kept: CGPoint?
            switch op | 32 {
            case 109: // m; the pairs after it are lines
                c = point()
                start = c
                p.move(to: c)
                op = own ? 108 : 76
            case 108:
                c = point()
                p.addLine(to: c)
            case 104:
                c.x = o.x + number()
                p.addLine(to: c)
            case 118:
                c.y = o.y + number()
                p.addLine(to: c)
            case 99, 115:
                let a = op | 32 == 99 ? point() : handle.map { CGPoint(x: 2 * c.x - $0.x, y: 2 * c.y - $0.y) } ?? c
                let b = point(), e = point()
                p.addCurve(to: e, control1: a, control2: b)
                kept = b
                c = e
            case 97:
                let rx = abs(number()), ry = abs(number()), turn = number() * .pi / 180
                let large = flag(), sweep = flag(), e = point()
                arc(&p, c, e, rx, ry, turn, large, sweep)
                c = e
            default: return p
            }
            handle = kept
        }
        return p
    }

    /// An ellipse's arc is a circle's, turned and stretched.
    private static func arc(_ p: inout Path, _ from: CGPoint, _ to: CGPoint, _ rx: CGFloat, _ ry: CGFloat, _ turn: CGFloat, _ large: Bool, _ sweep: Bool) {
        guard from != to, rx > 0, ry > 0 else { return p.addLine(to: to) }
        let way = CGAffineTransform(rotationAngle: turn).scaledBy(x: rx, y: ry), a = from.applying(way.inverted()), b = to.applying(way.inverted())
        let dx = b.x - a.x, dy = b.y - a.y, d = hypot(dx, dy)
        let r = max(1, d / 2), h = (r * r - d * d / 4).squareRoot() * (large == sweep ? -1 : 1)
        let m = CGPoint(x: (a.x + b.x) / 2 - dy / d * h, y: (a.y + b.y) / 2 + dx / d * h)
        p.addArc(center: m, radius: r, startAngle: .radians(atan2(a.y - m.y, a.x - m.x)), endAngle: .radians(atan2(b.y - m.y, b.x - m.x)), clockwise: !sweep, transform: way)
    }
}
