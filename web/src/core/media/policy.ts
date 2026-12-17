export type MediaMode = "optimized" | "original-resolution" | "original-file"

export type OutputFormat = "webp" | "jpeg" | "png"

export type InputContainer = "jpeg" | "png" | "gif" | "webp" | "heic" | "unknown"

export interface MediaLimits {
  readonly maxInputBytes: number
  readonly maxDimension: number
  readonly maxPixels: number
  readonly maxOutputBytes: number
  readonly concurrency: number
}

export interface ImagePolicy {
  readonly mode: MediaMode
  readonly format: OutputFormat
  readonly quality: number
  readonly maxEdge: number
  readonly limits: MediaLimits
}

export interface Dimensions {
  readonly width: number
  readonly height: number
}

export interface SniffResult {
  readonly container: InputContainer
  readonly animated: boolean
  readonly animationReason?: string
  readonly webpChunk?: "VP8 " | "VP8L" | "VP8X" | "unknown"
}

export interface HdrMarkers {
  readonly hasGainMap: boolean
  readonly hasCicpHdr: boolean
  readonly transferCharacteristics?: number
  readonly reason?: string
}

export type PrepareErrorCode =
  | "unsupported-format"
  | "animated-image"
  | "corrupt-input"
  | "input-too-large"
  | "dimensions-too-large"
  | "pixels-too-large"
  | "output-too-large"
  | "encoder-unavailable"
  | "encoder-mismatch"
  | "hdr-render-failed"
  | "cancelled"
  | "empty-output"

export interface PrepareFailure {
  readonly ok: false
  readonly code: PrepareErrorCode
  readonly message: string
  readonly offerOriginal: boolean
}

export interface PreparedMedia {
  readonly ok: true
  readonly bytes: Uint8Array
  readonly mime: string
  readonly extension: string
  readonly filename: string
  readonly width: number
  readonly height: number
  readonly mode: MediaMode
  readonly encoder: string
  readonly strippedMetadata: boolean
  readonly hdrDowngraded: boolean
}

export type PrepareOutcome = PreparedMedia | PrepareFailure

export interface PrepareRequest {
  readonly bytes: Uint8Array
  readonly filename: string
  readonly policy: ImagePolicy
  readonly signal?: AbortSignal
}

export interface MediaAdapter {
  readonly name: string
  prepare(request: PrepareRequest): Promise<PrepareOutcome>
}

export const DEFAULT_MEDIA_LIMITS: MediaLimits = {
  maxInputBytes: 50 * 1024 * 1024,
  maxDimension: 16384,
  maxPixels: 50_000_000,
  maxOutputBytes: 25 * 1024 * 1024,
  concurrency: 1,
}

export const DEFAULT_IMAGE_POLICY: ImagePolicy = {
  mode: "optimized",
  format: "webp",
  quality: 85,
  maxEdge: 2048,
  limits: DEFAULT_MEDIA_LIMITS,
}

export const ORIGINAL_RESOLUTION_POLICY: ImagePolicy = {
  mode: "original-resolution",
  format: "png",
  quality: 100,
  maxEdge: 0,
  limits: DEFAULT_MEDIA_LIMITS,
}

export function formatMime(format: OutputFormat): string {
  switch (format) {
    case "webp":
      return "image/webp"
    case "jpeg":
      return "image/jpeg"
    case "png":
      return "image/png"
  }
}

export function formatExtension(format: OutputFormat): string {
  switch (format) {
    case "webp":
      return "webp"
    case "jpeg":
      return "jpg"
    case "png":
      return "png"
  }
}

export function clampQuality(quality: number): number {
  if (!Number.isFinite(quality)) return 85
  return Math.max(1, Math.min(100, Math.round(quality)))
}

