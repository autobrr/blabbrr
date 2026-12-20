import assert from "node:assert/strict"
import { once } from "node:events"
import { setTimeout as delay } from "node:timers/promises"
import { existsSync, globSync, readFileSync, writeFileSync } from "node:fs"
import { createServer } from "node:https"

import { run } from "../../native/fixtures.mjs"
import { baseUrl, openPage, openSettings, writeHeaders } from "./browser.mjs"
import { file, tls } from "./upload-host.mjs"

const marker = "synthetic-guest-marker"
const upload = "https://upload.gofile.io/uploadfile"
const pages = "https://gofile.io/d/"
const received = []
const sending = Promise.withResolvers()
const cancelled = Promise.withResolvers()
function within(promise) {
  return Promise.race([promise, delay(15000, null, { ref: false }).then(() => { throw Error("Gofile transfer timed out") })])
}
const provider = createServer(tls, async (req, res) => {
  assert.equal(req.url, "/uploadfile")
  res.setHeader("Access-Control-Allow-Origin", new URL(baseUrl).origin)
  res.setHeader("Access-Control-Allow-Methods", "POST")
  res.setHeader("Access-Control-Allow-Headers", "Authorization")
  if (req.method === "OPTIONS") return res.writeHead(204).end()
  assert.equal(req.method, "POST")
  for (const header of ["cookie", "x-requested-with", "referer", "x-api-key"]) assert.equal(req.headers[header], undefined)
  const data = await new Response(req, { headers: { "content-type": req.headers["content-type"] } }).formData()
  assert.deepEqual([...data.keys()], ["file"])
  const content = await data.get("file").text()
  received.push(content)
  const first = ["first", "reset"].includes(content)
  assert.equal(req.headers.authorization, first ? undefined : "Bearer " + marker)
  if (content === "cancel") {
    res.on("close", cancelled.resolve)
    sending.resolve()
    return
  }
  if (content === "expired") return res.end(JSON.stringify({ status: "error-token" }))
  if (content === "redirect") return res.writeHead(307, { Location: "/wrong" }).end()
  if (content === "lost") {
    res.writeHead(200, { "Content-Length": 200 })
    return res.write("{", () => res.destroy())
  }
  if (content === "cors") res.removeHeader("Access-Control-Allow-Origin")
  const code = content.padEnd(7, "0") + "1"
  res.end(JSON.stringify({ status: "ok", data: {
    guestToken: first ? marker : undefined, parentFolderCode: code, downloadPage: pages + code,
  } }))
})
provider.listen(0, "127.0.0.1")
await once(provider, "listening")
const port = provider.address().port
writeFileSync(file("port"), String(port))

