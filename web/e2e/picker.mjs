import { openPage } from "./browser.mjs"

const shots = process.argv[2] ?? null
const failures = []
const check = (ok, label, detail = "") => {
  console.log(`${ok ? "ok  " : "FAIL"} ${label}${detail === "" ? "" : ` (${detail})`}`)
  if (!ok) {
    failures.push(label)
  }
}

const { browser, page, problems } = await openPage({ width: 1280, height: 800 })
const settled = () =>
  page.evaluate(() =>
    Promise.allSettled(
      document
        .getAnimations()
        .filter((animation) => Number.isFinite(animation.effect?.getComputedTiming().endTime ?? Infinity))
        .map((animation) => animation.finished),
    ),
  )
const geometry = () =>
  page.evaluate(() => {
    const picker = document.querySelector("[data-panel='appearance']")
    const list = picker.querySelector("[cmdk-list]")
    const top = list.getBoundingClientRect().top - list.scrollTop
    const rows = [...picker.querySelectorAll("[cmdk-item]")].slice(0, 14)
    return {
      list: Math.round(list.getBoundingClientRect().top),
      rows: rows.map((row) => `${Math.round(row.getBoundingClientRect().top - top)}+${Math.round(row.getBoundingClientRect().height)}`).join(" "),
      font: getComputedStyle(rows[0]).fontFamily,
    }
  })
const page_ = () => page.evaluate(() => ({ theme: document.documentElement.dataset.theme, font: getComputedStyle(document.body).fontFamily }))
const selected = () => page.evaluate(() => document.querySelector("[data-panel='appearance'] [cmdk-item][data-selected='true']")?.getAttribute("data-value"))

const trigger = page.locator("button[aria-label='Change the theme']")
await trigger.focus()
await trigger.press("Enter")
const items = page.locator("[data-panel='appearance'] [cmdk-item]")
await items.first().waitFor()
await settled()
check(await page.locator("[data-panel='appearance'] [cmdk-input]").evaluate((field) => document.activeElement === field), "the theme filter has focus on desktop")
const start = await geometry()
const ids = (await items.evaluateAll((rows) => rows.map((row) => row.getAttribute("data-value")))).slice(1, 14)

const moved = []
const tried = []
const fonts = new Set()
for (const id of ids) {
  const row = page.locator(`[data-panel='appearance'] [cmdk-item][data-value='${id}']`)
  await row.scrollIntoViewIfNeeded()
  const box = await row.boundingBox()
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2, { steps: 4 })
  const shown = await page
    .waitForFunction((wanted) => document.documentElement.dataset.theme === wanted, id, { timeout: 4_000 })
    .then(
      () => true,
      () => false,
    )
  await page.evaluate(() => document.fonts.ready)
  await page.waitForTimeout(150)
  await settled()
  if (shown) {
    tried.push(id)
  }
  fonts.add((await page_()).font)
  const now = await geometry()
  if (now.list !== start.list || now.rows !== start.rows || now.font !== start.font) {
    moved.push(`${id}: ${JSON.stringify(now)}`)
  }
}
check(tried.length === ids.length, "pointing at a theme still tries it on", `${tried.length} of ${ids.length}: missing ${ids.filter((id) => !tried.includes(id)).join(" ")}`)
check(fonts.size > 1, "the themes tried on bring their own fonts to the page", [...fonts].join(" | "))
check(moved.length === 0, "trying themes on never moves a row of the picker or changes its font", moved.slice(0, 3).join(" ; "))

const accented = page.locator("[data-panel='appearance'] [cmdk-item][data-value='catppuccin']")
await accented.scrollIntoViewIfNeeded()
const box = await accented.boundingBox()
await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2, { steps: 4 })
await page.waitForFunction(() => document.documentElement.dataset.theme === "catppuccin", null, { timeout: 4_000 }).catch(() => {})
await page.waitForTimeout(300)
const seen = []
for (let sample = 0; sample < 30; sample++) {
  seen.push(`${await selected()}/${(await page_()).theme}`)
  await page.mouse.move(box.x + box.width / 2 + (sample % 2), box.y + box.height / 2)
  await page.waitForTimeout(50)
}
const distinct = [...new Set(seen)]
check(distinct.length === 1 && distinct[0] === "catppuccin/catppuccin", "a theme with accent colours stays tried on while the pointer rests on it", distinct.join(" "))
const swatches = await page.locator("[data-panel='appearance'] [aria-label^='Accent colour of']").count()
check(swatches === 1, "its accent colours show above the list")
if (shots !== null) {
  await page.screenshot({ path: `${shots}/picker-accents.png` })
}

await page.keyboard.press("Escape")
await page.waitForSelector("[data-panel='appearance']", { state: "detached" })
const returned = await trigger.and(page.locator(":focus")).waitFor({ timeout: 2000 }).then(() => true, () => false)
check(returned, "Escape returns focus to Change the theme")
check((await page_()).theme === "blabbrr", "leaving the picker puts the theme in use back", (await page_()).theme)

const noise = problems.filter((problem) => !problem.includes("Service Worker registration blocked"))
check(noise.length === 0, "no errors in the console", noise.join(" | "))
await browser.close()

if (failures.length > 0) {
  process.exitCode = 1
} else {
  console.log("picker check passed")
}
