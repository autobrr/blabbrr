import { controlsFor } from "../src/core/presentation/controls.ts"
import { defaultPreferences } from "../src/protocol/wire.ts"
import { dismissPanel, openPage, openSettings, savePreference } from "./browser.mjs"

const shots = process.argv[2] ?? null
const failures = []
const check = (ok, label, detail = "") => {
  console.log(`${ok ? "ok  " : "FAIL"} ${label}${detail === "" ? "" : ` (${detail})`}`)
  if (!ok) {
    failures.push(label)
  }
}

const statusRows = (page) =>
  page.evaluate(() => ({
    rows: document.querySelectorAll(".timeline [data-row^='s']").length,
    folds: document.querySelectorAll(".timeline .status-fold").length,
  }))
const until = (page, test, arg) =>
  page.waitForFunction(test, arg, { timeout: 8_000 }).then(
    () => true,
    () => false,
  )
const prefs = (page) => page.evaluate(async () => (await (await fetch("/api/preferences")).json()).statusMessages)

const { browser, page, problems } = await openPage()
await page.evaluate(() =>
  fetch("/api/preferences", { method: "PATCH", headers: { "Content-Type": "application/json", "X-Requested-With": "blabbrr-e2e" }, body: JSON.stringify({ statusMessages: "grouped" }) }),
)
await page.reload()
await page.waitForSelector(".row[data-row]")
await page.click(".room:has-text('#lounge')")
await page.waitForFunction(() => document.querySelector(".stage-title h1")?.textContent === "#lounge")
await page.locator(".timeline .status-fold").first().waitFor({ state: "attached" })

const foot = await page.locator(".sidebar-foot").evaluate((element) => [...element.querySelectorAll("button")].map((button) => button.getAttribute("aria-label") ?? button.textContent?.trim()))
check(
  JSON.stringify(foot) === JSON.stringify(["Add a network", "Change the theme", "Settings"]),
  "the sidebar footer keeps the theme button and has a Settings button in place of the bell",
  JSON.stringify(foot),
)

const second = await openPage()
await second.page.click(".room:has-text('#lounge')")
await second.page.waitForFunction(() => document.querySelector(".stage-title h1")?.textContent === "#lounge")
await second.page.locator(".timeline .status-fold").first().waitFor({ state: "attached" })

await page.keyboard.press("Control+Comma")
const panel = page.locator("[data-panel='settings']")
await panel.waitFor({ timeout: 3_000 }).catch(() => {})
check((await panel.count()) === 1, "Ctrl and comma opens Settings")
const nav = await panel
  .locator(".settings-nav button")
  .evaluateAll((buttons) =>
    buttons.map((button) => ({ section: button.dataset.section, current: button.getAttribute("aria-current") === "true", summary: button.querySelector("small")?.textContent ?? "" })),
  )
check(
  JSON.stringify(nav.map((entry) => entry.section)) === JSON.stringify(["chat", "appearance", "interface", "notifications", "networks", "uploads", "storage", "account"]),
  "Settings lists Chat, Appearance, Interface, Notifications, Networks, Uploads, Storage and Account",
  JSON.stringify(nav),
)
check(nav[0]?.current === true && (await panel.locator(".settings-section[data-section='chat']").count()) === 1, "on a wide screen the list and the first section show side by side")
check(
  nav.every((entry) => entry.summary !== ""),
  "each section says in a few words what it is set to",
  JSON.stringify(nav.map((entry) => entry.summary)),
)

const example = () =>
  panel.locator(".status-example").evaluate((element) => ({
    status: element.querySelectorAll("[data-row^='s']").length,
    folds: element.querySelectorAll(".status-fold").length,
    lines: element.querySelectorAll("[data-row^='m']").length,
  }))
const grouped = await example()
check(grouped.folds === 1 && grouped.lines === 2, "the example shows the joins and leaves folded into one line", JSON.stringify(grouped))
const before = await statusRows(page)

