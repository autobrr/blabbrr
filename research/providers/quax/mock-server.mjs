import crypto from "node:crypto"
import http from "node:http"
import { pathToFileURL } from "node:url"

function parseMultipart(contentType, bodyBuffer) {
  const boundaryMatch = contentType?.match(/boundary=(?:"([^"]+)"|([^;\s]+))/)
  if (!boundaryMatch) {
    return { ok: false, error: "missing multipart boundary", fields: {}, files: [] }
  }
  const boundary = boundaryMatch[1] ?? boundaryMatch[2]
  const raw = bodyBuffer.toString("latin1")
  const delimiter = `--${boundary}`
  const parts = raw.split(delimiter).slice(1)
  const fields = {}
  const files = []

  for (const part of parts) {
    if (part.startsWith("--")) break
    const trimmed = part.startsWith("\r\n") ? part.slice(2) : part
    const splitIdx = trimmed.indexOf("\r\n\r\n")
    if (splitIdx === -1) continue
    const headerBlock = trimmed.slice(0, splitIdx)
    let valueStr = trimmed.slice(splitIdx + 4)
    if (valueStr.endsWith("\r\n")) {
      valueStr = valueStr.slice(0, -2)
    }

    const dispMatch = headerBlock.match(/content-disposition:\s*form-data;([^\r\n]+)/i)
    if (!dispMatch) continue
    const nameMatch = dispMatch[1].match(/name="([^"]+)"/)
    if (!nameMatch) continue
    const fieldName = nameMatch[1]
    const filenameMatch = dispMatch[1].match(/filename="([^"]*)"/)
    const typeMatch = headerBlock.match(/content-type:\s*([^\r\n]+)/i)

    if (filenameMatch) {
      const fileBytes = Buffer.from(valueStr, "latin1")
      files.push({
        fieldName,
        filename: filenameMatch[1],
        contentType: typeMatch ? typeMatch[1].trim() : "application/octet-stream",
        size: fileBytes.length,
        bytes: fileBytes,
        sha256: crypto.createHash("sha256").update(fileBytes).digest("hex"),
      })
    } else {
      fields[fieldName] = valueStr
    }
  }

  return { ok: true, fields, files }
}

