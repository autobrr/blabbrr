import crypto from "node:crypto";
import http from "node:http";
import zlib from "node:zlib";
import { readFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));

/**
 * Generates a tiny valid PNG with random pixel bytes and zero metadata chunks
 * (no tEXt, zTXt, iTXt, eXIf, tIME). Each call produces unique bytes to avoid
 * provider deduplication collisions.
 */
export function generateRandomPng(width = 16, height = 16) {
  function crc32(buf) {
    let crc = 0xffffffff;
    for (let i = 0; i < buf.length; i++) {
      crc ^= buf[i];
      for (let j = 0; j < 8; j++) {
        crc = (crc >>> 1) ^ (crc & 1 ? 0xedb88320 : 0);
      }
    }
    return (crc ^ 0xffffffff) >>> 0;
  }

  function chunk(type, data) {
    const typeBuf = Buffer.from(type, "ascii");
    const lenBuf = Buffer.alloc(4);
    lenBuf.writeUInt32BE(data.length, 0);
    const crcBuf = Buffer.alloc(4);
    crcBuf.writeUInt32BE(crc32(Buffer.concat([typeBuf, data])), 0);
    return Buffer.concat([lenBuf, typeBuf, data, crcBuf]);
  }

  const ihdr = Buffer.alloc(13);
  ihdr.writeUInt32BE(width, 0);
  ihdr.writeUInt32BE(height, 4);
  ihdr[8] = 8; // bit depth
  ihdr[9] = 2; // color type: truecolor RGB
  ihdr[10] = 0; // compression
  ihdr[11] = 0; // filter
  ihdr[12] = 0; // interlace

  const rowStride = 1 + width * 3;
  const raw = Buffer.alloc(rowStride * height);
  for (let y = 0; y < height; y++) {
    raw[y * rowStride] = 0; // filter None
    crypto.randomBytes(width * 3).copy(raw, y * rowStride + 1);
  }
  const compressed = zlib.deflateSync(raw, { level: 6 });

  const signature = Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]);
  const bytes = Buffer.concat([
    signature,
    chunk("IHDR", ihdr),
    chunk("IDAT", compressed),
    chunk("IEND", Buffer.alloc(0)),
  ]);
  const sha256 = crypto.createHash("sha256").update(bytes).digest("hex");
  return { bytes, sha256 };
}

/**
 * Strict validator for Catbox plain-text upload responses.
 * Rejects text errors on HTTP 200, control characters, multi-line output,
 * embedded credentials, unexpected origins, queries/fragments, or management URLs.
 */
export function validateCatboxUrl(rawBody, expectedOrigin = "https://files.catbox.moe", expectedPathPrefix = "/") {
  if (typeof rawBody !== "string") {
    return { ok: false, reason: "non_string_body" };
  }
  const trimmed = rawBody.trim();
  if (!trimmed) {
    return { ok: false, reason: "empty_body" };
  }
  if (/[\r\n\x00-\x1f\x7f]/.test(trimmed)) {
    return { ok: false, reason: "control_or_multiline" };
  }
  let parsed;
  try {
    parsed = new URL(trimmed);
  } catch {
    return { ok: false, reason: "not_a_url", text: trimmed.slice(0, 120) };
  }
  const expected = new URL(expectedOrigin);
  if (parsed.protocol !== expected.protocol) {
    return { ok: false, reason: "unexpected_scheme" };
  }
  if (parsed.username || parsed.password) {
    return { ok: false, reason: "embedded_credentials" };
  }
  if (parsed.origin !== expected.origin) {
    return { ok: false, reason: "unexpected_origin" };
  }
  if (parsed.search || parsed.hash) {
    return { ok: false, reason: "unexpected_query_or_fragment" };
  }
  if (!parsed.pathname.startsWith(expectedPathPrefix)) {
    return { ok: false, reason: "unexpected_path_prefix" };
  }
  const remainder = parsed.pathname.slice(expectedPathPrefix.length);
  if (!/^[A-Za-z0-9_-]+(\.[A-Za-z0-9]+)?$/.test(remainder)) {
    return { ok: false, reason: "unexpected_filename_shape" };
  }
  return { ok: true, url: parsed.href, filename: remainder };
}

