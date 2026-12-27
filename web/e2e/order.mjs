import { openPage, writeHeaders } from "./browser.mjs"

const failures = []
const check = (ok, label, detail = "") => {
  console.log(`${ok ? "ok  " : "FAIL"} ${label}${detail === "" ? "" : ` (${detail})`}`)
  if (!ok) {
    failures.push(label)
  }
}
const shots = process.env.BLABBRR__SHOTS ?? null
const extras = ["127.0.0.2", "127.0.0.3", "127.0.0.4"]

const clearExtras = (page) =>
  page.evaluate(
    async ({ extras, writeHeaders }) => {
      const answer = await fetch("api/networks/order", { method: "PUT", headers: writeHeaders, body: JSON.stringify({ networks: [] }) })
      const known = answer.ok ? (await answer.json()).networks : []
      for (const id of known) {
        const settings = await fetch(`api/networks/${id}`)
        const { name, address } = settings.ok ? await settings.json() : {}
        if (extras.includes(name) && address === `${name}:1`) {
          await fetch(`api/networks/${id}`, { method: "DELETE", headers: writeHeaders })
        }
      }
    },
    { extras, writeHeaders },
  )

const until = async (page, test, limit = 5_000) => {
  const end = Date.now() + limit
  while (Date.now() < end) {
    if (await test()) {
      return true
    }
    await page.waitForTimeout(50)
  }
  return false
}

const order = (page) => page.evaluate(() => [...document.querySelectorAll(".sidebar .network-slot .network-name")].map((name) => name.textContent))
const title = (page) => page.evaluate(() => document.querySelector(".stage-title h1")?.textContent)
const slot = (page, name) =>
  page.evaluate((name) => {
    const slots = [...document.querySelectorAll(".sidebar .network-slot")]
    const found = slots.find((entry) => entry.querySelector(".network-name")?.textContent === name)
    const head = found?.querySelector(".network-head")?.getBoundingClientRect()
    const box = found?.getBoundingClientRect()
    return found === undefined ? null : { x: head.x + head.width / 2, y: head.y + head.height / 2, top: box.top, bottom: box.bottom, middle: box.top + box.height / 2 }
  }, name)

const { browser, page, problems } = await openPage({ width: 1280, height: 800 })
await clearExtras(page)
for (const host of extras) {
  await page.evaluate(
    async ({ host, writeHeaders }) =>
      fetch("api/networks", { method: "POST", headers: writeHeaders, body: JSON.stringify({ preset: "custom", values: { nick: "order" }, address: `${host}:1`, tls: false, channels: [] }) }),
    { host, writeHeaders },
  )
}
await page.reload()
await page.locator(".row[data-row]").first().waitFor()
check(await until(page, async () => (await order(page)).length === 4), "the new networks show up at the end, in the order they were added", JSON.stringify(await order(page)))
const start = await order(page)
check(start[0] === "Simnet" && start.slice(1).join() === extras.join(), "the demo network comes first", JSON.stringify(start))

const sizes = await page.evaluate(() => {
  const room = document.querySelector(".sidebar .room")
  const row = document.querySelector(".sidebar .network-row")
  const slots = [...document.querySelectorAll(".following-networks > .network-slot")]
  return {
    room: room.getBoundingClientRect().height,
    row: row.getBoundingClientRect().height,
    gap: slots[1].getBoundingClientRect().top - slots[0].getBoundingClientRect().bottom,
    text: getComputedStyle(room.querySelector(".room-name")).fontSize,
  }
})
check(
  sizes.room <= 28.5 && sizes.row <= 28.5 && sizes.gap <= 6.5 && sizes.text === "16px",
  "on a desktop the rows are 28 px with a small gap between networks, at the same text size",
  JSON.stringify(sizes),
)

