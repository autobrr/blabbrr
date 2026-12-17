import Foundation
import CoreGraphics
import CoreImage
import CoreText
import ImageIO
import CryptoKit

// Generates both the #139 WebP synthetic corpus and the #140 HEIC synthetic corpus
// natively on macOS using CoreGraphics / ImageIO / CoreImage / CoreText + cwebp / webpmux,
// with zero ImageMagick or libheif CLI dependencies.

let home = FileManager.default.homeDirectoryForCurrentUser.path
let scratchBase = ProcessInfo.processInfo.environment["BLABBRR_MACOS_SCRATCH"]
    ?? "\(home)/.cache/agent-scratch/blabbrr-uploads/macos"
let webpDir = "\(scratchBase)/webp-fixtures"
let heicDir = "\(scratchBase)/heic-fixtures"
let heicRefDir = "\(scratchBase)/heic-refs"
let tmpDir = "\(scratchBase)/_gen_tmp"

for d in [webpDir, heicDir, heicRefDir, tmpDir] {
    try FileManager.default.createDirectory(atPath: d, withIntermediateDirectories: true)
}

let srgbCS = CGColorSpace(name: CGColorSpace.sRGB)!
let p3CS = CGColorSpace(name: CGColorSpace.displayP3)!
let pqCS = CGColorSpace(name: CGColorSpace.itur_2100_PQ)!
let hlgCS = CGColorSpace(name: CGColorSpace.itur_2100_HLG)!
let extLinearP3 = CGColorSpace(name: CGColorSpace.extendedLinearDisplayP3)!

func runCmd(_ path: String, _ args: [String]) {
    let p = Process()
    p.executableURL = URL(fileURLWithPath: path)
    p.arguments = args
    let errPipe = Pipe()
    p.standardError = errPipe
    try! p.run()
    p.waitUntilExit()
    if p.terminationStatus != 0 {
        let errStr = String(data: errPipe.fileHandleForReading.readDataToEndOfFile(), encoding: .utf8) ?? ""
        fatalError("Command failed (\(p.terminationStatus)): \(path) \(args.joined(separator: " "))\n\(errStr)")
    }
}

func makeCtx(w: Int, h: Int, cs: CGColorSpace, alpha: Bool = false) -> CGContext {
    let info: UInt32 = alpha
        ? CGImageAlphaInfo.premultipliedLast.rawValue
        : CGImageAlphaInfo.noneSkipLast.rawValue
    guard let ctx = CGContext(data: nil, width: w, height: h, bitsPerComponent: 8, bytesPerRow: w * 4, space: cs, bitmapInfo: info) else {
        fatalError("Failed to create CGContext \(w)x\(h)")
    }
    // Flip to top-left origin to match standard image coordinates.
    ctx.translateBy(x: 0, y: CGFloat(h))
    ctx.scaleBy(x: 1, y: -1)
    return ctx
}

func fillRect(_ ctx: CGContext, _ x: CGFloat, _ y: CGFloat, _ w: CGFloat, _ h: CGFloat, r: CGFloat, g: CGFloat, b: CGFloat, a: CGFloat = 1.0) {
    ctx.setFillColor(CGColor(colorSpace: ctx.colorSpace!, components: [r/255.0, g/255.0, b/255.0, a])!)
    ctx.fill(CGRect(x: x, y: y, width: w, height: h))
}

func writeCGImage(_ img: CGImage, to path: String, uti: String, quality: Double? = nil, orientation: Int? = nil, extraProps: [CFString: Any] = [:]) {
    let url = URL(fileURLWithPath: path)
    guard let dest = CGImageDestinationCreateWithURL(url as CFURL, uti as CFString, 1, nil) else {
        fatalError("CGImageDestinationCreateWithURL failed for \(path) (\(uti))")
    }
    var props: [CFString: Any] = extraProps
    if let q = quality {
        props[kCGImageDestinationLossyCompressionQuality] = q
    }
    if let o = orientation {
        props[kCGImagePropertyOrientation] = o
    }
    CGImageDestinationAddImage(dest, img, props as CFDictionary)
    if !CGImageDestinationFinalize(dest) {
        fatalError("CGImageDestinationFinalize failed for \(path)")
    }
}

func applyInverseExifTransform(_ img: CGImage, orientation: Int) -> CGImage {
    // Inverse of EXIF orientation so that applying EXIF `orientation` restores `img` upright.
    // CoreGraphics draws with bottom-left origin if unflipped; handle via CIImage!
    let ci = CIImage(cgImage: img)
    let inv: CGImagePropertyOrientation
    switch orientation {
    case 1: inv = .up
    case 2: inv = .upMirrored
    case 3: inv = .down
    case 4: inv = .downMirrored
    case 5: inv = .leftMirrored
    case 6: inv = .left       // inverse of 90 CW (right) is 90 CCW (left)
    case 7: inv = .rightMirrored
    case 8: inv = .right      // inverse of 90 CCW (left) is 90 CW (right)
    default: inv = .up
    }
    let outCI = ci.oriented(inv)
    let ciCtx = CIContext(options: [.workingColorSpace: srgbCS])
    return ciCtx.createCGImage(outCI, from: outCI.extent)!
}

// ============================================================================
// Binary metadata injection helpers (matching generate-webp-fixtures.mjs)
// ============================================================================

func u16be(_ v: UInt16) -> Data { var x = v.bigEndian; return Data(bytes: &x, count: 2) }
func u32be(_ v: UInt32) -> Data { var x = v.bigEndian; return Data(bytes: &x, count: 4) }

func crc32(_ data: Data) -> UInt32 {
    var c: UInt32 = 0xffffffff
    for byte in data {
        c ^= UInt32(byte)
        for _ in 0..<8 {
            c = (c >> 1) ^ ((c & 1) != 0 ? 0xedb88320 : 0)
        }
    }
    return c ^ 0xffffffff
}

func pngChunk(_ type: String, _ payload: Data) -> Data {
    let t = Data(type.utf8)
    var body = Data()
    body.append(t)
    body.append(payload)
    var out = Data()
    out.append(u32be(UInt32(payload.count)))
    out.append(body)
    out.append(u32be(crc32(body)))
    return out
}

func jpegSeg(_ marker: UInt8, _ payload: Data) -> Data {
    var d = Data([0xff, marker])
    d.append(u16be(UInt16(payload.count + 2)))
    d.append(payload)
    return d
}

