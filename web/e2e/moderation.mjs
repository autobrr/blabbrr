import { nickMenuLabels, openPage } from "./browser.mjs"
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
const roster = (page) =>
  page.evaluate(async () => {
    const buffer = Number(localStorage.getItem("snug.lastRoom"))
    return (await fetch(`api/buffers/${buffer}/members`)).json()
  })
const heard = (guest, pattern) => guest.lines.some((line) => pattern.test(line))
const settings = (page) =>
  page.evaluate(async () => {
    const buffer = Number(localStorage.getItem("snug.lastRoom"))
    return (await fetch(`api/buffers/${buffer}/settings`)).json()
  })
const lift = (page, mask) =>
  page.evaluate(async (mask) => {
    const buffer = Number(localStorage.getItem("snug.lastRoom"))
    await fetch(`api/buffers/${buffer}/moderate`, { method: "POST", headers: { "Content-Type": "application/json", "X-Requested-With": "blabbrr" }, body: JSON.stringify({ kind: "unban", mask }) })
  }, mask)

const { browser, page, problems } = await openPage({ width: 1000, height: 800 })
await openRoom(page, "#help")
await openRoom(page, "#lounge")
const ruling = await until(page, async () => (await roster(page)).may?.includes("kick") === true, 25_000)
check(ruling, "the demo makes you an operator in #lounge", JSON.stringify((await roster(page)).may))

const visitor = `mod${Math.floor(Math.random() * 9000) + 1000}`
const guest = ircVisitor(visitor)
await guest.ready
guest.send("JOIN #lounge")
await until(page, async () => (await roster(page)).members.some((member) => member.nick === visitor))

await page.locator(".head-people").click()
const panel = page.locator("[data-panel='members']")
await panel.waitFor()
const search = panel.locator("input[role='searchbox']")
await search.fill(visitor)
const row = panel.locator(".members-row").filter({ has: page.locator(".member-nick", { hasText: visitor }) })
await row.waitFor()
const menuButton = row.locator(`button[aria-label='Moderate ${visitor}']`)
const hidden = await menuButton.evaluate((button) => getComputedStyle(button).opacity)
await row.hover()
const shown = await menuButton.evaluate((button) => getComputedStyle(button).opacity)
check(hidden === "0" && shown === "1", "the moderation button appears when the pointer is on the row", `${hidden} then ${shown}`)
const menuLabels = async (open) => {
  await open()
  const menu = page.locator("[role='menu'][data-state='open']")
  await menu.waitFor()
  const labels = await menu.locator("[role='menuitem']").allTextContents()
  return labels
}
let labels = await menuLabels(() => menuButton.click())
check(JSON.stringify(labels) === JSON.stringify(["Give op", "Give voice", "Quiet…", "Kick…", "Ban…"]), "the menu offers what an operator may do to a plain member", JSON.stringify(labels))
await page.locator("[role='menu'][data-state='open'] [role='menuitem']", { hasText: "Give voice" }).click()
const voiced = await until(page, async () => (await roster(page)).members.find((member) => member.nick === visitor)?.role === "voice")
check(voiced && heard(guest, new RegExp(`MODE #lounge \\+v ${visitor}`)), "Give voice gives voice at once", JSON.stringify(guest.lines.filter((line) => line.includes("MODE")).slice(-2)))
labels = await menuLabels(() => row.locator(".member").click({ button: "right" }))
check(
  JSON.stringify(labels) === JSON.stringify([...nickMenuLabels, "Give op", "Take voice", "Quiet…", "Kick…", "Ban…"]),
  "a right-click shows the nickname actions before moderation, now with Take voice",
  JSON.stringify(labels),
)
await page.keyboard.press("Escape")

const dialog = page.locator("[data-panel='moderate']")
await (await menuLabels(() => menuButton.click()), page.locator("[role='menu'][data-state='open'] [role='menuitem']", { hasText: "Kick…" })).click()
await dialog.waitFor()
check((await dialog.locator("h2").textContent()) === `Kick ${visitor} from #lounge?`, "the kick dialog names who and where", await dialog.locator("h2").textContent())
const reason = dialog.locator("input")
await page.waitForTimeout(150)
check(await reason.evaluate((input) => document.activeElement === input), "the reason box has the focus", await page.evaluate(() => document.activeElement?.outerHTML.slice(0, 120)))
await reason.fill("e2e says bye")
if (shots !== null) {
  await page.screenshot({ path: `${shots}/moderation-kick.png` })
}
await reason.press("Enter")
await dialog.waitFor({ state: "hidden" })
const kicked = await until(page, async () => heard(guest, new RegExp(`KICK #lounge ${visitor} :e2e says bye`)))
check(kicked, "Enter kicks them with the reason", JSON.stringify(guest.lines.slice(-2)))
const gone = await until(page, async () => !(await roster(page)).members.some((member) => member.nick === visitor))
check(gone, "they leave the member list")
const line = await until(page, async () => (await page.locator(".row", { hasText: "e2e says bye" }).count()) > 0)
check(line, "the kick shows in the channel with its reason")

