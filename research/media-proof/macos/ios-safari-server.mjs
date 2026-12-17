#!/usr/bin/env node
// Offline local HTTP server for driving real Mobile Safari in the iOS Simulator
// (and optionally macOS Safari) across #139 WebP, #140 HEIC native + WASM,
// 12/24/48 MP Display P3 memory/JetSam stress, and interactive photo picker & clipboard inspection.

import http from "node:http"
import fs from "node:fs"
import path from "node:path"
import os from "node:os"
import { fileURLToPath } from "node:url"
import { createRequire } from "node:module"

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const repoRoot = path.resolve(__dirname, "../../..")
const scratch = process.env.BLABBRR_MACOS_SCRATCH || path.join(os.homedir(), ".cache/agent-scratch/blabbrr-uploads/macos")
const requireFromScratch = createRequire(path.join(scratch, "deps/package.json"))
const ts = requireFromScratch("typescript")

const webpFixtureDir = path.join(scratch, "webp-fixtures")
const heicFixtureDir = path.join(scratch, "heic-fixtures")
const webpWasmDir = path.join(scratch, "deps/node_modules/@jsquash/webp/codec/enc")
const heicWasmDir = path.join(scratch, "wasm-out")
const outRoot = path.join(scratch, "out/ios-safari")
fs.mkdirSync(outRoot, { recursive: true })

const port = Number(process.env.BLABBRR_IOS_PORT || 18499)

function transpileTs(tsPath) {
  const source = fs.readFileSync(tsPath, "utf8")
  return ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2023 },
  }).outputText
}

const policyJs = transpileTs(path.join(repoRoot, "web/src/core/media/policy.ts"))
const webpWorkerJs = fs.readFileSync(path.join(repoRoot, "research/media-proof/web/worker.mjs"), "utf8")
const heicWasmWorkerJs = fs.readFileSync(path.join(__dirname, "heic-rs-worker.mjs"), "utf8")

// Shared helper script injected into all Safari proof pages
const commonClientJs = `
async function postJson(endpoint, obj) {
  await fetch(endpoint, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(obj),
  });
}

async function uploadOutput(suite, name, ext, bytes) {
  const resp = await fetch("/api/upload-output?suite=" + encodeURIComponent(suite) + "&name=" + encodeURIComponent(name) + "&ext=" + encodeURIComponent(ext), {
    method: "POST",
    headers: { "Content-Type": "application/octet-stream" },
    body: bytes,
  });
  return resp.json();
}

function logLine(text) {
  const el = document.getElementById("log");
  if (el) {
    el.textContent += text + "\\n";
    el.scrollTop = el.scrollHeight;
  }
}

function setStatus(text) {
  const el = document.getElementById("status");
  if (el) el.textContent = text;
}

// Inspect raw File/Uint8Array BEFORE any processing (magic bytes, EXIF/GPS/XMP/IPTC/ICC/gainmap/dims)
function inspectRawBytes(bytes, fileName, fileType) {
  const hex = Array.from(bytes.slice(0, 24)).map((b) => b.toString(16).padStart(2, "0")).join(" ");
  let container = "unknown";
  if (bytes.length >= 3 && bytes[0] === 0xff && bytes[1] === 0xd8 && bytes[2] === 0xff) container = "jpeg";
  else if (bytes.length >= 8 && bytes[0] === 0x89 && bytes[1] === 0x50 && bytes[2] === 0x4e && bytes[3] === 0x47) container = "png";
  else if (bytes.length >= 12 && String.fromCharCode(...bytes.slice(4, 8)) === "ftyp") {
    const major = String.fromCharCode(...bytes.slice(8, 12));
    container = "isobmff:" + major;
  } else if (bytes.length >= 12 && String.fromCharCode(...bytes.slice(0, 4)) === "RIFF" && String.fromCharCode(...bytes.slice(8, 12)) === "WEBP") {
    container = "webp";
  }

  // Scan first 512 KiB for metadata signatures (presence ONLY — never record personal values!)
  const scanLen = Math.min(bytes.length, 512 * 1024);
  let latin1 = "";
  for (let i = 0; i < scanLen; i += 8192) {
    latin1 += String.fromCharCode(...bytes.subarray(i, Math.min(scanLen, i + 8192)));
  }

  let dims = null;
  let jpegOrientation = null;
  const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
  if (container === "jpeg") {
    let off = 2;
    while (off + 4 <= bytes.length) {
      if (bytes[off] !== 0xff) break;
      let m = bytes[off + 1];
      while (m === 0xff && off + 2 < bytes.length) { off++; m = bytes[off + 1]; }
      if (m === 0xd9 || m === 0xda) break;
      const len = view.getUint16(off + 2, false);
      if (len < 2 || off + 2 + len > bytes.length) break;
      if (m === 0xe1 && len > 16 && String.fromCharCode(...bytes.slice(off + 4, off + 8)) === "Exif") {
        // Parse TIFF IFD0 orientation tag 0x0112 if present
        const tiff = off + 10;
        if (tiff + 8 < bytes.length) {
          const le = bytes[tiff] === 0x49 && bytes[tiff + 1] === 0x49;
          const ifdOff = view.getUint32(tiff + 4, le);
          const p = tiff + ifdOff;
          if (p + 2 < bytes.length) {
            const cnt = view.getUint16(p, le);
            for (let k = 0; k < cnt && p + 2 + (k + 1) * 12 <= bytes.length; k++) {
              const e = p + 2 + k * 12;
              if (view.getUint16(e, le) === 0x0112) {
                jpegOrientation = view.getUint16(e + 8, le);
              }
            }
          }
        }
      }
      if ((m >= 0xc0 && m <= 0xc3) || (m >= 0xc5 && m <= 0xc7) || (m >= 0xc9 && m <= 0xcb)) {
        dims = { width: view.getUint16(off + 7, false), height: view.getUint16(off + 5, false) };
      }
      off += 2 + len;
    }
  } else if (container === "png" && bytes.length >= 24) {
    dims = { width: view.getUint32(16, false), height: view.getUint32(20, false) };
  }

  return {
    fileName,
    fileType,
    sizeBytes: bytes.byteLength,
    magicHex: hex,
    container,
    dims,
    jpegOrientation,
    markersPresent: {
      hasExif: latin1.includes("Exif\\0\\0") || latin1.includes("Exif"),
      hasXmp: latin1.includes("http://ns.adobe.com/xap/") || latin1.includes("x:xmpmeta"),
      hasIptc: latin1.includes("Photoshop 3.0") || latin1.includes("8BIM"),
      hasIccProfile: latin1.includes("ICC_PROFILE") || latin1.includes("Display P3") || latin1.includes("acsp"),
      hasDisplayP3Text: latin1.includes("Display P3"),
      hasHdrGainMap: latin1.includes("hdrgm:") || latin1.includes("hdrgainmap") || latin1.includes("tmap"),
      hasSynthGpsMarker: latin1.includes("SYNTH_GPS") || latin1.includes("37.3349") || latin1.includes("GPSLatitude"),
      hasSynthCamMake: latin1.includes("SYNTH_CAM_MAKE_BLABBRR") || latin1.includes("SECRET_MAKER_NOTE"),
    },
  };
}
`

