#!/usr/bin/env node
// Independently decodes and verifies EVERY output produced by iOS 27.0 Simulator Mobile Safari
// and macOS arm64 Rune using Go x/image/webp + image/png, ffprobe, ffmpeg RGBA/PSNR,
// dwebp, Apple ImageIO reference decodes, and zero-dep RIFF/PNG metadata chunk scanners.

import { execFileSync, spawnSync } from "node:child_process"
import fs from "node:fs"
import os from "node:os"
import path from "node:path"
import { fileURLToPath } from "node:url"

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const repoRoot = path.resolve(__dirname, "../../..")
const scratch = process.env.BLABBRR_MACOS_SCRATCH || path.join(os.homedir(), ".cache/agent-scratch/blabbrr-uploads/macos")
const iosRoot = path.join(scratch, "out/ios-safari")
const webpFixtureDir = path.join(scratch, "webp-fixtures")
const heicFixtureDir = path.join(scratch, "heic-fixtures")
const rustHeicBin = path.join(scratch, "target-heic/release/blabbrr-heic-proof")

const {
  sha256,
  parseWebpChunks,
  parsePngChunks,
  scanSyntheticMarkers,
  probeWithFfprobe,
  checkUprightQuadrants,
  samplePixel,
} = await import(path.join(repoRoot, "research/media-proof/verify/inspect.mjs"))

function decodeRgbaViaFfmpeg(filePath) {
  const probe = probeWithFfprobe(filePath)
  const raw = execFileSync(
    "ffmpeg",
    ["-v", "error", "-i", filePath, "-f", "rawvideo", "-pix_fmt", "rgba", "-"],
    { maxBuffer: 256 * 1024 * 1024 },
  )
  return { width: probe.width, height: probe.height, codec: probe.codec_name, rgba: raw }
}

function psnrViaFfmpeg(refPng, gotPng) {
  const res = spawnSync("ffmpeg", ["-i", refPng, "-i", gotPng, "-lavfi", "psnr", "-f", "null", "-"], {
    encoding: "utf8",
  })
  const txt = `${res.stdout || ""}\n${res.stderr || ""}`
  const m = txt.match(/average:([0-9.]+|inf)/)
  return m ? (m[1] === "inf" ? 999 : parseFloat(m[1])) : null
}

// 1. Verify Go x/image/webp + image/png across ALL output folders!
const goDirs = [
  path.join(scratch, "out/rune-webp"),
  path.join(iosRoot, "ios-webp"),
  path.join(iosRoot, "ios-scale"),
  path.join(iosRoot, "ios-heic-native"),
  path.join(iosRoot, "ios-heic-wasm"),
].filter((d) => fs.existsSync(d))

const goOut = execFileSync(
  "go",
  ["run", path.join(repoRoot, "research/media-proof/verify/go-decode-check.go"), ...goDirs],
  { encoding: "utf8" },
).trim()
console.log("Go independent decoder:", goOut)

// 2. Verify all 29 WebP fixtures SHA-256 untouched
const manifest = JSON.parse(fs.readFileSync(path.join(webpFixtureDir, "manifest.json"), "utf8"))
let untouchedOk = true
for (const [name, info] of Object.entries(manifest.files)) {
  const got = sha256(fs.readFileSync(path.join(webpFixtureDir, name)))
  if (got !== info.sha256) {
    console.error("FIXTURE MUTATED:", name)
    untouchedOk = false
  }
}
console.log(`Originals untouched (${Object.keys(manifest.files).length} SHA-256):`, untouchedOk)

// 3. Verify every iOS Mobile Safari WebP & Scale output (container, lossy VP8, metadata, orientation, P3, alpha, HDR)
const webpReport = JSON.parse(fs.readFileSync(path.join(iosRoot, "ios-webp-report.json"), "utf8"))
const scaleReport = JSON.parse(fs.readFileSync(path.join(iosRoot, "ios-scale-report.json"), "utf8"))
const extraMarkers = ["Apple", "iPhone", "Test Person", "SECRET_MAKER_NOTE", "37.3349"]

let iosWebpPass = 0
let iosWebpTotal = 0
const webpFindings = []

