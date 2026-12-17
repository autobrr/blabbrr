import { checkProfile, cleanPng, inspect, isLossyWebp, limits, type ImageJob } from "@/core/media"

async function render(file: Blob, job: ImageJob) {
  const size = inspect(new Uint8Array(await file.arrayBuffer()), job.edge)
  if (size.profile) {
    const stream = file.slice(...size.profile).stream().pipeThrough(new DecompressionStream("deflate"))
    const reader = stream.getReader()
    const profile = new Uint8Array(limits.profile)
    let offset = 0
    for (;;) {
      const { done, value } = await reader.read()
      if (done) break
      profile.set(value, offset)
      offset += value.length
    }
    checkProfile(profile.subarray(0, offset))
  }
  if (job.format === "probe") return true
  const bitmap = await createImageBitmap(file.slice(0, size.end), { imageOrientation: "from-image", colorSpaceConversion: "default" })
  const canvas = new OffscreenCanvas(0, 0)
  try {
    const rotated = bitmap.width !== size.width
    if (bitmap.width !== (rotated ? size.height : size.width) || bitmap.height !== (rotated ? size.width : size.height)) throw Error("Invalid dimensions")
    const width = canvas.width = rotated ? size.y : size.x
    const height = canvas.height = rotated ? size.x : size.y
    const ctx = canvas.getContext("2d", { colorSpace: "srgb" })
    if (!ctx) throw Error("Canvas unavailable")
    const context: { isContextLost?: () => boolean } = ctx
    ctx.fillRect(0, 0, 1, 1)
    if (ctx.getImageData(0, 0, 1, 1).data[3] !== 255) throw Error("Canvas unavailable")
    ctx.clearRect(0, 0, 1, 1)
    ctx.imageSmoothingQuality = "high"
    ctx.drawImage(bitmap, 0, 0, width, height)
    bitmap.close()
    const type = "image/" + job.format
    const encoded = await canvas.convertToBlob({ type, quality: job.quality / 100 })
    const buffer = await encoded.arrayBuffer()
    if (context.isContextLost?.()) throw Error("Canvas lost")
    if (job.format === "png") return new Blob([cleanPng(buffer, width, height)], { type })
    if (isLossyWebp(buffer, width, height)) return encoded.slice(0, encoded.size, type)
    const { encode } = await import("./webp")
    const fallback = await encode(ctx.getImageData(0, 0, width, height), job.quality)
    if (!isLossyWebp(fallback, width, height) || context.isContextLost?.()) throw Error("Invalid WebP")
    return new Blob([fallback], { type })
  } finally {
    bitmap.close()
    canvas.width = canvas.height = 0
  }
}

self.onmessage = ({ data }: MessageEvent<{ file: Blob; job: ImageJob }>) => {
  render(data.file, data.job).then(result => self.postMessage(result), () => self.postMessage(null))
}
