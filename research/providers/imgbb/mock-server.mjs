import crypto from "node:crypto"
import http from "node:http"

const MAX_BYTES = 32_000_000

function detectImageType(buf) {
  if (buf.length >= 8 && buf[0] === 0x89 && buf[1] === 0x50 && buf[2] === 0x4e && buf[3] === 0x47) {
    return { mime: "image/png", ext: "png" }
  }
  if (buf.length >= 12 && buf.subarray(0, 4).toString("ascii") === "RIFF" && buf.subarray(8, 12).toString("ascii") === "WEBP") {
    return { mime: "image/webp", ext: "webp" }
  }
  if (buf.length >= 3 && buf[0] === 0xff && buf[1] === 0xd8 && buf[2] === 0xff) {
    return { mime: "image/jpeg", ext: "jpg" }
  }
  if (buf.length >= 6 && (buf.subarray(0, 6).toString("ascii") === "GIF89a" || buf.subarray(0, 6).toString("ascii") === "GIF87a")) {
    return { mime: "image/gif", ext: "gif" }
  }
  return null
}

function parseMultipart(contentType, bodyBuffer) {
  const match = /boundary=(?:"([^"]+)"|([^\s;]+))/i.exec(contentType || "")
  if (!match) return null
  const boundary = match[1] || match[2]
  const delim = Buffer.from("--" + boundary)
  const fields = {}
  let file = null

  let pos = bodyBuffer.indexOf(delim)
  while (pos !== -1) {
    pos += delim.length
    if (bodyBuffer.subarray(pos, pos + 2).toString("ascii") === "--") break
    if (bodyBuffer.subarray(pos, pos + 2).toString("ascii") === "\r\n") pos += 2
    const next = bodyBuffer.indexOf(delim, pos)
    if (next === -1) break
    let part = bodyBuffer.subarray(pos, next)
    if (part.length >= 2 && part[part.length - 2] === 0x0d && part[part.length - 1] === 0x0a) {
      part = part.subarray(0, part.length - 2)
    }
    const headerEnd = part.indexOf(Buffer.from("\r\n\r\n"))
    if (headerEnd === -1) {
      pos = next
      continue
    }
    const headerText = part.subarray(0, headerEnd).toString("utf8")
    const data = part.subarray(headerEnd + 4)
    const nameMatch = /name="([^"]+)"/i.exec(headerText)
    const filenameMatch = /filename="([^"]*)"/i.exec(headerText)
    if (nameMatch) {
      const fieldName = nameMatch[1]
      if (filenameMatch) {
        file = { fieldName, filename: filenameMatch[1], bytes: data }
      } else {
        fields[fieldName] = data.toString("utf8")
      }
    }
    pos = next
  }
  return { fields, file }
}

