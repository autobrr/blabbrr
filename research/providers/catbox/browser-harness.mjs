import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import crypto from "node:crypto";
import { existsSync, mkdirSync, writeFileSync } from "node:fs";
import http from "node:http";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { readFile } from "node:fs/promises";
import { generateRandomPng } from "./mock-server.mjs";

const __dirname = path.dirname(fileURLToPath(import.meta.url));

function findChromium() {
  const candidates = [
    process.env.BLABBRR__CHROMIUM,
    "/usr/bin/chromium",
    "/usr/bin/google-chrome",
  ].filter(Boolean);
  const found = candidates.find((p) => existsSync(p));
  if (!found) {
    throw new Error("No Chromium binary found; set BLABBRR__CHROMIUM");
  }
  return found;
}

class CdpClient {
  constructor(ws) {
    this.ws = ws;
    this.nextId = 1;
    this.pending = new Map();
    this.listeners = new Map();
    ws.addEventListener("message", (ev) => {
      const msg = JSON.parse(String(ev.data));
      if (msg.id && this.pending.has(msg.id)) {
        const { resolve, reject } = this.pending.get(msg.id);
        this.pending.delete(msg.id);
        if (msg.error) reject(new Error(msg.error.message || JSON.stringify(msg.error)));
        else resolve(msg.result);
      } else if (msg.method) {
        const handlers = this.listeners.get(msg.method) || [];
        for (const fn of handlers) fn(msg.params);
      }
    });
  }

  send(method, params = {}) {
    const id = this.nextId++;
    return new Promise((resolve, reject) => {
      this.pending.set(id, { resolve, reject });
      this.ws.send(JSON.stringify({ id, method, params }));
    });
  }

  on(method, fn) {
    const list = this.listeners.get(method) || [];
    list.push(fn);
    this.listeners.set(method, list);
  }

  close() {
    this.ws.close();
  }
}

export async function launchChromium(appUrl) {
  const bin = findChromium();
  const userDataDir = path.join(os.tmpdir(), `catbox-eval-chrome-${process.pid}-${Date.now()}`);
  mkdirSync(userDataDir, { recursive: true });

  const proc = spawn(
    bin,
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
  );

  const wsUrl = await new Promise((resolve, reject) => {
    let stderr = "";
    const timer = setTimeout(() => reject(new Error(`Timed out waiting for Chromium CDP:\n${stderr}`)), 15_000);
    proc.stderr.on("data", (chunk) => {
      stderr += chunk.toString("utf8");
      const m = /DevTools listening on (ws:\/\/[^\s]+)/.exec(stderr);
      if (m) {
        clearTimeout(timer);
        resolve(m[1]);
      }
    });
    proc.on("exit", (code) => {
      clearTimeout(timer);
      reject(new Error(`Chromium exited early (${code}):\n${stderr}`));
    });
  });

  const browserUrl = new URL(wsUrl);
  const targetsRes = await fetch(`http://127.0.0.1:${browserUrl.port}/json/list`);
  const targets = await targetsRes.json();
  const pageTarget = targets.find((t) => t.type === "page");
  assert(pageTarget && pageTarget.webSocketDebuggerUrl, "No page target found in Chromium");

  const ws = new WebSocket(pageTarget.webSocketDebuggerUrl);
  await new Promise((resolve, reject) => {
    ws.addEventListener("open", resolve, { once: true });
    ws.addEventListener("error", reject, { once: true });
  });

  const cdp = new CdpClient(ws);
  await cdp.send("Page.enable");
  await cdp.send("Network.enable");
  await cdp.send("Runtime.enable");

  const loaded = new Promise((resolve) => {
    cdp.on("Page.loadEventFired", () => resolve());
  });
  await cdp.send("Page.navigate", { url: appUrl });
  await loaded;

  return {
    cdp,
    async evalUpload(opts) {
      const netEvents = {
        requests: [],
        responses: [],
        responsesExtra: [],
        failures: [],
      };
      const reqListener = (p) => {
        if (p.request.url.includes("/user/api.php") || p.request.url.includes("/hijacked")) {
          netEvents.requests.push({
            requestId: p.requestId,
            method: p.request.method,
            url: p.request.url,
            headers: p.request.headers,
            redirectResponseStatus: p.redirectResponse ? p.redirectResponse.status : null,
          });
        }
      };
      const resListener = (p) => {
        if (p.response.url.includes("/user/api.php")) {
          const hdrs = {};
          for (const [k, v] of Object.entries(p.response.headers || {})) {
            hdrs[k.toLowerCase()] = v;
          }
          netEvents.responses.push({
            requestId: p.requestId,
            status: p.response.status,
            accessControlAllowOrigin: hdrs["access-control-allow-origin"] || null,
            contentType: hdrs["content-type"] || null,
            setCookiePresent: Boolean(hdrs["set-cookie"]),
            locationPresent: Boolean(hdrs["location"]),
          });
        }
      };
      const resExtraListener = (p) => {
        const hdrs = {};
        for (const [k, v] of Object.entries(p.headers || {})) {
          hdrs[k.toLowerCase()] = v;
        }
        netEvents.responsesExtra.push({
          requestId: p.requestId,
          statusCode: p.statusCode,
          accessControlAllowOrigin: hdrs["access-control-allow-origin"] || null,
          contentType: hdrs["content-type"] || null,
          contentLength: hdrs["content-length"] || null,
          setCookiePresent: Boolean(hdrs["set-cookie"]),
          locationPresent: Boolean(hdrs["location"]),
        });
      };
      const failListener = (p) => {
        netEvents.failures.push({
          requestId: p.requestId,
          errorText: p.errorText || null,
          blockedReason: p.blockedReason || null,
          corsErrorStatus: p.corsErrorStatus || null,
          canceled: Boolean(p.canceled),
        });
      };

      cdp.on("Network.requestWillBeSent", reqListener);
      cdp.on("Network.responseReceived", resListener);
      cdp.on("Network.responseReceivedExtraInfo", resExtraListener);
      cdp.on("Network.loadingFailed", failListener);

      const evalRes = await cdp.send("Runtime.evaluate", {
        expression: `window.runCatboxUpload(${JSON.stringify(opts)})`,
        awaitPromise: true,
        returnByValue: true,
      });

      // Remove per-call listeners
      for (const [ev, fn] of [
        ["Network.requestWillBeSent", reqListener],
        ["Network.responseReceived", resListener],
        ["Network.responseReceivedExtraInfo", resExtraListener],
        ["Network.loadingFailed", failListener],
      ]) {
        const arr = cdp.listeners.get(ev) || [];
        cdp.listeners.set(ev, arr.filter((x) => x !== fn));
      }

      if (evalRes.exceptionDetails) {
        throw new Error(`Page evaluation error: ${JSON.stringify(evalRes.exceptionDetails)}`);
      }
      return {
        jsResult: evalRes.result.value,
        network: netEvents,
      };
    },
    async close() {
      cdp.close();
      proc.kill("SIGTERM");
      await new Promise((resolve) => proc.once("exit", resolve));
    },
  };
}

