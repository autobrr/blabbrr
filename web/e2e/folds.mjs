import { openPage } from "./browser.mjs"
import { visitLounge } from "./visitor.mjs"

const shots = process.argv[2] ?? null
const failures = []
const check = (ok, label, detail = "") => {
  console.log(`${ok ? "ok  " : "FAIL"} ${label}${detail === "" ? "" : ` (${detail})`}`)
  if (!ok) {
    failures.push(label)
  }
}

const { browser, context, page, problems } = await openPage()

let guest
if (process.env.BLABBRR__SIM) {
  await page.click(".room:has-text('#lounge')")
  guest = await visitLounge(page, "foldsGuest")
}
await page.click(".room:has-text('#help')")
await page.waitForFunction(() => document.querySelector(".stage-title h1")?.textContent === "#help")
const section = page.locator(".sidebar .network").first()
const name = (await section.locator(".network-name").textContent()) ?? ""
const fold = section.getByRole("button", { name: `${name} channels` })
const rooms = () => section.locator(".room").evaluateAll((found) => found.map((room) => room.querySelector(".room-name")?.textContent ?? ""))
const before = await rooms()

check((await fold.getAttribute("aria-expanded")) === "true", "each network has a button that says whether its channels are shown")
const layout = await section.locator(".network-row").evaluate((row) => {
  const button = row.querySelector(".network-fold")
  const left = (element) => Math.round(element.getBoundingClientRect().left)
  return {
    first: row.firstElementChild === button,
    foldRight: Math.round(button.getBoundingClientRect().right),
    nameLeft: left(row.querySelector(".network-mark") ?? row.querySelector(".network-name")),
    opacity: getComputedStyle(button).opacity,
    rooms: [...row.closest(".network").querySelectorAll(".room .room-name")].map(left),
  }
})
check(layout.first && layout.foldRight <= layout.nameLeft && layout.opacity === "1", "the fold button comes first, left of the network name, and is always in sight", JSON.stringify(layout))
check(layout.rooms.length > 0 && layout.rooms.every((left) => left === layout.nameLeft), "channel names line up with the network’s mark", JSON.stringify(layout))

const shownRooms = ".network-rooms .tuck-row:not([data-tucked]) .room"
const settled = () => section.evaluate((part) => Promise.all(part.getAnimations({ subtree: true }).map((animation) => animation.finished)))
if (guest) {
  guest.send("PRIVMSG #lounge :a line to keep in view")
  guest.close()
  await section.locator(".room:has-text('#lounge') .badge").waitFor()
} else {
  await section.locator(".network-rooms .room:not([aria-current]):not([data-muted]) .badge").first().waitFor()
}
const count = await section.locator(".network-rooms .room .badge").evaluateAll(nodes => nodes.reduce((sum, node) => sum + Number(node.textContent), 0))
await fold.click()
await settled()
check((await fold.getAttribute("aria-expanded")) === "false", "pressing it hides the network's channels")
check(await section.locator(shownRooms).count() === 0, "folding hides the entire list, including active and unread channels")
const folded = await section.locator(".network-head .badge").textContent()
check(folded === String(count) && count > 0, "the network shows the total unread count for the hidden channels", folded)
check(await page.locator(".stage-title h1").textContent() === "#help", "folding leaves the open chat alone")
if (shots !== null) {
  await page.screenshot({ path: `${shots}/folds-desktop.png` })
}

const other = await context.newPage()
await other.goto(page.url())
await other.waitForSelector(".sidebar .network")
const otherFold = other
  .locator(".sidebar .network")
  .first()
  .getByRole("button", { name: `${name} channels` })
check((await otherFold.getAttribute("aria-expanded")) === "false", "a new window opens with the network still folded")
await fold.click()
const followed = await other
  .waitForFunction((label) => document.querySelector(`[aria-label='${label}']`)?.getAttribute("aria-expanded") === "true", `${name} channels`, { timeout: 5_000 })
  .then(
    () => true,
    () => false,
  )
check(followed, "another open window unfolds the network with you")
await other.close()

const after = await rooms()
check(JSON.stringify(after) === JSON.stringify(before), "unfolding brings back every channel in the same order", JSON.stringify({ before, after }))
await settled()
const clipped = await section.locator(".network-rooms").evaluate((content) => [...content.querySelectorAll(".tuck")].reduce((hidden, row) => hidden + row.scrollHeight - row.clientHeight, 0))
check(clipped === 0, "the unfolded list is not cut off when the slide ends", `${clipped}px hidden`)

