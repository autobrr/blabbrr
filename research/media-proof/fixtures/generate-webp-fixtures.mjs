import { execFileSync } from "node:child_process"
import { createHash } from "node:crypto"
import { mkdirSync, readFileSync, writeFileSync } from "node:fs"
import { homedir } from "node:os"
import { join } from "node:path"
import { deflateSync } from "node:zlib"

export const DEFAULT_OUT_DIR =
  process.env.BLABBRR_MEDIA_FIXTURES ??
  join(homedir(), ".cache/agent-scratch/blabbrr-uploads/webp/fixtures")

export const SYNTH_MARKERS = [
  "SYNTH_GPS_XMP_59_9139_10_7522",
  "SYNTH_CAM_MAKE_BLABBRR",
  "SYNTH_CAM_MODEL_X99",
  "SYNTH_SERIAL_9876543210",
  "SYNTH_TIMESTAMP_2026_11_15",
  "SYNTH_JPEG_COMMENT_SECRET",
  "SYNTH_IPTC_BYLINE_ALICE",
  "SYNTH_XMP_CREATOR_SECRET_LOC",
  "SYNTH_PNG_TEXT_SECRET",
  "SYNTH_PNG_ZTXT_SECRET",
  "SYNTH_PNG_ITXT_SECRET",
  "SYNTH_ICC_DESC_DISPLAY_P3_SECRET",
  "SYNTH_TRAILING_MARKER_BYTES",
  "home-front-door-2026-11-15-oslo",
]

function magick(args) {
  execFileSync("magick", args, { stdio: "pipe" })
}

function sha256(buf) {
  return createHash("sha256").update(buf).digest("hex")
}

function u16be(n) {
  return Buffer.from([(n >>> 8) & 0xff, n & 0xff])
}

function u32be(n) {
  return Buffer.from([(n >>> 24) & 0xff, (n >>> 16) & 0xff, (n >>> 8) & 0xff, n & 0xff])
}

function s15Fixed16(val) {
  const scaled = Math.round(val * 65536)
  const buf = Buffer.alloc(4)
  buf.writeInt32BE(scaled, 0)
  return buf
}

function crc32(buf) {
  let c = 0xffffffff
  for (let i = 0; i < buf.length; i++) {
    c ^= buf[i]
    for (let k = 0; k < 8; k++) {
      c = (c >>> 1) ^ (c & 1 ? 0xedb88320 : 0)
    }
  }
  return (c ^ 0xffffffff) >>> 0
}

function pngChunk(type, data) {
  const typeBuf = Buffer.from(type, "ascii")
  const body = Buffer.concat([typeBuf, data])
  return Buffer.concat([u32be(data.length), body, u32be(crc32(body))])
}

