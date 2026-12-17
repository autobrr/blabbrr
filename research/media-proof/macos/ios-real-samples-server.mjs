#!/usr/bin/env node
// Offline local HTTP server for testing the 3 anonymized real iPhone HEIC samples
// in Mobile Safari (iOS 27.0 Simulator):
//   1. /real-direct.html — Direct native HEIC decode (worker createImageBitmap + optimized WebP q85 via WASM + orig PNG)
//   2. /real-picker.html — Photo Library picker & Photos clipboard paste (records ONLY sanitized metadata-field presence!)
// Every uploaded temp output is immediately verified (Go x/image, ffprobe, PSNR vs ImageIO, metadata audit) and deleted!

import http from "node:http"
import fs from "node:fs"
import path from "node:path"
import os from "node:os"
import { execFileSync, spawnSync } from "node:child_process"
import { fileURLToPath } from "node:url"
import { createRequire } from "node:module"

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const repoRoot = path.resolve(__dirname, "../../..")
const scratch = process.env.BLABBRR_MACOS_SCRATCH || path.join(os.homedir(), ".cache/agent-scratch/blabbrr-uploads/macos")
const requireFromScratch = createRequire(path.join(scratch, "deps/package.json"))
const ts = requireFromScratch("typescript")

const { parseWebpChunks, parsePngChunks, probeWithFfprobe } = await import(
  path.join(repoRoot, "research/media-proof/verify/inspect.mjs")
)

const samplesDir = path.join(scratch, "samples")
const webpWasmDir = path.join(scratch, "deps/node_modules/@jsquash/webp/codec/enc")
const outDir = path.join(scratch, "out/real-ios-safari")
const tmpVerifyDir = path.join(outDir, "_tmp_verify")
const rustBin = path.join(scratch, "blabbrr-heic-proof")
fs.mkdirSync(tmpVerifyDir, { recursive: true })

const port = Number(process.env.BLABBRR_IOS_REAL_PORT || 18501)
const policyJs = ts.transpileModule(
  fs.readFileSync(path.join(repoRoot, "web/src/core/media/policy.ts"), "utf8"),
  { compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2023 } },
).outputText
const webpWorkerJs = fs.readFileSync(path.join(repoRoot, "research/media-proof/web/worker.mjs"), "utf8")

const sampleFiles = fs.readdirSync(samplesDir).filter((f) => /\.(heic|heif|jpe?g)$/i.test(f)).sort()

function psnrViaFfmpeg(refPng, gotPath) {
  const r = spawnSync("ffmpeg", ["-i", refPng, "-i", gotPath, "-lavfi", "psnr", "-f", "null", "-"], { encoding: "utf8" })
  const txt = `${r.stdout || ""}\n${r.stderr || ""}`
  const m = txt.match(/average:([0-9.]+|inf)/)
  return m ? (m[1] === "inf" ? 999 : parseFloat(m[1])) : null
}

function verifyAndDeleteOutput(sampleName, mode, ext, buf) {
  const tmpFile = path.join(tmpVerifyDir, `${sampleName}_${mode}.${ext}`)
  fs.writeFileSync(tmpFile, buf)
  try {
    const ff = probeWithFfprobe(tmpFile)
    // Verify with Go x/image/webp + image/png
    let goOk = false
    try {
      execFileSync("go", ["run", path.join(repoRoot, "research/media-proof/verify/go-decode-check.go"), tmpVerifyDir], { stdio: "pipe" })
      goOk = true
    } catch {}

    let chunks = []
    let formatOk = false
    let metaClean = false
    let syntheticSafariExifOnly = false
    if (ext === "webp") {
      const w = parseWebpChunks(buf)
      chunks = w ? w.chunks.map((c) => c.fourcc) : []
      formatOk = Boolean(w?.hasLossyVp8 && !w?.hasLosslessVp8l && ff?.codec_name === "webp")
      metaClean = Boolean(w && !w.hasExif && !w.hasXmp && !w.hasAnim && w.trailingBytes === 0)
    } else {
      const p = parsePngChunks(buf)
      chunks = p ? p.chunks.map((c) => c.type) : []
      formatOk = Boolean(p && ff?.codec_name === "png")
      metaClean = Boolean(p && p.unexpectedMetadataChunks.length === 0 && p.trailingBytes === 0)
      if (!metaClean && p && p.unexpectedMetadataChunks.length === 1 && p.unexpectedMetadataChunks[0] === "eXIf") {
        const exifChunk = p.rawChunks.find((c) => c.type === "eXIf")
        syntheticSafariExifOnly = Boolean(exifChunk && exifChunk.size === 68)
      }
    }

    // Compare PSNR against Apple ImageIO reference for optimized mode!
    let psnrVsImageIo = null
    if (mode === "optimized") {
      const ioJson = JSON.parse(
        execFileSync(rustBin, ["decode-imageio", path.join(samplesDir, sampleName), "optimized", tmpVerifyDir], { encoding: "utf8" }).trim(),
      )
      if (ioJson.ok && ioJson.out_file) {
        psnrVsImageIo = psnrViaFfmpeg(ioJson.out_file, tmpFile)
        fs.rmSync(ioJson.out_file, { force: true })
      }
    }

    return {
      bytes: buf.length,
      dims: ff ? `${ff.width}x${ff.height}` : null,
      codec: ff?.codec_name ?? null,
      goVerified: goOk,
      formatOk,
      metaClean,
      syntheticSafariExifOnly,
      chunks: [...new Set(chunks)],
      psnrVsImageIo,
    }
  } finally {
    fs.rmSync(tmpFile, { force: true })
  }
}

