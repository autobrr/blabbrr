import init from "./heic.wasm?init"
import probe from "./probe.heic?url&inline"

type Decoder = {
  memory: WebAssembly.Memory
  input: (length: number) => number
  decode: (width: number, height: number) => number
}

export async function decodeHeic(file: Blob, bytes: Uint8Array, { width, height }: { width: number; height: number }) {
  const sample = Uint8Array.from(atob(probe.slice(probe.indexOf(",") + 1)), ch => ch.charCodeAt(0))
  const native = await createImageBitmap(new Blob([sample], { type: "image/heic" })).catch(() => null)
  if (native) {
    native.close()
    return createImageBitmap(file.slice(0, file.size, "image/heic"), { imageOrientation: "from-image", colorSpaceConversion: "default" })
  }
  const { exports } = await init()
  const { input, memory, decode } = exports as unknown as Decoder
  const start = input(bytes.length)
  new Uint8Array(memory.buffer, start, bytes.length).set(bytes)
  const pixels = decode(width, height)
  if (!pixels) throw Error("Cannot decode HEIC")
  const rgba = new Uint8ClampedArray(memory.buffer, pixels, width * height * 4)
  return createImageBitmap(new ImageData(rgba, width, height))
}
