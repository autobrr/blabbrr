import assert from "node:assert/strict"
import crypto from "node:crypto"
import { existsSync, mkdirSync, readFileSync, writeFileSync } from "node:fs"
import http from "node:http"
import os from "node:os"
import path from "node:path"
import { fileURLToPath, pathToFileURL } from "node:url"

import { chromium } from "../../../web/node_modules/playwright-core/index.mjs"
import { generateRandomPng, sanitizeUrlForReport } from "./lib.mjs"
import { startMockServer } from "./mock-server.mjs"

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const PAGE_HTML = readFileSync(path.join(__dirname, "page.html"), "utf8")

function findChromium() {
  const candidates = [
    process.env.BLABBRR__CHROMIUM,
    chromium.executablePath(),
    "/usr/bin/chromium",
    "/usr/bin/google-chrome",
  ].filter(Boolean)
  const found = candidates.find((candidate) => existsSync(candidate))
  if (!found) {
    throw new Error("no Chromium binary found; set BLABBRR__CHROMIUM")
  }
  return found
}

function startStaticOrigin() {
  const server = http.createServer((req, res) => {
    res.writeHead(200, {
      "content-type": "text/html; charset=utf-8",
      "set-cookie": "blabbrr_session=synthetic-chat-cookie; Path=/; HttpOnly",
    })
    res.end(PAGE_HTML)
  })
  return new Promise((resolve, reject) => {
    server.on("error", reject)
    server.listen(0, "127.0.0.1", () => {
      const addr = server.address()
      resolve({
        origin: `http://127.0.0.1:${addr.port}`,
        close: () => {
          server.closeAllConnections?.()
          return new Promise((done) => server.close(done))
        },
      })
    })
  })
}

async function createCdpCapture(page) {
  const cdp = await page.context().newCDPSession(page)
  await cdp.send("Network.enable")

  const traces = new Map()
  let activeFilter = null

  cdp.on("Network.requestWillBeSent", (evt) => {
    if (activeFilter && !evt.request.url.startsWith(activeFilter)) return
    traces.set(evt.requestId, {
      url: evt.request.url,
      method: evt.request.method,
      requestHeaders: evt.request.headers,
      responseStatus: null,
      responseHeaders: null,
      failed: null,
      bodyText: null,
    })
  })

  cdp.on("Network.responseReceived", (evt) => {
    const entry = traces.get(evt.requestId)
    if (!entry) return
    entry.responseStatus = evt.response.status
    entry.responseHeaders = evt.response.headers
  })

  cdp.on("Network.responseReceivedExtraInfo", (evt) => {
    const entry = traces.get(evt.requestId)
    if (!entry) return
    if (entry.responseStatus === null && typeof evt.statusCode === "number") {
      entry.responseStatus = evt.statusCode
    }
    if (!entry.responseHeaders && evt.headers) {
      entry.responseHeaders = evt.headers
    }
    entry.extraResponseStatus = evt.statusCode ?? null
    entry.extraResponseHeaders = evt.headers ?? null
  })

  cdp.on("Network.requestWillBeSentExtraInfo", (evt) => {
    const entry = traces.get(evt.requestId)
    if (!entry) return
    entry.extraRequestHeaders = evt.headers ?? null
  })

  cdp.on("Network.loadingFailed", async (evt) => {
    const entry = traces.get(evt.requestId)
    if (!entry) return
    entry.failed = {
      errorText: evt.errorText,
      canceled: evt.canceled ?? false,
      blockedReason: evt.blockedReason ?? null,
      corsErrorStatus: evt.corsErrorStatus ?? null,
    }
    if (!entry.bodyText) {
      try {
        const { body, base64Encoded } = await cdp.send("Network.getResponseBody", {
          requestId: evt.requestId,
        })
        entry.bodyText = base64Encoded ? Buffer.from(body, "base64").toString("utf8") : body
      } catch {
        // Expected when Chromium discards CORS-blocked response bodies
      }
    }
  })

  cdp.on("Network.loadingFinished", async (evt) => {
    const entry = traces.get(evt.requestId)
    if (!entry) return
    try {
      const { body, base64Encoded } = await cdp.send("Network.getResponseBody", {
        requestId: evt.requestId,
      })
      entry.bodyText = base64Encoded ? Buffer.from(body, "base64").toString("utf8") : body
    } catch {
      // Response body may be unavailable when blocked or truncated
    }
  })

  return {
    begin(urlPrefix) {
      traces.clear()
      activeFilter = urlPrefix
    },
    snapshot() {
      return Array.from(traces.values())
    },
    async close() {
      await cdp.detach()
    },
  }
}