const suiteWebpHtml = `<!doctype html><html><head><meta name="viewport" content="width=device-width,initial-scale=1"><title>iOS WebP Proof (#139)</title></head>
<body style="font-family:monospace;padding:12px;">
<h3>#139 Mobile Safari WebP Proof</h3>
<div id="status">Starting...</div>
<textarea id="draft" style="width:100%;height:48px;">unsent-ios-draft-must-survive</textarea>
<pre id="log" style="font-size:11px;white-space:pre-wrap;"></pre>
<script>${commonClientJs}</script>
<script type="module">
const SUITE = "ios-webp";
const worker = new Worker("/web/worker.mjs", { type: "module" });
const pending = new Map();
let nextId = 1;
worker.onmessage = (e) => {
  const { id, result } = e.data;
  const p = pending.get(id);
  if (p) { pending.delete(id); p.resolve(result); }
};
function runWorker(bytes, policy, opts = {}) {
  const id = nextId++;
  const copy = bytes.slice();
  return new Promise((resolve, reject) => {
    pending.set(id, { resolve, reject });
    worker.postMessage({ type: "prepare", id, bytes: copy.buffer, policy, ...opts }, [copy.buffer]);
  });
}

async function probeCoreGraphicsWebp() {
  // Test BOTH OffscreenCanvas.convertToBlob and HTMLCanvasElement.toBlob directly
  const oc = new OffscreenCanvas(64, 64);
  const octx = oc.getContext("2d", { colorSpace: "srgb" });
  octx.fillStyle = "#e03030"; octx.fillRect(0, 0, 64, 64);
  let ocType = null, ocMagic = null, ocBytes = 0, ocErr = null;
  try {
    const b = await oc.convertToBlob({ type: "image/webp", quality: 0.85 });
    const u8 = new Uint8Array(await b.arrayBuffer());
    ocType = b.type; ocBytes = u8.length;
    ocMagic = Array.from(u8.slice(0, 12)).map((x) => x.toString(16).padStart(2, "0")).join(" ");
  } catch (e) { ocErr = String(e); }
  oc.width = 0; oc.height = 0;

  const hc = document.createElement("canvas");
  hc.width = 64; hc.height = 64;
  const hctx = hc.getContext("2d");
  hctx.fillStyle = "#e03030"; hctx.fillRect(0, 0, 64, 64);
  let hcType = null, hcMagic = null, hcBytes = 0, hcErr = null;
  try {
    const b = await new Promise((res) => hc.toBlob(res, "image/webp", 0.85));
    if (b) {
      const u8 = new Uint8Array(await b.arrayBuffer());
      hcType = b.type; hcBytes = u8.length;
      hcMagic = Array.from(u8.slice(0, 12)).map((x) => x.toString(16).padStart(2, "0")).join(" ");
    } else { hcErr = "toBlob returned null"; }
  } catch (e) { hcErr = String(e); }
  hc.width = 0; hc.height = 0;

  return {
    userAgent: navigator.userAgent,
    offscreenCanvas: { type: ocType, bytes: ocBytes, magic: ocMagic, err: ocErr },
    htmlCanvas: { type: hcType, bytes: hcBytes, magic: hcMagic, err: hcErr },
  };
}

const optPolicy = { mode: "optimized", format: "webp", quality: 85, maxEdge: 2048 };
const origPngPolicy = { mode: "original-resolution", format: "png", quality: 100, maxEdge: 0 };

const cases = [
  ...Array.from({ length: 8 }, (_, i) => ({ fixture: "orient-" + (i + 1) + ".jpg", name: "orient-" + (i + 1) + "-webp", policy: optPolicy })),
  { fixture: "orient-6.jpg", name: "orient-6-png", policy: origPngPolicy },
  { fixture: "home-front-door-2026-11-15-oslo.jpg", name: "small-webp", policy: optPolicy },
  { fixture: "home-front-door-2026-11-15-oslo.jpg", name: "small-png", policy: origPngPolicy },
  { fixture: "p3-wide.jpg", name: "p3-jpg-webp", policy: optPolicy },
  { fixture: "p3-wide.jpg", name: "p3-jpg-png", policy: origPngPolicy },
  { fixture: "p3-wide.png", name: "p3-png-webp", policy: optPolicy },
  { fixture: "alpha-edges.png", name: "alpha-webp", policy: optPolicy },
  { fixture: "alpha-edges.png", name: "alpha-png", policy: origPngPolicy },
  { fixture: "screenshot-text.png", name: "screenshot-q50", policy: { ...optPolicy, quality: 50 } },
  { fixture: "screenshot-text.png", name: "screenshot-q70", policy: { ...optPolicy, quality: 70 } },
  { fixture: "screenshot-text.png", name: "screenshot-q85", policy: { ...optPolicy, quality: 85 } },
  { fixture: "screenshot-text.png", name: "screenshot-q95", policy: { ...optPolicy, quality: 95 } },
  { fixture: "screenshot-text.png", name: "screenshot-png", policy: origPngPolicy },
  { fixture: "hdr-ultrahdr.jpg", name: "hdr-ultrahdr-webp", policy: optPolicy },
  { fixture: "hdr-ultrahdr.jpg", name: "hdr-ultrahdr-png", policy: origPngPolicy },
  { fixture: "hdr-pq-cicp.png", name: "hdr-pq-cicp-refusal", policy: optPolicy },
  { fixture: "anim-gif.gif", name: "anim-gif-refusal", policy: optPolicy },
  { fixture: "static-gif.gif", name: "static-gif-control", policy: optPolicy },
  { fixture: "anim-apng.png", name: "anim-apng-refusal", policy: optPolicy },
  { fixture: "static-png-control.png", name: "static-png-control", policy: optPolicy },
  { fixture: "anim-webp.webp", name: "anim-webp-refusal", policy: optPolicy },
  { fixture: "static-webp-control.webp", name: "static-webp-control", policy: optPolicy },
  { fixture: "corrupt-truncated.jpg", name: "corrupt-truncated-refusal", policy: optPolicy },
  { fixture: "corrupt-empty.jpg", name: "corrupt-empty-refusal", policy: optPolicy },
  { fixture: "mislabeled-html.jpg", name: "mislabeled-html-refusal", policy: optPolicy },
  { fixture: "mislabeled-png-as-jpg.jpg", name: "mislabeled-png-as-jpg", policy: optPolicy },
  { fixture: "oversized-dims.png", name: "oversized-dims-refusal", policy: optPolicy },
];

async function run() {
  const probe = await probeCoreGraphicsWebp();
  logLine("Probe: " + JSON.stringify(probe));
  await postJson("/api/checkpoint", { suite: SUITE, event: "probe", probe });

  const results = [];
  for (let i = 0; i < cases.length; i++) {
    const c = cases[i];
    setStatus("Running " + (i + 1) + "/" + cases.length + ": " + c.name);
    const bytes = new Uint8Array(await (await fetch("/webp-fixtures/" + encodeURIComponent(c.fixture))).arrayBuffer());
    let maxRafGapMs = 0, lastRaf = performance.now(), running = true;
    const tick = (now) => { const g = now - lastRaf; if (g > maxRafGapMs) maxRafGapMs = g; lastRaf = now; if (running) requestAnimationFrame(tick); };
    requestAnimationFrame(tick);
    const res = await runWorker(bytes, c.policy);
    running = false;

    let uploaded = null;
    if (res.ok && res.bytes) {
      uploaded = await uploadOutput(SUITE, c.name, res.extension, res.bytes);
    }
    const row = {
      name: c.name,
      fixture: c.fixture,
      ok: res.ok,
      code: res.code ?? null,
      message: res.message ?? null,
      offerOriginal: Boolean(res.offerOriginal),
      width: res.width ?? null,
      height: res.height ?? null,
      outputBytes: res.bytes ? res.bytes.byteLength : null,
      mime: res.mime ?? null,
      filename: res.filename ?? null,
      encoder: res.encoder ?? null,
      caughtSilentFallback: Boolean(res.caughtSilentFallback),
      hdrDowngraded: Boolean(res.hdrDowngraded),
      elapsedMs: res.elapsedMs ?? null,
      maxRafGapMs: Number(maxRafGapMs.toFixed(1)),
      uploadedFile: uploaded?.file ?? null,
    };
    results.push(row);
    logLine((row.ok ? "OK  " : "REF ") + c.name + " " + (row.ok ? (row.width + "x" + row.height + " " + row.outputBytes + "B " + row.encoder + " fb=" + row.caughtSilentFallback + " " + row.elapsedMs + "ms") : row.code));
  }

  // Batch + cancellation test
  const b1 = new Uint8Array(await (await fetch("/webp-fixtures/screenshot-text.png")).arrayBuffer());
  const b2 = new Uint8Array(await (await fetch("/webp-fixtures/photo-12mp.jpg")).arrayBuffer());
  const b3 = new Uint8Array(await (await fetch("/webp-fixtures/home-front-door-2026-11-15-oslo.jpg")).arrayBuffer());
  const ids = [nextId++, nextId++, nextId++];
  const proms = [b1, b2, b3].map((buf, idx) => new Promise((resolve) => {
    pending.set(ids[idx], { resolve });
    const cp = buf.slice();
    worker.postMessage({ type: "prepare", id: ids[idx], bytes: cp.buffer, policy: optPolicy }, [cp.buffer]);
  }));
  worker.postMessage({ type: "cancel", id: ids[1] });
  worker.postMessage({ type: "cancel", id: ids[2] });
  const batchRes = (await Promise.all(proms)).map((r) => ({ ok: r.ok, code: r.code ?? null, outBytes: r.bytes?.byteLength ?? null, elapsedMs: r.elapsedMs }));
  const draftIntact = document.getElementById("draft").value === "unsent-ios-draft-must-survive";

  await postJson("/api/report", { suite: SUITE, probe, draftIntact, batchRes, results });
  setStatus("DONE (" + results.length + " cases)");
  logLine("DONE! draftIntact=" + draftIntact);
}
run().catch(async (e) => {
  setStatus("ERROR: " + e);
  await postJson("/api/checkpoint", { suite: SUITE, event: "error", error: String(e) });
});
</script></body></html>`

