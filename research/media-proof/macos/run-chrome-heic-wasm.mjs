#!/usr/bin/env node
// Offline proof runner: tests the hardened `heic-rs 0.1.5 + moxcms 0.8.2` SIMD WASM module
// in Google Chrome (macOS arm64) inside a dedicated Web Worker across all 31 HEIC fixtures,
// comparing outputs against Apple ImageIO / Rust native references + PNG metadata audit.

import http from "node:http"
import fs from "node:fs"
import path from "node:path"
import os from "node:os"
import { fileURLToPath } from "node:url"
import { execFileSync, spawnSync } from "node:child_process"
import { createRequire } from "node:module"

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const repoRoot = path.resolve(__dirname, "../../..")
const scratch = process.env.BLABBRR_MACOS_SCRATCH || path.join(os.homedir(), ".cache/agent-scratch/blabbrr-uploads/macos")
const requireFromScratch = createRequire(path.join(scratch, "deps/package.json"))
const { chromium } = requireFromScratch("playwright-core")

const { parsePngChunks, scanSyntheticMarkers } = await import(
  path.join(repoRoot, "research/media-proof/verify/inspect.mjs")
)

const fixturesDir = path.join(scratch, "heic-fixtures")
const wasmDir = path.join(scratch, "wasm-out")
const outDir = path.join(scratch, "out/chrome-heic-wasm")
const rustBin = path.join(scratch, "target-heic/release/blabbrr-heic-proof")
fs.mkdirSync(outDir, { recursive: true })

const pageHtml = `<!doctype html><html><body>
<script>
let worker = new Worker("/heic-rs-worker.mjs");
let nextId = 1;
const pending = new Map();
function wire(w) {
  w.onmessage = (e) => {
    const p = pending.get(e.data.id);
    if (!p) return;
    pending.delete(e.data.id);
    p.resolve(e.data);
  };
  w.onerror = (err) => {
    for (const [, p] of pending) p.reject(new Error(err.message || "worker error"));
    pending.clear();
  };
}
wire(worker);

window.probeNativeCapabilities = async (url) => {
  const bytes = await (await fetch(url)).arrayBuffer();
  const blob = new Blob([bytes], { type: "image/heic" });
  let createImageBitmapHeic = false;
  try {
    const bm = await createImageBitmap(blob);
    createImageBitmapHeic = bm.width > 0 && bm.height > 0;
    bm.close();
  } catch {}
  let imgElementHeic = false;
  try {
    const u = URL.createObjectURL(blob);
    await new Promise((res, rej) => {
      const im = new Image();
      im.onload = () => { imgElementHeic = im.naturalWidth > 0; res(); };
      im.onerror = rej;
      im.src = u;
    });
    URL.revokeObjectURL(u);
  } catch {}
  const webcodecsHevc = {};
  if (typeof VideoDecoder !== "undefined") {
    for (const codec of ["hev1.1.6.L93.B0", "hev1.2.4.L120.90", "hvc1.1.6.L93.B0"]) {
      try {
        const s = await VideoDecoder.isConfigSupported({ codec, codedWidth: 512, codedHeight: 384 });
        webcodecsHevc[codec] = Boolean(s?.supported);
      } catch {
        webcodecsHevc[codec] = false;
      }
    }
  }
  return { userAgent: navigator.userAgent, createImageBitmapHeic, imgElementHeic, webcodecsHevc };
};

window.decodeViaWasm = async (url, mode) => {
  const buf = await (await fetch(url)).arrayBuffer();
  const id = nextId++;
  const res = await new Promise((resolve, reject) => {
    pending.set(id, { resolve, reject });
    worker.postMessage({ id, bytes: buf, mode }, [buf]);
  });
  let pngBase64 = null;
  if (res.ok && res.pngBuf) {
    const bytes = new Uint8Array(res.pngBuf);
    let bin = "";
    const chunk = 0x8000;
    for (let i = 0; i < bytes.length; i += chunk) {
      bin += String.fromCharCode(...bytes.subarray(i, i + chunk));
    }
    pngBase64 = btoa(bin);
    delete res.pngBuf;
  }
  return { ...res, pngBase64 };
};

window.testCancelRecovery = async (heavyUrl, lightUrl) => {
  const heavyBuf = await (await fetch(heavyUrl)).arrayBuffer();
  const id = nextId++;
  const t0 = performance.now();
  worker.postMessage({ id, bytes: heavyBuf, mode: "optimized" }, [heavyBuf]);
  await new Promise((r) => setTimeout(r, 15));
  worker.terminate();
  const terminateMs = Number((performance.now() - t0).toFixed(2));
  pending.clear();
  worker = new Worker("/heic-rs-worker.mjs");
  wire(worker);
  const rec = await window.decodeViaWasm(lightUrl, "original");
  return {
    terminatedAtMs: terminateMs,
    recoveryOk: rec.ok,
    recoveryDims: rec.ok ? rec.width + "x" + rec.height : null,
    recoveryDecodeMs: rec.decodeMs,
    recoveryTotalMs: rec.totalMs,
  };
};
</script></body></html>`

