import assert from "node:assert/strict"
import { execFile, execFileSync } from "node:child_process"
import { promisify } from "node:util"
const execFileAsync = promisify(execFile)
import fs from "node:fs"
import os from "node:os"
import path from "node:path"
import { fileURLToPath } from "node:url"

import { runOfflineBrowserSuite } from "./browser-probe.mjs"
import { generateHarmlessPng, generateHarmlessWebp } from "./fixtures.mjs"
import { startMockImgbbServer } from "./mock-server.mjs"

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const RUNE_MANIFEST = path.join(__dirname, "rune-probe", "Cargo.toml")
const CARGO_TARGET_DIR =
  process.env.CARGO_TARGET_DIR ||
  path.join(os.homedir(), ".cache", "agent-scratch", "blabbrr-providers", "imgbb", "cargo-target")

function buildRuneProbe() {
  execFileSync("cargo", ["build", "--offline", "--manifest-path", RUNE_MANIFEST], {
    env: { ...process.env, CARGO_TARGET_DIR },
    stdio: "inherit",
  })
  return path.join(CARGO_TARGET_DIR, "debug", "imgbb-rune-probe")
}

async function runRune(bin, args) {
  const { stdout } = await execFileAsync(bin, args, { encoding: "utf8" })
  return JSON.parse(stdout)
}

