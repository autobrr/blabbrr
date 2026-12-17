// Dedicated Web Worker running the hardened Rust `heic-rs 0.1.5 + moxcms 0.8.2` WASM decoder.
// Zero wasm-bindgen glue: direct C-ABI calls into `heic_rs_simd.wasm` / `heic_rs_base.wasm`.

let wasmState = null

async function initWasm(forceBase = false) {
  if (wasmState) return wasmState
  const t0 = performance.now()
  const simdSupported =
    !forceBase &&
    (await WebAssembly.validate(
      new Uint8Array([
        0, 97, 115, 109, 1, 0, 0, 0, 1, 5, 1, 96, 0, 1, 123, 3, 2, 1, 0, 10, 10, 1, 8, 0, 65, 0, 253, 15, 253, 98, 11,
      ]),
    ))
  const file = simdSupported ? "heic_rs_simd.wasm" : "heic_rs_base.wasm"
  const resp = await fetch(`/heic-wasm/${file}`)
  if (!resp.ok) throw new Error(`fetch /heic-wasm/${file} failed: ${resp.status}`)
  const wasmBytes = await resp.arrayBuffer()
  const { instance } = await WebAssembly.instantiate(wasmBytes, {})
  wasmState = {
    exports: instance.exports,
    variant: simdSupported ? "simd128" : "baseline",
    wasmBytes: wasmBytes.byteLength,
    initMs: Number((performance.now() - t0).toFixed(2)),
  }
  return wasmState
}

function randomPngName() {
  const alpha = "abcdefghijklmnopqrstuvwxyz234567"
  const rnd = new Uint8Array(16)
  crypto.getRandomValues(rnd)
  let s = ""
  for (let i = 0; i < rnd.length; i++) s += alpha[rnd[i] & 31]
  return `${s}.png`
}

self.onmessage = async (event) => {
  const { id, bytes: rawBuf, mode = "original", maxEdge = 2048, forceBase = false } = event.data
  const tStart = performance.now()
  let canvas = null
  try {
    const wasCold = wasmState === null
    const st = await initWasm(forceBase)
    const exp = st.exports
    const input = new Uint8Array(rawBuf)

    const inPtr = input.length > 0 ? exp.alloc(input.length) : 0
    if (input.length > 0) {
      new Uint8Array(exp.memory.buffer, inPtr, input.length).set(input)
    }

    const tDec = performance.now()
    const okCode = exp.decode_heic_srgb(inPtr, input.length)
    const decodeMs = Number((performance.now() - tDec).toFixed(2))
    if (inPtr) exp.dealloc(inPtr, input.length)

    const metaPtr = exp.last_meta_ptr()
    const metaLen = exp.last_meta_len()
    const metaText = new TextDecoder().decode(new Uint8Array(exp.memory.buffer, metaPtr, metaLen))
    const meta = JSON.parse(metaText)

    if (okCode !== 1 || !meta.ok) {
      exp.free_last_outputs()
      self.postMessage({
        id,
        ok: false,
        error: meta.error || "heic-rs WASM decode failed",
        variant: st.variant,
        wasCold,
        wasmInitMs: st.initMs,
        wasmBytes: st.wasmBytes,
        decodeMs,
        totalMs: Number((performance.now() - tStart).toFixed(2)),
        wasmMemBytes: exp.memory.buffer.byteLength,
      })
      return
    }

    const rgbaPtr = exp.last_rgba_ptr()
    const rgbaLen = exp.last_rgba_len()
    const rgbaCopy = new Uint8ClampedArray(rgbaLen)
    rgbaCopy.set(new Uint8Array(exp.memory.buffer, rgbaPtr, rgbaLen))
    const wasmMemBytes = exp.memory.buffer.byteLength
    exp.free_last_outputs()

    const w = meta.width
    const h = meta.height
    let outW = w
    let outH = h
    if (mode === "optimized" && Math.max(w, h) > maxEdge) {
      const scale = maxEdge / Math.max(w, h)
      outW = Math.max(1, Math.round(w * scale))
      outH = Math.max(1, Math.round(h * scale))
    }

    // Draw decoded sRGB RGBA8 onto OffscreenCanvas (downscaling if optimized) and export fresh PNG.
    const srcCanvas = new OffscreenCanvas(w, h)
    const srcCtx = srcCanvas.getContext("2d", { colorSpace: "srgb" })
    srcCtx.putImageData(new ImageData(rgbaCopy, w, h), 0, 0)

    if (outW !== w || outH !== h) {
      canvas = new OffscreenCanvas(outW, outH)
      const dstCtx = canvas.getContext("2d", { colorSpace: "srgb" })
      dstCtx.imageSmoothingEnabled = true
      dstCtx.imageSmoothingQuality = "high"
      dstCtx.drawImage(srcCanvas, 0, 0, outW, outH)
      srcCanvas.width = 0
      srcCanvas.height = 0
    } else {
      canvas = srcCanvas
    }

    const blob = await canvas.convertToBlob({ type: "image/png" })
    const pngBuf = await blob.arrayBuffer()
    const heapBytes = performance.memory?.usedJSHeapSize ?? null

    self.postMessage(
      {
        id,
        ok: true,
        variant: st.variant,
        wasCold,
        wasmInitMs: st.initMs,
        wasmBytes: st.wasmBytes,
        width: w,
        height: h,
        outputWidth: outW,
        outputHeight: outH,
        colorPath: meta.color_path,
        bitDepth: meta.bit_depth,
        hasAlpha: meta.has_alpha,
        hasGainMap: meta.has_gain_map,
        gainMapUrn: meta.gain_map_urn,
        imirWorkaroundApplied: meta.imir_workaround_applied,
        usedHdrSdrPrimaryOnly: meta.used_hdr_sdr_primary_only,
        usedHdrTonemap: meta.used_hdr_tonemap,
        decodeMs,
        totalMs: Number((performance.now() - tStart).toFixed(2)),
        wasmMemBytes,
        heapBytes,
        randomName: randomPngName(),
        pngBuf,
      },
      [pngBuf],
    )
  } catch (err) {
    self.postMessage({
      id,
      ok: false,
      error: err instanceof Error ? err.message : String(err),
      totalMs: Number((performance.now() - tStart).toFixed(2)),
    })
  } finally {
    if (canvas) {
      canvas.width = 0
      canvas.height = 0
    }
  }
}
