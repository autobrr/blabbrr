import { execFile } from "node:child_process"
import { mkdirSync, unlinkSync, writeFileSync } from "node:fs"
import os from "node:os"
import path from "node:path"
import { fileURLToPath } from "node:url"
import { promisify } from "node:util"

import { runLiveProbe as runBrowserLiveProbe } from "./browser-harness.mjs"
import { generateRandomPng } from "./lib.mjs"

const execFileAsync = promisify(execFile)
const __dirname = path.dirname(fileURLToPath(import.meta.url))

if (!process.argv.includes("--confirm-live-upload")) {
  console.error("Refusing to perform live uploads to qu.ax without --confirm-live-upload")
  process.exit(2)
}

const expiriesIdx = process.argv.indexOf("--expiries")
const expiries = expiriesIdx !== -1
  ? process.argv[expiriesIdx + 1].split(",").map((s) => s.trim()).filter(Boolean)
  : ["1"]
const includeNegative = process.argv.includes("--include-negative")

const scratchDir = path.join(os.homedir(), ".cache/agent-scratch/blabbrr-providers/quax")
mkdirSync(scratchDir, { recursive: true })
const targetDir = path.join(scratchDir, "target")

async function runRuneLive({ filename, mimeType, bytes, expiry }) {
  const tmpFile = path.join(scratchDir, `tmp-live-${Date.now()}-${filename}`)
  writeFileSync(tmpFile, bytes)
  try {
    const args = [
      "run",
      "--quiet",
      "--manifest-path",
      path.join(__dirname, "rune-harness", "Cargo.toml"),
      "--",
      "--mode",
      "live",
      "--confirm-live-upload",
      "--endpoint",
      "https://qu.ax/upload",
      "--filename",
      filename,
      "--mime",
      mimeType,
      "--file-path",
      tmpFile,
    ]
    if (expiry !== null && expiry !== undefined && expiry !== "default") {
      args.push("--expiry", String(expiry))
    }
    const { stdout } = await execFileAsync("cargo", args, {
      env: { ...process.env, CARGO_TARGET_DIR: targetDir },
      encoding: "utf8",
    })
    return JSON.parse(stdout)
  } finally {
    try {
      unlinkSync(tmpFile)
    } catch {
      // ignore cleanup
    }
  }
}

const report = {
  live: true,
  timestamp: new Date().toISOString(),
  chromium: [],
  rune: [],
  negative: [],
}

// 1. Chromium cross-origin direct upload (1 tiny random PNG, expiry=1)
report.chromium.push(await runBrowserLiveProbe({ expiry: "1", filename: "probe-web.png", mimeType: "image/png" }))

// 2. Rune direct upload(s) for each authorized expiry choice
for (const exp of expiries) {
  const png = generateRandomPng()
  report.rune.push(
    await runRuneLive({
      filename: `probe-rune-${exp}.png`,
      mimeType: "image/png",
      bytes: png.bytes,
      expiry: exp,
    }),
  )
}

// 3. Optional negative checks (expected 400/415 refusal without storing a file; expiry=1 as safety net)
if (includeNegative) {
  report.negative.push({
    case: "zero_byte_png",
    result: await runRuneLive({
      filename: "empty.png",
      mimeType: "image/png",
      bytes: Buffer.alloc(0),
      expiry: "1",
    }),
  })
  report.negative.push({
    case: "disallowed_extension_bin",
    result: await runRuneLive({
      filename: "probe.bin",
      mimeType: "application/octet-stream",
      bytes: Buffer.from("blabbrr-quax-extension-probe"),
      expiry: "1",
    }),
  })
}

console.log(JSON.stringify(report, null, 2))
