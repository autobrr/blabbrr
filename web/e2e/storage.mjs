import assert from "node:assert/strict"

import { baseUrl, dismissPanel, openPage, openSettings } from "./browser.mjs"

const origin = new URL(baseUrl).origin
assert.match(origin, /^http:\/\/127\.0\.0\.1:\d+$/, "Use the disposable IRC simulator")
const { browser, page, problems } = await openPage({ width: 1280, height: 900 }, { reducedMotion: "reduce" }, {
  async prepare(context) {
    await context.route("**/*", route => new URL(route.request().url()).origin === origin ? route.continue() : route.abort())
    await context.addInitScript(() => localStorage.setItem("snug.theme", JSON.stringify({ theme: "meridian", mode: "dark", variations: {} })))
  },
})
page.setDefaultTimeout(6000)
const panel = page.locator('[data-panel="settings"]')
const form = panel.locator(".storage-settings")
const button = name => form.getByRole("button", { name, exact: true })
const current = async () => page.evaluate(async () => (await fetch("/api/storage")).json())
const room = async () => (await current()).rooms.find(room => room.name === "#lounge")
const read = async text => form.getByText(text, { exact: true }).first().waitFor()
const names = { pick: "Choose network or conversation", limited: "Set limits", forever: "Keep forever", review: "Review changes", save: "Save retention" }
const capture = async name => {
  if (process.env.BLABBRR_STORAGE_SHOTS) {
    await page.evaluate(() => document.fonts.ready)
    await panel.screenshot({path: process.env.BLABBRR_STORAGE_SHOTS + "/" + name + ".png", animations: "disabled" })
  }
}
async function selectRoom() {
  await button(names.pick).click()
  const input = form.getByRole("searchbox")
  await input.fill("#lounge")
  const option = form.getByRole("button", { name: /^#lounge ·/ })
  await option.click()
  await read("Channel type")
}
async function checkWidths() {
  for (const width of [1280, 640, 639, 390, 320, 1280]) {
    await page.setViewportSize({ width, height: 800 })
    await form.waitFor()
    assert(await panel.evaluate(panel => [panel, ...panel.querySelectorAll(".settings-section,.setting,button")].every(e => e.scrollWidth <= e.clientWidth + 1)), "storage overflow at " + width)
  }
}
try {
  const opening = await room()
  assert.equal(opening.rule, null)
  assert.equal(opening.type, "auto")
  await openSettings(page,"storage")
  await button(names.pick).waitFor()
  await read("All networks")
  assert.equal(await button(names.forever).getAttribute("aria-pressed"), "true")
  await capture("default")
  await selectRoom()
  await read("Keep forever · From Default")
  await button("Announce").click()
  await read("Channel type saved.")
  assert.equal((await room()).type, "announce")
  assert.equal((await room()).rule, null)
  await button(names.limited).click()
  await button(names.review).click()
  await form.getByRole("alert").waitFor()
  await form.getByLabel("Days").fill("365")
  await form.getByLabel("Messages").fill("25")
  await form.getByRole("checkbox").click()
  await checkWidths()
  await page.setViewportSize({width:1280,height:1150})
  await capture("rule")
  await button(names.review).click()
  await read("Review retention")
  assert(await button("Cancel").evaluate(node => document.activeElement === node))
  assert.equal((await room()).rule,null)
  await capture("preview")
  await page.setViewportSize({width:390,height:844})
  await form.waitFor()
  await capture("phone")
  const summary = await form.getByRole("status").textContent()
  const policy = await form.locator("section").last().locator("p").first().textContent()
  assert.match(policy, /#lounge · Simnet · 365 days or 25 messages/)
  assert.match(summary, /^\d+ messages would expire in 1 conversation\.$/)
  await button("Cancel").click()
  assert.equal(await form.getByLabel("Days").inputValue(),"365")
  assert.equal(await form.getByLabel("Messages").inputValue(),"25")
  assert.equal((await room()).rule,null)
  await form.getByLabel("Messages").fill("50000")
  await form.getByRole("checkbox").click()
  await button(names.review).click()
  await button(names.save).click()
  await read("Retention saved.")
  const saved = await room()
  assert.deepEqual(saved.rule,{days:365,count:50000,includeEarlier:false})
  assert.equal(saved.type,"announce")
  assert.equal((await current()).expired,0)
  await dismissPanel(page,"settings")
  await page.reload()
  await page.waitForSelector(".row[data-row]")
  await openSettings(page,"storage")
  await selectRoom()
  assert.equal(await button("Announce").getAttribute("aria-pressed"),"true")
  assert.equal(await form.getByLabel("Messages").inputValue(),"50000")
  await button("Chat").click()
  await read("Channel type saved.")
  assert.equal((await room()).type,"chat")
  await button("Auto").click()
  await form.locator('button[aria-pressed="true"]', { hasText:"Auto" }).waitFor()
  assert.deepEqual((await room()).rule,saved.rule)
  await button("Inherit from Default").click()
  await button(names.review).click()
  await button(names.save).click()
  await read("Retention saved.")
  assert.deepEqual(await room(),opening)
  assert.deepEqual(problems.filter(problem => problem !== "warning: Service Worker registration blocked by Playwright"), [])
  console.log(JSON.stringify({names,summary,policy}))
} catch (error) {
  console.error((await form.textContent({timeout:500}).catch(() => "Storage unavailable"))?.slice(0,600),problems.slice(0,2))
  throw error
} finally {
  await browser.close()
}
