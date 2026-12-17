import { existsSync, readFileSync, writeFileSync } from "node:fs"
import { homedir } from "node:os"
import { join } from "node:path"

import {
  checkUprightQuadrants,
  compareRgba,
  decodeWithMagick,
  inspectOutputFile,
  magickSsim,
  samplePixel,
  sha256,
} from "./inspect.mjs"

const scratchBase =
  process.env.BLABBRR_MEDIA_SCRATCH ??
  join(homedir(), ".cache/agent-scratch/blabbrr-uploads/webp")
const fixtureDir = join(scratchBase, "fixtures")

const manifest = JSON.parse(readFileSync(join(fixtureDir, "manifest.json"), "utf8"))
const p3Ref = decodeWithMagick(join(fixtureDir, "p3-reference-srgb.png"))
const p3Untagged = decodeWithMagick(join(fixtureDir, "_tmp/p3-base.png"))
const hdrRef = decodeWithMagick(join(fixtureDir, "hdr-ultrahdr-reference-sdr.png"))
const alphaRef = decodeWithMagick(join(fixtureDir, "_tmp/alpha-raw.png"))
const textRefPath = join(fixtureDir, "_tmp/screenshot-raw.png")

function verifyOriginalsUntouched() {
  const mismatches = []
  for (const [name, meta] of Object.entries(manifest.files)) {
    const actual = sha256(readFileSync(join(fixtureDir, name)))
    if (actual !== meta.sha256) mismatches.push({ name, expected: meta.sha256, actual })
  }
  return { count: Object.keys(manifest.files).length, untouched: mismatches.length === 0, mismatches }
}

