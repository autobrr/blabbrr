import assert from "node:assert/strict"
import { execFileSync } from "node:child_process"
import { once } from "node:events"
import { readFileSync, writeFileSync } from "node:fs"
import { createServer } from "node:https"
import { join } from "node:path"

import { run } from "../../native/fixtures.mjs"
import { baseUrl, openPage, openSettings, writeHeaders } from "./browser.mjs"

const dir = process.env.BLABBRR__DEMO_DIR
const file = name => join(dir, name)
const openssl = (...args) => execFileSync("openssl", args, { cwd: dir, stdio: "pipe" })
writeFileSync(file("tls.cnf"), `[req]
distinguished_name=names
[names]
[authority]
basicConstraints=critical,CA:TRUE
keyUsage=critical,keyCertSign,cRLSign
[host]
basicConstraints=critical,CA:FALSE
subjectAltName=IP:127.0.0.1
extendedKeyUsage=serverAuth
`)
const request = ["req", "-config", "tls.cnf", "-new", "-nodes", "-newkey", "rsa:2048"]
openssl(...request, "-x509", "-extensions", "authority", "-days", "1", "-subj", "/CN=Fixture", "-keyout", "ca.key", "-out", "ca.pem")
openssl(...request, "-subj", "/CN=127.0.0.1", "-keyout", "host.key", "-out", "host.csr")
openssl("x509", "-req", "-in", "host.csr", "-CA", "ca.pem", "-CAkey", "ca.key", "-CAcreateserial", "-out", "host.pem", "-days", "1", "-extfile", "tls.cnf", "-extensions", "host")

const marker = "synthetic-photos-key"
const received = []
const sending = Promise.withResolvers()
const cancelled = Promise.withResolvers()
function within(promise) {
  return Promise.race([promise, new Promise((_, reject) => {
    setTimeout(() => reject(Error("The transfer did not change state")), 6000).unref()
  })])
}
const provider = createServer({ key: readFileSync(file("host.key")), cert: readFileSync(file("host.pem")) }, async (req, res) => {
  assert.equal(req.url, "/api/v1/upload")
  res.setHeader("Access-Control-Allow-Origin", new URL(baseUrl).origin)
  res.setHeader("Access-Control-Allow-Methods", "POST")
  res.setHeader("Access-Control-Allow-Headers", "X-API-Key")
  if (req.method === "OPTIONS") return res.writeHead(204).end()
  assert.equal(req.method, "POST")
  assert.equal(req.headers["x-api-key"], marker)
  for (const header of ["cookie", "x-requested-with", "referer", "authorization"]) assert.equal(req.headers[header], undefined)
  const data = await new Response(req, { headers: { "content-type": req.headers["content-type"] } }).formData()
  const content = await data.get("file").text()
  received.push(content)
  if (content === "cancel") {
    res.on("close", cancelled.resolve)
    sending.resolve()
    return
  }
  if (content === "unreadable") return res.end("{")
  if (content === "lost") {
    res.writeHead(201, { "Content-Length": 200 })
    return res.write("{", () => res.destroy())
  }
  if (content === "redirect") return res.writeHead(307, { Location: "/wrong" }).end()
  const filename = content === "web" ? "browser.txt" : "native.txt"
  res.writeHead(received.filter(value => value === content).length === 2 ? 200 : 201, { "Content-Type": "application/json" })
  res.end(JSON.stringify({ filename, url: "https://ignored.invalid/manage" }))
})
provider.listen(0, "127.0.0.1")
await once(provider, "listening")
const base = "https://127.0.0.1:" + provider.address().port + "/"
writeFileSync(file("provider"), base)

