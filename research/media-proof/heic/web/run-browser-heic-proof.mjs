#!/usr/bin/env node
import http from "node:http"
import fs from "node:fs"
import path from "node:path"
import os from "node:os"
import { fileURLToPath } from "node:url"
import { execFileSync } from "node:child_process"
import { createRequire } from "node:module"

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const repoRoot = path.resolve(__dirname, "../../../..")
const require = createRequire(path.join(repoRoot, "web/package.json"))
const { chromium } = require("playwright-core")

const scratch = process.env.BLABBRR_HEIC_SCRATCH || path.join(os.homedir(), ".cache/agent-scratch/blabbrr-uploads/heic")
const fixturesDir = path.join(scratch, "fixtures")
const refsDir = path.join(scratch, "refs")
const outDir = path.join(scratch, "out-chromium")
const vendorDir = path.join(scratch, "browser-deps/node_modules/libheif-js/libheif-wasm")

fs.mkdirSync(outDir, { recursive: true })

// Reuse #139's independent PNG chunk / metadata leakage verifier!
const { parsePngChunks, scanSyntheticMarkers } = await import(
  path.join(repoRoot, "research/media-proof/verify/inspect.mjs")
)

function startServer() {
  const mimeFor = (p) => {
    if (p.endsWith(".html")) return "text/html; charset=utf-8"
    if (p.endsWith(".mjs") || p.endsWith(".js")) return "application/javascript; charset=utf-8"
    if (p.endsWith(".wasm")) return "application/wasm"
    return "application/octet-stream"
  }
  const server = http.createServer((req, res) => {
    const urlPath = (req.url || "/").split("?")[0]
    let filePath = null
    if (urlPath === "/" || urlPath === "/page.html") {
      filePath = path.join(__dirname, "page.html")
    } else if (urlPath === "/heic-worker.mjs") {
      filePath = path.join(__dirname, "heic-worker.mjs")
    } else if (urlPath.startsWith("/vendor/")) {
      filePath = path.join(vendorDir, path.basename(urlPath))
    } else if (urlPath.startsWith("/fixtures/")) {
      filePath = path.join(fixturesDir, path.basename(urlPath))
    }
    if (!filePath || !fs.existsSync(filePath)) {
      res.writeHead(404)
      res.end("not found")
      return
    }
    res.writeHead(200, { "Content-Type": mimeFor(filePath) })
    fs.createReadStream(filePath).pipe(res)
  })
  return new Promise((resolve) => {
    server.listen(0, "127.0.0.1", () => {
      const addr = server.address()
      resolve({ server, url: `http://127.0.0.1:${addr.port}/` })
    })
  })
}

function compareWithMagick(refPng, gotPng) {
  try {
    const out = execFileSync(
      "magick",
      ["compare", "-metric", "PSNR", refPng, gotPng, "null:"],
      { encoding: "utf8", stdio: ["ignore", "pipe", "pipe"] },
    )
    return parseFloat(out.trim())
  } catch (err) {
    // magick compare prints metric to stderr and exits 1 when images differ slightly
    const txt = (err.stderr || err.stdout || "").toString().trim()
    if (txt.includes("inf")) return 999
    const m = txt.match(/([0-9]+(?:\.[0-9]+)?)/)
    return m ? parseFloat(m[1]) : null
  }
}

function getDims(pngPath) {
  const txt = execFileSync("magick", ["identify", "-format", "%wx%h", pngPath], { encoding: "utf8" }).trim()
  return txt
}

