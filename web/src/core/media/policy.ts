import type { Attachment, ImageMode, OptimizedImage } from "@/protocol"

export const limits = { profile: 4 << 20, bytes: 50 * 1024 * 1024, dimension: 16384, pixels: 50_000_000, gridPixels: 75_000_000, tiles: 512 }

export type ImageJob = { format: OptimizedImage["imageFormat"] | "probe"; quality: number; edge: number }
export type PrepareImage = (source: Attachment, job: ImageJob, onCancel: (stop: () => void) => void) => Promise<Pick<Attachment, "file" | "size" | "release"> | "transparent" | "unavailable">

export function alternatives(requested: ImageJob["format"], reason: "transparent" | "unavailable") {
  const formats = ["png", "webp", "jpeg"] as const
  return formats.filter(format => format !== requested && (reason !== "transparent" || format === "png"))
}

export function heifBrand(head: string) {
  if (!head.startsWith("ftyp", 4)) return
  const size = head.charCodeAt(0) * 0x1000000 + head.charCodeAt(1) * 65536 + head.charCodeAt(2) * 256 + head.charCodeAt(3)
  let still = false, generic = false
  for (let at = 8; at + 4 <= Math.min(head.length, size || head.length); at += 4) {
    if (at === 12) continue
    const brand = head.slice(at, at + 4)
    if (["avif", "avis", "msf1", "hevc", "hevx", "hevm", "hevs", "mif3"].includes(brand)) return "unsupported"
    if (brand === "mif1") generic = true
    if (brand === "heic" || brand === "heix") still = true
  }
  if (still && size <= head.length && size >= 16 && size % 4 === 0) return "heic"
  if (generic || still) return "unsupported"
}

export function imageJob(file: Attachment, mode: ImageMode | "choose", settings: OptimizedImage): ImageJob | null {
  if (mode === "original" || !file.size || file.size > limits.bytes) return null
  const head = String.fromCharCode(...(file.header ?? []))
  const supported = head.startsWith("\xff\xd8\xff") || head.startsWith("\x89PNG\r\n\x1a\n") || (head.startsWith("RIFF") && head.startsWith("WEBP", 8))
  if (!supported && heifBrand(head) !== "heic") return null
  if (mode === "choose") return { format: "probe", quality: 0, edge: 0 }
  if (mode === "resolution") return { format: "png", quality: 100, edge: 0 }
  return { format: settings.imageFormat, quality: settings.imageQuality, edge: settings.imageEdge }
}
