import { openPage } from "./browser.mjs"
import { ircVisitor } from "./visitor.mjs"

const failures = []
const check = (ok, label, detail = "") => {
  console.log(`${ok ? "ok  " : "FAIL"} ${label}${detail === "" ? "" : ` (${detail})`}`)
  if (!ok) {
    failures.push(label)
  }
}
const shots = process.env.BLABBRR__SHOTS ?? null
const real = (problems) => problems.filter((problem) => !problem.includes("Service Worker registration blocked") && !problem.includes("status of 409 (Conflict)"))
const until = async (page, test, limit = 8_000) => {
  const end = Date.now() + limit
  while (Date.now() < end) {
    if (await test()) {
      return true
    }
    await page.waitForTimeout(100)
  }
  return false
}
const openRoom = async (page, name) => {
  await page.click(`.room:has-text('${name}')`)
  await page.waitForFunction((name) => document.querySelector(".stage-title h1")?.textContent === name, name)
}
const api = (page, what) =>
  page.evaluate(async (what) => {
    const buffer = Number(localStorage.getItem("snug.lastRoom"))
    return (await fetch(`api/buffers/${buffer}/${what}`)).json()
  }, what)
const heard = (guest, pattern) => guest.lines.some((line) => pattern.test(line))
const heardAfter = (guest, from, pattern) => guest.lines.slice(from).some((line) => pattern.test(line))

const { browser, page, problems } = await openPage({ width: 1000, height: 800 })
await openRoom(page, "#lounge")
check(await until(page, async () => (await api(page, "members")).may?.includes("kick") === true, 25_000), "the demo makes you an operator in #lounge")
const start = (await api(page, "settings")).settings
check(start.moderated === false && start.key === undefined && start.limit === undefined, "#lounge starts open, with no key and no limit", JSON.stringify(start))

const visitor = `chan${Math.floor(Math.random() * 9000) + 1000}`
const guest = ircVisitor(visitor)
await guest.ready
guest.send("JOIN #lounge")
await until(page, async () => (await api(page, "members")).members.some((member) => member.nick === visitor))
const box = page.locator(".composer textarea")
const banned = `e2e${visitor}!*@*`
await box.fill(`/mode +b ${banned}`)
await box.press("Enter")
check(await until(page, async () => heard(guest, new RegExp(`MODE #lounge \\+b e2e${visitor}`))), "a ban set from the composer reaches the channel")
await box.fill(`/op ${visitor}`)
await box.press("Enter")
await until(page, async () => (await api(page, "members")).members.find((member) => member.nick === visitor)?.role === "op")

await page.locator(".room:has-text('#lounge')").click({ button: "right" })
const menu = page.locator("[role='menu'][data-state='open']")
await menu.waitFor()
await menu.locator("[role='menuitem']", { hasText: "Channel settings" }).click()
const panel = page.locator("[data-panel='channel']")
await panel.waitFor()
check((await panel.locator(".sheet-title").textContent()) === "#lounge settings", "the room menu opens the settings of #lounge", await panel.locator(".sheet-title").textContent())
const moderated = panel.getByRole("checkbox", { name: "Moderated" })
await moderated.waitFor()
check(!(await moderated.isChecked()) && (await moderated.isEnabled()), "an operator sees Moderated off and may change it")