const suiteHeicNativeHtml = `<!doctype html><html><head><meta name="viewport" content="width=device-width,initial-scale=1"><title>iOS HEIC Native + WASM Proof (#140)</title></head>
<body style="font-family:monospace;padding:12px;">
<h3>#140 Mobile Safari Native HEIC + heic-rs WASM Proof</h3>
<div id="status">Starting...</div>
<pre id="log" style="font-size:11px;white-space:pre-wrap;"></pre>
<script>${commonClientJs}</script>
<script type="module">
const SUITE = "ios-heic";

async function decodeNativeHeic(bytes, mode = "original", maxEdge = 2048) {
  const t0 = performance.now();
  const blob = new Blob([bytes], { type: "image/heic" });
  let method = "createImageBitmap";
  let bm = null;
  let canvas = null;
  try {
    try {
      bm = await createImageBitmap(blob, { imageOrientation: "from-image", colorSpaceConversion: "default" });
    } catch (e1) {
      method = "img-element";
      const u = URL.createObjectURL(blob);
      try {
        bm = await new Promise((resolve, reject) => {
          const im = new Image();
          im.onload = () => resolve(im);
          im.onerror = () => reject(new Error("img decode failed (after createImageBitmap: " + e1 + ")"));
          im.src = u;
        });
      } finally {
        URL.revokeObjectURL(u);
      }
    }
    const w = bm.width || bm.naturalWidth;
    const h = bm.height || bm.naturalHeight;
    let outW = w, outH = h;
    if (mode === "optimized" && Math.max(w, h) > maxEdge) {
      const s = maxEdge / Math.max(w, h);
      outW = Math.max(1, Math.round(w * s));
      outH = Math.max(1, Math.round(h * s));
    }
    canvas = new OffscreenCanvas(outW, outH);
    const ctx = canvas.getContext("2d", { colorSpace: "srgb" });
    ctx.imageSmoothingEnabled = true;
    ctx.imageSmoothingQuality = "high";
    ctx.drawImage(bm, 0, 0, outW, outH);
    if (bm.close) bm.close();
    bm = null;
    const pngBlob = await canvas.convertToBlob({ type: "image/png" });
    const pngBytes = new Uint8Array(await pngBlob.arrayBuffer());
    return { ok: true, method, width: w, height: h, outputWidth: outW, outputHeight: outH, elapsedMs: Number((performance.now() - t0).toFixed(2)), pngBytes };
  } catch (err) {
    return { ok: false, method, error: String(err), elapsedMs: Number((performance.now() - t0).toFixed(2)) };
  } finally {
    if (bm && bm.close) bm.close();
    if (canvas) { canvas.width = 0; canvas.height = 0; }
  }
}

// Also test createImageBitmap(heic) inside a Web Worker on iOS Safari!
async function probeWorkerNativeHeic(bytes) {
  const code = \`
    self.onmessage = async (e) => {
      try {
        const bm = await createImageBitmap(new Blob([e.data], { type: "image/heic" }), { imageOrientation: "from-image" });
        const res = { ok: true, width: bm.width, height: bm.height };
        bm.close();
        self.postMessage(res);
      } catch (err) {
        self.postMessage({ ok: false, error: String(err) });
      }
    };
  \`;
  const w = new Worker(URL.createObjectURL(new Blob([code], { type: "application/javascript" })));
  return new Promise((resolve) => {
    w.onmessage = (e) => { w.terminate(); resolve(e.data); };
    w.onerror = (err) => { w.terminate(); resolve({ ok: false, error: err.message }); };
    const cp = bytes.slice();
    w.postMessage(cp.buffer, [cp.buffer]);
  });
}

const nativeFixtures = [
  "sdr_srgb_tiled_2048x1536.heic",
  "orient_rot0.heic", "orient_rot90.heic", "orient_rot180.heic", "orient_rot270.heic",
  "orient_fliph.heic", "orient_flipv.heic", "orient_rot90_fliph.heic", "orient_rot270_fliph.heic",
  "orient_rot90_with_exif.heic",
  "crop_clap.heic", "crop_clap_rot90.heic",
  "p3_icc_tiled.heic", "metadata_loaded.heic",
  "hdr_apple_gainmap_tmap.heic", "hdr_sdr_primary_gainmap.heic",
  "hdr_10bit_pq_bt2020.heic", "hdr_10bit_hlg_bt2020.heic",
  "alpha_semitransparent.heic",
];

// Also test our hardened heic-rs WASM inside WebKit/Mobile Safari Worker!
const wasmFixtures = [
  { file: "orient_rot0.heic", mode: "original" },
  { file: "orient_fliph.heic", mode: "original" },
  { file: "orient_rot90_fliph.heic", mode: "original" },
  { file: "crop_clap.heic", mode: "original" },
  { file: "crop_clap_rot90.heic", mode: "original" },
  { file: "p3_icc_tiled.heic", mode: "original" },
  { file: "hdr_apple_gainmap_tmap.heic", mode: "original" },
  { file: "hdr_10bit_pq_bt2020.heic", mode: "original" },
  { file: "alpha_semitransparent.heic", mode: "original" },
  { file: "photo_12mp_4032x3024.heic", mode: "optimized" },
  { file: "sequence_animated.heic", mode: "original" },
  { file: "oversized_ispe_bomb.heic", mode: "original" },
  { file: "oversized_grid_tile_bomb.heic", mode: "original" },
  { file: "malformed_bad_clap.heic", mode: "original" },
];

async function run() {
  const sampleBytes = new Uint8Array(await (await fetch("/heic-fixtures/orient_rot0.heic")).arrayBuffer());
  const workerNativeProbe = await probeWorkerNativeHeic(sampleBytes);
  logLine("Worker createImageBitmap(HEIC): " + JSON.stringify(workerNativeProbe));
  await postJson("/api/checkpoint", { suite: SUITE, event: "worker-native-probe", workerNativeProbe, ua: navigator.userAgent });

  const nativeResults = [];
  for (let i = 0; i < nativeFixtures.length; i++) {
    const f = nativeFixtures[i];
    setStatus("Native HEIC " + (i + 1) + "/" + nativeFixtures.length + ": " + f);
    const bytes = new Uint8Array(await (await fetch("/heic-fixtures/" + f)).arrayBuffer());
    const res = await decodeNativeHeic(bytes, "original");
    let uploaded = null;
    if (res.ok && res.pngBytes) {
      uploaded = await uploadOutput(SUITE + "-native", f.replace(/\\.heic$/, ""), "png", res.pngBytes);
    }
    const row = {
      file: f, ok: res.ok, method: res.method, error: res.error ?? null,
      dims: res.ok ? res.width + "x" + res.height : null,
      outBytes: res.pngBytes?.byteLength ?? null,
      elapsedMs: res.elapsedMs,
      uploadedFile: uploaded?.file ?? null,
    };
    nativeResults.push(row);
    logLine("[NAT] " + (row.ok ? "OK  " : "ERR ") + f + " " + (row.dims || row.error) + " " + row.elapsedMs + "ms");
  }

  // Run hardened heic-rs WASM inside Apple WebKit Worker!
  const w = new Worker("/heic-rs-worker.mjs");
  let wid = 1;
  const wp = new Map();
  w.onmessage = (e) => { const p = wp.get(e.data.id); if (p) { wp.delete(e.data.id); p.resolve(e.data); } };
  const wasmResults = [];
  for (let i = 0; i < wasmFixtures.length; i++) {
    const { file, mode } = wasmFixtures[i];
    setStatus("WASM HEIC " + (i + 1) + "/" + wasmFixtures.length + ": " + file);
    const buf = await (await fetch("/heic-fixtures/" + file)).arrayBuffer();
    const id = wid++;
    const res = await new Promise((resolve) => { wp.set(id, { resolve }); w.postMessage({ id, bytes: buf, mode }, [buf]); });
    let uploaded = null;
    if (res.ok && res.pngBuf) {
      uploaded = await uploadOutput(SUITE + "-wasm", file.replace(/\\.heic$/, ""), "png", new Uint8Array(res.pngBuf));
    }
    const row = {
      file, mode, ok: res.ok, variant: res.variant ?? null, wasCold: Boolean(res.wasCold),
      wasmInitMs: res.wasmInitMs ?? null,
      dims: res.ok ? res.width + "x" + res.height : null,
      outputDims: res.ok ? res.outputWidth + "x" + res.outputHeight : null,
      colorPath: res.colorPath ?? null,
      decodeMs: res.decodeMs ?? null, totalMs: res.totalMs ?? null,
      wasmMemMiB: res.wasmMemBytes ? Number((res.wasmMemBytes / (1024 * 1024)).toFixed(2)) : null,
      error: res.error ?? null,
      uploadedFile: uploaded?.file ?? null,
    };
    wasmResults.push(row);
    logLine("[WSM] " + (row.ok ? "OK  " : "REF ") + file + " " + (row.dims || row.error) + " " + (row.decodeMs ?? "-") + "ms");
  }
  w.terminate();

  await postJson("/api/report", { suite: SUITE, ua: navigator.userAgent, workerNativeProbe, nativeResults, wasmResults });
  setStatus("DONE (native=" + nativeResults.length + ", wasm=" + wasmResults.length + ")");
}
run().catch(async (e) => {
  setStatus("ERROR: " + e);
  await postJson("/api/checkpoint", { suite: SUITE, event: "error", error: String(e) });
});
</script></body></html>`

