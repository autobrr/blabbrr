import assert from "node:assert/strict"
import { spawn } from "node:child_process"
import fs from "node:fs"
import http from "node:http"
import os from "node:os"
import path from "node:path"
import { fileURLToPath } from "node:url"

import { generateHarmlessPng, generateHarmlessWebp, sha256Hex } from "./fixtures.mjs"
import { startMockImgbbServer } from "./mock-server.mjs"

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const WEB_DIR = path.join(__dirname, "web")
const VALIDATE_PATH = path.join(__dirname, "validate.mjs")

const CHROMIUM_CANDIDATES = [
  process.env.BLABBRR__CHROMIUM,
  "/usr/bin/chromium",
  "/usr/bin/google-chrome",
].filter(Boolean)

function findChromium() {
  const found = CHROMIUM_CANDIDATES.find((p) => fs.existsSync(p))
  if (!found) {
    throw new Error("Chromium binary not found; set BLABBRR__CHROMIUM")
  }
  return found
}

function startStaticAppServer() {
  const server = http.createServer((req, res) => {
    const pathname = new URL(req.url || "/", "http://127.0.0.1").pathname
    if (pathname === "/" || pathname === "/index.html") {
      res.writeHead(200, { "Content-Type": "text/html; charset=utf-8" })
      res.end(fs.readFileSync(path.join(WEB_DIR, "index.html")))
      return
    }
    if (pathname === "/app.js") {
      res.writeHead(200, { "Content-Type": "text/javascript; charset=utf-8" })
      res.end(fs.readFileSync(path.join(WEB_DIR, "app.js")))
      return
    }
    if (pathname === "/validate.mjs") {
      res.writeHead(200, { "Content-Type": "text/javascript; charset=utf-8" })
      res.end(fs.readFileSync(VALIDATE_PATH))
      return
    }
    res.writeHead(404)
    res.end("not found")
  })
  return new Promise((resolve) => {
    server.listen(0, "127.0.0.1", () => {
      const addr = server.address()
      resolve({
        origin: `http://127.0.0.1:${addr.port}`,
        close: () =>
          new Promise((done) => {
            server.close(done)
            server.closeAllConnections()
          }),
      })
    })
  })
}

async function launchChromium() {
  const chromiumPath = findChromium()
  const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), "imgbb-cdp-"))
  const proc = spawn(
    chromiumPath,
    [
      "--headless=new",
      "--no-first-run",
      "--no-default-browser-check",
      "--disable-gpu",
      "--disable-background-networking",
      "--remote-debugging-port=0",
      `--user-data-dir=${userDataDir}`,
      "about:blank",
    ],
    { stdio: ["ignore", "pipe", "pipe"] },
  )

  const wsUrl = await new Promise((resolve, reject) => {
    let stderr = ""
    const timer = setTimeout(() => reject(new Error(`Chromium CDP startup timed out: ${stderr}`)), 15_000)
    proc.stderr.on("data", (chunk) => {
      stderr += chunk.toString("utf8")
      const m = /DevTools listening on (ws:\/\/[^\s]+)/.exec(stderr)
      if (m) {
        clearTimeout(timer)
        resolve(m[1])
      }
    })
    proc.on("exit", (code) => {
      clearTimeout(timer)
      reject(new Error(`Chromium exited early (${code}): ${stderr}`))
    })
  })

  const browserWs = new WebSocket(wsUrl)
  await new Promise((resolve, reject) => {
    browserWs.addEventListener("open", resolve, { once: true })
    browserWs.addEventListener("error", reject, { once: true })
  })

  let nextId = 1
  const pending = new Map()
  browserWs.addEventListener("message", (event) => {
    const msg = JSON.parse(String(event.data))
    if (msg.id && pending.has(msg.id)) {
      const { resolve, reject } = pending.get(msg.id)
      pending.delete(msg.id)
      if (msg.error) reject(new Error(msg.error.message))
      else resolve(msg.result)
    }
  })

  function send(method, params = {}, sessionId = undefined) {
    const id = nextId++
    const payload = sessionId ? { id, method, params, sessionId } : { id, method, params }
    return new Promise((resolve, reject) => {
      pending.set(id, { resolve, reject })
      browserWs.send(JSON.stringify(payload))
    })
  }

  const { targetId } = await send("Target.createTarget", { url: "about:blank" })
  const { sessionId } = await send("Target.attachToTarget", { targetId, flatten: true })
  await send("Page.enable", {}, sessionId)
  await send("Runtime.enable", {}, sessionId)

  async function navigate(url) {
    const loaded = new Promise((resolve) => {
      const handler = (event) => {
        const msg = JSON.parse(String(event.data))
        if (msg.sessionId === sessionId && msg.method === "Page.loadEventFired") {
          browserWs.removeEventListener("message", handler)
          resolve()
        }
      }
      browserWs.addEventListener("message", handler)
    })
    await send("Page.navigate", { url }, sessionId)
    await loaded
  }

  async function evaluate(expression) {
    const res = await send(
      "Runtime.evaluate",
      { expression, awaitPromise: true, returnByValue: true },
      sessionId,
    )
    if (res.exceptionDetails) {
      throw new Error(res.exceptionDetails.exception?.description || res.exceptionDetails.text || "JS exception")
    }
    return res.result?.value
  }

  async function close() {
    try {
      browserWs.close()
    } catch {}
    proc.kill("SIGTERM")
    await new Promise((resolve) => proc.once("exit", resolve))
    fs.rmSync(userDataDir, { recursive: true, force: true })
  }

  return { navigate, evaluate, close }
}