const said = guest.lines.length
await moderated.click()
check(await moderated.isChecked(), "Moderated turns on at once, before the server answers")
check(await until(page, async () => heardAfter(guest, said, /MODE #lounge \+m/)), "the channel hears +m")
check(
  await until(page, async () => (await panel.locator("[data-sending]").count()) === 0 && (await api(page, "settings")).settings.moderated === true),
  "once the server confirms, the change stops waiting and the server agrees",
)

const flipped = guest.lines.length
guest.send("MODE #lounge -m")
check(await until(page, async () => heardAfter(guest, flipped, /MODE #lounge -m/)), "another operator turns Moderated off")
check(await until(page, async () => !(await moderated.isChecked()), 6_000), "the open panel follows a change someone else made")

const keyBox = panel.getByLabel("Key", { exact: true })
await keyBox.fill("e2ekey")
await keyBox.press("Enter")
check(await until(page, async () => heard(guest, /MODE #lounge \+k e2ekey/)), "Enter in the key box sets the key")
const removeKey = panel.locator(".channel-field", { has: page.getByLabel("Key", { exact: true }) }).getByRole("button", { name: "Remove" })
await removeKey.waitFor()
await removeKey.click()
check(await until(page, async () => heard(guest, /MODE #lounge -k/)), "Remove lifts the key")
check(await until(page, async () => (await removeKey.count()) === 0 && (await keyBox.inputValue()) === ""), "the key box is empty again once the key is lifted")

const limitBox = panel.getByLabel("User limit")
await limitBox.fill("lots")
await limitBox.press("Enter")
const limitError = panel.locator(".channel-field", { has: page.getByLabel("User limit") }).locator(".form-error[data-shown]")
check((await limitError.textContent()) === "A user limit has to be a whole number above zero.", "a limit that is not a number says so and sends nothing", await limitError.textContent())
await limitBox.fill("50")
check((await limitError.count()) === 0, "typing again clears the complaint")
await limitBox.press("Enter")
check(await until(page, async () => heard(guest, /MODE #lounge \+l 50/)), "Enter sets the user limit")
const removeLimit = panel.locator(".channel-field", { has: page.getByLabel("User limit") }).getByRole("button", { name: "Remove" })
await removeLimit.waitFor()
await removeLimit.click()
check(await until(page, async () => heard(guest, /MODE #lounge -l/)), "Remove lifts the user limit")

const bans = panel.locator("details[data-list='bans']")
await bans.locator("summary").click()
const entry = bans.locator(".channel-entry", { hasText: banned })
await entry.waitFor()
check(/^Set by \S+$/.test((await entry.locator("small").textContent()) ?? ""), "a ban says who set it, as the server tells", await entry.locator("small").textContent())
if (shots !== null) {
  await page.screenshot({ path: `${shots}/channel-settings.png` })
}
await entry.getByRole("button", { name: `Remove ${banned} from bans` }).click()
check(await until(page, async () => heard(guest, new RegExp(`MODE #lounge -b e2e${visitor}`))), "Remove on a ban lifts it on the server")
check(await until(page, async () => (await entry.count()) === 0), "the lifted ban leaves the list")
const end = (await api(page, "settings")).settings
check(end.moderated === false && end.key === undefined && end.limit === undefined, "#lounge is back as it was", JSON.stringify(end))
await page.keyboard.press("Escape")
await panel.waitFor({ state: "hidden" })

await openRoom(page, "#announce")
await page.locator(".stage-title .topic-line").click()
const topicDialog = page.locator("[data-panel='topic']")
await topicDialog.getByRole("button", { name: "Edit the topic and settings" }).click()
await panel.waitFor()
const topicBox = panel.getByRole("textbox", { name: "Topic" })
const before = await topicBox.inputValue()
const fresh = `Panel topic ${Date.now()}`
await topicBox.fill(fresh)
await topicBox.press("Enter")
check(await until(page, async () => (await page.locator(".stage-title .topic-line").textContent()) === fresh), "Enter in the topic box sets the topic")
await topicBox.fill(before)
await panel.getByRole("button", { name: "Save the topic" }).click()
check(await until(page, async () => (await page.locator(".stage-title .topic-line").textContent()) === before), "the topic of #announce is back as it was")
await page.keyboard.press("Escape")
await panel.waitFor({ state: "hidden" })

await openRoom(page, "#help")
await page.keyboard.press("Control+k")
await page.locator("[data-panel='palette'] [cmdk-item]", { hasText: "Channel settings" }).click()
await panel.waitFor()
await panel.getByRole("checkbox", { name: "Moderated" }).waitFor()
const locked = await panel.evaluate((element) => ({
  boxes: [...element.querySelectorAll("[role='checkbox']")].map((box) => box.hasAttribute("disabled")),
  fields: element.querySelectorAll(".channel-inline input").length,
  hint: element.querySelector(".setting:has(.channel-switches) > .settings-hint")?.textContent,
  topic: element.querySelector(".channel-topic-text")?.readOnly,
  topicHint: element.querySelector(".channel-topic .settings-hint")?.textContent,
}))
check(
  locked.boxes.length === 3 && locked.boxes.every(Boolean) && locked.fields === 0 && locked.hint === "Only channel operators can change these.",
  "with voice in #help the settings show but cannot be changed",
  JSON.stringify(locked),
)
check(locked.topic === true && locked.topicHint === "The topic is locked. Only channel operators can change it.", "the locked topic of #help says who may change it", JSON.stringify(locked))
await page.keyboard.press("Escape")
check(real(problems).length === 0, "the desktop page logs no errors or warnings", real(problems).join(" | "))
guest.close()
await browser.close()

const phone = await openPage({ width: 390, height: 844 }, { hasTouch: true, isMobile: true })
await phone.page.click("[aria-label='Show networks and channels']")
await phone.page.click(".room:has-text('#lounge')")
await phone.page.waitForFunction(() => document.querySelector(".panes")?.dataset.shown === "chat")
await phone.page.locator(".stage-title .topic-line").tap()
await phone.page.locator("[data-panel='topic']").getByRole("button", { name: "Edit the topic and settings" }).tap()
const sheet = phone.page.locator("[data-panel='channel']")
await sheet.getByRole("checkbox", { name: "Moderated" }).waitFor()
await phone.page.waitForTimeout(400)
check(await sheet.evaluate((node) => node.contains(document.activeElement)), "the channel drawer takes focus from the topic dialog")
const fits = await sheet.evaluate((element) => {
  const rect = element.getBoundingClientRect()
  const body = element.querySelector(".sheet-body")
  return { left: rect.left, right: rect.right, width: innerWidth, wide: body.scrollWidth > body.clientWidth }
})
check(fits.left >= 0 && fits.right <= fits.width && !fits.wide, "the settings fit a phone screen", JSON.stringify(fits))
const row = await sheet.locator(".channel-row .form-check", { has: phone.page.getByRole("checkbox", { name: "Moderated" }) }).evaluate((element) => element.getBoundingClientRect().height)
check(row >= 44, "each switch is big enough to tap", String(row))
if (shots !== null) {
  await phone.page.screenshot({ path: `${shots}/channel-phone.png` })
}
check(real(phone.problems).length === 0, "the phone page logs no errors or warnings", real(phone.problems).join(" | "))
await phone.browser.close()

if (failures.length > 0) {
  console.log(`${failures.length} channel checks failed`)
  process.exit(1)
}
console.log("channel check passed")
