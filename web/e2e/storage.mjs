import assert from "node:assert/strict"

import { baseUrl, dismissPanel, openPage, openSettings } from "./browser.mjs"
import { ircVisitor } from "./visitor.mjs"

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
  if (process.env.BLABBRR__STORAGE_SHOTS) {
    await page.evaluate(() => document.fonts.ready)
    await panel.screenshot({path: process.env.BLABBRR__STORAGE_SHOTS + "/" + name + ".png", animations: "disabled" })
  }
}
async function selectRoom(name = "#lounge") {
  await button(names.pick).click()
  const input = form.getByRole("searchbox")
  await input.fill(name)
  const option = form.getByRole("button", { name: new RegExp("^" + name + " ·") })
  await option.click()
  await read("Channel type")
}
async function checkCleanup() {
  const name = "#help"
  const id = (await current()).rooms.find(room => room.name === name).id
  assert.match(process.env.BLABBRR__SIM_PORT, /^\d+$/)
  const nickChanges = 12000
  const guest = ircVisitor("pastvisitor", "127.0.0.1:" + process.env.BLABBRR__SIM_PORT)
  try {
    await guest.ready
    const present = async expected => page.waitForFunction(async ({ id, expected }) => {
      const result = await fetch("/api/buffers/" + id + "/members")
      return result.ok && (await result.json()).members.some(member => member.nick.startsWith("pastvisitor")) === expected
    }, { id, expected }, { polling: 100, timeout: 30000 })
    guest.send("JOIN #announce")
    guest.send("JOIN " + name)
    await present(true)
    for (let i = 0; i < nickChanges; i++) guest.send("NICK pastvisitor" + (i % 2))
    guest.send("PART #announce :finished")
    guest.send("PART " + name + " :finished")
    await present(false)
  } finally { guest.close() }
  const clean = "Clean up past events…"
  const review = "Preview cleanup"
  const remove = "Permanently delete"
  await selectRoom(name)
  const before = await current()
  await button(clean).click()
  assert.equal(await button(review).isEnabled(), false)
  await button("Cancel").click()
  await button(clean).and(page.locator(":focus")).waitFor()
  await button(clean).click()
  const join = form.getByRole("checkbox", { name: "Joins", exact: true })
  await join.click()
  const old = form.getByRole("checkbox", { name: "Include imports and pre-upgrade history" })
  assert.equal(await old.isChecked(), false)
  await old.click()
  await button(review).click()
  await read("Includes imports and pre-upgrade history.")
  await button(remove).waitFor()
  await button("Cancel").click()
  await old.click()
  await checkWidths()
  await capture("cleanup")
  await button(review).click()
  await button(remove).waitFor()
  await read("Excludes imports and pre-upgrade history.")
  assert.equal((await current()).expired, before.expired)
  await checkWidths()
  await page.setViewportSize({ width: 390, height: 844 })
  await capture("permanent-phone")
  await page.setViewportSize({ width: 1280, height: 900 })
  await capture("permanent")
  const release = Promise.withResolvers()
  await page.route(origin + "/api/storage/cleanup", async route => {
    await release.promise
    await route.continue()
  }, { times: 1 })
  await button(remove).click()
  try {
    await form.locator("section:focus").filter({ hasText: "Starting cleanup" }).waitFor()
  } finally { release.resolve() }
  await form.getByText(/^Event cleanup complete/).waitFor()
  const after = await current()
  assert.equal(after.cleanup.state, "done")
  assert.equal(after.cleanup.total, after.cleanup.removed)
  assert.ok(after.cleanup.removed >= 1)
  assert.equal(after.expired, before.expired + after.cleanup.removed)
  assert.deepEqual(after.logging, before.logging)
  await button(clean).click()
  await join.click()
  await button(review).click()
  await read("No events to remove")
  assert.equal(await button(remove).count(), 0)
  await button("Cancel").click()
  await join.click()
  const nick = form.getByRole("checkbox", { name: "Nick changes", exact: true })
  await nick.click()
  await button(review).click()
  await read(`Permanently delete ${nickChanges} events?`)
  await button(remove).click()
  const stop = "Stop cleanup"
  const stopped = "Cleanup stopped. Preview again to finish."
  await form.getByRole("status").filter({ hasText: /^Removing past events · [1-9]/ }).waitFor()
  await button(stop).click()
  await form.getByRole("status").filter({ hasText: stopped }).waitFor()
  const { cleanup, expired } = await current()
  assert.equal(cleanup.state, "stopped")
  assert.equal(cleanup.total, nickChanges)
  assert.ok(cleanup.removed > 0 && cleanup.removed < cleanup.total)
  assert.equal(expired, after.expired + cleanup.removed)
  await read(`${stopped} · ${cleanup.removed} of ${nickChanges} events deleted`)
  assert.equal(await button(stop).count(), 0)
  const remaining = nickChanges - cleanup.removed
  await button(clean).click()
  await nick.click()
  await button(review).click()
  await read(`Permanently delete ${remaining} events?`)
  await button(remove).waitFor()
  return { clean, review, remove, stop, stopped, nickChanges }
}

