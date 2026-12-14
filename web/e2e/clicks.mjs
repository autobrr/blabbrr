import { baseUrl, dismissPanel, openPage, openSettings, savePreference, writeHeaders } from "./browser.mjs"

const shots = process.argv[2] ?? null
const failures = []
const check = (ok, label, detail = "") => {
  console.log(`${ok ? "ok  " : "FAIL"} ${label}${detail === "" ? "" : ` (${detail})`}`)
  if (!ok) {
    failures.push(label)
  }
}

const { browser, context, page, problems } = await openPage({ width: 1440, height: 900 })
const reset = await context.request.patch(new URL("api/preferences", baseUrl).href, { headers: writeHeaders, data: { networkClick: "messages" } })
if (!reset.ok()) {
  throw new Error(`resetting the setting answered ${reset.status()}`)
}
await page.reload()
await page.waitForSelector(".sidebar .network-row")
const title = () => page.evaluate(() => document.querySelector(".stage-title h1")?.textContent)
const look = async () => {
  await page.waitForFunction(() => document.getAnimations().every((animation) => animation.playState !== "running"), null, { timeout: 2_000 }).catch(() => {})
  return page.evaluate(() => {
    const row = document.querySelector(".sidebar .network-row")
    const head = row.querySelector(".network-head")
    const extra = row.querySelector(".network-server, .network-join")
    const left = (element) => Math.round(element?.getBoundingClientRect().left ?? -1)
    return {
      mode: head.dataset.mode ?? "messages",
      fold: row.querySelector(".network-fold") !== null,
      expanded: head.getAttribute("aria-expanded"),
      extra: extra !== null, current: head.getAttribute("aria-current"),
      options: getComputedStyle(row.querySelector(".network-menu")).opacity,
      nameLeft: left(head.querySelector(".network-mark") ?? head.querySelector(".network-name")),
      roomLeft: left(document.querySelector(".sidebar .room .room-name")),
    }
  })
}

await page.click(".room:has-text('#help')")
await page.waitForFunction(() => document.querySelector(".stage-title h1")?.textContent === "#help")
let now = await look()
check(now.mode === "messages" && now.fold && !now.extra && now.nameLeft === now.roomLeft, "at first the name opens server messages beside its own fold button", JSON.stringify(now))
await page.locator(".sidebar .network-head").click()
check((await title()) === "Simnet", "clicking the name opens the server messages", await title())
await page.click(".room:has-text('#help')")

await page.keyboard.press("Control+k")
await page.keyboard.type("network name")
await page.getByRole("option", { name: "Choose what clicking a network’s name does" }).click()
const panel = page.locator("[data-panel='settings']")
await panel.locator(".settings-section[data-section='interface']").waitFor()
await savePreference(page, "networkClick", "fold", async () => {
  await panel.getByRole("radio", { name: "Collapses its channels" }).click()
  now = await look()
  check(now.mode === "fold" && !now.fold && now.expanded === "true", "the palette finds the setting, and choosing to collapse changes the row at once", JSON.stringify(now))
  if (shots !== null) {
    await panel.screenshot({ path: `${shots}/clicks-setting.png` })
  }
  await dismissPanel(page, "settings")
})

now = await look()
check(now.nameLeft === now.roomLeft, "the network name still lines up with its channels", JSON.stringify(now))
await page.mouse.move(700, 450)
now = await look()
check(!now.extra && now.options === "1", "the network menu is always available without a separate server button", JSON.stringify(now))
await page.locator(".sidebar .network-head").click()
now = await look()
check(now.expanded === "false" && (await title()) === "#help", "clicking the name collapses the channels and leaves the chat where it was", JSON.stringify({ ...now, title: await title() }))
await page.locator(".sidebar .network-head").click()
await page.locator(".sidebar .network-row").hover()
now = await look()
check(!now.extra && now.options === "1", "hovering adds no other buttons")
await page.getByRole("button", { name: "Simnet options" }).click()
await page.getByRole("menuitem", { name: "Open server messages" }).click()
now = await look()
check((await title()) === "Simnet" && now.current === "page", "the menu opens server messages and highlights the network")
if (shots !== null) {
  await page.screenshot({ path: `${shots}/clicks-fold.png`, clip: { x: 0, y: 0, width: 300, height: 340 } })
}
await page.click(".room:has-text('#help')")

await page.reload()
await page.waitForSelector(".sidebar .network-row")
check((await look()).mode === "fold", "the choice is still there after a reload")

const phone = await openPage({ width: 390, height: 844 }, { hasTouch: true, isMobile: true })
await phone.page.getByRole("button", { name: "Show networks and channels" }).tap()
await phone.page.waitForFunction(() => document.querySelector(".panes")?.dataset.shown === "start")
const handset = await phone.page.evaluate(() => {
  const head = document.querySelector(".sidebar .network-head")
  const extra = document.querySelector(".sidebar .network-server, .sidebar .network-join")
  return { mode: head?.dataset.mode, height: Math.round(head?.getBoundingClientRect().height ?? 0), extra: extra !== null, menu: !!document.querySelector(".sidebar .network-menu") }
})
check(handset.mode === "fold" && handset.height >= 44 && !handset.extra && handset.menu, "a phone keeps the large fold target and only the network menu", JSON.stringify(handset))
await phone.browser.close()

await openSettings(page, "interface")
await savePreference(page, "networkClick", "messages", () => panel.getByRole("radio", { name: "Opens server messages" }).click())
await dismissPanel(page, "settings")
now = await look()
check(now.mode === "messages" && now.fold, "choosing server messages again brings the fold button back", JSON.stringify(now))

const noise = problems.filter((problem) => !problem.includes("Service Worker registration blocked"))
check(noise.length === 0, "no errors in the console", noise.join(" | "))
await browser.close()

if (failures.length > 0) {
  process.exitCode = 1
} else {
  console.log("clicks check passed")
}
