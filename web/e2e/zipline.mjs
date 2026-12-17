import assert from "node:assert/strict"
import { once } from "node:events"
import { readFileSync, writeFileSync } from "node:fs"
import { createServer } from "node:https"

import { run } from "../../native/fixtures.mjs"
import { baseUrl, openPage, writeHeaders } from "./browser.mjs"
import { file, tls } from "./upload-host.mjs"

const marker = "synthetic-zipline-token"
const received = []
const sending = Promise.withResolvers()
const cancelled = Promise.withResolvers()
function within(promise) {
  return Promise.race([promise, new Promise((_, reject) => {
    setTimeout(() => reject(Error("Zipline transfer did not change state")), 12000).unref()
  })])
}
const provider = createServer(tls, async (req, res) => {
  assert.equal(req.url, "/api/upload")
  res.setHeader("Access-Control-Allow-Origin", new URL(baseUrl).origin)
  res.setHeader("Access-Control-Allow-Methods", "POST")
  res.setHeader("Access-Control-Allow-Headers", "Authorization")
  if (req.method === "OPTIONS") return res.writeHead(204).end()
  assert.equal(req.method, "POST")
  assert.equal(req.headers.authorization, marker)
  for (const header of ["cookie", "x-requested-with", "referer", "x-api-key"]) assert.equal(req.headers[header], undefined)
  const data = await new Response(req, { headers: { "content-type": req.headers["content-type"] } }).formData()
  const content = await data.get("file").text()
  received.push(content)
  if (content === "cancel") {
    res.on("close", cancelled.resolve)
    sending.resolve()
    return
  }
  if (content === "denied") return res.writeHead(401).end(marker)
  if (content === "blocked") return res.writeHead(400).end(marker)
  if (content === "lost") {
    res.writeHead(200, { "Content-Length": 200 })
    return res.write("{", () => res.destroy())
  }
  if (content === "cors") res.removeHeader("Access-Control-Allow-Origin")
  if (content === "redirect") return res.writeHead(307, { Location: "/wrong" }).end()
  const name = content === "rune" ? "Bob's photo.txt" : content + ".txt"
  const route = content === "rune" ? "" : "u/"
  const url = (content === "wrong" ? base : readBase) + route + encodeURIComponent(name)
  res.end(JSON.stringify({ files: [{ name, url }], url: base + "api/upload" }))
})
provider.listen(0, "127.0.0.1")
await once(provider, "listening")
const base = "https://127.0.0.1:" + provider.address().port + "/"
const readBase = "https://read.example.test/"
writeFileSync(file("provider"), base)
writeFileSync(file("public"), readBase)
writeFileSync(file("fixture-token"), marker)