func buildExifBlob(orientation: UInt16 = 1, thumbnail: Data? = nil) -> Data {
    func ascii(_ s: String) -> Data { Data((s + "\0").utf8) }
    let imageDesc = ascii("SYNTH_TIMESTAMP_2026_11_15")
    let make = ascii("SYNTH_CAM_MAKE_BLABBRR")
    let model = ascii("SYNTH_CAM_MODEL_X99")
    let sw = ascii("SYNTH_SERIAL_9876543210")
    let dt = ascii("2026:11:15 14:22:09")

    struct Entry { let tag: UInt16; let type: UInt16; let count: UInt32; let val: Data }
    var orientVal = Data(); orientVal.append(u16be(orientation)); orientVal.append(Data([0, 0]))
    let entries = [
        Entry(tag: 0x010e, type: 2, count: UInt32(imageDesc.count), val: imageDesc),
        Entry(tag: 0x010f, type: 2, count: UInt32(make.count), val: make),
        Entry(tag: 0x0110, type: 2, count: UInt32(model.count), val: model),
        Entry(tag: 0x0112, type: 3, count: 1, val: orientVal),
        Entry(tag: 0x0131, type: 2, count: UInt32(sw.count), val: sw),
        Entry(tag: 0x0132, type: 2, count: UInt32(dt.count), val: dt),
        Entry(tag: 0x8825, type: 4, count: 1, val: Data([0, 0, 0, 0])),
    ].sorted { $0.tag < $1.tag }

    let tiffHdr = Data([0x4d, 0x4d, 0x00, 0x2a, 0x00, 0x00, 0x00, 0x08])
    var extraOffset = 8 + 2 + entries.count * 12 + 4
    var extraBlobs = Data()
    var ifd0 = Data()
    ifd0.append(u16be(UInt16(entries.count)))

    var gpsEntryPos = 0
    for e in entries {
        if e.tag == 0x8825 {
            gpsEntryPos = ifd0.count
            ifd0.append(u16be(e.tag)); ifd0.append(u16be(4)); ifd0.append(u32be(1)); ifd0.append(u32be(0))
        } else if e.val.count <= 4 {
            var padded = e.val
            while padded.count < 4 { padded.append(0) }
            ifd0.append(u16be(e.tag)); ifd0.append(u16be(e.type)); ifd0.append(u32be(e.count)); ifd0.append(padded)
        } else {
            let off = UInt32(extraOffset)
            extraBlobs.append(e.val)
            extraOffset += e.val.count
            if extraOffset % 2 == 1 { extraBlobs.append(0); extraOffset += 1 }
            ifd0.append(u16be(e.tag)); ifd0.append(u16be(e.type)); ifd0.append(u32be(e.count)); ifd0.append(u32be(off))
        }
    }
    let gpsIfdOffset = UInt32(extraOffset)
    ifd0.replaceSubrange((gpsEntryPos + 8)..<(gpsEntryPos + 12), with: u32be(gpsIfdOffset))

    func rat(_ n: UInt32, _ d: UInt32) -> Data { var r = u32be(n); r.append(u32be(d)); return r }
    var lat = Data(); lat.append(rat(59, 1)); lat.append(rat(54, 1)); lat.append(rat(5000, 100))
    var lon = Data(); lon.append(rat(10, 1)); lon.append(rat(45, 1)); lon.append(rat(800, 100))
    let alt = rat(42, 1)

    let gpsEntries: [(UInt16, UInt16, UInt32, Data?, Data?)] = [
        (0x0001, 2, 2, Data([0x4e, 0, 0, 0]), nil),
        (0x0002, 5, 3, nil, lat),
        (0x0003, 2, 2, Data([0x45, 0, 0, 0]), nil),
        (0x0004, 5, 3, nil, lon),
        (0x0005, 1, 1, Data([0, 0, 0, 0]), nil),
        (0x0006, 5, 1, nil, alt),
    ]
    let gpsSize = 2 + gpsEntries.count * 12 + 4
    var gpsDataOff = Int(gpsIfdOffset) + gpsSize
    var gpsBuf = u16be(UInt16(gpsEntries.count))
    var gpsBlobs = Data()
    for (tag, type, count, inl, blob) in gpsEntries {
        gpsBuf.append(u16be(tag)); gpsBuf.append(u16be(type)); gpsBuf.append(u32be(count))
        if let i = inl {
            gpsBuf.append(i)
        } else if let b = blob {
            gpsBuf.append(u32be(UInt32(gpsDataOff)))
            gpsBlobs.append(b)
            gpsDataOff += b.count
        }
    }
    gpsBuf.append(u32be(0))
    gpsBuf.append(gpsBlobs)

    var ifd1Offset: UInt32 = 0
    var ifd1Buf = Data()
    if let th = thumbnail, !th.isEmpty {
        ifd1Offset = UInt32(gpsDataOff)
        let thumbOff = ifd1Offset + 2 + 24 + 4
        ifd1Buf.append(u16be(2))
        ifd1Buf.append(u16be(0x0201)); ifd1Buf.append(u16be(4)); ifd1Buf.append(u32be(1)); ifd1Buf.append(u32be(thumbOff))
        ifd1Buf.append(u16be(0x0202)); ifd1Buf.append(u16be(4)); ifd1Buf.append(u32be(1)); ifd1Buf.append(u32be(UInt32(th.count)))
        ifd1Buf.append(u32be(0))
        ifd1Buf.append(th)
    }

    ifd0.append(u32be(ifd1Offset))
    var full = Data()
    full.append(tiffHdr); full.append(ifd0); full.append(extraBlobs); full.append(gpsBuf); full.append(ifd1Buf)
    return full
}

func stripJpegAppAndCom(_ jpeg: Data, keepICC: Bool = false) -> Data {
    guard jpeg.count >= 4, jpeg[0] == 0xff, jpeg[1] == 0xd8 else { return jpeg }
    var out = Data([0xff, 0xd8])
    var pos = 2
    while pos + 2 <= jpeg.count {
        guard jpeg[pos] == 0xff else { break }
        let m = jpeg[pos + 1]
        if m == 0xda {
            out.append(jpeg[pos...])
            break
        }
        if m == 0xd9 {
            out.append(contentsOf: [0xff, 0xd9])
            break
        }
        if m == 0x01 || (m >= 0xd0 && m <= 0xd8) {
            out.append(contentsOf: [0xff, m])
            pos += 2
            continue
        }
        guard pos + 4 <= jpeg.count else { break }
        let len = (Int(jpeg[pos + 2]) << 8) | Int(jpeg[pos + 3])
        guard len >= 2, pos + 2 + len <= jpeg.count else { break }
        let seg = jpeg[pos..<(pos + 2 + len)]
        let isIcc = (m == 0xe2) && seg.count > 16 && Data(seg[(pos + 4)..<(pos + 15)]) == Data("ICC_PROFILE".utf8)
        let isDrop = (m >= 0xe1 && m <= 0xef && !(keepICC && isIcc)) || m == 0xfe
        if !isDrop { out.append(seg) }
        pos += 2 + len
    }
    return out
}

