import { execFileSync } from "node:child_process"
import { createHash } from "node:crypto"
import { readFileSync } from "node:fs"
import { inflateSync } from "node:zlib"

import { SYNTH_MARKERS } from "../fixtures/generate-webp-fixtures.mjs"

export function sha256(buf) {
  return createHash("sha256").update(buf).digest("hex")
}

export function parseWebpChunks(buf) {
  if (buf.length < 12 || buf.subarray(0, 4).toString("ascii") !== "RIFF" || buf.subarray(8, 12).toString("ascii") !== "WEBP") {
    return null
  }
  const declaredSize = buf.readUInt32LE(4)
  const expectedEnd = 8 + declaredSize
  const trailingBytes = Math.max(0, buf.length - expectedEnd)
  const chunks = []
  let off = 12
  const limit = Math.min(buf.length, expectedEnd)
  while (off + 8 <= limit) {
    const fourcc = buf.subarray(off, off + 4).toString("ascii")
    const size = buf.readUInt32LE(off + 4)
    const dataStart = off + 8
    const dataEnd = Math.min(limit, dataStart + size)
    chunks.push({ fourcc, size, data: buf.subarray(dataStart, dataEnd) })
    off = dataStart + size + (size & 1)
  }
  const hasLossyVp8 = chunks.some((c) => c.fourcc === "VP8 ")
  const hasLosslessVp8l = chunks.some((c) => c.fourcc === "VP8L")
  const hasAlpha = chunks.some((c) => c.fourcc === "ALPH") || (chunks[0]?.fourcc === "VP8X" && ((chunks[0].data[0] ?? 0) & 0x10) !== 0)
  const hasExif = chunks.some((c) => c.fourcc === "EXIF")
  const hasXmp = chunks.some((c) => c.fourcc === "XMP ")
  const hasIccp = chunks.some((c) => c.fourcc === "ICCP")
  const hasAnim = chunks.some((c) => c.fourcc === "ANIM" || c.fourcc === "ANMF")
  return {
    container: "webp",
    chunks: chunks.map((c) => ({ fourcc: c.fourcc, size: c.size })),
    hasLossyVp8,
    hasLosslessVp8l,
    hasAlpha,
    hasExif,
    hasXmp,
    hasIccp,
    hasAnim,
    trailingBytes,
    rawChunks: chunks,
  }
}

export function parsePngChunks(buf) {
  const sig = Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a])
  if (buf.length < 8 || !buf.subarray(0, 8).equals(sig)) return null
  const chunks = []
  let off = 8
  let iendEnd = buf.length
  while (off + 12 <= buf.length) {
    const len = buf.readUInt32BE(off)
    const type = buf.subarray(off + 4, off + 8).toString("ascii")
    const data = buf.subarray(off + 8, off + 8 + len)
    chunks.push({ type, size: len, data })
    off += 12 + len
    if (type === "IEND") {
      iendEnd = off
      break
    }
  }
  const ihdr = chunks.find((c) => c.type === "IHDR")
  const width = ihdr ? ihdr.data.readUInt32BE(0) : 0
  const height = ihdr ? ihdr.data.readUInt32BE(4) : 0
  const bitDepth = ihdr ? ihdr.data[8] : 0
  const colorType = ihdr ? ihdr.data[9] : 0
  const forbiddenTypes = new Set(["eXIf", "tEXt", "zTXt", "iTXt", "tIME", "acTL", "fcTL", "fdAT"])
  const unexpectedMetadataChunks = chunks.filter((c) => forbiddenTypes.has(c.type)).map((c) => c.type)
  return {
    container: "png",
    width,
    height,
    bitDepth,
    colorType,
    hasAlpha: colorType === 4 || colorType === 6 || chunks.some((c) => c.type === "tRNS"),
    chunks: chunks.map((c) => ({ type: c.type, size: c.size })),
    unexpectedMetadataChunks,
    trailingBytes: Math.max(0, buf.length - iendEnd),
    rawChunks: chunks,
  }
}

export function scanSyntheticMarkers(buf, extraMarkers = []) {
  const markers = [...SYNTH_MARKERS, ...extraMarkers]
  const hits = []
  const latin1 = buf.toString("latin1")
  for (const marker of markers) {
    if (latin1.includes(marker)) hits.push({ where: "raw", marker })
  }
  const png = parsePngChunks(buf)
  if (png) {
    for (const c of png.rawChunks) {
      if (c.type === "zTXt" || c.type === "iCCP") {
        const nul = c.data.indexOf(0)
        if (nul >= 0 && nul + 2 < c.data.length) {
          try {
            const inflated = inflateSync(c.data.subarray(nul + 2)).toString("latin1")
            for (const marker of markers) {
              if (inflated.includes(marker)) hits.push({ where: `png:${c.type}`, marker })
            }
          } catch {
            // ignore non-zlib data
          }
        }
      }
    }
  }
  const webp = parseWebpChunks(buf)
  if (webp) {
    for (const c of webp.rawChunks) {
      if (c.fourcc === "ICCP" || c.fourcc === "EXIF" || c.fourcc === "XMP ") {
        const txt = c.data.toString("latin1")
        for (const marker of markers) {
          if (txt.includes(marker)) hits.push({ where: `webp:${c.fourcc}`, marker })
        }
      }
    }
  }
  return hits
}

export function decodeWithMagick(filePath) {
  const ident = execFileSync(
    "magick",
    ["identify", "-format", "%m|%w|%h|%[channels]|%[colorspace]|%[profiles]", filePath],
    { encoding: "utf8" },
  ).trim()
  const [format, w, h, channels, colorspace, profiles] = ident.split("|")
  const raw = execFileSync("magick", [filePath, "-depth", "8", "RGBA:-"], {
    maxBuffer: 256 * 1024 * 1024,
  })
  return {
    format,
    width: Number(w),
    height: Number(h),
    channels,
    colorspace,
    profiles: profiles ? profiles.split(",").filter(Boolean) : [],
    rgba: raw,
  }
}

