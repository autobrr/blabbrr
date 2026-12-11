import { openPage, openSettings } from "./browser.mjs"
import { ircVisitor } from "./visitor.mjs"

const shots = process.argv[2] ?? null
const failures = []
const check = (ok, label, detail = "") => {
  console.log(`${ok ? "ok  " : "FAIL"} ${label}${detail === "" ? "" : ` (${detail})`}`)
  if (!ok) {
    failures.push(label)
  }
}

const { browser, page, problems } = await openPage()
const api = (method, body) =>
  page.evaluate(async ({ method, body }) => {
    const response = await fetch("/api/mention-words", { method, headers: body === undefined ? { "X-Requested-With": "blabbrr-e2e" } : { "Content-Type": "application/json", "X-Requested-With": "blabbrr-e2e" }, body: body === undefined ? undefined : JSON.stringify(body) })
    return (await response.json()).words
  }, { method, body })
const saved = async (want) => {
  for (let tries = 0; tries < 30; tries++) {
    const words = await api("GET")
    if (JSON.stringify(words) === JSON.stringify(want)) {
      return true
    }
    await page.waitForTimeout(200)
  }
  return false
}

await api("PUT", { words: [] })
const nick = await page.evaluate(async () => (await (await fetch("/api/networks/1")).json()).nick ?? "")

const panel = await openSettings(page, "notifications")
const chips = () => panel.locator(".word-chip:not([data-nick]) > span:first-child").allTextContents()
const field = panel.getByLabel("Add a word or phrase that pings you")
const summary = panel.locator(".ping-preview > p")

const nickChip = await panel.locator(".word-chip[data-nick]").allTextContents()
check(nickChip.length === 1 && nick !== "" && nickChip[0].startsWith(nick), "your nick is shown as a word that always pings, with no way to remove it", JSON.stringify(nickChip))
check((await panel.locator(".word-chip[data-nick] button").count()) === 0, "the nick has no remove button")

await field.fill("docker")
await page.waitForFunction(() => /“docker” would (not )?have pinged you/.test(document.querySelector("[data-panel='settings'] .ping-preview > p")?.textContent ?? ""), undefined, { timeout: 8_000 }).catch(() => {})
const told = (await summary.textContent()) ?? ""
const marks = await panel.locator(".ping-hit mark").allTextContents()
check(/In the last [\d,]+ messages, “docker” would have pinged you \d+ times\./.test(told), "a word you are typing shows how often it would have pinged you", told)
check(marks.length > 0 && marks.every((mark) => mark.toLowerCase() === "docker"), "the examples mark the word in each message", JSON.stringify(marks))

await field.press("Enter")
check(JSON.stringify(await chips()) === JSON.stringify(["docker"]) && (await field.inputValue()) === "", "Enter adds the word as a chip and empties the field")
check(await saved(["docker"]), "the word is saved on the server")

await field.pressSequentially("ratio,")
check(JSON.stringify(await chips()) === JSON.stringify(["docker", "ratio"]) && (await field.inputValue()) === "", "typing a comma adds the word before it")

await field.focus()
await page.evaluate(() => {
  const input = document.activeElement
  const data = new DataTransfer()
  data.setData("text", "seed box\nhnr\n")
  input.dispatchEvent(new ClipboardEvent("paste", { clipboardData: data, bubbles: true, cancelable: true }))
})
await page.waitForFunction(() => document.querySelectorAll("[data-panel='settings'] .word-chip:not([data-nick])").length === 4, undefined, { timeout: 3_000 }).catch(() => {})
check(JSON.stringify(await chips()) === JSON.stringify(["docker", "ratio", "seed box", "hnr"]), "pasting a list adds each line as its own word", JSON.stringify(await chips()))

const problem = panel.locator(".pings .form-error")
await field.fill("DOCKER")
await field.press("Enter")
check(((await problem.textContent()) ?? "").includes("“DOCKER” already pings you") && (await chips()).length === 4, "a word that is already there is not added twice, in any case")
await field.fill("a")
await field.press("Enter")
check(((await problem.textContent()) ?? "").includes("too short") && (await field.inputValue()) === "a", "a one letter word is refused with the reason, and stays in the field to fix")
await field.fill("")