function parseMultipart(bodyBuf, contentType) {
  const m = /boundary=(?:"([^"]+)"|([^;\s]+))/i.exec(contentType || "");
  if (!m) return null;
  const boundary = m[1] || m[2];
  const delim = Buffer.from(`--${boundary}`);
  const parts = [];
  let pos = bodyBuf.indexOf(delim);
  while (pos !== -1) {
    const start = pos + delim.length;
    if (bodyBuf.subarray(start, start + 2).equals(Buffer.from("--"))) break;
    const partStart = bodyBuf.subarray(start, start + 2).equals(Buffer.from("\r\n")) ? start + 2 : start;
    const nextPos = bodyBuf.indexOf(delim, partStart);
    if (nextPos === -1) break;
    let partEnd = nextPos;
    if (bodyBuf.subarray(partEnd - 2, partEnd).equals(Buffer.from("\r\n"))) partEnd -= 2;
    const rawPart = bodyBuf.subarray(partStart, partEnd);
    const hdrEnd = rawPart.indexOf(Buffer.from("\r\n\r\n"));
    if (hdrEnd !== -1) {
      const hdrText = rawPart.subarray(0, hdrEnd).toString("utf8");
      const content = rawPart.subarray(hdrEnd + 4);
      const nameMatch = /name="([^"]+)"/.exec(hdrText);
      const filenameMatch = /filename="([^"]*)"/.exec(hdrText);
      const ctMatch = /content-type:\s*([^\r\n]+)/i.exec(hdrText);
      parts.push({
        name: nameMatch ? nameMatch[1] : "",
        filename: filenameMatch ? filenameMatch[1] : null,
        contentType: ctMatch ? ctMatch[1].trim() : null,
        content,
      });
    }
    pos = nextPos;
  }
  return parts;
}

const BLOCKED_EXTS = [".exe", ".scr", ".cpl", ".jar"];
function isBlockedFilename(name) {
  if (!name) return false;
  const lower = name.toLowerCase();
  if (BLOCKED_EXTS.some((ext) => lower.endsWith(ext))) return true;
  if (/\.doc[^.]*$/.test(lower)) return true;
  return false;
}

/**
 * Starts a disposable local mock Catbox server + redirect sink + separate-origin
 * static app server.
 */