const before = await title(page)
const drag = async (name, target, { midway } = {}) => {
  const from = await slot(page, name)
  const to = await slot(page, target)
  const dy = to.middle - from.middle + (to.middle < from.middle ? -4 : 4)
  await page.mouse.move(from.x, from.y)
  await page.mouse.down()
  for (let step = 1; step <= 16; step++) {
    await page.mouse.move(from.x, from.y + (dy * step) / 16)
    await page.waitForTimeout(16)
  }
  await page.waitForTimeout(120)
  await midway?.()
  await page.mouse.up()
}
let lifted = null
await drag("127.0.0.4", "Simnet", {
  midway: async () => {
    lifted = await page.evaluate(() => {
      const held = document.querySelector(".network-slot[data-lifted]")
      const others = [...document.querySelectorAll(".network-slot:not([data-lifted])")]
      return {
        name: held?.querySelector(".network-name")?.textContent,
        shadow: held === null ? "" : getComputedStyle(held).boxShadow,
        moved: others.filter((entry) => entry.style.transform !== "" && !entry.style.transform.includes("translate3d(0px, 0px")).length,
      }
    })
    if (shots !== null) {
      await page.screenshot({ path: `${shots}/order-drag.png`, clip: { x: 0, y: 0, width: 320, height: 800 } })
    }
  },
})
check(lifted?.name === "127.0.0.4" && lifted.shadow !== "none" && lifted.moved > 0, "dragging a network lifts it with a shadow, and the others slide out of its way", JSON.stringify(lifted))
check((await order(page)).join() === ["127.0.0.4", "Simnet", "127.0.0.2", "127.0.0.3"].join(), "dropping it puts it in the new place at once", JSON.stringify(await order(page)))
check((await title(page)) === before, "letting go after a drag does not open the network", `${before} then ${await title(page)}`)

const other = await openPage({ width: 1280, height: 800 })
await other.page.locator(".row[data-row]").first().waitFor()
await page.reload()
await page.locator(".row[data-row]").first().waitFor()
check(await until(page, async () => (await order(page))[0] === "127.0.0.4"), "the order is saved and comes back after a reload", JSON.stringify(await order(page)))

await page.locator(".sidebar .network-slot", { hasText: "127.0.0.2" }).locator(".network-head").click()
check(await until(page, async () => (await title(page)) === "127.0.0.2"), "a plain click on a network still opens its server messages", await title(page))

await page.locator(".sidebar .network-slot", { hasText: "Simnet" }).locator(".network-head").focus()
await page.keyboard.press("Alt+ArrowDown")
const keyed = await page.evaluate(() => ({
  order: [...document.querySelectorAll(".sidebar .network-slot .network-name")].map((name) => name.textContent),
  focused: document.activeElement?.closest(".network-slot")?.querySelector(".network-name")?.textContent,
  said: [...document.querySelectorAll(".sidebar [aria-live]")].map((region) => region.textContent).join(" "),
}))
check(
  keyed.order.join() === ["127.0.0.4", "127.0.0.2", "Simnet", "127.0.0.3"].join() && keyed.focused === "Simnet" && keyed.said.includes("Simnet is now 3 of 4"),
  "Alt+Down moves the focused network down one place, keeps the focus on it and says where it went",
  JSON.stringify(keyed),
)
check(
  await until(other.page, async () => (await order(other.page)).join() === keyed.order.join()),
  "another open device follows the new order without a reload",
  JSON.stringify(await order(other.page)),
)
await other.browser.close()

const announcement = async (expected, label) => {
  const said = (await page.locator('.sidebar p[aria-live="polite"]').allTextContents()).filter(Boolean).join(" ")
  check(said === expected, label, said)
}
const savedMove = async (action) => {
  const saved = page.waitForResponse(response => response.url().endsWith("/api/networks/order"))
  await action()
  check((await saved).ok(), "the server saved the network move")
}
const simnet = page.locator(".sidebar .network-slot", { hasText: "Simnet" })
await simnet.locator(".network-row").click({ button: "right" })
await savedMove(() => page.getByRole("menuitem", { name: "Move up" }).click())
check(await until(page, async () => (await order(page))[1] === "Simnet"), "the menu moves the network back up")
await announcement("", "the old keyboard position clears after a menu move")
await savedMove(() => simnet.locator(".network-head").press("Alt+ArrowDown"))
await announcement("Simnet is now 3 of 4.", "repeating the shortcut announces the same position again")

