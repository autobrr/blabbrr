#!/usr/bin/env node
// Runs the hardened `heic-rs 0.1.5 + moxcms 0.8.2` SIMD WASM Web Worker in Google Chrome 159
// on anonymized real iPhone HEIC samples in ~/.cache/agent-scratch/blabbrr-uploads/macos/samples/.
// Records ONLY sanitized numbers and metadata cleanliness; immediately deletes temp decoded PNGs.

import http from "node:http"
import fs from "node:fs"
import path from "node:path"
import os from "node:os"
import { fileURLToPath } from "node:url"
import { execFileSync, spawnSync } from "node:child_process"
import { createRequire } from "node:module"

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const repoRoot = path.resolve(__dirname, "../../..")
const scratch = process.env.BLABBRR_MACOS_SCRATCH || path.join(os.homedir(), ".cache/agent-scratch/blabbrr-uploads/macos")
const requireFromScratch = createRequire(path.join(scratch, "deps/package.json"))
const { chromium } = requireFromScratch("playwright-core")

const { parsePngChunks } = await import(path.join(repoRoot, "research/media-proof/verify/inspect.mjs"))

const samplesDir = path.join(scratch, "samples")
const wasmDir = path.join(scratch, "wasm-out")
const outDir = path.join(scratch, "out/real-chrome-wasm")
const rustBin = path.join(scratch, "blabbrr-heic-proof")
fs.mkdirSync(outDir, { recursive: true })

const pageHtml = `<!doctype html><html><body>
<script>
const worker = new Worker("/heic-rs-worker.mjs");
let nextId = 1;
const pending = new Map();
worker.onmessage = (e) => {
  const p = pending.get(e.data.id);
  if (p) { pending.delete(e.data.id); p.resolve(e.data); }
};
window.decodeViaWasm = async (url, mode) => {
  const buf = await (await fetch(url)).arrayBuffer();
  const id = nextId++;
  const res = await new Promise((resolve) => {
    pending.set(id, { resolve });
    worker.postMessage({ id, bytes: buf, mode }, [buf]);
  });
  let pngBytes = null;
  if (res.ok && res.pngBuf) {
    // Upload raw PNG directly via POST to avoid base64 overhead on 48 MP!
    const up = await fetch("/upload-tmp?name=" + encodeURIComponent(id + ".png"), {
      method: "POST",
      headers: { "Content-Type": "application/octet-stream" },
      body: res.pngBuf,
    }).then((r) => r.json());
    pngBytes = up.bytes;
    res.tmpPath = up.path;
    delete res.pngBuf;
  }
  return { ...res, pngBytes };
};
</script></body></html>`

const tmpDir = path.join(outDir, "_tmp")
fs.mkdirSync(tmpDir, { recursive: true })

const server = http.createServer((req, res) => {
  const url = new URL(req.url || "/", "http://127.0.0.1")
  if (req.method === "POST" && url.pathname === "/upload-tmp") {
    const chunks = []
    req.on("data", (c) => chunks.push(c))
    req.on("end", () => {
      const buf = Buffer.concat(chunks)
      const p = path.join(tmpDir, path.basename(url.searchParams.get("name") || "tmp.png"))
      fs.writeFileSync(p, buf)
      res.writeHead(200, { "Content-Type": "application/json" })
      res.end(JSON.stringify({ path: p, bytes: buf.length }))
    })
    return
  }
  if (url.pathname === "/" || url.pathname === "/page.html") {
    res.writeHead(200, { "Content-Type": "text/html; charset=utf-8" }); res.end(pageHtml); return
  }
  if (url.pathname === "/heic-rs-worker.mjs") {
    res.writeHead(200, { "Content-Type": "application/javascript; charset=utf-8" })
    res.end(fs.readFileSync(path.join(__dirname, "heic-rs-worker.mjs")))
    return
  }
  if (url.pathname.startsWith("/heic-wasm/")) {
    res.writeHead(200, { "Content-Type": "application/wasm" })
    res.end(fs.readFileSync(path.join(wasmDir, path.basename(url.pathname))))
    return
  }
  if (url.pathname.startsWith("/samples/")) {
    res.writeHead(200, { "Content-Type": "application/octet-stream" })
    res.end(fs.readFileSync(path.join(samplesDir, path.basename(url.pathname))))
    return
  }
  res.writeHead(404); res.end("not found")
})

await new Promise((r) => server.listen(0, "127.0.0.1", r))
const baseUrl = `http://127.0.0.1:${server.address().port}`

