import { limits } from "./policy"

export function requireImage(valid: boolean): asserts valid {
  if (!valid) throw Error("Unsafe image")
}

export function tag(view: DataView, at: number) {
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

export function dimensions(width: number, height: number) {
  requireImage(width > 0 && height > 0 && Math.max(width, height) <= limits.dimension && width * height <= limits.pixels)
  return { width, height }
}
