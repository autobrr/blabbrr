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
if (process.env.BLABBRR_SIM) {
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
const keptRooms = () =>
  section
    .locator(shownRooms)
    .evaluateAll((found) =>
      found.map((room) => ({
        name: room.querySelector(".room-name")?.textContent ?? "",
        here: room.getAttribute("aria-current") === "page",
        counted: room.querySelector(".badge") !== null,
        muted: room.dataset.muted !== undefined,
      })),
    )
const followsRule = (kept) => kept.some((room) => room.here) && kept.every((room) => !room.muted && (room.here || room.counted))
if (guest) {
  guest.send("PRIVMSG #lounge :a line to keep in view")
  guest.close()
  await section.locator(".room:has-text('#lounge') .badge").waitFor()
} else {
  await section.locator(".network-rooms .room:not([aria-current]):not([data-muted]) .badge").first().waitFor()
}
let matched = false
let seen = ""
let kept = []
for (let tries = 0; tries < 6 && !matched; tries++) {
  if ((await fold.getAttribute("aria-expanded")) === "false") {
    await fold.click()
    await settled()
  }
  const want = await section
    .locator(".network-rooms .room")
    .evaluateAll((found) =>
      found
        .filter((room) => room.getAttribute("aria-current") === "page" || (room.dataset.muted === undefined && room.querySelector(".badge") !== null))
        .map((room) => room.querySelector(".room-name")?.textContent ?? ""),
    )
  await fold.click()
  await settled()
  kept = await keptRooms()
  matched = JSON.stringify(kept.map((room) => room.name)) === JSON.stringify(want)
  seen = `kept ${JSON.stringify(kept.map((room) => room.name))}, open list had ${JSON.stringify(want)}`
}
check((await fold.getAttribute("aria-expanded")) === "false", "pressing it hides the network's channels")
check(matched && kept.length >= 2, "a folded network keeps the channel you are in and every unread channel that is not muted in sight, in list order", seen)
check(followsRule(kept), "each channel kept under a folded network is the one you are in or shows its own count, and none is muted", JSON.stringify(kept))
check((await section.locator(".network-head .badge").count()) === 0, "a folded network shows no total, since its channels show their own")

const left = kept.find((room) => room.here)?.name ?? ""
const opened = kept.find((room) => !room.here)?.name ?? ""
await section.locator(shownRooms).filter({ hasText: opened }).click()
await page.waitForFunction((name) => document.querySelector(".stage-title h1")?.textContent === name, opened)
const afterRead = await keptRooms()
const leftRoom = afterRead.find((room) => room.name === left)
check(
  afterRead.some((room) => room.name === opened && room.here) && followsRule(afterRead) && (leftRoom === undefined || leftRoom.counted),
  "opening an unread channel keeps it in sight while you read it, and the channel you left drops out once it has nothing unread",
  `${left} to ${opened}: ${JSON.stringify(afterRead)}`,
)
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
  const rooms = () => [...part.querySelectorAll(".network-rooms .room")]
  const named = (room) => room.querySelector(".room-name")?.textContent ?? ""
  const staying = rooms().filter((room) => room.getAttribute("aria-current") === "page" || (room.dataset.muted === undefined && room.querySelector(".badge") !== null))
  const going = rooms().filter((room) => !staying.includes(room))
  const full = new Map(staying.map((room) => [room, room.closest(".tuck")?.getBoundingClientRect().height ?? 0]))
  const dips = []
  part.querySelector(".network-fold").click()
  const begun = performance.now()
  const rows = going.map((room) => room.closest(".tuck-row"))
  let moving
  let longest = 0
  do {
    await new Promise((done) => requestAnimationFrame(done))
    for (const room of staying) {
      const row = room.closest(".tuck-row")
      const height = room.closest(".tuck")?.getBoundingClientRect().height ?? 0
      const opacity = row === null ? 0 : Number(getComputedStyle(row).opacity)
      if (!room.isConnected || opacity < 1 || height < full.get(room) - 0.5 || getComputedStyle(row).visibility !== "visible") {
        dips.push(`${named(room)} at ${Math.round(performance.now() - begun)}ms: opacity ${opacity}, ${Math.round(height)}px`)
      }
    }
    const transitions = rows.flatMap((row) => row.getAnimations())
    moving = transitions.length > 0
    for (const transition of transitions) {
      longest = Math.max(longest, transition.effect.getComputedTiming().endTime)
    }
  } while (performance.now() - begun < (moving ? 2000 : 400))
  const heights = going.map((room) => room.closest(".tuck")?.getBoundingClientRect().height)
  const gone = !moving && longest <= 400 && heights.every((height) => height === 0)
  return { staying: staying.map(named), going: going.map(named), dips: dips.slice(0, 4), gone, heights, moving, longest }
})
check(
  blink.staying.length > 0 && blink.going.length > 0 && blink.dips.length === 0 && blink.gone,
  "folding a network tucks away only the read channels, and the ones that stay never leave the screen, not even for a frame",
  JSON.stringify(blink),
)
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
await browser.close()

const phone = await openPage({ width: 390, height: 844 }, { hasTouch: true, isMobile: true })
await phone.page.click("[aria-label='Show networks and channels']")
const phoneSection = phone.page.locator(".sidebar .network").first()
const phoneFold = phoneSection.getByRole("button", { name: `${name} channels` })
const target = await phoneFold.boundingBox()
check(target !== null && target.width >= 44 && target.height >= 44, "on a touch screen the fold button is at least 44 pixels", `${target?.width}x${target?.height}`)
const rowHeight = await phoneSection
  .locator(".network-row")
  .evaluate((row) => ({ row: row.getBoundingClientRect().height, tallest: Math.max(...[".network-head", ".network-menu"].map((part) => row.querySelector(part).getBoundingClientRect().height)) }))
check(rowHeight.row === rowHeight.tallest, "the bigger touch target does not make the network row taller", JSON.stringify(rowHeight))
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