const CASES = [
  { file: "sdr_srgb_tiled_2048x1536.heic", cat: "sdr-tiled", expect: "pass", ref: "sdr_srgb_tiled_2048x1536.ref.png", mode: "original" },
  { file: "orient_rot0.heic", cat: "orientation", expect: "pass", ref: "orient_rot0.ref.png", mode: "original" },
  { file: "orient_rot90.heic", cat: "orientation", expect: "pass", ref: "orient_rot90.ref.png", mode: "original" },
  { file: "orient_rot180.heic", cat: "orientation", expect: "pass", ref: "orient_rot180.ref.png", mode: "original" },
  { file: "orient_rot270.heic", cat: "orientation", expect: "pass", ref: "orient_rot270.ref.png", mode: "original" },
  { file: "orient_fliph.heic", cat: "orientation-mirror", expect: "pass", ref: "orient_fliph.ref.png", mode: "original" },
  { file: "orient_flipv.heic", cat: "orientation-mirror", expect: "pass", ref: "orient_flipv.ref.png", mode: "original" },
  { file: "orient_rot90_fliph.heic", cat: "orientation-mirror", expect: "pass", ref: "orient_rot90_fliph.ref.png", mode: "original" },
  { file: "orient_rot270_fliph.heic", cat: "orientation-mirror", expect: "pass", ref: "orient_rot270_fliph.ref.png", mode: "original" },
  { file: "orient_rot90_with_exif.heic", cat: "orientation-exif-conflict", expect: "pass", ref: "orient_rot90_with_exif.ref.png", mode: "original" },
  { file: "crop_clap.heic", cat: "crop-clap", expect: "pass", ref: "crop_clap.ref.png", mode: "original" },
  { file: "crop_clap_rot90.heic", cat: "crop-clap", expect: "pass", ref: "crop_clap_rot90.ref.png", mode: "original" },
  { file: "p3_icc_tiled.heic", cat: "wide-gamut", expect: "pass", ref: "p3_icc_tiled.srgb.ref.png", mode: "original" },
  { file: "p3_two_colr_iphone_style.heic", cat: "wide-gamut", expect: "pass", ref: "p3_two_colr_iphone_style.srgb.ref.png", mode: "original" },
  { file: "p3_nclx_only_tiled.heic", cat: "wide-gamut", expect: "pass", ref: "p3_nclx_only_tiled.srgb.ref.png", mode: "original" },
  { file: "hdr_sdr_primary_gainmap.heic", cat: "hdr-gainmap", expect: "pass", ref: "hdr_sdr_primary_gainmap.srgb.ref.png", mode: "original" },
  { file: "hdr_10bit_pq_bt2020.heic", cat: "hdr-10bit-pq", expect: "pass", ref: "hdr_10bit_pq_bt2020.sdr.ref.png", mode: "original" },
  { file: "hdr_10bit_hlg_bt2020.heic", cat: "hdr-10bit-hlg", expect: "pass", ref: "hdr_10bit_hlg_bt2020.sdr.ref.png", mode: "original" },
  { file: "alpha_semitransparent.heic", cat: "alpha", expect: "pass", ref: "alpha_semitransparent.ref.png", mode: "original" },
  { file: "metadata_loaded.heic", cat: "metadata-strip", expect: "pass", ref: "metadata_loaded.srgb.ref.png", mode: "original" },
  { file: "photo_12mp_4032x3024.heic", cat: "scale-12mp", expect: "pass", ref: "photo_12mp_4032x3024.ref.png", mode: "optimized" },
  { file: "photo_24mp_5712x4284.heic", cat: "scale-24mp", expect: "pass", ref: "photo_24mp_5712x4284.ref.png", mode: "optimized" },
  { file: "photo_48mp_8064x6048.heic", cat: "scale-48mp", expect: "pass", ref: "photo_48mp_8064x6048.ref.png", mode: "optimized" },
  // Refusal / security cases
  { file: "sequence_animated.heic", cat: "refusal-sequence", expect: "reject" },
  { file: "mini_compact.heic", cat: "refusal-mini", expect: "reject" },
  { file: "oversized_ispe_bomb.heic", cat: "refusal-oversized", expect: "reject" },
  { file: "oversized_grid_tile_bomb.heic", cat: "refusal-grid-bomb", expect: "reject" },
  { file: "malformed_bad_clap.heic", cat: "refusal-malformed", expect: "reject" },
  { file: "malformed_truncated.heic", cat: "refusal-malformed", expect: "reject" },
  { file: "mislabeled_avif.heic", cat: "refusal-mislabeled", expect: "reject" },
  { file: "mislabeled_jpeg.heic", cat: "refusal-mislabeled", expect: "reject" },
  { file: "mislabeled_garbage.heic", cat: "refusal-mislabeled", expect: "reject" },
]