guest.send("JOIN #lounge")
await until(page, async () => (await roster(page)).members.some((member) => member.nick === visitor))
await search.fill("")
await search.fill(visitor)
await row.waitFor()
await row.hover()
await (await menuLabels(() => menuButton.click()), page.locator("[role='menu'][data-state='open'] [role='menuitem']", { hasText: "Ban…" })).click()
await dialog.waitFor()
await dialog.getByRole("radio", { name: "Where they connect from" }).click()
const mask = await dialog.locator(".moderate-mask").textContent()
check(mask === `*!*@${visitor.toLowerCase()}.sim`, "banning where they connect from shows the mask it will set", mask)
check(await dialog.getByRole("checkbox").isChecked(), "a ban kicks them out too unless you say otherwise")
check(await dialog.getByRole("radio", { name: "Their account" }).isDisabled(), "someone signed in to no account cannot be banned by account")
if (shots !== null) {
  await page.screenshot({ path: `${shots}/moderation-ban.png` })
}
await dialog.getByRole("button", { name: "Ban", exact: true }).click()
await dialog.waitFor({ state: "hidden" })
const banned = await until(page, async () => heard(guest, /MODE #lounge \+b \*!\*@/) && heard(guest, new RegExp(`KICK #lounge ${visitor}`)))
check(banned, "the ban is set first, then they are kicked", JSON.stringify(guest.lines.slice(-3)))
guest.send("JOIN #lounge")
const refused = await until(page, async () => heard(guest, / 474 /))
check(refused, "they cannot come back while the ban is set")

const regular = (await roster(page)).members.find((member) => member.account !== undefined && member.role === undefined && member.nick !== "silt")
check(regular !== undefined, "blabbrr knows which account the regulars of #lounge use", JSON.stringify((await roster(page)).members.slice(0, 4)))
if (regular !== undefined) {
  await search.fill(regular.nick)
  const regularRow = panel.locator(".members-row").filter({ has: page.locator(".member-nick", { hasText: new RegExp(`^${regular.nick}$`) }) })
  await regularRow.waitFor()
  await regularRow.hover()
  await (await menuLabels(() => regularRow.locator(`button[aria-label='Moderate ${regular.nick}']`).click()),
  page.locator("[role='menu'][data-state='open'] [role='menuitem']", { hasText: "Ban…" })).click()
  await dialog.waitFor()
  await dialog.getByRole("radio", { name: "Their account" }).click()
  const accountMask = await dialog.locator(".moderate-mask").textContent()
  check(accountMask === `~a:${regular.account}`, "banning their account shows the account mask this server uses", accountMask)
  await dialog.getByRole("checkbox").click()
  if (shots !== null) {
    await page.screenshot({ path: `${shots}/moderation-account.png` })
  }
  await dialog.getByRole("button", { name: "Ban", exact: true }).click()
  await dialog.waitFor({ state: "hidden" })
  const listed = async () => (await settings(page)).settings.lists.find((list) => list.name === "bans")?.entries.some((entry) => entry.mask === `~a:${regular.account}`) === true
  check(await until(page, listed), "the account ban lands on the ban list")
  check(
    (await roster(page)).members.some((member) => member.nick === regular.nick),
    "without the kick they stay in the channel",
  )
  await lift(page, `~a:${regular.account}`)
  check(await until(page, async () => !(await listed())), "lifting the account ban clears it")
}

await search.fill("CopperComet")
await panel.locator(".member-nick", { hasText: "CopperComet" }).waitFor()
check((await panel.locator("button[aria-label='Moderate CopperComet']").count()) === 0, "nobody who outranks you can be moderated from the list")
await search.fill("")
await page.keyboard.press("Escape")
await panel.waitFor({ state: "hidden" })

const box = page.locator(".composer textarea")
await box.fill(`/unban *!*@${visitor.toLowerCase()}.sim`)
await box.press("Enter")
await until(page, async () => (await box.inputValue()) === "")
guest.send("JOIN #lounge")
const back = await until(page, async () => (await roster(page)).members.some((member) => member.nick === visitor))
check(back && (await page.locator(".composer-refusal").count()) === 0, "/unban with the mask lifts the ban, so they can join again")

await page.setViewportSize({ width: 1280, height: 800 })
const dockSearch = page.locator("input[role='searchbox']")
await dockSearch.fill(visitor)
const dockRow = page.locator(".members-row").filter({ has: page.locator(".member-nick", { hasText: visitor }) })
await dockRow.waitFor()
await dockRow.hover()
await dockRow.locator(`button[aria-label='Moderate ${visitor}']`).click()
await page.locator("[role='menu'][data-state='open'] [role='menuitem']", { hasText: "Kick…" }).click()
await dialog.waitFor()
await reason.fill("kept through back")
const pointer = await page.context().newCDPSession(page)
for (const type of ["mousePressed", "mouseReleased"]) {
  await pointer.send("Input.dispatchMouseEvent", { type, x: 20, y: 400, button: "back", buttons: type === "mousePressed" ? 8 : 0, clickCount: 1 })
}
await pointer.detach()
await page.keyboard.press(process.platform === "darwin" ? "Meta+BracketLeft" : "Alt+ArrowLeft")
await page.keyboard.press("Alt+Shift+ArrowUp")
await page.evaluate(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))))
check(
  (await dialog.isVisible()) && (await reason.inputValue()) === "kept through back" && (await page.locator(".stage-title h1").textContent()) === "#lounge",
  "going back or to an unread room leaves the open confirmation and its reason alone",
  await page.locator(".stage-title h1").textContent(),
)
await page.keyboard.press("Escape")
await dialog.waitFor({ state: "hidden" })
await dockSearch.fill("")
await page.setViewportSize({ width: 1000, height: 800 })