function buildRgbIcc(descText, rXYZ, gXYZ, bXYZ) {
  const descAscii = Buffer.from(descText + "\0", "ascii")
  const descTag = Buffer.concat([
    Buffer.from("desc", "ascii"),
    Buffer.alloc(4),
    u32be(descAscii.length),
    descAscii,
    Buffer.alloc(11),
  ])
  const cprtAscii = Buffer.from("Synthetic RGB test profile\0", "ascii")
  const cprtTag = Buffer.concat([Buffer.from("text", "ascii"), Buffer.alloc(4), cprtAscii])
  const xyzTag = (x, y, z) =>
    Buffer.concat([Buffer.from("XYZ ", "ascii"), Buffer.alloc(4), s15Fixed16(x), s15Fixed16(y), s15Fixed16(z)])

  const trcSamples = 256
  const trcBuf = Buffer.alloc(12 + trcSamples * 2)
  trcBuf.write("curv", 0, "ascii")
  trcBuf.writeUInt32BE(trcSamples, 8)
  for (let i = 0; i < trcSamples; i++) {
    const u = i / (trcSamples - 1)
    const lin = u <= 0.04045 ? u / 12.92 : Math.pow((u + 0.055) / 1.055, 2.4)
    trcBuf.writeUInt16BE(Math.max(0, Math.min(65535, Math.round(lin * 65535))), 12 + i * 2)
  }

  const tags = [
    ["desc", descTag],
    ["cprt", cprtTag],
    ["wtpt", xyzTag(0.964202, 1.0, 0.824905)],
    ["rXYZ", xyzTag(...rXYZ)],
    ["gXYZ", xyzTag(...gXYZ)],
    ["bXYZ", xyzTag(...bXYZ)],
    ["rTRC", trcBuf],
    ["gTRC", trcBuf],
    ["bTRC", trcBuf],
  ]

  const headerSize = 128
  const tagTableSize = 4 + tags.length * 12
  let offset = headerSize + tagTableSize
  const records = []
  const dataParts = []
  const seenOffsets = new Map()

  for (const [sig, data] of tags) {
    let tagOffset
    if (sig === "gTRC" || sig === "bTRC") {
      tagOffset = seenOffsets.get("rTRC")
    } else {
      const pad = (4 - (data.length % 4)) % 4
      tagOffset = offset
      seenOffsets.set(sig, tagOffset)
      dataParts.push(data, Buffer.alloc(pad))
      offset += data.length + pad
    }
    records.push(Buffer.concat([Buffer.from(sig, "ascii"), u32be(tagOffset), u32be(data.length)]))
  }

  const totalSize = offset
  const header = Buffer.alloc(128)
  header.writeUInt32BE(totalSize, 0)
  header.write("lcms", 4, "ascii")
  header.writeUInt32BE(0x02100000, 8)
  header.write("mntr", 12, "ascii")
  header.write("RGB ", 16, "ascii")
  header.write("XYZ ", 20, "ascii")
  header.writeUInt16BE(2026, 24)
  header.writeUInt16BE(11, 26)
  header.writeUInt16BE(15, 28)
  header.write("acsp", 36, "ascii")
  header.write("APPL", 40, "ascii")
  s15Fixed16(0.964202).copy(header, 68)
  s15Fixed16(1.0).copy(header, 72)
  s15Fixed16(0.824905).copy(header, 76)

  return Buffer.concat([header, u32be(tags.length), ...records, ...dataParts])
}

function buildDisplayP3Icc(descText = "SYNTH_ICC_DESC_DISPLAY_P3_SECRET") {
  return buildRgbIcc(
    descText,
    [0.515121, 0.241196, -0.001053],
    [0.291977, 0.692245, 0.041885],
    [0.157104, 0.066559, 0.784073],
  )
}

function buildSrgbIcc() {
  return buildRgbIcc(
    "sRGB IEC61966-2.1",
    [0.436066, 0.222488, 0.013916],
    [0.385147, 0.716873, 0.097076],
    [0.143066, 0.060608, 0.714096],
  )
}

