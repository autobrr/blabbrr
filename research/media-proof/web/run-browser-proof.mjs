import { mkdirSync, readFileSync, writeFileSync } from "node:fs"
import http from "node:http"
import { homedir } from "node:os"
import { dirname, join, resolve } from "node:path"
import { fileURLToPath } from "node:url"
import { createRequire } from "node:module"

const __dirname = dirname(fileURLToPath(import.meta.url))
const repoRoot = resolve(__dirname, "../../..")
const requireFromWeb = createRequire(join(repoRoot, "web/package.json"))
const ts = requireFromWeb("typescript")
const { chromium, webkit } = requireFromWeb("playwright-core")

const scratchBase =
  process.env.BLABBRR_MEDIA_SCRATCH ??
  join(homedir(), ".cache/agent-scratch/blabbrr-uploads/webp")
const fixtureDir = join(scratchBase, "fixtures")
const wasmDir =
  process.env.BLABBRR_WEBP_WASM_DIR ??
  join(scratchBase, "pkg-inspect/package/codec/enc")

function transpileTs(tsPath) {
  const source = readFileSync(tsPath, "utf8")
  return ts.transpileModule(source, {
    compilerOptions: {
      module: ts.ModuleKind.ESNext,
      target: ts.ScriptTarget.ES2023,
    },
  }).outputText
}

function startServer() {
  const policyJs = transpileTs(join(repoRoot, "web/src/core/media/policy.ts"))
  const workerJs = readFileSync(join(__dirname, "worker.mjs"), "utf8")
  const pageHtml = readFileSync(join(__dirname, "page.html"), "utf8")

  const server = http.createServer((req, res) => {
    const url = new URL(req.url ?? "/", "http://127.0.0.1")
    if (url.pathname === "/" || url.pathname === "/page.html") {
      res.writeHead(200, { "Content-Type": "text/html; charset=utf-8" })
      res.end(pageHtml)
      return
    }
    if (url.pathname === "/web/worker.mjs") {
      res.writeHead(200, { "Content-Type": "application/javascript; charset=utf-8" })
      res.end(workerJs)
      return
    }
    if (url.pathname === "/core/media/policy.js") {
      res.writeHead(200, { "Content-Type": "application/javascript; charset=utf-8" })
      res.end(policyJs)
      return
    }
    if (url.pathname.startsWith("/wasm/")) {
      const name = url.pathname.slice("/wasm/".length)
      if (!/^[a-z0-9_.-]+$/.test(name)) {
        res.writeHead(400)
        res.end("bad path")
        return
      }
      const file = join(wasmDir, name)
      const mime = name.endsWith(".wasm") ? "application/wasm" : "application/javascript; charset=utf-8"
      res.writeHead(200, { "Content-Type": mime })
      res.end(readFileSync(file))
      return
    }
    if (url.pathname.startsWith("/fixtures/")) {
      const name = decodeURIComponent(url.pathname.slice("/fixtures/".length))
      if (!/^[a-zA-Z0-9._-]+$/.test(name)) {
        res.writeHead(400)
        res.end("bad fixture")
        return
      }
      res.writeHead(200, { "Content-Type": "application/octet-stream" })
      res.end(readFileSync(join(fixtureDir, name)))
      return
    }
    res.writeHead(404)
    res.end("not found")
  })

  return new Promise((resolvePromise) => {
    server.listen(0, "127.0.0.1", () => {
      const addr = server.address()
      resolvePromise({ server, baseUrl: `http://127.0.0.1:${addr.port}` })
    })
  })
}

const optPolicy = {
  mode: "optimized",
  format: "webp",
  quality: 85,
  maxEdge: 2048,
}

const origPngPolicy = {
  mode: "original-resolution",
  format: "png",
  quality: 100,
  maxEdge: 0,
}

function buildCases() {
  const cases = []
  for (let o = 1; o <= 8; o++) {
    cases.push({ fixture: `orient-${o}.jpg`, case: `orient-${o}-webp`, policy: optPolicy })
  }
  cases.push({ fixture: "orient-6.jpg", case: "orient-6-png", policy: origPngPolicy })
  cases.push({ fixture: "home-front-door-2026-11-15-oslo.jpg", case: "small-webp", policy: optPolicy })
  cases.push({ fixture: "home-front-door-2026-11-15-oslo.jpg", case: "small-png", policy: origPngPolicy })
  cases.push({
    fixture: "home-front-door-2026-11-15-oslo.jpg",
    case: "silent-fallback-caught",
    policy: optPolicy,
    simulateSilentPngFallback: true,
  })
  cases.push({ fixture: "p3-wide.jpg", case: "p3-jpg-webp", policy: optPolicy })
  cases.push({ fixture: "p3-wide.jpg", case: "p3-jpg-png", policy: origPngPolicy })
  cases.push({ fixture: "p3-wide.png", case: "p3-png-webp", policy: optPolicy })
  cases.push({ fixture: "alpha-edges.png", case: "alpha-webp", policy: optPolicy })
  cases.push({ fixture: "alpha-edges.png", case: "alpha-png", policy: origPngPolicy })
  for (const q of [50, 70, 85, 95]) {
    cases.push({ fixture: "screenshot-text.png", case: `screenshot-q${q}`, policy: { ...optPolicy, quality: q } })
  }
  cases.push({ fixture: "screenshot-text.png", case: "screenshot-png", policy: origPngPolicy })
  for (const q of [50, 70, 95]) {
    cases.push({ fixture: "photo-12mp.jpg", case: `photo-12mp-q${q}`, policy: { ...optPolicy, quality: q } })
  }
  for (const [f, label] of [
    ["photo-12mp.jpg", "photo-12mp"],
    ["photo-24mp.jpg", "photo-24mp"],
    ["photo-48mp.jpg", "photo-48mp"],
  ]) {
    cases.push({ fixture: f, case: `${label}-webp`, policy: optPolicy })
    cases.push({ fixture: f, case: `${label}-png`, policy: origPngPolicy })
  }
  cases.push({ fixture: "hdr-ultrahdr.jpg", case: "hdr-ultrahdr-webp", policy: optPolicy })
  cases.push({ fixture: "hdr-ultrahdr.jpg", case: "hdr-ultrahdr-png", policy: origPngPolicy })
  cases.push({ fixture: "hdr-pq-cicp.png", case: "hdr-pq-cicp-refusal", policy: optPolicy })
  for (const [f, label] of [
    ["anim-gif.gif", "anim-gif-refusal"],
    ["static-gif.gif", "static-gif-control"],
    ["anim-apng.png", "anim-apng-refusal"],
    ["static-png-control.png", "static-png-control"],
    ["anim-webp.webp", "anim-webp-refusal"],
    ["static-webp-control.webp", "static-webp-control"],
    ["corrupt-truncated.jpg", "corrupt-truncated-refusal"],
    ["corrupt-empty.jpg", "corrupt-empty-refusal"],
    ["mislabeled-html.jpg", "mislabeled-html-refusal"],
    ["mislabeled-png-as-jpg.jpg", "mislabeled-png-as-jpg"],
    ["oversized-dims.png", "oversized-dims-refusal"],
  ]) {
    cases.push({ fixture: f, case: label, policy: optPolicy })
  }
  return cases
}