await panel.getByRole("button", { name: "Stop pinging on “ratio”" }).click()
check(JSON.stringify(await chips()) === JSON.stringify(["docker", "seed box", "hnr"]), "the remove button takes the word away at once")
const undo = panel.getByRole("button", { name: "Undo" })
check(((await panel.locator(".pings-undo").textContent()) ?? "").includes("“ratio” no longer pings you") && (await undo.isVisible()), "removing a word says so in the panel, with a way back")
check(await page.evaluate(() => document.activeElement?.getAttribute("aria-label") === "Add a word or phrase that pings you"), "after a remove the focus goes to the field, not lost on the page")
await undo.click()
check(JSON.stringify(await chips()) === JSON.stringify(["docker", "ratio", "seed box", "hnr"]), "undo puts the word back where it was")
check(await saved(["docker", "ratio", "seed box", "hnr"]), "the server ends up with the last list, after quick changes")
if (shots !== null) {
  await page.screenshot({ path: `${shots}/pings-words.png` })
}

await page.keyboard.press("Escape")
await panel.waitFor({ state: "detached" })
await page.click(".room:has-text('#lounge')")
await page.waitForFunction(() => document.querySelector(".stage-title h1")?.textContent === "#lounge")
const visitor = `visitor${Math.floor(Math.random() * 9000) + 1000}`
const guest = ircVisitor(visitor)
await guest.ready
guest.send("JOIN #lounge")
await page.waitForTimeout(500)
guest.send("PRIVMSG #lounge :my Docker box fell over")
guest.send("PRIVMSG #lounge :dockermoth is the one to ask")
const row = (text) => page.waitForFunction((text) => {
  const found = [...document.querySelectorAll(".row[data-row^='m']")].find((each) => each.querySelector(".text")?.textContent === text)
  return found === undefined ? false : { mention: found.hasAttribute("data-highlight") }
}, text, { timeout: 15_000 }).then(async (handle) => (await handle.jsonValue()).mention, () => null)
check((await row("my Docker box fell over")) === true, "a new message with a saved word is a mention")
check((await row("dockermoth is the one to ask")) === false, "a nick that only starts with the word is not a mention")
guest.close()

await openSettings(page, "notifications")
await field.fill("docker")
const hit = panel.locator(".ping-hit").first()
await hit.waitFor({ timeout: 8_000 }).catch(() => {})
const target = await hit.evaluate((button) => button.querySelector(".hit-text")?.textContent ?? "").catch(() => "")
await hit.click()
await panel.waitFor({ state: "detached" })
const landed = await page.waitForFunction(() => document.querySelector(".row[data-flash]")?.querySelector(".text")?.textContent ?? false, undefined, { timeout: 8_000 }).then((handle) => handle.jsonValue(), () => null)
const core = target.replaceAll("…", "").trim()
check(landed !== null && landed.length > 0 && core.length > 0 && (landed.includes(core.slice(0, 30)) || core.includes(landed.slice(0, 30))), "an example jumps to its message", JSON.stringify({ target, landed }))

await browser.close()

const phone = await openPage({ width: 390, height: 844 }, { hasTouch: true, isMobile: true })
const phonePanel = await openSettings(phone.page, "notifications")
await phone.page.waitForTimeout(400)
const fits = await phonePanel.evaluate((element) => [...element.querySelectorAll(".word-chip, .pings-add")].every((each) => each.getBoundingClientRect().right <= window.innerWidth))
check(fits, "on a phone the chips and the field fit the screen")
const remove = await phonePanel.locator(".word-chip button").first().boundingBox()
check(remove !== null && remove.width >= 44 && remove.height >= 44, "each remove button is at least 44 by 44 pixels on a touch screen", JSON.stringify(remove))
if (shots !== null) {
  await phone.page.screenshot({ path: `${shots}/pings-phone.png` })
}
await phone.page.evaluate(() => fetch("/api/mention-words", { method: "PUT", headers: { "Content-Type": "application/json", "X-Requested-With": "blabbrr-e2e" }, body: JSON.stringify({ words: [] }) }))
await phone.browser.close()

const noise = [...problems, ...phone.problems].filter((problem) => !problem.includes("Service Worker registration blocked"))
check(noise.length === 0, "no errors in the console", noise.join(" | "))

if (failures.length > 0) {
  process.exitCode = 1
} else {
  console.log("pings check passed")
}
