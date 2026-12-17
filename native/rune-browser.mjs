import assert from "node:assert/strict"
import { readFileSync } from "node:fs"
import { baseUrl, openPage } from "../web/e2e/browser.mjs"

const start = new URL(readFileSync(0, "utf8"))
assert.equal(start.origin, new URL(baseUrl).origin)
assert.equal(start.pathname, "/api/auth/oidc/rune")
const { browser, page, context } = await openPage(undefined, {}, { url: start.href, signedIn: false, ready: "a" })
try {
  assert.equal(new URL(page.url()).origin, process.env.BLABBRR__OIDC_ISSUER)
  await page.getByRole("link", { name: process.argv[2] }).click()
  await page.waitForURL(url => url.hostname === "127.0.0.1" && url.port === start.searchParams.get("port") && url.pathname === "/blabbrr")
  assert.equal((await context.request.get(new URL("/api/auth/me", baseUrl).href)).status(), 401)
} finally {
  await browser.close()
}
