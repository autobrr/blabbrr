import { demoNick, openPage } from "./browser.mjs"
import { ircVisitor } from "./visitor.mjs"

const shots = process.argv[2] ?? null
const failures = []
const check = (ok, label, detail = "") => {
  console.log(`${ok ? "ok  " : "FAIL"} ${label}${detail === "" ? "" : ` (${detail})`}`)
  if (!ok) {
    failures.push(label)
  }
}

const { browser, page, problems } = await openPage({ width: 1440, height: 900 })
const rooms = () =>
  page.evaluate(() =>
    [...document.querySelectorAll(".sidebar .room")].map((room) => ({
      name: room.querySelector(".room-name")?.textContent,
      muted: room.hasAttribute("data-muted"),
      badge: room.querySelector(".badge") !== null,
    })),
  )

async function savedMute(kind, name, muted) {
  const response = await page.waitForResponse((res) => {
    const request = res.request()
    return request.method() === "PUT" && res.url().includes("/api/" + kind + "/") && res.url().endsWith("/muted") && request.postDataJSON().muted === muted
  })
  const body = await response.json()
  const target = kind === "networks" ? body.network : body
  check(response.ok() && target.name === name && (target.muted ?? false) === muted, "the server saved the mute choice for " + name)
}

const named = async (name) => (await rooms()).find((room) => room.name === name)
const menu = page.locator("[data-slot='context-menu-content'][data-state='open']")
const items = async (where) => (await where.locator('[role^="menuitem"]').allTextContents()).map((text) => text.trim())
const room = (name) => page.locator(".sidebar .room", { has: page.locator(".room-name", { hasText: new RegExp(`^${name}$`) }) })
const until = async (test, limit = 5_000) => {
  const end = Date.now() + limit
  while (Date.now() < end) {
    if (await test()) {
      return true
    }
    await page.waitForTimeout(50)
  }
  return false
}

await page.click(".room:has-text('#help')")
await page.waitForFunction(() => document.querySelector(".stage-title h1")?.textContent === "#help")
const order = (await rooms()).map((entry) => entry.name)

await room("#help").click({ button: "right" })
await menu.waitFor()
check(JSON.stringify(await items(menu)) === JSON.stringify(["Mute #help", "Mute for…", "Show link previews", "Pin conversation", "Move up", "Move down", "Channel settings", "Leave #help", "Delete conversation and history…"]), "right-clicking a channel offers to mute it, show its link previews, its settings, leave it, or delete it", JSON.stringify(await items(menu)))
if (shots !== null) {
  await page.screenshot({ path: `${shots}/menus-room.png` })
}
const hold = Promise.withResolvers()
await page.route("**/api/buffers/*/muted", async (route) => {
  await hold.promise
  await route.continue()
}, { times: 1 })
const saved = savedMute("buffers", "#help", true)
const asked = Date.now()
await menu.getByRole("menuitem", { name: "Mute #help" }).click()
const quick = await page.evaluate(
  () =>
    new Promise((resolve) => {
      requestAnimationFrame(() => resolve([...document.querySelectorAll(".sidebar .room[data-muted] .room-name")].map((name) => name.textContent)))
    }),
)
check(quick.includes("#help"), "a channel shows as muted on the next frame, before the server answers", `${JSON.stringify(quick)} after ${Date.now() - asked}ms`)
check(
  JSON.stringify((await rooms()).map((entry) => entry.name)) === JSON.stringify(order),
  "muting a channel leaves it where it was in the list",
  JSON.stringify((await rooms()).map((entry) => entry.name)),
)
hold.resolve()
await saved
await page.reload()
await page.waitForSelector(".sidebar .room")
check((await named("#help"))?.muted === true, "the mute is still there after a reload")
check(JSON.stringify((await rooms()).map((entry) => entry.name)) === JSON.stringify(order), "a muted channel keeps its place after the server saved it", JSON.stringify((await rooms()).map((entry) => entry.name)))