const server = http.createServer((req, res) => {
  const urlPath = (req.url || "/").split("?")[0]
  if (urlPath === "/" || urlPath === "/page.html") {
    res.writeHead(200, { "Content-Type": "text/html; charset=utf-8" })
    res.end(pageHtml)
    return
  }
  if (urlPath === "/heic-rs-worker.mjs") {
    res.writeHead(200, { "Content-Type": "application/javascript; charset=utf-8" })
    res.end(fs.readFileSync(path.join(__dirname, "heic-rs-worker.mjs")))
    return
  }
  if (urlPath.startsWith("/heic-wasm/")) {
    const p = path.join(wasmDir, path.basename(urlPath))
    res.writeHead(200, { "Content-Type": "application/wasm" })
    res.end(fs.readFileSync(p))
    return
  }
  if (urlPath.startsWith("/fixtures/")) {
    const p = path.join(fixturesDir, path.basename(urlPath))
    res.writeHead(200, { "Content-Type": "application/octet-stream" })
    res.end(fs.readFileSync(p))
    return
  }
  res.writeHead(404)
  res.end("not found")
})

await new Promise((r) => server.listen(0, "127.0.0.1", r))
const baseUrl = `http://127.0.0.1:${server.address().port}`

const files = fs
  .readdirSync(fixturesDir)
  .filter((f) => f.endsWith(".heic") && f !== "base_p3_with_aux.heic")
  .sort()

const expectedReject = new Set([
  "sequence_animated.heic",
  "mini_compact.heic",
  "oversized_ispe_bomb.heic",
  "oversized_grid_tile_bomb.heic",
  "malformed_bad_clap.heic",
  "malformed_truncated.heic",
  "mislabeled_avif.heic",
  "mislabeled_jpeg.heic",
  "mislabeled_garbage.heic",
])

function psnrViaFfmpeg(refPng, gotPng) {
  const res = spawnSync("ffmpeg", ["-i", refPng, "-i", gotPng, "-lavfi", "psnr", "-f", "null", "-"], {
    encoding: "utf8",
  })
  const txt = `${res.stdout || ""}\n${res.stderr || ""}`
  const m = txt.match(/average:([0-9.]+|inf)/)
  return m ? (m[1] === "inf" ? 999 : parseFloat(m[1])) : null
}

const chromePath = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
const browser = await chromium.launch({
  executablePath: chromePath,
  args: ["--enable-precise-memory-info"],
})