async function verifySignedOutDownload(url, expectedBytes, expectedSha256) {
  const res = await fetch(url, {
    method: "GET",
    redirect: "manual",
    credentials: "omit",
    referrerPolicy: "no-referrer",
  })
  const headers = {}
  for (const [k, v] of res.headers.entries()) {
    headers[k] = v
  }
  const buf = Buffer.from(await res.arrayBuffer())
  const sha256 = crypto.createHash("sha256").update(buf).digest("hex")
  return {
    status: res.status,
    redirected: res.status >= 300 && res.status < 400,
    location: headers.location ?? null,
    contentType: headers["content-type"] ?? null,
    contentDisposition: headers["content-disposition"] ?? null,
    setCookie: headers["set-cookie"] ?? null,
    cacheControl: headers["cache-control"] ?? null,
    expires: headers.expires ?? null,
    xContentTypeOptions: headers["x-content-type-options"] ?? null,
    byteLength: buf.length,
    exactMatch: buf.length === expectedBytes.length && sha256 === expectedSha256,
    sha256,
  }
}

export async function runMockSuite(existingMock = null) {
  const mock = existingMock ?? (await startMockServer())
  const appOrigin = await startStaticOrigin()
  const browser = await chromium.launch({ executablePath: findChromium() })
  const results = []

  try {
    const context = await browser.newContext({ serviceWorkers: "block" })
    const page = await context.newPage()
    await page.goto(appOrigin.origin)
    const cdp = await createCdpCapture(page)

    const png = generateRandomPng()
    assert.deepEqual(
      png.chunks.map((c) => c.type),
      ["IHDR", "IDAT", "IEND"],
      "generated PNG must have zero metadata chunks",
    )

    const uploadCase = async (name, endpointPath, opts = {}) => {
      mock.reset()
      const endpoint = `${mock.baseUrl}${endpointPath}`
      cdp.begin(mock.baseUrl)
      const outcome = await page.evaluate(
        (params) => window.runQuaxUpload(params),
        {
          endpoint,
          filename: opts.filename ?? "sample.png",
          mimeType: opts.mimeType ?? "image/png",
          bytesBase64: (opts.bytes ?? png.bytes).toString("base64"),
          expiry: opts.expiry === undefined ? "1" : opts.expiry,
          abortAfterMs: opts.abortAfterMs ?? null,
          allowHttpMock: true,
          expectedHost: mock.host,
        },
      )
      await page.waitForTimeout(50)
      const wire = cdp.snapshot()
      const serverSeen = [...mock.recordedRequests]
      return { name, outcome, wire, serverSeen }
    }

    // 1. Happy path with CORS + signed-out retrieval + cookie/referer isolation
    {
      const c = await uploadCase("cors_success", "/upload")
      assert.equal(c.outcome.ok, true, `expected ok: ${JSON.stringify(c.outcome)}`)
      assert.equal(c.wire.length, 1, "expected exactly 1 request (no retries/preflight)")
      assert.equal(c.serverSeen.length, 1)
      assert.equal(c.serverSeen[0].headers.cookie, null, "chat cookie must not be sent")
      assert.equal(c.serverSeen[0].headers.referer, null, "referer must not be sent")
      assert.equal(c.serverSeen[0].headers.xRequestedWith, null, "chat header must not be sent")
      assert.equal(c.serverSeen[0].headers.origin, appOrigin.origin, "browser must send Origin")
      assert.equal(c.serverSeen[0].fields.expiry, "1")
      assert.equal(c.serverSeen[0].file.sha256, png.sha256)

      const dl = await verifySignedOutDownload(c.outcome.url, png.bytes, png.sha256)
      assert.equal(dl.status, 200)
      assert.equal(dl.exactMatch, true)
      assert.equal(dl.setCookie, null)
      results.push({ test: c.name, pass: true, wireRequests: c.wire.length, signedOutMatch: dl.exactMatch })
    }

    // 2. Missing CORS headers: bytes reach server and create a file, browser JS is blocked from reading
    {
      const c = await uploadCase("missing_cors_blocked_after_upload", "/upload-no-cors")
      assert.equal(c.outcome.ok, false)
      assert.equal(c.outcome.kind, "network_or_cors_error")
      assert.equal(c.wire.length, 1, "no silent retry after CORS failure")
      assert.equal(c.serverSeen.length, 1, "server DID receive the upload bytes despite CORS block")
      assert.equal(c.wire[0].responseStatus, 200, "wire response was 200")
      results.push({
        test: c.name,
        pass: true,
        jsKind: c.outcome.kind,
        wireStatus: c.wire[0].responseStatus,
        serverReceivedBytes: c.serverSeen[0].file.size,
      })
    }

    // 3. Redirect rejected
    {
      const c = await uploadCase("redirect_rejected", "/upload-redirect")
      assert.equal(c.outcome.ok, false)
      assert.equal(c.outcome.kind, "network_or_cors_error")
      assert.equal(c.serverSeen.length, 1, "redirect must not be followed")
      results.push({ test: c.name, pass: true, serverRequests: c.serverSeen.length })
    }

    // 4. Server Set-Cookie ignored on subsequent request
    {
      const first = await uploadCase("set_cookie_not_persisted", "/upload-set-cookie")
      assert.equal(first.outcome.ok, true)
      const second = await uploadCase("after_set_cookie", "/upload")
      assert.equal(second.outcome.ok, true)
      assert.equal(second.serverSeen[0].headers.cookie, null, "provider cookie must not be echoed back")
      results.push({ test: "provider_cookie_isolated", pass: true })
    }

    // 5. File limit / type / empty / rate limit / 502 refusals (no silent retries)
    for (const [name, route, expectedStatus] of [
      ["empty_file_400", "/upload-400-empty", 400],
      ["oversize_413", "/upload-413-limit", 413],
      ["disallowed_type_415", "/upload-415-type", 415],
      ["rate_limit_429", "/upload-429-ratelimit", 429],
      ["upstream_502", "/upload-502-error", 502],
    ]) {
      const c = await uploadCase(name, route, name === "empty_file_400" ? { bytes: Buffer.alloc(0) } : {})
      assert.equal(c.outcome.ok, false)
      assert.equal(c.outcome.kind, "http_error")
      assert.equal(c.outcome.status, expectedStatus)
      assert.equal(c.wire.length, 1, `${name}: must not retry`)
      results.push({ test: name, pass: true, status: expectedStatus, wireRequests: c.wire.length })
    }

    // 6. Unreadable / malformed / rejected / invalid link responses
    for (const [name, route, expectedKind] of [
      ["malformed_json", "/upload-malformed-json", "unreadable_response"],
      ["success_false", "/upload-success-false", "provider_rejected"],
      ["bad_url_host", "/upload-bad-url-host", "invalid_link"],
      ["bad_url_creds", "/upload-bad-url-creds", "invalid_link"],
      ["bad_url_mgmt", "/upload-bad-url-mgmt", "invalid_link"],
    ]) {
      const c = await uploadCase(name, route)
      assert.equal(c.outcome.ok, false)
      assert.equal(c.outcome.kind, expectedKind, `${name}: got ${JSON.stringify(c.outcome)}`)
      results.push({ test: name, pass: true, kind: c.outcome.kind })
    }

    // 7. Interrupted transfer (server drops connection mid-response)
    {
      const c = await uploadCase("interrupted_mid_response", "/upload-drop-mid-body")
      assert.equal(c.outcome.ok, false)
      assert.equal(c.outcome.kind, "network_or_cors_error")
      assert.equal(c.wire.length, 1, "interrupted transfer must not retry")
      results.push({ test: c.name, pass: true, kind: c.outcome.kind })
    }

    // 8. Client-side abort/cancel
    {
      const c = await uploadCase("client_abort", "/upload-slow", { abortAfterMs: 120 })
      assert.equal(c.outcome.ok, false)
      assert.equal(c.outcome.kind, "aborted")
      assert.equal(c.wire.length, 1)
      results.push({ test: c.name, pass: true, kind: c.outcome.kind })
    }

    await cdp.close()
  } finally {
    await browser.close()
    await appOrigin.close()
    if (!existingMock) {
      await mock.close()
    }
  }

  return { client: "chromium", mode: "mock", passed: results.length, results }
}