const directHtml = `<!doctype html><html><head><meta name="viewport" content="width=device-width,initial-scale=1"><title>iOS Real HEIC Direct Proof</title></head>
<body style="font-family:monospace;padding:12px;">
<h3>#140 Real iPhone HEIC Direct Proof (Mobile Safari)</h3>
<div id="status">Starting...</div>
<pre id="log" style="font-size:11px;white-space:pre-wrap;"></pre>
<script type="module">
const SAMPLES = ${JSON.stringify(sampleFiles)};
const worker = new Worker("/web/worker.mjs", { type: "module" });
const pending = new Map();
let nextId = 1;
worker.onmessage = (e) => { const p = pending.get(e.data.id); if (p) { pending.delete(e.data.id); p.resolve(e.data.result); } };
function runWebpWorker(bytes, policy) {
  const id = nextId++;
  const cp = bytes.slice();
  return new Promise((resolve) => {
    pending.set(id, { resolve });
    worker.postMessage({ type: "prepare", id, bytes: cp.buffer, policy }, [cp.buffer]);
  });
}

async function postJson(u, obj) {
  return fetch(u, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(obj) }).then((r) => r.json());
}

async function testSample(file, mode) {
  const t0 = performance.now();
  await postJson("/api/checkpoint", { event: "start", file, mode });
  let bm = null, canvas = null;
  try {
    const raw = new Uint8Array(await (await fetch("/samples/" + encodeURIComponent(file))).arrayBuffer());
    bm = await createImageBitmap(new Blob([raw], { type: "image/heic" }), { imageOrientation: "from-image", colorSpaceConversion: "default" });
    const w = bm.width, h = bm.height;
    let outW = w, outH = h;
    if (mode === "optimized" && Math.max(w, h) > 2048) {
      const s = 2048 / Math.max(w, h);
      outW = Math.max(1, Math.round(w * s));
      outH = Math.max(1, Math.round(h * s));
    }
    canvas = new OffscreenCanvas(outW, outH);
    const ctx = canvas.getContext("2d", { colorSpace: "srgb" });
    if (!ctx) return { file, mode, ok: false, error: "no 2d ctx", elapsedMs: Number((performance.now() - t0).toFixed(1)) };
    ctx.imageSmoothingEnabled = true;
    ctx.imageSmoothingQuality = "high";
    ctx.drawImage(bm, 0, 0, outW, outH);
    bm.close(); bm = null;

    // Non-blank check (center 4x4 variance/non-zero alpha only — never records image content)
    const cx = Math.floor(outW / 2), cy = Math.floor(outH / 2);
    const px = ctx.getImageData(cx, cy, 4, 4).data;
    let nonZero = false;
    for (let i = 0; i < px.length; i += 4) { if (px[i + 3] > 0 && (px[i] + px[i+1] + px[i+2]) > 0) nonZero = true; }

    if (mode === "optimized") {
      // Encode lossy WebP via worker (triggers CoreGraphics PNG fallback -> @jsquash/webp SIMD WASM!)
      const tmpPng = new Uint8Array(await (await canvas.convertToBlob({ type: "image/png" })).arrayBuffer());
      const wr = await runWebpWorker(tmpPng, { mode: "optimized", format: "webp", quality: 85, maxEdge: 2048 });
      if (!wr.ok) return { file, mode, ok: false, code: wr.code, error: wr.message, elapsedMs: Number((performance.now() - t0).toFixed(1)) };
      const ver = await fetch("/api/verify-output?sample=" + encodeURIComponent(file) + "&mode=" + mode + "&ext=webp", {
        method: "POST", headers: { "Content-Type": "application/octet-stream" }, body: wr.bytes,
      }).then((r) => r.json());
      return {
        file, mode, ok: wr.ok && nonZero, decodedDims: w + "x" + h, outputDims: outW + "x" + outH, nonBlank: nonZero,
        encoder: wr.encoder, caughtSilentFallback: Boolean(wr.caughtSilentFallback),
        elapsedMs: Number((performance.now() - t0).toFixed(1)),
        verified: ver,
      };
    } else {
      const pngBlob = await canvas.convertToBlob({ type: "image/png" });
      const pngBytes = new Uint8Array(await pngBlob.arrayBuffer());
      const over25MiB = pngBytes.byteLength > 25 * 1024 * 1024;
      let ver = null;
      if (!over25MiB) {
        ver = await fetch("/api/verify-output?sample=" + encodeURIComponent(file) + "&mode=" + mode + "&ext=png", {
          method: "POST", headers: { "Content-Type": "application/octet-stream" }, body: pngBytes,
        }).then((r) => r.json());
      }
      return {
        file, mode, ok: pngBytes.byteLength > 0 && nonZero, decodedDims: w + "x" + h, outputDims: outW + "x" + outH, nonBlank: nonZero,
        outBytes: pngBytes.byteLength, over25MiB,
        elapsedMs: Number((performance.now() - t0).toFixed(1)),
        verified: ver,
      };
    }
  } catch (err) {
    return { file, mode, ok: false, error: String(err), elapsedMs: Number((performance.now() - t0).toFixed(1)) };
  } finally {
    if (bm) bm.close();
    if (canvas) { canvas.width = 0; canvas.height = 0; }
  }
}

async function run() {
  const results = [];
  for (const f of SAMPLES) {
    document.getElementById("status").textContent = "Testing " + f + " (optimized)...";
    const r1 = await testSample(f, "optimized");
    results.push(r1);
    document.getElementById("log").textContent += JSON.stringify(r1) + "\\n";
    await postJson("/api/checkpoint", { event: "done", row: r1 });
  }
  for (const f of SAMPLES) {
    document.getElementById("status").textContent = "Testing " + f + " (original)...";
    const r2 = await testSample(f, "original");
    results.push(r2);
    document.getElementById("log").textContent += JSON.stringify(r2) + "\\n";
    await postJson("/api/checkpoint", { event: "done", row: r2 });
  }
  await postJson("/api/report", { suite: "real-direct", ua: navigator.userAgent, results });
  document.getElementById("status").textContent = "DONE (" + results.length + " checks)";
}
run().catch(async (e) => {
  document.getElementById("status").textContent = "ERROR: " + e;
  await postJson("/api/checkpoint", { event: "error", error: String(e) });
});
</script></body></html>`

