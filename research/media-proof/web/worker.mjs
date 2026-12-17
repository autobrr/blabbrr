import {
  DEFAULT_MEDIA_LIMITS,
  clampQuality,
  detectContainer,
  detectHdrMarkers,
  fitWithinEdge,
  formatExtension,
  formatMime,
  randomUploadName,
  validateContainerComplete,
  validateDimensions,
  validateInputSize,
  verifyEncodedBytes,
} from "/core/media/policy.js"

let wasmEncoderPromise = null
const cancelledIds = new Set()

function parseDimensionsBeforeDecode(bytes, container) {
  const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength)
  if (container === "png" && bytes.length >= 24) {
    return { width: view.getUint32(16, false), height: view.getUint32(20, false) }
  }
  if (container === "gif" && bytes.length >= 10) {
    return { width: view.getUint16(6, true), height: view.getUint16(8, true) }
  }
  if (container === "jpeg") {
    let off = 2
    while (off + 4 <= bytes.length) {
      if (bytes[off] !== 0xff) break
      let marker = bytes[off + 1]
      while (marker === 0xff && off + 2 < bytes.length) {
        off++
        marker = bytes[off + 1]
      }
      if (marker === 0xd9 || marker === 0xda) break
      const len = view.getUint16(off + 2, false)
      if (len < 2 || off + 2 + len > bytes.length) break
      const isSof =
        (marker >= 0xc0 && marker <= 0xc3) ||
        (marker >= 0xc5 && marker <= 0xc7) ||
        (marker >= 0xc9 && marker <= 0xcb) ||
        (marker >= 0xcd && marker <= 0xcf)
      if (isSof && off + 9 <= bytes.length) {
        return { height: view.getUint16(off + 5, false), width: view.getUint16(off + 7, false) }
      }
      off += 2 + len
    }
  }
  if (container === "webp" && bytes.length >= 30) {
    const chunk = String.fromCharCode(bytes[12], bytes[13], bytes[14], bytes[15])
    if (chunk === "VP8X") {
      const w = 1 + (bytes[24] | (bytes[25] << 8) | (bytes[26] << 16))
      const h = 1 + (bytes[27] | (bytes[28] << 8) | (bytes[29] << 16))
      return { width: w, height: h }
    }
    if (chunk === "VP8 " && bytes.length >= 30 && bytes[23] === 0x9d && bytes[24] === 0x01 && bytes[25] === 0x2a) {
      return { width: view.getUint16(26, true) & 0x3fff, height: view.getUint16(28, true) & 0x3fff }
    }
    if (chunk === "VP8L" && bytes.length >= 25 && bytes[20] === 0x2f) {
      const bits = view.getUint32(21, true)
      return { width: (bits & 0x3fff) + 1, height: ((bits >> 14) & 0x3fff) + 1 }
    }
  }
  return null
}

async function loadWasmWebpEncoder() {
  if (!wasmEncoderPromise) {
    wasmEncoderPromise = (async () => {
      const simdSupported = await WebAssembly.validate(
        new Uint8Array([0, 97, 115, 109, 1, 0, 0, 0, 1, 5, 1, 96, 0, 1, 123, 3, 2, 1, 0, 10, 10, 1, 8, 0, 65, 0, 253, 15, 253, 98, 11]),
      )
      const modName = simdSupported ? "webp_enc_simd" : "webp_enc"
      const { default: init } = await import(`/wasm/${modName}.js`)
      const resp = await fetch(`/wasm/${modName}.wasm`)
      const wasmBinary = await resp.arrayBuffer()
      const mod = await init({ wasmBinary })
      const ver = mod.version()
      const verStr = `${(ver >> 16) & 0xff}.${(ver >> 8) & 0xff}.${ver & 0xff}`
      return { mod, label: `wasm-${modName}/libwebp-${verStr}` }
    })()
  }
  return wasmEncoderPromise
}

