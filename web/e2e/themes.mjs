import { layout } from "../src/core/presentation/layout.ts"
import { themesWithTheirOwnFont } from "../scripts/themes/compile.mjs"
import { openPage, renderedFonts } from "./browser.mjs"

const shots = process.argv.slice(2).find((arg) => !arg.startsWith("--")) ?? null
const phone = process.argv.includes("--phone")
const { browser, page, problems } = await openPage(phone ? { width: 390, height: 844 } : { width: 1280, height: 800 }, phone ? { hasTouch: true, isMobile: true } : {})
const failures = []
const check = (ok, label, detail = "") => {
  if (!ok) {
    console.log(`FAIL ${label}${detail === "" ? "" : ` (${detail})`}`)
    failures.push(label)
  }
}

const pictured = new Set(["blabbrr", "catppuccin", "nord", "dracula", "napster", "phosphor", "minimal", "cs-office", "autobrr"])

const pairs = [
  ["text", "--foreground", "--background", 4.5],
  ["quiet text", "--quiet-ink", "--background", 3],
  ["accent text", "--accent-ink", "--background", 3],
  ["main button", "--primary-foreground", "--primary", 3],
  ["panels", "--popover-foreground", "--popover", 4.5],
  ["failed line", "--danger-ink", "--background", 3],
  ["sidebar text", "--sidebar-foreground", "--sidebar", 4.5],
  ["read room", "--room-read", "--sidebar", 4.5],
  ["unread room", "--room-unread", "--sidebar", 4.5],
  ["room detail", "--room-detail", "--sidebar", 4.5],
]

const weakByDesign = new Set(["kanagawa-wave dark: sidebar text", "kanagawa-wave dark: sidebar quiet text"])

const painted = [
  ["open channel", ".room[aria-current='page']", 3],
  ["pressed muted room", ".sidebar .room[data-muted]:active", 4.5],
  ["mention badge", ".sidebar .badge-mention", 4.5],
  ["send button", ".send", 3],
]

const first = await page.evaluate(() => JSON.parse(localStorage.getItem("snug.paint") ?? "null"))
check(first?.theme === "blabbrr" && first.scheme === "light dark", "a first visit shows blabbrr's own theme and follows the system", JSON.stringify(first))

const palette = page.locator("button[aria-label='Change the theme']")
if (await palette.evaluate((button) => button.closest("[inert]") !== null)) {
  await page.click("button[aria-label='Show networks and channels']")
  await page.waitForFunction(() => document.querySelector(".panes")?.dataset.shown === "start")
}
await palette.click()
await page.waitForSelector("[data-panel='appearance'] [cmdk-item]")
const catalog = await page.locator("[data-panel='appearance'] [cmdk-item]").evaluateAll((items) => items.map((item) => ({ id: item.getAttribute("data-value"), only: /(light|dark) only/.exec(item.textContent)?.[1] ?? null })))
check(catalog.length >= 52, "the picker lists every theme", `${catalog.length} themes`)
const settled = () =>
  page.waitForFunction(
    () => document.getAnimations().every((animation) =>
      !Number.isFinite(animation.effect?.getComputedTiming().endTime ?? Infinity) ||
      (!animation.pending && (animation.playState === "finished" || animation.playState === "idle")),
    ),
    null,
    { timeout: 5000 },
  )
