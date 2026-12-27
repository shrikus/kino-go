import JavaScriptCore
import SwiftUI

/// The users' pictures: DiceBear's Avataaars, drawn from "avataaars:seed" by the web client's own code (avatar.js, made
/// by make-avatar.mjs), its SVG put on a canvas here (tvOS draws none by itself).
actor Avatars {
    static let shared = Avatars()
    nonisolated(unsafe) private static let made = NSCache<NSString, UIImage>()
    private lazy var js: JSValue? = {
        guard let u = Bundle.main.url(forResource: "avatar", withExtension: "js"), let s = try? String(contentsOf: u, encoding: .utf8), let c = JSContext() else { return nil }
        c.evaluateScript(s)
        return c.objectForKeyedSubscript("avatar")
    }()

    /// The seed: the picture's own, else the name's (client/src/ui/avatar-draw.ts).
    nonisolated static func seed(_ spec: String?, _ name: String) -> String {
        if let s = spec, s.range(of: #"^[A-Za-z0-9_-]+:[A-Za-z0-9_-]+$"#, options: .regularExpression) != nil { return String(s.split(separator: ":")[1]) }
        let own = name.replacingOccurrences(of: "[^A-Za-z0-9_-]", with: "", options: .regularExpression)
        return own.isEmpty ? "kino" : own
    }

    nonisolated static func kept(_ seed: String) -> UIImage? { made.object(forKey: seed as NSString) }

    func image(_ seed: String) -> UIImage? {
        if let i = Self.kept(seed) { return i }
        guard let svg = js?.call(withArguments: [seed])?.toString(), let i = Drawing.image(svg, side: 320) else { return nil }
        Self.made.setObject(i, forKey: seed as NSString)
        return i
    }
}

struct Avatar: View {
    var spec: String?
    var name: String
    var size: CGFloat
    @State private var image: UIImage?

    var body: some View {
        let seed = Avatars.seed(spec, name), i = Avatars.kept(seed) ?? image
        ZStack {
            Circle().fill(Color.surface2)
            if let i { Image(uiImage: i).resizable() }
        }
        .frame(width: rem(size), height: rem(size))
        .task(id: seed) { image = await Avatars.shared.image(seed) }
    }
}

/// The few things of SVG an Avataaars picture is made of: groups moved, paths, rectangles, circles, two gradients.
private final class Drawing: NSObject, XMLParserDelegate {
    private struct State {
        var fill: UIColor? = .black
        var alpha: CGFloat = 1
        var even = false
        var screen = false
    }

    private struct Gradient {
        var from = CGPoint.zero, to = CGPoint.zero
        var stops: [(CGFloat, UIColor)] = []
    }

    private let c: CGContext
    private var states = [State()]
    private var skip = 0 // in metadata, a mask
    private var gradients: [String: Gradient] = [:]
    private var gradient = ""

    private init(_ c: CGContext) { self.c = c }

    static func image(_ svg: String, side: CGFloat) -> UIImage? {
        // a gradient is named before it is known: they stand at the end of their group
        let f = UIGraphicsImageRendererFormat()
        f.scale = 1
        return UIGraphicsImageRenderer(size: CGSize(width: side, height: side), format: f).image { r in
            r.cgContext.scaleBy(x: side / 280, y: side / 280)
            r.cgContext.addEllipse(in: CGRect(x: 0, y: 0, width: 280, height: 280))
            r.cgContext.clip()
            let d = Drawing(r.cgContext)
            for only in [true, false] {
                d.onlyGradients = only
                let p = XMLParser(data: Data(svg.utf8))
                p.delegate = d
                p.parse()
            }
        }
    }

    private var onlyGradients = true

    private static func number(_ s: String?) -> CGFloat { CGFloat(Double(s ?? "") ?? 0) }

    private static func color(_ s: String) -> UIColor? {
        guard s.hasPrefix("#") else { return s == "none" ? nil : .black }
        var h = String(s.dropFirst())
        if h.count == 3 { h = h.map { "\($0)\($0)" }.joined() }
        let v = UInt32(h.prefix(6), radix: 16) ?? 0
        return UIColor(red: CGFloat(v >> 16 & 255) / 255, green: CGFloat(v >> 8 & 255) / 255, blue: CGFloat(v & 255) / 255, alpha: 1)
    }

    func parser(_ p: XMLParser, didStartElement e: String, namespaceURI: String?, qualifiedName: String?, attributes a: [String: String]) {
        if skip > 0 || e == "metadata" || e == "mask" {
            skip += 1
            return
        }
        if onlyGradients {
            if e == "linearGradient" {
                gradient = a["id"] ?? ""
                gradients[gradient] = Gradient(from: CGPoint(x: Self.number(a["x1"]), y: Self.number(a["y1"])), to: CGPoint(x: Self.number(a["x2"]), y: Self.number(a["y2"])))
            } else if e == "stop", let k = Self.color(a["stop-color"] ?? "#000") {
                gradients[gradient]?.stops.append((Self.number(a["offset"]), k.withAlphaComponent(a["stop-opacity"].map(Self.number) ?? 1)))
            }
            return
        }
        c.saveGState()
        if let t = a["transform"], let l = t.range(of: "translate(") {
            let n = t[l.upperBound...].prefix { $0 != ")" }.split { $0 == " " || $0 == "," }.map { Self.number(String($0)) }
            c.translateBy(x: n.first ?? 0, y: n.count > 1 ? n[1] : 0)
        }
        var s = states[states.count - 1], fill = a["fill"] ?? ""
        if fill.hasPrefix("url(#") { fill = String(fill.dropFirst(5).dropLast()) } else if !fill.isEmpty {
            s.fill = Self.color(fill)
            fill = ""
        }
        if let o = a["fill-opacity"] ?? a["opacity"] { s.alpha *= Self.number(o) }
        if let r = a["fill-rule"] { s.even = r == "evenodd" }
        if (a["style"] ?? "").contains("screen") { s.screen = true }
        states.append(s)
        let box = CGRect(x: Self.number(a["x"]), y: Self.number(a["y"]), width: Self.number(a["width"]), height: Self.number(a["height"]))
        let path: CGPath
        switch e {
        case "path": path = SVG.path(a["d"] ?? "").cgPath
        case "rect":
            let r = min(Self.number(a["rx"]), box.width / 2, box.height / 2)
            path = CGPath(roundedRect: box, cornerWidth: r, cornerHeight: r, transform: nil)
        case "circle":
            let r = Self.number(a["r"])
            path = CGPath(ellipseIn: CGRect(x: Self.number(a["cx"]) - r, y: Self.number(a["cy"]) - r, width: 2 * r, height: 2 * r), transform: nil)
        default: return
        }
        if s.screen { c.setBlendMode(.screen) }
        c.addPath(path)
        if let g = gradients[fill], let k = CGGradient(colorsSpace: nil, colors: g.stops.map { $0.1.withAlphaComponent($0.1.cgColor.alpha * s.alpha).cgColor } as CFArray, locations: g.stops.map(\.0)) {
            c.clip(using: s.even ? .evenOdd : .winding)
            c.drawLinearGradient(k, start: g.from, end: g.to, options: [.drawsBeforeStartLocation, .drawsAfterEndLocation])
        } else if let f = s.fill {
            c.setFillColor(f.withAlphaComponent(s.alpha).cgColor)
            c.fillPath(using: s.even ? .evenOdd : .winding)
        }
    }

    func parser(_ p: XMLParser, didEndElement e: String, namespaceURI: String?, qualifiedName: String?) {
        if skip > 0 {
            skip -= 1
            return
        }
        if onlyGradients { return }
        states.removeLast()
        c.restoreGState()
    }
}