func seedJpegMetadata(_ rawJpeg: Data, orientation: UInt16 = 1, keepICC: Bool = false, thumbnail: Data? = nil, extraXmp: String = "", trailing: Bool = true) -> Data {
    let base = stripJpegAppAndCom(rawJpeg, keepICC: keepICC)
    var exifPayload = Data("Exif\0\0".utf8)
    exifPayload.append(buildExifBlob(orientation: orientation, thumbnail: thumbnail))

    let xml = "<?xpacket begin=\"\" id=\"W5M0MpCehiHzreSzNTczkc9d\"?><x:xmpmeta xmlns:x=\"adobe:ns:meta/\"><rdf:RDF xmlns:rdf=\"http://www.w3.org/1999/02/22-rdf-syntax-ns#\" xmlns:dc=\"http://purl.org/dc/elements/1.1/\" xmlns:exif=\"http://ns.adobe.com/exif/1.0/\"><rdf:Description rdf:about=\"\" dc:creator=\"SYNTH_XMP_CREATOR_SECRET_LOC\" exif:GPSLatitude=\"SYNTH_GPS_XMP_59_9139_10_7522\">\(extraXmp)</rdf:Description></rdf:RDF></x:xmpmeta><?xpacket end=\"w\"?>"
    var xmpPayload = Data("http://ns.adobe.com/xap/1.0/\0".utf8)
    xmpPayload.append(Data(xml.utf8))

    let byline = Data("SYNTH_IPTC_BYLINE_ALICE".utf8)
    var iptcRec = Data([0x1c, 0x02, 0x50])
    iptcRec.append(u16be(UInt16(byline.count)))
    iptcRec.append(byline)
    let pad = (iptcRec.count % 2 == 1) ? Data([0]) : Data()
    var bim = Data("Photoshop 3.0\0".utf8)
    bim.append(Data("8BIM".utf8))
    bim.append(u16be(0x0404)); bim.append(u16be(0)); bim.append(u32be(UInt32(iptcRec.count)))
    bim.append(iptcRec); bim.append(pad)

    var out = Data(base[0..<2])
    out.append(jpegSeg(0xe1, exifPayload))
    out.append(jpegSeg(0xe1, xmpPayload))
    out.append(jpegSeg(0xed, bim))
    out.append(jpegSeg(0xfe, Data("SYNTH_JPEG_COMMENT_SECRET".utf8)))
    out.append(base[2...])
    if trailing {
        out.append(Data("SYNTH_TRAILING_MARKER_BYTES".utf8))
    }
    return out
}

func injectPngChunks(_ png: Data, chunks: [Data], trailing: Bool = true) -> Data {
    let ihdrLen = Int(png[8]) << 24 | Int(png[9]) << 16 | Int(png[10]) << 8 | Int(png[11])
    let ihdrEnd = 8 + 12 + ihdrLen
    var out = Data(png[0..<ihdrEnd])
    for c in chunks { out.append(c) }
    out.append(png[ihdrEnd...])
    if trailing { out.append(Data("SYNTH_TRAILING_MARKER_BYTES".utf8)) }
    return out
}

func seedPngMetadata(_ rawPng: Data, cicp: [UInt8]? = nil, trailing: Bool = true) -> Data {
    var chunks: [Data] = []
    if let c = cicp {
        chunks.append(pngChunk("cICP", Data(c)))
    }
    chunks.append(pngChunk("tEXt", Data("Author\0SYNTH_PNG_TEXT_SECRET".utf8)))
    chunks.append(pngChunk("iTXt", Data("Description\0\0\0en\0\0SYNTH_PNG_ITXT_SECRET".utf8)))
    chunks.append(pngChunk("tIME", Data([0x07, 0xea, 11, 15, 14, 22, 9])))
    chunks.append(pngChunk("eXIf", buildExifBlob(orientation: 1)))
    return injectPngChunks(rawPng, chunks: chunks, trailing: trailing)
}

// ============================================================================
// PART 1: Generate #139 WebP / JPEG / PNG Fixtures (including 12/24/48 MP Display P3!)
// ============================================================================
print("==> [1/2] Generating #139 WebP/JPEG/PNG fixtures in \(webpDir)...")

// Thumbnail
let thumbCtx = makeCtx(w: 64, h: 48, cs: srgbCS)
fillRect(thumbCtx, 0, 0, 64, 48, r: 204, g: 51, b: 51)
let thumbPath = "\(tmpDir)/thumb.jpg"
writeCGImage(thumbCtx.makeImage()!, to: thumbPath, uti: "public.jpeg", quality: 0.6)
let thumbData = try! Data(contentsOf: URL(fileURLWithPath: thumbPath))

// Upright 640x480 quadrant + F chart (exact layout expected by inspect.mjs checkUprightQuadrants!)
let uprightCtx = makeCtx(w: 640, h: 480, cs: srgbCS)
fillRect(uprightCtx, 0, 0, 320, 240, r: 220, g: 40, b: 40)
fillRect(uprightCtx, 320, 0, 320, 240, r: 40, g: 200, b: 40)
fillRect(uprightCtx, 0, 240, 320, 240, r: 40, g: 80, b: 220)
fillRect(uprightCtx, 320, 240, 320, 240, r: 230, g: 210, b: 40)
fillRect(uprightCtx, 400, 280, 31, 161, r: 20, g: 20, b: 20)
fillRect(uprightCtx, 400, 280, 141, 31, r: 20, g: 20, b: 20)
fillRect(uprightCtx, 400, 345, 106, 31, r: 20, g: 20, b: 20)
let uprightImg = uprightCtx.makeImage()!
writeCGImage(uprightImg, to: "\(webpDir)/orient-reference.png", uti: "public.png")

for o in 1...8 {
    let rawImg = applyInverseExifTransform(uprightImg, orientation: o)
    let tmpJpg = "\(tmpDir)/orient-\(o).jpg"
    writeCGImage(rawImg, to: tmpJpg, uti: "public.jpeg", quality: 0.95)
    let seeded = seedJpegMetadata(try! Data(contentsOf: URL(fileURLWithPath: tmpJpg)), orientation: UInt16(o), thumbnail: thumbData)
    try! seeded.write(to: URL(fileURLWithPath: "\(webpDir)/orient-\(o).jpg"))
}