async function runOfflineRuneSuite(bin) {
  const mockServer = await startMockImgbbServer()
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), "imgbb-rune-offline-"))
  try {
    const pngPath = path.join(tmpDir, "fixture.png")
    const webpPath = path.join(tmpDir, "fixture.webp")
    const txtPath = path.join(tmpDir, "note.txt")
    const keyPath = path.join(tmpDir, "valid.key")
    const badKeyPath = path.join(tmpDir, "bad.key")
    const privatePath = path.join(tmpDir, "private.jsonl")

    const png = generateHarmlessPng(16, 16)
    const webp = generateHarmlessWebp()
    fs.writeFileSync(pngPath, png)
    fs.writeFileSync(webpPath, webp)
    fs.writeFileSync(txtPath, "not-an-image\n")
    fs.writeFileSync(keyPath, "mock-valid-key-12345\n", { mode: 0o600 })
    const fakeBadKey = "synthetic-rune-bad-key-999888"
    fs.writeFileSync(badKeyPath, `${fakeBadKey}\n`, { mode: 0o600 })

    // 1. Form-key PNG upload + signed-out GET + expiry check
    const formOk = await runRune(bin, [
      "upload",
      "--endpoint",
      `${mockServer.origin}/1/upload/ok?mock_expire_ms=400`,
      "--file",
      pngPath,
      "--mime",
      "image/png",
      "--key-file",
      keyPath,
      "--expiration",
      "120",
      "--allow-local-http",
      "--private-out",
      privatePath,
    ])
    assert.equal(formOk.ok, true)
    assert.equal(formOk.httpStatus, 200)
    assert.equal(formOk.directUrlValid, true)
    assert.equal(formOk.deleteUrlDistinctFromPublic, true)

    const log0 = mockServer.requestLog[0]
    assert.equal(log0.hasCookieHeader, false)
    assert.equal(log0.hasRefererHeader, false)
    assert.equal(log0.hasXRequestedWithHeader, false)
    assert.equal(log0.keyInForm, true)
    assert.equal(log0.keyInQuery, false)

    const priv0 = JSON.parse(fs.readFileSync(privatePath, "utf8").trim().split("\n")[0])
    const urlFile = path.join(tmpDir, "public.url")
    fs.writeFileSync(urlFile, priv0.privateLinks.url, { mode: 0o600 })

    const liveGet = await runRune(bin, ["fetch", "--url-file", urlFile, "--expected-file", pngPath])
    assert.equal(liveGet.ok, true)
    assert.equal(liveGet.httpStatus, 200)
    assert.equal(liveGet.contentType, "image/png")
    assert.equal(liveGet.setCookieCount, 0)
    assert.equal(liveGet.exactByteMatch, true)
    assert.equal(liveGet.magic, "png")

    await new Promise((r) => setTimeout(r, 450))
    const expiredGet = await runRune(bin, ["fetch", "--url-file", urlFile])
    assert.equal(expiredGet.httpStatus, 404)

    // 2. Query-key WebP upload + signed-out GET
    const queryOk = await runRune(bin, [
      "upload",
      "--endpoint",
      `${mockServer.origin}/1/upload/ok`,
      "--file",
      webpPath,
      "--mime",
      "image/webp",
      "--key-file",
      keyPath,
      "--key-in-query",
      "--expiration",
      "120",
      "--allow-local-http",
      "--private-out",
      privatePath,
    ])
    assert.equal(queryOk.ok, true)
    assert.equal(mockServer.requestLog[1].keyInQuery, true)
    const priv1 = JSON.parse(fs.readFileSync(privatePath, "utf8").trim().split("\n")[1])
    fs.writeFileSync(urlFile, priv1.privateLinks.url, { mode: 0o600 })
    const webpGet = await runRune(bin, ["fetch", "--url-file", urlFile, "--expected-file", webpPath])
    assert.equal(webpGet.ok, true)
    assert.equal(webpGet.contentType, "image/webp")
    assert.equal(webpGet.exactByteMatch, true)
    assert.equal(webpGet.magic, "webp")

    // 3. Redirect rejected (Policy::none)
    const countBeforeRedirect = mockServer.requestLog.length
    const redirected = await runRune(bin, [
      "upload",
      "--endpoint",
      `${mockServer.origin}/1/upload/redirect`,
      "--file",
      pngPath,
      "--key-file",
      keyPath,
      "--allow-local-http",
    ])
    assert.equal(redirected.ok, false)
    assert.equal(redirected.redirectRejected, true)
    assert.equal(mockServer.requestLog.length, countBeforeRedirect + 1)

    // 4. Malformed JSON detected
    const malformed = await runRune(bin, [
      "upload",
      "--endpoint",
      `${mockServer.origin}/1/upload/malformed-json`,
      "--file",
      pngPath,
      "--key-file",
      keyPath,
      "--allow-local-http",
    ])
    assert.equal(malformed.ok, false)
    assert.equal(malformed.unreadableResponse, true)

    // 5. Interrupted transfer (client abort)
    const countBeforeAbort = mockServer.requestLog.length
    const aborted = await runRune(bin, [
      "upload",
      "--endpoint",
      `${mockServer.origin}/1/upload/slow-hang`,
      "--file",
      pngPath,
      "--key-file",
      keyPath,
      "--abort-after-ms",
      "60",
      "--allow-local-http",
    ])
    assert.equal(aborted.ok, false)
    assert.equal(aborted.aborted, true)
    assert.equal(mockServer.requestLog.length, countBeforeAbort + 1)

    // 6. Server dropped socket mid-transfer
    const dropped = await runRune(bin, [
      "upload",
      "--endpoint",
      `${mockServer.origin}/1/upload/drop-mid-transfer`,
      "--file",
      pngPath,
      "--key-file",
      keyPath,
      "--allow-local-http",
    ])
    assert.equal(dropped.ok, false)

    // 7. Non-image refusal
    const nonImage = await runRune(bin, [
      "upload",
      "--endpoint",
      `${mockServer.origin}/1/upload/ok`,
      "--file",
      txtPath,
      "--mime",
      "text/plain",
      "--key-file",
      keyPath,
      "--allow-local-http",
    ])
    assert.equal(nonImage.ok, false)
    assert.equal(nonImage.httpStatus, 400)
    assert.equal(nonImage.providerError.code, 120)

    // 8. Invalid key refusal (confirm key never appears in output)
    const badKey = await runRune(bin, [
      "upload",
      "--endpoint",
      `${mockServer.origin}/1/upload/ok`,
      "--file",
      pngPath,
      "--key-file",
      badKeyPath,
      "--key-in-query",
      "--allow-local-http",
    ])
    assert.equal(badKey.ok, false)
    assert.equal(badKey.httpStatus, 400)
    assert.equal(badKey.providerError.code, 100)
    assert.equal(JSON.stringify(badKey).includes(fakeBadKey), false)

    // 9. Oversized refusal
    const tooLarge = await runRune(bin, [
      "upload",
      "--endpoint",
      `${mockServer.origin}/1/upload/reject-too-large`,
      "--file",
      pngPath,
      "--key-file",
      keyPath,
      "--allow-local-http",
    ])
    assert.equal(tooLarge.ok, false)
    assert.equal(tooLarge.httpStatus, 400)

    assert.equal(mockServer.getDeleteEndpointHits(), 0)

    return {
      client: "rune-reqwest",
      checks: {
        formKeyUpload: formOk,
        signedOutPngGet: liveGet,
        postExpiryPngStatus: expiredGet.status,
        queryKeyWebpUpload: queryOk,
        signedOutWebpGet: webpGet,
        redirectRejected: redirected,
        malformedJsonDetected: malformed,
        interruptedTransferDetected: aborted,
        midTransferDropDetected: dropped,
        nonImageRejected: nonImage,
        badKeyRejected: badKey,
        tooLargeRejected: tooLarge,
        cookieHeaderSent: mockServer.requestLog.some((r) => r.hasCookieHeader),
        refererHeaderSent: mockServer.requestLog.some((r) => r.hasRefererHeader),
        xRequestedWithSent: mockServer.requestLog.some((r) => r.hasXRequestedWithHeader),
        deleteUrlVisitedCount: mockServer.getDeleteEndpointHits(),
      },
    }
  } finally {
    fs.rmSync(tmpDir, { recursive: true, force: true })
    await mockServer.close()
  }
}

const runeBin = buildRuneProbe()
const browserResults = await runOfflineBrowserSuite()
const runeResults = await runOfflineRuneSuite(runeBin)

console.log(
  JSON.stringify(
    {
      mode: "offline-mock",
      allChecksPassed: true,
      browser: browserResults,
      rune: runeResults,
    },
    null,
    2,
  ),
)