export async function runLiveProbe({ expiry = "1", filename = "probe.png", mimeType = "image/png", bytesOverride = null }) {
  const endpoint = "https://qu.ax/upload"
  const appOrigin = await startStaticOrigin()
  const browser = await chromium.launch({ executablePath: findChromium() })
  const scratchDir = path.join(os.homedir(), ".cache/agent-scratch/blabbrr-providers/quax")
  mkdirSync(scratchDir, { recursive: true })

  try {
    const context = await browser.newContext({ serviceWorkers: "block" })
    const page = await context.newPage()
    await page.goto(appOrigin.origin)
    const cdp = await createCdpCapture(page)

    const generated = bytesOverride ? null : generateRandomPng()
    const payloadBytes = bytesOverride ?? generated.bytes
    const payloadSha256 = crypto.createHash("sha256").update(payloadBytes).digest("hex")

    cdp.begin("https://qu.ax")
    const outcome = await page.evaluate(
      (params) => window.runQuaxUpload(params),
      {
        endpoint,
        filename,
        mimeType,
        bytesBase64: payloadBytes.toString("base64"),
        expiry,
        allowHttpMock: false,
        expectedHost: "qu.ax",
      },
    )
    await page.waitForTimeout(150)
    const wire = cdp.snapshot()

    let privateUrl = outcome.ok ? outcome.url : null
    if (!privateUrl && wire[0]?.bodyText) {
      try {
        const parsed = JSON.parse(wire[0].bodyText)
        if (parsed?.files?.[0]?.url) {
          privateUrl = parsed.files[0].url
        }
      } catch {
        // ignore
      }
    }

    let signedOut = null
    if (privateUrl) {
      signedOut = await verifySignedOutDownload(privateUrl, payloadBytes, payloadSha256)
    }

    const privateRecord = {
      timestamp: new Date().toISOString(),
      client: "chromium",
      appOrigin: appOrigin.origin,
      endpoint,
      expiry,
      filename,
      payloadSize: payloadBytes.length,
      payloadSha256,
      outcome,
      wire,
      privateUrl,
      signedOut,
    }
    const stamp = new Date().toISOString().replace(/[:.]/g, "-")
    const privatePath = path.join(scratchDir, `live-browser-${stamp}.json`)
    writeFileSync(privatePath, JSON.stringify(privateRecord, null, 2), { mode: 0o600 })

    await cdp.close()

    const wireHeaders = wire[0]?.responseHeaders ?? wire[0]?.extraResponseHeaders ?? {}
    const sanitizedWireHeaders = Object.fromEntries(
      Object.entries(wireHeaders).map(([k, v]) => [
        k.toLowerCase(),
        k.toLowerCase() === "location" ? sanitizeUrlForReport(String(v)) : v,
      ]),
    )

    return {
      client: "chromium",
      mode: "live",
      endpoint,
      expiry,
      payloadSize: payloadBytes.length,
      jsReadable: outcome.ok,
      jsKind: outcome.ok ? "ok" : outcome.kind,
      jsError: outcome.errorMessage ?? outcome.reason ?? null,
      wireRequestCount: wire.length,
      wireStatus: wire[0]?.responseStatus ?? null,
      wireHeaders: sanitizedWireHeaders,
      wireCorsHeader: sanitizedWireHeaders["access-control-allow-origin"] ?? null,
      wireSetCookie: sanitizedWireHeaders["set-cookie"] ?? null,
      wireFailed: wire[0]?.failed ?? null,
      createdPublicFile: Boolean(privateUrl),
      sanitizedUrl: privateUrl ? sanitizeUrlForReport(privateUrl) : null,
      responseTopKeys: outcome.topKeys ?? null,
      responseFileKeys: outcome.fileKeys ?? null,
      responseExpiryField: outcome.expiryField ?? null,
      signedOut,
      privateRecordPath: privatePath,
    }
  } finally {
    await browser.close()
    await appOrigin.close()
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const modeIdx = process.argv.indexOf("--mode")
  const mode = modeIdx !== -1 ? process.argv[modeIdx + 1] : "mock"
  if (mode === "mock") {
    const summary = await runMockSuite()
    console.log(JSON.stringify(summary, null, 2))
  } else if (mode === "live") {
    if (!process.argv.includes("--confirm-live-upload")) {
      console.error("Refusing live upload without --confirm-live-upload")
      process.exit(2)
    }
    const expiryIdx = process.argv.indexOf("--expiry")
    const expiry = expiryIdx !== -1 ? process.argv[expiryIdx + 1] : "1"
    const summary = await runLiveProbe({ expiry })
    console.log(JSON.stringify(summary, null, 2))
  } else {
    console.error(`Unknown mode: ${mode}`)
    process.exit(2)
  }
}