export function fitWithinEdge(width: number, height: number, maxEdge: number): Dimensions {
  if (width <= 0 || height <= 0) {
    return { width: 0, height: 0 }
  }
  if (maxEdge <= 0) {
    return { width, height }
  }
  const longest = Math.max(width, height)
  if (longest <= maxEdge) {
    return { width, height }
  }
  const scale = maxEdge / longest
  return {
    width: Math.max(1, Math.round(width * scale)),
    height: Math.max(1, Math.round(height * scale)),
  }
}

export function validateInputSize(byteLength: number, limits: MediaLimits): PrepareFailure | null {
  if (byteLength <= 0) {
    return {
      ok: false,
      code: "corrupt-input",
      message: "Image file is empty.",
      offerOriginal: false,
    }
  }
  if (byteLength > limits.maxInputBytes) {
    return {
      ok: false,
      code: "input-too-large",
      message: `Image exceeds the ${Math.round(limits.maxInputBytes / (1024 * 1024))} MiB local decode limit.`,
      offerOriginal: false,
    }
  }
  return null
}

export function validateDimensions(width: number, height: number, limits: MediaLimits): PrepareFailure | null {
  if (!Number.isInteger(width) || !Number.isInteger(height) || width <= 0 || height <= 0) {
    return {
      ok: false,
      code: "corrupt-input",
      message: "Image has invalid dimensions.",
      offerOriginal: false,
    }
  }
  if (width > limits.maxDimension || height > limits.maxDimension) {
    return {
      ok: false,
      code: "dimensions-too-large",
      message: `Image dimensions ${width}x${height} exceed the ${limits.maxDimension}px safety limit.`,
      offerOriginal: false,
    }
  }
  if (width * height > limits.maxPixels) {
    return {
      ok: false,
      code: "pixels-too-large",
      message: `Image pixel count (${width * height}) exceeds the ${limits.maxPixels} pixel safety limit.`,
      offerOriginal: false,
    }
  }
  return null
}

function readAscii(bytes: Uint8Array, offset: number, length: number): string {
  if (offset < 0 || offset + length > bytes.length) return ""
  let out = ""
  for (let i = 0; i < length; i++) {
    out += String.fromCharCode(bytes[offset + i] ?? 0)
  }
  return out
}

function readU32BE(bytes: Uint8Array, offset: number): number {
  return (
    (((bytes[offset] ?? 0) << 24) |
      ((bytes[offset + 1] ?? 0) << 16) |
      ((bytes[offset + 2] ?? 0) << 8) |
      (bytes[offset + 3] ?? 0)) >>>
    0
  )
}

function readU32LE(bytes: Uint8Array, offset: number): number {
  return (
    ((bytes[offset] ?? 0) |
      ((bytes[offset + 1] ?? 0) << 8) |
      ((bytes[offset + 2] ?? 0) << 16) |
      ((bytes[offset + 3] ?? 0) << 24)) >>>
    0
  )
}

function detectApng(bytes: Uint8Array): boolean {
  let offset = 8
  while (offset + 12 <= bytes.length) {
    const length = readU32BE(bytes, offset)
    const type = readAscii(bytes, offset + 4, 4)
    if (type === "acTL") return true
    if (type === "IDAT" || type === "IEND") return false
    const next = offset + 12 + length
    if (next <= offset || next > bytes.length) return false
    offset = next
  }
  return false
}

function detectAnimatedGif(bytes: Uint8Array): boolean {
  if (bytes.length < 14) return false
  let offset = 10
  const packed = bytes[offset] ?? 0
  offset = 13
  if ((packed & 0x80) !== 0) {
    const tableSize = 3 * (1 << ((packed & 0x07) + 1))
    offset += tableSize
  }
  let frames = 0
  while (offset < bytes.length) {
    const marker = bytes[offset] ?? 0
    if (marker === 0x3b) break
    if (marker === 0x2c) {
      frames++
      if (frames >= 2) return true
      if (offset + 10 > bytes.length) break
      const imgPacked = bytes[offset + 9] ?? 0
      offset += 10
      if ((imgPacked & 0x80) !== 0) {
        offset += 3 * (1 << ((imgPacked & 0x07) + 1))
      }
      offset += 1
      while (offset < bytes.length) {
        const subLen = bytes[offset] ?? 0
        offset += 1
        if (subLen === 0) break
        offset += subLen
      }
    } else if (marker === 0x21) {
      offset += 2
      while (offset < bytes.length) {
        const subLen = bytes[offset] ?? 0
        offset += 1
        if (subLen === 0) break
        offset += subLen
      }
    } else {
      break
    }
  }
  return false
}