const pickerHtml = `<!doctype html><html><head><meta name="viewport" content="width=device-width,initial-scale=1"><title>iOS Real Picker & Clipboard</title></head>
<body style="font-family:system-ui,monospace;padding:16px;">
<h3>#140 Real iPhone Picker & Clipboard (Sanitized)</h3>
<div id="status">Ready</div>
<div style="margin:14px 0;">
  <input id="photo-input" type="file" accept="image/*" multiple style="font-size:18px;" />
</div>
<div style="margin:14px 0;">
  <textarea id="paste-box" placeholder="Tap here and Paste" style="width:100%;height:70px;font-size:16px;border:2px solid #888;"></textarea>
</div>
<pre id="log" style="font-size:11px;white-space:pre-wrap;"></pre>
<script>
// Strictly sanitized inspection: records ONLY format, dims, orientation tag, and boolean metadata-field presence.
// NEVER records original filename, timestamps, GPS coordinates, or any personal metadata values.
function inspectSanitized(bytes, fileType) {
  let container = "unknown";
  if (bytes.length >= 3 && bytes[0] === 0xff && bytes[1] === 0xd8 && bytes[2] === 0xff) container = "jpeg";
  else if (bytes.length >= 8 && bytes[0] === 0x89 && bytes[1] === 0x50 && bytes[2] === 0x4e && bytes[3] === 0x47) container = "png";
  else if (bytes.length >= 12 && String.fromCharCode(...bytes.slice(4, 8)) === "ftyp") container = "isobmff:" + String.fromCharCode(...bytes.slice(8, 12));

  const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
  let dims = null, jpegOrientation = null, hasExif = false, hasGpsIfd = false, hasXmp = false, hasIptc = false, hasIcc = false, hasMpfGainMap = false, hasMakerApple = false;

  if (container === "jpeg") {
    let off = 2;
    while (off + 4 <= bytes.length) {
      if (bytes[off] !== 0xff) break;
      let m = bytes[off + 1];
      while (m === 0xff && off + 2 < bytes.length) { off++; m = bytes[off + 1]; }
      if (m === 0xd9 || m === 0xda) break;
      const len = view.getUint16(off + 2, false);
      if (len < 2 || off + 2 + len > bytes.length) break;
      const seg = bytes.subarray(off + 4, off + 2 + len);
      const hdr = String.fromCharCode(...seg.subarray(0, Math.min(32, seg.length)));
      if (m === 0xe1 && hdr.startsWith("Exif\\0\\0")) {
        hasExif = true;
        const tiff = off + 10;
        if (tiff + 8 < bytes.length) {
          const le = bytes[tiff] === 0x49 && bytes[tiff + 1] === 0x49;
          const ifdOff = view.getUint32(tiff + 4, le);
          const p = tiff + ifdOff;
          if (p + 2 < bytes.length) {
            const cnt = view.getUint16(p, le);
            for (let k = 0; k < cnt && p + 2 + (k + 1) * 12 <= bytes.length; k++) {
              const e = p + 2 + k * 12;
              const tag = view.getUint16(e, le);
              if (tag === 0x0112) jpegOrientation = view.getUint16(e + 8, le);
              if (tag === 0x8825) hasGpsIfd = true;
            }
          }
        }
        // Check MakerNote presence inside Exif segment without reading values
        let s = "";
        for (let i = 0; i < seg.length; i += 4096) s += String.fromCharCode(...seg.subarray(i, Math.min(seg.length, i + 4096)));
        if (s.includes("Apple iOS")) hasMakerApple = true;
      } else if (m === 0xe1 && hdr.startsWith("http://ns.adobe.com/xap/")) {
        hasXmp = true;
        let s = "";
        for (let i = 0; i < seg.length; i += 4096) s += String.fromCharCode(...seg.subarray(i, Math.min(seg.length, i + 4096)));
        if (s.includes("hdrgm") || s.includes("HDRGainMap")) hasMpfGainMap = true;
      } else if (m === 0xe2 && hdr.startsWith("ICC_PROFILE")) {
        hasIcc = true;
      } else if (m === 0xe2 && hdr.startsWith("MPF\\0")) {
        hasMpfGainMap = true;
      } else if (m === 0xed) {
        hasIptc = true;
      }
      if ((m >= 0xc0 && m <= 0xc3) || (m >= 0xc5 && m <= 0xc7) || (m >= 0xc9 && m <= 0xcb)) {
        dims = { width: view.getUint16(off + 7, false), height: view.getUint16(off + 5, false) };
      }
      off += 2 + len;
    }
  }
  return {
    fileType,
    sizeBytes: bytes.byteLength,
    container,
    dims,
    jpegOrientation,
    metadataPresent: { hasExif, hasGpsIfd, hasXmp, hasIptc, hasIcc, hasMakerApple, hasMpfGainMap },
  };
}

async function handle(source, files) {
  const recs = [];
  for (const f of Array.from(files)) {
    const bytes = new Uint8Array(await f.arrayBuffer());
    const ext = (f.name.split(".").pop() || "").toLowerCase();
    recs.push({ source, ext, ...inspectSanitized(bytes, f.type) });
  }
  await fetch("/api/picker-event", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ source, count: recs.length, records: recs }),
  });
  document.getElementById("status").textContent = "Recorded " + recs.length + " from " + source;
  document.getElementById("log").textContent += JSON.stringify(recs) + "\\n";
}

document.getElementById("photo-input").addEventListener("change", (e) => handle("real-photo-picker", e.target.files));
document.getElementById("paste-box").addEventListener("paste", (e) => {
  const files = Array.from(e.clipboardData?.files || []);
  if (files.length > 0) handle("real-clipboard-paste", files);
});
</script></body></html>`