const suiteScaleHtml = `<!doctype html><html><head><meta name="viewport" content="width=device-width,initial-scale=1"><title>iOS 12/24/48 MP Display P3 Memory & JetSam Stress</title></head>
<body style="font-family:monospace;padding:12px;">
<h3>#139/#140 Mobile Safari 12/24/48 MP Display P3 Memory & JetSam Stress</h3>
<div id="status">Starting...</div>
<pre id="log" style="font-size:11px;white-space:pre-wrap;"></pre>
<script>${commonClientJs}</script>
<script type="module">
const SUITE = "ios-scale";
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

// Helper to test native HEIC -> optimized WebP (via WASM) or original-resolution PNG, AND detect blank/zeroed canvas!
async function runNativeHeicScale(bytes, mode, mime = "image/heic") {
  const t0 = performance.now();
  let bm = null, canvas = null;
  try {
    bm = await createImageBitmap(new Blob([bytes], { type: mime }), { imageOrientation: "from-image", colorSpaceConversion: "default" });
    const w = bm.width, h = bm.height;
    let outW = w, outH = h;
    if (mode === "optimized" && Math.max(w, h) > 2048) {
      const s = 2048 / Math.max(w, h);
      outW = Math.max(1, Math.round(w * s));
      outH = Math.max(1, Math.round(h * s));
    }
    canvas = new OffscreenCanvas(outW, outH);
    const ctx = canvas.getContext("2d", { colorSpace: "srgb" });
    if (!ctx) return { ok: false, code: "no-canvas-ctx", dims: w + "x" + h, targetDims: outW + "x" + outH, elapsedMs: Number((performance.now() - t0).toFixed(1)) };
    ctx.imageSmoothingEnabled = true;
    ctx.imageSmoothingQuality = "high";
    ctx.drawImage(bm, 0, 0, outW, outH);
    bm.close(); bm = null;

    // Sample the P3 mid-red swatch at (15%, 15%) to prove non-blank canvas AND Display P3 -> sRGB conversion!
    const sx = Math.floor(outW * 0.15), sy = Math.floor(outH * 0.15);
    const sample = Array.from(ctx.getImageData(sx, sy, 1, 1).data);
    const nonBlank = sample[3] > 0 && (sample[0] + sample[1] + sample[2]) > 0;

    if (mode === "optimized") {
      // Encode with @jsquash/webp SIMD WASM via worker by passing the resized PNG or encoding directly
      const pngBlob = await canvas.convertToBlob({ type: "image/png" });
      const pngBytes = new Uint8Array(await pngBlob.arrayBuffer());
      const webpRes = await runWebpWorker(pngBytes, { mode: "optimized", format: "webp", quality: 85, maxEdge: 2048 });
      return {
        ok: webpRes.ok && nonBlank,
        dims: w + "x" + h, targetDims: outW + "x" + outH, sampleRgba: sample, nonBlank,
        outBytes: webpRes.bytes?.byteLength ?? null,
        encoder: webpRes.encoder ?? null,
        code: webpRes.code ?? null,
        elapsedMs: Number((performance.now() - t0).toFixed(1)),
        outBuf: webpRes.bytes ?? null,
        ext: "webp",
      };
    } else {
      const pngBlob = await canvas.convertToBlob({ type: "image/png" });
      const pngBytes = new Uint8Array(await pngBlob.arrayBuffer());
      return {
        ok: pngBytes.byteLength > 0 && nonBlank,
        dims: w + "x" + h, targetDims: outW + "x" + outH, sampleRgba: sample, nonBlank,
        outBytes: pngBytes.byteLength,
        over25MiB: pngBytes.byteLength > 25 * 1024 * 1024,
        elapsedMs: Number((performance.now() - t0).toFixed(1)),
        outBuf: pngBytes.byteLength <= 25 * 1024 * 1024 ? pngBytes : null,
        ext: "png",
      };
    }
  } catch (err) {
    return { ok: false, error: String(err), elapsedMs: Number((performance.now() - t0).toFixed(1)) };
  } finally {
    if (bm) bm.close();
    if (canvas) { canvas.width = 0; canvas.height = 0; }
  }
}

const optPolicy = { mode: "optimized", format: "webp", quality: 85, maxEdge: 2048 };
const origPolicy = { mode: "original-resolution", format: "png", quality: 100, maxEdge: 0 };

const steps = [
  // First test optimized WebP (<=2048px) for 12/24/48 MP Display P3 JPEG and HEIC!
  { kind: "jpeg-worker", name: "jpeg-12mp-p3-opt-webp", url: "/webp-fixtures/photo-12mp.jpg", policy: optPolicy },
  { kind: "jpeg-worker", name: "jpeg-24mp-p3-opt-webp", url: "/webp-fixtures/photo-24mp.jpg", policy: optPolicy },
  { kind: "jpeg-worker", name: "jpeg-48mp-p3-opt-webp", url: "/webp-fixtures/photo-48mp.jpg", policy: optPolicy },
  { kind: "heic-native", name: "heic-12mp-p3-opt-webp", url: "/heic-fixtures/photo_12mp_4032x3024.heic", mode: "optimized" },
  { kind: "heic-native", name: "heic-24mp-p3-opt-webp", url: "/heic-fixtures/photo_24mp_5712x4284.heic", mode: "optimized" },
  { kind: "heic-native", name: "heic-48mp-p3-opt-webp", url: "/heic-fixtures/photo_48mp_8064x6048.heic", mode: "optimized" },
  // Now test original-resolution PNG at 12 MP (12.0 MP < 16.7 MP), 24 MP (24.0 MP > 16.7 MP!), and 48 MP (48.0 MP >> 16.7 MP!)
  { kind: "heic-native", name: "jpeg-12mp-p3-orig-png", url: "/webp-fixtures/photo-12mp.jpg", mode: "original", mime: "image/jpeg" },
  { kind: "heic-native", name: "heic-12mp-p3-orig-png", url: "/heic-fixtures/photo_12mp_4032x3024.heic", mode: "original", mime: "image/heic" },
  { kind: "heic-native", name: "jpeg-24mp-p3-orig-png", url: "/webp-fixtures/photo-24mp.jpg", mode: "original", mime: "image/jpeg" },
  { kind: "heic-native", name: "heic-24mp-p3-orig-png", url: "/heic-fixtures/photo_24mp_5712x4284.heic", mode: "original", mime: "image/heic" },
  { kind: "heic-native", name: "jpeg-48mp-p3-orig-png", url: "/webp-fixtures/photo-48mp.jpg", mode: "original", mime: "image/jpeg" },
  { kind: "heic-native", name: "heic-48mp-p3-orig-png", url: "/heic-fixtures/photo_48mp_8064x6048.heic", mode: "original", mime: "image/heic" },
];

async function run() {
  const results = [];
  for (let i = 0; i < steps.length; i++) {
    const s = steps[i];
    setStatus("Step " + (i + 1) + "/" + steps.length + ": " + s.name);
    await postJson("/api/checkpoint", { suite: SUITE, event: "start", step: s.name });
    const bytes = new Uint8Array(await (await fetch(s.url)).arrayBuffer());
    let row;
    if (s.kind === "jpeg-worker") {
      const r = await runWebpWorker(bytes, s.policy);
      let uploaded = null;
      if (r.ok && r.bytes) uploaded = await uploadOutput(SUITE, s.name, r.extension, r.bytes);
      row = {
        name: s.name, ok: r.ok, code: r.code ?? null, message: r.message ?? null,
        dims: r.width ? r.width + "x" + r.height : null,
        outBytes: r.bytes?.byteLength ?? null, encoder: r.encoder ?? null,
        caughtSilentFallback: Boolean(r.caughtSilentFallback),
        elapsedMs: r.elapsedMs, uploadedFile: uploaded?.file ?? null,
      };
    } else {
      const r = await runNativeHeicScale(bytes, s.mode, s.mime || "image/heic");
      let uploaded = null;
      if (r.ok && r.outBuf) uploaded = await uploadOutput(SUITE, s.name, r.ext, r.outBuf);
      const { outBuf: _drop, ...clean } = r;
      row = { name: s.name, ...clean, uploadedFile: uploaded?.file ?? null };
    }
    results.push(row);
    await postJson("/api/checkpoint", { suite: SUITE, event: "done", row });
    logLine((row.ok ? "OK  " : "FAIL") + " " + s.name + " " + JSON.stringify(row));
  }
  await postJson("/api/report", { suite: SUITE, ua: navigator.userAgent, results });
  setStatus("DONE (" + results.length + " scale cases)");
}
run().catch(async (e) => {
  setStatus("ERROR: " + e);
  await postJson("/api/checkpoint", { suite: SUITE, event: "error", error: String(e) });
});
</script></body></html>`