await room("#help").focus()
await page.keyboard.press("Shift+F10")
const byKeys = await menu.waitFor({ timeout: 3_000 }).then(
  () => true,
  () => false,
)
check(byKeys && (await items(menu)).includes("Unmute #help"), "the menu key opens the same menu on the focused channel, and offers to unmute it", JSON.stringify(byKeys ? await items(menu) : []))
await page.keyboard.press("Escape")
await menu.waitFor({ state: "detached" })
await room("#help").click({ button: "right" })
await Promise.all([
  savedMute("buffers", "#help", false),
  menu.getByRole("menuitem", { name: "Unmute #help" }).click(),
])
check(await until(async () => (await named("#help"))?.muted === false), "unmuting a channel brings it back")

const guest = ircVisitor("MapleGuest")
await guest.ready
guest.send("JOIN #lounge")
guest.send("PRIVMSG #lounge :Good morning")
await until(async () => (await named("#lounge"))?.badge === true)
const lounge = await named("#lounge")
if (lounge?.badge === true) {
  await room("#lounge").click({ button: "right" })
  await menu.getByRole("menuitem", { name: "Mark as read" }).click()
  const read = await until(async () => (await named("#lounge"))?.badge === false)
  const still = await page.evaluate(() => document.querySelector(".stage-title h1")?.textContent)
  check(read && still === "#help", "marking a channel as read clears its count without opening it", JSON.stringify({ read, still }))
} else {
  check(false, "the demo has an unread channel to mark as read", JSON.stringify(lounge))
}

const nick = "silt"
if (!(await until(async () => (await demoNick(page)) === nick, 20_000))) throw new Error("The demo did not return the Simnet nick")
guest.send(`PRIVMSG #lounge :${nick}, are you there?`)
await room("#lounge").locator(".badge-mention").waitFor()
await page.locator(".sidebar-tools .badge-mention").waitFor()

const lane = ircVisitor("FerryLane")
await lane.ready
lane.send(`NOTICE ${nick} :${nick}, the ferry is late`)
guest.send(`PRIVMSG ${nick} :The ferry leaves at noon`)
const letter = room("MapleGuest")
await letter.locator(".badge-mention").waitFor()
const other = await page.context().newPage()
await other.goto(page.url())
const otherLetter = other.locator(".sidebar .room", { hasText: "MapleGuest" })
await otherLetter.locator(".badge-mention").waitFor()
await page.bringToFront()
const total = async () => Number(await page.locator(".sidebar-tools .badge-mention").textContent())
const found = (query) => page.evaluate(async (query) => {
  const { hits } = await (await fetch("api/search?limit=100&q=" + encodeURIComponent(query))).json()
  return hits.map((hit) => hit.text).filter((text) => text.includes("ferry")).sort()
}, query)
const shown = async (place, text) => {
  await page.keyboard.press("Control+f")
  const panel = page.locator("[data-panel='search']")
  await panel.waitFor()
  await panel.locator(".search-place", { hasText: place }).click()
  if (text !== "") await panel.locator("input").first().fill(text)
  await page.waitForFunction(() => document.querySelector(".search-scope")?.hasAttribute("data-busy") === false && document.querySelector(".hit, .search-message") !== null)
  const texts = (await panel.locator(".hit-text").allTextContents()).filter((text) => text.includes("ferry")).sort()
  await page.keyboard.press("Escape")
  if (await panel.isVisible()) await page.keyboard.press("Escape")
  await panel.waitFor({ state: "hidden" })
  return texts
}
const both = [`${nick}, the ferry is late`, "The ferry leaves at noon"].sort()
const same = (left, right) => JSON.stringify(left) === JSON.stringify(right)
async function choose(target, name, excluded) {
  await target.click({ button: "right" })
  const [response] = await Promise.all([
    page.waitForResponse((res) => res.request().method() === "PUT" && res.url().endsWith("/mentions")),
    menu.getByRole(name.startsWith("Include network") ? "menuitemcheckbox" : "menuitem", { name }).click(),
  ])
  check(response.ok() && response.request().postDataJSON().excluded === excluded, `"${name}" saves the choice`)
  await menu.waitFor({ state: "detached" })
}

