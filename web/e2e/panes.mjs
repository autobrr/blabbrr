import { openPage } from "./browser.mjs"

const shots = process.argv[2] ?? null
const failures = []
const check = (ok, label, detail = "") => {
  console.log(`${ok ? "ok  " : "FAIL"} ${label}${detail === "" ? "" : ` (${detail})`}`)
  if (!ok) {
    failures.push(label)
  }
}

const width = 390
const height = 844
const { browser, context, page, problems } = await openPage({ width, height }, { hasTouch: true, isMobile: true, deviceScaleFactor: 3 })
const cdp = await context.newCDPSession(page)

const touch = (type, x, y) => cdp.send("Input.dispatchTouchEvent", { type, touchPoints: type === "touchEnd" ? [] : [{ x, y }] })
const drag = async (dx, { x = width / 2, y = height / 2, dy = 0, steps = 12, gap = 16 } = {}) => {
  await touch("touchStart", x, y)
  for (let step = 1; step <= steps; step++) {
    await touch("touchMove", x + (dx * step) / steps, y + (dy * step) / steps)
    await page.waitForTimeout(gap)
  }
}
const swipe = async (dx, options = {}) => {
  await drag(dx, options)
  await touch("touchEnd")
}

const state = () =>
  page.evaluate(() => {
    const panes = document.querySelector(".panes")
    const box = (selector) => {
      const found = document.querySelector(selector)
      if (found === null) {
        return null
      }
      const rect = found.getBoundingClientRect()
      return { left: Math.round(rect.left), right: Math.round(rect.right) }
    }
    const active = document.activeElement
    return {
      shown: panes?.dataset.shown ?? null,
      left: Math.round(panes?.scrollLeft ?? -1),
      start: box(".pane-side[data-pane='start']"),
      chat: box(".pane-chat"),
      end: box(".pane-side[data-pane='end']"),
      dim: Number(getComputedStyle(document.querySelector(".panes-scrim") ?? document.body).opacity),
      chatInert: document.querySelector(".pane-chat-body")?.inert ?? null,
      focusIn: active?.closest("[data-pane]")?.getAttribute("data-pane") ?? null,
      title: document.querySelector(".stage-title h1")?.textContent ?? "",
    }
  })

const settle = async () => {
  let last = ""
  for (let tries = 0; tries < 40; tries++) {
    const now = JSON.stringify(await state())
    if (now === last) {
      return JSON.parse(now)
    }
    last = now
    await page.waitForTimeout(200)
  }
  return JSON.parse(last)
}

const shownAs = (pane) =>
  page
    .waitForFunction((want) => document.querySelector(".panes")?.dataset.shown === want, pane, { timeout: 5000 })
    .catch(async (error) => {
      throw new Error(`waited for ${pane}: ${JSON.stringify(await state())} console ${problems.join(" | ")}`, {
        cause: error,
      })
    })

let now = await settle()
check(now.shown === "chat" && now.chat.left === 0 && now.start.right <= 0, "the app opens on the chat, with the channels off screen", JSON.stringify(now))

await page.getByRole("button", { name: "Show networks and channels" }).tap()
await shownAs("start")
await page.locator(".pane-side[data-pane='start'] .room:has-text('#help')").click()
await page.waitForFunction(() => document.querySelector(".stage-title h1")?.textContent === "#help")
now = await settle()
check(now.shown === "chat" && now.chat.left === 0, "picking a channel goes back to the chat", JSON.stringify(now))
check(now.end !== null && now.end.left >= width, "a channel keeps its people one swipe to the left", JSON.stringify(now.end))
check(now.dim === 0 && now.chatInert === false, "the chat is not dimmed and takes input", `dim ${now.dim}`)

const live = await page.locator(".scroller").evaluate(box => ({
  rows: box.querySelectorAll(".row[data-row]").length,
  bottom: Math.round(box.scrollTop),
}))
check(live.rows > 0 && live.bottom === 0, "pane timing starts at the newest messages in a populated chat", JSON.stringify(live))