export async function startMockServers() {
  const stored = new Map();
  const requests = [];
  const redirectHits = [];
  const VALID_USERHASH = "synthetic-test-hash-not-real";

  let mockOrigin = "";
  let sinkOrigin = "";

  const sinkServer = http.createServer((req, res) => {
    redirectHits.push({ method: req.method, url: req.url });
    res.writeHead(200, { "Content-Type": "text/plain" });
    res.end("redirect-sink-hit");
  });

  const mockServer = http.createServer((req, res) => {
    const urlObj = new URL(req.url, mockOrigin);
    const mode = urlObj.searchParams.get("mode") || "ok";

    const rec = {
      method: req.method,
      path: urlObj.pathname,
      mode,
      origin: req.headers.origin || null,
      cookie: req.headers.cookie || null,
      referer: req.headers.referer || null,
      xRequestedWith: req.headers["x-requested-with"] || null,
      contentType: req.headers["content-type"] || null,
    };

    if (req.method === "GET" && urlObj.pathname.startsWith("/files/")) {
      const id = urlObj.pathname.slice("/files/".length);
      requests.push(rec);
      const item = stored.get(id);
      if (!item) {
        res.writeHead(404, { "Content-Type": "text/plain" });
        res.end("File not found");
        return;
      }
      const servedType = /\.(html|php|ht[^.]*)$/i.test(id) ? "text/plain; charset=utf-8" : item.contentType;
      res.writeHead(200, {
        "Content-Type": servedType,
        "Content-Length": String(item.bytes.length),
      });
      res.end(item.bytes);
      return;
    }

    if (req.method === "OPTIONS" && urlObj.pathname === "/user/api.php") {
      requests.push(rec);
      if (mode === "no_cors") {
        res.writeHead(412, { "Content-Type": "text/plain" });
        res.end("Precondition Failed");
        return;
      }
      res.writeHead(204, {
        "Access-Control-Allow-Origin": "*",
        "Access-Control-Allow-Methods": "POST, OPTIONS",
        "Access-Control-Allow-Headers": "Content-Type",
      });
      res.end();
      return;
    }

    if (req.method === "POST" && urlObj.pathname === "/user/api.php") {
      if (mode === "drop_connection") {
        requests.push(rec);
        req.resume();
        setTimeout(() => req.socket.destroy(), 25);
        return;
      }

      const chunks = [];
      req.on("data", (c) => chunks.push(c));
      req.on("end", () => {
        const body = Buffer.concat(chunks);
        const parts = parseMultipart(body, req.headers["content-type"]);
        const fields = {};
        let filePart = null;
        if (parts) {
          for (const p of parts) {
            if (p.filename !== null) filePart = p;
            else fields[p.name] = p.content.toString("utf8");
          }
        }
        rec.reqtype = fields.reqtype || null;
        rec.hasUserhash = Object.prototype.hasOwnProperty.call(fields, "userhash") && fields.userhash !== "";
        rec.filename = filePart ? filePart.filename : null;
        rec.fileBytes = filePart ? filePart.content.length : 0;
        requests.push(rec);

        const corsHeaders = mode === "no_cors" ? {} : { "Access-Control-Allow-Origin": "*" };

        if (mode === "redirect") {
          res.writeHead(302, { ...corsHeaders, Location: `${sinkOrigin}/hijacked` });
          res.end();
          return;
        }
        if (mode === "http_200_text_error") {
          res.writeHead(200, { ...corsHeaders, "Content-Type": "text/plain; charset=utf-8" });
          res.end("Invalid userhash or unknown API error");
          return;
        }
        if (mode === "http_412") {
          res.writeHead(412, { ...corsHeaders, "Content-Type": "text/plain; charset=utf-8" });
          res.end("No file specified");
          return;
        }
        if (mode === "http_500") {
          res.writeHead(500, { ...corsHeaders, "Content-Type": "text/plain; charset=utf-8" });
          res.end("Internal server error");
          return;
        }
        if (mode === "bad_url_host") {
          res.writeHead(200, { ...corsHeaders, "Content-Type": "text/plain; charset=utf-8" });
          res.end("https://evil.example/abc123.png");
          return;
        }
        if (mode === "bad_url_creds") {
          res.writeHead(200, { ...corsHeaders, "Content-Type": "text/plain; charset=utf-8" });
          res.end(`${mockOrigin.replace("://", "://user:pass@")}/files/abc123.png`);
          return;
        }
        if (mode === "gif_limit") {
          res.writeHead(200, { ...corsHeaders, "Content-Type": "text/plain; charset=utf-8" });
          res.end("GIF files cannot be larger than 20MB.");
          return;
        }
        if (mode === "size_limit") {
          res.writeHead(413, { ...corsHeaders, "Content-Type": "text/plain; charset=utf-8" });
          res.end("File too large (200MB limit)");
          return;
        }

        if (fields.reqtype === "deletefiles") {
          if (fields.userhash !== VALID_USERHASH) {
            res.writeHead(200, { ...corsHeaders, "Content-Type": "text/plain; charset=utf-8" });
            res.end("Invalid userhash");
            return;
          }
          const names = (fields.files || "").trim().split(/\s+/).filter(Boolean);
          for (const n of names) {
            const existing = stored.get(n);
            if (existing && existing.userhash === fields.userhash) {
              stored.delete(n);
            }
          }
          res.writeHead(200, { ...corsHeaders, "Content-Type": "text/plain; charset=utf-8" });
          res.end("Files successfully deleted.");
          return;
        }

        if (fields.reqtype !== "fileupload" || !filePart) {
          res.writeHead(412, { ...corsHeaders, "Content-Type": "text/plain; charset=utf-8" });
          res.end("Invalid reqtype or missing fileToUpload");
          return;
        }

        if (fields.userhash && fields.userhash !== VALID_USERHASH) {
          res.writeHead(200, { ...corsHeaders, "Content-Type": "text/plain; charset=utf-8" });
          res.end("No userhash found.");
          return;
        }

        if (isBlockedFilename(filePart.filename)) {
          res.writeHead(412, { ...corsHeaders, "Content-Type": "text/plain; charset=utf-8" });
          res.end("File type not allowed.");
          return;
        }

        const extMatch = /(\.[A-Za-z0-9]+)$/.exec(filePart.filename || "");
        const ext = extMatch ? extMatch[1].toLowerCase() : ".bin";
        const id = `${crypto.randomBytes(3).toString("hex")}${ext}`;
        stored.set(id, {
          bytes: filePart.content,
          contentType: filePart.contentType || "application/octet-stream",
          userhash: fields.userhash || null,
        });

        res.writeHead(200, { ...corsHeaders, "Content-Type": "text/plain; charset=utf-8" });
        res.end(`${mockOrigin}/files/${id}`);
      });
      return;
    }

    requests.push(rec);
    res.writeHead(412, { "Content-Type": "text/plain" });
    res.end("Precondition Failed");
  });

  const html = await readFile(path.join(__dirname, "public/index.html"), "utf8");
  const appServer = http.createServer((req, res) => {
    res.writeHead(200, {
      "Content-Type": "text/html; charset=utf-8",
      "Set-Cookie": "blabbrr_session=synthetic-chat-cookie; Path=/; SameSite=Lax",
    });
    res.end(html);
  });

  await Promise.all([
    new Promise((r) => sinkServer.listen(0, "127.0.0.1", r)),
    new Promise((r) => mockServer.listen(0, "127.0.0.1", r)),
    new Promise((r) => appServer.listen(0, "127.0.0.1", r)),
  ]);

  sinkOrigin = `http://127.0.0.1:${sinkServer.address().port}`;
  mockOrigin = `http://127.0.0.1:${mockServer.address().port}`;
  const appOrigin = `http://127.0.0.1:${appServer.address().port}`;

  return {
    appOrigin,
    mockOrigin,
    sinkOrigin,
    validUserhash: VALID_USERHASH,
    requests,
    redirectHits,
    stored,
    async close() {
      await Promise.all([
        new Promise((r) => sinkServer.close(r)),
        new Promise((r) => mockServer.close(r)),
        new Promise((r) => appServer.close(r)),
      ]);
    },
  };
}