const pickerHtml = `<!doctype html><html><head><meta name="viewport" content="width=device-width,initial-scale=1"><title>iOS Picker & Clipboard Inspector</title></head>
<body style="font-family:system-ui,monospace;padding:16px;">
<h2>iOS Photo Picker & Clipboard Inspector</h2>
<div id="status" style="font-weight:bold;margin:8px 0;">Ready</div>
<div style="margin:16px 0;">
  <label for="photo-input" style="display:inline-block;padding:14px 20px;background:#0a84ff;color:#fff;border-radius:10px;font-size:18px;">Pick Photo (image/*)</label>
  <input id="photo-input" type="file" accept="image/*" multiple style="margin-top:8px;display:block;font-size:18px;" />
</div>
<div style="margin:16px 0;">
  <label for="any-input" style="display:inline-block;padding:14px 20px;background:#30b0c7;color:#fff;border-radius:10px;font-size:18px;">Pick Any File (no accept)</label>
  <input id="any-input" type="file" multiple style="margin-top:8px;display:block;font-size:18px;" />
</div>
<div style="margin:16px 0;">
  <textarea id="paste-box" placeholder="Tap here and Paste image from clipboard" style="width:100%;height:70px;font-size:16px;border:2px solid #888;padding:8px;"></textarea>
</div>
<div style="margin:12px 0;">
  <img id="copy-source" src="/heic-fixtures/metadata_loaded.heic" style="width:160px;height:120px;border:2px solid #0a84ff;" alt="HEIC sample to copy" />
  <img id="copy-source-jpg" src="/webp-fixtures/p3-wide.jpg" style="width:160px;height:120px;border:2px solid #34c759;" alt="JPEG P3 sample to copy" />
</div>
<pre id="log" style="font-size:11px;white-space:pre-wrap;background:#111;color:#eee;padding:8px;border-radius:6px;"></pre>
<script>${commonClientJs}</script>
<script>
async function handleFiles(source, fileList) {
  const records = [];
  for (const f of Array.from(fileList)) {
    const bytes = new Uint8Array(await f.arrayBuffer());
    const info = inspectRawBytes(bytes, f.name, f.type);
    const rec = { source, lastModified: f.lastModified, ...info };
    records.push(rec);
    logLine("[" + source + "] " + JSON.stringify(rec));
  }
  await postJson("/api/picker-event", { source, ua: navigator.userAgent, count: records.length, records });
  setStatus("Recorded " + records.length + " file(s) from " + source);
}

document.getElementById("photo-input").addEventListener("change", (e) => handleFiles("input-accept-image", e.target.files));
document.getElementById("any-input").addEventListener("change", (e) => handleFiles("input-no-accept", e.target.files));

document.getElementById("paste-box").addEventListener("paste", async (e) => {
  const dt = e.clipboardData;
  const itemSummary = Array.from(dt?.items || []).map((it) => ({ kind: it.kind, type: it.type }));
  const files = Array.from(dt?.files || []);
  logLine("[paste] items=" + JSON.stringify(itemSummary) + " files=" + files.length);
  if (files.length > 0) {
    await handleFiles("clipboard-paste", files);
  } else {
    await postJson("/api/picker-event", { source: "clipboard-paste-no-files", ua: navigator.userAgent, itemSummary });
  }
});
</script></body></html>`

