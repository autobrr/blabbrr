import { openPage } from "./browser.mjs"

const failures = []
const check = (ok, label, detail = "") => {
  console.log(`${ok ? "ok  " : "FAIL"} ${label}${detail === "" ? "" : ` (${detail})`}`)
  if (!ok) {
    failures.push(label)
  }
}
const shots = process.env.BLABBRR_SHOTS ?? null
const shot = async (page, name) => {
  if (shots !== null) {
    await page.screenshot({ path: `${shots}/topics-${name}.png` })
  }
}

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
const waitForTopic = (page) => page.waitForFunction(
  () => document.querySelector("[data-panel='topic']:focus-within")?.getAnimations().length === 0,
  null,
  { timeout: 3_000 },
)
const line = (page) => page.evaluate(() => document.querySelector(".stage-title .topic-line")?.textContent ?? null)
const openRoom = async (page, name) => {
  await page.click(`.room:has-text('${name}')`)
  await page.waitForFunction((name) => document.querySelector(".stage-title h1")?.textContent === name, name)
}

const { browser, page, problems } = await openPage({ width: 1280, height: 800 })
await openRoom(page, "#lounge")
check(
  await until(page, async () => (await line(page))?.startsWith("General chat. Be kind. No spoilers") === true),
  "the channel topic shows beside the network name in the header",
  String(await line(page)),
)
const fit = await page.evaluate(() => {
  const subtitle = document.querySelector(".stage-title p")
  const head = document.querySelector(".stage-head")
  const topic = document.querySelector(".stage-title .topic-line")
  return {
    lines: Math.round(subtitle.getBoundingClientRect().height / parseFloat(getComputedStyle(subtitle).lineHeight || "16")),
    height: subtitle.getBoundingClientRect().height,
    headSpills: head.scrollWidth > head.clientWidth,
    where: document.querySelector(".stage-where")?.textContent,
    ellipsis: getComputedStyle(topic).textOverflow,
  }
})
check(fit.height < 24 && !fit.headSpills && fit.where === "Simnet" && fit.ellipsis === "ellipsis", "the topic keeps to one line and never pushes the header wider", JSON.stringify(fit))

await page.locator(".stage-title .topic-line").hover()
const tip = page.locator("[data-slot='tooltip-content']").filter({ hasText: "Set by mira" }).first()
const tipShown = await tip
  .waitFor({ state: "visible", timeout: 3_000 })
  .then(() => true)
  .catch(() => false)
const tipText = (await tip.textContent().catch(() => "")) ?? ""
check(tipShown && tipText.startsWith("General chat. Be kind."), "pointing at the topic shows it in full and who set it", tipText)
check(/Set by mira today at \d\d:\d\d$/.test(tipText), "the tooltip says when the topic was set", tipText)
await shot(page, "tooltip")

await page.locator(".stage-title .topic-line").click()
const dialog = page.locator("[data-panel='topic']")
await waitForTopic(page)
const shown = await dialog.evaluate((panel) => ({
  title: panel.querySelector("h2")?.textContent,
  credit: panel.querySelector("p[id]")?.textContent,
  described: panel.getAttribute("aria-describedby") === panel.querySelector("p[id]")?.id,
  link: panel.querySelector(".topic-full a")?.getAttribute("href"),
  opensAside: panel.querySelector(".topic-full a")?.getAttribute("target"),
  bold: panel.querySelector(".topic-full .irc[data-bold]")?.textContent,
}))
check(
  shown.title === "Topic of #lounge" && /^Set by mira/.test(shown.credit ?? "") && shown.described,
  "clicking the topic opens it in a dialog that names the channel and the setter",
  JSON.stringify(shown),
)
check(shown.link === "https://simnet.test/rules" && shown.opensAside === "_blank" && shown.bold === "No spoilers", "the dialog keeps the topic's links and bold text", JSON.stringify(shown))
await shot(page, "dialog")
await page.keyboard.press("Escape")
await dialog.waitFor({ state: "detached" })
await page.locator(".stage-title .topic-line:focus").waitFor({ timeout: 3_000 })
check(true, "closing the dialog puts focus back on the topic")

const serverButton = page.locator(".sidebar .network-server").first()
if ((await serverButton.count()) > 0) {
  await serverButton.click({ force: true })
} else {
  await page.locator(".sidebar .network-head").first().click()
}
await page.waitForFunction(() => document.querySelector(".stage-title h1")?.textContent === "Simnet")
check(await until(page, async () => (await line(page)) === "Message of the day"), "the server messages show the message of the day in the header", String(await line(page)))
await page.locator(".stage-title .topic-line").click()
await waitForTopic(page)
const motd = await dialog.evaluate((panel) => {
  const full = panel.querySelector(".topic-full")
  const style = getComputedStyle(full)
  return {
    title: panel.querySelector("h2")?.textContent,
    credit: panel.querySelector("p[id]")?.textContent,
    text: full.textContent,
    mono: style.fontFamily.includes("monospace"),
    keepsLines: style.whiteSpace === "pre-wrap",
    bold: full.querySelector(".irc[data-bold]")?.textContent,
    green: full.querySelector(".irc[data-fg]")?.textContent,
    link: full.querySelector("a")?.getAttribute("href"),
  }
})
check(
  motd.title === "Message of the day on Simnet" && /^Sent by \S+ today at \d\d:\d\d$/.test(motd.credit ?? "") && motd.text.includes("2. Ask in #help"),
  "the message of the day opens in full, with where it came from",
  JSON.stringify(motd),
)
check(
  motd.mono && motd.keepsLines && motd.bold === "Welcome to Simnet" && motd.green === "Rules" && motd.link === "https://simnet.test/rules",
  "the message of the day keeps its lines, colours and links",
  JSON.stringify(motd),
)
await shot(page, "motd")
await page.keyboard.press("Escape")
await dialog.waitFor({ state: "detached" })

