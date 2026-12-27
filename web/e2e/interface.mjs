import { dismissPanel, openPage, openSettings, savePreference, writeHeaders } from "./browser.mjs"

const failures = []
const check = (ok, label, detail = "") => {
  console.log(`${ok ? "ok  " : "FAIL"} ${label}${detail === "" ? "" : ` (${detail})`}`)
  if (!ok) {
    failures.push(label)
  }
}

const { browser, page, problems } = await openPage({ width: 1280, height: 800 })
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

await openSettings(page, "interface")
const order = await page.locator(".settings-nav [data-section]").evaluateAll((rows) => rows.map((row) => row.getAttribute("data-section")))
check(order.slice(0, 3).join() === "chat,appearance,interface", "Appearance and Interface come right after Chat in Settings", JSON.stringify(order))
const headings = await page.locator(".settings-section h3").allTextContents()
check(
  JSON.stringify(headings) === JSON.stringify(["Muted networks", "Clicking a network’s name", "Network icons", "Unread badges"]),
  "Interface holds the sidebar choices",
  JSON.stringify(headings),
)
const all = page.getByRole("radio", { name: "All unread", exact: true })
const mentions = page.getByRole("radio", { name: "Mentions only", exact: true })
check(await all.isChecked(), "unread badges default to all unread")
await savePreference(page, "unreadBadges", "mentions", () => mentions.click())
const size = () => page.evaluate(() => parseFloat(getComputedStyle(document.documentElement).fontSize))
const before = await size()
const pickSection = (id) => page.locator(`.settings-nav [data-section='${id}']`).click()
await pickSection("appearance")
const looks = await page.locator(".settings-section h3").allTextContents()
check(JSON.stringify(looks) === JSON.stringify(["Theme", "Text size", "Chat font", "Shared appearance"]), "Appearance holds the theme, the text size, the chat font and sharing", JSON.stringify(looks))
await page.getByRole("radio", { name: "Large", exact: true }).click()
check(await until(async () => (await size()) > before), "choosing Large text makes everything bigger at once", `${before}px to ${await size()}px`)
const summaryOf = (id) => page.locator(`.settings-nav [data-section='${id}'] small`).textContent()
check((await summaryOf("appearance")).endsWith("Large text.") && !(await summaryOf("interface")).includes("text"), "the text size is summed up under Appearance", await summaryOf("appearance"))
await pickSection("networks")
const networkHeadings = await page.locator(".settings-section h3").allTextContents()
check(!networkHeadings.includes("Network icons") && !networkHeadings.includes("Clicking a network’s name"), "Networks no longer repeats the sidebar choices", JSON.stringify(networkHeadings))
await dismissPanel(page, "settings")
await page.reload()
const early = await page.evaluate(() => document.documentElement.dataset.text)
check(early === "large" && (await size()) > before, "the text size holds after a reload, set before the page draws", `${early} ${await size()}px`)

await page.evaluate(async (writeHeaders) => {
  for (let id = 1; id <= 400; id++) {
    const answer = await fetch(`api/networks/${id}`)
    if (answer.ok && (await answer.json()).address === "127.0.0.1:2") {
      await fetch(`api/networks/${id}`, { method: "DELETE", headers: writeHeaders })
    }
  }
}, writeHeaders)
const added = await page.evaluate(async (writeHeaders) => {
  const answer = await fetch("api/networks", {
    method: "POST",
    headers: writeHeaders,
    body: JSON.stringify({ preset: "custom", values: { nick: "hush" }, address: "127.0.0.1:2", tls: false, channels: ["#hushed"] }),
  })
  return answer.ok ? (await answer.json()).id : null
}, writeHeaders)
const hushed = page.locator(".sidebar .room", { hasText: "#hushed" })
await hushed.waitFor({ state: "attached" })
await page
  .locator(".sidebar .network", { has: page.locator(".room", { hasText: "#hushed" }) })
  .locator(".network-row")
  .click({ button: "right" })
const menu = page.locator("[data-slot='context-menu-content'][data-state='open']")
await menu.getByRole("menuitem", { name: /^Mute 127/ }).click()
const group = page.locator(".muted-group")
const where = () =>
  page.evaluate(() => {
    const room = [...document.querySelectorAll(".sidebar .room")].find((element) => element.textContent?.includes("#hushed"))
    const row = room?.closest(".muted-networks > .tuck-row")
    return {
      inGroup: row !== null && row !== undefined,
      tucked: row?.hasAttribute("data-tucked") ?? null,
      last: document.querySelector(".network-groups")?.lastElementChild?.classList.contains("muted-group") ?? false,
    }
  })