function stripPrivateLinks(probeResult) {
  const clone = structuredClone(probeResult)
  if (clone?.parsed?.privateLinks) {
    delete clone.parsed.privateLinks
  }
  return clone
}

function appendPrivateRecord(privateOutPath, record) {
  if (!privateOutPath) return
  fs.mkdirSync(path.dirname(privateOutPath), { recursive: true })
  fs.appendFileSync(privateOutPath, JSON.stringify(record) + "\n", { mode: 0o600 })
  fs.chmodSync(privateOutPath, 0o600)
}

async function fetchSignedOut(url, expectedBytes = null) {
  const res = await fetch(url, {
    method: "GET",
    credentials: "omit",
    redirect: "manual",
    referrerPolicy: "no-referrer",
  })
  const buf = Buffer.from(await res.arrayBuffer())
  const setCookies = typeof res.headers.getSetCookie === "function" ? res.headers.getSetCookie() : []
  return {
    status: res.status,
    redirectLocationHost: res.headers.get("location") ? new URL(res.headers.get("location"), url).host : null,
    contentType: res.headers.get("content-type"),
    contentDisposition: res.headers.get("content-disposition"),
    cacheControl: res.headers.get("cache-control"),
    setCookieCount: setCookies.length,
    byteLength: buf.length,
    sha256: sha256Hex(buf),
    exactByteMatch: expectedBytes ? buf.equals(expectedBytes) : null,
  }
}