await settled()
if (shots !== null) {
  await page.screenshot({ path: `${shots}/picker${phone ? "-phone" : ""}.png` })
}
const kept = () => page.evaluate(() => ({ shown: document.documentElement.dataset.theme, kept: JSON.parse(localStorage.getItem("snug.theme") ?? "null")?.theme ?? "blabbrr" }))
if (phone) {
  const typing = await page.evaluate(() => document.activeElement?.tagName === "INPUT")
  check(!typing, "the picker opens on a phone without calling up the keyboard")
  await page.locator("[data-panel='appearance'] [cmdk-item][data-value='nord']").tap()
  await page.waitForFunction(() => document.documentElement.dataset.theme === "nord")
  const tapped = await kept()
  const open = await page.locator("[data-panel='appearance'][data-state='open']").count()
  check(tapped.kept === "nord" && open === 1, "a tap keeps the theme and leaves the list open for the next one", JSON.stringify(tapped))
  await page.locator("[data-panel='appearance'] [cmdk-input]").tap()
  await page.keyboard.press("ArrowDown")
  await page.waitForFunction(() => document.documentElement.dataset.theme !== "nord")
  await page.locator("[data-panel='appearance'] button", { hasText: "Done" }).tap()
  await page.waitForSelector("[data-panel='appearance']", { state: "detached" })
  await page.waitForFunction(() => document.documentElement.dataset.theme === "nord", null, { timeout: 5000 }).catch(() => {})
  const done = await kept()
  check(done.shown === "nord" && done.kept === "nord", "Done closes the picker, ends a try-on and the kept theme stays", JSON.stringify(done))
  await palette.tap()
  const picker = page.locator('[data-panel="appearance"]')
  const trial = picker.locator('[cmdk-item][data-value="dracula"]')
  let requests = 0
  const sheet = "**/themes/dracula.css"
  await page.route(sheet, async (route) => {
    if (++requests === 1) {
      await page.evaluate(() => document.querySelector('link[data-theme-sheet="dracula"]').dispatchEvent(new Event("error")))
    }
    await route.continue()
  })
  await trial.tap()
  await trial.getByText(/could not be loaded/).waitFor()
  await page.waitForTimeout(layout.themePreviewMs * 2)
  const failed = await kept()
  check(requests === 1 && failed.shown === "nord" && failed.kept === "nord", "a failed tap keeps the saved theme until a retry", JSON.stringify({ requests, ...failed }))
  await trial.tap()
  await page.waitForFunction(() => document.documentElement.dataset.theme === "dracula")
  check((await kept()).kept === "dracula", "retrying the failed theme saves the choice")
  await page.unroute(sheet)
  await picker.locator('[cmdk-item][data-value="napster"]').tap()
  await page.waitForFunction(() => document.documentElement.dataset.theme === "napster")
  await picker.getByRole("button", { name: "Done" }).tap()
  await picker.waitFor({ state: "detached" })
  await palette.tap()
  await picker.locator("[cmdk-item]").first().waitFor()
  await settled()
  const reopened = await kept()
  check(reopened.shown === "napster" && reopened.kept === "napster", "reopening the picker preserves a locked scheme", JSON.stringify(reopened))
  check(!await picker.locator("[cmdk-input]").evaluate(node => document.activeElement === node), "reopening a single-scheme theme on touch keeps the keyboard closed")
  await picker.getByRole("button", { name: "Done" }).tap()
  await picker.waitFor({ state: "detached" })
  await page.keyboard.press("Escape")
  await page.waitForFunction(() => {
    const panes = document.querySelector(".panes")
    return panes === null || (panes.dataset.shown === "chat" && Math.abs(document.querySelector(".pane-chat").getBoundingClientRect().left) < 1)
  })
} else {
  await page.keyboard.press("ArrowDown")
  await page.waitForFunction(() => document.documentElement.dataset.theme !== "blabbrr")
  const tried = await kept()
  check(tried.shown !== "blabbrr" && tried.kept === "blabbrr", "moving through the list tries a theme on without keeping it", JSON.stringify(tried))
  await page.keyboard.press("Escape")
  await page.waitForSelector("[data-panel='appearance']", { state: "detached" })
  const back = await page.evaluate(() => document.documentElement.dataset.theme)
  check(back === "blabbrr", "leaving the picker puts the kept theme back", back)
}

const show = async (theme, mode) => {
  await page.evaluate(
    async ({ theme, mode }) => {
      const value = JSON.stringify({ theme, mode, variations: {} })
      localStorage.setItem("snug.theme", value)
      window.dispatchEvent(new StorageEvent("storage", { key: "snug.theme", newValue: value }))
      const deadline = performance.now() + 5000
      while (document.documentElement.dataset.theme !== theme && performance.now() < deadline) {
        await new Promise((resolve) => setTimeout(resolve, 10))
      }
      await document.fonts.ready
      await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)))
    },
    { theme, mode },
  )
  await settled()
}