await page.locator(".sidebar .network-slot", { hasText: "127.0.0.3" }).locator(".network-row").click({ button: "right" })
const menu = page.locator("[data-slot='context-menu-content'][data-state='open']")
const items = await menu.getByRole("menuitem").allTextContents()
check(items.includes("Move up") && !items.includes("Move down"), "the menu of the last network offers Move up and not Move down", JSON.stringify(items))
const save = Promise.withResolvers()
const moves = []
let savedFirst = false
await page.route("**/api/networks/order", async (route) => {
  moves.push(route.request().postDataJSON().networks)
  if (moves.length === 1) {
    await save.promise
    const response = await route.fetch()
    savedFirst = response.ok() && moves.length === 1
    await route.fulfill({ response })
  } else {
    await route.abort()
  }
})
await menu.getByRole("menuitem", { name: "Move up" }).click()
check(
  await until(page, async () => (await order(page)).join() === ["127.0.0.4", "127.0.0.2", "127.0.0.3", "Simnet"].join()),
  "Move up in the menu moves it up one place",
  JSON.stringify(await order(page)),
)

await page.locator("[data-slot='context-menu-content']").waitFor({ state: "detached" })
check(await until(page, () => moves.length === 1), "the menu save is in flight")
const kept = await order(page)
await page.locator(".sidebar .network-slot", { hasText: "127.0.0.2" }).locator(".network-head").focus()
await page.keyboard.press("Alt+ArrowUp")
const moved = await order(page)
save.resolve()
check(moved.join() === [kept[1], kept[0], ...kept.slice(2)].join(), "a second move is visible while the menu move is saving", JSON.stringify(moved))
const toast = await page
  .getByText("The new order of your networks was not saved")
  .waitFor({ timeout: 3_000 })
  .then(
    () => true,
    () => false,
  )
const sprang = await until(page, async () => (await order(page)).join() === kept.join())
check(savedFirst && moves.length === 2, "the second save waits for the first")
const [first, second] = moves
check(first?.length === 4 && second?.join() === [first[1], first[0], ...first.slice(2)].join(), "the second save swaps just the top two networks", JSON.stringify(moves))
check(sprang && toast, "when the server cannot save the order, the networks go back and a note says so", JSON.stringify(await order(page)))
await announcement("", "a rejected move clears the obsolete keyboard position")
await page.unroute("**/api/networks/order")

await clearExtras(page)
await page.close()
const real = problems.filter((problem) => !problem.includes("Service Worker registration blocked") && !problem.includes("net::ERR") && !/status of 40[04]/.test(problem))
check(real.length === 0, "the console stays clean on the desktop", real.join(" | "))
await browser.close()

const phone = await openPage({ width: 390, height: 844 }, { hasTouch: true, isMobile: true })
await clearExtras(phone.page)
for (const host of extras.slice(0, 2)) {
  await phone.page.evaluate(
    async ({ host, writeHeaders }) =>
      fetch("api/networks", { method: "POST", headers: writeHeaders, body: JSON.stringify({ preset: "custom", values: { nick: "order" }, address: `${host}:1`, tls: false, channels: [] }) }),
    { host, writeHeaders },
  )
}
await phone.page.reload()
await phone.page.locator(".row[data-row]").first().waitFor()
await phone.page.getByRole("button", { name: "Show networks and channels" }).tap()
await phone.page.waitForFunction(() => document.querySelector(".panes")?.dataset.shown === "start")
await until(phone.page, async () => (await order(phone.page)).length === 3)
const phoneSizes = await phone.page.evaluate(() => ({ room: document.querySelector(".sidebar .room").getBoundingClientRect().height }))
check(phoneSizes.room >= 31.5, "on a phone the rows stay 32 px tall, easy to tap", JSON.stringify(phoneSizes))
const touch = await phone.context.newCDPSession(phone.page)
const press = (type, x, y) => touch.send("Input.dispatchTouchEvent", { type, touchPoints: type === "touchEnd" ? [] : [{ x, y }] })
const phoneTitle = await title(phone.page)
const held = await slot(phone.page, "127.0.0.3")
await press("touchStart", held.x, held.y)
await phone.page.waitForTimeout(900)
await press("touchEnd")
await phone.page.waitForTimeout(200)
const still = await phone.page.evaluate(() => ({
  menu: document.querySelector("[data-slot='context-menu-content'][data-state='open']") !== null,
  shown: document.querySelector(".panes")?.dataset.shown,
}))
check(
  !still.menu && still.shown === "start" && (await title(phone.page)) === phoneTitle,
  "holding a network and letting go opens nothing and keeps the list open",
  JSON.stringify({ ...still, title: await title(phone.page) }),
)