export async function runOfflineBrowserSuite() {
  const appServer = await startStaticAppServer()
  const mockServer = await startMockImgbbServer()
  const browser = await launchChromium()

  try {
    await browser.navigate(`${appServer.origin}/`)
    const png = generateHarmlessPng(16, 16)
    const webp = generateHarmlessWebp()

    // Confirm app and mock are distinct origins.
    assert.notEqual(appServer.origin, mockServer.origin)

    // Verify browser can actually decode both generated fixtures (sanity check).
    const decodedSizes = await browser.evaluate(`(async () => {
      const decode = async (b64, mime) => {
        const bin = atob(b64)
        const arr = new Uint8Array(bin.length)
        for (let i = 0; i < bin.length; i++) arr[i] = bin.charCodeAt(i)
        const bmp = await createImageBitmap(new Blob([arr], { type: mime }))
        const out = { width: bmp.width, height: bmp.height }
        bmp.close()
        return out
      }
      return {
        png: await decode(${JSON.stringify(png.toString("base64"))}, "image/png"),
        webp: await decode(${JSON.stringify(webp.toString("base64"))}, "image/webp"),
      }
    })()`)
    assert.deepEqual(decodedSizes.png, { width: 16, height: 16 })
    assert.deepEqual(decodedSizes.webp, { width: 1, height: 1 })

    const callProbe = (cfg) => browser.evaluate(`window.runImgbbProbe(${JSON.stringify(cfg)})`)

    // 1. Success with key in multipart form body + short expiry for offline check
    const formOk = await callProbe({
      endpoint: `${mockServer.origin}/1/upload/ok?mock_expire_ms=400`,
      key: "mock-valid-key-12345",
      keyPlacement: "form",
      filename: "fixture.png",
      mime: "image/png",
      bytesBase64: png.toString("base64"),
      expiration: 120,
      allowLocalHttp: true,
    })
    assert.equal(formOk.ok, true)
    assert.equal(formOk.responseReadable, true)
    assert.equal(formOk.httpStatus, 200)
    assert.equal(formOk.parsed.directUrlValid, true)
    assert.equal(formOk.parsed.deleteUrlDistinctFromPublic, true)

    // Verify cookie/referer/header isolation on the mock server
    const firstLog = mockServer.requestLog[0]
    assert.equal(firstLog.hasCookieHeader, false)
    assert.equal(firstLog.hasRefererHeader, false)
    assert.equal(firstLog.hasXRequestedWithHeader, false)
    assert.equal(firstLog.keyInForm, true)
    assert.equal(firstLog.keyInQuery, false)
    assert.equal(firstLog.originHeader, appServer.origin)

    // Signed-out retrieval before expiry + byte equality check
    const liveGet = await fetchSignedOut(formOk.parsed.privateLinks.url, png)
    assert.equal(liveGet.status, 200)
    assert.equal(liveGet.contentType, "image/png")
    assert.equal(liveGet.setCookieCount, 0)
    assert.equal(liveGet.exactByteMatch, true)

    // Expiry verification
    await new Promise((r) => setTimeout(r, 450))
    const expiredGet = await fetchSignedOut(formOk.parsed.privateLinks.url)
    assert.equal(expiredGet.status, 404)

    // 2. Success with key in query string (and WebP payload)
    const queryOk = await callProbe({
      endpoint: `${mockServer.origin}/1/upload/ok`,
      key: "mock-valid-key-12345",
      keyPlacement: "query",
      filename: "fixture.webp",
      mime: "image/webp",
      bytesBase64: webp.toString("base64"),
      expiration: 120,
      allowLocalHttp: true,
    })
    assert.equal(queryOk.ok, true)
    assert.equal(mockServer.requestLog[1].keyInQuery, true)
    const webpGet = await fetchSignedOut(queryOk.parsed.privateLinks.url, webp)
    assert.equal(webpGet.status, 200)
    assert.equal(webpGet.contentType, "image/webp")
    assert.equal(webpGet.exactByteMatch, true)

    // 3. Missing CORS header -> Chromium refuses response reading (even though server returned 200)
    const countBeforeCors = mockServer.requestLog.length
    const noCors = await callProbe({
      endpoint: `${mockServer.origin}/1/upload/no-cors`,
      key: "mock-valid-key-12345",
      keyPlacement: "form",
      filename: "fixture.png",
      mime: "image/png",
      bytesBase64: png.toString("base64"),
      allowLocalHttp: true,
    })
    assert.equal(noCors.ok, false)
    assert.equal(noCors.responseReadable, false)
    assert.equal(mockServer.requestLog.length, countBeforeCors + 1, "no silent retry on CORS failure")

    // 4. Redirect rejected (redirect: "error")
    const countBeforeRedirect = mockServer.requestLog.length
    const redirected = await callProbe({
      endpoint: `${mockServer.origin}/1/upload/redirect`,
      key: "mock-valid-key-12345",
      keyPlacement: "form",
      filename: "fixture.png",
      mime: "image/png",
      bytesBase64: png.toString("base64"),
      allowLocalHttp: true,
    })
    assert.equal(redirected.ok, false)
    assert.equal(redirected.responseReadable, false)
    assert.equal(mockServer.requestLog.length, countBeforeRedirect + 1, "redirect not followed")

    // 5. Malformed/truncated JSON response
    const malformed = await callProbe({
      endpoint: `${mockServer.origin}/1/upload/malformed-json`,
      key: "mock-valid-key-12345",
      keyPlacement: "form",
      filename: "fixture.png",
      mime: "image/png",
      bytesBase64: png.toString("base64"),
      allowLocalHttp: true,
    })
    assert.equal(malformed.ok, false)
    assert.equal(malformed.parsed.unreadableResponse, true)

    // 6. Interrupted transfer (client abort on hanging upload)
    const countBeforeAbort = mockServer.requestLog.length
    const aborted = await callProbe({
      endpoint: `${mockServer.origin}/1/upload/slow-hang`,
      key: "mock-valid-key-12345",
      keyPlacement: "form",
      filename: "fixture.png",
      mime: "image/png",
      bytesBase64: png.toString("base64"),
      abortAfterMs: 60,
      allowLocalHttp: true,
    })
    assert.equal(aborted.ok, false)
    assert.equal(aborted.aborted, true)
    assert.equal(mockServer.requestLog.length, countBeforeAbort + 1, "no silent retry on abort")

    // 7. Non-image refusal
    const nonImage = await callProbe({
      endpoint: `${mockServer.origin}/1/upload/ok`,
      key: "mock-valid-key-12345",
      keyPlacement: "form",
      filename: "note.txt",
      mime: "text/plain",
      bytesBase64: Buffer.from("not-an-image\n").toString("base64"),
      allowLocalHttp: true,
    })
    assert.equal(nonImage.ok, false)
    assert.equal(nonImage.httpStatus, 400)
    assert.equal(nonImage.parsed.providerError.code, 120)

    // 8. Invalid key refusal (ensure secret never leaks in result)
    const fakeBadKey = "synthetic-bad-key-987654321"
    const badKey = await callProbe({
      endpoint: `${mockServer.origin}/1/upload/ok`,
      key: fakeBadKey,
      keyPlacement: "query",
      filename: "fixture.png",
      mime: "image/png",
      bytesBase64: png.toString("base64"),
      allowLocalHttp: true,
    })
    assert.equal(badKey.ok, false)
    assert.equal(badKey.httpStatus, 400)
    assert.equal(badKey.parsed.providerError.code, 100)
    assert.equal(JSON.stringify(badKey).includes(fakeBadKey), false)

    // 9. Oversized file refusal
    const tooLarge = await callProbe({
      endpoint: `${mockServer.origin}/1/upload/reject-too-large`,
      key: "mock-valid-key-12345",
      keyPlacement: "form",
      filename: "fixture.png",
      mime: "image/png",
      bytesBase64: png.toString("base64"),
      allowLocalHttp: true,
    })
    assert.equal(tooLarge.ok, false)
    assert.equal(tooLarge.httpStatus, 400)

    // Confirm delete_url was never visited
    assert.equal(mockServer.getDeleteEndpointHits(), 0)

    return {
      client: "chromium-separate-origin",
      decodedFixtures: decodedSizes,
      checks: {
        formKeyUpload: stripPrivateLinks(formOk),
        signedOutPngGet: liveGet,
        postExpiryPngStatus: expiredGet.status,
        queryKeyWebpUpload: stripPrivateLinks(queryOk),
        signedOutWebpGet: webpGet,
        missingCorsRejected: stripPrivateLinks(noCors),
        redirectRejected: stripPrivateLinks(redirected),
        malformedJsonDetected: stripPrivateLinks(malformed),
        interruptedTransferDetected: stripPrivateLinks(aborted),
        nonImageRejected: stripPrivateLinks(nonImage),
        badKeyRejected: stripPrivateLinks(badKey),
        tooLargeRejected: stripPrivateLinks(tooLarge),
        cookieHeaderSent: mockServer.requestLog.some((r) => r.hasCookieHeader),
        refererHeaderSent: mockServer.requestLog.some((r) => r.hasRefererHeader),
        xRequestedWithSent: mockServer.requestLog.some((r) => r.hasXRequestedWithHeader),
        deleteUrlVisitedCount: mockServer.getDeleteEndpointHits(),
      },
    }
  } finally {
    await browser.close()
    await mockServer.close()
    await appServer.close()
  }
}