// Small fixture with revealing filename
let smallTmp = "\(tmpDir)/small.jpg"
writeCGImage(uprightImg, to: smallTmp, uti: "public.jpeg", quality: 0.92)
try! seedJpegMetadata(try! Data(contentsOf: URL(fileURLWithPath: smallTmp)), orientation: 1, thumbnail: thumbData)
    .write(to: URL(fileURLWithPath: "\(webpDir)/home-front-door-2026-11-15-oslo.jpg"))

// Display P3 wide gamut JPEG + PNG + sRGB reference via CoreGraphics ColorSync
let p3Ctx = makeCtx(w: 640, h: 480, cs: p3CS)
fillRect(p3Ctx, 0, 0, 213, 240, r: 255, g: 0, b: 0)
fillRect(p3Ctx, 213, 0, 213, 240, r: 0, g: 255, b: 0)
fillRect(p3Ctx, 426, 0, 214, 240, r: 0, g: 0, b: 255)
fillRect(p3Ctx, 0, 240, 213, 240, r: 200, g: 60, b: 60)
fillRect(p3Ctx, 213, 240, 213, 240, r: 60, g: 200, b: 60)
fillRect(p3Ctx, 426, 240, 214, 240, r: 128, g: 128, b: 128)
let p3Img = p3Ctx.makeImage()!
let p3JpgTmp = "\(tmpDir)/p3-wide.jpg"
let p3PngTmp = "\(tmpDir)/p3-wide.png"
writeCGImage(p3Img, to: p3JpgTmp, uti: "public.jpeg", quality: 0.96)
writeCGImage(p3Img, to: p3PngTmp, uti: "public.png")
try! seedJpegMetadata(try! Data(contentsOf: URL(fileURLWithPath: p3JpgTmp)), orientation: 1, keepICC: true, thumbnail: thumbData)
    .write(to: URL(fileURLWithPath: "\(webpDir)/p3-wide.jpg"))
try! seedPngMetadata(try! Data(contentsOf: URL(fileURLWithPath: p3PngTmp)))
    .write(to: URL(fileURLWithPath: "\(webpDir)/p3-wide.png"))

// Reference sRGB conversion via CoreGraphics
let p3RefCtx = CGContext(data: nil, width: 640, height: 480, bitsPerComponent: 8, bytesPerRow: 640*4, space: srgbCS, bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue)!
p3RefCtx.draw(p3Img, in: CGRect(x: 0, y: 0, width: 640, height: 480))
writeCGImage(p3RefCtx.makeImage()!, to: "\(webpDir)/p3-reference-srgb.png", uti: "public.png")

// Semi-transparent alpha 1024x768
let alphaCtx = makeCtx(w: 1024, h: 768, cs: srgbCS, alpha: true)
alphaCtx.clear(CGRect(x: 0, y: 0, width: 1024, height: 768))
fillRect(alphaCtx, 40, 40, 420, 300, r: 220, g: 40, b: 80, a: 1.0)
alphaCtx.setFillColor(CGColor(colorSpace: srgbCS, components: [30/255, 180/255, 220/255, 0.5])!)
alphaCtx.fillEllipse(in: CGRect(x: 470, y: 80, width: 360, height: 360))
fillRect(alphaCtx, 160, 380, 700, 300, r: 60, g: 210, b: 90, a: 0.25)
let alphaTmp = "\(tmpDir)/alpha-edges.png"
writeCGImage(alphaCtx.makeImage()!, to: alphaTmp, uti: "public.png")
try! seedPngMetadata(try! Data(contentsOf: URL(fileURLWithPath: alphaTmp)))
    .write(to: URL(fileURLWithPath: "\(webpDir)/alpha-edges.png"))

// 2560x1440 UI screenshot with crisp CoreText text
let textCtx = makeCtx(w: 2560, h: 1440, cs: srgbCS)
fillRect(textCtx, 0, 0, 2560, 1440, r: 17, g: 22, b: 28)
fillRect(textCtx, 0, 0, 420, 1440, r: 27, g: 34, b: 44)
fillRect(textCtx, 420, 0, 2, 1440, r: 42, g: 52, b: 66)
fillRect(textCtx, 420, 96, 2140, 2, r: 42, g: 52, b: 66)
fillRect(textCtx, 460, 320, 2020, 440, r: 240, g: 246, b: 252)

func drawText(_ ctx: CGContext, _ s: String, x: CGFloat, y: CGFloat, size: CGFloat, r: CGFloat, g: CGFloat, b: CGFloat, mono: Bool = false) {
    ctx.saveGState()
    ctx.translateBy(x: x, y: y)
    ctx.scaleBy(x: 1, y: -1)
    let font = CTFontCreateWithName((mono ? "Menlo" : "Helvetica Neue") as CFString, size, nil)
    let color = CGColor(colorSpace: srgbCS, components: [r/255, g/255, b/255, 1.0])!
    let attr = NSAttributedString(string: s, attributes: [
        NSAttributedString.Key(kCTFontAttributeName as String): font,
        NSAttributedString.Key(kCTForegroundColorAttributeName as String): color,
    ])
    let line = CTLineCreateWithAttributedString(attr)
    ctx.textPosition = .zero
    CTLineDraw(line, ctx)
    ctx.restoreGState()
}
drawText(textCtx, "#blabbrr-dev — Screenshot Clarity & Lossy WebP Proof (2560x1440)", x: 460, y: 60, size: 28, r: 230, g: 237, b: 243)
drawText(textCtx, "11:42 <alice> Check crisp 1px edges, small 14px/16px text, and color contrast at q=85.", x: 460, y: 160, size: 20, r: 126, g: 231, b: 135)
drawText(textCtx, "11:43 <bob> 0123456789 ABCDEFGHIJKLMNOPQRSTUVWXYZ abcdefghijklmnopqrstuvwxyz []{}()<>/\\|=+-*?!", x: 460, y: 210, size: 16, r: 230, g: 237, b: 243, mono: true)
drawText(textCtx, "ERROR 413: Payload Too Large — verify red-on-white chroma subsampling does not smear.", x: 490, y: 465, size: 14, r: 207, g: 34, b: 46)
drawText(textCtx, "INFO 200: Direct upload prepared (WebP q85, longest edge 2048px, sRGB, metadata stripped).", x: 490, y: 505, size: 14, r: 9, g: 105, b: 218)
drawText(textCtx, "12px mono: const policy = { mode: 'optimized', format: 'webp', quality: 85, maxEdge: 2048 };", x: 490, y: 555, size: 12, r: 31, g: 35, b: 40, mono: true)
let textTmp = "\(tmpDir)/screenshot-text.png"
writeCGImage(textCtx.makeImage()!, to: textTmp, uti: "public.png")
try! seedPngMetadata(try! Data(contentsOf: URL(fileURLWithPath: textTmp)))
    .write(to: URL(fileURLWithPath: "\(webpDir)/screenshot-text.png"))