function buildExifPayload({ orientation = 1, thumbnail = null } = {}) {
  const parts = []
  const entries = []
  let extraOffset = 0

  const addIfdEntry = (tag, type, count, valueBuf) => {
    entries.push({ tag, type, count, valueBuf })
  }

  const asciiBuf = (s) => Buffer.from(s + "\0", "ascii")
  const make = asciiBuf("SYNTH_CAM_MAKE_BLABBRR")
  const model = asciiBuf("SYNTH_CAM_MODEL_X99")
  const software = asciiBuf("SYNTH_SERIAL_9876543210")
  const dateTime = asciiBuf("2026:11:15 14:22:09")
  const imageDesc = asciiBuf("SYNTH_TIMESTAMP_2026_11_15")

  addIfdEntry(0x010e, 2, imageDesc.length, imageDesc)
  addIfdEntry(0x010f, 2, make.length, make)
  addIfdEntry(0x0110, 2, model.length, model)
  addIfdEntry(0x0112, 3, 1, Buffer.concat([u16be(orientation), Buffer.alloc(2)]))
  addIfdEntry(0x0131, 2, software.length, software)
  addIfdEntry(0x0132, 2, dateTime.length, dateTime)

  const gpsTagPlaceholderIndex = entries.length
  addIfdEntry(0x8825, 4, 1, Buffer.alloc(4))

  entries.sort((a, b) => a.tag - b.tag)

  const tiffHeaderSize = 8
  const ifd0Size = 2 + entries.length * 12 + 4
  extraOffset = tiffHeaderSize + ifd0Size

  const extraBlobs = []
  const entryBuffers = []

  const gpsIndex = entries.findIndex((e) => e.tag === 0x8825)
  for (let i = 0; i < entries.length; i++) {
    const e = entries[i]
    if (i === gpsIndex) {
      entryBuffers.push(null)
      continue
    }
    if (e.valueBuf.length <= 4) {
      const padded = Buffer.alloc(4)
      e.valueBuf.copy(padded)
      entryBuffers.push(Buffer.concat([u16be(e.tag), u16be(e.type), u32be(e.count), padded]))
    } else {
      const off = extraOffset
      extraBlobs.push(e.valueBuf)
      extraOffset += e.valueBuf.length
      if (extraOffset % 2 === 1) {
        extraBlobs.push(Buffer.alloc(1))
        extraOffset += 1
      }
      entryBuffers.push(Buffer.concat([u16be(e.tag), u16be(e.type), u32be(e.count), u32be(off)]))
    }
  }

  const gpsIfdOffset = extraOffset
  entryBuffers[gpsIndex] = Buffer.concat([u16be(0x8825), u16be(4), u32be(1), u32be(gpsIfdOffset)])

  const rational = (num, den) => Buffer.concat([u32be(num), u32be(den)])
  const latVals = Buffer.concat([rational(59, 1), rational(54, 1), rational(5000, 100)])
  const lonVals = Buffer.concat([rational(10, 1), rational(45, 1), rational(800, 100)])
  const altVal = rational(42, 1)

  const gpsEntries = [
    { tag: 0x0001, type: 2, count: 2, inline: Buffer.from([0x4e, 0, 0, 0]) },
    { tag: 0x0002, type: 5, count: 3, blob: latVals },
    { tag: 0x0003, type: 2, count: 2, inline: Buffer.from([0x45, 0, 0, 0]) },
    { tag: 0x0004, type: 5, count: 3, blob: lonVals },
    { tag: 0x0005, type: 1, count: 1, inline: Buffer.from([0, 0, 0, 0]) },
    { tag: 0x0006, type: 5, count: 1, blob: altVal },
  ]
  const gpsIfdSize = 2 + gpsEntries.length * 12 + 4
  let gpsDataOffset = gpsIfdOffset + gpsIfdSize
  const gpsEntryBufs = []
  const gpsBlobs = []
  for (const ge of gpsEntries) {
    if (ge.inline) {
      gpsEntryBufs.push(Buffer.concat([u16be(ge.tag), u16be(ge.type), u32be(ge.count), ge.inline]))
    } else {
      gpsEntryBufs.push(Buffer.concat([u16be(ge.tag), u16be(ge.type), u32be(ge.count), u32be(gpsDataOffset)]))
      gpsBlobs.push(ge.blob)
      gpsDataOffset += ge.blob.length
    }
  }
  const gpsIfdBuf = Buffer.concat([u16be(gpsEntries.length), ...gpsEntryBufs, u32be(0), ...gpsBlobs])

  let ifd1Offset = 0
  let ifd1Buf = Buffer.alloc(0)
  if (thumbnail && thumbnail.length > 0) {
    ifd1Offset = gpsDataOffset
    const thumbOffset = ifd1Offset + 2 + 2 * 12 + 4
    ifd1Buf = Buffer.concat([
      u16be(2),
      u16be(0x0201), u16be(4), u32be(1), u32be(thumbOffset),
      u16be(0x0202), u16be(4), u32be(1), u32be(thumbnail.length),
      u32be(0),
      thumbnail,
    ])
  }

  void gpsTagPlaceholderIndex
  const tiffHeader = Buffer.from([0x4d, 0x4d, 0x00, 0x2a, 0x00, 0x00, 0x00, 0x08])
  const ifd0Buf = Buffer.concat([u16be(entries.length), ...entryBuffers, u32be(ifd1Offset)])
  parts.push(tiffHeader, ifd0Buf, ...extraBlobs, gpsIfdBuf, ifd1Buf)
  return Buffer.concat(parts)
}

