import { openPage } from "./browser.mjs"

const shots = process.argv[2] ?? null
const failures = []
const check = (ok, label, detail = "") => {
  console.log(`${ok ? "ok  " : "FAIL"} ${label}${detail === "" ? "" : ` (${detail})`}`)
  if (!ok) {
    failures.push(label)
  }
}

const { browser, page, problems } = await openPage({ width: 1280, height: 800 })
await page.click(".room:has-text('#lounge')")
await page.waitForFunction(() => document.querySelector(".stage-title h1")?.textContent === "#lounge")
const panel = page.locator("[data-panel='search']")
const place = () => panel.locator(".search-place[data-state='on']").textContent()
const settle = () => page.waitForFunction(() => document.querySelector(".search-scope")?.hasAttribute("data-busy") === false)
const focused = () => page.evaluate(() => document.activeElement?.classList.contains("search-input") === true)
const mentionCount = await page.evaluate(async () => (await (await fetch("/api/search?q=is%3Amention&limit=40")).json()).hits.length)

await page.keyboard.press("Control+f")
await panel.waitFor()
check((await place()) === "Everywhere", "search starts on every channel and chat", await place())
check(
  (await panel.locator(".search-place").allTextContents()).join(" | ") === "lounge | Everywhere | Mentions",
  "the places read the channel, everywhere and mentions",
  (await panel.locator(".search-place").allTextContents()).join(" | "),
)
const tips = await panel.locator(".search-filter code").allTextContents()
check(tips.length === 7 && tips.includes("is:bookmark"), "the filters include bookmarked messages before typing", tips.join(", "))

await page.keyboard.press("Tab")
check((await place()).startsWith("Mentions") && (await focused()), "Tab moves to mentions and the cursor stays in the box", await place())
await settle()
if (mentionCount > 0) {
  await panel.locator(".hit").first().waitFor({ timeout: 5000 })
  check((await panel.locator(".hit").count()) === mentionCount, "mentions show without a word typed", `${await panel.locator(".hit").count()} of ${mentionCount}`)
} else {
  await panel.locator(".search-message").waitFor({ timeout: 5000 })
  check((await panel.locator(".search-message").textContent()).includes("No one has mentioned you yet"), "with no mention yet, mentions say so", await panel.locator(".search-message").textContent())
}
await page.keyboard.press("Tab")
check((await place()) === "lounge", "Tab again wraps round to this channel", await place())
await page.keyboard.press("Shift+Tab")
await page.keyboard.press("Shift+Tab")
check((await place()) === "Everywhere" && (await focused()), "Shift Tab walks back, and the cursor stays in the box", await place())

await page.keyboard.type("hardlinks")
await panel.locator(".hit").first().waitFor({ timeout: 5000 })
await settle()
const look = await page.evaluate(() => {
  const selected = document.querySelector(".hit[aria-selected='true']")
  const other = document.querySelector(".hit[aria-selected='false']")
  const mark = selected.querySelector("mark")
  const style = getComputedStyle(selected)
  return {
    shadow: style.boxShadow,
    border: style.borderInlineStartWidth,
    selected: style.backgroundColor,
    other: other === null ? null : getComputedStyle(other).backgroundColor,
    places: document.querySelectorAll(".hit .hit-place").length,
    hits: document.querySelectorAll(".hit").length,
    days: [...document.querySelectorAll(".hit-day")].map((day) => day.getAttribute("aria-label")),
    labels: [...document.querySelectorAll(".hit-day-label")].map((label) => label.textContent),
    mark: mark === null ? null : getComputedStyle(mark).backgroundColor,
    clamp: getComputedStyle(selected.querySelector(".hit-text")).webkitLineClamp,
  }
})
check(look.shadow === "none" && look.border === "0px", "the chosen result has no stripe down its side", `${look.shadow} ${look.border}`)
check(look.selected !== look.other && look.selected !== "rgba(0, 0, 0, 0)", "the chosen result is a soft wash", `${look.selected} against ${look.other}`)
check(look.places === look.hits, "every result everywhere names its channel", `${look.places} of ${look.hits}`)
check(look.days.length > 0 && look.days.join() === look.labels.join(), "results fall under a heading for each day", look.labels.join(" | "))
check(look.mark !== null && look.mark !== "rgba(0, 0, 0, 0)", "the matched word is tinted", look.mark ?? "no mark")
check(look.clamp === "3", "a long line stops after three lines", look.clamp)
if (shots !== null) {
  await panel.screenshot({ path: `${shots}/search-everywhere.png` })
}

const steps = Math.min(look.hits - 1, 14)
for (let step = 0; step < steps; step++) {
  await page.keyboard.press("ArrowDown")
}
const moved = await page.evaluate(() => {
  const list = document.querySelector(".search-results").getBoundingClientRect()
  const row = document.querySelector(".hit[aria-selected='true']")
  const box = row.getBoundingClientRect()
  const label = row.closest(".hit-day").querySelector(".hit-day-label").getBoundingClientRect()
  return { index: Number(row.dataset.index), below: Math.round(box.top - label.bottom), inside: box.top >= list.top && box.bottom <= list.bottom + 1 }
})
check(moved.index === steps && moved.inside && moved.below >= 0, "the arrow keys walk the results and keep the chosen one in view, clear of the day heading", JSON.stringify(moved))