async function runLiveBrowserProbe(args) {
  if (!args.allowLive) {
    throw new Error("Refusing live ImgBB request without explicit --allow-live flag (Phase 2 authorization required)")
  }
  const key = fs.readFileSync(args.keyFile, "utf8").trim()
  if (!key) throw new Error("Empty API key file")

  const appServer = await startStaticAppServer()
  const browser = await launchChromium()
  try {
    await browser.navigate(`${appServer.origin}/`)
    let payloadBytes
    let filename = args.filename || "probe.png"
    let mime = args.mime || "image/png"
    if (args.kind === "text") {
      payloadBytes = Buffer.from("blabbrr-imgbb-non-image-probe\n")
      filename = "probe.txt"
      mime = "text/plain"
    } else if (args.kind === "webp") {
      payloadBytes = generateHarmlessWebp()
      filename = "probe.webp"
      mime = "image/webp"
    } else {
      payloadBytes = generateHarmlessPng(16, 16)
    }

    const result = await browser.evaluate(
      `window.runImgbbProbe(${JSON.stringify({
        endpoint: args.endpoint || "https://api.imgbb.com/1/upload",
        key,
        keyPlacement: args.keyPlacement || "form",
        filename,
        mime,
        bytesBase64: payloadBytes.toString("base64"),
        expiration: args.expiration ?? 120,
        allowLocalHttp: false,
      })})`,
    )

    const links = result?.parsed?.privateLinks ?? null
    let signedOutDirect = null
    let signedOutViewer = null
    if (result.ok && links?.url) {
      signedOutDirect = await fetchSignedOut(links.url, payloadBytes)
    }
    if (result.ok && links?.url_viewer) {
      signedOutViewer = await fetchSignedOut(links.url_viewer)
    }

    if (args.privateOut && links) {
      appendPrivateRecord(args.privateOut, {
        timestamp: new Date().toISOString(),
        client: "chromium-separate-origin",
        kind: args.kind || "png",
        keyPlacement: args.keyPlacement || "form",
        expiration: args.expiration ?? 120,
        uploadedSha256: sha256Hex(payloadBytes),
        uploadedBytes: payloadBytes.length,
        privateLinks: links,
      })
    }

    return {
      client: "chromium-separate-origin",
      kind: args.kind || "png",
      uploadedBytes: payloadBytes.length,
      uploadedSha256: sha256Hex(payloadBytes),
      probe: stripPrivateLinks(result),
      signedOutDirect,
      signedOutViewer,
    }
  } finally {
    await browser.close()
    await appServer.close()
  }
}

if (import.meta.url === `file://${process.argv[1]}`) {
  const argv = process.argv.slice(2)
  if (argv.includes("--mock")) {
    const out = await runOfflineBrowserSuite()
    console.log(JSON.stringify(out, null, 2))
  } else if (argv.includes("--live")) {
    const getArg = (name) => {
      const idx = argv.indexOf(name)
      return idx !== -1 ? argv[idx + 1] : undefined
    }
    const out = await runLiveBrowserProbe({
      allowLive: argv.includes("--allow-live"),
      keyFile: getArg("--key-file"),
      keyPlacement: getArg("--key-placement") || "form",
      kind: getArg("--kind") || "png",
      expiration: Number(getArg("--expiration") || "120"),
      endpoint: getArg("--endpoint"),
      privateOut: getArg("--private-out"),
    })
    console.log(JSON.stringify(out, null, 2))
  } else {
    console.error("Usage: node browser-probe.mjs --mock | --live --allow-live --key-file <path> [--key-placement form|query] [--kind png|webp|text] [--expiration 120] [--private-out <path>]")
    process.exit(2)
  }
}