export function startMockServer({ host = "127.0.0.1", port = 0 } = {}) {
  const storedFiles = new Map()
  const recordedRequests = []

  const server = http.createServer((req, res) => {
    const reqUrl = new URL(req.url, `http://${req.headers.host}`)
    const path = reqUrl.pathname

    if (path === "/__inspect" && req.method === "GET") {
      res.writeHead(200, { "content-type": "application/json" })
      res.end(JSON.stringify({ requests: recordedRequests }))
      return
    }

    if (path === "/__reset" && req.method === "POST") {
      recordedRequests.length = 0
      storedFiles.clear()
      res.writeHead(200, { "content-type": "application/json" })
      res.end(JSON.stringify({ ok: true }))
      return
    }

    if (path.startsWith("/file/") && req.method === "GET") {
      const id = path.slice("/file/".length)
      const entry = storedFiles.get(id)
      recordedRequests.push({
        method: req.method,
        path,
        headers: {
          cookie: req.headers.cookie ?? null,
          referer: req.headers.referer ?? null,
          origin: req.headers.origin ?? null,
          xRequestedWith: req.headers["x-requested-with"] ?? null,
        },
      })
      if (!entry) {
        res.writeHead(404, { "content-type": "text/plain" })
        res.end("not found")
        return
      }
      res.writeHead(200, {
        "content-type": entry.contentType,
        "content-length": String(entry.bytes.length),
        "x-content-type-options": "nosniff",
        "cache-control": "public, max-age=86400",
      })
      res.end(entry.bytes)
      return
    }

    if (req.method === "OPTIONS") {
      res.writeHead(404, { "content-type": "text/html" })
      res.end("not found")
      return
    }

    if (path === "/upload-drop-mid-body" && req.method === "POST") {
      recordedRequests.push({
        method: req.method,
        path,
        headers: {
          cookie: req.headers.cookie ?? null,
          referer: req.headers.referer ?? null,
          origin: req.headers.origin ?? null,
          xRequestedWith: req.headers["x-requested-with"] ?? null,
        },
      })
      req.resume()
      req.on("end", () => {
        res.writeHead(200, {
          "content-type": "application/json",
          "content-length": "256",
          "access-control-allow-origin": "*",
        })
        res.write('{"success":true,"files":[{"url":"')
        setTimeout(() => req.socket.destroy(), 20)
      })
      return
    }

    if (path === "/upload-slow" && req.method === "POST") {
      const chunks = []
      req.on("data", (chunk) => chunks.push(chunk))
      req.on("end", () => {
        recordedRequests.push({
          method: req.method,
          path,
          headers: {
            cookie: req.headers.cookie ?? null,
            referer: req.headers.referer ?? null,
            origin: req.headers.origin ?? null,
            xRequestedWith: req.headers["x-requested-with"] ?? null,
          },
        })
        const timer = setTimeout(() => {
          if (!res.writableEnded) {
            res.writeHead(200, {
              "content-type": "application/json",
              "access-control-allow-origin": "*",
            })
            res.end(JSON.stringify({ success: false, message: "slow completed" }))
          }
        }, 4000)
        req.on("close", () => clearTimeout(timer))
      })
      return
    }

    const chunks = []
    req.on("data", (chunk) => chunks.push(chunk))
    req.on("end", () => {
      const bodyBuffer = Buffer.concat(chunks)
      const parsed = parseMultipart(req.headers["content-type"], bodyBuffer)
      const file = parsed.files[0] ?? null

      recordedRequests.push({
        method: req.method,
        path,
        headers: {
          cookie: req.headers.cookie ?? null,
          referer: req.headers.referer ?? null,
          origin: req.headers.origin ?? null,
          xRequestedWith: req.headers["x-requested-with"] ?? null,
          contentType: req.headers["content-type"] ?? null,
        },
        fields: parsed.fields,
        file: file
          ? {
              fieldName: file.fieldName,
              filename: file.filename,
              contentType: file.contentType,
              size: file.size,
              sha256: file.sha256,
            }
          : null,
      })

      const originUrl = `http://${req.headers.host}`
      const corsHeaders = { "access-control-allow-origin": "*" }

      if (path === "/upload-redirect") {
        res.writeHead(302, { ...corsHeaders, location: `${originUrl}/upload` })
        res.end()
        return
      }

      if (path === "/upload-400-empty") {
        res.writeHead(400, { ...corsHeaders, "content-type": "application/json" })
        res.end(JSON.stringify({ success: false, message: "File is empty" }))
        return
      }

      if (path === "/upload-413-limit") {
        res.writeHead(413, { ...corsHeaders, "content-type": "application/json" })
        res.end(JSON.stringify({ success: false, message: "File exceeds 256MB limit" }))
        return
      }

      if (path === "/upload-415-type") {
        res.writeHead(415, { ...corsHeaders, "content-type": "application/json" })
        res.end(JSON.stringify({ success: false, message: "File type not allowed" }))
        return
      }

      if (path === "/upload-429-ratelimit") {
        res.writeHead(429, { ...corsHeaders, "content-type": "application/json" })
        res.end(JSON.stringify({ success: false, message: "Too many uploads" }))
        return
      }

      if (path === "/upload-502-error") {
        res.writeHead(502, { ...corsHeaders, "content-type": "text/html" })
        res.end("<html><body>502 Bad Gateway</body></html>")
        return
      }

      if (path === "/upload-malformed-json") {
        res.writeHead(200, { ...corsHeaders, "content-type": "text/html" })
        res.end("<html>not json</html>")
        return
      }

      if (path === "/upload-success-false") {
        res.writeHead(200, { ...corsHeaders, "content-type": "application/json" })
        res.end(JSON.stringify({ success: false, description: "Rejected by upstream" }))
        return
      }

      if (path === "/upload-bad-url-host") {
        res.writeHead(200, { ...corsHeaders, "content-type": "application/json" })
        res.end(JSON.stringify({
          success: true,
          files: [{ name: "a.png", url: "https://evil.example/a.png", hash: "abc", size: 10 }],
        }))
        return
      }

      if (path === "/upload-bad-url-creds") {
        res.writeHead(200, { ...corsHeaders, "content-type": "application/json" })
        res.end(JSON.stringify({
          success: true,
          files: [{ name: "a.png", url: `${originUrl.replace("http://", "http://user:pass@")}/file/a.png`, hash: "abc", size: 10 }],
        }))
        return
      }

      if (path === "/upload-bad-url-mgmt") {
        res.writeHead(200, { ...corsHeaders, "content-type": "application/json" })
        res.end(JSON.stringify({
          success: true,
          files: [{ name: "a.png", url: `${originUrl}/upload`, hash: "abc", size: 10 }],
        }))
        return
      }

      if (path === "/upload" || path === "/upload-no-cors" || path === "/upload-set-cookie") {
        if (!file || file.fieldName !== "files[]") {
          res.writeHead(400, { ...corsHeaders, "content-type": "application/json" })
          res.end(JSON.stringify({ success: false, message: "missing files[] part" }))
          return
        }
        const ext = file.filename.includes(".") ? file.filename.slice(file.filename.lastIndexOf(".")) : ".bin"
        const id = `${crypto.randomBytes(4).toString("hex")}${ext}`
        storedFiles.set(id, {
          bytes: file.bytes,
          contentType: file.contentType,
          expiry: parsed.fields.expiry ?? "30",
        })
        const headers = { "content-type": "application/json" }
        if (path !== "/upload-no-cors") {
          headers["access-control-allow-origin"] = "*"
        }
        if (path === "/upload-set-cookie") {
          headers["set-cookie"] = "quax_probe=1; Path=/; HttpOnly"
        }
        res.writeHead(200, headers)
        res.end(JSON.stringify({
          success: true,
          files: [
            {
              hash: file.sha256.slice(0, 16),
              name: file.filename,
              url: `${originUrl}/file/${id}`,
              size: file.size,
              expiry: parsed.fields.expiry ?? "30",
            },
          ],
        }))
        return
      }

      res.writeHead(404, { "content-type": "text/plain" })
      res.end("not found")
    })
  })

  return new Promise((resolve, reject) => {
    server.on("error", reject)
    server.listen(port, host, () => {
      const addr = server.address()
      resolve({
        server,
        baseUrl: `http://${addr.address}:${addr.port}`,
        host: `${addr.address}:${addr.port}`,
        recordedRequests,
        storedFiles,
        reset() {
          recordedRequests.length = 0
          storedFiles.clear()
        },
        close() {
          server.closeAllConnections?.()
          return new Promise((done) => server.close(done))
        },
      })
    })
  })
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const portArgIdx = process.argv.indexOf("--port")
  const port = portArgIdx !== -1 ? Number(process.argv[portArgIdx + 1]) : 0
  const mock = await startMockServer({ port })
  console.log(JSON.stringify({ ready: true, baseUrl: mock.baseUrl, host: mock.host }))
  process.on("SIGINT", async () => {
    await mock.close()
    process.exit(0)
  })
  process.on("SIGTERM", async () => {
    await mock.close()
    process.exit(0)
  })
}