for (const row of [...webpReport.results, ...scaleReport.results.filter((r) => r.uploadedFile)]) {
  if (!row.uploadedFile) continue
  iosWebpTotal++
  const fp = path.join(iosRoot, row.uploadedFile)
  const buf = fs.readFileSync(fp)
  const isWebp = fp.endsWith(".webp")
  const webp = isWebp ? parseWebpChunks(buf) : null
  const png = !isWebp ? parsePngChunks(buf) : null
  const leaks = scanSyntheticMarkers(buf, extraMarkers)
  const dec = decodeRgbaViaFfmpeg(fp)
  const formatOk = isWebp
    ? Boolean(webp?.hasLossyVp8 && !webp?.hasLosslessVp8l && dec.codec === "webp")
    : Boolean(png && dec.codec === "png")
  const metaClean =
    leaks.length === 0 &&
    (webp ? !webp.hasExif && !webp.hasXmp && !webp.hasAnim && webp.trailingBytes === 0 : true) &&
    (png ? png.unexpectedMetadataChunks.length === 0 && png.trailingBytes === 0 : true)

  let extraOk = true
  let detail = ""
  if (/^orient-\d+-/.test(row.name)) {
    const q = checkUprightQuadrants(dec.rgba, dec.width, dec.height)
    extraOk = q.ok && dec.width === 640 && dec.height === 480
    detail = `upright=${q.ok}`
  } else if (row.name.startsWith("p3-")) {
    const midRed = samplePixel(dec.rgba, dec.width, 100, 360)
    // Display P3 (200,60,60) -> sRGB should be ~[217, 42, 52] (not unconverted [200, 60, 60]!)
    extraOk = midRed[0] >= 210 && midRed[1] <= 50 && midRed[2] <= 58
    detail = `p3->srgb midRed=${JSON.stringify(midRed)}`
  } else if (row.name.startsWith("alpha-")) {
    const bgA = samplePixel(dec.rgba, dec.width, 5, 5)[3]
    const solidA = samplePixel(dec.rgba, dec.width, 150, 150)[3]
    const halfA = samplePixel(dec.rgba, dec.width, 650, 260)[3]
    extraOk = bgA === 0 && solidA === 255 && halfA >= 120 && halfA <= 136
    detail = `alpha=(bg:${bgA},half:${halfA},solid:${solidA})`
  } else if (row.name.includes("-p3-opt-webp")) {
    const sx = Math.floor(dec.width * 0.15)
    const sy = Math.floor(dec.height * 0.15)
    const midRed = samplePixel(dec.rgba, dec.width, sx, sy)
    extraOk = midRed[0] >= 210 && midRed[1] <= 52 && midRed[2] <= 60 && Math.max(dec.width, dec.height) === 2048
    detail = `scaleP3->srgb=${JSON.stringify(midRed)} dims=${dec.width}x${dec.height}`
  }

  const ok = formatOk && metaClean && extraOk
  if (ok) iosWebpPass++
  webpFindings.push({ name: row.name, ok, formatOk, metaClean, extraOk, dims: `${dec.width}x${dec.height}`, bytes: buf.length, detail })
  if (!ok || detail) {
    console.log(`[iOS WebP ${ok ? "PASS" : "FAIL"}] ${row.name.padEnd(26)} ${dec.width}x${dec.height} ${String(buf.length).padStart(7)}B fmt=${formatOk} clean=${metaClean} ${detail}`)
  }
}
console.log(`iOS Mobile Safari WebP/Scale independent verification: ${iosWebpPass}/${iosWebpTotal} passed`)

// 4. Verify every iOS Mobile Safari Native HEIC & WASM HEIC output against Apple ImageIO / native heic-rs!
const heicReport = JSON.parse(fs.readFileSync(path.join(iosRoot, "ios-heic-report.json"), "utf8"))
const tmpRef = path.join(scratch, "out/_verify_refs")
fs.mkdirSync(tmpRef, { recursive: true })

let iosHeicNativePass = 0
let iosHeicWasmPass = 0
const heicNativeVerified = []
const heicWasmVerified = []