async function encodeLossyWebpWasm(imageData, quality, sharpYuv) {
  const { mod, label } = await loadWasmWebpEncoder()
  const opts = {
    quality: clampQuality(quality),
    target_size: 0,
    target_PSNR: 0,
    method: 4,
    sns_strength: 50,
    filter_strength: 60,
    filter_sharpness: 0,
    filter_type: 1,
    partitions: 0,
    segments: 4,
    pass: 1,
    show_compressed: 0,
    preprocessing: 0,
    autofilter: 0,
    partition_limit: 0,
    alpha_compression: 1,
    alpha_filtering: 1,
    alpha_quality: 100,
    lossless: 0,
    exact: 0,
    image_hint: 0,
    emulate_jpeg_size: 0,
    thread_level: 0,
    low_memory: 0,
    near_lossless: 100,
    use_delta_palette: 0,
    use_sharp_yuv: sharpYuv ? 1 : 0,
  }
  const encoded = mod.encode(imageData.data, imageData.width, imageData.height, opts)
  if (!encoded || encoded.byteLength === 0) {
    throw new Error("WASM WebP encoder returned empty output")
  }
  return { bytes: new Uint8Array(encoded.buffer.slice(encoded.byteOffset, encoded.byteOffset + encoded.byteLength)), encoder: label }
}