const counted = await total()
check(same(await shown("Mentions", ""), ["The ferry leaves at noon"]), "Mentions starts with the private message and without the network notice")
await choose(letter, "Exclude from Mentions", true)
await letter.locator(".badge:not(.badge-mention)").waitFor()
await otherLetter.locator(".badge:not(.badge-mention)").waitFor()
check((await total()) === counted - 1, "a private chat outside Mentions keeps an ordinary count and leaves the total", `${await total()} of ${counted}`)
check(same(await shown("Mentions", ""), []) && same(await shown("Mentions", "ferry"), []) && same(await found("is:mention ferry"), []), "Mentions leaves out the private chat with and without words")
const everywhere = await shown("Everywhere", "ferry")
check(both.every((text) => everywhere.includes(text)), "Everywhere still finds the private message and the network notice")
guest.send(`PRIVMSG ${nick} :The next ferry leaves at two`)
await letter.locator(".badge", { hasText: "2" }).waitFor()
check((await letter.locator(".badge-mention").count()) === 0, "a new message in that chat counts as ordinary unread")
await choose(letter, "Include in Mentions", false)
await letter.locator(".badge-mention", { hasText: "2" }).waitFor()
await otherLetter.locator(".badge-mention", { hasText: "2" }).waitFor()
check((await total()) === counted + 1, "including the chat brings back both messages", `${await total()} of ${counted}`)

const simnet = page.locator(".sidebar .network-row").first()
const notices = menu.getByRole("menuitemcheckbox", { name: "Include network notices in Mentions" })
const ticked = async () => {
  await simnet.click({ button: "right" })
  const value = await notices.getAttribute("aria-checked")
  await page.keyboard.press("Escape")
  await menu.waitFor({ state: "detached" })
  return value
}
check((await ticked()) === "false", "network notices start outside Mentions")
await choose(simnet, "Include network notices in Mentions", false)
check(await until(async () => (await total()) === counted + 2), "including network notices counts the one with your nick", `${await total()} of ${counted}`)
check((await ticked()) === "true", "the menu shows that network notices count")
check((await shown("Mentions", "ferry")).includes(`${nick}, the ferry is late`), "Mentions finds the network notice")
if (shots !== null) {
  await simnet.click({ button: "right" })
  await page.screenshot({ path: `${shots}/menus-notices.png` })
  await page.keyboard.press("Escape")
}
await choose(simnet, "Include network notices in Mentions", true)
check(await until(async () => (await total()) === counted + 1), "the same item leaves network notices out again")
const closing = page.locator(".sidebar .room-row", { hasText: "MapleGuest" }).locator(".room-close")
await page.mouse.move(900, 400)
check((await closing.evaluate((button) => getComputedStyle(button).opacity)) === "0", "the Close button stays hidden until its row is hovered")
await letter.hover()
await closing.click()
await letter.waitFor({ state: "detached" })
await otherLetter.waitFor({ state: "detached" })
check(await until(async () => (await total()) === counted - 1), "Close clears the unread count of the chat", `${await total()} of ${counted}`)
check((await page.locator(".stage-title h1").textContent()) === "#help" && (await other.locator(".stage-title h1").textContent()) !== "MapleGuest", "Close keeps the open conversation on both devices")
guest.send(`PRIVMSG ${nick} :One more ferry`)
await letter.click()
await page.locator(".row", { hasText: "One more ferry" }).waitFor()
check((await page.locator(".row", { hasText: "The ferry leaves at noon" }).count()) === 1, "a new message reopens the chat with its history")
await page.click(".room:has-text('#help')")
await page.waitForFunction(() => document.querySelector(".stage-title h1")?.textContent === "#help")
await other.close()
lane.close()
guest.close()