async function checkLogging(id) {
  const events = ["Joins", "Parts", "Quits", "Nick changes", "Mode changes", "Topic changes", "Kicks"]
  const choice = (kind, label) => form.getByRole("group", { name: kind, exact: true })
    .getByRole("button", { name: label, exact: true })
  const edit = async () => {
    await button("Choose events").click()
    await read("Event logging")
    await button("Save event settings").waitFor()
  }
  const at = async name => {
    await button(names.pick).click()
    await form.getByRole("button", { name }).click()
    await edit()
  }
  const save = async () => {
    await button("Save event settings").click()
    await read("Event settings saved.")
  }
  await at(/^All networks/)
  assert.equal(await choice("Joins", "Inherit").count(), 0)
  await choice("Joins", "Skip").click()
  await save()
  await at(/^Simnet/)
  await read("Skipped · All networks")
  await choice("Joins", "Save").click()
  await save()
  await selectRoom()
  await edit()
  await read("Saved · Network")
  await checkWidths()
  for (const kind of events) {
    assert.equal(await choice(kind, "Inherit").getAttribute("aria-pressed"), "true")
    await choice(kind, "Skip").click()
    assert.equal(await choice(kind, "Skip").getAttribute("aria-pressed"), "true")
  }
  await button("Cancel").click()
  assert.equal((await current()).logging.rooms[id], undefined)
  await edit()
  await choice("Joins", "Skip").click()
  await choice("Quits", "Save").click()
  await choice("Parts", "Skip").click()
  await choice("Parts", "Inherit").click()
  await page.setViewportSize({ width: 390, height: 844 })
  await form.getByRole("group", { name: "Joins", exact: true }).scrollIntoViewIfNeeded()
  await capture("events-phone")
  await page.setViewportSize({ width: 1280, height: 900 })
  await capture("events")
  await save()
  assert.deepEqual((await current()).logging.rooms[id], { join: "skip", quit: "save" })
  await edit()
  assert.equal(await choice("Joins", "Skip").getAttribute("aria-pressed"), "true")
  const summary = await form.getByRole("status").filter({ hasText: "Skipping" }).textContent()
  await button("Inherit all events").click()
  await save()
  assert.equal((await current()).logging.rooms[id], undefined)
  for (const [target, reset] of [[/^Simnet/, "Inherit all events"], [/^All networks/, "Set all to Save"]]) {
    await at(target)
    await button(reset).click()
    await save()
  }
  const result = (await current()).logging
  assert.deepEqual(result.all, {})
  assert.deepEqual(result.networks, {})
  return { events, summary }
}