function jpegSegment(markerByte, payload) {
  if (payload.length + 2 > 0xffff) {
    throw new Error(`JPEG segment too large: ${payload.length}`)
  }
  return Buffer.concat([Buffer.from([0xff, markerByte]), u16be(payload.length + 2), payload])
}

function injectJpegSegments(jpegBuf, segments, trailing = Buffer.alloc(0)) {
  if (jpegBuf[0] !== 0xff || jpegBuf[1] !== 0xd8) {
    throw new Error("Not a JPEG")
  }
  return Buffer.concat([jpegBuf.subarray(0, 2), ...segments, jpegBuf.subarray(2), trailing])
}

function buildXmpSegment(extraXml = "") {
  const xml =
    `<?xpacket begin="" id="W5M0MpCehiHzreSzNTczkc9d"?>` +
    `<x:xmpmeta xmlns:x="adobe:ns:meta/">` +
    `<rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:exif="http://ns.adobe.com/exif/1.0/">` +
    `<rdf:Description rdf:about="" dc:creator="SYNTH_XMP_CREATOR_SECRET_LOC" exif:GPSLatitude="SYNTH_GPS_XMP_59_9139_10_7522">${extraXml}</rdf:Description>` +
    `</rdf:RDF></x:xmpmeta><?xpacket end="w"?>`
  return jpegSegment(0xe1, Buffer.concat([Buffer.from("http://ns.adobe.com/xap/1.0/\0", "ascii"), Buffer.from(xml, "utf8")]))
}

function buildIptcSegment() {
  const byline = Buffer.from("SYNTH_IPTC_BYLINE_ALICE", "utf8")
  const iptcRecord = Buffer.concat([Buffer.from([0x1c, 0x02, 0x50]), u16be(byline.length), byline])
  const pad = iptcRecord.length % 2 === 1 ? Buffer.alloc(1) : Buffer.alloc(0)
  const bim = Buffer.concat([
    Buffer.from("Photoshop 3.0\0", "ascii"),
    Buffer.from("8BIM", "ascii"),
    u16be(0x0404),
    u16be(0),
    u32be(iptcRecord.length),
    iptcRecord,
    pad,
  ])
  return jpegSegment(0xed, bim)
}

function buildIccJpegSegments(iccBuf) {
  const maxChunk = 65500
  const count = Math.ceil(iccBuf.length / maxChunk)
  const segs = []
  for (let i = 0; i < count; i++) {
    const slice = iccBuf.subarray(i * maxChunk, (i + 1) * maxChunk)
    const payload = Buffer.concat([Buffer.from("ICC_PROFILE\0", "ascii"), Buffer.from([i + 1, count]), slice])
    segs.push(jpegSegment(0xe2, payload))
  }
  return segs
}

function seedJpegMetadata(jpegBuf, { orientation = 1, icc = null, thumbnail = null, extraXmp = "", trailing = true } = {}) {
  const exif = buildExifPayload({ orientation, thumbnail })
  const segs = [
    jpegSegment(0xe1, Buffer.concat([Buffer.from("Exif\0\0", "ascii"), exif])),
    buildXmpSegment(extraXmp),
    buildIptcSegment(),
    jpegSegment(0xfe, Buffer.from("SYNTH_JPEG_COMMENT_SECRET", "utf8")),
  ]
  if (icc) {
    segs.push(...buildIccJpegSegments(icc))
  }
  const trailBuf = trailing ? Buffer.from("SYNTH_TRAILING_MARKER_BYTES", "utf8") : Buffer.alloc(0)
  return injectJpegSegments(jpegBuf, segs, trailBuf)
}

function injectPngChunks(pngBuf, extraChunks, trailing = Buffer.alloc(0)) {
  const sig = pngBuf.subarray(0, 8)
  const ihdrLen = pngBuf.readUInt32BE(8)
  const ihdrEnd = 8 + 12 + ihdrLen
  return Buffer.concat([
    sig,
    pngBuf.subarray(8, ihdrEnd),
    ...extraChunks,
    pngBuf.subarray(ihdrEnd),
    trailing,
  ])
}