await openRoom(page, "#help")
await box.fill("/topic mine now")
await box.press("Enter")
await page.locator(".composer-refusal").waitFor({ timeout: 8_000 })
check(
  (await page.locator(".composer-refusal").textContent()) === "You need to be a channel operator in #help for that.",
  "a command the server refuses says why in plain words",
  await page.locator(".composer-refusal").textContent(),
)
await box.fill("")
await until(page, async () => (await roster(page)).may !== undefined)
check(JSON.stringify((await roster(page)).may) === JSON.stringify(["topic", "invite"]), "with voice in #help you may only change the topic and invite", JSON.stringify((await roster(page)).may))
check(real(problems).length === 0, "the desktop page logs no errors or warnings", real(problems).join(" | "))
guest.close()
await browser.close()

const phone = await openPage({ width: 390, height: 844 }, { hasTouch: true, isMobile: true })
await phone.page.click("[aria-label='Show networks and channels']")
await phone.page.click(".room:has-text('#lounge')")
await phone.page.waitForFunction(() => document.querySelector(".panes")?.dataset.shown === "chat")
await phone.page.locator(".head-people").tap()
const pane = phone.page.locator(":is([data-panel='members'], [data-pane='end'])")
const target = pane.locator("button[aria-label^='Moderate ']").first()
await target.waitFor({ timeout: 8_000 })
const size = await target.evaluate((button) => button.getBoundingClientRect().height)
check(size >= 44, "on a phone the moderation button is always there and big enough to tap", String(size))
await target.tap()
await phone.page.locator("[role='menu'][data-state='open'] [role='menuitem']", { hasText: "Kick…" }).tap()
const sheet = phone.page.locator("[data-panel='moderate']")
await sheet.waitFor()
const fits = await sheet.evaluate((element) => {
  const rect = element.getBoundingClientRect()
  return { left: rect.left, right: rect.right, width: innerWidth }
})
check(fits.left >= 0 && fits.right <= fits.width, "the kick dialog fits a phone screen", JSON.stringify(fits))
if (shots !== null) {
  await phone.page.screenshot({ path: `${shots}/moderation-phone.png` })
}
await sheet.getByRole("button", { name: "Cancel" }).tap()
await sheet.waitFor({ state: "hidden" })
check(real(phone.problems).length === 0, "the phone page logs no errors or warnings", real(phone.problems).join(" | "))
await phone.browser.close()

if (failures.length > 0) {
  console.log(`${failures.length} moderation checks failed`)
  process.exit(1)
}
console.log("moderation check passed")