async function chromium() {
  const { browser, page, context } = await openPage({ width: 1280, height: 840 }, { ignoreHTTPSErrors: true, reducedMotion: "reduce", hasTouch: true })
  page.setDefaultTimeout(6000)
  const button = name => page.getByRole("button", { name, exact: true })
  const field = name => page.getByLabel(name, { exact: true })
  const add = button("Add a destination")
  const panel = page.locator('[data-panel="settings"]')
  const draft = page.locator(".composer textarea")
  const attach = (...files) => page.locator(".composer input[type=file]").first().setInputFiles(files.map(text => ({
    name: text + ".txt", mimeType: "text/plain", buffer: Buffer.from(text),
  })))
  try {
    await page.locator(".room").filter({ hasText: "#lounge" }).first().click()
    await button("Set up uploads").click()
    for (const [name, address, key] of [["Photos", base, marker], ["Other", "https://[::ffff:192.0.2.1]/other/", "second-key"]]) {
      await add.click()
      for (const [label, value] of [["Name", name], ["Upload URL", address], ["Public file URL", address], ["Upload-only API key", key]]) await field(label).fill(value)
      await button("Save").click()
      await panel.getByRole("article", { name }).waitFor()
    }
    await button("Edit").first().click()
    assert.equal(await field("Upload-only API key").inputValue(), "")
    const layout = []
    for (const width of [390, 639, 640, 1280]) {
      await page.setViewportSize({ width, height: 840 })
      await page.waitForFunction(({ width, view }) => {
        const node = document.querySelector('[data-panel="settings"]')
        return innerWidth === width && node?.querySelector(`.settings[data-view="${view}"]`) && !node.getAnimations().length
      }, { width, view: width < 640 ? "section" : "split" })
      const fields = {}
      for (const label of ["Name", "Upload URL", "Public file URL", "Upload-only API key"]) {
        const input = field(label)
        const { x, width: w, height: h } = await input.boundingBox()
        assert.ok(x > 0 && x + w < width, JSON.stringify({ width, label, x, w }))
        fields[await input.getAttribute("id")] = [x, w, h]
      }
      layout.push({ width, fields })
    }
    writeFileSync(file("destinations.json"), JSON.stringify(layout))
    await button("Cancel").tap()
    await panel.locator('button[aria-label="Close"]').click()
    const choose = page.getByRole("button", { name: /^Photos ·/ })
    await attach("web")
    await choose.click()
    await button("Cancel").click()
    assert.deepEqual(received, [])
    assert.equal(await draft.inputValue(), "")
    const collection = new URL("/api/upload-destinations", baseUrl)
    const listed = await context.request.get(collection.href)
    const text = await listed.text()
    assert.ok(!text.includes(marker) && !text.includes("second-key"))
    const [{ version, service, uploadBase, readBase }] = JSON.parse(text).destinations
    const path = collection.href + "/" + version.id
    const request = { ...writeHeaders }
    await attach("cancel", "stale")
    await choose.click()
    await button("Allow uploads").click()
    await within(sending.promise)
    const change = await context.request.put(path, { headers: request, data: { version, service, uploadBase, readBase, apiKey: marker } })
    assert.equal(change.status(), 200)
    await page.getByText(/Upload settings changed.*already be public/).first().waitFor()
    await within(cancelled.promise)
    const stale = await context.request.post(path + "/grant", { headers: request, data: { version, size: 5, mediaType: "text/plain" } })
    assert.equal(stale.status(), 409)
    assert.ok(!(await stale.text()).includes(marker))
    assert.equal(await draft.inputValue(), "")
    assert.deepEqual(received, ["cancel"])
    await attach("web", "web", "unreadable", "redirect", "lost")
    await choose.click()
    await button("Choose again").waitFor()
    assert.match(await page.locator(".composer").innerText(), /unreadable.txt.*may be public/)
    assert.deepEqual(received, ["cancel", "web", "web", "unreadable", "redirect", "lost"])
    assert.deepEqual((await draft.inputValue()).trim().split(/\s+/), Array(2).fill(base + "browser.txt"))
    await draft.press("Enter")
    await page.waitForFunction(() => document.querySelector(".composer textarea").value === "")
    await openSettings(page, "uploads")
    await add.waitFor()
    assert.ok(!(await page.locator("body").innerText()).includes(marker))
    assert.ok(!JSON.stringify(await context.storageState({ indexedDB: true })).includes(marker))
  } finally {
    await browser.close()
  }
}

try {
  await chromium()
  await run(process.argv.slice(2), {}, line => console.log(line))
  assert.equal(readFileSync(file("rune-link"), "utf8"), base + "native.txt")
  assert.deepEqual(received.slice(6), [readFileSync(file("rune.txt"), "utf8")])
} finally {
  provider.close()
  provider.closeAllConnections()
}
