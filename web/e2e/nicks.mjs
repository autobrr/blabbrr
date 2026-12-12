import { openPage } from "./browser.mjs"

const failures = []
const check = (ok, label, detail = "") => {
  console.log(`${ok ? "ok  " : "FAIL"} ${label}${detail === "" ? "" : ` (${detail})`}`)
  if (!ok) {
    failures.push(label)
  }
}
const shots = process.env.BLABBRR_SHOTS ?? null
const real = (problems) => problems.filter((problem) => !problem.includes("Service Worker registration blocked"))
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

const box = ".composer textarea"
const listed = (page) =>
  page.evaluate(() => ({
    options: [...document.querySelectorAll(".mentions [role='option']")].map((option) => ({
      nick: option.querySelector(".mention-nick")?.textContent,
      selected: option.getAttribute("aria-selected") === "true",
      id: option.id,
    })),
    notes: [...document.querySelectorAll(".mentions-note")].map((note) => note.textContent),
    open: document.querySelector(".mentions") !== null,
    active: document.querySelector(".composer textarea")?.getAttribute("aria-activedescendant"),
    expanded: document.querySelector(".composer textarea")?.getAttribute("aria-expanded"),
  }))
const typeIn = async (page, text) => {
  await page.fill(box, "")
  await page.locator(box).focus()
  await page.keyboard.type(text)
}
const field = (page) =>
  page.evaluate(() => ({
    value: document.querySelector(".composer textarea").value,
    caret: document.querySelector(".composer textarea").selectionStart,
    focused: document.activeElement?.matches(".composer textarea") === true,
  }))
const openRoom = async (page, name) => {
  await page.click(`.room:has-text('${name}')`)
  await page.waitForFunction((name) => document.querySelector(".stage-title h1")?.textContent === name, name)
}

const { browser, page, problems } = await openPage({ width: 1280, height: 800 })
await openRoom(page, "#lounge")
const composerHeight = await page.locator(".composer").evaluate((form) => form.getBoundingClientRect().height)
await typeIn(page, "@")
await page.locator(".mentions [role='option']").first().waitFor({ timeout: 5_000 })
let seen = await listed(page)
const heightOpen = await page.locator(".composer").evaluate((form) => form.getBoundingClientRect().height)
check(
  seen.options.length > 5 && seen.options[0].selected && seen.active === seen.options[0].id && seen.expanded === "true",
  "typing @ lists the people here with the first one chosen",
  `${seen.options.length} people`,
)
const me = await page.evaluate(
  () =>
    new Promise((resolve) => {
      const source = new EventSource("api/events")
      source.addEventListener("snapshot", (event) => {
        source.close()
        resolve(JSON.parse(event.data).networks?.[0]?.nick ?? null)
      })
      setTimeout(() => {
        source.close()
        resolve(null)
      }, 5_000)
    }),
)
check(me !== null && !seen.options.some((option) => option.nick === me), "the list leaves you out", `${me} ${JSON.stringify(seen.options.slice(0, 3))}`)
check(Math.abs(heightOpen - composerHeight) < 1, "the list floats over the chat and does not push the box", `${composerHeight} to ${heightOpen}`)

await page.keyboard.type("ze")
await until(page, async () => (await listed(page)).options[0]?.nick?.toLowerCase().startsWith("ze") === true)
seen = await listed(page)
check(
  seen.options.length > 0 && seen.options.every((option) => option.nick.toLowerCase().includes("ze")),
  "more letters narrow the list to nicks with them",
  JSON.stringify(seen.options.map((option) => option.nick)),
)
check(seen.options[0].nick.toLowerCase().startsWith("ze"), "nicks that start with the letters come first", seen.options[0].nick)
const firstMark = await page.locator(".mentions [role='option'] mark").first().textContent()
check(firstMark?.toLowerCase() === "ze", "the typed letters are marked in each nick", String(firstMark))
await shot("desktop")

const pendingBefore = await page.locator(".row[data-pending]").count()
const chosen = seen.options[0].nick
await page.keyboard.press("Enter")
let now = await field(page)
check(now.value === `${chosen}: ` && now.caret === now.value.length && now.focused, "Enter puts the nick in, without the @, addressed at the start of the line", JSON.stringify(now))
check(!(await listed(page)).open && (await page.locator(".row[data-pending]").count()) === pendingBefore, "picking closes the list and sends nothing")

await page.keyboard.type("thanks @")
await page.locator(".mentions [role='option']").first().waitFor()
const options = (await listed(page)).options
await page.keyboard.press("ArrowDown")
await page.keyboard.press("ArrowDown")
await page.keyboard.press("ArrowUp")
seen = await listed(page)
check(seen.options[1]?.selected === true && seen.active === seen.options[1]?.id, "the arrow keys move the choice", JSON.stringify(seen.options.slice(0, 3)))
await page.keyboard.press("Tab")
now = await field(page)
check(now.value === `${chosen}: thanks ${options[1].nick} ` && now.focused, "Tab puts in the chosen nick mid-line as a plain word", JSON.stringify(now))