// 12 MP (4000x3000), 24 MP (6000x4000), 48 MP (8000x6000) Display P3 JPEGs with deterministic textured content + P3 swatch!
func makePhotoCGImage(w: Int, h: Int, cs: CGColorSpace) -> CGImage {
    let bytesPerRow = w * 4
    var buf = [UInt8](repeating: 255, count: w * h * 4)
    // Fast deterministic textured gradient + mid-red Display P3 swatch at (10%..20%, 10%..20%)
    let swX0 = w / 10, swX1 = w / 5, swY0 = h / 10, swY1 = h / 5
    buf.withUnsafeMutableBytes { raw in
        let ptr = raw.baseAddress!.assumingMemoryBound(to: UInt8.self)
        for y in 0..<h {
            let rowOff = y * bytesPerRow
            let yNorm = (y * 255) / h
            for x in 0..<w {
                let i = rowOff + x * 4
                if x >= swX0 && x < swX1 && y >= swY0 && y < swY1 {
                    ptr[i] = 200; ptr[i+1] = 60; ptr[i+2] = 60; ptr[i+3] = 255
                } else {
                    let xNorm = (x * 255) / w
                    let wave = ((x &* 31 ^ y &* 17) & 0x3f)
                    ptr[i] = UInt8(clamping: (xNorm + wave) & 0xff)
                    ptr[i+1] = UInt8(clamping: (yNorm + (wave >> 1)) & 0xff)
                    ptr[i+2] = UInt8(clamping: ((xNorm ^ yNorm) + wave) & 0xff)
                    ptr[i+3] = 255
                }
            }
        }
    }
    let data = Data(buf)
    let provider = CGDataProvider(data: data as CFData)!
    return CGImage(width: w, height: h, bitsPerComponent: 8, bitsPerPixel: 32, bytesPerRow: bytesPerRow,
                   space: cs, bitmapInfo: CGBitmapInfo(rawValue: CGImageAlphaInfo.noneSkipLast.rawValue),
                   provider: provider, decode: nil, shouldInterpolate: true, intent: .defaultIntent)!
}

for (label, w, h) in [("photo-12mp.jpg", 4000, 3000), ("photo-24mp.jpg", 6000, 4000), ("photo-48mp.jpg", 8000, 6000)] {
    print("   building \(label) (\(w)x\(h) Display P3)...")
    let photo = makePhotoCGImage(w: w, h: h, cs: p3CS)
    let tmp = "\(tmpDir)/\(label)"
    writeCGImage(photo, to: tmp, uti: "public.jpeg", quality: 0.88)
    let seeded = seedJpegMetadata(try! Data(contentsOf: URL(fileURLWithPath: tmp)), orientation: 1, keepICC: true, thumbnail: thumbData)
    try! seeded.write(to: URL(fileURLWithPath: "\(webpDir)/\(label)"))
}

// HDR UltraHDR JPEG (SDR primary + hdrgm XMP + trailing gain map)
let hdrCtx = makeCtx(w: 1280, h: 960, cs: srgbCS)
fillRect(hdrCtx, 0, 0, 1280, 960, r: 40, g: 80, b: 120)
hdrCtx.setFillColor(CGColor(colorSpace: srgbCS, components: [255/255, 250/255, 230/255, 1.0])!)
hdrCtx.fillEllipse(in: CGRect(x: 820, y: 120, width: 280, height: 280))
fillRect(hdrCtx, 120, 560, 420, 280, r: 210, g: 80, b: 40)
let hdrBaseImg = hdrCtx.makeImage()!
let hdrBasePath = "\(tmpDir)/hdr-sdr-base.jpg"
writeCGImage(hdrBaseImg, to: hdrBasePath, uti: "public.jpeg", quality: 0.92)
writeCGImage(hdrBaseImg, to: "\(webpDir)/hdr-ultrahdr-reference-sdr.png", uti: "public.png")
let gainCtx = makeCtx(w: 320, h: 240, cs: srgbCS)
fillRect(gainCtx, 0, 0, 320, 240, r: 32, g: 32, b: 32)
fillRect(gainCtx, 200, 30, 70, 70, r: 255, g: 255, b: 255)
let gainPath = "\(tmpDir)/hdr-gain.jpg"
writeCGImage(gainCtx.makeImage()!, to: gainPath, uti: "public.jpeg", quality: 0.80)
let gainXml = "<hdrgm:Version xmlns:hdrgm=\"http://ns.adobe.com/hdr-gain-map/1.0/\">1.0</hdrgm:Version><hdrgm:GainMapMax xmlns:hdrgm=\"http://ns.adobe.com/hdr-gain-map/1.0/\">2.5</hdrgm:GainMapMax>"
var ultraHdr = seedJpegMetadata(try! Data(contentsOf: URL(fileURLWithPath: hdrBasePath)), orientation: 1, extraXmp: gainXml, trailing: false)
ultraHdr.append(try! Data(contentsOf: URL(fileURLWithPath: gainPath)))
try! ultraHdr.write(to: URL(fileURLWithPath: "\(webpDir)/hdr-ultrahdr.jpg"))

// HDR PQ cICP PNG (refusal case)
let pqPngTmp = "\(tmpDir)/pq-base.png"
writeCGImage(uprightImg, to: pqPngTmp, uti: "public.png")
try! seedPngMetadata(try! Data(contentsOf: URL(fileURLWithPath: pqPngTmp)), cicp: [9, 16, 0, 1])
    .write(to: URL(fileURLWithPath: "\(webpDir)/hdr-pq-cicp.png"))