async function chromium() {
  const { browser, page, context } = await openPage({ width: 1280, height: 840 }, { ignoreHTTPSErrors: true, reducedMotion: "reduce", hasTouch: true })
  page.setDefaultTimeout(12000)
  const button = name => page.getByRole("button", { name, exact: true })
  const field = name => page.getByLabel(name, { exact: true })
  const panel = page.locator('[data-panel="settings"]')
  const draft = page.locator(".composer textarea")
  const choose = page.getByRole("button", { name: /^Team ·/ })
  const attach = async (...files) => {
    await page.locator(".composer input[type=file]").first().setInputFiles(files.map(text => ({
      name: text + ".txt", mimeType: "text/plain", buffer: Buffer.from(text),
    })))
    await choose.click()
  }
  try {
    await page.locator(".room").filter({ hasText: "#lounge" }).first().click()
    await button("Set up uploads").click()
    await button("Add a destination").click()
    await field("Name").fill("Team")
    await field("Upload-only API key").fill("other-key")
    const chibi = page.getByRole("radio", { name: "Chibisafe" })
    const zip = page.getByRole("radio", { name: "Zipline" })
    await chibi.press("ArrowRight")
    await zip.and(page.locator(":focus")).waitFor()
    await page.keyboard.press("Space")
    await field("Token").waitFor()
    assert.equal(await zip.getAttribute("aria-checked"), "true")
    assert.equal(await field("Name").inputValue(), "Team")
    assert.equal(await field("Token").inputValue(), "")
    assert.match(await panel.innerText(), /full account access/)
    const layout = []
    for (const width of [390, 639, 640, 1280]) {
      await page.setViewportSize({ width, height: 840 })
      await page.waitForFunction(({ width, view }) => {
        const node = document.querySelector('[data-panel="settings"]')
        return innerWidth === width && node?.querySelector(`.settings[data-view="${view}"]`) && !node.getAnimations().length
      }, { width, view: width < 640 ? "section" : "split" })
      const offset = await zip.evaluate(option => {
        const label = document.createRange()
        label.selectNodeContents(option.firstChild)
        const text = label.getBoundingClientRect()
        const button = option.getBoundingClientRect()
        return (text.left + text.right - button.left - button.right) / 2
      })
      assert.ok(Math.abs(offset) <= 1, `Zipline label off centre by ${offset}px at ${width}px`)
      const fields = {}
      for (const [id, control] of [
        ["service-chibisafe", chibi], ["service-zipline", zip], ["name", field("Name")], ["uploadBase", field("Upload URL")],
        ["readBase", field("Public file URL (optional)")], ["apiKey", field("Token")],
      ]) {
        const { x, width: w, height: h } = await control.boundingBox()
        assert.ok(x > 0 && x + w < width)
        fields["destination-" + id] = [x, w, h]
      }
      assert.ok(Math.abs(fields["destination-service-chibisafe"][1] - fields["destination-service-zipline"][1]) <= 1)
      layout.push({ width, fields })
    }
    writeFileSync(file("zipline.json"), JSON.stringify(layout))
    await field("Upload URL").fill(base)
    await field("Public file URL (optional)").fill(readBase)
    await field("Token").fill(marker)
    await button("Save").click()
    await panel.getByRole("article", { name: "Team" }).waitFor()
    await button("Edit").click()
    await panel.getByText(/different address from the upload URL.*Leave blank to use the upload origin.*resets approval/).waitFor()
    const token = await field("Token").boundingBox()
    const clear = panel.getByRole("checkbox", { name: "Clear saved token" })
    const box = await clear.boundingBox()
    const gap = token.y - box.y - box.height
    assert.ok(gap >= 0 && gap <= 12, `Clear saved token is ${gap}px from Token`)
    await clear.tap()
    assert.ok(await field("Token").isDisabled())
    await button("Cancel").tap()
    await button("Add a destination").click()
    for (const [label, value] of [["Name", "Other"], ["Upload URL", base], ["Public file URL", base], ["Upload-only API key", "other-key"]]) await field(label).fill(value)
    await button("Save").click()
    await panel.getByRole("article", { name: "Other" }).waitFor()
    await panel.locator('button[aria-label="Close"]').click()
    await attach("decline")
    await page.getByText(readBase, { exact: true }).waitFor()
    await button("Cancel").tap()
    assert.deepEqual(received, [])
    const collection = new URL("/api/upload-destinations", baseUrl)
    const listed = await (await context.request.get(collection.href)).text()
    assert.ok(!listed.includes(marker) && !listed.includes("other-key"))
    const [{ version, service, uploadBase }] = JSON.parse(listed).destinations
    assert.equal(service, "zipline")
    const path = collection.href + "/" + version.id
    await attach("cancel", "stale")
    await button("Allow uploads").click()
    await within(sending.promise)
    const change = await context.request.put(path, { headers: writeHeaders, data: { version, service, uploadBase, readBase, apiKey: marker } })
    assert.equal(change.status(), 200)
    await page.getByText(/Upload settings changed.*already be public/).first().waitFor()
    await within(cancelled.promise)
    const stale = await context.request.post(path + "/grant", { headers: writeHeaders, data: { version, size: 5, mediaType: "text/plain" } })
    assert.equal(stale.status(), 409)
    assert.ok(!(await stale.text()).includes(marker))
    assert.deepEqual(received, ["cancel"])
    await attach("denied")
    await page.getByText(/check the Zipline token/).first().waitFor()
    await attach("blocked")
    await page.getByText(/refused this file or file type/).first().waitFor()
    assert.equal(await draft.inputValue(), "")
    await attach("web", "wrong", "lost", "redirect", "cors", "second")
    await button("Choose again").waitFor()
    assert.equal(
      await page.locator(".upload-status .composer-note").innerText(),
      "Zipline accepted wrong.txt, but the link did not match the Public file URL. The file can already be public. Update the Public file URL in Settings.",
    )
    await page.locator('.composer button[aria-label="Dismiss"]').click()
    assert.equal(
      await page.locator(".upload-status .composer-note").innerText(),
      "Couldn’t confirm the upload of lost.txt. It may be public.",
    )
    assert.deepEqual((await draft.inputValue()).trim().split(/\s+/), ["web", "second"].map(name => readBase + "u/" + name + ".txt"))
    assert.deepEqual(received, ["cancel", "denied", "blocked", "web", "wrong", "lost", "redirect", "cors", "second"])
    assert.ok(!(await page.locator("body").innerText()).includes(marker))
    assert.ok(!JSON.stringify(await context.storageState({ indexedDB: true })).includes(marker))
  } finally {
    await browser.close()
  }
}

try {
  await chromium()
  await run(process.argv.slice(2), {}, line => console.log(line))
  assert.equal(readFileSync(file("rune-link"), "utf8"), readBase + "Bob's%20photo.txt")
  assert.deepEqual(received.slice(9), ["rune", "wrong", "lost"])
} finally {
  provider.close()
  provider.closeAllConnections()
}
