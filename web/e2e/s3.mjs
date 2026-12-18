import assert from "node:assert/strict"
import { once } from "node:events"
import { readFileSync, writeFileSync } from "node:fs"
import { createServer } from "node:https"

import { run } from "../../native/fixtures.mjs"
import { baseUrl, openPage, openSettings, writeHeaders } from "./browser.mjs"
import { file, tls } from "./upload-host.mjs"

const marker = "synthetic149secret"
const received = []
const links = new Map()
const sending = Promise.withResolvers()
const cancelled = Promise.withResolvers()
function within(promise) {
  return Promise.race([promise, new Promise((_, reject) => {
    setTimeout(() => reject(Error("Bucket transfer did not change state")), 12000).unref()
  })])
}

const provider = createServer(tls, async (req, res) => {
  const { pathname, searchParams } = new URL(req.url, base)
  assert.match(pathname, /^\/travel\/[A-Z2-7]{26,}(?:\.webp)?$/)
  res.setHeader("Access-Control-Allow-Origin", new URL(baseUrl).origin)
  res.setHeader("Access-Control-Allow-Methods", "PUT")
  res.setHeader("Access-Control-Allow-Headers", "Content-Type, Content-Disposition")
  if (req.method === "OPTIONS") return res.writeHead(204).end()
  assert.equal(req.method, "PUT")
  assert.equal(searchParams.get("X-Amz-SignedHeaders"), "content-disposition;content-length;content-type;host")
  assert.match(searchParams.get("X-Amz-Signature") ?? "", /^[0-9a-f]{64}$/)
  assert.ok(!req.url.includes(marker))
  for (const header of ["cookie", "x-requested-with", "referer", "authorization", "x-api-key"]) assert.equal(req.headers[header], undefined)
  const bytes = Buffer.from(await new Response(req).arrayBuffer())
  if (bytes.length > 65536) return res.writeHead(413).end()
  if (pathname.endsWith(".webp")) {
    assert.equal(req.headers["content-type"], "image/webp")
    assert.match(req.headers["content-disposition"], /^inline; filename=/)
    assert.ok(!req.headers["content-disposition"].includes("location"))
    assert.equal(bytes.toString("ascii", 8, 12), "WEBP")
    assert.ok(bytes.length < 65536 && !bytes.includes("SYNTH_GPS"))
    const client = req.headers.origin ? "web-photo" : "rune-photo"
    received.push(client)
    links.set(client, readBase + pathname.split("/").pop())
    return res.writeHead(200).end()
  }
  const content = bytes.toString()
  assert.equal(Number(req.headers["content-length"]), Buffer.byteLength(content))
  assert.match(req.headers["content-disposition"], /^attachment; filename=/)
  if (!req.headers.origin) assert.equal(req.headers["content-type"], "application/octet-stream")
  else assert.equal(req.headers["content-type"], content === "active" ? "text/html" : "text/plain")
  received.push(content)
  links.set(content, readBase + pathname.split("/").pop())
  if (content === "cancel") {
    res.on("close", cancelled.resolve)
    sending.resolve()
    return
  }
  if (content === "denied") return res.writeHead(403).end(marker)
  if (content === "lost") {
    res.writeHead(200, { "Content-Length": 100 })
    return res.write("x", () => res.destroy())
  }
  if (content === "unexpected") return res.writeHead(200).end("not an S3 response")
  if (content === "cors") res.removeHeader("Access-Control-Allow-Origin")
  if (content === "redirect") return res.writeHead(307, { Location: "/wrong" }).end()
  res.writeHead(200).end()
})
provider.listen(0, "127.0.0.1")
await once(provider, "listening")
const base = "https://127.0.0.1:" + provider.address().port + "/"
const readBase = "https://read.example.test/photos/"
writeFileSync(file("provider"), base)
writeFileSync(file("public"), readBase)
writeFileSync(file("fixture-token"), marker)

