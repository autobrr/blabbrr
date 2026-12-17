import { limits } from "./policy"

function requireImage(valid: boolean): asserts valid {
  if (!valid) throw Error("Unsafe image")
}

function tag(view: DataView, at: number) {
  return String.fromCharCode(view.getUint8(at), view.getUint8(at + 1), view.getUint8(at + 2), view.getUint8(at + 3))
}

export function checkProfile(profile: Uint8Array) {
  const view = new DataView(profile.buffer, profile.byteOffset, profile.length)
  requireImage(profile.length <= limits.profile && tag(view, 36) === "acsp")
  const count = view.getUint32(128)
  requireImage(132 + count * 12 <= profile.length)
  for (let i = 0; i < count; i++) {
    const entry = 132 + i * 12
    if (tag(view, entry) !== "cicp") continue
    const transfer = view.getUint8(view.getUint32(entry + 4) + 9)
    requireImage(transfer !== 16 && transfer !== 18)
  }
}

type Range = [start: number, end: number]

function strip(bytes: Uint8Array<ArrayBuffer>, remove: Range[]) {
  if (!remove.length) return bytes
  let read = 0, written = 0
  for (const [start, end] of remove) {
    bytes.copyWithin(written, read, start)
    written += start - read
    read = end
  }
  bytes.copyWithin(written, read)
  return bytes.subarray(0, written + bytes.length - read)
}

function jpeg(bytes: Uint8Array, view: DataView, remove?: Range[]) {
  let width = 0, height = 0, scans = 0
  const profiles: Uint8Array[] = []
  let parts = 0, length = 0
  let at = 2
  while (at < bytes.length) {
    requireImage(bytes[at] === 255)
    while (bytes[at] === 255) at++
    const marker = view.getUint8(at++)
    if (marker === 0xd9 && scans) {
      if (parts) {
        const profile = new Uint8Array(length)
        let offset = 0
        for (let i = 1; i <= parts; i++) {
          const part = profiles[i]
          requireImage(!!part)
          profile.set(part, offset)
          offset += part.length
        }
        checkProfile(profile)
      }
      return { width, height, end: at }
    }
    const size = view.getUint16(at)
    requireImage(size >= 2 && at + size <= bytes.length)
    if (remove && (marker === 0xfe || (marker >= 0xe0 && marker <= 0xef))) {
      const jfif = marker === 0xe0 && size >= 16 && tag(view, at + 2) === "JFIF" && view.getUint8(at + 6) === 0
      if (!jfif) remove.push([at - 2, at + size])
    }
    if (marker === 0xe2 && size >= 16 && String.fromCharCode(...bytes.subarray(at + 2, at + 14)) === "ICC_PROFILE\0") {
      const index = view.getUint8(at + 14)
      parts ||= view.getUint8(at + 15)
      length += size - 16
      requireImage(view.getUint8(at + 15) === parts && index > 0 && index <= parts && !profiles[index] && length <= limits.profile)
      profiles[index] = bytes.subarray(at + 16, at + size)
    }
    if (marker >= 0xc0 && marker <= 0xcf && marker !== 0xc4) {
      requireImage(!width && marker <= 0xc2 && size >= 8 && view.getUint8(at + 2) === 8)
      width = view.getUint16(at + 5)
      height = view.getUint16(at + 3)
    }
    at += size
    if (marker !== 0xda) continue
    requireImage(width > 0 && ++scans <= 256)
    const start = at
    for (;;) {
      at = bytes.indexOf(255, at)
      requireImage(at >= start)
      const prefix = at
      while (bytes[at + 1] === 255) at++
      const next = view.getUint8(at + 1)
      if (next !== 0 && (next < 0xd0 || next > 0xd7)) {
        requireImage(prefix > start)
        break
      }
      at += 2
    }
  }
  throw Error("Incomplete JPEG")
}

function png(view: DataView, keep?: (start: number, end: number) => void) {
  requireImage(view.getUint32(4) === 0x0d0a1a0a && view.getUint32(8) === 13 && tag(view, 12) === "IHDR")
  let data = false, srgb = false, custom = false
  let cicp: number | undefined
  let profile: [number, number] | undefined
  for (let at = 8; at < view.byteLength;) {
    const size = view.getUint32(at)
    const name = tag(view, at + 4)
    const end = at + size + 12
    requireImage(end <= view.byteLength && !["acTL", "fcTL", "fdAT"].includes(name))
    if (name === "sRGB") srgb = true
    if (name === "gAMA") custom ||= size !== 4 || Math.abs(view.getUint32(at + 8) - 45455) > 1
    if (name === "cHRM") {
      const standard = [31270, 32900, 64000, 33000, 30000, 60000, 15000, 6000]
      custom ||= size !== 32 || standard.some((v, i) => Math.abs(view.getUint32(at + 8 + i * 4) - v) > 1)
    }
    if (name === "iCCP") {
      const start = at + 8
      let zero = start
      while (zero < end - 4 && view.getUint8(zero)) zero++
      requireImage(!data && !profile && zero > start && zero + 2 < end - 4 && !view.getUint8(zero + 1))
      profile = [zero + 2, end - 4]
    }
    if (name === "cICP") {
      requireImage(!data && cicp === undefined && size === 4)
      cicp = view.getUint32(at + 8)
      requireImage(cicp === 0x010d0001 || cicp === 0x0c0d0001)
    }
    if (name === "IHDR") requireImage(at === 8)
    if (name === "IDAT") data = true
    if (["IHDR", "PLTE", "IDAT", "IEND", "tRNS"].includes(name)) keep?.(at, end)
    if (name === "IEND") {
      requireImage(data && !size && (!custom || srgb || !!profile))
      if (cicp === 0x0c0d0001) requireImage(!!profile && !srgb)
      return { width: view.getUint32(16), height: view.getUint32(20), end, profile }
    }
    at = end
  }
  throw Error("Incomplete PNG")
}