await typeIn(page, "hey @")
await page.locator(".mentions [role='option']").first().waitFor()
await page.keyboard.press("Escape")
check(!(await listed(page)).open, "Escape closes the list")
await page.keyboard.type("z")
check(!(await listed(page)).open, "the list stays closed while you keep typing that word")
await page.keyboard.press("Backspace")
await page.keyboard.press("Backspace")
await page.keyboard.type("@")
check(await until(page, async () => (await listed(page)).open), "a new @ opens it again")

const target = (await listed(page)).options[2]
await page.locator(".mentions [role='option']").nth(2).click()
now = await field(page)
check(now.value === `hey ${target.nick} ` && now.focused, "clicking a nick puts it in and keeps the cursor in the box", JSON.stringify(now))

await typeIn(page, "@qqqzzz")
await until(page, async () => (await listed(page)).notes.length > 0)
seen = await listed(page)
check(seen.options.length === 0 && seen.notes[0] === "No one here has “qqqzzz” in their nick." && seen.expanded === "false", "letters no nick has say so", JSON.stringify(seen.notes))

await typeIn(page, "ze")
await page.keyboard.press("Tab")
await page.keyboard.type("hello")
now = await field(page)
check(now.value === "zeph: hello", "Tab completion keeps every letter typed right after it", JSON.stringify(now))

await typeIn(page, "mail me@home.test")
check(!(await listed(page)).open, "an @ inside a word opens nothing")
await page.fill(box, "")

await openRoom(page, "#help")
await typeIn(page, "@")
await page.locator(".mentions [role='option']").first().waitFor({ timeout: 8_000 })
await until(page, async () => (await listed(page)).notes.some((note) => / more nicks match/.test(note)), 8_000)
seen = await listed(page)
const scroller = await page.locator(".mentions-list").evaluate((list) => ({ height: list.getBoundingClientRect().height, scrolls: list.scrollHeight > list.clientHeight }))
check(
  seen.options.length === 50 && /^\d+ more nicks match\. Type more letters to narrow it down\.$/.test(seen.notes.at(-1) ?? "") && scroller.scrolls && scroller.height <= 290,
  "a crowd shows a short scrolling list and says how many more match",
  JSON.stringify({ shown: seen.options.length, note: seen.notes.at(-1), ...scroller }),
)
for (let step = 0; step < 12; step++) {
  await page.keyboard.press("ArrowDown")
}
const inView = await page.evaluate(() => {
  const list = document.querySelector(".mentions-list").getBoundingClientRect()
  const chosen = document.querySelector(".mentions [aria-selected='true']").getBoundingClientRect()
  return chosen.top >= list.top - 1 && chosen.bottom <= list.bottom + 1
})
check(inView, "the chosen nick stays in view while the arrows walk down the list")
await page.keyboard.type("otter")
await until(page, async () => (await listed(page)).options.every((option) => option.nick.includes("otter")))
seen = await listed(page)
check(seen.options.length > 0 && seen.options.length < 50 && seen.options.every((option) => option.nick.includes("otter")), "typing narrows the crowd", `${seen.options.length} left`)
await shot("crowd")
await page.fill(box, "")
check(real(problems).length === 0, "the desktop page logs no errors or warnings", real(problems).join(" | "))
await browser.close()

const phone = await openPage({ width: 390, height: 844 }, { hasTouch: true, isMobile: true })
await phone.page.click("[aria-label='Show networks and channels']")
await phone.page.click(".room:has-text('#lounge')")
await phone.page.waitForFunction(() => document.querySelector(".panes")?.dataset.shown === "chat")
await phone.page.locator(box).tap()
await phone.page.keyboard.type("so @")
await phone.page.locator(".mentions [role='option']").first().waitFor({ timeout: 5_000 })
await phone.page.waitForFunction(() => document.querySelector(".mentions")?.getAnimations().length === 0, null, { timeout: 3_000 })
const fits = await phone.page.locator(".mentions").evaluate((menu) => {
  const list = menu.getBoundingClientRect()
  const heights = Array.from(menu.querySelectorAll("[role='option']"), (row) => row.getBoundingClientRect().height)
  return { left: list.left, right: list.right, width: innerWidth, heights }
})
check(
  fits.left >= 0 && fits.right <= fits.width && fits.heights.length > 0 && fits.heights.every((height) => height >= 44),
  "on a phone the list fits the screen with rows big enough to tap",
  JSON.stringify(fits),
)
const tapped = (await listed(phone.page)).options[1]
await phone.page.locator(".mentions [role='option']").nth(1).tap()
const after = await field(phone.page)
check(after.value === `so ${tapped.nick} ` && after.focused, "a tap puts the nick in and the keyboard stays up", JSON.stringify(after))
if (shots !== null) {
  await phone.page.keyboard.type("@")
  await phone.page.locator(".mentions [role='option']").first().waitFor()
  await phone.page.waitForTimeout(300)
  await phone.page.screenshot({ path: `${shots}/nicks-phone.png` })
}
await phone.page.fill(box, "")
check(real(phone.problems).length === 0, "the phone page logs no errors or warnings", real(phone.problems).join(" | "))
await phone.browser.close()

async function shot(name) {
  if (shots !== null) {
    await page.waitForTimeout(200)
    await page.screenshot({ path: `${shots}/nicks-${name}.png` })
  }
}

if (failures.length > 0) {
  console.log(`${failures.length} nick checks failed`)
  process.exit(1)
}
console.log("nicks check passed")
