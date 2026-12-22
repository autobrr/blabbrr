import { openPage } from "./browser.mjs"

const shots = process.argv[2] ?? null
const failures = []
const check = (ok, label, detail = "") => {
  console.log(`${ok ? "ok  " : "FAIL"} ${label}${detail === "" ? "" : ` (${detail})`}`)
  if (!ok) {
    failures.push(label)
  }
}

const sendRun = async (page) => {
  for (let tries = 0; tries < 4; tries++) {
    const tag = `run${Date.now().toString(36)}`
    const lines = [`${tag} first`, `${tag} second`, `${tag} third`]
    await page.locator(".composer textarea").fill(lines.join("\n"))
    await page.locator(".composer textarea").press("Enter")
    await page.waitForFunction((lines) => {
      const texts = [...document.querySelectorAll(".row[data-self]:not([data-pending]) .text")].map((text) => text.textContent)
      return lines.every((line) => texts.includes(line))
    }, lines, { timeout: 10_000 })
    const together = await page.evaluate((lines) => {
      const rows = [...document.querySelectorAll(".row")]
      const at = lines.map((line) => rows.findIndex((row) => row.querySelector(".text")?.textContent === line))
      return at.every((index, step) => step === 0 || index === at[step - 1] + 1)
    }, lines)
    if (together) {
      return lines
    }
  }
  return null
}

const measure = (page, lines) =>
  page.evaluate((lines) => {
    const rows = [...document.querySelectorAll(".row")]
    const ours = lines.map((line) => rows.find((row) => row.querySelector(".text")?.textContent === line))
    const before = rows[rows.indexOf(ours[0]) - 1]
    const box = (element) => {
      const rect = element.getBoundingClientRect()
      return { top: rect.top, bottom: rect.bottom, left: rect.left, right: rect.right, height: rect.height, width: rect.width }
    }
    const texts = ours.map((row) => box(row.querySelector(".text")))
    const buttons = (selector) => ours.map((row) => {
      const button = row.querySelector(selector)
      return button === null || getComputedStyle(row.querySelector(".row-actions")).display === "none" ? null : box(button)
    })
    return {
      leads: ours.map((row) => row.dataset.lead !== undefined),
      line: parseFloat(getComputedStyle(ours[1].querySelector(".text")).lineHeight),
      inRun: texts.slice(1).map((text, step) => Math.round(text.top - texts[step].bottom)),
      heights: ours.slice(1).map((row) => Math.round(box(row).height)),
      above: before === undefined ? null : Math.round(box(ours[0].querySelector(".nick")).top - box(before.querySelector(".text") ?? before).bottom),
      buttons: buttons(".row-actions button"),
      menus: buttons(".row-actions .message-more"),
      header: box(ours[0].querySelector(".nick")),
      texts,
      rows: ours.map((row) => box(row)),
    }
  }, lines)