function inspectWebp(bytes: Uint8Array): SniffResult {
  if (bytes.length < 16) {
    return { container: "webp", animated: false, webpChunk: "unknown" }
  }
  const first = readAscii(bytes, 12, 4)
  if (first === "VP8 ") {
    return { container: "webp", animated: false, webpChunk: "VP8 " }
  }
  if (first === "VP8L") {
    return { container: "webp", animated: false, webpChunk: "VP8L" }
  }
  if (first === "VP8X") {
    const flags = bytes[20] ?? 0
    if ((flags & 0x02) !== 0) {
      return {
        container: "webp",
        animated: true,
        animationReason: "WebP VP8X animation flag set",
        webpChunk: "VP8X",
      }
    }
    let offset = 12
    while (offset + 8 <= bytes.length) {
      const fourcc = readAscii(bytes, offset, 4)
      const size = readU32LE(bytes, offset + 4)
      if (fourcc === "ANIM" || fourcc === "ANMF") {
        return {
          container: "webp",
          animated: true,
          animationReason: `WebP ${fourcc} chunk present`,
          webpChunk: "VP8X",
        }
      }
      const padded = size + (size & 1)
      const next = offset + 8 + padded
      if (next <= offset || next > bytes.length) break
      offset = next
    }
    return { container: "webp", animated: false, webpChunk: "VP8X" }
  }
  return { container: "webp", animated: false, webpChunk: "unknown" }
}

const HEIC_BRANDS = new Set(["heic", "heix", "hevc", "hevx", "heim", "heis", "mif1", "msf1"])

function isHeicHeader(bytes: Uint8Array): boolean {
  if (bytes.length < 16) return false
  if (readAscii(bytes, 4, 4) !== "ftyp") return false
  const boxSize = Math.min(bytes.length, readU32BE(bytes, 0))
  const major = readAscii(bytes, 8, 4)
  if (HEIC_BRANDS.has(major)) return true
  for (let offset = 16; offset + 4 <= boxSize; offset += 4) {
    if (HEIC_BRANDS.has(readAscii(bytes, offset, 4))) return true
  }
  return false
}

export function detectContainer(bytes: Uint8Array): SniffResult {
  if (bytes.length >= 3 && bytes[0] === 0xff && bytes[1] === 0xd8 && bytes[2] === 0xff) {
    return { container: "jpeg", animated: false }
  }
  if (
    bytes.length >= 8 &&
    bytes[0] === 0x89 &&
    bytes[1] === 0x50 &&
    bytes[2] === 0x4e &&
    bytes[3] === 0x47 &&
    bytes[4] === 0x0d &&
    bytes[5] === 0x0a &&
    bytes[6] === 0x1a &&
    bytes[7] === 0x0a
  ) {
    const animated = detectApng(bytes)
    return animated
      ? { container: "png", animated: true, animationReason: "PNG acTL animation chunk present" }
      : { container: "png", animated: false }
  }
  if (bytes.length >= 6) {
    const sig = readAscii(bytes, 0, 6)
    if (sig === "GIF87a" || sig === "GIF89a") {
      const animated = detectAnimatedGif(bytes)
      return animated
        ? { container: "gif", animated: true, animationReason: "GIF contains multiple image frames" }
        : { container: "gif", animated: false }
    }
  }
  if (bytes.length >= 12 && readAscii(bytes, 0, 4) === "RIFF" && readAscii(bytes, 8, 4) === "WEBP") {
    return inspectWebp(bytes)
  }
  if (isHeicHeader(bytes)) {
    return { container: "heic", animated: false }
  }
  return { container: "unknown", animated: false }
}