const rate = Number(process.env.BLABBRR__PANE_CPU ?? 1)
const slide = async (tap) => {
  if (rate !== 1) await cdp.send("Emulation.setCPUThrottlingRate", { rate })
  await page.evaluate(() => {
    window.slideDone = new Promise((done, reject) => {
      let touched = null
      let received = null
      let clicked = null
      addEventListener("click", () => { clicked = performance.now() }, { capture: true, once: true })
      addEventListener("touchstart", (event) => {
        touched = event.timeStamp
        received = performance.now()
      }, { capture: true, once: true, passive: true })
      const panes = document.querySelector(".panes")
      const chat = panes.querySelector(".pane-chat")
      const position = () => `${Math.round(panes.scrollLeft)}/${Math.round(chat.getBoundingClientRect().left)}`
      let last = position()
      let first = null
      let moved = null
      let quiet = 0
      const measure = () => {
        const here = position()
        if (here !== last) {
          last = here
          moved = performance.now()
          first ??= moved
          quiet = 0
        }
      }
      const observer = new MutationObserver(measure)
      observer.observe(panes.querySelector(".pane-track"), { attributeFilter: ["style"] })
      const deadline = performance.now() + 5000
      const tick = () => {
        if (performance.now() > deadline) {
          observer.disconnect()
          reject(new Error(touched === null ? "The tap never arrived" : "The pane kept moving"))
          return
        }
        if (touched !== null) quiet++
        measure()
        if (touched !== null && quiet >= 30) {
          observer.disconnect()
          done({
            received: Math.round(received - touched),
            click: clicked === null ? null : Math.round(clicked - touched),
            first: Math.round((first ?? touched) - touched),
            took: Math.round((moved ?? touched) - touched),
          })
        } else {
          requestAnimationFrame(tick)
        }
      }
      requestAnimationFrame(tick)
    })
  })
  await tap()
  const times = await page.evaluate(() => window.slideDone)
  if (rate !== 1) await cdp.send("Emulation.setCPUThrottlingRate", { rate: 1 })
  return { ...times, ...(await state()) }
}
const scrim = (x) => () => page.touchscreen.tap(x, height / 2)
const channels = page.getByRole("button", { name: "Show networks and channels" })
const slides = [
  ["channels", await slide(() => channels.tap()), "start"],
  ["back", await slide(scrim(width - 30)), "chat"],
  ["people", await slide(() => page.getByRole("button", { name: /people in #help/ }).tap()), "end"],
  ["back", await slide(scrim(30)), "chat"],
]
const landedOn = (pane, at) => (pane === "start" ? at.start.left === 0 : pane === "end" ? at.end.right === width : at.chat.left === 0)
const timely = (at, pane) => at.click !== null && at.first > 0 && at.first < at.took && at.took <= 250 && at.shown === pane && landedOn(pane, at)
check(
  slides.every(([, at, pane]) => timely(at, pane)),
  "a tap slides a pane fully in or out within a quarter second, and it then stays still",
  slides.map(([name, at]) => `${name} ${at.took}ms on ${at.shown} (touch delivered at ${at.received}ms, click at ${at.click}ms, first motion at ${at.first}ms)`).join(", "),
)

await drag(150, { x: 100 })
const mid = await state()
const midWidth = mid.start.right - mid.start.left
check(
  mid.start.right >= 120 && mid.start.right <= 150 && Math.abs(mid.dim - mid.start.right / midWidth) < 0.08,
  "mid-swipe, the channels follow the finger and the dim grows with them",
  `edge at ${mid.start.right}px, dim ${mid.dim.toFixed(2)}`,
)
check(mid.shown === "chat" && mid.chatInert === false, "mid-swipe, the chat still counts as open, so letting go early loses nothing")
await touch("touchMove", 360, height / 2)
await touch("touchEnd")
now = await settle()
const sideWidth = now.start.right - now.start.left
check(now.shown === "start" && now.start.left === 0, "a swipe to the right brings in the channels", JSON.stringify(now))
check(now.chat.left === sideWidth && now.chat.left < width, "the chat moves aside and stays in sight next to the channels", `chat starts at ${now.chat.left}px`)
check(now.dim > 0.9, "the chat dims while the channels are open", `dim ${now.dim}`)
check(now.chatInert === true, "the chat ignores taps and the keyboard while the channels are open")
check(now.focusIn === "start", "focus moves into the channels, so a screen reader starts there", String(now.focusIn))
const startRole = await page
  .locator(".pane-side[data-pane='start']")
  .evaluate((pane) => ({ role: pane.getAttribute("role"), modal: pane.getAttribute("aria-modal"), label: pane.getAttribute("aria-label") }))
check(startRole.role === "dialog" && startRole.modal === "true" && startRole.label !== "", "the channels are a labelled modal panel for screen readers", JSON.stringify(startRole))
if (shots !== null) {
  await page.screenshot({ path: `${shots}/panes-channels.png` })
}

const scrimTap = await page.locator(".panes-scrim").boundingBox()
await page.touchscreen.tap(width - 20, height / 2)
now = await settle()
check(now.shown === "chat" && now.chat.left === 0, "a tap on the dimmed chat goes back to it", `${JSON.stringify(scrimTap)} ${JSON.stringify(now)}`)
check(now.dim === 0 && now.chatInert === false, "back on the chat, the dim is gone and the chat takes input again", `dim ${now.dim}`)

await swipe(260)
await settle()
const networkMenu = page.locator(".pane-side[data-pane='start'] .network-menu").first()
const options = await networkMenu.boundingBox()
await swipe(-220, { x: options.x + options.width / 2, y: options.y + options.height / 2 })
now = await settle()
check(now.shown === "chat" && (await page.getByRole("menu").count()) === 0, "a swipe from network options returns to chat without opening the menu")
await swipe(260)
await settle()
await networkMenu.tap()
await page.getByRole("menu").waitFor()
await page.keyboard.press("Escape")
await page.getByRole("menu").waitFor({ state: "detached" })
await page.touchscreen.tap(width - 20, height / 2)
now = await settle()
check(now.shown === "chat", "a tap still opens network options and returns cleanly")

const resting = now.chat.left
await swipe(60, { steps: 20, gap: 30 })
now = await settle()
check(now.shown === "chat" && now.chat.left === resting, "a short drag springs back to the chat", JSON.stringify(now))

await swipe(-260)
now = await settle()
check(now.shown === "end" && now.end.right === width, "a swipe to the left brings in the people", JSON.stringify(now))
check(now.focusIn === "end" && now.chatInert === true && now.dim > 0.9, "the chat dims and focus moves to the people", JSON.stringify(now))
const people = await page.locator(".pane-side[data-pane='end'] .members-row").count()
check(people > 0, "the people pane lists the channel's people", `${people} rows`)
if (shots !== null) {
  await page.screenshot({ path: `${shots}/panes-people.png` })
}

await page.keyboard.press("Escape")
now = await settle()
check(now.shown === "chat" && now.chat.left === 0, "Escape goes back to the chat", JSON.stringify(now))

await channels.focus()
await page.locator("[data-slot='tooltip-content']:not([data-state='closed'])").waitFor()
const holdExit = await page.addStyleTag({ content: "[data-slot='tooltip-content'][data-state='closed'] { animation-play-state: paused !important }" })
await channels.tap()
await shownAs("start")
await page.evaluate(() => document.activeElement?.blur())
await page.keyboard.press("Escape")
now = await settle()
await holdExit.evaluate((style) => style.remove())
check(now.shown === "chat", "Escape closes the channels even when nothing in them has focus", JSON.stringify(now))

await page.getByRole("button", { name: "Show networks and channels" }).tap()
await shownAs("start")
const gear = page.locator(".pane-side[data-pane='start']").getByRole("button", { name: "Settings", exact: true })
await gear.tap()
await page.locator("[data-panel='settings']").waitFor()
await page.locator("[data-panel='settings']").getByRole("button", { name: "Close", exact: true }).tap()
await page.locator("[data-panel='settings']").waitFor({ state: "detached" })
now = await settle()
const backOn = await page.evaluate(() => document.activeElement?.getAttribute("aria-label") ?? document.activeElement?.tagName)
check(now.shown === "start", "closing settings opened from the channels leaves the channels open", JSON.stringify(now))
check(backOn === "Settings", "focus goes back to the settings button in the channels", String(backOn))
check((await page.locator("[data-slot='tooltip-content']:not([data-state='closed'])").count()) === 0, "a tap on Close puts focus back without popping up a tooltip")

await gear.focus()
await page.keyboard.press("Enter")
await page.locator("[data-panel='settings']").waitFor()
await page.keyboard.press("Escape")
await page.locator("[data-panel='settings']").waitFor({ state: "detached" })
now = await settle()
check(now.shown === "start", "Escape in settings closes only settings, and the channels stay open", JSON.stringify(now))
const presses = []
for (let press = 0; press < 3 && (await state()).shown !== "chat"; press++) {
  const tip = await page.locator("[data-slot='tooltip-content']:not([data-state='closed'])").count()
  presses.push(tip > 0 ? "tooltip" : "pane")
  await page.keyboard.press("Escape")
  await page
    .locator("[data-slot='tooltip-content']")
    .waitFor({ state: "detached", timeout: 2_000 })
    .catch(() => {})
  await settle()
}
check((await state()).shown === "chat" && presses.at(-1) === "pane" && presses.length <= 2, "from there Escape closes the keyboard focus tooltip, then the channels", presses.join(", "))

const aligned = (state) => {
  const spots = { start: state.start?.left === 0, chat: state.chat?.left === 0, end: state.end?.right === width }
  return spots[state.shown] === true && (state.shown === "chat" ? state.dim === 0 && !state.chatInert : state.dim > 0.95 && state.chatInert)
}
const quick = { steps: 8, gap: 8 }
const chained = []
await page.getByRole("button", { name: "Show networks and channels" }).tap()
await shownAs("start")
await settle()
await swipe(-240, { x: 300, ...quick })
await page.waitForTimeout(120)
await swipe(-240, { x: 300, ...quick })
now = await settle()
chained.push(`channels, left, left: ${now.shown}${aligned(now) ? "" : " (misaligned)"}`)
await swipe(240, { x: 90, ...quick })
await page.waitForTimeout(120)
await swipe(240, { x: 90, ...quick })
now = await settle()
chained.push(`people, right, right: ${now.shown}${aligned(now) ? "" : " (misaligned)"}`)
check(chained[0].endsWith(": end") && chained[1].endsWith(": start"), "two quick swipes in a row move two steps, from the channels to the people and back", chained.join(", "))
await page.keyboard.press("Escape")
await shownAs("chat")
await settle()
const burst = []
for (const dx of [240, -240, -240, 240, 240, -240, -240, 240]) {
  await swipe(dx, { x: dx > 0 ? 90 : 300, ...quick })
  await page.waitForTimeout(60)
  burst.push((await state()).shown)
}
now = await settle()
check(aligned(now), "after a burst of quick swipes both ways, the panes rest fully on one pane, with the dim and taps to match", `${burst.join(" ")} then ${JSON.stringify(now)}`)
if (now.shown !== "chat") {
  await page.keyboard.press("Escape")
  await shownAs("chat")
}
await settle()

const flings = []
for (const [label, dx, steps, gap, rest] of [
  ["long drag", -360, 4, 8, true],
  ["flick", -370, 2, 2, true],
  ["right after opening", -360, 3, 4, false],
  ["right after opening, slower", -300, 6, 10, false],
]) {
  await page.getByRole("button", { name: "Show networks and channels" }).tap()
  await shownAs("start")
  if (rest) {
    await settle()
  }
  await swipe(dx, { x: width - 10, steps, gap })
  now = await settle()
  flings.push(`${label}: ${now.shown}`)
  console.log("  fling", label, now.shown)
  if (now.shown !== "chat") {
    await page.keyboard.press("Escape")
    await shownAs("chat")
  }
}
check(
  flings.every((fling) => fling.endsWith(": chat")),
  "a long or hard swipe back from the channels stops at the chat, not past it at the people",
  flings.join(", "),
)
await settle()
const backFlicks = []
for (const [label, dx, x] of [
  ["quick", 160, 40],
  ["long", 300, 60],
]) {
  await swipe(-260)
  await shownAs("end")
  await swipe(dx, { x, steps: 4, gap: 8 })
  now = await settle()
  backFlicks.push(`${label}: ${now.shown}`)
  if (now.shown !== "chat") {
    await page.keyboard.press("Escape")
    await shownAs("chat")
  }
}
check(
  backFlicks.every((flick) => flick.endsWith(": chat")),
  "a quick or long flick back from the people, right after they open, stops at the chat",
  backFlicks.join(", "),
)
await swipe(-260)
await shownAs("end")
await settle()
await swipe(370, { x: 10, steps: 3, gap: 4 })
now = await settle()
check(now.shown === "chat" && now.chat.left === 0, "a long swipe back from the people stops at the chat, not past it at the channels", JSON.stringify(now))
const appUrl = page.url()
const onList = []
for (let round = 0; round < 3; round++) {
  await swipe(-260)
  await shownAs("end")
  await settle()
  const under = await page.evaluate(([x, y]) => document.elementFromPoint(x, y)?.closest(".members") !== null, [width / 2, height / 2])
  await swipe(240, { x: width / 2, ...quick })
  now = await settle()
  onList.push(`${under ? "list" : "not the list"}: ${page.url() === appUrl ? now.shown : `left the app for ${page.url()}`}`)
  if (page.url() !== appUrl) {
    await page.goto(appUrl)
    await page.waitForSelector(".row[data-row]")
    break
  }
  if (now.shown !== "chat") {
    await page.keyboard.press("Escape")
    await shownAs("chat")
  }
}
check(onList.length === 3 && onList.every((round) => round === "list: chat"), "a swipe back that starts on the people list closes it, and the browser stays on blabbrr", onList.join(", "))

const picks = []
for (let round = 0; round < 4; round++) {
  await shownAs("chat")
  await settle()
  const from = (await state()).title
  await swipe(300, { steps: 12, gap: 40 })
  const room = await page.evaluate((current) => {
    const found = [...document.querySelectorAll(".pane-side[data-pane='start'] .room")].find((entry) => entry.querySelector(".room-name")?.textContent !== current)
    const rect = found?.getBoundingClientRect()
    return found === undefined ? null : { name: found.querySelector(".room-name")?.textContent ?? "", x: rect.left + rect.width / 2, y: rect.top + rect.height / 2 }
  }, from)
  await touch("touchStart", room.x, room.y)
  await page.waitForTimeout(40)
  await touch("touchEnd")
  const closed = await page
    .waitForFunction(() => document.querySelector(".panes")?.dataset.shown === "chat", null, { timeout: 3000 })
    .then(
      () => true,
      () => false,
    )
  now = await settle()
  picks.push(`${from} to ${room.name}: ${now.title}${closed ? "" : ", list left open"}`)
  if (!closed) {
    await page.keyboard.press("Escape")
  }
}
check(
  picks.every((pick) => pick.endsWith(pick.split(" to ")[1].split(":")[0]) && !pick.includes("left open")),
  "one tap on a channel while the list is still sliding in opens it and closes the list",
  picks.join("; "),
)

const topBefore = await page.evaluate(() => {
  const list = [...document.querySelectorAll(".pane-chat *")].find((found) => found.scrollHeight > found.clientHeight + 50 && getComputedStyle(found).overflowY !== "visible")
  list?.setAttribute("data-probe", "")
  return list?.scrollTop ?? null
})
await swipe(0, { y: 250, dy: 400 })
now = await settle()
await page.waitForTimeout(1_200)
const topAfter = await page.evaluate(() => document.querySelector("[data-probe]")?.scrollTop ?? null)
check(
  topBefore !== null && topAfter !== topBefore && now.shown === "chat" && now.chat.left === resting,
  "a swipe up or down scrolls the chat and leaves the panes alone",
  `${topBefore} to ${topAfter}, ${JSON.stringify(now)}`,
)

await page.getByRole("button", { name: /people in #help/ }).tap()
await shownAs("end")
const draftBefore = await page.locator(".composer textarea").inputValue()
const person = page.locator(".pane-side[data-pane='end'] button.member:not([disabled])").first()
const nick = ((await person.getAttribute("title")) ?? "").replace(/^Mention /, "")
await person.click()
now = await settle()
const draftAfter = await page.locator(".composer textarea").inputValue()
check(
  now.shown === "chat" && nick !== "" && draftAfter.includes(nick),
  "tapping a person goes back to the chat with their name in the message",
  `${JSON.stringify(draftBefore)} to ${JSON.stringify(draftAfter)}, ${now.shown}`,
)
await page.locator(".composer textarea").fill("")

await swipe(260)
await shownAs("start")
const otherRoom = page.locator(".pane-side[data-pane='start'] .room").filter({ hasNotText: "#help" }).first()
const otherName = ((await otherRoom.locator(".room-name").textContent()) ?? "").trim()
await otherRoom.click()
now = await settle()
check(now.shown === "chat" && now.title === otherName, "picking a channel goes back to the chat in that channel", `${otherName}: ${JSON.stringify(now)}`)

const noPeople = await page.evaluate(() => document.querySelector(".pane-side[data-pane='end']") === null)
if (noPeople) {
  const before = (await state()).chat.left
  await swipe(-260)
  now = await settle()
  check(now.shown === "chat" && now.chat.left === before, "where there is no people list, a swipe to the left does nothing", JSON.stringify(now))
}
await swipe(260)
await shownAs("start")
await page.locator(".pane-side[data-pane='start'] .room:has-text('#help')").tap()
await page.waitForFunction(() => document.querySelector(".stage-title h1")?.textContent === "#help")
now = await settle()
check(now.shown === "chat" && now.chat.left === 0 && !now.chatInert, "a channel tapped while the channels are still sliding in still takes you to the chat", JSON.stringify(now))

await page.evaluate(() => document.activeElement?.blur())
await page.emulateMedia({ reducedMotion: "reduce" })
await page.getByRole("button", { name: "Show networks and channels" }).tap()
const jumped = await page.evaluate(
  () => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(() => done(Math.round(document.querySelector(".pane-side[data-pane='start']").getBoundingClientRect().left))))),
)
check(jumped === 0, "with reduced motion, the channels appear at once instead of sliding", `${jumped}px from the edge two frames later`)
await page.keyboard.press("Escape")
await shownAs("chat")
await page.emulateMedia({ reducedMotion: "no-preference" })
await page.evaluate(() => document.activeElement?.blur())
await page
  .locator("[data-slot='tooltip-content']")
  .waitFor({ state: "detached", timeout: 2_000 })
  .catch(() => {})
await page.getByRole("button", { name: "Show networks and channels" }).tap()
await page.keyboard.press("Escape")
now = await settle()
check(now.shown === "chat" && now.chat.left === 0, "Escape right after opening the channels turns them back before they arrive", JSON.stringify(now))

await drag(-190, { x: 300 })
await cdp.send("Input.dispatchTouchEvent", { type: "touchCancel", touchPoints: [] })
now = await settle()
check(now.shown === "chat" && aligned(now), "a cancelled gesture returns to the chat", JSON.stringify(now))

const wheelX = 30
await page.mouse.move(wheelX, 390)
await page.evaluate(() => {
  window.wheelTimes = []
  document.querySelector(".pane-track").addEventListener("wheel", (event) => window.wheelTimes.push(event.timeStamp), { passive: true })
})
const wheelStart = Date.now() / 1000 - 1
let wheelCount = 0
const wheel = async (deltaX, ms) => {
  await cdp.send("Input.dispatchMouseEvent", {
    type: "mouseWheel", x: wheelX, y: 390, deltaX, deltaY: 0, timestamp: wheelStart + ms / 1000,
  })
  await page.waitForFunction(count => window.wheelTimes.length === count, ++wheelCount, { timeout: 5000 })
}
await wheel(330, 0)
await shownAs("end")
await wheel(-330, 300)
await shownAs("chat")
await wheel(-330, 310)
now = await settle()
check(now.shown === "chat" && aligned(now), "one trackpad gesture and its momentum stop at chat", JSON.stringify(now))
await wheel(-330, 510)
now = await settle()
check(now.shown === "start" && aligned(now), "a separate trackpad gesture opens channels", JSON.stringify(now))
const wheelTimes = await page.evaluate(() => window.wheelTimes.map((at) => Math.round(at - window.wheelTimes[0])))
check(wheelTimes.length === 4 && [0, 300, 310, 510].every((at, i) => Math.abs(at - wheelTimes[i]) <= 1),
  "the browser received the intended trackpad intervals", JSON.stringify(wheelTimes))
await page.keyboard.press("Escape")
await settle()

const rows = page.locator(".scroller .row[data-row]")
await page.waitForFunction(() => {
  const box = document.querySelector(".scroller")
  if (box.querySelectorAll(".row[data-row]").length >= 500) return true
  box.scrollTop = -box.scrollHeight
  return false
}, undefined, { timeout: 5000 })
await settle()
const beforeTab = await rows.count()
check(beforeTab >= 500, "tabbing starts with at least 500 messages loaded", `${beforeTab} rows`)
await page.locator(".composer textarea").focus()
const reached = new Set()
for (let step = 0; step < 60; step++) {
  await page.keyboard.press("Tab")
  reached.add(await page.evaluate(() => document.activeElement?.closest("[data-pane]")?.getAttribute("data-pane") ?? "none"))
}
check(!reached.has("start") && !reached.has("end"), "Tab stays in the chat and never lands in a hidden pane", [...reached].join(", "))

await page.evaluate(() => document.activeElement?.blur())
await settle()
const loaded = await rows.count()
const opened = await slide(() => channels.tap())
check(
  loaded >= 500 && opened.title === "#help" && timely(opened, "start"),
  "channels open within a quarter second after tabbing through a long transcript",
  JSON.stringify({ rows: loaded, rate, ...opened }),
)
await scrim(width - 30)()
await shownAs("chat")
await settle()

const swipeFrames = async (side) => {
  const right = side === "start"
  if (rate !== 1) await cdp.send("Emulation.setCPUThrottlingRate", { rate })
  await page.evaluate((target) => {
    window.swipeTrace = new Promise((done, reject) => {
      const panes = document.querySelector(".panes")
      const track = panes.querySelector(".pane-track")
      const chat = panes.querySelector(".pane-chat")
      const sideWidth = panes.querySelector(".pane-side").getBoundingClientRect().width
      const destination = target === "start" ? sideWidth : -sideWidth
      const frames = []
      const longTasks = []
      let taskObserver = null
      if (typeof PerformanceObserver !== "undefined" && PerformanceObserver.supportedEntryTypes?.includes("longtask")) {
        taskObserver = new PerformanceObserver((list) => {
          for (const entry of list.getEntries()) longTasks.push({ start: entry.startTime, dur: entry.duration })
        })
        taskObserver.observe({ entryTypes: ["longtask"] })
      }
      let releasedAt = null
      const onEnd = () => { releasedAt = performance.now() }
      track.addEventListener("touchend", onEnd, { once: true, passive: true })
      const deadline = performance.now() + 5000
      const finish = () => {
        track.removeEventListener("touchend", onEnd)
        taskObserver?.disconnect()
      }
      const tick = (now) => {
        if (now > deadline) {
          finish()
          reject(new Error(`swipe to ${target} did not settle`))
          return
        }
        const left = Math.round(chat.getBoundingClientRect().left * 10) / 10
        const settled = panes.dataset.shown === target && Math.abs(left - destination) < 1
        frames.push({ at: now, left, released: releasedAt !== null })
        if (settled) {
          finish()
          const first = frames.findIndex((frame) => Math.abs(frame.left) >= 1)
          const arrived = frames.findIndex((frame, index) => index >= Math.max(0, first) && Math.abs(frame.left - destination) < 1)
          const motion = first >= 0 && arrived >= first ? frames.slice(first, arrived + 1) : []
          let dragGap = 0
          let glideGap = 0
          let dragMoved = 0
          let glideMoved = 0
          for (let i = 1; i < motion.length; i++) {
            const gap = motion[i].at - motion[i - 1].at
            if (motion[i].released) {
              glideGap = Math.max(glideGap, gap)
              if (motion[i].left !== motion[i - 1].left) glideMoved++
            } else {
              dragGap = Math.max(dragGap, gap)
              if (motion[i].left !== motion[i - 1].left) dragMoved++
            }
          }
          const motionStart = motion[0]?.at ?? 0
          const motionEnd = motion.at(-1)?.at ?? 0
          const motionTasks = longTasks.filter((task) => task.start >= motionStart && task.start < motionEnd).map((task) => task.dur)
          done({
            frames: motion.length,
            dragMoved,
            glideMoved,
            dragGap: Math.round(dragGap),
            glideGap: Math.round(glideGap),
            maxGap: Math.round(Math.max(dragGap, glideGap)),
            longestTask: Math.round(Math.max(0, ...motionTasks)),
          })
          return
        }
        requestAnimationFrame(tick)
      }
      requestAnimationFrame(tick)
    })
  }, side)
  await swipe(right ? 200 : -200, { x: right ? 60 : width - 60, steps: 16, gap: 16 })
  const stats = await page.evaluate(() => window.swipeTrace)
  if (rate !== 1) await cdp.send("Emulation.setCPUThrottlingRate", { rate: 1 })
  await scrim(right ? width - 30 : 30)()
  await shownAs("chat")
  await settle()
  return stats
}
const longSwipes = [
  ["channels", await swipeFrames("start")],
  ["people", await swipeFrames("end")],
]
check(
  loaded >= 500 && longSwipes.every(([, s]) => s.dragMoved >= 6 && s.glideMoved >= 2 && s.maxGap < 100 && s.longestTask < 100),
  "swiping to either panel in a long chat paints evenly through the drag and release glide",
  longSwipes.map(([name, s]) => `${name} maxGap=${s.maxGap}ms (drag ${s.dragGap}ms/${s.dragMoved}f, glide ${s.glideGap}ms/${s.glideMoved}f, longestTask ${s.longestTask}ms)`).join(", "),
)

async function closeKeyboard(field, move, destination) {
  await field.tap()
  await field.evaluate(input => {
    if (document.activeElement !== input) throw new Error("Keyboard check needs a focused field")
    window.blurPane = null
    input.addEventListener("blur", () => { window.blurPane = document.querySelector(".panes").dataset.shown }, { once: true })
  })
  await move()
  await shownAs(destination)
  await page.waitForFunction(() => window.blurPane !== null, undefined, { timeout: 5000 })
  const atBlur = await page.evaluate(() => window.blurPane)
  check(atBlur === destination, `the ${destination} pane finishes moving before keyboard dismissal`, atBlur)
}
const draft = page.locator(".composer textarea")
const filter = page.getByRole("searchbox", { name: /Find someone in #help/ })
await draft.fill("Keep this draft")
await closeKeyboard(draft, () => channels.tap(), "start")
await scrim(width - 30)()
await shownAs("chat")
await closeKeyboard(draft, () => swipe(-168, { x: 305, steps: 5 }), "end")
await closeKeyboard(filter, scrim(30), "chat")
await closeKeyboard(draft, () => page.getByRole("button", { name: /people in #help/ }).tap(), "end")
await closeKeyboard(filter, () => swipe(164, { x: 40, steps: 5 }), "chat")
check(await draft.inputValue() === "Keep this draft", "keyboard dismissal keeps the draft")

const keyboard = (shown) =>
  page.evaluate((visible) => {
    if (visible === null) delete visualViewport.height
    else Object.defineProperty(visualViewport, "height", { configurable: true, value: visible })
    visualViewport.dispatchEvent(new Event("resize"))
  }, shown ? height - 336 : null)
const reading = () =>
  page.evaluate(() => {
    const box = document.querySelector(".scroller")
    const top = box.getBoundingClientRect().top
    const row = [...box.querySelectorAll(".row[data-row]")].find((item) => item.getBoundingClientRect().bottom > top)
    return {
      title: document.querySelector(".stage-title h1")?.textContent ?? null,
      draft: document.querySelector(".composer textarea").value,
      row: row?.dataset.row ?? null,
      top: row ? Math.round(row.getBoundingClientRect().top - top) : null,
    }
  })
async function returnWithoutFrames(back, closing) {
  await page.evaluate((closing) => {
    window.returned = new Promise((done) => {
      const track = document.querySelector(".pane-track")
      const dim = document.querySelector(".panes-scrim")
      const request = window.requestAnimationFrame
      const cancel = window.cancelAnimationFrame
      const held = new Map()
      let touched = null
      let moved = null
      let rested = null
      let focused = null
      const observer = new MutationObserver(() => {
        moved ??= performance.now()
        if (track.style.transform === "" && Number(track.style.getPropertyValue("--pane-offset")) === 0) rested ??= performance.now()
      })
      dim.addEventListener("click", () => { focused = document.activeElement === dim }, { once: true })
      addEventListener("touchstart", (event) => {
        touched = event.timeStamp
        observer.observe(track, { attributeFilter: ["style"] })
        window.requestAnimationFrame = (tick) => {
          const id = -1 - held.size
          held.set(id, tick)
          return id
        }
        window.cancelAnimationFrame = (id) => {
          if (held.has(id)) held.set(id, null)
          else cancel(id)
        }
        if (closing) {
          setTimeout(() => {
            delete visualViewport.height
            visualViewport.dispatchEvent(new Event("resize"))
          }, 120)
        }
        setTimeout(() => {
          window.requestAnimationFrame = request
          window.cancelAnimationFrame = cancel
          observer.disconnect()
          for (const tick of held.values()) if (tick !== null) request(tick)
          done({
            first: moved === null ? null : Math.round(moved - touched),
            took: rested === null ? null : Math.round(rested - touched),
            frames: held.size,
            focused,
            shown: document.querySelector(".panes").dataset.shown,
          })
        }, 400)
      }, { capture: true, once: true, passive: true })
    })
  }, closing)
  await back()
  const result = await page.evaluate(() => window.returned)
  await shownAs("chat")
  if (!closing) await keyboard(false)
  return { ...result, left: (await settle()).chat.left, ...(await reading()) }
}
async function leaveDraft(open, side) {
  await draft.tap()
  await keyboard(true)
  await draft.evaluate((input) => {
    window.blurPane = null
    input.addEventListener("blur", () => { window.blurPane = document.querySelector(".panes").dataset.shown }, { once: true })
  })
  await open()
  await shownAs(side)
  await page.waitForFunction(() => window.blurPane !== null, undefined, { timeout: 5000 })
}
await settle()
const kept = await reading()
await leaveDraft(() => channels.tap(), "start")
const starved = [["channels", await returnWithoutFrames(scrim(width - 30), true)]]
await leaveDraft(() => page.getByRole("button", { name: /people in #help/ }).tap(), "end")
starved.push(["people", await returnWithoutFrames(scrim(30), true)])
await page.getByRole("button", { name: /people in #help/ }).tap()
await shownAs("end")
await filter.tap()
await keyboard(true)
starved.push(["people search", await returnWithoutFrames(scrim(30), false)])
check(
  starved.every(([, at]) => at.first !== null && at.took !== null && at.first <= at.took && at.took <= 250 && at.frames > 0 && at.shown === "chat" && at.left === 0),
  "a tap on the dimmed chat rests there within a quarter second while the closing keyboard holds back every frame",
  starved.map(([name, at]) => `${name} ${at.took}ms on ${at.shown} (first motion at ${at.first}ms, ${at.frames} frames held)`).join(", "),
)
check(
  starved.every(([, at]) => at.focused === false),
  "a tap on the dimmed chat leaves focus where it was",
  starved.map(([name, at]) => `${name} ${at.focused}`).join(", "),
)
check(
  starved.every(([, at]) => at.title === kept.title && at.draft === kept.draft && at.row === kept.row && Math.abs(at.top - kept.top) <= 1),
  "returning while the keyboard closes keeps the room, the draft and the message being read in place",
  JSON.stringify([kept, ...starved.map(([, at]) => ({ title: at.title, draft: at.draft, row: at.row, top: at.top }))]),
)

const paintedTiles = async () => {
  await browser.startTracing(page, { categories: ["disabled-by-default-devtools.timeline"] })
  await channels.tap()
  await shownAs("start")
  await settle()
  await scrim(width - 30)()
  await shownAs("chat")
  await settle()
  const { traceEvents } = JSON.parse((await browser.stopTracing()).toString())
  return traceEvents.filter((event) => event.name === "RasterTask" && event.ph !== "E").length
}
const tiles = await paintedTiles()
const flattened = await page.addStyleTag({ content: ".pane-track, .panes-scrim { will-change: auto !important }" })
const repainted = await paintedTiles()
await flattened.evaluate((style) => style.remove())
check(
  repainted > 60 && tiles * 4 <= repainted,
  "sliding the channels in and out moves the painted chat and its dim instead of painting them again",
  `${tiles} tiles painted, ${repainted} once the chat and dim lose their own layers`,
)

const layout = () =>
  page.evaluate(() => {
    const panes = document.querySelector(".panes")
    const sides = [...panes.querySelectorAll("[data-pane]")].map((child) => {
      const rect = child.getBoundingClientRect()
      return `${child.getAttribute("data-pane")} ${Math.round(rect.left)}+${Math.round(rect.width)} ${getComputedStyle(child).display}`
    })
    return JSON.stringify({ left: Math.round(panes.scrollLeft), wide: panes.scrollWidth, sides })
  })
const stillUnderFinger = []
for (const [pane, button, spot] of [
  ["start", "Show networks and channels", ".pane-side[data-pane='start'] .room"],
  ["end", /people in #/, ".pane-side[data-pane='end'] button.member"],
]) {
  await shownAs("chat")
  await page.getByRole("button", { name: button }).tap()
  await shownAs(pane)
  await settle()
  await page.waitForTimeout(1_000)
  const target = await page.locator(spot).first().boundingBox()
  const before = await layout()
  await touch("touchStart", target.x + target.width / 2, target.y + target.height / 2)
  await page.waitForTimeout(100)
  const during = await layout()
  await cdp.send("Input.dispatchTouchEvent", { type: "touchCancel", touchPoints: [] })
  stillUnderFinger.push(before === during ? `${pane}: still` : `${pane}: ${before} became ${during}`)
  await settle()
  await page.keyboard.press("Escape")
}
check(
  stillUnderFinger.every((entry) => entry.endsWith(": still")),
  "a finger touching down on an open panel moves nothing, so Safari takes the first tap as a tap and not a hover",
  stillUnderFinger.join("; "),
)

await page.setViewportSize({ width: 1280, height: 800 })
await page.waitForSelector(".app[data-wide]")
const wide = await page.evaluate(() => ({ panes: document.querySelector(".panes") !== null, sidebar: document.querySelector(".sidebar")?.getBoundingClientRect().left ?? null }))
check(!wide.panes && wide.sidebar === 0, "on a wide screen the channels sit beside the chat as before, with no panes", JSON.stringify(wide))

const noise = problems.filter((problem) => !problem.includes("Service Worker registration blocked"))
check(noise.length === 0, "the console stays clean", noise.join(" | "))
await browser.close()
console.log(failures.length === 0 ? "panes check passed" : `panes check failed: ${failures.length}`)
process.exit(failures.length === 0 ? 0 : 1)