// Animated & static controls: GIF, APNG, WebP
let f1Ctx = makeCtx(w: 128, h: 128, cs: srgbCS); fillRect(f1Ctx, 0, 0, 128, 128, r: 204, g: 51, b: 51)
let f2Ctx = makeCtx(w: 128, h: 128, cs: srgbCS); fillRect(f2Ctx, 0, 0, 128, 128, r: 51, g: 51, b: 204)
let f1Img = f1Ctx.makeImage()!, f2Img = f2Ctx.makeImage()!
let f1Png = "\(tmpDir)/f1.png", f2Png = "\(tmpDir)/f2.png"
writeCGImage(f1Img, to: f1Png, uti: "public.png")
writeCGImage(f2Img, to: f2Png, uti: "public.png")
try! seedPngMetadata(try! Data(contentsOf: URL(fileURLWithPath: f1Png)))
    .write(to: URL(fileURLWithPath: "\(webpDir)/static-png-control.png"))
writeCGImage(f1Img, to: "\(webpDir)/static-gif.gif", uti: "com.compuserve.gif")

// Animated GIF via ImageIO
let animGifDest = CGImageDestinationCreateWithURL(URL(fileURLWithPath: "\(webpDir)/anim-gif.gif") as CFURL, "com.compuserve.gif" as CFString, 2, nil)!
CGImageDestinationSetProperties(animGifDest, [kCGImagePropertyGIFDictionary: [kCGImagePropertyGIFLoopCount: 0]] as CFDictionary)
let gifFrameProp = [kCGImagePropertyGIFDictionary: [kCGImagePropertyGIFDelayTime: 0.2]] as CFDictionary
CGImageDestinationAddImage(animGifDest, f1Img, gifFrameProp)
CGImageDestinationAddImage(animGifDest, f2Img, gifFrameProp)
CGImageDestinationFinalize(animGifDest)

// Animated APNG via ImageIO
let animPngDest = CGImageDestinationCreateWithURL(URL(fileURLWithPath: "\(webpDir)/anim-apng.png") as CFURL, "public.png" as CFString, 2, nil)!
CGImageDestinationSetProperties(animPngDest, [kCGImagePropertyPNGDictionary: [kCGImagePropertyAPNGLoopCount: 0]] as CFDictionary)
let apngFrameProp = [kCGImagePropertyPNGDictionary: [kCGImagePropertyAPNGDelayTime: 0.2]] as CFDictionary
CGImageDestinationAddImage(animPngDest, f1Img, apngFrameProp)
CGImageDestinationAddImage(animPngDest, f2Img, apngFrameProp)
CGImageDestinationFinalize(animPngDest)

// Static WebP + Animated WebP via cwebp & webpmux
runCmd("/opt/homebrew/bin/cwebp", ["-quiet", "-q", "85", f1Png, "-o", "\(webpDir)/static-webp-control.webp"])
runCmd("/opt/homebrew/bin/cwebp", ["-quiet", "-q", "85", f2Png, "-o", "\(tmpDir)/f2.webp"])
runCmd("/opt/homebrew/bin/webpmux", ["-frame", "\(webpDir)/static-webp-control.webp", "+200+0+0+0", "-frame", "\(tmpDir)/f2.webp", "+200+0+0+0", "-loop", "0", "-o", "\(webpDir)/anim-webp.webp"])

// Corrupt / mislabeled / oversized
let smallJpgBytes = try! Data(contentsOf: URL(fileURLWithPath: "\(webpDir)/home-front-door-2026-11-15-oslo.jpg"))
try! smallJpgBytes.prefix(smallJpgBytes.count / 4).write(to: URL(fileURLWithPath: "\(webpDir)/corrupt-truncated.jpg"))
try! Data().write(to: URL(fileURLWithPath: "\(webpDir)/corrupt-empty.jpg"))
try! Data("<!doctype html><html><body>not an image</body></html>".utf8).write(to: URL(fileURLWithPath: "\(webpDir)/mislabeled-html.jpg"))
try! Data(contentsOf: URL(fileURLWithPath: "\(webpDir)/static-png-control.png")).write(to: URL(fileURLWithPath: "\(webpDir)/mislabeled-png-as-jpg.jpg"))

// Oversized header PNG (24000x24000)
var ihdr = Data()
ihdr.append(u32be(24000)); ihdr.append(u32be(24000)); ihdr.append(Data([8, 2, 0, 0, 0]))
var bigPng = Data([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a])
bigPng.append(pngChunk("IHDR", ihdr))
bigPng.append(pngChunk("IDAT", Data([0x78, 0x9c, 0x03, 0x00, 0x00, 0x00, 0x00, 0x01])))
bigPng.append(pngChunk("IEND", Data()))
try! bigPng.write(to: URL(fileURLWithPath: "\(webpDir)/oversized-dims.png"))

// Write manifest.json for WebP fixtures
let webpEntries = [
    "orient-1.jpg", "orient-2.jpg", "orient-3.jpg", "orient-4.jpg",
    "orient-5.jpg", "orient-6.jpg", "orient-7.jpg", "orient-8.jpg",
    "home-front-door-2026-11-15-oslo.jpg",
    "p3-wide.jpg", "p3-wide.png",
    "alpha-edges.png", "screenshot-text.png",
    "photo-12mp.jpg", "photo-24mp.jpg", "photo-48mp.jpg",
    "hdr-ultrahdr.jpg", "hdr-pq-cicp.png",
    "anim-gif.gif", "static-gif.gif",
    "anim-apng.png", "static-png-control.png",
    "anim-webp.webp", "static-webp-control.webp",
    "corrupt-truncated.jpg", "corrupt-empty.jpg",
    "mislabeled-html.jpg", "mislabeled-png-as-jpg.jpg",
    "oversized-dims.png",
]
var manifestFiles: [String: [String: Any]] = [:]
for name in webpEntries {
    let d = try! Data(contentsOf: URL(fileURLWithPath: "\(webpDir)/\(name)"))
    let digest = SHA256.hash(data: d).map { String(format: "%02x", $0) }.joined()
    manifestFiles[name] = ["bytes": d.count, "sha256": digest]
}
let manifestObj: [String: Any] = ["files": manifestFiles]
let manifestJson = try! JSONSerialization.data(withJSONObject: manifestObj, options: [.prettyPrinted, .sortedKeys])
try! manifestJson.write(to: URL(fileURLWithPath: "\(webpDir)/manifest.json"))

// ============================================================================
// PART 2: Generate #140 HEIC Corpus via Apple ImageIO / CoreImage
// ============================================================================
print("==> [2/2] Generating #140 HEIC fixtures in \(heicDir)...")