function indexOfAscii(bytes: Uint8Array, needle: string, limit: number): number {
  const max = Math.min(bytes.length, limit)
  if (needle.length === 0 || needle.length > max) return -1
  const first = needle.charCodeAt(0)
  for (let i = 0; i <= max - needle.length; i++) {
    if (bytes[i] !== first) continue
    let matched = true
    for (let j = 1; j < needle.length; j++) {
      if (bytes[i + j] !== needle.charCodeAt(j)) {
        matched = false
        break
      }
    }
    if (matched) return i
  }
  return -1
}

export function detectHdrMarkers(bytes: Uint8Array): HdrMarkers {
  const sniff = detectContainer(bytes)
  if (sniff.container === "png") {
    let offset = 8
    while (offset + 12 <= bytes.length) {
      const length = readU32BE(bytes, offset)
      const type = readAscii(bytes, offset + 4, 4)
      if (type === "cICP" && length >= 4 && offset + 12 <= bytes.length) {
        const transfer = bytes[offset + 9] ?? 0
        if (transfer === 16 || transfer === 18) {
          return {
            hasGainMap: false,
            hasCicpHdr: true,
            transferCharacteristics: transfer,
            reason: transfer === 16 ? "PNG cICP PQ (SMPTE ST 2084)" : "PNG cICP HLG (ARIB STD-B67)",
          }
        }
      }
      if (type === "IDAT" || type === "IEND") break
      const next = offset + 12 + length
      if (next <= offset || next > bytes.length) break
      offset = next
    }
    return { hasGainMap: false, hasCicpHdr: false }
  }
  if (sniff.container === "jpeg") {
    const scanWindow = Math.min(bytes.length, 262_144)
    const hasHdrgm =
      indexOfAscii(bytes, "hdrgm:", scanWindow) >= 0 ||
      indexOfAscii(bytes, "http://ns.adobe.com/hdr-gain-map/1.0/", scanWindow) >= 0 ||
      indexOfAscii(bytes, "GainMap", scanWindow) >= 0
    if (hasHdrgm) {
      return {
        hasGainMap: true,
        hasCicpHdr: false,
        reason: "JPEG HDR gain map metadata present",
      }
    }
  }
  return { hasGainMap: false, hasCicpHdr: false }
}

export function verifyEncodedBytes(
  bytes: Uint8Array,
  expectedFormat: OutputFormat,
  requireLossyWebp: boolean,
): PrepareFailure | null {
  if (bytes.length === 0) {
    return {
      ok: false,
      code: "empty-output",
      message: "Encoder produced empty output.",
      offerOriginal: true,
    }
  }
  const sniff = detectContainer(bytes)
  if (expectedFormat === "png") {
    if (sniff.container !== "png") {
      return {
        ok: false,
        code: "encoder-mismatch",
        message: `Expected PNG output, got ${sniff.container}.`,
        offerOriginal: true,
      }
    }
    return null
  }
  if (expectedFormat === "jpeg") {
    if (sniff.container !== "jpeg") {
      return {
        ok: false,
        code: "encoder-mismatch",
        message: `Expected JPEG output, got ${sniff.container}.`,
        offerOriginal: true,
      }
    }
    return null
  }
  if (sniff.container !== "webp") {
    return {
      ok: false,
      code: "encoder-mismatch",
      message: `Expected WebP output, got ${sniff.container} (silent encoder fallback).`,
      offerOriginal: true,
    }
  }
  if (!requireLossyWebp) return null
  if (sniff.webpChunk === "VP8 ") return null
  if (sniff.webpChunk === "VP8L") {
    return {
      ok: false,
      code: "encoder-mismatch",
      message: "Expected lossy WebP (VP8), got lossless WebP (VP8L).",
      offerOriginal: true,
    }
  }
  if (sniff.webpChunk === "VP8X") {
    let offset = 12
    let sawLossy = false
    let sawLossless = false
    while (offset + 8 <= bytes.length) {
      const fourcc = readAscii(bytes, offset, 4)
      const size = readU32LE(bytes, offset + 4)
      if (fourcc === "VP8 ") sawLossy = true
      if (fourcc === "VP8L") sawLossless = true
      const padded = size + (size & 1)
      const next = offset + 8 + padded
      if (next <= offset || next > bytes.length) break
      offset = next
    }
    if (sawLossy && !sawLossless) return null
    return {
      ok: false,
      code: "encoder-mismatch",
      message: sawLossless
        ? "Expected lossy WebP (VP8), got extended lossless WebP (VP8X+VP8L)."
        : "WebP container did not contain a lossy VP8 bitstream.",
      offerOriginal: true,
    }
  }
  return {
    ok: false,
    code: "encoder-mismatch",
    message: "WebP output has an unrecognized bitstream chunk.",
    offerOriginal: true,
  }
}