async function checkDeletion() {
  const name = "#archive"
  const composer = page.locator(".composer textarea")
  await dismissPanel(page, "settings")
  await composer.fill("/join " + name)
  await composer.press("Enter")
  await page.locator('.sidebar .room[aria-current="page"]', { hasText: name }).waitFor()
  await composer.fill("archived notes")
  await composer.press("Enter")
  await page.locator("article.row[data-self]", { hasText: "archived notes" }).waitFor()
  await composer.fill("/part")
  await composer.press("Enter")
  await page.locator(".sidebar .room", { hasText: name }).waitFor({ state: "detached" })
  await openSettings(page, "storage")
  await selectRoom(name)
  const hidden = { title: "Hidden conversation", action: "Delete conversation and history…" }
  await read(hidden.title)
  hidden.help = await form.locator("section.setting", { hasText: hidden.title }).locator(".settings-hint").textContent()
  const action = button(hidden.action)
  const dialog = page.locator('[data-panel="delete-conversation"]')
  const confirm = dialog.getByRole("button", { name: "Delete", exact: true })
  await action.click()
  await confirm.and(page.locator(":enabled")).waitFor()
  await dialog.getByRole("button", { name: "Cancel", exact: true }).and(page.locator(":focus")).waitFor()
  hidden.prompt = await dialog.evaluate(node => ({
    title: node.querySelector("[data-slot=alert-dialog-title]").textContent,
    warning: node.querySelector("[data-slot=alert-dialog-description]").textContent,
  }))
  assert.match(hidden.prompt.warning, /^blabbrr deletes #archive on Simnet with all \d+ of its messages\. You cannot undo this\.$/)
  await dialog.getByRole("button", { name: "Cancel", exact: true }).click()
  await dialog.waitFor({ state: "hidden" })
  await action.and(page.locator(":focus")).waitFor()
  assert.ok((await current()).rooms.some(room => room.name === name && room.closed))
  await action.click()
  await confirm.and(page.locator(":enabled")).waitFor()
  await confirm.click()
  await read("Conversation deleted.")
  assert.ok(!(await current()).rooms.some(room => room.name === name))
  await capture("deleted")
  return hidden
}

async function checkWidths() {
  for (const width of [1280, 640, 639, 390, 320, 1280]) {
    await page.setViewportSize({ width, height: 800 })
    const view = width < 640 ? "section" : "split"
    await panel.locator(`.settings[data-view="${view}"] .storage-settings`).waitFor()
    await panel.evaluate(node => Promise.allSettled(node.getAnimations().map(animation => animation.finished)))
    const overflow = await panel.evaluate(panel => [panel, ...panel.querySelectorAll(".settings-section,.setting,button")]
      .filter(e => e.scrollWidth > e.clientWidth + 1)
      .map(e => [e.tagName, e.innerText.slice(0, 40), e.clientWidth, e.scrollWidth]))
    assert.deepEqual(overflow, [], "storage overflow at " + width + " " + JSON.stringify(overflow))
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
  const storage = await current()
  assert.equal(storage.capacity.limits.storage, 1048576, "Run the Storage fixture with BLABBRR__STORAGE_BUDGET=1")
  assert.equal(storage.pressure, "full")
  const warning = await form.getByRole("status").filter({ hasText: "Uploads paused" }).innerText()
  assert.match(warning, /storage limits/)
  await form.getByText(/of 1.0 MiB server budget/).waitFor()
  await capture("default")
  await page.setViewportSize({ width: 390, height: 844 })
  await capture("budgetPhone")
  await page.setViewportSize({ width: 1280, height: 900 })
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
  const summary = await form.getByRole("status").filter({ hasText: "would expire" }).textContent()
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
  const logging = await checkLogging(opening.id)
  const cleanup = await checkCleanup()
  const deletion = await checkDeletion()
  assert.deepEqual(problems.filter(problem => problem !== "warning: Service Worker registration blocked by Playwright"), [])
  console.log(JSON.stringify({names,summary,policy,warning,logging,cleanup,deletion}))
} catch (error) {
  console.error((await form.textContent({timeout:500}).catch(() => "Storage unavailable"))?.slice(0,600),problems.slice(0,2))
  throw error
} finally {
  await browser.close()
}