const phone = await openPage({ width: 390, height: 844 }, { hasTouch: true, isMobile: true, deviceScaleFactor: 3 })
await phone.page.getByRole("button", { name: "Show networks and channels" }).tap()
await phone.page.waitForSelector(".panes[data-shown='start']")
await phone.page.locator(".pane-side[data-pane='start'] .room:has-text('#lounge')").tap()
await phone.page.waitForFunction(() => document.querySelector(".stage-title h1")?.textContent === "#lounge" && document.querySelector(".panes")?.dataset.shown === "chat")
const phoneLines = await sendRun(phone.page)
check(phoneLines !== null, "three lines sent in a row show up together")
if (phoneLines !== null) {
  const run = await measure(phone.page, phoneLines)
  check(JSON.stringify(run.leads) === "[true,false,false]", "only the first line of a run carries the name and time", JSON.stringify(run.leads))
  check(run.inRun.every((gap) => gap >= 2 && gap <= 6), "on a phone, lines in a run sit close together, a few pixels apart", `${run.inRun.join(", ")} px between lines`)
  check(run.heights.every((height) => height <= run.line + 6), "a one-line message in a run is only as tall as its text, not as tall as its reply button", `${run.heights.join(", ")} px for a ${run.line} px line`)
  check(run.above !== null && run.above >= 10 && run.above >= 2 * Math.max(...run.inRun), "a new speaker still starts after a clear gap, at least twice the gap inside a run", `${run.above} px above the run`)
  const targets = run.buttons
  const sized = (buttons) => buttons.every((target) => target !== null && target.width >= 44 && target.height >= 24)
  const sizes = (buttons) => JSON.stringify(buttons.map((target) => target && `${target.width}x${target.height}`))
  const apart = targets.every((target, step) => step === 0 || target.top >= targets[step - 1].bottom)
  const inside = targets.every((target, step) => target.top >= run.rows[step].top - 0.5 && target.bottom <= run.rows[step].bottom + 0.5)
  check(sized(targets), "every line in the run keeps a reply button at least 44 pixels wide and 24 tall", sizes(targets))
  check(run.menus.every(menu => !menu || menu.width <= 1), "the menu takes no reading space", sizes(run.menus))
  check(targets[0].bottom <= run.texts[0].top + 2 && targets[0].top <= run.header.top, "the first reply sits beside the nickname")
  check(run.texts.every((text, i) => text.right > targets[i].left + 20), "each message gets the space under Reply")
  check(apart && inside, "the reply buttons of neighbouring lines never overlap, and each stays on its own line", JSON.stringify(targets.map((target) => target && [Math.round(target.top), Math.round(target.bottom)])))
  const wrapped = "A longer message " + "with words to wrap ".repeat(10) + "at the end."
  await phone.page.locator(".composer textarea").fill(wrapped)
  await phone.page.keyboard.press("Enter")
  const followup = phone.page.locator("article.row[data-self]:not([data-pending])", { hasText: wrapped })
  await followup.waitFor()
  for (const width of [320, 390]) {
    await phone.page.setViewportSize({ width, height: 844 })
    const fit = await followup.evaluate(row => {
      const button = row.querySelector(".row-actions button").getBoundingClientRect()
      const range = document.createRange()
      range.selectNodeContents(row.querySelector(".text"))
      const [first, ...rest] = range.getClientRects()
      return first.right <= button.left && first.top < button.bottom && rest.some(line => line.top >= button.bottom && line.right > button.left)
    })
    check(fit, "only the first line makes room for Reply at " + width + "px")
  }
  await phone.page.locator(".row", { hasText: phoneLines[1] }).locator(".row-actions button").first().tap()
  const answering = await phone.page.locator(".reply-bar", { hasText: phoneLines[1] }).isVisible()
  check(answering, "tapping the reply button of a line in the middle of a run starts a reply to that line")
  const fit = await phone.page.evaluate(() => {
    const right = (selector) => document.querySelector(selector)?.getBoundingClientRect().right ?? null
    const composer = document.querySelector(".composer")
    const bar = document.querySelector(".reply-bar").getBoundingClientRect()
    return { screen: innerWidth, send: right(".composer .send"), bar: right(".reply-bar"), spill: composer.scrollWidth - composer.clientWidth, preview: Math.round(document.querySelector(".reply-bar-main").getBoundingClientRect().width / bar.width * 100) }
  })
  check(fit.preview >= 60, "while replying on a phone, the preview of the message keeps most of the bar's width", `${fit.preview}% of the bar`)
  check(fit.send !== null && fit.send <= fit.screen && fit.bar !== null && fit.bar <= fit.screen && fit.spill <= 0, "while replying on a phone, the reply bar and the send button fit on the screen", JSON.stringify(fit))
  const nameOnly = phone.page.locator(".reply-bar").getByRole("radio", { name: "Name only" })
  await nameOnly.tap()
  const choice = await phone.page.locator(".reply-bar").evaluate((bar) => ({
    checked: [...bar.querySelectorAll("[role='radio']")].filter((radio) => radio.getAttribute("aria-checked") === "true").map((radio) => radio.textContent),
    tall: Math.min(...[...bar.querySelectorAll("[role='radio']")].map((radio) => radio.getBoundingClientRect().height)),
  }))
  check(JSON.stringify(choice.checked) === JSON.stringify(["Name only"]) && choice.tall >= 36, "the quote choice is one clear choice of three, easy to tap", JSON.stringify(choice))
  if (shots !== null) {
    await phone.page.locator(".row", { hasText: phoneLines[0] }).scrollIntoViewIfNeeded()
    await phone.page.screenshot({ path: `${shots}/runs-phone.png` })
  }
}

const desk = await openPage({ width: 1280, height: 800 })
await desk.page.click(".room:has-text('#lounge')")
await desk.page.waitForFunction(() => document.querySelector(".stage-title h1")?.textContent === "#lounge")
const deskLines = await sendRun(desk.page)
check(deskLines !== null, "on a desktop, three lines sent in a row show up together")
if (deskLines !== null) {
  const run = await measure(desk.page, deskLines)
  check(run.inRun.every((gap) => gap <= 3) && run.buttons.every((button) => button === null), "on a desktop, runs keep their spacing and the reply button only appears on hover", JSON.stringify({ gaps: run.inRun, buttons: run.buttons.map((button) => button !== null) }))
}

const noise = [...phone.problems, ...desk.problems].filter((problem) => !problem.includes("Service Worker registration blocked"))
check(noise.length === 0, "the console stays clean", noise.join(" | "))
await phone.browser.close()
await desk.browser.close()
console.log(failures.length === 0 ? "runs check passed" : `runs check failed: ${failures.length}`)
process.exit(failures.length === 0 ? 0 : 1)