async function runEngine(baseUrl, engineName, engine, launchOpts, { forceWasm = false } = {}) {
  const label = forceWasm ? `${engineName}-wasm` : `${engineName}-native`
  const outDir = join(scratchBase, `${label}-out`)
  mkdirSync(outDir, { recursive: true })
  const browser = await engine.launch(launchOpts)
  const page = await browser.newPage()
  const pageErrors = []
  page.on("pageerror", (e) => pageErrors.push(e.message))
  await page.goto(`${baseUrl}/page.html`)
  const ua = await page.evaluate(() => navigator.userAgent)

  const cases = forceWasm
    ? buildCases().filter((c) =>
        [
          "orient-6-webp",
          "small-webp",
          "p3-jpg-webp",
          "alpha-webp",
          "screenshot-q50",
          "screenshot-q85",
          "screenshot-q95",
          "photo-12mp-webp",
          "photo-24mp-webp",
          "photo-48mp-webp",
          "hdr-ultrahdr-webp",
        ].includes(c.case),
      )
    : buildCases()

  const results = []
  for (const c of cases) {
    const t0 = Date.now()
    const res = await page.evaluate(
      (args) => window.runProofCase(args),
      {
        fixtureUrl: `${baseUrl}/fixtures/${encodeURIComponent(c.fixture)}`,
        policy: c.policy,
        forceWasm,
        simulateSilentPngFallback: Boolean(c.simulateSilentPngFallback),
      },
    )
    if (Date.now() - t0 > 1500) {
      console.log(`  [${label}] ${c.case}: ok=${res.ok} code=${res.code ?? "-"} out=${res.outputBytes ?? "-"} ${res.elapsedMs}ms`)
    }
    let outputFile = null
    if (res.ok && res.bytesBase64) {
      const buf = Buffer.from(res.bytesBase64, "base64")
      outputFile = `${c.case}.${res.extension}`
      writeFileSync(join(outDir, outputFile), buf)
    }
    const { bytesBase64: _drop, ...clean } = res
    results.push({
      fixture: c.fixture,
      case: c.case,
      outputFile,
      ...clean,
    })
  }

  const batchCancel = await page.evaluate(
    (args) => window.runBatchCancelTest(args),
    {
      fixtureUrls: [
        `${baseUrl}/fixtures/photo-12mp.jpg`,
        `${baseUrl}/fixtures/photo-24mp.jpg`,
        `${baseUrl}/fixtures/small-640.jpg`.replace("small-640.jpg", "home-front-door-2026-11-15-oslo.jpg"),
      ],
      policy: optPolicy,
      cancelIndex: 1,
      forceWasm,
    },
  )

  await browser.close()
  const report = {
    client: label,
    engine: engineName,
    forceWasm,
    userAgent: ua,
    pageErrors,
    batchCancel,
    cases: results,
  }
  const reportPath = join(outDir, `${label}-report.json`)
  writeFileSync(reportPath, JSON.stringify(report, null, 2))
  console.log(`[${label}] ${results.length} cases completed -> ${reportPath}`)
  return report
}

async function main() {
  const { server, baseUrl } = await startServer()
  try {
    const requested = process.argv.slice(2)
    const runAll = requested.length === 0
    if (runAll || requested.includes("chromium")) {
      await runEngine(baseUrl, "chromium", chromium, { executablePath: "/usr/bin/chromium" }, { forceWasm: false })
      await runEngine(baseUrl, "chromium", chromium, { executablePath: "/usr/bin/chromium" }, { forceWasm: true })
    }
    if (runAll || requested.includes("webkit")) {
      await runEngine(baseUrl, "webkit", webkit, {}, { forceWasm: false })
      await runEngine(baseUrl, "webkit", webkit, {}, { forceWasm: true })
    }
  } finally {
    server.close()
  }
}

await main()
