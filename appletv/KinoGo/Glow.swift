import CoreImage
import SwiftUI

/// The focused title's frame, blurred and dimmed, behind the rows (client/src/main.tsx Ambient, ui/blurframe.ts). Each
/// new one comes in over the last, which stays whole under it: the change never goes through black.
@MainActor
final class Glow: ObservableObject {
    struct Frame: Identifiable {
        let id = UUID()
        let image: UIImage
    }

    static let fade = 0.7

    @Published private(set) var frames: [Frame] = [] // the last on top
    var poster = false // the poster rather than the frame
    var dim = 1.0 // how much of the shade
    private var url: URL? // the one shown or on its way
    private var task: Task<Void, Never>?

    func show(_ i: Item) {
        guard let u = (poster ? API.shared.image(i.poster, "w342") : nil) ?? API.shared.image(i.backdrop, "w300") ?? API.shared.image(i.poster, "w342"), u != url else { return }
        let was = url
        url = u
        task?.cancel()
        task = Task {
            // the first one at once, the next ones when the viewer has stopped
            try? await Task.sleep(for: .milliseconds(frames.isEmpty ? 150 : 1000))
            guard !Task.isCancelled else { return }
            guard let (d, h) = try? await API.shared.raw(URLRequest(url: u)), h.statusCode == 200, let b = await Task.detached(operation: { [dim] in Self.blur(d, dim) }).value else {
                if url == u { url = was }
                return
            }
            guard !Task.isCancelled else { return }
            let f = Frame(image: b)
            frames.append(f)
            // whole by now: the ones under it are not seen
            try? await Task.sleep(for: .seconds(Self.fade + 0.2))
            if let n = frames.firstIndex(where: { $0.id == f.id }), n > 0 { frames.removeFirst(n) }
        }
    }

    /// As the file's own numbers: no colour space in between.
    private nonisolated static let ci = CIContext(options: [.workingColorSpace: NSNull(), .outputColorSpace: NSNull()])

    /// Blurred for real, not by scaling as the web does: CoreGraphics draws a tiny picture up in squares. Then darkened,
    /// as much as brings the mean light to 20% and the brightest tenth to 30%; grain hides the steps of a dark slope.
    private nonisolated static func blur(_ d: Data, _ dim: Double) -> UIImage? {
        let w = 160, h = 90, k = CGFloat(1920 / w), size = CGRect(x: 0, y: 0, width: w, height: h)
        guard let i = UIImage(data: d)?.cgImage, let small = draw(i, w, h)?.makeImage() else { return nil }
        let soft = CIImage(cgImage: small, options: [.colorSpace: NSNull()]).clampedToExtent().applyingGaussianBlur(sigma: 8)
        guard let seen = ci.createCGImage(soft, from: size), let c = draw(seen, w, h) else { return nil }
        let (mean, bright) = lights(c)
        let keep = 1 - (1 - min(1, mean > 0 ? 0.2 / mean : 1, bright > 0 ? 0.3 / bright : 1)) * dim
        let whole = soft.applyingFilter("CIColorMatrix", parameters: [
            "inputRVector": CIVector(x: keep, y: 0, z: 0, w: 0), "inputGVector": CIVector(x: 0, y: keep, z: 0, w: 0), "inputBVector": CIVector(x: 0, y: 0, z: keep, w: 0),
        ]).transformed(by: CGAffineTransform(scaleX: k, y: k)).applyingFilter("CIDither", parameters: ["inputIntensity": 0.02])
        return ci.createCGImage(whole, from: CGRect(x: 0, y: 0, width: 1920, height: 1080), format: .RGBA8, colorSpace: CGColorSpaceCreateDeviceRGB()).map { UIImage(cgImage: $0) }
    }

    /// How light a picture is on average, 0…1.
    nonisolated static func light(_ i: UIImage) -> Double { i.cgImage.flatMap { draw($0, 32, 18) }.map { lights($0).mean } ?? 0.5 }

    /// The mean and the brightest tenth, 0…1.
    private nonisolated static func lights(_ c: CGContext) -> (mean: Double, bright: Double) {
        guard let p = c.data else { return (0, 0) }
        let b = p.bindMemory(to: UInt8.self, capacity: c.bytesPerRow * c.height), n = c.width * c.height
        var hist = [Int](repeating: 0, count: 256), sum = 0.0
        for y in 0..<c.height {
            for x in 0..<c.width {
                let o = y * c.bytesPerRow + x * 4
                let l = 0.2126 * Double(b[o]) + 0.7152 * Double(b[o + 1]) + 0.0722 * Double(b[o + 2])
                sum += l
                hist[min(255, Int(l.rounded()))] += 1
            }
        }
        var seen = 0
        for v in stride(from: 255, through: 0, by: -1) {
            seen += hist[v]
            if seen * 10 >= n { return (sum / Double(n) / 255, Double(v) / 255) }
        }
        return (0, 0)
    }

