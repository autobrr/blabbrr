import assert from "node:assert/strict"

import { chatFonts, chatFontPanel } from "../src/core/presentation/chatFont.ts"
import { dismissPanel, openSettings, renderedFonts } from "./browser.mjs"

const long = "The ferry leaves at 0700 on weekdays, 1130 on Saturdays; bring a coat, some lunch and a map. ".repeat(5).trim()
const styled = [{ text: "Run " }, { text: "make parity", mono: true }, { text: " before " }, { text: "every", bold: true }, { text: " release", italic: true }]

export const fontLines = (messages) => messages.map((message) => {
  if (message.id === 81) return { ...message, text: "Smørbrød, naïve café, Ελληνικά, Привет, 你好 🦀 → 0O1lI" }
  if (message.id === 82) return { ...message, text: long }
  if (message.id === 84) return { ...message, text: "Line 84 on the map stops at the ferry terminal. My train arrives at 10:35. Shall we meet at the café by the station? I can help carry the boxes of books to the library." }
  if (message.id === 83) return { ...message, text: styled.map((span) => span.text).join(""), style: styled }
  return message
})

const looks = [
  { theme: "meridian", mode: "light" },
  { theme: "meridian", mode: "dark" },
  { theme: "catppuccin", mode: "dark", variation: "peach" },
  { theme: "napster", mode: "light" },
  { theme: "the-matrix", mode: "dark" },
  { theme: "perpetuity", mode: "light" },
]
const sizes = ["small", "default", "large", "larger"]

const places = {
  message: '.scroller .row[data-row="m84"] .text',
  mono: '.scroller .row[data-row="m83"] .irc[data-mono]',
  sidebar: '.sidebar .room[aria-current="page"]',
  nick: '.scroller .row[data-lead] > .nick',
}

async function composerFamily(page) {
  const session = await page.context().newCDPSession(page)
  try {
    await session.send("DOM.enable")
    await session.send("CSS.enable")
    const { root } = await session.send("DOM.getDocument", { depth: -1, pierce: true })
    const all = (node) => [node, ...[...node.children ?? [], ...node.shadowRoots ?? []].flatMap(all)]
    const field = all(root).find((node) => node.nodeName === "TEXTAREA")
    const drawn = []
    for (const node of all(field).slice(1).filter((node) => node.nodeType === 1)) {
      drawn.push(...(await session.send("CSS.getPlatformFontsForNode", { nodeId: node.nodeId })).fonts)
    }
    const [most] = drawn.sort((a, b) => b.glyphCount - a.glyphCount)
    assert(most, "No font rendered in the composer")
    return most.familyName
  } finally {
    await session.detach()
  }
}

async function families(page) {
  await page.evaluate(() => document.fonts.ready)
  const fonts = await renderedFonts(page)
  try {
    const seen = { composer: await composerFamily(page) }
    for (const [place, selector] of Object.entries(places)) seen[place] = await fonts.family(selector)
    return seen
  } finally {
    await fonts.close()
  }
}

async function previewFamily(page) {
  await page.evaluate(() => document.fonts.ready)
  const fonts = await renderedFonts(page)
  try {
    return {
      preview: await fonts.family(".font-preview .row:last-child .text"),
      formatted: await fonts.family(".font-preview .irc[data-bold]"),
      mono: await fonts.family(".font-preview .irc[data-mono]"),
      choice: await fonts.family('[data-font="fira-code"]'),
    }
  } finally {
    await fonts.close()
  }
}

const linePosition = (page) => page.locator('.scroller [data-row="m40"]').evaluate((row) => row.getBoundingClientRect().top - row.closest(".scroller").getBoundingClientRect().top)

async function measureSection(panel) {
  return panel.evaluate((node) => {
    const boxes = {}
    const measure = (key, element) => {
      const { x, y, width, height } = element.getBoundingClientRect()
      boxes[key] = [x, y, width, height]
    }
    for (const [i, group] of Array.from(node.querySelectorAll(".setting")).entries()) {
      measure("setting-" + i, group)
      measure("setting-title-" + i, group.querySelector("h3"))
      measure(i === 0 ? "appearance-modes" : "setting-options-" + i, group.querySelector("[data-slot=toggle-group]"))
    }
    measure("choose-theme", node.querySelector("[data-theme-button]"))
    measure("font-preview", node.querySelector(".font-preview"))
    for (const choice of node.querySelectorAll("[data-font]")) measure("font-" + choice.dataset.font, choice)
    const [cancel, keep] = node.querySelectorAll(".sheet-actions button")
    measure("font-cancel", cancel)
    measure("font-keep", keep)
    return {
      boxes, cancel: cancel.textContent, keep: keep.textContent, theme: node.querySelector("[data-theme-button]").textContent,
      lines: Array.from(node.querySelectorAll(".font-preview .row .text"), (line) => line.textContent),
    }
  })
}

