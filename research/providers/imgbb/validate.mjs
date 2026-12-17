// Shared ImgBB v1 response validation and sanitization helpers.
// Used by both the Chromium harness page and Node test runner.

export const ALLOWED_DIRECT_HOSTS = new Set(["i.ibb.co"])
export const ALLOWED_VIEWER_HOSTS = new Set(["ibb.co", "imgbb.com"])

export function redactSecret(text, secret) {
  let out = String(text ?? "")
  if (secret && secret.length > 0) {
    out = out.split(secret).join("[REDACTED_KEY]")
    const encoded = encodeURIComponent(secret)
    if (encoded !== secret) {
      out = out.split(encoded).join("[REDACTED_KEY]")
    }
  }
  out = out.replace(/([?&]key=)[^&\s"']+/gi, "$1[REDACTED_KEY]")
  return out
}

export function validatePublicUrl(raw, { allowLocalHttp = false, allowedHosts = ALLOWED_DIRECT_HOSTS, deleteUrl = null } = {}) {
  if (typeof raw !== "string" || raw.length === 0) {
    return { ok: false, reason: "missing URL" }
  }
  if (/[\u0000-\u001f\u007f\s]/.test(raw)) {
    return { ok: false, reason: "URL contains control characters or whitespace" }
  }
  let parsed
  try {
    parsed = new URL(raw)
  } catch {
    return { ok: false, reason: "malformed URL" }
  }
  const isLocalHttp = allowLocalHttp && parsed.protocol === "http:" && (parsed.hostname === "127.0.0.1" || parsed.hostname === "localhost")
  if (parsed.protocol !== "https:" && !isLocalHttp) {
    return { ok: false, reason: `unexpected scheme: ${parsed.protocol}` }
  }
  if (parsed.username || parsed.password) {
    return { ok: false, reason: "URL contains embedded credentials" }
  }
  if (!isLocalHttp && !allowedHosts.has(parsed.hostname.toLowerCase())) {
    return { ok: false, reason: `unexpected host: ${parsed.hostname}` }
  }
  if (deleteUrl && raw === deleteUrl) {
    return { ok: false, reason: "URL matches delete_url" }
  }
  // Reject ImgBB management/delete URL pattern: https://ibb.co/<id>/<delete_hash>
  if (parsed.hostname.toLowerCase() === "ibb.co") {
    const parts = parsed.pathname.split("/").filter(Boolean)
    if (parts.length >= 2) {
      return { ok: false, reason: "URL looks like an ibb.co management/delete link" }
    }
  }
  return {
    ok: true,
    scheme: parsed.protocol,
    host: parsed.host,
    pathShape: parsed.pathname.replace(/[A-Za-z0-9_-]{6,}/g, "<token>"),
  }
}

export function parseAndSanitizeImgbbResponse(rawText, { allowLocalHttp = false, secret = "" } = {}) {
  let body
  try {
    body = JSON.parse(rawText)
  } catch (err) {
    return {
      ok: false,
      unreadableResponse: true,
      warning: "Response was not valid JSON; if bytes reached ImgBB, the file may still be public.",
      error: redactSecret(err?.message ?? "JSON parse failed", secret),
    }
  }

  if (!body || typeof body !== "object") {
    return {
      ok: false,
      unreadableResponse: true,
      warning: "Response JSON was not an object; the file may still be public.",
      error: "non-object JSON body",
    }
  }

  if (body.success !== true || !body.data || typeof body.data !== "object") {
    const errMsg = body?.error?.message ?? body?.status_txt ?? "upload rejected"
    const errCode = body?.error?.code ?? body?.status_code ?? body?.status ?? null
    return {
      ok: false,
      unreadableResponse: false,
      providerError: {
        code: errCode,
        message: redactSecret(errMsg, secret),
      },
    }
  }

  const data = body.data
  const deleteUrl = typeof data.delete_url === "string" ? data.delete_url : null
  const directCandidate = typeof data.url === "string" ? data.url : (typeof data.image?.url === "string" ? data.image.url : null)
  const directCheck = validatePublicUrl(directCandidate, {
    allowLocalHttp,
    allowedHosts: ALLOWED_DIRECT_HOSTS,
    deleteUrl,
  })
  const viewerCheck = typeof data.url_viewer === "string"
    ? validatePublicUrl(data.url_viewer, { allowLocalHttp, allowedHosts: ALLOWED_VIEWER_HOSTS, deleteUrl })
    : { ok: false, reason: "absent" }
  const displayCheck = typeof data.display_url === "string"
    ? validatePublicUrl(data.display_url, { allowLocalHttp, allowedHosts: ALLOWED_DIRECT_HOSTS, deleteUrl })
    : { ok: false, reason: "absent" }

  let deleteUrlHost = null
  if (deleteUrl) {
    try {
      deleteUrlHost = new URL(deleteUrl).host
    } catch {
      deleteUrlHost = "unparseable"
    }
  }

  return {
    ok: directCheck.ok,
    unreadableResponse: false,
    apiStatus: body.status ?? null,
    directUrlValid: directCheck.ok,
    directUrlSummary: directCheck.ok ? { scheme: directCheck.scheme, host: directCheck.host, pathShape: directCheck.pathShape } : { error: directCheck.reason },
    viewerUrlValid: viewerCheck.ok,
    viewerUrlSummary: viewerCheck.ok ? { scheme: viewerCheck.scheme, host: viewerCheck.host, pathShape: viewerCheck.pathShape } : { error: viewerCheck.reason },
    displayUrlValid: displayCheck.ok,
    displayMatchesDirect: Boolean(directCandidate && data.display_url && directCandidate === data.display_url),
    imageUrlMatchesTopUrl: Boolean(directCandidate && data.image?.url && directCandidate === data.image.url),
    hasDeleteUrl: Boolean(deleteUrl),
    deleteUrlHost,
    deleteUrlDistinctFromPublic: Boolean(deleteUrl && deleteUrl !== directCandidate && deleteUrl !== data.url_viewer && deleteUrl !== data.display_url),
    reportedMeta: {
      width: data.width ?? null,
      height: data.height ?? null,
      size: data.size ?? null,
      expiration: data.expiration ?? null,
      mime: data.image?.mime ?? null,
      extension: data.image?.extension ?? null,
    },
    // Private fields are NEVER printed to stdout or written to REPORT.md;
    // the runner stores them only in private scratch with 0600 permissions.
    privateLinks: {
      url: directCandidate,
      display_url: typeof data.display_url === "string" ? data.display_url : null,
      url_viewer: typeof data.url_viewer === "string" ? data.url_viewer : null,
      delete_url: deleteUrl,
    },
  }
}
