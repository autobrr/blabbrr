import { checkProfile, cleanPng, inspect, isLossyWebp, limits, type ImageJob } from "@/core/media"

function transparent(bitmap: ImageBitmap) {
  const strip = new OffscreenCanvas(bitmap.width, Math.min(128, bitmap.height))
  try {
    const ctx = strip.getContext("2d", { willReadFrequently: true })
    if (!ctx) throw Error("Canvas unavailable")
    ctx.globalCompositeOperation = "copy"
    for (let y = 0; y < bitmap.height; y += strip.height) {
      const height = Math.min(strip.height, bitmap.height - y)
      ctx.drawImage(bitmap, 0, y, bitmap.width, height, 0, 0, bitmap.width, height)
      const pixels = ctx.getImageData(0, 0, bitmap.width, height).data
      for (let i = 3; i < pixels.length; i += 4) if (pixels[i] !== 255) return true
    }
    return false
  } finally {
    strip.width = strip.height = 0
  }
}

async function render(file: Blob, job: ImageJob) {
  const bytes = new Uint8Array(await file.arrayBuffer())
  const size = inspect(bytes, job.edge)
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
    if (job.format === "jpeg" && bytes[0] !== 0xff && transparent(bitmap)) return "transparent"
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
    const encoder: { convertToBlob?: OffscreenCanvas["convertToBlob"] } = canvas
    const encoded = await encoder.convertToBlob?.({ type, quality: job.quality / 100 }).catch(() => null)
    const buffer = await encoded?.arrayBuffer()
    if (context.isContextLost?.()) throw Error("Canvas lost")
    try {
      if (job.format === "jpeg") {
        if (!encoded || !buffer || new DataView(buffer).getUint16(0) !== 0xffd8) return "unavailable"
        const info = inspect(new Uint8Array(buffer), 0)
        if (info.end !== buffer.byteLength || info.width !== width || info.height !== height) return "unavailable"
        return encoded.slice(0, encoded.size, type)
      }
      if (job.format === "png") return buffer ? new Blob([cleanPng(buffer, width, height)], { type }) : "unavailable"
      if (encoded && buffer && isLossyWebp(buffer, width, height)) return encoded.slice(0, encoded.size, type)
      const { encode } = await import("./webp")
      const fallback = await encode(ctx.getImageData(0, 0, width, height), job.quality)
      if (context.isContextLost?.()) throw Error("Canvas lost")
      if (!isLossyWebp(fallback, width, height)) return "unavailable"
      return new Blob([fallback], { type })
    } catch {
      if (context.isContextLost?.()) throw Error("Canvas lost")
      return "unavailable"
    }
  } finally {
    bitmap.close()
    canvas.width = canvas.height = 0
  }
}

self.onmessage = ({ data }: MessageEvent<{ file: Blob; job: ImageJob }>) => {
  render(data.file, data.job).then(result => self.postMessage(result), () => self.postMessage(null))
}