const blink = await section.evaluate(async (part) => {
  const rows = [...part.querySelectorAll(".network-rooms .tuck-row")]
  part.querySelector(".network-fold").click()
  await new Promise(resolve => requestAnimationFrame(resolve))
  const transitions = rows.flatMap(row => row.getAnimations())
  const longest = Math.max(0, ...transitions.map(t => t.effect.getComputedTiming().endTime))
  await Promise.all(transitions.map(t => t.finished))
  return { longest, heights: rows.map(row => row.getBoundingClientRect().height) }
})
check(blink.heights.length > 0 && blink.longest <= 400 && blink.heights.every(height => height === 0),
  "folding finishes within 400ms and leaves no gaps", JSON.stringify(blink))
await fold.click()
await settled()

await page.mouse.move(900, 400)
await section.locator(".network-head").focus()
await page.keyboard.press("Shift+Tab")
const reached = await fold.evaluate((button) => button === document.activeElement)
check(reached, "the fold button comes just before its network in the Tab order")
await page.keyboard.press("Enter")
check((await fold.getAttribute("aria-expanded")) === "false", "Enter folds the network from the keyboard")
await page.reload()
await page.waitForSelector(".sidebar .network")
check((await fold.getAttribute("aria-expanded")) === "false", "a folded network is still folded after a reload")
await fold.click()
const heading = page.locator('[data-group="following"] .list-label')
await heading.click()
check(!await section.isVisible() && await heading.locator(".badge").textContent() === folded, "the Networks heading carries the unread total when closed")
await page.reload()
await heading.waitFor()
check(await heading.getAttribute("aria-expanded") === "false", "the Networks section stays closed on reload")
await heading.click()
check(await section.isVisible() && await fold.getAttribute("aria-expanded") === "true", "opening Networks preserves each network's own fold state")
await browser.close()

const phone = await openPage({ width: 390, height: 844 }, { hasTouch: true, isMobile: true })
await phone.page.click("[aria-label='Show networks and channels']")
const phoneSection = phone.page.locator(".sidebar .network").first()
const phoneFold = phoneSection.getByRole("button", { name: `${name} channels` })
const target = await phoneFold.boundingBox()
check(target !== null && target.width >= 44 && target.height >= 44, "on a touch screen the fold button is at least 44 pixels", `${target?.width}x${target?.height}`)
const menu = await phoneSection.locator(".network-menu").boundingBox()
check(menu && menu.width >= 44 && menu.height >= 44, "the only network menu has a 44 pixel touch target", JSON.stringify(menu))
const rowHeight = await phoneSection.locator(".network-row").evaluate(row => ({
  row: row.getBoundingClientRect().height,
  content: Math.max(2 * parseFloat(getComputedStyle(document.documentElement).fontSize), row.querySelector(".network-head").getBoundingClientRect().height),
}))
check(rowHeight.row === rowHeight.content, "the bigger touch targets do not make the network row taller", JSON.stringify(rowHeight))
check((await phoneFold.evaluate((button) => getComputedStyle(button).opacity)) === "1", "on a touch screen the fold button is always in sight")
await phoneFold.tap()
check((await phoneFold.getAttribute("aria-expanded")) === "false", "a tap folds the network on a phone")
await phoneFold.hover()
const tapped = await phoneFold.evaluate((button) => {
  for (const animation of button.getAnimations()) {
    animation.finish()
  }
  return { hovered: button.matches(":hover"), background: getComputedStyle(button).backgroundColor }
})
check(
  tapped.hovered && (/(?:, 0|\/ 0)\)$/.test(tapped.background) || tapped.background === "transparent"),
  "on a touch screen the fold button shows no hover highlight, which would stick after a tap",
  JSON.stringify(tapped),
)
const phoneLines = await phoneSection.evaluate((part) =>
  [part.querySelector(".network-mark") ?? part.querySelector(".network-name"), ...part.querySelectorAll(".room .room-name")].map((element) => Math.round(element.getBoundingClientRect().left)),
)
check(phoneLines.length > 1 && phoneLines.every((left) => left === phoneLines[0]), "on a phone too, channel names line up with the network name", JSON.stringify(phoneLines))
if (shots !== null) {
  await phone.page.waitForTimeout(300)
  await phone.page.screenshot({ path: `${shots}/folds-phone.png` })
}
await phoneFold.tap()
await phone.browser.close()

const noise = [...problems, ...phone.problems].filter((problem) => !problem.includes("Service Worker registration blocked"))
check(noise.length === 0, "no errors in the console", noise.join(" | "))

if (failures.length > 0) {
  process.exitCode = 1
} else {
  console.log("folds check passed")
}