async function copyLines(page) {
  const { from, to } = await page.evaluate(() => {
    const point = (id, offset) => {
      const range = document.createRange()
      range.setStart(document.querySelector(`.scroller [data-row="m${id}"] .text`).firstChild, offset)
      const box = range.getBoundingClientRect()
      return [box.left, box.top + box.height / 2]
    }
    document.addEventListener("copy", (event) => {
      document.body.dataset.copied = event.defaultPrevented ? event.clipboardData.getData("text/plain") : getSelection().toString()
      event.preventDefault()
    }, { once: true })
    return { from: point(83, 2), to: point(84, 4) }
  })
  await page.mouse.move(...from)
  await page.mouse.down()
  await page.mouse.move(...to, { steps: 8 })
  await page.mouse.up()
  await page.keyboard.press("ControlOrMeta+c")
  const copied = await page.evaluate(() => document.body.dataset.copied)
  assert(copied.startsWith("n make parity before every release\n") && copied.endsWith("Line"), copied)
  await page.evaluate(() => getSelection().removeAllRanges())
  return copied
}

async function look(page, { theme, mode, variation }) {
  await page.evaluate(({ theme, mode, variation }) => {
    const value = JSON.stringify({ theme, mode, variations: variation ? { [theme]: variation } : {} })
    localStorage.setItem("snug.theme", value)
    dispatchEvent(new StorageEvent("storage", { key: "snug.theme", newValue: value }))
  }, { theme, mode, variation })
  await page.waitForFunction(({ theme, mode }) => document.documentElement.dataset.theme === theme && ["light dark", mode].includes(document.querySelector('meta[name="color-scheme"]').content), { theme, mode })
}

async function useFont(page, id) {
  await page.evaluate((id) => {
    localStorage.setItem("blabbrr.chatFont", id)
    dispatchEvent(new StorageEvent("storage", { key: "blabbrr.chatFont", newValue: id }))
  }, id)
  await page.evaluate(() => document.fonts.ready)
}

async function checkTrialInView(panel) {
  assert(await panel.locator(".settings-section").evaluate((section) => {
    const bounds = section.getBoundingClientRect()
    const preview = section.querySelector(".font-preview").getBoundingClientRect()
    const save = section.querySelector(".sheet-actions").getBoundingClientRect()
    return preview.top >= bounds.top && save.bottom <= bounds.bottom + 1
  }), "Choosing a font brings the preview and save button into view")
}

