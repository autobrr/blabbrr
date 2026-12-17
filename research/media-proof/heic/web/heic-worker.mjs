// Off-main-thread Web Worker for #140 HEIC browser proof.
// Lazy-loads libheif-js 1.23.7 WASM on demand and enforces container & pixel bounds before decode.

const LIMITS = {
  maxInputBytes: 50 * 1024 * 1024,
  maxDimension: 16384,
  maxPixels: 50_000_000,
  optimizedMaxEdge: 2048,
}

let heifPromise = null
let wasmInitMs = null

function readU32BE(buf, off) {
  return (((buf[off] << 24) | (buf[off + 1] << 16) | (buf[off + 2] << 8) | buf[off + 3]) >>> 0)
}

function readFourCC(buf, off) {
  return String.fromCharCode(buf[off], buf[off + 1], buf[off + 2], buf[off + 3])
}

// Pre-decode ISOBMFF container guard: rejects sequences (moov / msf1 / hevc / hevx),
// compact `mini` (mif3), AVIF, empty, oversized, or truncated top-level boxes before WASM sees bytes.
function guardHeicContainer(bytes) {
  if (!bytes || bytes.length === 0) return "empty input"
  if (bytes.length > LIMITS.maxInputBytes) {
    return `input exceeds ${LIMITS.maxInputBytes} byte limit`
  }
  if (bytes.length < 16) return "truncated input"

  let pos = 0
  let major = null
  const compat = []
  let hasMoov = false
  let hasMini = false
  let hasFtyp = false

  while (pos + 8 <= bytes.length) {
    const size32 = readU32BE(bytes, pos)
    const kind = readFourCC(bytes, pos + 4)
    let size = size32
    let hdr = 8
    if (size32 === 1) {
      if (pos + 16 > bytes.length) return "truncated 64-bit box header"
      const hi = readU32BE(bytes, pos + 8)
      const lo = readU32BE(bytes, pos + 12)
      size = hi * 4294967296 + lo
      hdr = 16
    } else if (size32 === 0) {
      size = bytes.length - pos
    }
    if (size < hdr || pos + size > bytes.length) {
      return `invalid box size ${size} at offset ${pos}`
    }
    if (kind === "ftyp") {
      hasFtyp = true
      if (size < 16) return "truncated ftyp box"
      major = readFourCC(bytes, pos + 8)
      for (let p = pos + 16; p + 4 <= pos + size; p += 4) {
        compat.push(readFourCC(bytes, p))
      }
    } else if (kind === "moov") {
      hasMoov = true
    } else if (kind === "mini") {
      hasMini = true
    }
    pos += size
  }

  if (!hasFtyp) return "missing ftyp box (not HEIF/ISOBMFF)"
  if (hasMini || major === "mif3" || compat.includes("mif3")) {
    return "unsupported compact HEIF (mini/mif3) container"
  }
  if (major === "avif" || major === "avis" || compat.includes("avif") || compat.includes("avis")) {
    return "AVIF input rejected by HEIC decoder"
  }
  const seqBrands = new Set(["msf1", "hevc", "hevx"])
  if (hasMoov || seqBrands.has(major) || compat.some((b) => seqBrands.has(b))) {
    return `refusing HEIC image sequence without flattening (hasMoov=${hasMoov}, major=${major})`
  }
  const heicBrands = new Set(["heic", "heix", "heim", "heis", "mif1"])
  if (!heicBrands.has(major) && !compat.some((b) => heicBrands.has(b))) {
    return `unsupported brand ${major}`
  }
  return null
}

async function loadLibheif() {
  if (!heifPromise) {
    const t0 = performance.now()
    heifPromise = (async () => {
      importScripts("/vendor/libheif.js")
      const factory = self.libheif
      if (typeof factory !== "function") {
        throw new Error("libheif factory not found after importScripts")
      }
      const mod = await factory({
        locateFile: (file) => `/vendor/${file}`,
      })
      wasmInitMs = Math.round((performance.now() - t0) * 100) / 100
      return mod
    })()
  }
  return heifPromise
}

function fitWithinEdge(w, h, maxEdge) {
  const longest = Math.max(w, h)
  if (maxEdge <= 0 || longest <= maxEdge) return { width: w, height: h }
  const scale = maxEdge / longest
  return {
    width: Math.max(1, Math.round(w * scale)),
    height: Math.max(1, Math.round(h * scale)),
  }
}