try {
  const page = await browser.newPage()
  await page.goto(baseUrl)
  const nativeProbe = await page.evaluate(
    (u) => window.probeNativeCapabilities(u),
    `${baseUrl}/fixtures/orient_rot0.heic`,
  )

  const refTmpDir = path.join(outDir, "_refs")
  fs.mkdirSync(refTmpDir, { recursive: true })

  const results = []
  let passed = 0
  for (const file of files) {
    const expect = expectedReject.has(file) ? "reject" : "pass"
    const isScale = file.startsWith("photo_")
    const mode = isScale ? "optimized" : "original"
    const res = await page.evaluate(
      ({ u, m }) => window.decodeViaWasm(u, m),
      { u: `${baseUrl}/fixtures/${file}`, m: mode },
    )

    let metadataClean = null
    let psnrVsNativeHeicRs = null
    let psnrVsImageIo = null
    let pngBytes = null

    if (res.ok && res.pngBase64) {
      const pngBuf = Buffer.from(res.pngBase64, "base64")
      pngBytes = pngBuf.length
      const gotPath = path.join(outDir, `${file.replace(/\.heic$/, "")}.wasm.png`)
      fs.writeFileSync(gotPath, pngBuf)
      const parsed = parsePngChunks(pngBuf)
      const disallowed = parsed.chunks.filter((c) => !["IHDR", "PLTE", "IDAT", "IEND", "tRNS"].includes(c.type))
      const leaks = scanSyntheticMarkers(pngBuf, ["Apple", "iPhone", "Test Person", "SECRET_MAKER_NOTE", "37.3349", "Display P3"])
      metadataClean = disallowed.length === 0 && leaks.length === 0

      if (!isScale) {
        // Compare against native Rust heic-rs (should be exact 999 dB!) and Apple ImageIO
        const hrJson = JSON.parse(
          execFileSync(rustBin, ["decode-one", path.join(fixturesDir, file), "original", refTmpDir], { encoding: "utf8" }).trim(),
        )
        const ioJson = JSON.parse(
          execFileSync(rustBin, ["decode-imageio", path.join(fixturesDir, file), "original", refTmpDir], { encoding: "utf8" }).trim(),
        )
        if (hrJson.ok && hrJson.out_file) {
          psnrVsNativeHeicRs = psnrViaFfmpeg(hrJson.out_file, gotPath)
          fs.rmSync(hrJson.out_file, { force: true })
        }
        if (ioJson.ok && ioJson.out_file) {
          psnrVsImageIo = psnrViaFfmpeg(ioJson.out_file, gotPath)
          fs.rmSync(ioJson.out_file, { force: true })
        }
      }
      fs.rmSync(gotPath, { force: true })
    }

    const okMatch = expect === "reject" ? !res.ok : res.ok && metadataClean === true
    if (okMatch) passed++
    const row = {
      file,
      expect,
      mode,
      passed: okMatch,
      ok: res.ok,
      error: res.error ?? null,
      variant: res.variant ?? null,
      wasCold: Boolean(res.wasCold),
      wasmInitMs: res.wasmInitMs ?? null,
      dims: res.ok ? `${res.width}x${res.height}` : null,
      outputDims: res.ok ? `${res.outputWidth}x${res.outputHeight}` : null,
      colorPath: res.colorPath ?? null,
      imirWorkaroundApplied: Boolean(res.imirWorkaroundApplied),
      decodeMs: res.decodeMs ?? null,
      totalMs: res.totalMs ?? null,
      wasmMemMiB: res.wasmMemBytes ? Number((res.wasmMemBytes / (1024 * 1024)).toFixed(2)) : null,
      heapMiB: res.heapBytes ? Number((res.heapBytes / (1024 * 1024)).toFixed(2)) : null,
      pngBytes,
      metadataClean,
      psnrVsNativeHeicRs,
      psnrVsImageIo,
    }
    results.push(row)
    console.log(
      `[${okMatch ? "PASS" : "FAIL"}] ${file.padEnd(32)} ${mode.padEnd(9)} dec=${String(row.decodeMs ?? "-").padStart(7)}ms mem=${String(row.wasmMemMiB ?? "-").padStart(6)}MiB vsHR=${String(psnrVsNativeHeicRs ?? "-").padStart(6)} vsIO=${String(psnrVsImageIo ?? "-").padStart(6)} ${row.ok ? `${row.dims}->${row.outputDims}` : row.error}`,
    )
  }

  fs.rmSync(refTmpDir, { recursive: true, force: true })

  const cancelRecovery = await page.evaluate(
    ({ h, l }) => window.testCancelRecovery(h, l),
    {
      h: `${baseUrl}/fixtures/photo_24mp_5712x4284.heic`,
      l: `${baseUrl}/fixtures/orient_rot0.heic`,
    },
  )

  const report = {
    engine: "google-chrome-macos-arm64",
    decoder: "hardened heic-rs 0.1.5 + moxcms 0.8.2 (SIMD128 WASM worker)",
    nativeProbe,
    passed,
    total: results.length,
    cancelRecovery,
    results,
  }
  const reportPath = path.join(outDir, "chrome-heic-wasm-results.json")
  fs.writeFileSync(reportPath, JSON.stringify(report, null, 2))
  console.log(`\nChrome hardened heic-rs WASM: ${passed}/${results.length} passed -> ${reportPath}`)
  console.log("Native probe:", JSON.stringify(nativeProbe))
  console.log("Cancel & recovery:", JSON.stringify(cancelRecovery))
} finally {
  await browser.close()
  server.close()
}