const row = page.locator(".sidebar .network-row").first()
await row.locator(".network-head").focus()
await page.keyboard.press("Shift+F10")
await menu.waitFor()
const keyboardItems = await items(menu)
await page.keyboard.press("Escape")
await menu.waitFor({ state: "detached" })
await row.click({ button: "right", position: { x: 60, y: 10 } })
await menu.waitFor()
const networkItems = await items(menu)
const stableItems = (labels) => labels.filter((label) => label !== "Mark all as read")
check(JSON.stringify(stableItems(networkItems)) === JSON.stringify(stableItems(keyboardItems)), "the network keyboard shortcut and right-click offer the same actions")
check(
  ["Open server messages", "Collapse channels", "Mute Simnet", "Edit network", "Disconnect", "Remove network"].every((item) => networkItems.includes(item)),
  "right-clicking a network offers its server messages, folding, muting and its settings",
  JSON.stringify(networkItems),
)
if (shots !== null) {
  await page.screenshot({ path: `${shots}/menus-network.png` })
}
await Promise.all([
  savedMute("networks", "Simnet", true),
  menu.getByRole("menuitem", { name: "Mute Simnet" }).click(),
])
const allQuiet = await until(async () => (await rooms()).every((entry) => entry.muted && !entry.badge))
const head = await page.evaluate(() => ({ muted: document.querySelector(".network-head")?.hasAttribute("data-muted"), bell: document.querySelector(".network-head .network-muted") !== null }))
check(allQuiet && head.muted && head.bell, "muting a network quiets every channel in it and marks the network", JSON.stringify({ rooms: await rooms(), head }))
const mentionsBadge = await page.evaluate(() => document.querySelector(".sidebar-tools .badge-mention")?.textContent ?? null)
check(mentionsBadge === null, "mentions in a muted network do not count in the sidebar", String(mentionsBadge))

await room("#help").click({ button: "right" })
await menu.waitFor()
const inside = await items(menu)
check(inside.includes("Unmute Simnet") && !inside.includes("Unmute #help"), "a channel in a muted network offers to unmute the network, which is what would make it heard", JSON.stringify(inside))
await page.keyboard.press("Escape")
await menu.waitFor({ state: "detached" })

await page.getByRole("button", { name: "Simnet options" }).click()
const dropdown = page.locator("[data-slot='dropdown-menu-content'][data-state='open']")
await dropdown.waitFor()
const sameItems = await items(dropdown)
check(
  JSON.stringify(stableItems(sameItems)) ===
    JSON.stringify(stableItems(networkItems).map((item) => (item === "Mute Simnet" ? "Unmute Simnet" : item))),
  "the … button shows the same choices as right-clicking",
  JSON.stringify(sameItems),
)
await Promise.all([
  savedMute("networks", "Simnet", false),
  dropdown.getByRole("menuitem", { name: "Unmute Simnet" }).click(),
])
const loud = await until(async () => {
  const now = await rooms()
  return now.find((entry) => entry.name === "#help")?.muted === false && now.find((entry) => entry.name === "#announce")?.muted === true
})
check(loud, "unmuting the network brings its channels back, and a channel muted on its own stays muted", JSON.stringify(await rooms()))

const noise = problems.filter((problem) => !problem.includes("Service Worker registration blocked"))
check(noise.length === 0, "no errors in the console", noise.join(" | "))
await browser.close()

const phone = await openPage({ width: 390, height: 844 }, { hasTouch: true, isMobile: true })
await phone.page.getByRole("button", { name: "Show networks and channels" }).tap()
await phone.page.waitForFunction(() => document.querySelector(".panes")?.dataset.shown === "start")
const before = await phone.page.evaluate(() => document.querySelector(".stage-title h1")?.textContent)
const target = await phone.page
  .locator(".sidebar .room")
  .filter({ hasNotText: before ?? "" })
  .first()
  .evaluate((element) => {
    const box = element.getBoundingClientRect()
    return { x: box.x + box.width / 2, y: box.y + box.height / 2, name: element.querySelector(".room-name")?.textContent }
  })
const touch = await phone.context.newCDPSession(phone.page)
await touch.send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: [{ x: target.x, y: target.y }] })
await phone.page.waitForTimeout(900)
await touch.send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] })
const pressed = await phone.page
  .locator("[data-slot='context-menu-content'][data-state='open']")
  .waitFor({ timeout: 2_000 })
  .then(
    () => true,
    () => false,
  )
const after = await phone.page.evaluate(() => ({ open: document.querySelector(".stage-title h1")?.textContent, shown: document.querySelector(".panes")?.dataset.shown }))
check(pressed && after.open === before && after.shown === "start", "a long press on a phone opens the menu and does not open the channel", JSON.stringify({ pressed, target: target.name, ...after }))
await phone.browser.close()

if (failures.length > 0) {
  process.exitCode = 1
} else {
  console.log("menus check passed")
}
