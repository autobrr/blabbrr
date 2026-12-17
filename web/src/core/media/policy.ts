import type { Attachment, ImageMode } from "@/protocol"

export const limits = { profile: 4 << 20, bytes: 50 * 1024 * 1024, dimension: 16384, pixels: 50_000_000 }
export const preferredImage = "optimized"

const outputs = {
  optimized: { format: "webp", quality: 85, edge: 2048 },
  resolution: { format: "png", quality: 100, edge: 0 },
  choose: { format: "probe", quality: 0, edge: 0 },
} as const

export type ImageJob = (typeof outputs)[keyof typeof outputs]
export type PrepareImage = (source: Attachment, job: ImageJob, onCancel: (stop: () => void) => void) => Promise<Pick<Attachment, "file" | "size" | "release">>

export function imageJob(file: Attachment, mode: ImageMode | "choose") {
  if (mode === "original" || !file.size || file.size > limits.bytes) return null
  const head = String.fromCharCode(...(file.header ?? []))
  return head.startsWith("\xff\xd8\xff") || head.startsWith("\x89PNG\r\n\x1a\n") || (head.startsWith("RIFF") && head.startsWith("WEBP", 8))
    ? outputs[mode] : null
}