// 512x384 asymmetric chart (same layout as Linux generate-fixtures.sh)
let heicChartCtx = makeCtx(w: 512, h: 384, cs: srgbCS)
fillRect(heicChartCtx, 0, 0, 512, 384, r: 32, g: 36, b: 40)
fillRect(heicChartCtx, 0, 0, 161, 121, r: 230, g: 34, b: 34)
fillRect(heicChartCtx, 352, 0, 160, 121, r: 24, g: 200, b: 48)
fillRect(heicChartCtx, 0, 264, 161, 120, r: 32, g: 72, b: 232)
fillRect(heicChartCtx, 352, 264, 160, 120, r: 240, g: 208, b: 32)
fillRect(heicChartCtx, 180, 60, 41, 241, r: 255, g: 255, b: 255)
fillRect(heicChartCtx, 220, 60, 121, 36, r: 255, g: 255, b: 255)
fillRect(heicChartCtx, 220, 155, 91, 31, r: 255, g: 255, b: 255)
fillRect(heicChartCtx, 170, 220, 91, 71, r: 216, g: 136, b: 88)
fillRect(heicChartCtx, 265, 220, 81, 71, r: 88, g: 184, b: 200)
let heicChart512 = heicChartCtx.makeImage()!

// 2048x1536 tiled sRGB
let heicChart2048Ctx = CGContext(data: nil, width: 2048, height: 1536, bitsPerComponent: 8, bytesPerRow: 2048*4, space: srgbCS, bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue)!
heicChart2048Ctx.interpolationQuality = .high
heicChart2048Ctx.draw(heicChart512, in: CGRect(x: 0, y: 0, width: 2048, height: 1536))
let heicChart2048 = heicChart2048Ctx.makeImage()!
writeCGImage(heicChart2048, to: "\(heicDir)/sdr_srgb_tiled_2048x1536.heic", uti: "public.heic", quality: 0.95)

// All 8 orientations via Apple ImageIO (emits irot + imir + Exif!)
let orientSpecs: [(String, Int)] = [
    ("orient_rot0", 1),
    ("orient_fliph", 2),
    ("orient_rot180", 3),
    ("orient_flipv", 4),
    ("orient_rot270_fliph", 5),
    ("orient_rot90", 6),
    ("orient_rot90_fliph", 7),
    ("orient_rot270", 8),
]
for (name, orient) in orientSpecs {
    let raw = applyInverseExifTransform(heicChart512, orientation: orient)
    writeCGImage(raw, to: "\(heicDir)/\(name).heic", uti: "public.heic", quality: 0.95, orientation: orient)
}

// Orientation + EXIF Orientation=6 conflict + identifying metadata (GPS, Apple, iPhone, Test Person, etc.)
let metaExifDict: [CFString: Any] = [
    kCGImagePropertyTIFFDictionary: [
        kCGImagePropertyTIFFMake: "Apple",
        kCGImagePropertyTIFFModel: "iPhone 16 Pro",
        kCGImagePropertyTIFFSoftware: "SECRET_MAKER_NOTE 37.3349",
        kCGImagePropertyTIFFDateTime: "2026:12:17 10:00:00",
        kCGImagePropertyTIFFArtist: "Test Person",
    ] as [CFString: Any],
    kCGImagePropertyGPSDictionary: [
        kCGImagePropertyGPSLatitudeRef: "N",
        kCGImagePropertyGPSLatitude: 37.3349,
        kCGImagePropertyGPSLongitudeRef: "W",
        kCGImagePropertyGPSLongitude: 122.0090,
        kCGImagePropertyGPSAltitude: 42.0,
    ] as [CFString: Any],
    kCGImagePropertyExifDictionary: [
        kCGImagePropertyExifUserComment: "SECRET_MAKER_NOTE_EXIF_COMMENT",
        kCGImagePropertyExifDateTimeOriginal: "2026:12:17 10:00:00",
    ] as [CFString: Any],
    kCGImagePropertyIPTCDictionary: [
        kCGImagePropertyIPTCByline: ["Test Person"],
        kCGImagePropertyIPTCCaptionAbstract: "SYNTH_IPTC_HEIC_SECRET",
    ] as [CFString: Any],
]
writeCGImage(applyInverseExifTransform(heicChart512, orientation: 6), to: "\(heicDir)/orient_rot90_with_exif.heic", uti: "public.heic", quality: 0.95, orientation: 6, extraProps: metaExifDict)

// Display P3 wide-gamut 1024x768 chart (matches Linux patch coordinates!)
let heicP3Ctx = makeCtx(w: 1024, h: 768, cs: p3CS)
fillRect(heicP3Ctx, 0, 0, 1024, 768, r: 48, g: 48, b: 48)
fillRect(heicP3Ctx, 32, 32, 249, 209, r: 255, g: 0, b: 0)
fillRect(heicP3Ctx, 300, 32, 249, 209, r: 220, g: 50, b: 40)
fillRect(heicP3Ctx, 568, 32, 249, 209, r: 0, g: 255, b: 0)
fillRect(heicP3Ctx, 32, 260, 249, 209, r: 40, g: 210, b: 60)
fillRect(heicP3Ctx, 300, 260, 249, 209, r: 0, g: 80, b: 255)
fillRect(heicP3Ctx, 568, 260, 249, 209, r: 210, g: 160, b: 40)
fillRect(heicP3Ctx, 32, 488, 785, 233, r: 180, g: 180, b: 180)
let heicP3Img = heicP3Ctx.makeImage()!
writeCGImage(heicP3Img, to: "\(heicDir)/p3_icc_tiled.heic", uti: "public.heic", quality: 0.95)
writeCGImage(heicP3Img, to: "\(heicDir)/metadata_loaded.heic", uti: "public.heic", quality: 0.95, extraProps: metaExifDict)

// Semi-transparent alpha 512x384 HEIC
let heicAlphaCtx = makeCtx(w: 512, h: 384, cs: srgbCS, alpha: true)
heicAlphaCtx.clear(CGRect(x: 0, y: 0, width: 512, height: 384))
fillRect(heicAlphaCtx, 20, 20, 200, 150, r: 230, g: 30, b: 30, a: 1.0)
fillRect(heicAlphaCtx, 160, 90, 220, 180, r: 20, g: 190, b: 40, a: 0.65)
fillRect(heicAlphaCtx, 260, 180, 230, 180, r: 30, g: 70, b: 235, a: 0.35)
writeCGImage(heicAlphaCtx.makeImage()!, to: "\(heicDir)/alpha_semitransparent.heic", uti: "public.heic", quality: 0.95)