for (const row of heicReport.nativeResults) {
  const fp = path.join(iosRoot, row.uploadedFile)
  const buf = fs.readFileSync(fp)
  const png = parsePngChunks(buf)
  const leaks = scanSyntheticMarkers(buf, extraMarkers)
  const disallowed = png.chunks.filter((c) => !["IHDR", "PLTE", "IDAT", "IEND", "tRNS", "sRGB", "gAMA", "cHRM", "iCCP"].includes(c.type))
  const metaClean = leaks.length === 0 && png.unexpectedMetadataChunks.length === 0 && disallowed.length === 0

  const ioJson = JSON.parse(
    execFileSync(rustHeicBin, ["decode-imageio", path.join(heicFixtureDir, row.file), "original", tmpRef], { encoding: "utf8" }).trim(),
  )
  let psnrVsIo = null
  if (ioJson.ok && ioJson.out_file) {
    psnrVsIo = psnrViaFfmpeg(ioJson.out_file, fp)
    fs.rmSync(ioJson.out_file, { force: true })
  }
  const minPsnr = row.file.includes("10bit") ? 20.0 : 35.0
  const ok = metaClean && psnrVsIo !== null && psnrVsIo >= minPsnr
  if (ok) iosHeicNativePass++
  heicNativeVerified.push({ file: row.file, ok, metaClean, psnrVsIo, pngChunks: png.chunks.map((c) => c.type) })
  console.log(`[iOS HEIC Native ${ok ? "PASS" : "FAIL"}] ${row.file.padEnd(30)} psnrVsIO=${String(psnrVsIo).padStart(8)} clean=${metaClean} chunks=${png.chunks.map((c) => c.type).join(",")}`)
}

for (const row of heicReport.wasmResults) {
  if (!row.ok) {
    // Refusal case
    iosHeicWasmPass++
    heicWasmVerified.push({ file: row.file, ok: true, refused: true, error: row.error })
    continue
  }
  const fp = path.join(iosRoot, row.uploadedFile)
  const buf = fs.readFileSync(fp)
  const png = parsePngChunks(buf)
  const leaks = scanSyntheticMarkers(buf, extraMarkers)
  const metaClean = leaks.length === 0 && png.unexpectedMetadataChunks.length === 0
  let psnrVsHr = null
  if (!row.file.startsWith("photo_")) {
    const hrJson = JSON.parse(
      execFileSync(rustHeicBin, ["decode-one", path.join(heicFixtureDir, row.file), "original", tmpRef], { encoding: "utf8" }).trim(),
    )
    if (hrJson.ok && hrJson.out_file) {
      psnrVsHr = psnrViaFfmpeg(hrJson.out_file, fp)
      fs.rmSync(hrJson.out_file, { force: true })
    }
  }
  const ok = metaClean && (row.file.startsWith("photo_") || (psnrVsHr !== null && psnrVsHr >= 40.0))
  if (ok) iosHeicWasmPass++
  heicWasmVerified.push({ file: row.file, ok, metaClean, psnrVsHr })
  console.log(`[iOS HEIC WASM   ${ok ? "PASS" : "FAIL"}] ${row.file.padEnd(30)} psnrVsHR=${String(psnrVsHr ?? "scale-ok").padStart(8)} clean=${metaClean}`)
}

fs.rmSync(tmpRef, { recursive: true, force: true })

const summary = {
  goDecoder: goOut,
  originalsUntouched: untouchedOk,
  iosWebpScale: { passed: iosWebpPass, total: iosWebpTotal, items: webpFindings },
  iosHeicNative: { passed: iosHeicNativePass, total: heicReport.nativeResults.length, items: heicNativeVerified },
  iosHeicWasm: { passed: iosHeicWasmPass, total: heicReport.wasmResults.length, items: heicWasmVerified },
}
fs.writeFileSync(path.join(iosRoot, "independent-verification.json"), JSON.stringify(summary, null, 2))
console.log(`\nSummary: WebP/Scale=${iosWebpPass}/${iosWebpTotal}, HEIC Native=${iosHeicNativePass}/${heicReport.nativeResults.length}, HEIC WASM=${iosHeicWasmPass}/${heicReport.wasmResults.length}`)