async function prepareOne(job) {
  const { id, bytes: rawBuf, policy, forceWasm = false, simulateSilentPngFallback = false, sharpYuv = true } = job
  const start = performance.now()
  const limits = policy.limits ?? DEFAULT_MEDIA_LIMITS
  const bytes = new Uint8Array(rawBuf)
  const checkCancelled = () => {
    if (cancelledIds.has(id)) {
      return { ok: false, code: "cancelled", message: "Preparation cancelled.", offerOriginal: false }
    }
    return null
  }

  let fail = checkCancelled()
  if (fail) return { ...fail, elapsedMs: performance.now() - start }

  fail = validateInputSize(bytes.byteLength, limits)
  if (fail) return { ...fail, elapsedMs: performance.now() - start }

  const sniff = detectContainer(bytes)
  if (sniff.container === "unknown" || sniff.container === "heic") {
    return {
      ok: false,
      code: "unsupported-format",
      message: sniff.container === "heic" ? "HEIC decoding is out of scope for #139 proof." : "Unrecognized image format.",
      offerOriginal: true,
      elapsedMs: performance.now() - start,
    }
  }
  if (sniff.animated) {
    return {
      ok: false,
      code: "animated-image",
      message: sniff.animationReason ?? "Animated images cannot be cleaned without losing frames.",
      offerOriginal: true,
      elapsedMs: performance.now() - start,
    }
  }

  fail = validateContainerComplete(bytes, sniff.container)
  if (fail) return { ...fail, elapsedMs: performance.now() - start }

  const hdr = detectHdrMarkers(bytes)
  if (hdr.hasCicpHdr) {
    return {
      ok: false,
      code: "hdr-render-failed",
      message: `${hdr.reason ?? "HDR PNG"} lacks verified SDR tone mapping.`,
      offerOriginal: true,
      elapsedMs: performance.now() - start,
    }
  }

  const preDims = parseDimensionsBeforeDecode(bytes, sniff.container)
  if (preDims) {
    fail = validateDimensions(preDims.width, preDims.height, limits)
    if (fail) return { ...fail, elapsedMs: performance.now() - start }
  }

  fail = checkCancelled()
  if (fail) return { ...fail, elapsedMs: performance.now() - start }

  const mimeMap = { jpeg: "image/jpeg", png: "image/png", gif: "image/gif", webp: "image/webp" }
  const blob = new Blob([bytes], { type: mimeMap[sniff.container] ?? "application/octet-stream" })
  let bitmap
  try {
    bitmap = await createImageBitmap(blob, { imageOrientation: "from-image", colorSpaceConversion: "default" })
  } catch (err) {
    return {
      ok: false,
      code: "corrupt-input",
      message: `Failed to decode image: ${err instanceof Error ? err.message : String(err)}`,
      offerOriginal: false,
      elapsedMs: performance.now() - start,
    }
  }

  let canvas = null
  try {
    fail = checkCancelled()
    if (fail) return { ...fail, elapsedMs: performance.now() - start }

    fail = validateDimensions(bitmap.width, bitmap.height, limits)
    if (fail) return { ...fail, elapsedMs: performance.now() - start }

    const target =
      policy.mode === "original-resolution"
        ? { width: bitmap.width, height: bitmap.height }
        : fitWithinEdge(bitmap.width, bitmap.height, policy.maxEdge)

    canvas = new OffscreenCanvas(target.width, target.height)
    const ctx = canvas.getContext("2d", { colorSpace: "srgb", willReadFrequently: forceWasm || simulateSilentPngFallback })
    if (!ctx) {
      return {
        ok: false,
        code: "encoder-unavailable",
        message: "OffscreenCanvas 2D context unavailable.",
        offerOriginal: true,
        elapsedMs: performance.now() - start,
      }
    }
    ctx.imageSmoothingEnabled = true
    ctx.imageSmoothingQuality = "high"
    ctx.drawImage(bitmap, 0, 0, target.width, target.height)
    bitmap.close()
    bitmap = null

    fail = checkCancelled()
    if (fail) return { ...fail, elapsedMs: performance.now() - start }

    const outFormat = policy.mode === "original-resolution" ? "png" : policy.format
    const quality = clampQuality(policy.quality)
    let outBytes
    let encoder = "native-offscreencanvas"
    let caughtSilentFallback = false

    if (outFormat === "webp") {
      if (!forceWasm) {
        const nativeBlob = simulateSilentPngFallback
          ? await canvas.convertToBlob({ type: "image/png" })
          : await canvas.convertToBlob({ type: "image/webp", quality: quality / 100 })
        const candidate = new Uint8Array(await nativeBlob.arrayBuffer())
        const mismatch =
          nativeBlob.type !== "image/webp"
            ? { code: "encoder-mismatch" }
            : verifyEncodedBytes(candidate, "webp", true)
        if (!mismatch) {
          outBytes = candidate
        } else {
          caughtSilentFallback = true
          const imageData = ctx.getImageData(0, 0, target.width, target.height)
          const wasmRes = await encodeLossyWebpWasm(imageData, quality, sharpYuv)
          outBytes = wasmRes.bytes
          encoder = wasmRes.encoder
        }
      } else {
        const imageData = ctx.getImageData(0, 0, target.width, target.height)
        const wasmRes = await encodeLossyWebpWasm(imageData, quality, sharpYuv)
        outBytes = wasmRes.bytes
        encoder = wasmRes.encoder
      }
      const verifyErr = verifyEncodedBytes(outBytes, "webp", true)
      if (verifyErr) return { ...verifyErr, elapsedMs: performance.now() - start }
    } else {
      const pngBlob = await canvas.convertToBlob({ type: "image/png" })
      outBytes = new Uint8Array(await pngBlob.arrayBuffer())
      const verifyErr = verifyEncodedBytes(outBytes, "png", false)
      if (verifyErr) return { ...verifyErr, elapsedMs: performance.now() - start }
    }

    fail = checkCancelled()
    if (fail) return { ...fail, elapsedMs: performance.now() - start }

    if (outBytes.byteLength > limits.maxOutputBytes) {
      return {
        ok: false,
        code: "output-too-large",
        message: `Prepared output (${outBytes.byteLength} bytes) exceeds ${limits.maxOutputBytes} byte limit.`,
        offerOriginal: false,
        elapsedMs: performance.now() - start,
      }
    }

    const rand = new Uint8Array(16)
    crypto.getRandomValues(rand)
    const ext = formatExtension(outFormat)
    const randomName = randomUploadName(ext, rand)

    return {
      ok: true,
      bytes: outBytes,
      mime: formatMime(outFormat),
      extension: ext,
      filename: randomName,
      width: target.width,
      height: target.height,
      mode: policy.mode,
      encoder,
      caughtSilentFallback,
      strippedMetadata: true,
      hdrDowngraded: hdr.hasGainMap,
      elapsedMs: Number((performance.now() - start).toFixed(2)),
    }
  } finally {
    if (bitmap) bitmap.close()
    if (canvas) {
      canvas.width = 0
      canvas.height = 0
    }
  }
}

let queueTail = Promise.resolve()

self.onmessage = (event) => {
  const msg = event.data
  if (msg.type === "cancel") {
    cancelledIds.add(msg.id)
    return
  }
  if (msg.type === "prepare") {
    queueTail = queueTail.then(async () => {
      try {
        const result = await prepareOne(msg)
        if (result.ok && result.bytes) {
          self.postMessage({ id: msg.id, result }, [result.bytes.buffer])
        } else {
          self.postMessage({ id: msg.id, result })
        }
      } catch (err) {
        self.postMessage({
          id: msg.id,
          result: {
            ok: false,
            code: "corrupt-input",
            message: err instanceof Error ? err.message : String(err),
            offerOriginal: false,
            elapsedMs: 0,
          },
        })
      } finally {
        cancelledIds.delete(msg.id)
      }
    })
  }
}