function psnrViaFfmpeg(refPng, gotPng) {
  const r = spawnSync("ffmpeg", ["-i", refPng, "-i", gotPng, "-lavfi", "psnr", "-f", "null", "-"], { encoding: "utf8" })
  const txt = `${r.stdout || ""}\n${r.stderr || ""}`
  const m = txt.match(/average:([0-9.]+|inf)/)
  return m ? (m[1] === "inf" ? 999 : parseFloat(m[1])) : null
}

const files = fs.readdirSync(samplesDir).filter((f) => /\.(heic|heif)$/i.test(f)).sort()
const browser = await chromium.launch({
  executablePath: "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
  args: ["--enable-precise-memory-info"],
})

try {
  const page = await browser.newPage()
  await page.goto(baseUrl)
  const results = []
  for (const file of files) {
    const samplePath = path.join(samplesDir, file)
    const inputBytes = fs.statSync(samplePath).size

    // Run optimized (<=2048px) and original-resolution (full 48 MP)
    for (const mode of ["optimized", "original"]) {
      const res = await page.evaluate(
        ({ u, m }) => window.decodeViaWasm(u, m),
        { u: `${baseUrl}/samples/${file}`, m: mode },
      )
      let metadataClean = null
      let disallowedChunks = []
      let psnrVsImageIo = null
      let psnrVsNativeHeicRs = null

      if (res.ok && res.tmpPath && fs.existsSync(res.tmpPath)) {
        const pngBuf = fs.readFileSync(res.tmpPath)
        const parsed = parsePngChunks(pngBuf)
        disallowedChunks = parsed.chunks
          .map((c) => c.type)
          .filter((t) => !["IHDR", "PLTE", "IDAT", "IEND", "tRNS"].includes(t))
        metadataClean = disallowedChunks.length === 0 && parsed.trailingBytes === 0

        if (mode === "optimized") {
          // Compare optimized PNG against Apple ImageIO optimized PNG (exact same 1536x2048!)
          const ioJson = JSON.parse(
            execFileSync(rustBin, ["decode-imageio", samplePath, "optimized", tmpDir], { encoding: "utf8" }).trim(),
          )
          const hrJson = JSON.parse(
            execFileSync(rustBin, ["decode-one", samplePath, "optimized", tmpDir], { encoding: "utf8" }).trim(),
          )
          if (ioJson.ok && ioJson.out_file) {
            psnrVsImageIo = psnrViaFfmpeg(ioJson.out_file, res.tmpPath)
            fs.rmSync(ioJson.out_file, { force: true })
          }
          if (hrJson.ok && hrJson.out_file) {
            psnrVsNativeHeicRs = psnrViaFfmpeg(hrJson.out_file, res.tmpPath)
            fs.rmSync(hrJson.out_file, { force: true })
          }
        }
        fs.rmSync(res.tmpPath, { force: true })
      }

      const row = {
        sample: file,
        inputBytes,
        mode,
        ok: res.ok,
        error: res.error ?? null,
        variant: res.variant ?? null,
        wasmInitMs: res.wasmInitMs ?? null,
        decodedDims: res.ok ? `${res.width}x${res.height}` : null,
        outputDims: res.ok ? `${res.outputWidth}x${res.outputHeight}` : null,
        bitDepth: res.bitDepth ?? null,
        hasGainMap: Boolean(res.hasGainMap),
        gainMapUrn: res.gainMapUrn ?? null,
        colorPath: res.colorPath ?? null,
        usedHdrSdrPrimaryOnly: Boolean(res.usedHdrSdrPrimaryOnly),
        decodeMs: res.decodeMs ?? null,
        totalMs: res.totalMs ?? null,
        wasmMemMiB: res.wasmMemBytes ? Number((res.wasmMemBytes / (1024 * 1024)).toFixed(2)) : null,
        pngBytes: res.pngBytes ?? null,
        metadataClean,
        disallowedChunks,
        psnrVsNativeHeicRs,
        psnrVsImageIo,
      }
      results.push(row)
      console.log(
        `[Chrome WASM ${row.ok ? "PASS" : "FAIL"}] ${file} (${mode.padEnd(9)}) ${row.decodedDims}->${row.outputDims} dec=${row.decodeMs}ms tot=${row.totalMs}ms mem=${row.wasmMemMiB}MiB clean=${row.metadataClean} vsHR=${psnrVsNativeHeicRs ?? "-"} vsIO=${psnrVsImageIo ?? "-"}`,
      )
    }
  }
  const outPath = path.join(outDir, "real-samples-chrome-wasm.json")
  fs.writeFileSync(outPath, JSON.stringify({ engine: "google-chrome-159-macos-arm64", results }, null, 2))
  console.log("Saved sanitized Chrome WASM real-sample report ->", outPath)
} finally {
  fs.rmSync(tmpDir, { recursive: true, force: true })
  await browser.close()
  server.close()
}
