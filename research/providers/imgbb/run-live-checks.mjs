// Phase 2 live ImgBB evaluation runner.
// REFUSES to make any network requests unless explicitly invoked with:
//   node research/providers/imgbb/run-live-checks.mjs --allow-live --key-file /path/to/key
//
// Never prints API keys, public test URLs, or delete_url to stdout.
// Private URLs and residual exposure records are written with mode 0600 only to:
//   ~/.cache/agent-scratch/blabbrr-providers/imgbb/live-private.jsonl

import { execFile, execFileSync } from "node:child_process"
import fs from "node:fs"
import os from "node:os"
import path from "node:path"
import { fileURLToPath } from "node:url"
import { promisify } from "node:util"

import { generateHarmlessPng, generateHarmlessWebp, sha256Hex } from "./fixtures.mjs"

const execFileAsync = promisify(execFile)
const __dirname = path.dirname(fileURLToPath(import.meta.url))
const RUNE_MANIFEST = path.join(__dirname, "rune-probe", "Cargo.toml")
const SCRATCH_DIR = path.join(os.homedir(), ".cache", "agent-scratch", "blabbrr-providers", "imgbb")
const CARGO_TARGET_DIR = process.env.CARGO_TARGET_DIR || path.join(SCRATCH_DIR, "cargo-target")

const argv = process.argv.slice(2)
const getArg = (flag) => {
  const idx = argv.indexOf(flag)
  return idx !== -1 ? argv[idx + 1] : undefined
}

if (!argv.includes("--allow-live")) {
  console.error("Blocked: Phase 2 live uploads require explicit --allow-live authorization flag.")
  process.exit(2)
}
const keyFile = getArg("--key-file")
if (!keyFile || !fs.existsSync(keyFile)) {
  console.error("Blocked: --key-file must point to a readable local file containing the ImgBB API key.")
  process.exit(2)
}

const expiration = Number(getArg("--expiration") || "120")
const waitExpiryMs = Number(getArg("--wait-expiry-ms") || String((expiration + 15) * 1000))
const skipExpiryWait = argv.includes("--skip-expiry-wait")
const privateOut = path.join(SCRATCH_DIR, "live-private.jsonl")
fs.mkdirSync(SCRATCH_DIR, { recursive: true })

execFileSync("cargo", ["build", "--offline", "--manifest-path", RUNE_MANIFEST], {
  env: { ...process.env, CARGO_TARGET_DIR },
  stdio: "inherit",
})
const runeBin = path.join(CARGO_TARGET_DIR, "debug", "imgbb-rune-probe")