async function tryFonts(page) {
  const composer = page.locator(".composer textarea")
  const panel = page.locator('[data-panel="settings"]')
  const choice = (id) => panel.locator(`[data-font="${id}"]`)
  const keep = panel.locator(".sheet-actions button").last()
  const cancel = panel.locator(".sheet-actions button").first()
  const saved = () => page.evaluate(() => localStorage.getItem("blabbrr.chatFont"))
  const ready = () => page.waitForFunction(() => !document.querySelector(".sheet-actions button:last-child").disabled)

  await page.locator('.scroller [data-row="m40"]').evaluate((row) => row.scrollIntoView({ block: "start" }))
  await composer.fill("0O draft 🦀")
  await composer.press("End")
  await page.waitForFunction(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(() => done(true)))))
  const reading = await linePosition(page)
  const before = await families(page)

  const asked = []
  page.on("request", (request) => {
    const { pathname } = new URL(request.url())
    if (/\/api\/.*(messages|read)/.test(pathname)) asked.push(pathname)
  })
  const file = "**/jetbrains-mono-latin-wght-normal*.woff2"
  await page.route(file, (route) => route.fulfill({ status: 503 }))
  await page.keyboard.press("Control+,")
  await panel.waitFor()
  await openSettings(page, "appearance")
  const settled = await previewFamily(page)
  assert.equal(settled.preview, before.message)
  assert.equal(settled.formatted, before.message)
  assert.equal(settled.mono, before.mono)
  assert(await keep.isDisabled() && await cancel.isDisabled())

  await choice("jetbrains-mono").click()
  const alert = panel.locator(".setting [role=alert][data-shown]")
  await alert.waitFor()
  const problem = await alert.textContent()
  assert.equal(problem, chatFontPanel("theme", { id: "jetbrains-mono", status: "failed" }).problem)
  assert.equal(await choice("theme").getAttribute("aria-checked"), "true")
  assert(await keep.isDisabled())
  assert.deepEqual(await previewFamily(page), settled)
  await page.unroute(file)

  await choice("jetbrains-mono").click()
  await ready()
  await checkTrialInView(panel)
  const trial = await previewFamily(page)
  assert.notEqual(trial.preview, settled.preview)
  assert.equal(trial.formatted, trial.preview)
  assert.equal(trial.mono, settled.mono)
  assert.equal(trial.choice, settled.choice, "A trial must leave Settings in the theme’s font")
  assert.deepEqual(await families(page), before)
  assert.equal(await saved(), null)
  await cancel.click()
  assert.deepEqual(await previewFamily(page), settled)
  assert(await choice("theme").evaluate((node) => node === document.activeElement && node.ariaChecked === "true"))

  await choice("jetbrains-mono").click()
  await ready()
  await dismissPanel(page, "settings")
  assert(await composer.evaluate((node) => node === document.activeElement), "Closing Settings must return to the draft")
  assert.deepEqual(await families(page), before)
  assert.equal(await saved(), null)

  await page.keyboard.press("Control+,")
  await openSettings(page, "appearance")
  assert.equal(await choice("theme").getAttribute("aria-checked"), "true")
  await choice("theme").focus()
  for (const id of ["inter", "jetbrains-mono"]) {
    await page.keyboard.press("ArrowRight")
    await page.waitForFunction((id) => document.activeElement.dataset.font === id, id, { timeout: 2000 })
  }
  assert.equal(await choice("theme").getAttribute("aria-checked"), "true", "Arrow keys must not choose a font")
  await page.keyboard.press("Space")
  await ready()
  await keep.press("Enter")
  assert(await choice("jetbrains-mono").evaluate((node) => node === document.activeElement && node.ariaChecked === "true"))
  assert.equal(await saved(), "jetbrains-mono")
  const summary = await panel.locator('.settings-nav [data-section="appearance"] small').textContent()
  await dismissPanel(page, "settings")
  const kept = await families(page)
  assert.deepEqual(kept, { ...before, message: trial.preview, composer: trial.preview })
  const after = await linePosition(page)
  assert(Math.abs(after - reading) <= 1, `The message being read moved from ${reading} to ${after}`)
  assert.equal(await composer.inputValue(), "0O draft 🦀")
  assert.deepEqual(asked, [], "Trying a font must not read or fetch history")
  return { before, kept, problem, summary }
}

async function compareLooks(page) {
  const samples = []
  for (const [i, { id: font }] of chatFonts.entries()) {
    for (const [j, chosen] of looks.entries()) {
      const size = (i + j) % sizes.length
      await look(page, chosen)
      await useFont(page, font)
      await page.evaluate((size) => {
        if (size === "default") delete document.documentElement.dataset.text
        else document.documentElement.dataset.text = size
      }, sizes[size])
      const heights = await page.evaluate(() => Object.fromEntries([81, 82, 83, 84].map((id) => [id, document.querySelector(`.scroller [data-row="m${id}"] .text`).getBoundingClientRect().height])))
      samples.push({ ...chosen, font, size, heights, families: await families(page) })
    }
  }
  for (const { theme, mode, font, families } of samples) {
    const plain = samples.find((sample) => sample.theme === theme && sample.mode === mode && sample.font === "theme").families
    assert.deepEqual({ ...families, message: null, composer: null }, { ...plain, message: null, composer: null }, `${font} in ${theme} changed the interface`)
    assert.equal(families.message, families.composer)
    if (font === "theme") assert.equal(families.message, families.sidebar)
    else assert.equal(families.message, samples.find((sample) => sample.font === font).families.message)
  }
  assert.equal(new Set(samples.filter((sample) => sample.theme === "napster").map((sample) => sample.families.message)).size, chatFonts.length)
  await useFont(page, "theme")
  await look(page, looks[1])
  await page.evaluate(() => delete document.documentElement.dataset.text)
  return samples
}