const { server, url } = await startServer()
const browser = await chromium.launch({
  executablePath: process.env.BLABBRR__CHROMIUM || "/usr/bin/chromium",
  args: ["--enable-precise-memory-info"],
})

try {
  const page = await browser.newPage()
  await page.goto(url)

  const nativeProbe = await page.evaluate(
    (u) => window.probeNativeCapabilities(u),
    `${url}fixtures/orient_rot0.heic`,
  )

  const results = []
  for (const c of CASES) {
    const res = await page.evaluate(
      ({ u, m }) => window.decodeFixtureInWorker(u, m),
      { u: `${url}fixtures/${c.file}`, m: c.mode || "original" },
    )
    const row = {
      file: c.file,
      category: c.cat,
      expected: c.expect,
      ok: res.ok,
      stage: res.stage || null,
      error: res.error || null,
      wasCold: Boolean(res.wasCold),
      wasmInitMs: res.wasmInitMs ?? null,
      decodedDims: res.ok ? `${res.width}x${res.height}` : null,
      outputDims: res.ok ? `${res.outputWidth}x${res.outputHeight}` : null,
      decodeMs: res.decodeMs ?? null,
      totalMs: res.totalMs ?? null,
      heapMiB: res.heapBytes ? Math.round((res.heapBytes / (1024 * 1024)) * 100) / 100 : null,
      psnrDb: null,
      metadataClean: null,
    }

    if (res.ok && res.pngBase64) {
      const pngBuf = Buffer.from(res.pngBase64, "base64")
      const outPath = path.join(outDir, `${c.file.replace(/\.heic$/, "")}.${res.randomName}`)
      fs.writeFileSync(outPath, pngBuf)
      const chunks = parsePngChunks(pngBuf)
      const leaks = scanSyntheticMarkers(pngBuf, [
        "Apple",
        "iPhone",
        "Test Person",
        "SECRET_MAKER_NOTE",
        "37.3349",
        "Display P3",
      ])
      const disallowed = chunks.chunks.filter((k) => !["IHDR", "PLTE", "IDAT", "IEND", "tRNS"].includes(k.type))
      row.metadataClean = disallowed.length === 0 && leaks.length === 0
      row.pngChunks = chunks.chunks.map((k) => k.type)
      row.metadataLeaks = leaks
      if (c.ref && (c.mode || "original") === "original") {
        const refPath = path.join(refsDir, c.ref)
        if (fs.existsSync(refPath) && getDims(refPath) === getDims(outPath)) {
          row.psnrDb = compareWithMagick(refPath, outPath)
        }
      }
    }
    results.push(row)
    const tag = (c.expect === "reject" ? !row.ok : row.ok) ? "OK  " : "DIFF"
    console.log(
      `[${tag}] ${c.file.padEnd(33)} ${c.cat.padEnd(22)} dec=${String(row.decodeMs ?? "-").padStart(7)}ms psnr=${String(row.psnrDb ?? "-").padStart(6)} ${row.ok ? `${row.decodedDims}->${row.outputDims}` : `${row.stage}:${row.error}`}`,
    )
  }

  const cancelRecovery = await page.evaluate(
    ({ heavy, light }) => window.testCancellationAndRecovery(heavy, light),
    {
      heavy: `${url}fixtures/photo_24mp_5712x4284.heic`,
      light: `${url}fixtures/orient_rot0.heic`,
    },
  )

  const report = {
    engine: "chromium",
    decoder: "libheif-js@1.23.7 (WASM worker)",
    nativeProbe,
    cancelRecovery,
    results,
  }
  const outJson = path.join(outDir, "chromium-results.json")
  fs.writeFileSync(outJson, JSON.stringify(report, null, 2))
  console.log(`\nSaved Chromium report to ${outJson}`)
  console.log("Native probe:", JSON.stringify(nativeProbe))
  console.log("Cancel & recovery:", JSON.stringify(cancelRecovery))
} finally {
  await browser.close()
  server.close()
}
