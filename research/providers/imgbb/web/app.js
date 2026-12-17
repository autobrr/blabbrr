import { parseAndSanitizeImgbbResponse, redactSecret } from "/validate.mjs"

// Set a synthetic chat session cookie on this app origin so we can prove
// direct provider uploads never send chat cookies (credentials: "omit").
document.cookie = "blabbrr_session=synthetic-chat-cookie-marker; path=/; SameSite=Lax"

function base64ToUint8Array(b64) {
  const bin = atob(b64)
  const out = new Uint8Array(bin.length)
  for (let i = 0; i < bin.length; i++) {
    out[i] = bin.charCodeAt(i)
  }
  return out
}

window.runImgbbProbe = async function runImgbbProbe(cfg) {
  const {
    endpoint,
    key,
    keyPlacement = "form",
    filename = "probe.png",
    mime = "image/png",
    bytesBase64,
    expiration = null,
    name = null,
    timeoutMs = 15000,
    abortAfterMs = null,
    allowLocalHttp = false,
  } = cfg

  const bytes = base64ToUint8Array(bytesBase64)
  const target = new URL(endpoint)
  const form = new FormData()
  form.append("image", new File([bytes], filename, { type: mime }))

  if (keyPlacement === "query") {
    target.searchParams.set("key", key)
    if (expiration !== null && expiration !== undefined) {
      target.searchParams.set("expiration", String(expiration))
    }
    if (name) {
      target.searchParams.set("name", name)
    }
  } else {
    form.append("key", key)
    if (expiration !== null && expiration !== undefined) {
      form.append("expiration", String(expiration))
    }
    if (name) {
      form.append("name", name)
    }
  }

  const controller = new AbortController()
  const timeoutId = setTimeout(() => controller.abort(new Error("timeout")), timeoutMs)
  let abortId = null
  if (typeof abortAfterMs === "number" && abortAfterMs >= 0) {
    abortId = setTimeout(() => controller.abort(new Error("interrupted-by-client")), abortAfterMs)
  }

  const startedAt = performance.now()
  try {
    const response = await fetch(target.toString(), {
      method: "POST",
      body: form,
      mode: "cors",
      credentials: "omit",
      redirect: "error",
      referrerPolicy: "no-referrer",
      signal: controller.signal,
    })

    const elapsedMs = Math.round(performance.now() - startedAt)
    const headers = {}
    for (const [k, v] of response.headers.entries()) {
      headers[k.toLowerCase()] = v
    }
    const rawText = await response.text()
    const parsed = parseAndSanitizeImgbbResponse(rawText, { allowLocalHttp, secret: key })

    return {
      ok: response.ok && parsed.ok,
      pageOrigin: window.location.origin,
      keyPlacement,
      httpStatus: response.status,
      responseType: response.type,
      redirected: response.redirected,
      elapsedMs,
      visibleHeaders: headers,
      responseReadable: true,
      rawBodyLength: rawText.length,
      parsed,
    }
  } catch (err) {
    const elapsedMs = Math.round(performance.now() - startedAt)
    const aborted = controller.signal.aborted
    const abortReason = aborted ? String(controller.signal.reason?.message ?? controller.signal.reason ?? "aborted") : null
    return {
      ok: false,
      pageOrigin: window.location.origin,
      keyPlacement,
      httpStatus: null,
      responseReadable: false,
      aborted,
      abortReason,
      elapsedMs,
      errorName: err?.name ?? "Error",
      errorMessage: redactSecret(err?.message ?? String(err), key),
    }
  } finally {
    clearTimeout(timeoutId)
    if (abortId !== null) clearTimeout(abortId)
  }
}

document.getElementById("status").textContent = "Harness loaded on " + window.location.origin