    /// The picture over the whole of a new canvas, cut at the sides that do not fit.
    private nonisolated static func draw(_ i: CGImage, _ w: Int, _ h: Int) -> CGContext? {
        guard let c = CGContext(data: nil, width: w, height: h, bitsPerComponent: 8, bytesPerRow: 0, space: CGColorSpaceCreateDeviceRGB(), bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue) else { return nil }
        let k = max(CGFloat(w) / CGFloat(i.width), CGFloat(h) / CGFloat(i.height)), iw = CGFloat(i.width) * k, ih = CGFloat(i.height) * k
        c.interpolationQuality = .high
        c.draw(i, in: CGRect(x: (CGFloat(w) - iw) / 2, y: (CGFloat(h) - ih) / 2, width: iw, height: ih))
        return c
    }
}

struct GlowView: View {
    @EnvironmentObject private var glow: Glow
    @EnvironmentObject private var shell: Shell
    @EnvironmentObject private var lib: Library
    @Environment(\.colorScheme) private var scheme

    /// The TV guide and the releases have none; a title has its own frame over this one.
    private var on: Bool {
        switch shell.top.route {
        case .live, .watch: false
        default: true
        }
    }

    var body: some View {
        ZStack {
            Color.page
            let bg = lib.setting("bg", "blur"), dim = Double(lib.setting("bgDim", 100)) / 100, light = scheme == .light
            if bg == "gradient" {
                ZStack {
                    spot(0.85, 0, 0.61, 0.5, Color(red: 1, green: 0.3, blue: 0.1).opacity(scheme == .light ? 0.12 : 0.34))
                    spot(0, 1, 0.5, 0.43, Color(red: 1, green: 0.67, blue: 0.16).opacity(scheme == .light ? 0.1 : 0.18))
                }
                .opacity(on ? 1 : 0)
            }
            ZStack {
                if bg == "blur" || bg == "poster" { ForEach(glow.frames) { Come(image: $0.image) } }
                // the shade is the page's own colour: with no frame it is not seen; a light one is denser, a dark frame
                // under dark letters hid them
                LinearGradient(stops: [.init(color: .page.opacity((light ? 0.84 : 0.72) * dim), location: 0), .init(color: .page.opacity((light ? 0.76 : 0.4) * dim), location: 0.6), .init(color: .page.opacity((light ? 0.72 : 0.3) * dim), location: 1)],
                               startPoint: .leading, endPoint: .trailing)
                LinearGradient(colors: [.page.opacity((light ? 0.2 : 0.1) * dim), .page.opacity((light ? 0.35 : 0.55) * dim)], startPoint: .top, endPoint: .bottom)
            }
            .opacity(on ? 1 : 0).animation(.easeInOut(duration: 0.3), value: on)
        }
        .frame(width: 1920, height: 1080)
        .onAppear(perform: chosen)
        .onChange(of: lib.setting("bg", "blur")) { chosen() }
        .onChange(of: lib.setting("bgDim", 100)) { chosen() }
    }

    /// A light at a place of the screen, its radii in the screen's shares.
    private func spot(_ x: CGFloat, _ y: CGFloat, _ rx: CGFloat, _ ry: CGFloat, _ c: Color) -> some View {
        RadialGradient(colors: [c, c.opacity(0)], center: .center, startRadius: 0, endRadius: 500).frame(width: 1000, height: 1000)
            .scaleEffect(x: rx * 1.92, y: ry * 1.08).position(x: 1920 * x, y: 1080 * y)
    }

    private func chosen() {
        glow.poster = lib.setting("bg", "blur") == "poster"
        glow.dim = Double(lib.setting("bgDim", 100)) / 100
    }

    private struct Come: View {
        var image: UIImage
        @State private var here = false

        var body: some View {
            Image(uiImage: image).resizable().frame(width: 1920, height: 1080).opacity(here ? 1 : 0)
                .onAppear { withAnimation(.easeInOut(duration: Glow.fade)) { here = true } }
                .transition(.identity)
        }
    }
}