const from = await slot(phone.page, "127.0.0.3")
const to = await slot(phone.page, "Simnet")
await press("touchStart", from.x, from.y)
await phone.page.waitForTimeout(350)
const pickedUp = await phone.page.evaluate(() => document.querySelector(".network-slot[data-lifted]")?.querySelector(".network-name")?.textContent)
const dy = to.middle - from.middle - 4
for (let step = 1; step <= 16; step++) {
  await press("touchMove", from.x, from.y + (dy * step) / 16)
  await phone.page.waitForTimeout(16)
}
await phone.page.waitForTimeout(120)
await press("touchEnd")
check(pickedUp === "127.0.0.3", "on a phone a press and hold picks the network up", String(pickedUp))
check(
  await until(phone.page, async () => (await order(phone.page)).join() === ["127.0.0.3", "Simnet", "127.0.0.2"].join()),
  "dragging it after the hold moves it, without opening its menu",
  JSON.stringify({ order: await order(phone.page), menu: await phone.page.locator("[data-slot='context-menu-content'][data-state='open']").count() }),
)
const shownAfter = await phone.page.evaluate(() => document.querySelector(".panes")?.dataset.shown)
check(shownAfter === "start", "the drag does not slide the panes", String(shownAfter))
if (shots !== null) {
  await phone.page.screenshot({ path: `${shots}/order-phone.png` })
}

const rooms = (page) => page.evaluate(() => {
  const names = (list) => [...document.querySelectorAll(`.sidebar [data-drop-list="${list}"] .room-name`)].map(name => name.textContent).join()
  const network = [...document.querySelectorAll(".sidebar .network")].find(section => section.querySelector(".network-name")?.textContent === "Simnet")
  return { pinned: names("pinned"), channels: names(network.dataset.dropList) }
})
const spot = (page, selector) => page.locator(selector).first().evaluate(node => {
  const box = node.getBoundingClientRect()
  return { x: box.x + box.width / 2, y: box.y + box.height / 2, top: box.top, bottom: box.bottom }
})
const byName = (name) => `.sidebar li:has(.room-name:text-is("${name}"))`
const slide = async (page, from, y, midway) => {
  await press("touchStart", from.x, from.y)
  for (let step = 1; step <= 8; step++) {
    await press("touchMove", from.x, from.y + ((y - from.y) * step) / 8)
    await page.waitForTimeout(16)
  }
  await midway?.()
  await press("touchEnd")
}
const lists = await rooms(phone.page)
const [top, ...others] = lists.channels.split(",")
const last = others.at(-1)
check(lists.pinned === "" && others.length > 0, "the phone lists the channels with nothing pinned", JSON.stringify(lists))
const parked = await phone.page.locator(byName(last)).evaluate((row) => {
  const scroll = row.closest(".sidebar-scroll")
  scroll.style.maxHeight = "120px"
  row.scrollIntoView({ block: "nearest" })
  return scroll.scrollTop
})
const finger = await spot(phone.page, byName(last))
let swiped = null
await slide(phone.page, finger, finger.y + 60, async () => {
  swiped = await phone.page.evaluate(() => ({ top: document.querySelector(".sidebar-scroll").scrollTop, lifted: document.querySelectorAll(".sidebar [data-lifted]").length, handles: document.querySelectorAll(".room-handle").length }))
})
check(parked > 0 && swiped.top < parked && swiped.lifted === 0 && swiped.handles === 0, "a finger on a channel still scrolls the list", JSON.stringify({ parked, ...swiped }))
await phone.page.evaluate(() => {
  const scroll = document.querySelector(".sidebar-scroll")
  scroll.style.maxHeight = ""
  scroll.scrollTop = 0
})
const pressed = await spot(phone.page, byName(top))
await press("touchStart", pressed.x, pressed.y)
const menuOpened = await phone.page.locator("[data-slot='context-menu-content'][data-state='open']").waitFor({ timeout: 3_000 }).then(() => true, () => false)
await press("touchEnd")
check(menuOpened, "holding a channel still opens its menu")
await phone.page.keyboard.press("Escape")
await phone.page.locator("[data-slot='context-menu-content']").waitFor({ state: "detached" })

