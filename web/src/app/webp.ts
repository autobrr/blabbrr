import init from "@jsquash/webp/codec/enc/webp_enc_simd.js"
import { defaultOptions } from "@jsquash/webp/meta.js"

export async function encode(image: ImageData, quality: number) {
  const encoder = await init()
  const encoded = encoder.encode(image.data, image.width, image.height, { ...defaultOptions, quality, lossless: 0 })
  if (!encoded) throw Error("WebP unavailable")
  return new Uint8Array(encoded).buffer
}