async function verifySignedOutRetrieval(publicUrl, expectedSha256, expectedSize) {
  const res = await fetch(publicUrl, {
    method: "GET",
    redirect: "manual",
    credentials: "omit",
    referrerPolicy: "no-referrer",
  });
  const buf = Buffer.from(await res.arrayBuffer());
  const actualSha256 = crypto.createHash("sha256").update(buf).digest("hex");
  return {
    status: res.status,
    contentType: res.headers.get("content-type"),
    setCookiePresent: res.headers.has("set-cookie"),
    locationPresent: res.headers.has("location"),
    contentLength: buf.length,
    sizeMatches: buf.length === expectedSize,
    sha256Matches: actualSha256 === expectedSha256,
  };
}

async function runLiveCli() {
  if (!process.argv.includes("--live") || !process.argv.includes("--authorized")) {
    console.error("Refusing live run: pass both --live and --authorized after explicit owner approval.");
    process.exit(2);
  }

  const html = await readFile(path.join(__dirname, "public/index.html"), "utf8");
  const appServer = http.createServer((req, res) => {
    res.writeHead(200, {
      "Content-Type": "text/html; charset=utf-8",
      "Set-Cookie": "blabbrr_session=synthetic-chat-cookie; Path=/; SameSite=Lax",
    });
    res.end(html);
  });
  await new Promise((r) => appServer.listen(0, "127.0.0.1", r));
  const appOrigin = `http://127.0.0.1:${appServer.address().port}`;

  const png = generateRandomPng(16, 16);
  const userhash = process.env.CATBOX_USERHASH || "";
  const session = await launchChromium(appOrigin);

  try {
    const result = await session.evalUpload({
      endpoint: "https://catbox.moe/user/api.php",
      expectedReadOrigin: "https://files.catbox.moe",
      expectedReadPathPrefix: "/",
      filename: "eval-sample.png",
      mimeType: "image/png",
      bytesBase64: png.bytes.toString("base64"),
      userhash: userhash || undefined,
    });

    let retrieval = null;
    if (result.jsResult.outcome === "ok" && result.jsResult.url) {
      retrieval = await verifySignedOutRetrieval(result.jsResult.url, png.sha256, png.bytes.length);
    }

    const scratchDir = path.join(os.homedir(), ".cache/agent-scratch/blabbrr-providers/catbox");
    mkdirSync(scratchDir, { recursive: true });
    const privatePath = path.join(scratchDir, `live-browser-${Date.now()}.json`);
    writeFileSync(
      privatePath,
      JSON.stringify(
        {
          timestamp: new Date().toISOString(),
          mode: userhash ? "account" : "anonymous",
          payloadBytes: png.bytes.length,
          payloadSha256: png.sha256,
          jsResult: result.jsResult,
          network: result.network,
          retrieval,
        },
        null,
        2,
      ),
      { mode: 0o600 },
    );

    // Sanitized output only: never print test URLs, filenames, or hashes
    const sanitized = {
      mode: userhash ? "account" : "anonymous",
      appOriginType: "separate-local-loopback-origin",
      payloadBytes: png.bytes.length,
      jsOutcome: result.jsResult.outcome,
      jsReadable: result.jsResult.readable,
      jsStatus: result.jsResult.status ?? null,
      jsReason: result.jsResult.reason ?? null,
      jsErrorName: result.jsResult.errorName ?? null,
      jsErrorMessage: result.jsResult.errorMessage ?? null,
      cdpRequestsCount: result.network.requests.length,
      cdpRequestHadCookie: result.network.requests.some((r) => Boolean(r.headers?.Cookie || r.headers?.cookie)),
      cdpRequestHadReferer: result.network.requests.some((r) => Boolean(r.headers?.Referer || r.headers?.referer)),
      cdpResponses: result.network.responses.map(({ requestId, ...rest }) => rest),
      cdpResponsesExtra: result.network.responsesExtra.map(({ requestId, ...rest }) => rest),
      cdpFailures: result.network.failures.map(({ requestId, ...rest }) => rest),
      retrieval,
      privateRecordPath: privatePath,
    };
    console.log(JSON.stringify(sanitized, null, 2));
  } finally {
    await session.close();
    await new Promise((r) => appServer.close(r));
  }
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  runLiveCli().catch((err) => {
    console.error(err);
    process.exit(1);
  });
}
