import { createHash, generateKeyPairSync, randomBytes, sign } from "node:crypto"
import { once } from "node:events"
import { mkdtempSync, rmSync, writeFileSync } from "node:fs"
import { createServer } from "node:http"
import { tmpdir } from "node:os"
import { join } from "node:path"

const encode = data => Buffer.from(JSON.stringify(data)).toString("base64url")
const random = () => randomBytes(32).toString("base64url")

export async function withProvider(callback, run) {
  const { privateKey, publicKey } = generateKeyPairSync("rsa", { modulusLength: 2048 })
  const secret = random()
  const pending = new Map()
  let online = true
  const server = createServer(async (req, res) => {
    const { pathname, searchParams: params } = new URL(req.url, issuer)
    if (pathname === "/discovery" && req.method === "PUT") {
      online = params.get("online") === "true"
      return res.writeHead(204).end()
    }
    if (!online) return res.writeHead(503).end()
    const json = body => res.writeHead(200, { "Content-Type": "application/json" }).end(JSON.stringify(body))
    if (pathname === "/.well-known/openid-configuration") return json({
      issuer,
      authorization_endpoint: issuer + "/authorize",
      token_endpoint: issuer + "/token",
      jwks_uri: issuer + "/keys",
    })
    if (pathname === "/keys") return json({ keys: [publicKey.export({ format: "jwk" })] })
    if (pathname === "/authorize" && params.get("client_id") === "chat" && params.get("redirect_uri") === callback
      && params.get("code_challenge_method") === "S256" && params.get("nonce") && params.get("state")) {
      const destinations = ["Ada", "Bryn", "Cancel"].map(name => {
        const target = new URL(callback)
        target.searchParams.set("state", params.get("state"))
        if (name === "Cancel") target.searchParams.set("error", "access_denied")
        else {
          const code = random()
          pending.set(code, { name, params })
          target.searchParams.set("code", code)
        }
        return `<a href="${target.href}">${name}</a>`
      })
      return res.writeHead(200, { "Content-Type": "text/html", "Cache-Control": "no-store" }).end(destinations.join(" "))
    }
    if (pathname === "/token" && req.headers.authorization === "Basic " + Buffer.from("chat:" + secret).toString("base64")) {
      let body = ""
      for await (const chunk of req) body += chunk
      const form = new URLSearchParams(body)
      const grant = pending.get(form.get("code"))
      pending.delete(form.get("code"))
      const challenge = createHash("sha256").update(form.get("code_verifier") ?? "").digest("base64url")
      if (grant && form.get("redirect_uri") === callback && challenge === grant.params.get("code_challenge")) {
        const now = Math.floor(Date.now() / 1000)
        const claims = { iss: issuer, sub: grant.name, aud: "chat", iat: now, exp: now + 60, nonce: grant.params.get("nonce") }
        const data = encode({ alg: "RS256" }) + "." + encode(claims)
        const id = data + "." + sign("sha256", Buffer.from(data), privateKey).toString("base64url")
        return json({ token_type: "Bearer", access_token: random(), id_token: id })
      }
    }
    res.writeHead(400).end()
  })
  server.listen(0, "127.0.0.1")
  await once(server, "listening")
  const issuer = "http://127.0.0.1:" + server.address().port
  const directory = mkdtempSync(join(tmpdir(), "blabbrr-oidc-"))
  try {
    const file = join(directory, "secret")
    writeFileSync(file, secret + "\n", { mode: 0o600 })
    await run({
      BLABBRR__OIDC_ENABLED: "true",
      BLABBRR__OIDC_ISSUER: issuer,
      BLABBRR__OIDC_CLIENT_ID: "chat",
      BLABBRR__OIDC_CLIENT_SECRET: random(),
      BLABBRR__OIDC_CLIENT_SECRET_FILE: file,
      BLABBRR__OIDC_REDIRECT_URL: callback,
    })
  } finally {
    server.close()
    server.closeAllConnections()
    rmSync(directory, { recursive: true, force: true })
  }
}