export function validateContainerComplete(bytes: Uint8Array, container: InputContainer): PrepareFailure | null {
  if (container === "jpeg") {
    let off = 2
    let sawSos = false
    while (off + 4 <= bytes.length) {
      if (bytes[off] !== 0xff) break
      while (off + 1 < bytes.length && bytes[off + 1] === 0xff) off++
      if (off + 1 >= bytes.length) break
      const marker = bytes[off + 1] ?? 0
      if (marker === 0xda) {
        sawSos = true
        off += 2
        break
      }
      if (marker === 0xd9) return null
      if (marker === 0x01 || (marker >= 0xd0 && marker <= 0xd8)) {
        off += 2
        continue
      }
      if (off + 4 > bytes.length) break
      const segLen = ((bytes[off + 2] ?? 0) << 8) | (bytes[off + 3] ?? 0)
      if (segLen < 2 || off + 2 + segLen > bytes.length) break
      off += 2 + segLen
    }
    if (sawSos) {
      for (let i = off; i + 1 < bytes.length; i++) {
        if (bytes[i] === 0xff && bytes[i + 1] === 0xd9) return null
      }
    }
    return {
      ok: false,
      code: "corrupt-input",
      message: "JPEG file is truncated (missing scan or EOI marker).",
      offerOriginal: false,
    }
  }
  if (container === "png") {
    let off = 8
    while (off + 12 <= bytes.length) {
      const len = readU32BE(bytes, off)
      const type = readAscii(bytes, off + 4, 4)
      const next = off + 12 + len
      if (next <= off || next > bytes.length) break
      if (type === "IEND") return null
      off = next
    }
    return {
      ok: false,
      code: "corrupt-input",
      message: "PNG file is truncated (missing IEND chunk).",
      offerOriginal: false,
    }
  }
  if (container === "webp") {
    if (bytes.length < 12) {
      return { ok: false, code: "corrupt-input", message: "WebP file is truncated.", offerOriginal: false }
    }
    const riffSize = readU32LE(bytes, 4)
    if (riffSize < 4 || 8 + riffSize > bytes.length) {
      return { ok: false, code: "corrupt-input", message: "WebP file is truncated.", offerOriginal: false }
    }
    return null
  }
  if (container === "gif") {
    if (bytes.length < 14 || !bytes.includes(0x3b)) {
      return { ok: false, code: "corrupt-input", message: "GIF file is truncated.", offerOriginal: false }
    }
    return null
  }
  return null
}

const NAME_ALPHABET = "abcdefghijklmnopqrstuvwxyz234567"

export function randomUploadName(extension: string, randomBytes: Uint8Array): string {
  const cleanExt = extension.replace(/^\.+/, "").toLowerCase()
  const count = Math.max(16, randomBytes.length)
  let stem = ""
  for (let i = 0; i < count; i++) {
    const value = randomBytes[i % randomBytes.length] ?? 0
    stem += NAME_ALPHABET[value & 31] ?? "a"
  }
  return `${stem}.${cleanExt}`
}