function seedPngMetadata(pngBuf, { icc = null, cicp = null, trailing = true } = {}) {
  const chunks = []
  if (icc) {
    chunks.push(
      pngChunk(
        "iCCP",
        Buffer.concat([Buffer.from("SYNTH_ICC_DESC_DISPLAY_P3_SECRET\0\0", "ascii"), deflateSync(icc)]),
      ),
    )
  }
  if (cicp) {
    chunks.push(pngChunk("cICP", Buffer.from(cicp)))
  }
  chunks.push(pngChunk("tEXt", Buffer.from("Author\0SYNTH_PNG_TEXT_SECRET", "latin1")))
  chunks.push(
    pngChunk(
      "zTXt",
      Buffer.concat([Buffer.from("Comment\0\0", "latin1"), deflateSync(Buffer.from("SYNTH_PNG_ZTXT_SECRET", "utf8"))]),
    ),
  )
  chunks.push(
    pngChunk(
      "iTXt",
      Buffer.from("Description\0\0\0en\0\0SYNTH_PNG_ITXT_SECRET", "utf8"),
    ),
  )
  chunks.push(pngChunk("tIME", Buffer.from([0x07, 0xea, 11, 15, 14, 22, 9])))
  chunks.push(pngChunk("eXIf", buildExifPayload({ orientation: 1 })))
  const trailBuf = trailing ? Buffer.from("SYNTH_TRAILING_MARKER_BYTES", "utf8") : Buffer.alloc(0)
  return injectPngChunks(pngBuf, chunks, trailBuf)
}

function buildOversizedHeaderPng(width, height) {
  const sig = Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a])
  const ihdr = Buffer.concat([u32be(width), u32be(height), Buffer.from([8, 2, 0, 0, 0])])
  return Buffer.concat([sig, pngChunk("IHDR", ihdr), pngChunk("IDAT", deflateSync(Buffer.alloc(16))), pngChunk("IEND", Buffer.alloc(0))])
}

