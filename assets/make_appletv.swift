// Builds the Apple TV app's icon and top shelf from assets/icon-source.png: swift assets/make_appletv.swift
// The icon is the scene from edge to edge with the name on a layer of its own (tvOS moves the layers apart under the
// remote); the top shelf is the scene wide, the name large on its dark side.
import AppKit
import CoreText

let root = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent()
let brand = root.appendingPathComponent("appletv/KinoGo/Assets.xcassets/App Icon & Top Shelf Image.brandassets")
let source = NSBitmapImageRep(data: try Data(contentsOf: root.appendingPathComponent("assets/icon-source.png")))!.cgImage!
let side = CGFloat(source.width)

func font(_ size: CGFloat) -> CTFont {
    let file = root.appendingPathComponent("appletv/KinoGo/Fonts/manrope-latin.woff2")
    let d = (CTFontManagerCreateFontDescriptorsFromURL(file as CFURL) as! [CTFontDescriptor])[0]
    let bold = CTFontDescriptorCreateCopyWithAttributes(d, [kCTFontVariationAttribute: [0x77676874: 800]] as CFDictionary)
    return CTFontCreateWithFontDescriptor(bold, size, nil)
}

/// draw gets the picture with its origin at the bottom left.
func write(_ path: String, _ w: Int, _ h: Int, clear: Bool = false, _ draw: (CGContext, CGFloat, CGFloat) -> Void) throws {
    let c = CGContext(data: nil, width: w, height: h, bitsPerComponent: 8, bytesPerRow: 0, space: CGColorSpace(name: CGColorSpace.sRGB)!,
                      bitmapInfo: (clear ? CGImageAlphaInfo.premultipliedLast : .noneSkipLast).rawValue)!
    c.interpolationQuality = .high
    if !clear {
        c.setFillColor(.black)
        c.fill(CGRect(x: 0, y: 0, width: w, height: h))
    }
    draw(c, CGFloat(w), CGFloat(h))
    try NSBitmapImageRep(cgImage: c.makeImage()!).representation(using: .png, properties: [:])!.write(to: brand.appendingPathComponent(path))
}

/// The source with its square `size` wide, its left edge at x and `top` of it above the picture's top.
func scene(_ c: CGContext, _ h: CGFloat, x: CGFloat, size: CGFloat, top: CGFloat) {
    c.draw(source, in: CGRect(x: x, y: h - size + top, width: size, height: size))
}

func name(_ c: CGContext, x: CGFloat, y: CGFloat, size: CGFloat) {
    let t = NSAttributedString(string: "KinoGo", attributes: [.font: font(size), .foregroundColor: NSColor.white, .kern: -size * 0.03])
    c.textPosition = CGPoint(x: x, y: y)
    CTLineDraw(CTLineCreateWithAttributedString(t), c)
}

for (dir, sizes) in [("App Icon.imagestack", [(1, 400, 240), (2, 800, 480)]), ("App Icon - App Store.imagestack", [(1, 1280, 768)])] {
    for (n, w, h) in sizes {
        try write("\(dir)/Back.imagestacklayer/Content.imageset/\(n)x.png", w, h) { c, w, h in scene(c, h, x: 0, size: w, top: w * 0.17) }
        try write("\(dir)/Front.imagestacklayer/Content.imageset/\(n)x.png", w, h, clear: true) { c, w, h in name(c, x: w * 0.08, y: h * 0.74, size: h * 0.18) }
    }
}
// tvOS fills the screen with the wide one and cuts about 270 of its 2320 points off each side: the name and the doorway
// keep clear of that
for (dir, w, left, right) in [("Top Shelf Image.imageset", 1920, 0.09, 0.96), ("Top Shelf Image Wide.imageset", 2320, 0.165, 0.905)] {
    for n in [1, 2] {
        try write("\(dir)/\(n)x.png", w * n, 720 * n) { c, w, h in
            let size = h * 1.62, x = w * right - size
            scene(c, h, x: x, size: size, top: h * 0.2)
            // the scene's own left edge is not quite black: it goes into the dark
            let g = CGGradient(colorsSpace: nil, colors: [CGColor(gray: 0, alpha: 1), CGColor(gray: 0, alpha: 0)] as CFArray, locations: [0, 1])!
            c.drawLinearGradient(g, start: CGPoint(x: x, y: 0), end: CGPoint(x: x + size * 0.25, y: 0), options: [])
            name(c, x: w * left, y: h * 0.44, size: h * 0.2)
        }
    }
}