const measure = (list) =>
  page.evaluate(async ({ list, painted }) => {
    const probe = document.createElement("span")
    document.querySelector(".stage").append(probe)
    const side = document.createElement("span")
    ;(document.querySelector(".sidebar") ?? document.body).append(side)
    const context = new OffscreenCanvas(1, 1).getContext("2d", { willReadFrequently: true })
    const rgb = (element, value, under) => {
      element.style.color = value
      const colour = getComputedStyle(element).color
      context.clearRect(0, 0, 1, 1)
      if (under !== undefined) {
        context.fillStyle = `rgb(${under.join(" ")})`
        context.fillRect(0, 0, 1, 1)
      }
      context.fillStyle = colour
      context.fillRect(0, 0, 1, 1)
      return [...context.getImageData(0, 0, 1, 1).data].slice(0, 3)
    }
    const luminance = ([red, green, blue]) => {
      const linear = [red, green, blue].map((channel) => (channel / 255 <= 0.04045 ? channel / 255 / 12.92 : ((channel / 255 + 0.055) / 1.055) ** 2.4))
      return 0.2126 * linear[0] + 0.7152 * linear[1] + 0.0722 * linear[2]
    }
    const contrast = (a, b) => {
      const [light, dark] = [luminance(a), luminance(b)].sort((x, y) => y - x)
      return (light + 0.05) / (dark + 0.05)
    }
    const root = getComputedStyle(document.documentElement)
    const results = list.map(([label, ink, paper, floor]) => {
      const under = rgb(probe, `var(${paper})`, rgb(probe, "var(--background)"))
      return { label, floor, ratio: contrast(rgb(probe, `var(${ink})`, under), under) }
    })
    const paper = rgb(probe, "var(--background)")
    const nick = document.querySelector(".row[data-lead]:not([data-self]) > .nick")
    if (nick !== null) {
      results.push({ label: "nick colour", floor: 3, ratio: contrast(rgb(probe, getComputedStyle(nick).color, paper), paper) })
    }
    const stamp = document.querySelector(".row[data-lead] > time")
    if (stamp !== null) {
      results.push({ label: "timestamp", floor: 3, ratio: contrast(rgb(probe, getComputedStyle(stamp).color, paper), paper) })
    }
    const sidePaper = rgb(side, "var(--sidebar)", paper)
    results.push({ label: "sidebar quiet text", floor: 3, ratio: contrast(rgb(side, "var(--quiet-ink)", sidePaper), sidePaper) })
    results.push({ label: "sidebar accent text", floor: 3, ratio: contrast(rgb(side, "var(--accent-ink)", sidePaper), sidePaper) })
    for (const [label, selector, floor] of painted) {
      const element = document.querySelector(selector)
      if (element !== null) {
        const style = getComputedStyle(element)
        const under = rgb(probe, style.backgroundColor, sidePaper)
        results.push({ label, floor, ratio: contrast(rgb(probe, style.color, under), under) })
      }
    }
    probe.remove()
    side.remove()
    const topEdge = (() => {
      let element = document.elementFromPoint(innerWidth / 2, 4)
      while (element !== null && !["fixed", "sticky"].includes(getComputedStyle(element).position)) {
        element = element.parentElement
      }
      if (element === null) {
        return "nothing pinned at the top edge"
      }
      const box = element.getBoundingClientRect()
      const style = getComputedStyle(element)
      const ink = document.createElement("canvas").getContext("2d")
      ink.fillStyle = style.backgroundColor
      ink.fillRect(0, 0, 1, 1)
      const alpha = ink.getImageData(0, 0, 1, 1).data[3] / 255
      if (box.width < innerWidth * 0.9 || box.height <= 10) {
        return `the pinned ${element.className} is ${Math.round(box.width)} by ${Math.round(box.height)} px`
      }
      if (alpha < 0.75 || Number(style.opacity) < 0.1 || style.backdropFilter !== "none") {
        return `the pinned ${element.className} is see-through (alpha ${alpha.toFixed(2)})`
      }
      return null
    })()
    const stacks = [document.body, document.querySelector(".brand")].map((element) => getComputedStyle(element).fontFamily).join(", ")
    const served = Array.from(stacks.matchAll(/"([^"]+ Variable)"/g), ([, family]) => family).filter((family) => family !== "Segoe UI Variable")
    const loaded = await Promise.all(served.map((family) => document.fonts.load(`16px "${family}"`)))
    return {
      results,
      served: served.length,
      missing: served.filter((_, index) => loaded[index].length === 0),
      background: root.getPropertyValue("--background").trim(),
      topEdge,
      scheme: getComputedStyle(document.documentElement).colorScheme,
      pinned: (() => {
        const box = document.querySelector(".scroller")
        return box === null ? null : Math.abs(box.scrollTop)
      })(),
    }
  }, { list, painted })