const tmpDir = fs.mkdtempSync(path.join(SCRATCH_DIR, "live-tmp-"))
try {
  const runBrowser = async (extraArgs) => {
    const { stdout } = await execFileAsync(
      process.execPath,
      [
        path.join(__dirname, "browser-probe.mjs"),
        "--live",
        "--allow-live",
        "--key-file",
        keyFile,
        "--private-out",
        privateOut,
        ...extraArgs,
      ],
      { encoding: "utf8" },
    )
    return JSON.parse(stdout)
  }

  const runRune = async (args) => {
    const { stdout } = await execFileAsync(runeBin, args, { encoding: "utf8" })
    return JSON.parse(stdout)
  }

  // 1. Chromium (separate local origin): ~1 KB PNG, key in multipart form body.
  const browserForm = await runBrowser(["--key-placement", "form", "--kind", "png", "--expiration", String(expiration)])
  const isMaintenance = (msg) => typeof msg === "string" && /maintenance/i.test(msg)
  const browserHitMaintenance = isMaintenance(browserForm?.probe?.parsed?.providerError?.message)

  let browserQuery = null
  let effectiveKeyPlacement = "form"
  if (!browserForm.probe.ok && browserForm.probe.httpStatus === 400 && !browserHitMaintenance) {
    effectiveKeyPlacement = "query"
    browserQuery = await runBrowser(["--key-placement", "query", "--kind", "png", "--expiration", String(expiration)])
  }

  // 2. Rune (reqwest 0.12 + rustls-tls): tiny lossless WebP using effective key placement.
  const webpBytes = generateHarmlessWebp()
  const webpPath = path.join(tmpDir, "probe.webp")
  fs.writeFileSync(webpPath, webpBytes)
  const runeArgs = [
    "upload",
    "--endpoint",
    "https://api.imgbb.com/1/upload",
    "--file",
    webpPath,
    "--mime",
    "image/webp",
    "--key-file",
    keyFile,
    "--expiration",
    String(expiration),
    "--private-out",
    privateOut,
  ]
  if (effectiveKeyPlacement === "query") runeArgs.push("--key-in-query")
  const runeWebp = await runRune(runeArgs)
  const runeHitMaintenance = isMaintenance(runeWebp?.providerError?.message)

  // Read private URL from last record to verify signed-out retrieval from Rune reqwest
  const privateLines = fs.existsSync(privateOut)
    ? fs
        .readFileSync(privateOut, "utf8")
        .trim()
        .split("\n")
        .filter(Boolean)
        .map((l) => JSON.parse(l))
    : []

  const runeRecord = [...privateLines].reverse().find((r) => r.client === "rune-reqwest")
  let runeSignedOutDirect = null
  let runeSignedOutViewer = null
  if (runeWebp.ok && runeRecord?.privateLinks?.url) {
    const urlFile = path.join(tmpDir, "rune-direct.url")
    fs.writeFileSync(urlFile, runeRecord.privateLinks.url, { mode: 0o600 })
    runeSignedOutDirect = await runRune(["fetch", "--url-file", urlFile, "--expected-file", webpPath])
  }
  if (runeWebp.ok && runeRecord?.privateLinks?.url_viewer) {
    const urlFile = path.join(tmpDir, "rune-viewer.url")
    fs.writeFileSync(urlFile, runeRecord.privateLinks.url_viewer, { mode: 0o600 })
    runeSignedOutViewer = await runRune(["fetch", "--url-file", urlFile])
  }

  // Stop after one attempt per client if the API is still down for maintenance.
  let runeNonImage = null
  let browserBadKey = null
  if (!(browserHitMaintenance && runeHitMaintenance)) {
    // 3. Expected refusal: 30-byte plain text file via Rune (expiration=60 safety net)
    const txtPath = path.join(tmpDir, "probe.txt")
    fs.writeFileSync(txtPath, "blabbrr-imgbb-non-image-probe\n")
    const nonImageArgs = [
      "upload",
      "--endpoint",
      "https://api.imgbb.com/1/upload",
      "--file",
      txtPath,
      "--mime",
      "text/plain",
      "--key-file",
      keyFile,
      "--expiration",
      "60",
      "--private-out",
      privateOut,
    ]
    if (effectiveKeyPlacement === "query") nonImageArgs.push("--key-in-query")
    runeNonImage = await runRune(nonImageArgs)

    // 4. Expected refusal: invalid synthetic key via Chromium (checks CORS & error JSON on 400)
    const badKeyPath = path.join(tmpDir, "invalid.key")
    fs.writeFileSync(badKeyPath, "invalid-synthetic-key-probe\n", { mode: 0o600 })
    const { stdout: badKeyStdout } = await execFileAsync(
      process.execPath,
      [
        path.join(__dirname, "browser-probe.mjs"),
        "--live",
        "--allow-live",
        "--key-file",
        badKeyPath,
        "--key-placement",
        effectiveKeyPlacement,
        "--kind",
        "png",
        "--expiration",
        "60",
      ],
      { encoding: "utf8" },
    )
    browserBadKey = JSON.parse(badKeyStdout)
  }

  // 5. Wait for expiration and verify post-expiry status on any uploaded images
  let postExpiryChecks = null
  const browserRecord = [...privateLines].reverse().find((r) => r.client === "chromium-separate-origin" && r.privateLinks?.url)
  const storedTargets = [
    ["browser-png", browserForm.probe.ok || browserQuery?.probe?.ok ? browserRecord : null],
    ["rune-webp", runeWebp.ok ? runeRecord : null],
  ].filter(([, rec]) => Boolean(rec?.privateLinks))

  if (!skipExpiryWait && storedTargets.length > 0) {
    await new Promise((r) => setTimeout(r, waitExpiryMs))
    postExpiryChecks = []
    for (const [label, rec] of storedTargets) {
      const entry = { label }
      for (const field of ["url", "url_viewer"]) {
        if (!rec.privateLinks[field]) continue
        const uFile = path.join(tmpDir, `${label}-${field}.url`)
        fs.writeFileSync(uFile, rec.privateLinks[field], { mode: 0o600 })
        entry[field] = await runRune(["fetch", "--url-file", uFile])
      }
      postExpiryChecks.push(entry)
    }
  }

  console.log(
    JSON.stringify(
      {
        mode: "live-authorized",
        timestamp: new Date().toISOString(),
        expirationSeconds: expiration,
        effectiveKeyPlacement,
        browserForm,
        browserQuery,
        runeWebp: {
          uploadedBytes: webpBytes.length,
          uploadedSha256: sha256Hex(webpBytes),
          upload: runeWebp,
          signedOutDirect: runeSignedOutDirect,
          signedOutViewer: runeSignedOutViewer,
        },
        runeNonImage,
        browserBadKey,
        postExpiryChecks,
      },
      null,
      2,
    ),
  )
} finally {
  fs.rmSync(tmpDir, { recursive: true, force: true })
}