async function chromium() {
  const { browser, page, context } = await openPage({ width: 1280, height: 840 },
    { ignoreHTTPSErrors: true, reducedMotion: "reduce", hasTouch: true }, {
      async prepare(context) {
        await context.route("**/*", route => new URL(route.request().url()).hostname === "127.0.0.1" ? route.continue() : route.abort())
        await context.addInitScript(({ upload, port }) => {
          const fetch = window.fetch
          window.fetch = (input, init) => fetch(input === upload ? "https://127.0.0.1:" + port + "/uploadfile" : input, init)
        }, { upload, port })
      },
    })
  page.setDefaultTimeout(15000)
  const button = name => page.getByRole("button", { name, exact: true })
  const field = name => page.getByLabel(name, { exact: true })
  const panel = page.locator('[data-panel="settings"]')
  const draft = page.locator(".composer textarea")
  const close = () => panel.locator('button[aria-label="Close"]').click()
  const attach = async (...files) => {
    await page.locator(".composer input[type=file]").first().setInputFiles(files.map(text => ({
      name: text + ".txt", mimeType: "text/plain", buffer: Buffer.from(text),
    })))
    await page.getByRole("button", { name: /^Quick share/ }).click()
  }
  const quick = panel.getByRole("article", { name: "Quick share" })
  const edit = async () => {
    await openSettings(page, "uploads")
    await quick.getByRole("button", { name: "Edit" }).click()
  }
  const reset = page.getByRole("checkbox", { name: "Reset guest account" })
  try {
    await page.locator(".room").filter({ hasText: "#lounge" }).first().click()
    await button("Set up uploads").click()
    await button("Add a destination").click()
    await field("Name").fill("Quick share")
    await field("Upload-only API key").fill("other-key")
    await page.getByRole("radio", { name: "Gofile" }).press("Space")
    assert.equal(await panel.locator("form").filter({ has: field("Name") }).locator("input").count(), 1)
    assert.match(await panel.innerText(), /download page.*no guaranteed lifetime/)
    await button("Save").click()
    await quick.getByRole("button", { name: "Set as default" }).tap()
    await quick.getByText("Default", { exact: true }).waitFor()
    await button("Add a destination").click()
    for (const [label, value] of [["Name", "Other"], ["Upload URL", "https://other.test/"], ["Public file URL", "https://other.test/"], ["Upload-only API key", "other-key"]]) await field(label).fill(value)
    await button("Save").click()
    await panel.getByRole("article", { name: "Other" }).waitFor()
    await close()
    await attach("decline")
    await page.getByText(/no guaranteed lifetime.*download page/).waitFor()
    await page.getByText("Page URL prefix", { exact: true }).waitFor()
    await button("Cancel").tap()
    assert.deepEqual(received, [])
    await attach("first", "next")
    await button("Allow uploads").click()
    await page.waitForFunction(() => document.querySelector(".composer textarea").value.includes("next0001"))
    assert.deepEqual((await draft.inputValue()).trim().split(/\s+/), [pages + "first001", pages + "next0001"])
    await attach("expired")
    await page.getByText(/Gofile rejected the guest account/).first().waitFor()
    const collection = new URL("/api/upload-destinations", baseUrl)
    const listed = await (await context.request.get(collection.href)).text()
    assert.ok(!listed.includes(marker) && !listed.includes("other-key"))
    const [{ version, credential }] = JSON.parse(listed).destinations
    assert.equal(credential, "saved")
    await edit()
    const layout = []
    for (const width of [390, 639, 640, 1280]) {
      await page.setViewportSize({ width, height: 840 })
      await page.waitForFunction(({ width, view }) => {
        const node = document.querySelector('[data-panel="settings"]')
        return innerWidth === width && node?.querySelector(`.settings[data-view="${view}"]`) && !node.getAnimations().length
      }, { width, view: width < 640 ? "section" : "split" })
      const fields = {}
      for (const [key, control] of [["destination-name", field("Name")], ["mark-destination-clear", reset]]) {
        const { x, width: w, height: h } = await control.boundingBox()
        assert.ok(x > 0 && x + w < width)
        fields[key] = [x, w, h]
      }
      layout.push({ width, fields })
    }
    writeFileSync(file("gofile.json"), JSON.stringify(layout))
    await reset.tap()
    await button("Save").click()
    await quick.getByText("Default", { exact: true }).waitFor()
    await close()
    const stale = await context.request.post(collection.href + "/" + version.id + "/grant", { headers: writeHeaders, data: { version, size: 5, mediaType: "text/plain" } })
    assert.equal(stale.status(), 409)
    await attach("reset", "cancel")
    await within(sending.promise)
    await page.getByRole("button", { name: /Cancel upload/ }).click()
    await within(cancelled.promise)
    await attach("lost", "cors", "redirect", "last")
    await button("Choose again").waitFor()
    assert.match(await page.locator(".composer").innerText(), /lost.txt.*may be public/)
    assert.deepEqual((await draft.inputValue()).trim().split(/\s+/), ["first001", "next0001", "reset001", "last0001"].map(code => pages + code))
    assert.ok(!(await page.locator("body").innerText()).includes(marker))
    assert.ok(!JSON.stringify(await context.storageState({ indexedDB: true })).includes(marker))
    const histories = globSync("users/*/blabbrr.db", { cwd: file(".") })
    assert.equal(histories.length, 1, "Expected one demo user history")
    const database = file(histories[0])
    assert.ok(!readFileSync(database).includes(marker))
    if (existsSync(database + "-wal")) assert.ok(!readFileSync(database + "-wal").includes(marker))
  } finally {
    await browser.close()
  }
}

try {
  await chromium()
  await run(process.argv.slice(2), {}, line => console.log(line))
  assert.deepEqual(received, ["first", "next", "expired", "reset", "cancel", "lost", "cors", "redirect", "last", "rune"])
} finally {
  provider.close()
  provider.closeAllConnections()
}