function verifyClient(clientDir, reportFile) {
  const reportPath = join(clientDir, reportFile)
  if (!existsSync(reportPath)) return null
  const report = JSON.parse(readFileSync(reportPath, "utf8"))
  const checks = []
  const failures = []

  const expectRefusalCodes = new Map([
    ["hdr-pq-cicp-refusal", "hdr-render-failed"],
    ["anim-gif-refusal", "animated-image"],
    ["anim-apng-refusal", "animated-image"],
    ["anim-webp-refusal", "animated-image"],
    ["corrupt-truncated-refusal", "corrupt-input"],
    ["corrupt-empty-refusal", "corrupt-input"],
    ["mislabeled-html-refusal", "unsupported-format"],
    ["oversized-dims-refusal", "dimensions-too-large"],
    ["cancel-mid-batch", "cancelled"],
  ])

  for (const c of report.cases) {
    const name = c.case
    const expectedRefusal = expectRefusalCodes.get(name)
    if (expectedRefusal) {
      const code = c.error_code ?? c.code
      const passed = c.ok === false && code === expectedRefusal && !c.output_file && !c.outputFile
      checks.push({ case: name, passed, kind: "refusal", expectedCode: expectedRefusal, actualCode: code, elapsedMs: c.elapsed_ms ?? c.elapsedMs })
      if (!passed) failures.push(`${report.client}:${name} expected refusal ${expectedRefusal}, got ok=${c.ok} code=${code}`)
      continue
    }

    if (!c.ok) {
      const isLargePngLimit = (name === "photo-24mp-png" || name === "photo-48mp-png") && (c.error_code ?? c.code) === "output-too-large"
      checks.push({
        case: name,
        passed: isLargePngLimit,
        kind: isLargePngLimit ? "expected-output-limit" : "unexpected-failure",
        code: c.error_code ?? c.code,
        message: c.error_message ?? c.message,
        elapsedMs: c.elapsed_ms ?? c.elapsedMs,
      })
      if (!isLargePngLimit) failures.push(`${report.client}:${name} failed unexpectedly: ${c.error_code ?? c.code} ${c.error_message ?? c.message}`)
      continue
    }

    const outName = c.output_file ?? c.outputFile
    const outPath = join(clientDir, outName)
    const expectedFmt = outName.endsWith(".png") ? "png" : "webp"
    const inspected = inspectOutputFile(outPath, expectedFmt)
    const randomName = c.random_name ?? c.filename
    const randomNameOk = /^[a-z2-7]{16}\.(webp|png)$/.test(randomName ?? "") && !String(randomName).includes("oslo")
    const dimsMatch = inspected.magick.width === c.width && inspected.magick.height === c.height
    const details = {
      case: name,
      fixture: c.fixture,
      format: expectedFmt,
      encoder: c.encoder,
      inputBytes: c.input_bytes ?? c.inputBytes,
      outputBytes: inspected.bytes,
      width: inspected.magick.width,
      height: inspected.magick.height,
      chunks: inspected.chunks.map((x) => `${x.fourcc ?? x.type}:${x.size}`),
      metadataClean: inspected.metadataClean,
      markerHits: inspected.markerHits,
      trailingBytes: inspected.trailingBytes,
      formatMatches: inspected.formatMatches,
      randomNameOk,
      dimsMatch,
      elapsedMs: c.elapsed_ms ?? c.elapsedMs,
      maxRafGapMs: c.maxRafGapMs ?? null,
      peakRssKib: c.peak_rss_kib ?? null,
    }

    let extraOk = true

    if (name.startsWith("orient-")) {
      const q = checkUprightQuadrants(inspected.rgba, inspected.magick.width, inspected.magick.height)
      details.orientationUpright = q.ok
      details.dimsExpected = inspected.magick.width === 640 && inspected.magick.height === 480
      extraOk = extraOk && q.ok && details.dimsExpected
    }

    if (name === "small-webp" || name === "small-png") {
      details.noEnlargement = inspected.magick.width === 640 && inspected.magick.height === 480
      extraOk = extraOk && details.noEnlargement
    }

    if (name === "silent-fallback-caught") {
      details.caughtSilentFallback = Boolean(c.caughtSilentFallback)
      extraOk = extraOk && details.caughtSilentFallback && inspected.hasLossyVp8
    }

    if (name.startsWith("p3-")) {
      const vsRef = compareRgba(inspected.rgba, p3Ref.rgba)
      const vsUntagged = compareRgba(inspected.rgba, p3Untagged.rgba)
      const swatchRef = samplePixel(p3Ref.rgba, 640, 100, 360)
      const swatchOut = samplePixel(inspected.rgba, 640, 100, 360)
      const swatchUntagged = samplePixel(p3Untagged.rgba, 640, 100, 360)
      details.p3Color = {
        vsLcmsRef: vsRef,
        vsUntaggedRaw: vsUntagged,
        midRedSwatch: { ref: swatchRef.slice(0, 3), out: swatchOut.slice(0, 3), untagged: swatchUntagged.slice(0, 3) },
        convertedTowardSrgb: vsRef.meanAbsDiff < vsUntagged.meanAbsDiff && vsRef.meanAbsDiff < 6.0,
      }
      extraOk = extraOk && details.p3Color.convertedTowardSrgb
    }

    if (name === "alpha-webp" || name === "alpha-png") {
      const bgAlpha = samplePixel(inspected.rgba, 1024, 10, 10)[3]
      const solidAlpha = samplePixel(inspected.rgba, 1024, 150, 150)[3]
      const halfAlpha = samplePixel(inspected.rgba, 1024, 650, 260)[3]
      const quarterAlpha = samplePixel(inspected.rgba, 1024, 500, 550)[3]
      const refAlpha = compareRgba(inspected.rgba, alphaRef.rgba)
      details.alphaCheck = {
        hasAlphaChunkOrChannel: inspected.hasAlpha,
        bgAlpha,
        solidAlpha,
        halfAlpha,
        quarterAlpha,
        vsRef: refAlpha,
      }
      const alphaOk = inspected.hasAlpha && bgAlpha === 0 && solidAlpha >= 250 && Math.abs(halfAlpha - 128) <= 8 && Math.abs(quarterAlpha - 64) <= 8
      details.alphaCheck.ok = alphaOk
      extraOk = extraOk && alphaOk
    }

    if (name === "hdr-ultrahdr-webp" || name === "hdr-ultrahdr-png") {
      const vsHdrRef = compareRgba(inspected.rgba, hdrRef.rgba)
      details.hdrSdrCheck = {
        hdrDowngradedFlag: Boolean(c.hdr_downgraded ?? c.hdrDowngraded),
        vsSdrPrimaryRef: vsHdrRef,
        gainMapStripped: !readFileSync(outPath).toString("latin1").includes("hdrgm"),
      }
      extraOk = extraOk && details.hdrSdrCheck.hdrDowngradedFlag && details.hdrSdrCheck.gainMapStripped && vsHdrRef.meanAbsDiff < 4.0
    }

    if (name === "screenshot-png") {
      details.fullResolution = inspected.magick.width === 2560 && inspected.magick.height === 1440
      details.ssimVsSource = magickSsim(outPath, textRefPath)
      extraOk = extraOk && details.fullResolution
    }
    if (name.startsWith("screenshot-q")) {
      details.fit2048 = inspected.magick.width === 2048 && inspected.magick.height === 1152
      extraOk = extraOk && details.fit2048
    }

    if (name.startsWith("photo-12mp-webp")) {
      extraOk = extraOk && inspected.magick.width === 2048 && inspected.magick.height === 1536
    }
    if (name === "photo-24mp-webp") {
      extraOk = extraOk && inspected.magick.width === 2048 && inspected.magick.height === 1365
    }
    if (name === "photo-48mp-webp") {
      extraOk = extraOk && inspected.magick.width === 2048 && inspected.magick.height === 1536
    }

    const passed = inspected.metadataClean && inspected.formatMatches && randomNameOk && dimsMatch && extraOk
    details.passed = passed
    checks.push(details)
    if (!passed) {
      failures.push(`${report.client}:${name} failed verification (${JSON.stringify({ metadataClean: inspected.metadataClean, formatMatches: inspected.formatMatches, randomNameOk, dimsMatch, extraOk })})`)
    }
  }

  const q50 = checks.find((x) => x.case === "screenshot-q50")?.outputBytes
  const q70 = checks.find((x) => x.case === "screenshot-q70")?.outputBytes
  const q85 = checks.find((x) => x.case === "screenshot-q85")?.outputBytes
  const q95 = checks.find((x) => x.case === "screenshot-q95")?.outputBytes
  const qualityMonotonic =
    q50 && q85 && q95 ? (q70 ? q50 < q70 && q70 < q85 && q85 < q95 : q50 < q85 && q85 < q95) : null
  if (qualityMonotonic === false) {
    failures.push(`${report.client}: screenshot quality sweep not monotonic (${q50}, ${q70}, ${q85}, ${q95})`)
  }
  const pq50 = checks.find((x) => x.case === "photo-12mp-q50")?.outputBytes
  const pq70 = checks.find((x) => x.case === "photo-12mp-q70")?.outputBytes
  const pq85 = checks.find((x) => x.case === "photo-12mp-webp")?.outputBytes
  const pq95 = checks.find((x) => x.case === "photo-12mp-q95")?.outputBytes
  const photoQualityMonotonic =
    pq50 && pq70 && pq85 && pq95 ? pq50 < pq70 && pq70 < pq85 && pq85 < pq95 : null
  if (photoQualityMonotonic === false) {
    failures.push(`${report.client}: photo quality sweep not monotonic (${pq50}, ${pq70}, ${pq85}, ${pq95})`)
  }

  return {
    client: report.client,
    userAgent: report.userAgent ?? null,
    libwebpVersion: report.libwebp_version ?? null,
    peakRssKib: report.peak_rss_kib ?? null,
    imageCrateLosslessProbe: report.image_crate_lossless_probe ?? null,
    batchCancel: report.batchCancel ?? null,
    qualitySweepBytes: { q50, q70, q85, q95, monotonic: qualityMonotonic },
    photoQualitySweepBytes: { q50: pq50, q70: pq70, q85: pq85, q95: pq95, monotonic: photoQualityMonotonic },
    passedCount: checks.filter((x) => x.passed).length,
    totalCount: checks.length,
    failures,
    checks,
  }
}

const clients = [
  ["rune-out", "rune-report.json"],
  ["chromium-native-out", "chromium-native-report.json"],
  ["chromium-wasm-out", "chromium-wasm-report.json"],
  ["webkit-native-out", "webkit-native-report.json"],
  ["webkit-wasm-out", "webkit-wasm-report.json"],
]

const summary = {
  originals: verifyOriginalsUntouched(),
  clients: [],
}

for (const [dir, file] of clients) {
  const res = verifyClient(join(scratchBase, dir), file)
  if (res) summary.clients.push(res)
}

const outPath = join(scratchBase, "verification-summary.json")
writeFileSync(outPath, JSON.stringify(summary, null, 2))

console.log(`Originals untouched: ${summary.originals.untouched} (${summary.originals.count} files)`)
let anyFail = !summary.originals.untouched
for (const c of summary.clients) {
  console.log(`[${c.client}] ${c.passedCount}/${c.totalCount} passed | quality monotonic: ${c.qualitySweepBytes.monotonic} | failures: ${c.failures.length}`)
  for (const f of c.failures) {
    console.error("  FAIL:", f)
    anyFail = true
  }
}
if (anyFail) process.exit(1)