function webp(view: DataView, remove?: Range[]) {
  const end = view.getUint32(4, true) + 8
  requireImage(tag(view, 0) === "RIFF" && end <= view.byteLength && tag(view, 8) === "WEBP")
  let width = 0, height = 0, lossy = false, frame = false
  for (let at = 12; at < end;) {
    const chunk = tag(view, at)
    const n = view.getUint32(at + 4, true)
    const data = at + 8
    at = data + n + (n & 1)
    requireImage(at <= end && chunk !== "ANIM" && chunk !== "ANMF")
    if (remove && !["VP8X", "ALPH", "VP8 ", "VP8L"].includes(chunk)) remove.push([data - 8, at])
    if (chunk === "ICCP") checkProfile(new Uint8Array(view.buffer, view.byteOffset + data, n))
    if (chunk === "VP8X") {
      requireImage(data === 20 && n === 10 && !(view.getUint8(data) & 2))
      width = 1 + (view.getUint32(data + 3, true) >>> 8)
      height = 1 + (view.getUint32(data + 6, true) >>> 8)
    }
    if (chunk !== "VP8 " && chunk !== "VP8L") continue
    requireImage(!frame)
    frame = true
    lossy = chunk === "VP8 "
    requireImage(lossy ? n >= 10 && (view.getUint32(data + 2) & 0xffffff) === 0x9d012a : n >= 5 && view.getUint8(data) === 47)
    const bits = view.getUint32(data + (lossy ? 6 : 1), true)
    const w = (bits & 16383) + (lossy ? 0 : 1)
    const h = ((bits >>> (lossy ? 16 : 14)) & 16383) + (lossy ? 0 : 1)
    requireImage(!width || (width === w && height === h))
    width = w
    height = h
  }
  requireImage(frame)
  return { width, height, end, lossy }
}

export function inspect(bytes: Uint8Array, edge: number) {
  requireImage(bytes.length <= limits.bytes)
  const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.length)
  const info: { width: number; height: number; end: number; profile?: [number, number] } = view.getUint16(0) === 0xffd8 ? jpeg(bytes, view)
    : tag(view, 0) === "\x89PNG" ? png(view) : webp(view)
  const { width, height, end, profile } = info
  const longest = Math.max(width, height)
  requireImage(width > 0 && height > 0 && longest <= limits.dimension && width * height <= limits.pixels)
  const scale = edge && longest > edge ? edge / longest : 1
  return { width, height, end, profile, x: Math.max(1, Math.round(width * scale)), y: Math.max(1, Math.round(height * scale)) }
}

export function cleanJpeg(buffer: ArrayBuffer, width: number, height: number) {
  const view = new DataView(buffer)
  requireImage(buffer.byteLength <= limits.bytes && view.getUint16(0) === 0xffd8)
  const bytes = new Uint8Array(buffer)
  const remove: Range[] = []
  const size = jpeg(bytes, view, remove)
  requireImage(size.end === buffer.byteLength && size.width === width && size.height === height)
  return strip(bytes, remove)
}

export function cleanPng(buffer: ArrayBuffer, width: number, height: number) {
  const view = new DataView(buffer)
  requireImage(tag(view, 0) === "\x89PNG")
  const bytes = new Uint8Array(buffer)
  let length = 8
  const size = png(view, (start, end) => {
    bytes.copyWithin(length, start, end)
    length += end - start
  })
  requireImage(size.width === width && size.height === height)
  return bytes.subarray(0, length)
}

export function cleanWebp(buffer: ArrayBuffer, width: number, height: number) {
  try {
    const view = new DataView(buffer)
    const remove: Range[] = []
    const result = webp(view, remove)
    if (!result.lossy || result.end !== buffer.byteLength || result.width !== width || result.height !== height) return null
    const bytes = strip(new Uint8Array(buffer), remove)
    view.setUint32(4, bytes.length - 8, true)
    if (tag(view, 12) === "VP8X") view.setUint8(20, view.getUint8(20) & 0x10)
    return bytes
  } catch {
    return null
  }
}