await panel.getByRole("radio", { name: "Hide" }).click()
const hiddenExample = await example()
check(hiddenExample.status === 0 && hiddenExample.lines === 2, "picking Hide takes them out of the example at once", JSON.stringify(hiddenExample))
check(await until(page, () => document.querySelectorAll(".timeline [data-row^='s']").length === 0), "the chat behind drops its joins and leaves at once", JSON.stringify(await statusRows(page)))
check(await until(second.page, () => document.querySelectorAll(".timeline [data-row^='s']").length === 0), "another open window follows the change without a reload")
check((await prefs(page)) === "hidden", "the server keeps the choice")
check((await panel.locator(".settings-nav button[data-section='chat'] small").textContent()) === "Joins and leaves hidden. Plain links.", "the summary in the list follows the choice")
if (shots !== null) {
  await page.screenshot({ path: `${shots}/settings-chat.png` })
}

await savePreference(page, "statusMessages", "each", async () => {
  await panel.getByRole("radio", { name: "Show each" }).click()
  const each = await example()
  check(each.status === 4 && each.folds === 0, "Show each gives every join and leave its own line in the example", JSON.stringify(each))
  check(
    await until(page, (count) => document.querySelectorAll(".timeline .status-fold").length === 0 && document.querySelectorAll(".timeline [data-row^='s']").length > count, before.rows),
    "the chat shows each join and leave on its own line",
    JSON.stringify({ before, now: await statusRows(page) }),
  )
  await dismissPanel(page, "settings")
})
await page.reload()
await page.click(".room:has-text('#lounge')")
await page.waitForFunction(() => document.querySelector(".stage-title h1")?.textContent === "#lounge")
await page.locator(".timeline [data-row^='s']").first().waitFor({ state: "attached" })
const restored = await statusRows(page)
check(restored.rows > 0 && restored.folds === 0, "the choice is still there after a reload", JSON.stringify(restored))

await openSettings(page, "notifications")
const headings = await panel.locator(".settings-section h3").allTextContents()
check(JSON.stringify(headings) === JSON.stringify(["What pings you", "Send alerts to other devices", "This device"]), "Notifications holds what pings you, when other devices are alerted and this device", JSON.stringify(headings))

await openSettings(page, "networks")
const networks = await panel
  .locator(".network-card")
  .evaluateAll((rows) => rows.map((row) => ({ name: row.querySelector("h3")?.textContent ?? "", actions: [...row.querySelectorAll("button")].map((button) => button.textContent?.trim()) })))
check(
  networks.length > 0 &&
    networks.every((row) => JSON.stringify(row.actions) === JSON.stringify(["Edit", "Disconnect", "Remove"]) || JSON.stringify(row.actions) === JSON.stringify(["Edit", "Connect", "Remove"])),
  "Networks lists each network with edit, connect and remove",
  JSON.stringify(networks),
)
await panel.locator(".network-card").first().getByRole("button", { name: "Edit" }).click()
const editor = page.locator("[data-panel='edit-network']")
await editor.waitFor({ timeout: 3_000 }).catch(() => {})
await panel.waitFor({ state: "detached", timeout: 3_000 }).catch(() => {})
check((await panel.count()) === 0 && (await editor.count()) === 1, "Edit opens the network editor in place of Settings")
await dismissPanel(page, "edit-network")
await panel.waitFor({ timeout: 3_000 }).catch(() => {})
check((await panel.locator(".settings-section[data-section='networks']").count()) === 1, "closing the editor goes back to Networks in Settings")
await dismissPanel(page, "settings")

await page.keyboard.press("Control+k")
await page.keyboard.type("joins")
await page.getByRole("option", { name: "Show or hide joins and leaves" }).click()
await panel.waitFor({ timeout: 3_000 }).catch(() => {})
check((await panel.locator(".settings-section[data-section='chat']").count()) === 1, "the palette finds the joins and leaves setting")
await dismissPanel(page, "settings")

await second.browser.close()
await browser.close()