let worst = { ratio: Infinity }
let served = 0
let stuck = 0
const fonts = await renderedFonts(page)
const drawn = async () => ({ text: await fonts.family(".stage-title .stage-where"), heading: await fonts.family(".stage-title h1"), name: await fonts.family(".brand") })
await show("blabbrr", "dark")
const shared = await drawn()
check(/^Recursive/.test(shared.name) && shared.text !== shared.name && shared.heading === shared.text, "blabbrr's own theme keeps Recursive for its name only", JSON.stringify(shared))
const casual = await page.evaluate(() => [".brand", ".stage-title h1"].map((selector) => getComputedStyle(document.querySelector(selector)).fontVariationSettings))
check(casual[0] === '"CASL" 1' && casual[1] === "normal", "only the blabbrr name uses the casual shapes", casual.join(", "))
const ownFont = new Set()
const weak = []
for (const theme of catalog) {
  for (const mode of ["light", "dark"]) {
    if (stuck >= 2 || (theme.only !== null && theme.only !== mode)) {
      continue
    }
    await show(theme.id, mode)
    const applied = await page.evaluate(() => document.documentElement.dataset.theme)
    check(applied === theme.id, `${theme.id} applies`, `the page shows ${applied}`)
    stuck += applied === theme.id ? 0 : 1
    if (!phone) {
      await page.locator(".sidebar .room[data-muted]").first().hover()
      await page.mouse.down()
    }
    const facts = await measure(pairs)
    if (!phone) {
      check(facts.results.some((result) => result.label === "pressed muted room"), "the muted room was pressed", theme.id)
      await page.mouse.move(0, 0)
      await page.mouse.up()
    }
    check(facts.scheme === mode, `${theme.id} ${mode} sets the ${mode} scheme`, facts.scheme)
    check(facts.background !== "", `${theme.id} ${mode} has a background`, facts.background)
    check(!phone || facts.topEdge === null, `${theme.id} ${mode} gives the iPhone an opaque bar to colour the status bar with, so iOS draws no blur there`, facts.topEdge ?? "")
    check(facts.pinned === null || facts.pinned < 2, `${theme.id} ${mode} keeps the timeline at the newest line`, `${facts.pinned}px off`)
    check(facts.missing.length === 0, `${theme.id} ${mode} gets its fonts from blabbrr`, facts.missing.join(", "))
    served += facts.served > 0 ? 1 : 0
    const now = await drawn()
    if (themesWithTheirOwnFont.has(theme.id)) {
      ownFont.add(theme.id)
      check(now.heading === now.text && now.name === now.text, `${theme.id} ${mode} keeps its own font, headings and name included`, JSON.stringify(now))
    } else {
      check(JSON.stringify(now) === JSON.stringify(shared), `${theme.id} ${mode} shows the shared fonts`, JSON.stringify(now))
    }
    for (const result of facts.results) {
      if (result.ratio < worst.ratio) {
        worst = { ...result, theme: theme.id, mode }
      }
      if (result.ratio < result.floor && !weakByDesign.has(`${theme.id} ${mode}: ${result.label}`)) {
        weak.push(`${theme.id} ${mode}: ${result.label} ${result.ratio.toFixed(2)} (needs ${result.floor})`)
      }
    }
    if (shots !== null && pictured.has(theme.id)) {
      await page.mouse.move(640, 5)
      await page.screenshot({ path: `${shots}/${theme.id}-${mode}${phone ? "-phone" : ""}.png` })
    }
  }
}
await fonts.close()
check(ownFont.size === themesWithTheirOwnFont.size, "every theme with its own font is in the picker", [...ownFont].join(" "))
check(stuck < 2, "a theme chosen elsewhere reaches this page", "stopped after two themes did not apply")
console.log(`${catalog.length} themes checked, ${served} theme and mode pairs use a font that blabbrr serves`)
console.log(`lowest contrast: ${worst.label} in ${worst.theme} ${worst.mode}, ${worst.ratio.toFixed(2)}`)
check(weak.length === 0, "every colour pair is readable", weak.join("; "))

await show("nord", "dark")
const look = () =>
  page.evaluate(() => {
    const root = getComputedStyle(document.documentElement)
    return {
      theme: document.documentElement.dataset.theme,
      scheme: root.colorScheme,
      asked: document.querySelector('meta[name="color-scheme"]')?.getAttribute("content"),
      paper: root.getPropertyValue("--background").trim(),
      app: document.querySelector(".row[data-row]") !== null,
    }
  })
const warm = await look()
const beforeTheColdLoad = problems.length
await page.route("**/*", (route) => (route.request().resourceType() === "script" ? route.abort() : route.continue()))
await page.reload({ waitUntil: "load" })
const cold = await look()
check(
  !cold.app && cold.theme === "nord" && cold.asked === "dark" && cold.paper === warm.paper && cold.paper !== "",
  "a reload paints the kept theme before the app has loaded",
  JSON.stringify(cold),
)
await page.unroute("**/*")
problems.length = beforeTheColdLoad
await page.reload()
await page.waitForSelector(".row[data-row]", { timeout: 15_000 })
const again = await look()
check(again.theme === "nord" && again.scheme === "dark", "the kept theme is still there after a reload", JSON.stringify(again))

await show("blabbrr", "system")
const real =problems.filter((problem) => !problem.includes("Service Worker registration blocked"))
check(real.length === 0, "no console errors", real.slice(0, 5).join(" | "))
await browser.close()
console.log(failures.length === 0 ? `theme${page.viewportSize().width === 390 ? " --phone" : ""} check passed` : `theme check failed: ${failures.length}`)
process.exit(failures.length === 0 ? 0 : 1)