const searched = async (q) => (await (await page.request.get(new URL(`api/search?q=${encodeURIComponent(q)}&limit=200`, page.url()).href)).json()).hits.map((hit) => hit.text)
const loose = await searched("pool")
const whole = await searched('"pool"')
const standsAlone = (text) => /(^|[^\p{L}\p{N}_])pool($|[^\p{L}\p{N}_])/iu.test(text)
check(
  loose.some((text) => !standsAlone(text)) && whole.length > 0 && whole.every(standsAlone),
  "a quoted word finds it only as a whole word, while the bare word also finds longer words",
  `${loose.length} loose, ${whole.length} whole`,
)
await panel.locator("input.search-input").fill('"pool"')
await settle()
await panel.locator(".hit mark").first().waitFor({ timeout: 5000 })
const marks = await panel
  .locator(".hit mark")
  .evaluateAll((found) => found.map((mark) => ({ text: mark.textContent, next: mark.nextSibling?.textContent?.[0] ?? "", before: mark.previousSibling?.textContent?.at(-1) ?? "" })))
check(
  marks.length > 0 && marks.every((mark) => mark.text.toLowerCase() === "pool" && !/[\p{L}\p{N}_]/u.test(mark.next) && !/[\p{L}\p{N}_]/u.test(mark.before)),
  "the results mark a quoted word only where it stands alone",
  JSON.stringify(marks.slice(0, 4)),
)
await panel.locator("input.search-input").fill("hardlinks")
await settle()

await page.keyboard.press("Shift+Tab")
await settle()
const inHere = await panel.locator(".hit .hit-place").count()
check((await place()) === "lounge" && inHere === 0, "in this channel the results leave the channel name out", `${inHere} names`)
await page.keyboard.press("Escape")
await panel.waitFor({ state: "detached" })
await page.keyboard.press("Control+f")
await panel.waitFor()
check((await place()) === "lounge", "search opens where it was last time")
await page.keyboard.press("Escape")
await panel.waitFor({ state: "detached" })

const mentions = page.getByRole("button", { name: "Show mentions of you" })
await mentions.focus()
await mentions.evaluate((button) => {
  button.addEventListener("blur", () => {
    button.dataset.hiddenAtBlur = String(button.closest('[aria-hidden="true"]') !== null)
  }, { once: true })
})
await mentions.click()
await panel.waitFor()
check((await place()).startsWith("Mentions") && (await focused()), "the mentions button opens the same search on mentions", await place())
await page.keyboard.press("Escape")
await panel.waitFor({ state: "detached" })
check(await mentions.getAttribute("data-hidden-at-blur") === "false", "Mentions releases focus before its header is hidden")
await mentions.and(page.locator(":focus")).waitFor({ timeout: 2500 })
await page.keyboard.press("Control+f")
await panel.waitFor()
check((await place()) === "lounge", "a look at mentions does not change where search opens")
check((await panel.locator(".search-keys kbd").count()) === 5, "the keys are listed at the foot")
const field = panel.getByRole("searchbox")
const older = panel.getByRole("button", { name: "Search older messages" })
for (const key of ["Enter", "ArrowDown"]) {
  const pending = `pending-${key}`
  const replacement = `replacement-${key}`
  const requests = []
  const pattern = `**/api/search?q=${pending}&*`
  await page.route(pattern, async (route) => {
    const before = new URL(route.request().url()).searchParams.get("before")
    requests.push(before)
    if (before === "2") await field.fill(replacement)
    const next = before === null ? 2 : before === "2" ? 1 : undefined
    await route.fulfill({ json: { query: { terms: [pending] }, hits: [], empty: false, next } })
  })
  await field.fill(pending)
  await older.waitFor()
  const allowed = await field.evaluate((input, key) =>
    input.dispatchEvent(new KeyboardEvent("keydown", { key, bubbles: true, cancelable: true, isComposing: true })), key)
  check(allowed, `${key} stays with the input method while composing`)
  const replaced = page.waitForRequest(`**/api/search?q=${replacement}&*`)
  if (allowed) await field.press(key)
  await replaced
  await settle()
  check(requests.length === 2 && requests[1] === "2", `edits stop paging immediately after ${key}`, JSON.stringify(requests))
  await page.unroute(pattern)
}
await page.keyboard.press("Escape")

const phone = await openPage({ width: 390, height: 844 }, { hasTouch: true, isMobile: true })
await phone.page.locator(".stage-head").getByRole("button", { name: "Search history", exact: true }).tap()
const small = phone.page.locator("[data-panel='search']")
await small.waitFor()
check((await small.locator(".search-switch kbd").count()) === 0 && (await small.locator(".search-keys").count()) === 0, "a phone shows no keyboard hints")
const fits = await phone.page.evaluate(() => {
  const places = document.querySelector(".search-places").getBoundingClientRect()
  return places.right <= window.innerWidth
})
check(fits, "the places fit across a phone")
if (shots !== null) {
  await small.screenshot({ path: `${shots}/search-phone.png` })
}
const quiet = (list) => list.filter((problem) => !problem.includes("Service Worker registration blocked"))
check(quiet(phone.problems).length === 0, "the phone console stays clean", quiet(phone.problems).join(" | "))
await phone.browser.close()

check(quiet(problems).length === 0, "the console stays clean", quiet(problems).join(" | "))
await browser.close()
if (failures.length > 0) {
  console.log(`${failures.length} failed`)
  process.exit(1)
}
console.log("search check passed")