async function chromium() {
  const { browser, page, context } = await openPage({ width: 1280, height: 840 }, { ignoreHTTPSErrors: true, reducedMotion: "reduce", hasTouch: true })
  page.setDefaultTimeout(12000)
  const button = name => page.getByRole("button", { name, exact: true })
  const radio = name => page.getByRole("radio", { name, exact: true })
  const panel = page.locator('[data-panel="settings"]')
  const draft = page.locator(".composer textarea")
  const row = name => panel.getByRole("article", { name, exact: true })
  const setDefault = async name => {
    await row(name).getByRole("button", { name: "Set as default" }).click()
    await row(name).getByText("Default", { exact: true }).waitFor()
    await panel.locator('button[aria-label="Close"]').click()
  }
  const choosePhotos = async () => {
    const photos = page.getByRole("button", { name: /^Photos / })
    await photos.getByText(base + "travel/", { exact: true }).waitFor()
    await photos.click()
  }
  const attach = async (...files) => {
    await page.locator(".composer input[type=file]").first().setInputFiles(files.map(text => ({
      name: text + ".txt", mimeType: "text/plain", buffer: Buffer.from(text),
    })))
    await choosePhotos()
  }
  try {
    await page.locator(".room").filter({ hasText: "#lounge" }).first().click()
    await button("Set up uploads").click()
    await button("Add a destination").click()
    await radio("S3").tap()
    await radio("Path").press("ArrowRight")
    await radio("Virtual-hosted").press("Space")
    assert.equal(await radio("Virtual-hosted").getAttribute("aria-checked"), "true")
    await radio("Path").tap()
    const values = { name: "Photos", uploadBase: base, readBase, bucket: "travel", region: "us-east-1", accessKeyId: "synthetic149", apiKey: marker, sessionToken: "" }
    const layout = []
    for (const width of [390, 639, 640, 1280]) {
      await page.setViewportSize({ width, height: 840 })
      await page.waitForFunction(({ width, view }) => {
        const node = document.querySelector('[data-panel="settings"]')
        return innerWidth === width && node?.querySelector(`.settings[data-view="${view}"]`) && !node.getAnimations().length
      }, { width, view: width < 640 ? "section" : "split" })
      const fields = {}
      const inputs = Object.keys(values).map(id => [id, page.locator("#destination-" + id)])
      for (const [id, control] of [...inputs, ["addressing-path", radio("Path")], ["addressing-virtual", radio("Virtual-hosted")], ["service-s3", radio("S3")]]) {
        const { x, width: w, height: h } = await control.boundingBox()
        assert.ok(x > 0 && x + w < width)
        fields["destination-" + id] = [x, w, h]
      }
      layout.push({ width, fields })
    }
    writeFileSync(file("s3.json"), JSON.stringify(layout))
    for (const [id, value] of Object.entries(values)) await page.locator("#destination-" + id).fill(value)
    await button("Save").click()
    await panel.getByRole("article", { name: "Photos" }).waitFor()
    await button("Edit").click()
    for (const id of ["accessKeyId", "apiKey", "sessionToken"]) assert.equal(await page.locator("#destination-" + id).inputValue(), "")
    await button("Cancel").click()
    await button("Add a destination").click()
    for (const [id, value] of Object.entries({ name: "Other", uploadBase: base, readBase, apiKey: "other-key" })) await page.locator("#destination-" + id).fill(value)
    await button("Save").click()
    await setDefault("Other")
    await attach("decline")
    await page.getByText(base + "travel/", { exact: true }).waitFor()
    await button("Cancel").tap()
    assert.deepEqual(received, [])
    const collection = new URL("/api/upload-destinations", baseUrl)
    const listed = await (await context.request.get(collection.href)).text()
    assert.ok(!listed.includes("synthetic149"))
    const [{ version }] = JSON.parse(listed).destinations
    const path = collection.href + "/" + version.id
    await attach("cancel", "stale")
    await button("Allow uploads").click()
    await within(sending.promise)
    const change = await context.request.put(path, { headers: writeHeaders, data: { ...values, version, service: "s3", addressing: "path" } })
    assert.equal(change.status(), 200)
    await page.getByText(/Upload settings changed.*already be public/).first().waitFor()
    await within(cancelled.promise)
    assert.equal((await context.request.post(path + "/grant", { headers: writeHeaders, data: { version, size: 5, mediaType: "text/plain" } })).status(), 409)
    assert.deepEqual(received, ["cancel"])
    await attach("denied")
    await page.getByText(/check the bucket credentials/).first().waitFor()
    assert.equal(await draft.inputValue(), "")
    const photo = await page.evaluate(() => {
      const canvas = document.createElement("canvas")
      canvas.width = 1024
      canvas.height = 768
      canvas.getContext("2d").fillRect(0, 0, 1024, 768)
      return canvas.toDataURL().split(",")[1]
    })
    const buffer = Buffer.concat([Buffer.from(photo, "base64"), Buffer.from("SYNTH_GPS"), Buffer.alloc(1 << 20)])
    writeFileSync(file("location.png"), buffer)
    await page.locator(".composer input[type=file]").first().setInputFiles({ name: "location.png", mimeType: "image/png", buffer })
    await choosePhotos()
    await button("Optimized").tap()
    await page.waitForFunction(() => document.querySelector(".composer textarea").value.trim().endsWith(".webp"))
    await openSettings(page, "uploads")
    await row("Other").getByText("Default", { exact: true }).waitFor()
    await setDefault("Photos")
    await draft.evaluate(node => {
      const data = new DataTransfer()
      for (const text of ["web", "lost", "redirect", "cors", "active", "second"]) {
        const active = text === "active"
        data.items.add(new File([text], text + (active ? ".html" : ".txt"), { type: active ? "text/html" : "text/plain" }))
      }
      node.dispatchEvent(new DragEvent("drop", { dataTransfer: data, bubbles: true }))
    })
    await button("Choose again").waitFor()
    assert.match(await page.locator(".composer").innerText(), /lost.txt.*may be public/)
    assert.deepEqual((await draft.inputValue()).trim().split(/\s+/), [links.get("web-photo"), links.get("web"), links.get("active"), links.get("second")])
    assert.deepEqual(received, ["cancel", "denied", "web-photo", "web", "lost", "redirect", "cors", "active", "second"])
    const saved = await (await context.request.get(collection.href)).json()
    assert.equal(saved.default, version.id)
    assert.ok(!/synthetic149|X-Amz-/.test(JSON.stringify(await context.storageState({ indexedDB: true }))))
  } finally {
    await browser.close()
  }
}

try {
  await chromium()
  await run(process.argv.slice(2), {}, line => console.log(line))
  assert.equal(readFileSync(file("rune-link"), "utf8"), links.get("rune"))
  assert.equal(readFileSync(file("rune-photo"), "utf8"), links.get("rune-photo"))
  assert.equal(readFileSync(file("rune-last"), "utf8"), links.get("last"))
  assert.deepEqual(received.slice(9), ["rune", "rune-photo", "denied", "lost", "redirect", "unexpected", "last"])
} finally {
  provider.close()
  provider.closeAllConnections()
}