const watcher = await openPage({ width: 1280, height: 800 })
await watcher.page.locator(".row[data-row]").first().waitFor()
const settled = (page, held) => page.evaluate(async (held) => {
  const area = document.querySelector(".sidebar .network-groups")
  await Promise.all(area.getAnimations({ subtree: true }).map(({ finished }) => finished))
  const rows = [...area.querySelectorAll(".list-label, .left-hint, .empty-list > p, .network-row, [data-row]")].filter(row => row.getBoundingClientRect().height > 1 && getComputedStyle(row).visibility === "visible" && getComputedStyle(row).opacity !== "0" && row.querySelector(".room-name")?.textContent !== held)
  return rows.map(row => [(row.querySelector(".room-name") ?? row).textContent, Math.round(row.getBoundingClientRect().top)])
}, held)
const place = async (name, y, expected, label, midway) => {
  const saved = phone.page.waitForResponse(response => response.url().endsWith("/place"))
  await slide(phone.page, await spot(phone.page, `${byName(name)} .room-handle`), y, midway)
  check((await saved).ok(), "the server saved the drop")
  check(await until(phone.page, async () => JSON.stringify(await rooms(phone.page)) === JSON.stringify(expected)), label, JSON.stringify(await rooms(phone.page)))
  check(await until(watcher.page, async () => JSON.stringify(await rooms(watcher.page)) === JSON.stringify(expected)), "another open device follows the drop", JSON.stringify(await rooms(watcher.page)))
}
const lands = async (y, expected, label) => {
  const from = await spot(phone.page, byName(top))
  await phone.page.mouse.move(from.x, from.y)
  await phone.page.mouse.down()
  await phone.page.mouse.move(from.x, y, { steps: 8 })
  const preview = await settled(phone.page, top)
  await phone.page.mouse.up()
  check(await until(phone.page, async () => JSON.stringify(await rooms(phone.page)) === JSON.stringify(expected)), label, JSON.stringify(await rooms(phone.page)))
  const landed = await settled(phone.page, top)
  check(preview.length > 3 && JSON.stringify(landed) === JSON.stringify(preview), "the other rows stay where they were on the drop", JSON.stringify({ preview, landed }))
}
const head = await spot(phone.page, ".sidebar .network-groups")
await lands(head.top + 10, { pinned: top, channels: others.join() }, "a mouse pins the first channel")
const heading = await spot(phone.page, ".sidebar [data-group=pinned] .list-label")
await lands((await spot(phone.page, byName(others[0]))).top + heading.top - heading.bottom, lists, "a mouse unpins the last one")
await phone.page.getByRole("button", { name: "Edit sidebar" }).tap()
await phone.page.locator(".room-handle").first().waitFor()
check(await phone.page.locator(".sidebar [data-drop-list=pinned]").isVisible(), "editing shows Pinned while it is empty")
await place(last, (await spot(phone.page, byName(top))).top + 2, { pinned: "", channels: [last, top, ...others.slice(0, -1)].join() }, "a handle moves a channel within its network")
const zone = await spot(phone.page, ".sidebar [data-drop-list=pinned]")
let firstPin = []
await place(top, zone.y, { pinned: top, channels: [last, ...others.slice(0, -1)].join() }, "a handle pins the first channel", async () => { firstPin = await settled(phone.page, top) })
const pinned = await settled(phone.page, top)
check(firstPin.length > 3 && JSON.stringify(pinned) === JSON.stringify(firstPin), "the first pin replaces the empty hint without moving other rows on release", JSON.stringify({ firstPin, pinned }))
const below = await spot(phone.page, byName(last))
let opened = []
await place(top, below.top + 2, { pinned: "", channels: [top, last, ...others.slice(0, -1)].join() }, "a handle unpins it beside a channel of its network", async () => { opened = await settled(phone.page, top) })
const landed = await settled(phone.page, top)
check(opened.length > 3 && JSON.stringify(landed) === JSON.stringify(opened), "the other rows and the empty Pinned stay where they were on the drop", JSON.stringify({ opened, landed }))
check((await title(phone.page)) === phoneTitle, "a drop opens nothing", await title(phone.page))
if (shots !== null) {
  await phone.page.screenshot({ path: `${shots}/order-edit.png` })
}
const target = await slot(phone.page, "127.0.0.2")
await slide(phone.page, await spot(phone.page, `${byName(last)} .room-handle`), target.y)
check(
  await phone.page.getByText(`${last} belongs to Simnet and cannot move to another network.`).first().waitFor({ timeout: 3_000 }).then(() => true, () => false),
  "a drop on another network says why it is refused",
)
await place(last, (await spot(phone.page, byName(others.at(-2) ?? top))).bottom - 2, lists, "the channels are back in their first order")
const beside = await spot(phone.page, `${byName(top)} .room-handle`)
const shifts = phone.page.evaluate(() => new Promise((resolve) => {
  const sidebar = document.querySelector(".sidebar")
  const start = sidebar.getBoundingClientRect().x
  const until = performance.now() + 600
  let most = 0
  const look = () => {
    most = Math.max(most, Math.abs(sidebar.getBoundingClientRect().x - start))
    if (performance.now() < until) requestAnimationFrame(look)
    else resolve(most)
  }
  look()
}))
await press("touchStart", beside.x, beside.y)
for (let step = 1; step <= 8; step++) {
  await press("touchMove", beside.x - step * 8, beside.y + (step <= 4 ? step : 8 - step) * 6)
  await phone.page.waitForTimeout(16)
}
const pulled = await phone.page.locator(".sidebar li[data-lifted]").count()
await press("touchEnd")
check(pulled === 1 && await shifts < 1, "a diagonal pull on a handle leaves the panes still", String(await shifts))
check(JSON.stringify(await rooms(phone.page)) === JSON.stringify(lists), "letting go where it started moves nothing", JSON.stringify(await rooms(phone.page)))
const heights = () => phone.page.evaluate(() => [...document.querySelectorAll(".sidebar .network li[data-tucked]")].map(row => row.getBoundingClientRect().height))
await phone.page.getByRole("button", { name: "Simnet channels" }).tap()
await phone.page.locator(".sidebar .network li[data-tucked]").first().waitFor({ state: "attached" })
check(await until(phone.page, async () => (await heights()).every(height => height === 0)), "a folded network leaves no blank rows while editing", JSON.stringify(await heights()))
await phone.page.getByRole("button", { name: "Simnet channels" }).tap()
await phone.page.getByRole("tab", { name: "DMs" }).tap()
const noDirect = await phone.page.locator(".overview-list[data-state=active]").evaluate(list => ({ said: list.innerText.split("No direct messages yet.").length - 1, zones: list.querySelectorAll("[data-drop-list]").length }))
check(noDirect.said === 1 && noDirect.zones === 0, "DMs say once that there are none and offer nowhere to drop", JSON.stringify(noDirect))
await phone.page.getByRole("tab", { name: "Channels" }).tap()
await phone.page.getByRole("button", { name: "Done", exact: true }).tap()
await phone.page.locator(".room-handle").first().waitFor({ state: "detached" })
await watcher.browser.close()

await clearExtras(phone.page)
const phoneReal = phone.problems.filter((problem) => !problem.includes("Service Worker registration blocked") && !problem.includes("net::ERR") && !/status of 40[04]/.test(problem))
check(phoneReal.length === 0, "the console stays clean on the phone", phoneReal.join(" | "))
await phone.browser.close()

if (failures.length > 0) {
  process.exitCode = 1
} else {
  console.log("order check passed")
}