async function compareSections(page) {
  const views = []
  for (const room of ["maple", "spruce"]) {
    for (const width of [1280, 640, 390, 320]) {
      await page.setViewportSize({ width, height: 900 })
      await page.keyboard.press("Control+,")
      await page.locator('[data-panel="settings"]').waitFor()
      const panel = await openSettings(page, "appearance")
      await panel.evaluate((node) => Promise.allSettled(node.getAnimations().map((animation) => animation.finished)))
      await page.evaluate(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(() => done()))))
      assert(await panel.locator(".settings-section").evaluate((body) => body.scrollWidth === body.clientWidth), "Appearance overflows at " + width)
      const preview = panel.locator(".font-preview")
      await preview.scrollIntoViewIfNeeded()
      assert(await preview.isVisible())
      await panel.locator(".settings-section").evaluate((body) => { body.scrollTop = 0 })
      views.push({ width, room, ...await measureSection(panel) })
      await page.keyboard.press("Escape")
      await panel.waitFor({ state: "detached" })
    }
    await page.setViewportSize({ width: 1280, height: 800 })
    if (room === "maple") await page.locator(".sidebar .room", { hasText: "spruce" }).click()
  }
  return views
}

async function openedPicker(page) {
  const settings = await openSettings(page, "appearance")
  await settings.locator("[data-theme-button]").click()
  const picker = page.locator('[data-panel="appearance"]')
  await picker.getByRole("combobox").fill("napster")
  await page.waitForFunction(() => document.documentElement.dataset.theme === "napster")
  await page.keyboard.press("Escape")
  await page.waitForFunction(() => document.documentElement.dataset.theme === "meridian")
  await settings.locator('.settings-section[data-section="appearance"]').waitFor()
  await dismissPanel(page, "settings")
}

async function touchFont(url, openHistory) {
  const { browser, page } = await openHistory(url, '.row[data-row="m84"]', "catppuccin", { viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true })
  try {
    const panel = await openSettings(page, "appearance")
    const accents = panel.locator('[data-slot="toggle-group-item"][title]')
    const swatch = await accents.first().boundingBox()
    assert(swatch && swatch.width === swatch.height, "Touch keeps the accent swatches square")
    await accents.last().tap()
    assert.equal(await accents.last().getAttribute("aria-checked"), "true")
    await look(page, { theme: "phosphor", mode: "dark" })
    await page.setViewportSize({ width: 320, height: 640 })
    await panel.locator('[data-size="larger"]').tap()
    const choices = panel.locator('.settings-section [data-slot="toggle-group-item"][data-variant="outline"]')
    for (const colorScheme of ["light", "dark"]) {
      await page.emulateMedia({ colorScheme })
      for (const width of [640, 412, 320]) {
        await page.setViewportSize({ width, height: 640 })
        await panel.locator(width === 640 ? '.settings[data-view="split"]' : '.settings[data-view="section"]').waitFor()
        await panel.evaluate((node) => Promise.allSettled(node.getAnimations().map((animation) => animation.finished)))
        await page.evaluate(() => document.fonts.ready)
        assert.equal(await choices.count(), 13)
        const clipped = await choices.evaluateAll((items) => items.filter((item) => {
          const range = document.createRange()
          range.selectNodeContents(item)
          const text = range.getBoundingClientRect()
          const bounds = item.getBoundingClientRect()
          return text.left < bounds.left || text.right > bounds.right
        }).map((item) => item.textContent))
        assert.deepEqual(clipped, [], "Every Appearance label fits at " + width + " in " + colorScheme + " mode")
      }
    }
    await panel.locator('[data-font="roboto-mono"]').tap()
    await page.waitForFunction(() => !document.querySelector(".sheet-actions button:last-child").disabled)
    await checkTrialInView(panel)
    await panel.locator(".sheet-actions button").last().tap()
    assert.equal(await page.evaluate(() => localStorage.getItem("blabbrr.chatFont")), "roboto-mono")
  } finally {
    await browser.close()
  }
}

export async function measureChatFonts(url, openHistory) {
  await touchFont(url, openHistory)
  const { browser, page, problems } = await openHistory(url, '.row[data-row="m84"]')
  try {
    const flow = await tryFonts(page)
    await page.reload()
    await page.locator(places.message).waitFor()
    assert.deepEqual(await families(page), flow.kept, "The font must survive a restart")
    const copied = await copyLines(page)
    const samples = await compareLooks(page)
    await openedPicker(page)
    const sections = await compareSections(page)
    assert.deepEqual(problems.filter((problem) => !/503|net::ERR|Failed to load resource|Service Worker registration blocked/.test(problem)), [])
    return { ...flow, copied, samples, sections }
  } finally {
    await browser.close()
  }
}