export function probeWithFfprobe(filePath) {
  const out = execFileSync(
    "ffprobe",
    ["-v", "error", "-select_streams", "v:0", "-show_entries", "stream=codec_name,width,height,pix_fmt", "-of", "json", filePath],
    { encoding: "utf8" },
  )
  const parsed = JSON.parse(out)
  return parsed.streams?.[0] ?? null
}

export function compareRgba(a, b) {
  if (a.length !== b.length) {
    throw new Error(`RGBA length mismatch: ${a.length} vs ${b.length}`)
  }
  let sumSq = 0
  let maxDiff = 0
  let sumAbs = 0
  const n = a.length
  for (let i = 0; i < n; i++) {
    const d = Math.abs(a[i] - b[i])
    if (d > maxDiff) maxDiff = d
    sumAbs += d
    sumSq += d * d
  }
  const mse = sumSq / n
  const psnr = mse === 0 ? Infinity : 10 * Math.log10((255 * 255) / mse)
  return {
    meanAbsDiff: Number((sumAbs / n).toFixed(3)),
    maxDiff,
    psnr: Number.isFinite(psnr) ? Number(psnr.toFixed(2)) : 999,
  }
}

export function magickSsim(pathA, pathB) {
  try {
    const out = execFileSync("magick", ["compare", "-metric", "SSIM", pathA, pathB, "null:"], {
      encoding: "utf8",
      stdio: ["ignore", "pipe", "pipe"],
    })
    return Number(out.trim().split(/\s+/)[0])
  } catch (err) {
    const txt = String(err.stderr ?? err.stdout ?? "").trim()
    const num = Number(txt.split(/\s+/)[0])
    return Number.isFinite(num) ? num : null
  }
}

export function samplePixel(rgba, width, x, y) {
  const i = (y * width + x) * 4
  return [rgba[i], rgba[i + 1], rgba[i + 2], rgba[i + 3]]
}

export function checkUprightQuadrants(rgba, width, height) {
  const tl = samplePixel(rgba, width, Math.floor(width * 0.25), Math.floor(height * 0.25))
  const tr = samplePixel(rgba, width, Math.floor(width * 0.75), Math.floor(height * 0.25))
  const bl = samplePixel(rgba, width, Math.floor(width * 0.25), Math.floor(height * 0.75))
  const fTopBar = samplePixel(rgba, width, Math.floor(width * (500 / 640)), Math.floor(height * (295 / 480)))
  const fBottomOpen = samplePixel(rgba, width, Math.floor(width * (500 / 640)), Math.floor(height * (420 / 480)))
  const fStemLeft = samplePixel(rgba, width, Math.floor(width * (415 / 640)), Math.floor(height * (360 / 480)))
  const fRightOpen = samplePixel(rgba, width, Math.floor(width * (580 / 640)), Math.floor(height * (360 / 480)))

  const ok =
    tl[0] > 180 && tl[1] < 80 && tl[2] < 80 &&
    tr[1] > 160 && tr[0] < 80 && tr[2] < 80 &&
    bl[2] > 180 && bl[0] < 80 && bl[1] < 120 &&
    fTopBar[0] < 60 && fTopBar[1] < 60 && fTopBar[2] < 60 &&
    fStemLeft[0] < 60 && fStemLeft[1] < 60 && fStemLeft[2] < 60 &&
    fBottomOpen[0] > 180 && fBottomOpen[1] > 160 &&
    fRightOpen[0] > 180 && fRightOpen[1] > 160

  return { ok, tl, tr, bl, fTopBar, fStemLeft, fBottomOpen, fRightOpen }
}

export function inspectOutputFile(filePath, expectedFormat, { extraMarkers = [] } = {}) {
  const buf = readFileSync(filePath)
  const webp = parseWebpChunks(buf)
  const png = parsePngChunks(buf)
  const markerHits = scanSyntheticMarkers(buf, extraMarkers)
  const decoded = decodeWithMagick(filePath)
  const ffprobe = probeWithFfprobe(filePath)
  const metadataClean =
    markerHits.length === 0 &&
    (webp ? !webp.hasExif && !webp.hasXmp && !webp.hasAnim && webp.trailingBytes === 0 : true) &&
    (png ? png.unexpectedMetadataChunks.length === 0 && png.trailingBytes === 0 : true)

  const formatMatches =
    (expectedFormat === "webp" && webp !== null && webp.hasLossyVp8 && !webp.hasLosslessVp8l && decoded.format === "WEBP" && ffprobe?.codec_name === "webp") ||
    (expectedFormat === "png" && png !== null && decoded.format === "PNG" && ffprobe?.codec_name === "png")

  return {
    bytes: buf.length,
    sha256: sha256(buf),
    container: webp ? "webp" : png ? "png" : "other",
    chunks: webp ? webp.chunks : png ? png.chunks : [],
    hasLossyVp8: webp?.hasLossyVp8 ?? false,
    hasLosslessVp8l: webp?.hasLosslessVp8l ?? false,
    hasIccp: webp?.hasIccp ?? false,
    hasAlpha: webp?.hasAlpha ?? png?.hasAlpha ?? false,
    trailingBytes: webp?.trailingBytes ?? png?.trailingBytes ?? 0,
    markerHits,
    metadataClean,
    formatMatches,
    magick: {
      format: decoded.format,
      width: decoded.width,
      height: decoded.height,
      channels: decoded.channels,
      colorspace: decoded.colorspace,
      profiles: decoded.profiles,
    },
    ffprobe,
    rgba: decoded.rgba,
  }
}
