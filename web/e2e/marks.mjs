import { baseUrl, dismissPanel, openPage, savePreference, waitForPanel, writeHeaders } from "./browser.mjs"

const shots = process.argv[2] ?? null
const failures = []
const check = (ok, label, detail = "") => {
  console.log(`${ok ? "ok  " : "FAIL"} ${label}${detail === "" ? "" : ` (${detail})`}`)
  if (!ok) {
    failures.push(label)
  }
}

const { browser, context, page, problems } = await openPage({ width: 1280, height: 800 })
const reset = await context.request.patch(new URL("api/preferences", baseUrl).href, { headers: writeHeaders, data: { networkIcons: true } })
if (!reset.ok()) {
  throw new Error(`resetting the setting answered ${reset.status()}`)
}
await page.reload()
await page.waitForSelector(".sidebar .network-row")
const row = () =>
  page.evaluate(() => {
    const head = document.querySelector(".sidebar .network-head")
    const mark = head.querySelector(".network-mark")
    const name = head.querySelector(".network-name")
    const left = (element) => Math.round(element?.getBoundingClientRect().left ?? -1)
    const box = mark?.getBoundingClientRect()
    return {
      mark:
        mark === null ? null : { letter: mark.textContent, image: mark.querySelector("img") !== null, size: `${Math.round(box.width)}x${Math.round(box.height)}`, ink: getComputedStyle(mark).color },
      markLeft: left(mark),
      nameLeft: left(name),
      roomLeft: left(document.querySelector(".sidebar .room .room-name")),
      gap: Math.round(name.getBoundingClientRect().left - (box?.right ?? 0)),
    }
  })

let now = await row()
check(now.mark?.letter === "S" && !now.mark.image && now.mark.size === "16x16", "a network with no website shows the first letter of its name in a 16 pixel tile", JSON.stringify(now.mark))
check(now.markLeft === now.roomLeft && now.gap >= 6 && now.gap <= 10, "the tile lines up with the channel names, and the name follows a small gap after it", JSON.stringify(now))
if (shots !== null) {
  await page.screenshot({ path: `${shots}/marks-letter.png`, clip: { x: 0, y: 0, width: 300, height: 340 } })
}

const jumpMarks = () =>
  page.locator('[data-panel="palette"]').evaluate((node) =>
    Array.from(node.querySelectorAll('[cmdk-item][data-value^="goto-"]'), (item) => {
      const mark = item.querySelector(".network-mark")
      const box = mark?.getBoundingClientRect()
      return mark === null ? null : { letter: mark.textContent, size: `${Math.round(box.width)}x${Math.round(box.height)}`, beforeNetwork: mark.nextElementSibling?.textContent ?? null }
    }),
  )
await page.keyboard.press("Control+k")
await page.locator('[data-panel="palette"] [cmdk-item][data-value^="goto-"]').first().waitFor()
await waitForPanel(page, "palette")
const shown = await jumpMarks()
check(shown.length > 0 && shown.every((mark) => mark?.size === "16x16" && mark.beforeNetwork !== null), "Jump to shows each room's network tile before the network name", JSON.stringify(shown))
await page.keyboard.type("network icons")
await page.getByRole("option", { name: "Show or hide network icons" }).click()
const panel = page.locator("[data-panel='settings']")
await savePreference(page, "networkIcons", false, async () => {
  await panel.getByRole("radio", { name: "Names only" }).click()
  now = await row()
  check(now.mark === null && now.nameLeft === now.roomLeft, "names only takes the tiles away at once, and the names line up with the channels again", JSON.stringify(now))
  await dismissPanel(page, "settings")
})
await page.keyboard.press("Control+k")
await page.locator('[data-panel="palette"] [cmdk-item][data-value^="goto-"]').first().waitFor()
const hidden = await jumpMarks()
check(hidden.length > 0 && hidden.every((mark) => mark === null), "names only also takes the tiles out of Jump to", JSON.stringify(hidden))
await dismissPanel(page, "palette")
await page.reload()
await page.waitForSelector(".sidebar .network-row")
check((await row()).mark === null, "names only is still the choice after a reload")

const phone = await openPage({ width: 390, height: 844 }, { hasTouch: true, isMobile: true })
await phone.page.getByRole("button", { name: "Show networks and channels" }).tap()
await phone.page.waitForFunction(() => document.querySelector(".panes")?.dataset.shown === "start")
await phone.page.locator(".sidebar .network-row").first().waitFor()
check((await phone.page.locator(".sidebar .network-mark").count()) === 0, "another device follows the choice")
await phone.browser.close()

const restored = await context.request.patch(new URL("api/preferences", baseUrl).href, { headers: writeHeaders, data: { networkIcons: true } })
await page.waitForSelector(".sidebar .network-mark")
check(restored.ok(), "turning icons back on from elsewhere brings the tiles back without a reload")

const noise = problems.filter((problem) => !problem.includes("Service Worker registration blocked"))
check(noise.length === 0, "no errors in the console", noise.join(" | "))
await browser.close()

if (failures.length > 0) {
  process.exitCode = 1
} else {
  console.log("marks check passed")
}