function readBody(req) {
  return new Promise((resolve, reject) => {
    const chunks = []
    req.on("data", (c) => chunks.push(c))
    req.on("end", () => resolve(Buffer.concat(chunks)))
    req.on("error", reject)
  })
}

const server = http.createServer(async (req, res) => {
  try {
    const url = new URL(req.url || "/", `http://127.0.0.1:${port}`)
    if (req.method === "POST" && url.pathname === "/api/checkpoint") {
      const body = (await readBody(req)).toString("utf8")
      fs.appendFileSync(path.join(outDir, "checkpoints.ndjson"), body + "\n")
      const p = JSON.parse(body)
      console.log("[real-checkpoint]", p.event, p.file || p.row?.file || "", p.mode || p.row?.mode || "")
      res.writeHead(200, { "Content-Type": "application/json" }); res.end('{"ok":true}'); return
    }
    if (req.method === "POST" && url.pathname === "/api/verify-output") {
      const sample = path.basename(url.searchParams.get("sample") || "real_sample_01.heic")
      const mode = url.searchParams.get("mode") || "optimized"
      const ext = url.searchParams.get("ext") || "webp"
      const buf = await readBody(req)
      const ver = verifyAndDeleteOutput(sample, mode, ext, buf)
      res.writeHead(200, { "Content-Type": "application/json" }); res.end(JSON.stringify(ver)); return
    }
    if (req.method === "POST" && url.pathname === "/api/report") {
      const body = (await readBody(req)).toString("utf8")
      const p = JSON.parse(body)
      fs.writeFileSync(path.join(outDir, `${p.suite}-report.json`), JSON.stringify(p, null, 2))
      console.log("[REAL REPORT COMPLETE]", p.suite)
      res.writeHead(200, { "Content-Type": "application/json" }); res.end('{"ok":true}'); return
    }
    if (req.method === "POST" && url.pathname === "/api/picker-event") {
      const body = (await readBody(req)).toString("utf8")
      fs.appendFileSync(path.join(outDir, "real-picker-events.ndjson"), body + "\n")
      console.log("[REAL PICKER]", body)
      res.writeHead(200, { "Content-Type": "application/json" }); res.end('{"ok":true}'); return
    }
    if (url.pathname === "/real-direct.html") {
      res.writeHead(200, { "Content-Type": "text/html; charset=utf-8" }); res.end(directHtml); return
    }
    if (url.pathname === "/real-picker.html") {
      res.writeHead(200, { "Content-Type": "text/html; charset=utf-8" }); res.end(pickerHtml); return
    }
    if (url.pathname === "/web/worker.mjs") {
      res.writeHead(200, { "Content-Type": "application/javascript; charset=utf-8" }); res.end(webpWorkerJs); return
    }
    if (url.pathname === "/core/media/policy.js") {
      res.writeHead(200, { "Content-Type": "application/javascript; charset=utf-8" }); res.end(policyJs); return
    }
    if (url.pathname.startsWith("/wasm/")) {
      const f = path.join(webpWasmDir, path.basename(url.pathname))
      const mime = f.endsWith(".wasm") ? "application/wasm" : "application/javascript; charset=utf-8"
      res.writeHead(200, { "Content-Type": mime }); res.end(fs.readFileSync(f)); return
    }
    if (url.pathname.startsWith("/samples/")) {
      const f = path.join(samplesDir, path.basename(decodeURIComponent(url.pathname)))
      res.writeHead(200, { "Content-Type": "image/heic" }); res.end(fs.readFileSync(f)); return
    }
    res.writeHead(404); res.end("not found")
  } catch (err) {
    console.error("Server error:", err)
    res.writeHead(500); res.end(String(err))
  }
})

server.listen(port, "127.0.0.1", () => {
  console.log(`Real-sample iOS Safari proof server listening on http://127.0.0.1:${port}`)
})
