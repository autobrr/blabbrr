import { openPage } from "./browser.mjs"

const shots = process.argv[2] ?? null
const failures = []
const check = (ok, label, detail = "") => {
  console.log(`${ok ? "ok  " : "FAIL"} ${label}${detail === "" ? "" : ` (${detail})`}`)
  if (!ok) {
    failures.push(label)
  }
}

const { browser, context, page, problems } = await openPage({ width: 1440, height: 900 })
const layout = () =>
  page.evaluate(() => {
    const width = (selector) => Math.round(document.querySelector(selector)?.getBoundingClientRect().width ?? 0)
    const headBottom = (selector) => Math.round(document.querySelector(selector)?.getBoundingClientRect().bottom ?? -1)
    return {
      channels: document.querySelector(".app > .sidebar") !== null,
      people: document.querySelector(".app > .people-dock") !== null,
      chat: width(".stage"),
      heads: [headBottom(".stage-head"), headBottom(".people-dock .sheet-head")],
      focus: document.activeElement?.getAttribute("aria-label") ?? document.activeElement?.tagName ?? null,
    }
  })
await page.click(".room:has-text('#help')")
await page.waitForFunction(() => document.querySelector(".stage-title h1")?.textContent === "#help")
await page.waitForSelector(".people-dock .member")

let now = await layout()
check(now.channels && now.people && now.chat >= 576, "on a wide screen the channels and the people sit beside the chat from the start", JSON.stringify(now))
check(now.heads[0] === now.heads[1], "the people list's header lines up with the chat's header", JSON.stringify(now.heads))
if (shots !== null) {
  await page.screenshot({ path: `${shots}/docks-both.png` })
}

const wider = now.chat
await page.getByRole("button", { name: "Hide the channel list" }).click()
now = await layout()
check(!now.channels && now.people && now.chat > wider, "the button left of the channel name hides the channel list and the chat takes the room", JSON.stringify(now))
check((await page.getByRole("button", { name: "Show the channel list" }).count()) === 1, "the same button then offers to show the list again")

await page.getByRole("button", { name: "Hide the people list" }).last().click()
await page.waitForFunction(() => document.querySelector(".app > .people-dock") === null)
await page.waitForFunction(() => document.activeElement?.getAttribute("aria-label")?.startsWith("Show the ") === true, null, { timeout: 2_000 }).catch(() => {})
now = await layout()
check(!now.people && now.focus?.startsWith("Show the ") === true, "the close button on the people list hides it and puts focus on the people button", JSON.stringify(now))

const other = await context.newPage()
await other.goto(page.url())
await other.waitForSelector(".stage-head")
const elsewhere = await other.evaluate(() => ({ channels: document.querySelector(".app > .sidebar") !== null, people: document.querySelector(".app > .people-dock") !== null }))
check(!elsewhere.channels && !elsewhere.people, "a new window on this device opens with both lists still hidden", JSON.stringify(elsewhere))
await page.getByRole("button", { name: "Show the channel list" }).click()
const followed = await other.waitForFunction(() => document.querySelector(".app > .sidebar") !== null, null, { timeout: 5_000 }).then(() => true, () => false)
check(followed, "another open window shows the channel list again with you")
await other.close()

await page.locator(".head-people").click()
await page.waitForSelector(".app > .people-dock")
check((await page.locator(".head-people").getAttribute("aria-label")) === "Hide the people list", "the people button brings the list back, and then offers to hide it")

await page.setViewportSize({ width: 1000, height: 800 })
await page.waitForFunction(() => document.querySelector(".app > .people-dock") === null)
now = await layout()
check(now.channels && !now.people && now.chat >= 576, "on a narrower window the people list steps aside so the chat stays wide enough to read", JSON.stringify(now))
await page.locator(".head-people").click()
const peek = page.locator("[data-panel='members'][data-state='open']")
await peek.waitFor()
check((await page.locator(".app > .people-dock").count()) === 0, "there the people button lays the list over the chat instead")
await page.keyboard.press("Escape")
await peek.waitFor({ state: "detached" })
await page.getByRole("button", { name: "Hide the channel list" }).click()
await page.waitForSelector(".app > .people-dock")
now = await layout()
check(!now.channels && now.people && now.chat >= 576, "with the channel list hidden, the people list fits beside the chat again", JSON.stringify(now))

const byName = async (words, option, done) => {
  await page.keyboard.press("Control+k")
  await page.keyboard.type(words)
  await page.getByRole("option", { name: option }).click()
  await page.getByRole("dialog").waitFor({ state: "detached" })
  return page.waitForFunction(done, null, { timeout: 5_000 }).then(() => true, () => false)
}
const hidPeople = await byName("people list", "Hide the people list", () => document.querySelector(".app > .people-dock") === null)
const showedChannels = await byName("channel list", "Show the channel list", () => document.querySelector(".app > .sidebar") !== null)
check(hidPeople && showedChannels, "Jump to hides the people list and shows the channel list by name", JSON.stringify({ hidPeople, showedChannels }))

await page.reload()
await page.waitForSelector(".stage-head")
now = await layout()
check(now.channels && !now.people, "the choices are still there after a reload", JSON.stringify(now))

const noise = problems.filter((problem) => !problem.includes("Service Worker registration blocked"))
check(noise.length === 0, "no errors in the console", noise.join(" | "))
await browser.close()

const phone = await openPage({ width: 390, height: 844 }, { hasTouch: true, isMobile: true })
const handset = await phone.page.evaluate(() => ({ panes: document.querySelector(".panes") !== null, dock: document.querySelector(".people-dock") !== null, toggle: document.querySelector("[aria-label='Hide the channel list'], [aria-label='Show the channel list']") !== null }))
check(handset.panes && !handset.dock && !handset.toggle, "a phone keeps its swipe panes and gets neither column nor toggle", JSON.stringify(handset))
await phone.browser.close()

if (failures.length > 0) {
  process.exitCode = 1
} else {
  console.log("docks check passed")
}