const checkpointLog = path.join(outRoot, "checkpoints.ndjson")
const pickerLog = path.join(outRoot, "picker-events.ndjson")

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
      fs.appendFileSync(checkpointLog, body + "\n")
      const parsed = JSON.parse(body)
      console.log("[checkpoint]", parsed.suite, parsed.event, parsed.step || parsed.row?.name || "")
      res.writeHead(200, { "Content-Type": "application/json" })
      res.end('{"ok":true}')
      return
    }
    if (req.method === "POST" && url.pathname === "/api/report") {
      const body = (await readBody(req)).toString("utf8")
      const parsed = JSON.parse(body)
      const dest = path.join(outRoot, `${parsed.suite}-report.json`)
      fs.writeFileSync(dest, JSON.stringify(parsed, null, 2))
      console.log(`[REPORT COMPLETE] ${parsed.suite} -> ${dest}`)
      res.writeHead(200, { "Content-Type": "application/json" })
      res.end('{"ok":true}')
      return
    }
    if (req.method === "POST" && url.pathname === "/api/picker-event") {
      const body = (await readBody(req)).toString("utf8")
      fs.appendFileSync(pickerLog, body + "\n")
      console.log("[PICKER EVENT]", body)
      res.writeHead(200, { "Content-Type": "application/json" })
      res.end('{"ok":true}')
      return
    }
    if (req.method === "POST" && url.pathname === "/api/upload-output") {
      const suite = (url.searchParams.get("suite") || "misc").replace(/[^a-z0-9_-]/gi, "_")
      const name = (url.searchParams.get("name") || "out").replace(/[^a-z0-9_.-]/gi, "_")
      const ext = (url.searchParams.get("ext") || "bin").replace(/[^a-z0-9]/gi, "")
      const buf = await readBody(req)
      const dir = path.join(outRoot, suite)
      fs.mkdirSync(dir, { recursive: true })
      const file = `${name}.${ext}`
      fs.writeFileSync(path.join(dir, file), buf)
      res.writeHead(200, { "Content-Type": "application/json" })
      res.end(JSON.stringify({ ok: true, file: path.join(suite, file), bytes: buf.length }))
      return
    }

    if (url.pathname === "/suite-webp.html") {
      res.writeHead(200, { "Content-Type": "text/html; charset=utf-8" }); res.end(suiteWebpHtml); return
    }
    if (url.pathname === "/suite-heic.html") {
      res.writeHead(200, { "Content-Type": "text/html; charset=utf-8" }); res.end(suiteHeicNativeHtml); return
    }
    if (url.pathname === "/suite-scale.html") {
      res.writeHead(200, { "Content-Type": "text/html; charset=utf-8" }); res.end(suiteScaleHtml); return
    }
    if (url.pathname === "/picker.html" || url.pathname === "/") {
      res.writeHead(200, { "Content-Type": "text/html; charset=utf-8" }); res.end(pickerHtml); return
    }
    if (url.pathname === "/web/worker.mjs") {
      res.writeHead(200, { "Content-Type": "application/javascript; charset=utf-8" }); res.end(webpWorkerJs); return
    }
    if (url.pathname === "/heic-rs-worker.mjs") {
      res.writeHead(200, { "Content-Type": "application/javascript; charset=utf-8" }); res.end(heicWasmWorkerJs); return
    }
    if (url.pathname === "/core/media/policy.js") {
      res.writeHead(200, { "Content-Type": "application/javascript; charset=utf-8" }); res.end(policyJs); return
    }
    if (url.pathname.startsWith("/wasm/")) {
      const f = path.join(webpWasmDir, path.basename(url.pathname))
      const mime = f.endsWith(".wasm") ? "application/wasm" : "application/javascript; charset=utf-8"
      res.writeHead(200, { "Content-Type": mime }); res.end(fs.readFileSync(f)); return
    }
    if (url.pathname.startsWith("/heic-wasm/")) {
      const f = path.join(heicWasmDir, path.basename(url.pathname))
      res.writeHead(200, { "Content-Type": "application/wasm" }); res.end(fs.readFileSync(f)); return
    }
    if (url.pathname.startsWith("/webp-fixtures/")) {
      const f = path.join(webpFixtureDir, path.basename(decodeURIComponent(url.pathname)))
      res.writeHead(200, { "Content-Type": "application/octet-stream" }); res.end(fs.readFileSync(f)); return
    }
    if (url.pathname.startsWith("/heic-fixtures/")) {
      const f = path.join(heicFixtureDir, path.basename(decodeURIComponent(url.pathname)))
      const mime = f.endsWith(".heic") ? "image/heic" : "application/octet-stream"
      res.writeHead(200, { "Content-Type": mime }); res.end(fs.readFileSync(f)); return
    }
    res.writeHead(404); res.end("not found")
  } catch (err) {
    console.error("Server error:", err)
    res.writeHead(500); res.end(String(err))
  }
})

server.listen(port, "127.0.0.1", () => {
  console.log(`Apple Safari proof server listening on http://127.0.0.1:${port}`)
})