export function startMockImgbbServer({ validKey = "mock-valid-key-12345" } = {}) {
  const uploads = new Map()
  const requestLog = []
  let deleteEndpointHits = 0

  const server = http.createServer((req, res) => {
    const host = req.headers.host || "127.0.0.1"
    const originBase = `http://${host}`
    const parsedUrl = new URL(req.url || "/", originBase)

    if (req.method === "GET" && parsedUrl.pathname.startsWith("/img/")) {
      const id = parsedUrl.pathname.split("/")[2]
      const item = uploads.get(id)
      if (!item || (item.expiresAt && Date.now() >= item.expiresAt)) {
        res.writeHead(404, { "Content-Type": "text/plain" })
        res.end("Not Found")
        return
      }
      res.writeHead(200, {
        "Content-Type": item.mime,
        "Content-Length": String(item.bytes.length),
        "Cache-Control": "public, max-age=60",
      })
      res.end(item.bytes)
      return
    }

    if (req.method === "GET" && parsedUrl.pathname.startsWith("/viewer/")) {
      const id = parsedUrl.pathname.split("/")[2]
      const item = uploads.get(id)
      if (!item || (item.expiresAt && Date.now() >= item.expiresAt)) {
        res.writeHead(404, { "Content-Type": "text/html; charset=utf-8" })
        res.end("<html><body>404 Not Found</body></html>")
        return
      }
      res.writeHead(200, { "Content-Type": "text/html; charset=utf-8" })
      res.end(`<html><body><img src="${originBase}/img/${id}/${item.filename}" /></body></html>`)
      return
    }

    if (parsedUrl.pathname.startsWith("/delete/")) {
      deleteEndpointHits += 1
      res.writeHead(200, { "Content-Type": "text/html; charset=utf-8" })
      res.end("<html><body>Delete page</body></html>")
      return
    }

    if (!parsedUrl.pathname.startsWith("/1/upload")) {
      res.writeHead(404, { "Content-Type": "application/json" })
      res.end(JSON.stringify({ status_code: 404, error: { message: "Not found" } }))
      return
    }

    const scenario = parsedUrl.pathname.split("/")[3] || "ok"
    const logEntry = {
      scenario,
      method: req.method,
      hasCookieHeader: "cookie" in req.headers,
      hasRefererHeader: "referer" in req.headers,
      hasXRequestedWithHeader: "x-requested-with" in req.headers,
      originHeader: req.headers.origin || null,
      keyInQuery: parsedUrl.searchParams.has("key"),
      abortedEarly: false,
    }
    requestLog.push(logEntry)

    if (scenario === "redirect") {
      res.writeHead(302, {
        Location: `${originBase}/1/upload/ok`,
        "Access-Control-Allow-Origin": "*",
      })
      res.end()
      return
    }

    if (scenario === "drop-mid-transfer") {
      req.on("data", () => {
        req.socket.destroy()
      })
      req.on("aborted", () => {
        logEntry.abortedEarly = true
      })
      setTimeout(() => {
        if (!res.writableEnded) req.socket.destroy()
      }, 30)
      return
    }

    if (scenario === "slow-hang") {
      req.on("aborted", () => {
        logEntry.abortedEarly = true
      })
      req.resume()
      // Hold open until client aborts/times out.
      return
    }

    const chunks = []
    req.on("data", (chunk) => chunks.push(chunk))
    req.on("aborted", () => {
      logEntry.abortedEarly = true
    })
    req.on("end", () => {
      const bodyBuffer = Buffer.concat(chunks)
      const parsed = parseMultipart(req.headers["content-type"], bodyBuffer)
      if (!parsed) {
        res.writeHead(400, { "Content-Type": "application/json", "Access-Control-Allow-Origin": "*" })
        res.end(JSON.stringify({ status_code: 400, error: { message: "Expected multipart/form-data", code: 120 }, status_txt: "Bad Request" }))
        return
      }

      const key = parsedUrl.searchParams.get("key") || parsed.fields.key || ""
      logEntry.keyInForm = "key" in parsed.fields

      const corsHeaders = scenario === "no-cors" ? {} : { "Access-Control-Allow-Origin": "*" }

      if (key !== validKey) {
        res.writeHead(400, { "Content-Type": "application/json", ...corsHeaders })
        res.end(JSON.stringify({ status_code: 400, error: { message: "Invalid API v1 key.", code: 100 }, status_txt: "Bad Request" }))
        return
      }

      if (scenario === "malformed-json") {
        res.writeHead(200, { "Content-Type": "application/json", ...corsHeaders })
        res.end('{"data":{"id":"trunc123","url":"http://127.0.0.1/img/trunc123/a.png"')
        return
      }

      let imageBytes = null
      let filename = parsed.fields.name || "image"
      if (parsed.file && parsed.file.fieldName === "image") {
        imageBytes = parsed.file.bytes
        if (parsed.file.filename) filename = parsed.file.filename
      } else if (parsed.fields.image) {
        imageBytes = Buffer.from(parsed.fields.image, "base64")
      }

      if (!imageBytes || imageBytes.length === 0) {
        res.writeHead(400, { "Content-Type": "application/json", ...corsHeaders })
        res.end(JSON.stringify({ status_code: 400, error: { message: "Empty upload source.", code: 130 }, status_txt: "Bad Request" }))
        return
      }

      if (scenario === "reject-too-large" || imageBytes.length > MAX_BYTES) {
        res.writeHead(400, { "Content-Type": "application/json", ...corsHeaders })
        res.end(JSON.stringify({ status_code: 400, error: { message: "File too large.", code: 120 }, status_txt: "Bad Request" }))
        return
      }

      const detected = detectImageType(imageBytes)
      if (!detected) {
        res.writeHead(400, { "Content-Type": "application/json", ...corsHeaders })
        res.end(JSON.stringify({ status_code: 400, error: { message: "Invalid or unsupported file format.", code: 120 }, status_txt: "Bad Request" }))
        return
      }

      const expRaw = parsedUrl.searchParams.get("expiration") || parsed.fields.expiration || "0"
      const expSec = Number(expRaw)
      const mockExpireMs = Number(parsedUrl.searchParams.get("mock_expire_ms") || "0")
      const id = crypto.randomBytes(4).toString("hex")
      const deleteHash = crypto.randomBytes(16).toString("hex")
      const safeFilename = `${id}.${detected.ext}`
      const expiresAt = mockExpireMs > 0 ? Date.now() + mockExpireMs : (expSec > 0 ? Date.now() + expSec * 1000 : null)

      uploads.set(id, {
        bytes: imageBytes,
        mime: detected.mime,
        filename: safeFilename,
        expiresAt,
      })

      const directUrl = `${originBase}/img/${id}/${safeFilename}`
      const viewerUrl = `${originBase}/viewer/${id}`
      const deleteUrl = `${originBase}/delete/${id}/${deleteHash}`

      const payload = {
        data: {
          id,
          title: id,
          url_viewer: viewerUrl,
          url: directUrl,
          display_url: directUrl,
          width: "32",
          height: "32",
          size: String(imageBytes.length),
          time: String(Math.floor(Date.now() / 1000)),
          expiration: String(expSec || 0),
          image: {
            filename: safeFilename,
            name: id,
            mime: detected.mime,
            extension: detected.ext,
            url: directUrl,
          },
          delete_url: deleteUrl,
        },
        success: true,
        status: 200,
      }

      res.writeHead(200, { "Content-Type": "application/json", ...corsHeaders })
      res.end(JSON.stringify(payload))
    })
  })

  return new Promise((resolve) => {
    server.listen(0, "127.0.0.1", () => {
      const addr = server.address()
      resolve({
        origin: `http://127.0.0.1:${addr.port}`,
        requestLog,
        getDeleteEndpointHits: () => deleteEndpointHits,
        close: () =>
          new Promise((done) => {
            server.close(done)
            server.closeAllConnections()
          }),
      })
    })
  })
}
