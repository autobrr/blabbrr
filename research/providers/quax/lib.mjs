import crypto from "node:crypto"
import zlib from "node:zlib"

function crc32(buffer) {
  let crc = 0xffffffff
  for (let i = 0; i < buffer.length; i++) {
    crc ^= buffer[i]
    for (let bit = 0; bit < 8; bit++) {
      crc = (crc >>> 1) ^ (0xedb88320 & -(crc & 1))
    }
  }
  return (crc ^ 0xffffffff) >>> 0
}

function pngChunk(type, data) {
  const typeBytes = Buffer.from(type, "ascii")
  const length = Buffer.alloc(4)
  length.writeUInt32BE(data.length, 0)
  const crcInput = Buffer.concat([typeBytes, data])
  const crc = Buffer.alloc(4)
  crc.writeUInt32BE(crc32(crcInput), 0)
  return Buffer.concat([length, typeBytes, data, crc])
}

/**
 * Generates a tiny (~1 KB) valid RGB PNG containing random pixel data and zero
 * metadata chunks (only IHDR, IDAT, IEND).
 */
export function generateRandomPng({ width = 18, height = 18 } = {}) {
  const signature = Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a])

  const ihdr = Buffer.alloc(13)
  ihdr.writeUInt32BE(width, 0)
  ihdr.writeUInt32BE(height, 4)
  ihdr[8] = 8 // bit depth
  ihdr[9] = 2 // color type: truecolor RGB
  ihdr[10] = 0 // compression
  ihdr[11] = 0 // filter
  ihdr[12] = 0 // interlace

  const stride = 1 + width * 3
  const raw = Buffer.alloc(stride * height)
  for (let y = 0; y < height; y++) {
    const offset = y * stride
    raw[offset] = 0 // filter type 0 (None)
    crypto.randomFillSync(raw, offset + 1, width * 3)
  }

  const compressed = zlib.deflateSync(raw, { level: 6 })
  const buffer = Buffer.concat([
    signature,
    pngChunk("IHDR", ihdr),
    pngChunk("IDAT", compressed),
    pngChunk("IEND", Buffer.alloc(0)),
  ])

  return {
    bytes: buffer,
    size: buffer.length,
    sha256: crypto.createHash("sha256").update(buffer).digest("hex"),
    chunks: listPngChunks(buffer),
  }
}

export function listPngChunks(buffer) {
  const chunks = []
  let offset = 8
  while (offset + 12 <= buffer.length) {
    const length = buffer.readUInt32BE(offset)
    const type = buffer.subarray(offset + 4, offset + 8).toString("ascii")
    chunks.push({ type, length })
    offset += 12 + length
  }
  return chunks
}

const DISALLOWED_PATHS = new Set([
  "/",
  "/upload",
  "/upload.php",
  "/tos",
  "/report",
  "/donate",
  "/grill",
  "/favicon.ico",
  "/robots.txt",
])

/**
 * Validates a returned public link per blabbrr #51 rules:
 * - HTTPS only (unless allowHttpMock is true for local 127.0.0.1 mock tests)
 * - Exact expected public host
 * - No embedded credentials, control chars, or whitespace
 * - Not an upload, management, or static site URL
 */
export function validatePublicLink(rawUrl, { allowHttpMock = false, expectedHost = "qu.ax" } = {}) {
  if (typeof rawUrl !== "string" || rawUrl.length === 0) {
    return { ok: false, reason: "missing URL" }
  }
  if (/[\u0000-\u0020\u007f]/.test(rawUrl)) {
    return { ok: false, reason: "URL contains control characters or whitespace" }
  }

  let parsed
  try {
    parsed = new URL(rawUrl)
  } catch {
    return { ok: false, reason: "malformed URL" }
  }

  const allowedScheme = allowHttpMock ? parsed.protocol === "http:" || parsed.protocol === "https:" : parsed.protocol === "https:"
  if (!allowedScheme) {
    return { ok: false, reason: `unexpected scheme ${parsed.protocol}` }
  }

  if (parsed.username !== "" || parsed.password !== "") {
    return { ok: false, reason: "URL contains embedded credentials" }
  }

  if (parsed.host.toLowerCase() !== expectedHost.toLowerCase()) {
    return { ok: false, reason: `unexpected host ${parsed.host} (expected ${expectedHost})` }
  }

  if (parsed.search !== "" || parsed.hash !== "") {
    return { ok: false, reason: "URL contains unexpected query or fragment" }
  }

  const path = parsed.pathname
  if (
    DISALLOWED_PATHS.has(path.toLowerCase()) ||
    path.toLowerCase().startsWith("/static/") ||
    path.includes("..") ||
    path.length < 2
  ) {
    return { ok: false, reason: `disallowed path ${path}` }
  }

  return { ok: true, url: parsed.href }
}

export function parseUploadResponse(status, text, linkOptions) {
  if (status !== 200) {
    return { ok: false, kind: "http_error", status, reason: `HTTP ${status}` }
  }
  let parsed
  try {
    parsed = JSON.parse(text)
  } catch {
    return { ok: false, kind: "unreadable_response", status, reason: "response body is not valid JSON" }
  }

  if (!parsed || typeof parsed !== "object" || parsed.success !== true) {
    const desc = typeof parsed?.message === "string"
      ? parsed.message
      : typeof parsed?.description === "string"
        ? parsed.description
        : "upload marked unsuccessful"
    return { ok: false, kind: "provider_rejected", status, reason: desc }
  }

  if (!Array.isArray(parsed.files) || parsed.files.length === 0) {
    return { ok: false, kind: "unreadable_response", status, reason: "missing files array" }
  }

  const entry = parsed.files[0]
  const linkCheck = validatePublicLink(entry?.url, linkOptions)
  if (!linkCheck.ok) {
    return { ok: false, kind: "invalid_link", status, reason: linkCheck.reason }
  }

  return {
    ok: true,
    status,
    url: linkCheck.url,
    fileKeys: Object.keys(entry).sort(),
    topKeys: Object.keys(parsed).sort(),
    size: typeof entry.size === "number" ? entry.size : null,
    expiryField: Object.hasOwn(entry, "expiry")
      ? entry.expiry
      : Object.hasOwn(parsed, "expiry")
        ? parsed.expiry
        : null,
  }
}

export function sanitizeUrlForReport(rawUrl) {
  try {
    const parsed = new URL(rawUrl)
    const extMatch = parsed.pathname.match(/(\.[a-z0-9]+)$/i)
    const ext = extMatch ? extMatch[1] : ""
    return `${parsed.origin}/<redacted>${ext}`
  } catch {
    return "<invalid-url>"
  }
}