function generateAll(outDir = DEFAULT_OUT_DIR) {
  mkdirSync(outDir, { recursive: true })
  const tmpDir = join(outDir, "_tmp")
  mkdirSync(tmpDir, { recursive: true })

  const p3Icc = buildDisplayP3Icc("SYNTH_ICC_DESC_DISPLAY_P3_SECRET")
  const p3IccPath = join(tmpDir, "display-p3.icc")
  writeFileSync(p3IccPath, p3Icc)

  const thumbPath = join(tmpDir, "thumb.jpg")
  magick(["-size", "64x48", "xc:#cc3333", "-quality", "60", thumbPath])
  const thumbBytes = readFileSync(thumbPath)

  const uprightPath = join(tmpDir, "upright-640x480.png")
  magick([
    "-size", "640x480", "xc:none",
    "-fill", "rgb(220,40,40)", "-draw", "rectangle 0,0 319,239",
    "-fill", "rgb(40,200,40)", "-draw", "rectangle 320,0 639,239",
    "-fill", "rgb(40,80,220)", "-draw", "rectangle 0,240 319,479",
    "-fill", "rgb(230,210,40)", "-draw", "rectangle 320,240 639,479",
    "-fill", "rgb(20,20,20)",
    "-draw", "rectangle 400,280 430,440",
    "-draw", "rectangle 400,280 540,310",
    "-draw", "rectangle 400,345 505,375",
    "PNG24:" + uprightPath,
  ])
  const uprightRefJpg = join(outDir, "orient-reference.png")
  writeFileSync(uprightRefJpg, readFileSync(uprightPath))

  const inverseTransforms = {
    1: [],
    2: ["-flop"],
    3: ["-rotate", "180"],
    4: ["-flip"],
    5: ["-transpose"],
    6: ["-rotate", "270"],
    7: ["-transverse"],
    8: ["-rotate", "90"],
  }
  for (let o = 1; o <= 8; o++) {
    const rawPath = join(tmpDir, `orient-${o}.jpg`)
    magick([uprightPath, ...inverseTransforms[o], "-strip", "-quality", "95", rawPath])
    const tagged = seedJpegMetadata(readFileSync(rawPath), { orientation: o, thumbnail: thumbBytes })
    writeFileSync(join(outDir, `orient-${o}.jpg`), tagged)
  }

  const smallRaw = join(tmpDir, "small.jpg")
  magick([uprightPath, "-strip", "-quality", "92", smallRaw])
  writeFileSync(
    join(outDir, "home-front-door-2026-11-15-oslo.jpg"),
    seedJpegMetadata(readFileSync(smallRaw), { orientation: 1, thumbnail: thumbBytes }),
  )

  const p3BasePng = join(tmpDir, "p3-base.png")
  magick([
    "-size", "640x480", "xc:rgb(128,128,128)",
    "-fill", "rgb(255,0,0)", "-draw", "rectangle 0,0 212,239",
    "-fill", "rgb(0,255,0)", "-draw", "rectangle 213,0 425,239",
    "-fill", "rgb(0,0,255)", "-draw", "rectangle 426,0 639,239",
    "-fill", "rgb(200,60,60)", "-draw", "rectangle 0,240 212,479",
    "-fill", "rgb(60,200,60)", "-draw", "rectangle 213,240 425,479",
    "-fill", "rgb(128,128,128)", "-draw", "rectangle 426,240 639,479",
    "-strip",
    "PNG24:" + p3BasePng,
  ])
  const p3JpgRaw = join(tmpDir, "p3-raw.jpg")
  magick([p3BasePng, "-strip", "-quality", "96", p3JpgRaw])
  writeFileSync(
    join(outDir, "p3-wide.jpg"),
    seedJpegMetadata(readFileSync(p3JpgRaw), { orientation: 1, icc: p3Icc, thumbnail: thumbBytes }),
  )
  writeFileSync(
    join(outDir, "p3-wide.png"),
    seedPngMetadata(readFileSync(p3BasePng), { icc: p3Icc }),
  )
  const srgbIccPath = join(tmpDir, "srgb.icc")
  writeFileSync(srgbIccPath, buildSrgbIcc())
  magick([join(outDir, "p3-wide.png"), "-profile", srgbIccPath, "-strip", "PNG24:" + join(outDir, "p3-reference-srgb.png")])

  const alphaRaw = join(tmpDir, "alpha-raw.png")
  magick([
    "-size", "1024x768", "xc:none",
    "-fill", "rgba(220,40,80,1.0)", "-draw", "roundrectangle 40,40 460,340 24,24",
    "-fill", "rgba(30,180,220,0.5)", "-draw", "circle 650,260 650,80",
    "-fill", "rgba(60,210,90,0.25)", "-draw", "rectangle 160,380 860,680",
    "-fill", "rgba(255,255,255,0.85)", "-draw", "circle 300,530 300,450",
    "-strip",
    "PNG32:" + alphaRaw,
  ])
  writeFileSync(join(outDir, "alpha-edges.png"), seedPngMetadata(readFileSync(alphaRaw)))

  const fontList = execFileSync("magick", ["-list", "font"], { encoding: "utf8" })
  const availableFonts = Array.from(fontList.matchAll(/Font:\s+(\S+)/g), (m) => m[1])
  const sansFont =
    availableFonts.find((f) => /^(DejaVu-Sans|Adwaita-Sans|Liberation-Sans|Noto-Sans)$/i.test(f)) ??
    availableFonts[0] ??
    "DejaVu-Sans"
  const monoFont =
    availableFonts.find((f) => /^(DejaVu-Sans-Mono|Adwaita-Mono|Liberation-Mono|JetBrains-Mono)$/i.test(f)) ??
    sansFont

  const textRaw = join(tmpDir, "screenshot-raw.png")
  magick([
    "-size", "2560x1440", "xc:#11161c",
    "-fill", "#1b222c", "-draw", "rectangle 0,0 420,1440",
    "-fill", "#2a3442", "-draw", "line 420,0 420,1440",
    "-fill", "#2a3442", "-draw", "line 420,96 2560,96",
    "-font", sansFont,
    "-fill", "#e6edf3", "-pointsize", "28", "-annotate", "+460+60", "#blabbrr-dev — Screenshot Clarity & Lossy WebP Proof (2560x1440)",
    "-fill", "#7ee787", "-pointsize", "20", "-annotate", "+460+160", "11:42 <alice> Check crisp 1px edges, small 14px/16px text, and color contrast at q=85.",
    "-font", monoFont,
    "-fill", "#e6edf3", "-pointsize", "16", "-annotate", "+460+210", "11:43 <bob> 0123456789 ABCDEFGHIJKLMNOPQRSTUVWXYZ abcdefghijklmnopqrstuvwxyz []{}()<>/\\|=+-*?!",
    "-fill", "#79c0ff", "-pointsize", "14", "-annotate", "+460+255", "11:44 <carol> https://files.example.org/pub/uploads/a2b3c4d5e6f7g2h3/kq7m2p4v9x3n5r8t.webp",
    "-fill", "#f0f6fc", "-draw", "rectangle 460,320 2480,760",
    "-font", sansFont,
    "-fill", "#1f2328", "-pointsize", "22", "-annotate", "+490+375", "Light Surface Block — High-Contrast Dark Text on White",
    "-fill", "#24292f", "-pointsize", "16", "-annotate", "+490+425", "The quick brown fox jumps over the lazy dog. 14px & 16px body copy must remain legible.",
    "-fill", "#cf222e", "-pointsize", "14", "-annotate", "+490+465", "ERROR 413: Payload Too Large — verify red-on-white chroma subsampling does not smear.",
    "-fill", "#0969da", "-pointsize", "14", "-annotate", "+490+505", "INFO 200: Direct upload prepared (WebP q85, longest edge 2048px, sRGB, metadata stripped).",
    "-font", monoFont,
    "-fill", "#1f2328", "-pointsize", "12", "-annotate", "+490+555", "12px mono: const policy = { mode: 'optimized', format: 'webp', quality: 85, maxEdge: 2048 };",
    "-fill", "#8b949e", "-pointsize", "15", "-annotate", "+30+140", "#general\n#blabbrr-dev\n#uploads\n#release",
    "-strip",
    "PNG24:" + textRaw,
  ])
  writeFileSync(join(outDir, "screenshot-text.png"), seedPngMetadata(readFileSync(textRaw)))

  for (const [label, w, h] of [
    ["photo-12mp.jpg", 4000, 3000],
    ["photo-24mp.jpg", 6000, 4000],
    ["photo-48mp.jpg", 8000, 6000],
  ]) {
    const raw = join(tmpDir, label)
    magick([
      "-size", "800x600", "plasma:fractal",
      "-resize", `${w}x${h}!`,
      "-attenuate", "0.18", "+noise", "Gaussian",
      "-fill", "rgba(255,255,255,0.85)", "-draw", `rectangle ${Math.round(w * 0.1)},${Math.round(h * 0.1)} ${Math.round(w * 0.3)},${Math.round(h * 0.22)}`,
      "-font", sansFont,
      "-fill", "#111111", "-pointsize", String(Math.round(h * 0.04)), "-annotate", `+${Math.round(w * 0.12)}+${Math.round(h * 0.18)}`, `${w}x${h}`,
      "-strip",
      "-quality", "88",
      raw,
    ])
    writeFileSync(join(outDir, label), seedJpegMetadata(readFileSync(raw), { orientation: 1, thumbnail: thumbBytes }))
  }

  const hdrBase = join(tmpDir, "hdr-sdr-base.jpg")
  const hdrGain = join(tmpDir, "hdr-gainmap.jpg")
  magick([
    "-size", "1280x960", "gradient:#102030-#f8f4e8",
    "-fill", "rgb(255,250,230)", "-draw", "circle 960,260 960,120",
    "-fill", "rgb(210,80,40)", "-draw", "rectangle 120,560 540,840",
    "-strip", "-quality", "92", hdrBase,
  ])
  magick([
    "-size", "320x240", "xc:#202020",
    "-fill", "#ffffff", "-draw", "circle 240,65 240,30",
    "-strip", "-quality", "80", hdrGain,
  ])
  const gainXml =
    `<hdrgm:Version xmlns:hdrgm="http://ns.adobe.com/hdr-gain-map/1.0/">1.0</hdrgm:Version>` +
    `<hdrgm:GainMapMax xmlns:hdrgm="http://ns.adobe.com/hdr-gain-map/1.0/">2.5</hdrgm:GainMapMax>`
  const sdrPrimary = seedJpegMetadata(readFileSync(hdrBase), {
    orientation: 1,
    extraXmp: gainXml,
    trailing: false,
  })
  writeFileSync(join(outDir, "hdr-ultrahdr.jpg"), Buffer.concat([sdrPrimary, readFileSync(hdrGain)]))
  magick([hdrBase, "-strip", "PNG24:" + join(outDir, "hdr-ultrahdr-reference-sdr.png")])

  const pqBase = join(tmpDir, "pq-base.png")
  magick(["-size", "640x480", "gradient:#101010-#f0f0f0", "-strip", "PNG24:" + pqBase])
  writeFileSync(
    join(outDir, "hdr-pq-cicp.png"),
    seedPngMetadata(readFileSync(pqBase), { cicp: [9, 16, 0, 1] }),
  )

  const f1 = join(tmpDir, "frame1.png")
  const f2 = join(tmpDir, "frame2.png")
  magick(["-size", "128x128", "xc:#cc3333", "-strip", "PNG24:" + f1])
  magick(["-size", "128x128", "xc:#3333cc", "-strip", "PNG24:" + f2])
  magick(["-delay", "20", "-loop", "0", f1, f2, join(outDir, "anim-gif.gif")])
  magick([f1, join(outDir, "static-gif.gif")])
  magick(["-delay", "20", "-loop", "0", f1, f2, "APNG:" + join(outDir, "anim-apng.png")])
  writeFileSync(join(outDir, "static-png-control.png"), seedPngMetadata(readFileSync(f1)))
  magick(["-delay", "20", "-loop", "0", f1, f2, join(outDir, "anim-webp.webp")])
  magick([f1, "-quality", "85", join(outDir, "static-webp-control.webp")])

  const validJpg = readFileSync(join(outDir, "home-front-door-2026-11-15-oslo.jpg"))
  writeFileSync(join(outDir, "corrupt-truncated.jpg"), validJpg.subarray(0, Math.floor(validJpg.length / 4)))
  writeFileSync(join(outDir, "corrupt-empty.jpg"), Buffer.alloc(0))
  writeFileSync(join(outDir, "mislabeled-html.jpg"), Buffer.from("<!doctype html><html><body>not an image</body></html>"))
  writeFileSync(join(outDir, "mislabeled-png-as-jpg.jpg"), readFileSync(join(outDir, "static-png-control.png")))
  writeFileSync(join(outDir, "oversized-dims.png"), buildOversizedHeaderPng(24000, 24000))

  const manifest = {}
  const entries = [
    "orient-1.jpg", "orient-2.jpg", "orient-3.jpg", "orient-4.jpg",
    "orient-5.jpg", "orient-6.jpg", "orient-7.jpg", "orient-8.jpg",
    "home-front-door-2026-11-15-oslo.jpg",
    "p3-wide.jpg", "p3-wide.png",
    "alpha-edges.png",
    "screenshot-text.png",
    "photo-12mp.jpg", "photo-24mp.jpg", "photo-48mp.jpg",
    "hdr-ultrahdr.jpg", "hdr-pq-cicp.png",
    "anim-gif.gif", "static-gif.gif",
    "anim-apng.png", "static-png-control.png",
    "anim-webp.webp", "static-webp-control.webp",
    "corrupt-truncated.jpg", "corrupt-empty.jpg",
    "mislabeled-html.jpg", "mislabeled-png-as-jpg.jpg",
    "oversized-dims.png",
  ]
  for (const name of entries) {
    const buf = readFileSync(join(outDir, name))
    manifest[name] = { bytes: buf.length, sha256: sha256(buf) }
  }
  writeFileSync(join(outDir, "manifest.json"), JSON.stringify({ markers: SYNTH_MARKERS, files: manifest }, null, 2))
  console.log(`Generated ${entries.length} fixtures in ${outDir}`)
}

if (import.meta.url === `file://${process.argv[1]}`) {
  generateAll(process.argv[2] ?? DEFAULT_OUT_DIR)
}