// Real Apple SDR Display P3 + Adaptive HDR Gain Map HEIC (using CIContext writeHEIFRepresentation with hdrImage!)
let ciCtx = CIContext()
let sdrP3CI = CIImage(cgImage: heicP3Img)
// Build an HDR companion image with bright 3.5x linear specular highlights in the top-left patch
let hdrPatch = CIImage(color: CIColor(red: 3.5, green: 2.8, blue: 2.2, colorSpace: extLinearP3)!)
    .cropped(to: CGRect(x: 32, y: 528, width: 248, height: 208))
let hdrCompositeCI = hdrPatch.composited(over: sdrP3CI)
try! ciCtx.writeHEIFRepresentation(
    of: sdrP3CI,
    to: URL(fileURLWithPath: "\(heicDir)/hdr_apple_gainmap_tmap.heic"),
    format: .RGBA8,
    colorSpace: p3CS,
    options: [CIImageRepresentationOption.hdrImage: hdrCompositeCI]
)

// Also create base_p3_with_aux.heic (P3 + alpha) for crafting legacy urn:com:apple:photo:2020:aux:hdrgainmap
let heicP3AuxCtx = makeCtx(w: 1024, h: 768, cs: p3CS, alpha: true)
fillRect(heicP3AuxCtx, 0, 0, 1024, 768, r: 48, g: 48, b: 48, a: 0.85)
fillRect(heicP3AuxCtx, 32, 32, 249, 209, r: 255, g: 0, b: 0, a: 0.85)
fillRect(heicP3AuxCtx, 300, 32, 249, 209, r: 220, g: 50, b: 40, a: 0.85)
fillRect(heicP3AuxCtx, 568, 32, 249, 209, r: 0, g: 255, b: 0, a: 0.85)
fillRect(heicP3AuxCtx, 32, 260, 249, 209, r: 40, g: 210, b: 60, a: 0.85)
fillRect(heicP3AuxCtx, 300, 260, 249, 209, r: 0, g: 80, b: 255, a: 0.85)
fillRect(heicP3AuxCtx, 568, 260, 249, 209, r: 210, g: 160, b: 40, a: 0.85)
fillRect(heicP3AuxCtx, 32, 488, 785, 233, r: 180, g: 180, b: 180, a: 0.85)
writeCGImage(heicP3AuxCtx.makeImage()!, to: "\(heicDir)/base_p3_with_aux.heic", uti: "public.heic", quality: 0.95)

// 10-bit HDR PQ and HLG BT.2020 HEICs (with luminance ramp 10..4000 nits in top half, midtone colors in bottom half!)
func buildHdrCIImage() -> CIImage {
    let w = 512, h = 384
    var floats = [Float](repeating: 1.0, count: w * h * 4)
    // Extended linear BT.2020 where 1.0 = 100 nits (or SDR diffuse white = 203 nits -> 1.0 in Apple EDR = 203 nits)
    let edrScale: [Float] = [0.05, 0.25, 0.5, 1.0, 2.5, 5.0, 10.0, 16.0]
    for y in 0..<h {
        for x in 0..<w {
            let idx = (y * w + x) * 4
            if y < h / 2 {
                // bottom half in CIImage (y=0 is bottom) -> midtone colors
                let band = (x * 4) / w
                switch band {
                case 0: floats[idx] = 0.9; floats[idx+1] = 0.15; floats[idx+2] = 0.10
                case 1: floats[idx] = 0.15; floats[idx+1] = 0.85; floats[idx+2] = 0.20
                case 2: floats[idx] = 0.12; floats[idx+1] = 0.30; floats[idx+2] = 0.95
                default: floats[idx] = 0.80; floats[idx+1] = 0.55; floats[idx+2] = 0.37
                }
            } else {
                let v = edrScale[min(7, (x * 8) / w)]
                floats[idx] = v; floats[idx+1] = v; floats[idx+2] = v
            }
            floats[idx+3] = 1.0
        }
    }
    let extBT2020 = CGColorSpace(name: CGColorSpace.extendedLinearITUR_2020)!
    let data = floats.withUnsafeBytes { Data($0) }
    return CIImage(bitmapData: data, bytesPerRow: w * 16, size: CGSize(width: w, height: h), format: .RGBAf, colorSpace: extBT2020)
}
let hdrChartCI = buildHdrCIImage()
try! ciCtx.writeHEIF10Representation(of: hdrChartCI, to: URL(fileURLWithPath: "\(heicDir)/hdr_10bit_pq_bt2020.heic"), colorSpace: pqCS, options: [:])
try! ciCtx.writeHEIF10Representation(of: hdrChartCI, to: URL(fileURLWithPath: "\(heicDir)/hdr_10bit_hlg_bt2020.heic"), colorSpace: hlgCS, options: [:])

// Scale fixtures: 12 MP (4032x3024), 24 MP (5712x4284), 48 MP (8064x6048) Display P3 tiled HEICs!
for (name, w, h) in [
    ("photo_12mp_4032x3024.heic", 4032, 3024),
    ("photo_24mp_5712x4284.heic", 5712, 4284),
    ("photo_48mp_8064x6048.heic", 8064, 6048),
] {
    print("   building \(name) (\(w)x\(h) Display P3 tiled HEIC)...")
    let img = makePhotoCGImage(w: w, h: h, cs: p3CS)
    writeCGImage(img, to: "\(heicDir)/\(name)", uti: "public.heic", quality: 0.82, extraProps: metaExifDict)
}

// Refusal fixtures: HEICS animated sequence, mislabeled AVIF, mislabeled JPEG
let seqDest = CGImageDestinationCreateWithURL(URL(fileURLWithPath: "\(heicDir)/sequence_animated.heic") as CFURL, "public.heics" as CFString, 3, nil)!
let heicsProp = [kCGImagePropertyHEICSDictionary: [kCGImagePropertyHEICSDelayTime: 0.2]] as CFDictionary
CGImageDestinationAddImage(seqDest, f1Img, heicsProp)
CGImageDestinationAddImage(seqDest, f2Img, heicsProp)
CGImageDestinationAddImage(seqDest, f1Img, heicsProp)
CGImageDestinationFinalize(seqDest)

writeCGImage(heicChart512, to: "\(heicDir)/mislabeled_avif.heic", uti: "public.avif", quality: 0.85)
writeCGImage(heicChart512, to: "\(heicDir)/mislabeled_jpeg.heic", uti: "public.jpeg", quality: 0.90)

print("==> Done generating native Apple fixtures!")
