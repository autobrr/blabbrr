import assert from "node:assert/strict"
import { once } from "node:events"
import { readFileSync, writeFileSync } from "node:fs"
import { createServer } from "node:https"

import { run } from "../../native/fixtures.mjs"
import { baseUrl, openPage, openSettings, writeHeaders } from "./browser.mjs"
import { file, tls } from "./upload-host.mjs"

const received = []
const hosts = []
async function provider(name) {
  const server = createServer(tls, async (req, res) => {
    res.setHeader("Access-Control-Allow-Origin", new URL(baseUrl).origin)
    res.setHeader("Access-Control-Allow-Headers", "X-API-Key")
    if (req.method === "OPTIONS") return res.writeHead(204).end()
    assert.equal(req.method, "POST")
    assert.equal(req.url, "/api/v1/upload")
    assert.equal(req.headers["x-api-key"], "fixture-" + name)
    const body = await new Response(req, { headers: { "content-type": req.headers["content-type"] } }).formData()
    const content = await body.get("file").text()
    received.push([name, content])
    res.writeHead(201, { "Content-Type": "application/json" }).end(JSON.stringify({ filename: content + ".txt" }))
  })
  hosts.push(server)
  server.listen(0, "127.0.0.1")
  await once(server, "listening")
  return "https://127.0.0.1:" + server.address().port + "/"
}

async function chromium(photos, team) {
  const { browser, page, context } = await openPage({ width: 1280, height: 840 }, { ignoreHTTPSErrors: true, reducedMotion: "reduce" }, {
    prepare: context => context.addInitScript(() => {
      localStorage.setItem("snug.theme", JSON.stringify({ theme: "meridian", mode: "dark", variations: {} }))
    }),
  })
  const button = name => page.getByRole("button", { name, exact: true })
  const draft = page.locator(".composer textarea")
  const panel = page.locator('[data-panel="settings"]')
  const share = (event, ...names) => draft.evaluate((node, { event, names }) => {
    const data = new DataTransfer()
    for (const name of names) data.items.add(new File([name], name + ".txt"))
    node.dispatchEvent(event === "paste" ? new ClipboardEvent(event, { clipboardData: data, bubbles: true })
      : new DragEvent(event, { dataTransfer: data, bubbles: true }))
  }, { event, names })
  const article = name => panel.getByRole("article", { name, exact: true })
  const preferred = name => article(name).getByText("Default", { exact: true }).waitFor()
  const layout = []
  const widths = [390, 639, 640, 1280]
  async function measure(controls) {
    for (const width of widths) {
      await page.setViewportSize({ width, height: 840 })
      if (await panel.count()) {
        await page.waitForFunction(view => document.querySelector('.settings')?.dataset.view === view, width < 640 ? "section" : "split")
      }
      await page.evaluate(async () => {
        await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)))
        await Promise.allSettled(document.getAnimations().filter(a => a.effect.getTiming().iterations !== Infinity).map(a => a.finished))
      })
      await page.evaluate(() => document.fonts.ready)
      const fields = {}
      for (const [key, locator] of Object.entries(controls)) {
        const { x, width: w, height: h } = await locator.boundingBox()
        assert.ok(x > 0 && x + w < width)
        fields[key] = [x, w, h]
      }
      layout.push({ width, fields })
    }
  }
  try {
    await page.locator(".room").filter({ hasText: "#lounge" }).first().click()
    for (const [name, address] of [["Photos", photos], ["Team", team]]) {
      const result = await context.request.post(new URL("api/upload-destinations", baseUrl).href, {
        headers: writeHeaders, data: { name, service: "chibisafe", uploadBase: address, readBase: address, apiKey: "fixture-" + name },
      })
      assert.equal(result.status(), 200)
    }
    await openSettings(page, "uploads")
    const makeDefault = name => article(name).getByRole("button", { name: "Set as default" })
    await makeDefault("Team").waitFor()
    const close = () => panel.locator('button[aria-label="Close"]').click()
    await close()
    await share("paste", "local")
    const local = page.getByRole("button", { name: /^Built-in hosting/ })
    await local.click()
    await button("Allow uploads").click()
    const hosted = new URL("uploads/", baseUrl).href
    const waitLocal = () => page.waitForFunction(base => document.querySelector(".composer textarea").value.trim().startsWith(base), hosted)
    await waitLocal()
    await draft.fill("")
    await openSettings(page, "uploads")
    await makeDefault("Team").click()
    await preferred("Team")
    await measure({
      "destination-default-0": makeDefault("Built-in hosting"), "destination-default-1": makeDefault("Photos"),
      "destination-row-0": article("Built-in hosting"), "destination-row-1": article("Photos"), "destination-row-2": article("Team"),
    })
    writeFileSync(file("defaults.json"), JSON.stringify(layout.splice(0)))
    await makeDefault("Photos").press("Enter")
    await preferred("Photos")
    assert.equal(await article("Photos").evaluate(card => card === document.activeElement), true)
    await close()
    await share("paste", "first", "second")
    await page.getByText(photos, { exact: true }).first().waitFor()
    assert.deepEqual(received, [])
    await button("Allow uploads").click()
    const links = [photos + "first.txt", photos + "second.txt"]
    const check = () => page.waitForFunction(value => document.querySelector(".composer textarea").value.trim() === value, links.join(" "))
    await check()
    await button("Attach a file").click()
    const picker = page.waitForEvent("filechooser")
    await button("Choose files").click()
    await (await picker).setFiles({ name: "once.txt", mimeType: "text/plain", buffer: Buffer.from("once") })
    const choose = page.getByRole("button", { name: /^Team / })
    await choose.waitFor()
    await measure({ "upload-route-0": page.getByRole("button", { name: /^Built-in hosting/ }), "upload-route-2": choose })
    writeFileSync(file("routes.json"), JSON.stringify(layout))
    await choose.press("Enter")
    await button("Allow uploads").click()
    links.push(team + "once.txt")
    await check()
    await share("drop", "last")
    links.push(photos + "last.txt")
    await check()
    assert.deepEqual(received, [["Photos", "first"], ["Photos", "second"], ["Team", "once"], ["Photos", "last"]])
    await openSettings(page, "uploads")
    await preferred("Photos")
    await close()
    await run(process.argv.slice(2), {}, line => console.log(line))
    assert.deepEqual(received.slice(4), [["Photos", "native"], ["Team", "picked"], ["Photos", "pasted"]])
    const anon = await browser.newContext()
    const saved = await anon.request.get(readFileSync(file("local-link"), "utf8"))
    assert.equal(await saved.text(), "local")
    await page.reload()
    await page.locator(".room").filter({ hasText: "#lounge" }).first().click()
    await openSettings(page, "uploads")
    await panel.getByText(/default destination is unavailable/).waitFor()
    await close()
    await draft.fill("")
    let sent = 0
    page.on("request", r => { if (r.url().includes("/api/uploads?")) sent++ })
    for (const method of ["paste", "drop"]) {
      await share(method, "lost")
      await local.waitFor()
      assert.equal(sent, method === "paste" ? 0 : 1)
      if (method === "paste") {
        await local.click()
        await waitLocal()
      } else await button("Cancel").click()
    }
    assert.equal(received.length, 7)
  } finally {
    await browser.close()
  }
}

try {
  const photos = await provider("Photos")
  const team = await provider("Team")
  writeFileSync(file("hosts.json"), JSON.stringify([photos, team]))
  await chromium(photos, team)
} finally {
  for (const server of hosts) {
    server.close()
    server.closeAllConnections()
  }
}