const phone = await openPage({ width: 390, height: 844 }, { hasTouch: true, isMobile: true })
const p = phone.page
await p.click("[aria-label='Show networks and channels']")
await p.locator(".sidebar .network-row").first().waitFor()
const header = await p
  .locator(".sidebar .network-row")
  .first()
  .evaluate((row) => {
    const box = row.getBoundingClientRect()
    const name = row.querySelector(".network-head")?.getBoundingClientRect()
    const menu = row.querySelector(".network-menu")?.getBoundingClientRect()
    return {
      height: Math.round(box.height),
      border: getComputedStyle(row).borderTopWidth,
      sameLine: name !== undefined && menu !== undefined && Math.abs(name.top + name.height / 2 - (menu.top + menu.height / 2)) < 6,
    }
  })
check(header.sameLine && header.border === "0px" && header.height < 60, "the sidebar keeps each network's name and menu on one plain line", JSON.stringify(header))
await p.getByRole("button", { name: "Settings", exact: true }).click()
const sheet = p.locator("[data-panel='settings']")
await sheet.waitFor()
await p.waitForTimeout(400)
check((await sheet.locator(".settings[data-view='index']").count()) === 1 && (await sheet.locator(".settings-section").count()) === 0, "on a phone Settings opens on the list of sections")
const tall = await sheet.locator(".settings-nav button").evaluateAll((buttons) => buttons.every((button) => button.getBoundingClientRect().height >= 44))
check(tall, "each section in the list is at least 44 pixels tall")
if (shots !== null) {
  await p.screenshot({ path: `${shots}/settings-phone-index.png` })
}
await sheet.locator(".settings-nav button[data-section='chat']").click()
await sheet.locator(".settings-section[data-section='chat']").waitFor()
await p.waitForTimeout(400)
check((await sheet.locator(".settings-nav").count()) === 0, "picking a section shows it on its own")
check(await p.evaluate(() => document.activeElement?.getAttribute("aria-label") === "Back to Settings"), "the focus moves to the back button")
const chatChoices = controlsFor(defaultPreferences, { margin: true, activity: true }).filter(control => control.section === "chat").flatMap(control => control.choices)
const toggles = await sheet.getByRole("radio").evaluateAll(items => items.map(item => ({
  label: item.textContent,
  height: Math.round(item.getBoundingClientRect().height),
})))
check(toggles.length === chatChoices.length && toggles.every(({ label }, index) => label === chatChoices[index].label),
  "all Chat choices appear in order on a phone", JSON.stringify(toggles.map(item => item.label)))
check(toggles.every(({ height }) => height >= 44), "each choice is at least 44 pixels tall on a touch screen", JSON.stringify(toggles.map(item => item.height)))
const fits = await sheet.evaluate((element) => [...element.querySelectorAll(".settings-section *")].every((each) => each.getBoundingClientRect().right <= window.innerWidth + 0.5))
check(fits, "the section fits the phone screen")
if (shots !== null) {
  await p.screenshot({ path: `${shots}/settings-phone-chat.png` })
}
await sheet.getByRole("button", { name: "Back to Settings" }).click()
await sheet.locator(".settings[data-view='index']").waitFor()
await p.waitForTimeout(400)
check(await p.evaluate(() => document.activeElement?.getAttribute("data-section") === "chat"), "going back puts the focus on the section you came from")
await p.evaluate(() =>
  fetch("/api/preferences", { method: "PATCH", headers: { "Content-Type": "application/json", "X-Requested-With": "blabbrr-e2e" }, body: JSON.stringify({ statusMessages: "grouped" }) }),
)
await phone.browser.close()

const noise = [...problems, ...second.problems, ...phone.problems].filter((problem) => !problem.includes("Service Worker registration blocked"))
check(noise.length === 0, "no errors in the console", noise.join(" | "))

if (failures.length > 0) {
  process.exitCode = 1
} else {
  console.log("settings check passed")
}