async function decodeWithLibheif(bytes, mode) {
  const tStart = performance.now()
  const guardErr = guardHeicContainer(bytes)
  if (guardErr) {
    return { ok: false, stage: "guard", error: guardErr, totalMs: Math.round((performance.now() - tStart) * 100) / 100 }
  }

  const wasCold = heifPromise === null
  const mod = await loadLibheif()
  const tDec = performance.now()

  const ctx = mod.heif_context_alloc()
  let handle = null
  try {
    const readErr = mod.heif_context_read_from_memory(ctx, bytes)
    if (readErr && readErr.code && readErr.code.value !== 0) {
      return {
        ok: false,
        stage: "parse",
        error: `libheif read error ${readErr.code.value}/${readErr.subcode?.value}: ${readErr.message || ""}`,
        totalMs: Math.round((performance.now() - tStart) * 100) / 100,
      }
    }

    const prim = mod.heif_js_context_get_primary_image_handle(ctx)
    if (!prim || prim.code) {
      return {
        ok: false,
        stage: "primary",
        error: `primary image handle failed: ${JSON.stringify(prim)}`,
        totalMs: Math.round((performance.now() - tStart) * 100) / 100,
      }
    }
    handle = prim

    const width = mod.heif_image_handle_get_width(handle)
    const height = mod.heif_image_handle_get_height(handle)
    const hasAlpha = Boolean(mod.heif_image_handle_has_alpha_channel(handle))

    if (width <= 0 || height <= 0) {
      return { ok: false, stage: "bounds", error: `invalid dimensions ${width}x${height}` }
    }
    if (width > LIMITS.maxDimension || height > LIMITS.maxDimension) {
      return {
        ok: false,
        stage: "bounds",
        error: `dimensions ${width}x${height} exceed maxDimension ${LIMITS.maxDimension}`,
      }
    }
    if (width * height > LIMITS.maxPixels) {
      return {
        ok: false,
        stage: "bounds",
        error: `pixels ${width * height} exceed maxPixels ${LIMITS.maxPixels}`,
      }
    }

    const decoded = mod.heif_js_decode_image2(
      handle,
      mod.heif_colorspace.heif_colorspace_RGB,
      mod.heif_chroma.heif_chroma_interleaved_RGBA,
    )
    if (!decoded || decoded.code || !decoded.channels || !decoded.channels.length) {
      return {
        ok: false,
        stage: "decode",
        error: `libheif decode failed: ${decoded?.message || JSON.stringify(decoded)}`,
        totalMs: Math.round((performance.now() - tStart) * 100) / 100,
      }
    }

    const ch = decoded.channels[0]
    const outW = ch.width
    const outH = ch.height
    const stride = ch.stride
    const raw = ch.data
    let rgba
    if (stride === outW * 4) {
      rgba = new Uint8ClampedArray(raw.buffer, raw.byteOffset, outW * outH * 4)
    } else {
      rgba = new Uint8ClampedArray(outW * outH * 4)
      for (let y = 0; y < outH; y++) {
        rgba.set(raw.subarray(y * stride, y * stride + outW * 4), y * outW * 4)
      }
    }
    const decodeMs = Math.round((performance.now() - tDec) * 100) / 100

    // Render onto an sRGB OffscreenCanvas (strips all metadata; optional downscale for optimized mode).
    const srcCanvas = new OffscreenCanvas(outW, outH)
    const srcCtx = srcCanvas.getContext("2d", { colorSpace: "srgb" })
    srcCtx.putImageData(new ImageData(rgba, outW, outH), 0, 0)

    const target = mode === "optimized" ? fitWithinEdge(outW, outH, LIMITS.optimizedMaxEdge) : { width: outW, height: outH }
    let finalCanvas = srcCanvas
    if (target.width !== outW || target.height !== outH) {
      finalCanvas = new OffscreenCanvas(target.width, target.height)
      const dstCtx = finalCanvas.getContext("2d", { colorSpace: "srgb" })
      dstCtx.imageSmoothingEnabled = true
      dstCtx.imageSmoothingQuality = "high"
      dstCtx.drawImage(srcCanvas, 0, 0, target.width, target.height)
    }

    const blob = await finalCanvas.convertToBlob({ type: "image/png" })
    const pngBytes = new Uint8Array(await blob.arrayBuffer())
    const totalMs = Math.round((performance.now() - tStart) * 100) / 100
    const heapBytes = performance.memory ? performance.memory.usedJSHeapSize : null

    return {
      ok: true,
      wasCold,
      wasmInitMs,
      width: outW,
      height: outH,
      outputWidth: target.width,
      outputHeight: target.height,
      hasAlpha,
      decodeMs,
      totalMs,
      pngBytes,
      heapBytes,
      randomName: `${crypto.randomUUID()}.png`,
    }
  } finally {
    if (handle) mod.heif_image_handle_release(handle)
    mod.heif_context_free(ctx)
  }
}

self.onmessage = async (event) => {
  const { id, op, bytes, mode } = event.data
  if (op === "decode") {
    try {
      const res = await decodeWithLibheif(new Uint8Array(bytes), mode || "original")
      const transfer = res.pngBytes ? [res.pngBytes.buffer] : []
      self.postMessage({ id, ...res }, transfer)
    } catch (err) {
      self.postMessage({ id, ok: false, stage: "exception", error: String(err) })
    }
  }
}