await openRoom(page, "#announce")
const before = await line(page)
const fresh = `Fresh topic ${Date.now()}`
await page.fill(".composer textarea", `/quote TOPIC #announce :${fresh}`)
await page.keyboard.press("Enter")
check(await until(page, async () => (await line(page)) === fresh), "a new topic shows in the header as soon as it is set", String(await line(page)))
check(await page.evaluate(() => document.querySelector(".stage-title .topic-line")?.hasAttribute("data-fresh") === true), "a new topic flashes once so the change is seen")
await openRoom(page, "#lounge")
await openRoom(page, "#announce")
check(await page.evaluate(() => document.querySelector(".stage-title .topic-line")?.hasAttribute("data-fresh") === false), "switching back to a channel does not flash its topic again")
await page.fill(".composer textarea", `/quote TOPIC #announce :${before}`)
await page.keyboard.press("Enter")
check(await until(page, async () => (await line(page)) === before), "the topic of #announce is back as it was", String(await line(page)))

check(real(problems).length === 0, "the desktop page logs no errors or warnings", real(problems).join(" | "))
await browser.close()

const phone = await openPage({ width: 390, height: 844 }, { hasTouch: true, isMobile: true })
await phone.page.click("[aria-label='Show networks and channels']")
await phone.page.click(".room:has-text('#lounge')")
await phone.page.waitForFunction(() => document.querySelector(".stage-title h1")?.textContent === "#lounge" && document.querySelector(".panes")?.dataset.shown === "chat")
const phoneFit = await phone.page.evaluate(() => {
  const topic = document.querySelector(".stage-title .topic-line").getBoundingClientRect()
  return { right: topic.right, width: innerWidth, height: topic.height, spills: document.documentElement.scrollWidth > innerWidth }
})
check(phoneFit.right <= phoneFit.width && !phoneFit.spills && phoneFit.height >= 24, "on a phone the topic fits the header and is tall enough to tap", JSON.stringify(phoneFit))
await phone.page.locator(".stage-title .topic-line").tap()
const phoneDialog = phone.page.locator("[data-panel='topic']")
const phoneShown = await waitForTopic(phone.page)
  .then(() => true)
  .catch(() => false)
check(phoneShown, "on a phone a tap on the topic opens it in full")
const phoneBox = await phoneDialog.evaluate((panel) => {
  const box = panel.getBoundingClientRect()
  return { left: box.left, right: box.right, width: innerWidth, tooltips: document.querySelectorAll("[data-slot='tooltip-content']").length }
})
check(phoneBox.left >= 0 && phoneBox.right <= phoneBox.width && phoneBox.tooltips === 0, "the phone dialog fits the screen and no tooltip gets in the way", JSON.stringify(phoneBox))
await shot(phone.page, "phone")
await phone.page.keyboard.press("Escape")
await phoneDialog.waitFor({ state: "detached" })
await phone.page.click("[aria-label='Show networks and channels']")
await phone.page.waitForFunction(() => document.querySelector(".panes")?.dataset.shown !== "chat")
const phoneServer = phone.page.locator(".sidebar .network-server").first()
if ((await phoneServer.count()) > 0) {
  await phoneServer.tap({ force: true })
} else {
  await phone.page.locator(".sidebar .network-head").first().tap()
}
await phone.page.waitForFunction(() => document.querySelector(".stage-title h1")?.textContent === "Simnet" && document.querySelector(".panes")?.dataset.shown === "chat")
const phoneMotdLine = await phone.page.evaluate(() => {
  const topic = document.querySelector(".stage-title .topic-line")
  return { text: topic?.textContent, cut: topic === null ? null : topic.scrollWidth > topic.clientWidth }
})
check(phoneMotdLine.text === "Message of the day" && phoneMotdLine.cut === false, "on a phone the message of the day link is never cut short", JSON.stringify(phoneMotdLine))
await phone.page.locator(".stage-title .topic-line").tap()
await phoneDialog.waitFor({ state: "visible", timeout: 3_000 })
const phoneMotd = await phoneDialog.evaluate((panel) => {
  const full = panel.querySelector(".topic-full")
  return { scrolls: full.scrollWidth > full.clientWidth, text: full.textContent.length }
})
check(!phoneMotd.scrolls && phoneMotd.text > 100, "on a phone the message of the day wraps instead of scrolling sideways", JSON.stringify(phoneMotd))
await shot(phone.page, "phone-motd")
check(real(phone.problems).length === 0, "the phone page logs no errors or warnings", real(phone.problems).join(" | "))
await phone.browser.close()

if (failures.length > 0) {
  console.log(`${failures.length} topic checks failed`)
  process.exit(1)
}
console.log("topics check passed")