check(await until(async () => (await where()).inGroup), "a muted network moves into the Muted group at the end of the list", JSON.stringify(await where()))
const head = group.locator(".muted-head")
check((await where()).last && (await head.getAttribute("aria-expanded")) === "false", "the Muted group sits last and starts folded", JSON.stringify(await where()))
check((await where()).tucked === true, "a folded group hides the muted networks it holds", JSON.stringify(await where()))
await head.click()
check(await until(async () => (await where()).tucked === false), "opening the group shows them", JSON.stringify(await where()))
await head.click()
await openSettings(page, "interface")
check(await mentions.isChecked(), "Mentions only survives a reload")
await savePreference(page, "unreadBadges", "all", () => all.click())
await page.getByRole("radio", { name: "Left in their place" }).click()
await dismissPanel(page, "settings")
check(
  await until(async () => (await page.locator(".muted-group").count()) === 0 && !(await where()).inGroup),
  "with muted networks left in place there is no Muted group",
  JSON.stringify(await where()),
)
await openSettings(page, "interface")
await page.getByRole("radio", { name: "Gathered at the end" }).click()
await pickSection("appearance")
await page.getByRole("radio", { name: "Larger", exact: true }).click()
await pickSection("interface")
await page.setViewportSize({ width: 320, height: 640 })
const overflow = () => page.locator(".settings-section").evaluate((section) => {
  let element = section
  while (!/auto|scroll/.test(getComputedStyle(element).overflowY)) {
    element = element.parentElement
  }
  return element.scrollWidth - element.clientWidth
})
check(await until(async () => (await overflow()) === 0), "Interface fits a 320 pixel phone with the largest text", `${await overflow()}px over`)
await page.setViewportSize({ width: 1280, height: 800 })
await pickSection("appearance")
await page.setViewportSize({ width: 320, height: 640 })
check(await until(async () => (await overflow()) === 0), "Appearance fits a 320 pixel phone with the largest text", `${await overflow()}px over`)
const clipped = await page.locator(".settings-section [role=radio]").evaluateAll((options) => options.filter((item) => item.scrollWidth > item.clientWidth + 1).map((item) => item.textContent))
check(clipped.length === 0, "Appearance labels fit their controls", JSON.stringify(clipped))
await page.setViewportSize({ width: 1280, height: 800 })
await page.getByRole("radio", { name: "Default", exact: true }).click()
check(await until(async () => (await size()) === before), "Default puts the text size back", `${await size()}px`)
await dismissPanel(page, "settings")
for (const [search, entry, section = "interface"] of [
  ["text size", "Change the text size", "appearance"],
  ["chat font", "Change the chat font", "appearance"],
  ["muted networks", "Choose where muted networks go"],
  ["network name", "Choose what clicking a network’s name does"],
  ["network icons", "Show or hide network icons"],
  ["unread badges", "Choose which unread badges to show"],
]) {
  await page.keyboard.press("Control+k")
  await page.keyboard.type(search)
  await page.getByRole("option", { name: entry }).click()
  const shown = await page
    .locator(`[data-panel='settings'] .settings-section[data-section='${section}']`)
    .waitFor({ timeout: 3_000 })
    .then(() => true)
    .catch(() => false)
  check(shown, `the palette entry “${entry}” opens ${section}`)
  if (search === "text size") {
    const sizes = page.getByRole("group", { name: "Text size", exact: true }).getByRole("radio")
    check(await until(() => sizes.evaluateAll((buttons) => buttons.length === 4 && buttons.every((button) => {
      const panel = button.closest(".settings-section").getBoundingClientRect()
      const rect = button.getBoundingClientRect()
      return rect.top >= panel.top && rect.bottom <= panel.bottom
    }))), "all four text sizes are in view when opened from Jump to")
  }
  await dismissPanel(page, "settings")
}
if (added !== null) {
  await page.evaluate(async ({ id, writeHeaders }) => fetch(`api/networks/${id}`, { method: "DELETE", headers: writeHeaders }), { id: added, writeHeaders })
}

const real = problems.filter((problem) => !problem.includes("Service Worker registration blocked") && !problem.includes("net::ERR") && !/status of 40[04]/.test(problem))
check(real.length === 0, "the console stays clean", real.join(" | "))
await browser.close()
if (failures.length > 0) {
  console.log(`${failures.length} interface checks failed`)
  process.exit(1)
}
console.log("interface check passed")
