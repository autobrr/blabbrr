import assert from "node:assert/strict"

import { run } from "../../native/fixtures.mjs"
import { activeWorker, baseUrl, dismissPanel, openPage, openSettings, replyKey, savePreference } from "./browser.mjs"
import { visitLounge } from "./visitor.mjs"

assert.match(baseUrl, /^http:\/\/127\.0\.0\.1:\d+\/?$/)
const catalog = /\/assets\/emoji-[^/]+\.js$/
const focus = locator => locator.evaluate(node => document.activeElement === node)
const selection = field => field.evaluate(node => [node.selectionStart, node.selectionEnd])
const trigger = page => page.getByRole("button", { name: "Choose emoji", exact: true })
const search = page => page.getByPlaceholder("Search emoji")
const grid = page => page.locator(".emoji-grid button")
const options = page => page.getByRole("listbox", { name: "Emoji" }).getByRole("option")

async function startReply(page, field) {
  await field.waitFor()
  await page.locator('.row[data-kind="message"]:not([data-self])').first().waitFor()
  await field.press(replyKey("Up"))
  await page.locator(".reply-bar").waitFor()
}

async function searchCats(page) {
  const toolbar = page.locator(".emoji-header")
  const before = await toolbar.boundingBox()
  await search(page).fill("grinning cat")
  assert.deepEqual(await grid(page).allTextContents(), ["😺", "😸"])
  await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))))
  assert.deepEqual(await toolbar.boundingBox(), before)
}

const unknown = ":qqqqqqqqqqqqqq"

async function firstSuggestion(key, text = ":smiley_cat", interruption) {
  const { browser, page } = await openPage()
  const gate = Promise.withResolvers()
  try {
    await page.route(catalog, async route => {
      await gate.promise
      if (interruption === "failure") await route.abort()
      else await route.continue()
    })
    await page.locator(".room", { hasText: "#lounge" }).first().click()
    const field = page.getByRole("combobox", { name: "Message #lounge" })
    if (key === "Escape" || interruption) await startReply(page, field)
    const loading = page.locator('.composer textarea[aria-busy="true"]')
    await field.pressSequentially(text)
    await loading.waitFor()
    if (key === "Send") await page.locator(".send").click()
    else if (key === "Escape") {
      await field.press("Tab")
      await field.press("Escape")
    } else if (key !== ":") await field.press(key)
    assert.equal(await field.inputValue(), text)
    if (interruption === "cancel") await page.getByRole("button", { name: "Stop replying" }).click()
    if (interruption === "quote") await page.getByRole("radio", { name: "Quote", exact: true }).click()
    gate.resolve()
    await loading.waitFor({ state: "detached" })
    if (interruption || key === "Escape") {
      assert.equal(await field.inputValue(), text)
      assert.equal(await page.locator(".reply-bar").count(), interruption === "cancel" ? 0 : 1)
      if (interruption === "quote") assert.ok(await page.getByRole("radio", { name: "Quote", exact: true }).isChecked())
    } else if (key === "Send" || (key === "Enter" && text === unknown)) {
      await page.getByText(key === "Send" ? "😄" : text, { exact: true }).last().waitFor({ timeout: 5000 })
      assert.equal(await field.inputValue(), "")
    } else if (text === unknown) {
      await page.waitForFunction(() => document.activeElement === document.querySelector(".emoji-button"))
      assert.equal(await field.inputValue(), text)
    } else {
      await page.waitForFunction(() => document.querySelector(".composer textarea").value === "😺", null, { timeout: 5000 })
      assert.deepEqual(await selection(field), [2, 2])
    }
  } finally {
    gate.resolve()
    await browser.close()
  }
}

async function tapWithKeyboard(target) {
  await target.evaluate(() => {
    document.addEventListener("touchend", event => {
      if (!event.defaultPrevented) {
        document.activeElement.blur()
        event.preventDefault()
      }
    }, { once: true })
  })
  await target.tap()
}

async function openWithSelection(page, field) {
  await field.focus()
  await field.evaluate(node => {
    node.setSelectionRange(7, 10)
    document.addEventListener("touchstart", () => {
      node.blur()
      node.setSelectionRange(node.selectionEnd, node.selectionEnd)
    }, { once: true })
  })
  await tapWithKeyboard(trigger(page))
  await search(page).waitFor()
}

async function phone() {
  const { browser, page, context } = await openPage({ width: 320, height: 760 },
    { isMobile: true, hasTouch: true, serviceWorkers: "allow" })
  try {
    await activeWorker(page)
    const device = await context.newCDPSession(page)
    await device.send("Emulation.setSafeAreaInsetsOverride", { insets: { bottom: 24 } })
    const field = page.locator(".composer textarea")
    await field.tap()
    await startReply(page, field)
    await field.fill("before old after")
    const scroll = () => page.locator(".timeline").evaluate(node => node.scrollTop)
    const before = await scroll()
    await context.setOffline(true)
    const assets = await page.evaluate(() => performance.getEntriesByType("resource").map(entry => entry.name))
    assert.ok(!assets.some(url => catalog.test(url)), "Initial navigation loaded the catalog")
    const requested = page.waitForResponse(catalog)
    await openWithSelection(page, field)
    assert.ok((await requested).fromServiceWorker(), "The catalog must be available offline before first use")
    assert.equal(await focus(search(page)), false)
    const sheet = page.locator('[data-panel="emoji"]')
    await sheet.evaluate(async node => { await Promise.all(node.getAnimations().map(anim => anim.finished)) })
    const bounds = await sheet.boundingBox()
    assert.equal(await sheet.evaluate(node => getComputedStyle(node).paddingBottom), "24px")
    await page.getByLabel("Emoji category").selectOption("3")
    assert.equal(await grid(page).first().textContent(), "🐵")
    assert.ok(bounds.x >= 0 && bounds.width <= 320)
    assert.ok(await grid(page).evaluateAll(nodes => nodes.every(node => node.offsetWidth >= 44 && node.offsetHeight >= 44)))
    const area = await page.locator(".emoji-grid").boundingBox()
    const touch = (type, dy) => device.send("Input.dispatchTouchEvent", {
      type, touchPoints: type === "touchEnd" ? [] : [{ x: area.x + area.width / 2, y: area.y + area.height * 0.75 - dy }],
    })
    await touch("touchStart", 0)
    for (let step = 1; step <= 8; step++) {
      await touch("touchMove", area.height * step / 16)
      await page.evaluate(() => new Promise(requestAnimationFrame))
    }
    await page.waitForFunction(() => document.querySelector(".emoji-grid").scrollTop > 0)
    await page.locator(".emoji-grid").evaluate(node => {
      node.addEventListener("scrollend", () => { node.dataset.scrolled = "true" }, { once: true })
    })
    await touch("touchEnd")
    await page.locator(".emoji-grid[data-scrolled]").waitFor()
    assert.ok(await page.locator(".emoji-grid").evaluate(node => node.scrollTop > 0))
    assert.equal(await field.inputValue(), "before old after")
    assert.equal(await scroll(), before)
    await page.getByRole("button", { name: "Close emoji picker" }).tap()
    await sheet.waitFor({ state: "detached" })
    await page.waitForFunction(() => document.activeElement === document.querySelector(".emoji-button"))
    assert.deepEqual(await selection(field), [7, 10])
    assert.equal(await field.inputValue(), "before old after")
    assert.equal(await scroll(), before)
    await openWithSelection(page, field)
    await search(page).tap()
    assert.ok(await focus(search(page)))
    const keyboard = height => page.evaluate(async height => {
      Object.defineProperty(visualViewport, "offsetTop", { configurable: true, value: height === 370 ? 30 : 0 })
      Object.defineProperty(visualViewport, "height", { configurable: true, value: height })
      visualViewport.dispatchEvent(new Event("resize"))
      await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)))
    }, height)
    await keyboard(370)
    await searchCats(page)
    const box = await grid(page).first().boundingBox()
    assert.ok(box.y >= 30 && box.y + box.height <= 400 - 24)
    await tapWithKeyboard(grid(page).first())
    assert.ok(await focus(field))
    await sheet.waitFor({ state: "detached" })
    assert.equal(await field.inputValue(), "before 😺 after")
    await page.waitForFunction(() => document.activeElement === document.querySelector(".composer textarea"))
    assert.deepEqual(await selection(field), [9, 9])
    await field.pressSequentially("!")
    assert.equal(await field.inputValue(), "before 😺! after")
    await field.fill(":gri")
    await tapWithKeyboard(options(page).filter({ hasText: "😬" }))
    assert.equal(await field.inputValue(), "😬")
    assert.ok(await focus(field))
    assert.ok(await page.locator(".reply-bar").isVisible())
    await field.fill("")
    await field.tap()
    await field.pressSequentially(":gri")
    const first = await options(page).first().evaluate(node => node.firstChild.textContent)
    await field.press("Shift+Tab")
    assert.equal(await field.inputValue(), first)
    assert.ok(await focus(field))
    await keyboard(760)
    await context.setOffline(false)
  } finally {
    await browser.close()
  }
}

async function geometry(page) {
  const layouts = []
  for (const width of [320, 390, 639, 640, 831, 832, 1087, 1088, 1280]) {
    await page.setViewportSize({ width, height: 800 })
    await trigger(page).click()
    await search(page).waitFor()
    const boxes = await page.evaluate(async () => {
      await document.fonts.ready
      const picker = document.querySelector('[data-panel="emoji"], [data-slot="popover-content"]')
      await Promise.all([picker, document.querySelector(".emoji-button")].flatMap(node => node.getAnimations().map(anim => anim.finished.catch(() => {}))))
      await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)))
      const rect = selector => {
        const { x, y, width, height } = document.querySelector(selector).getBoundingClientRect()
        return [x, y, width, height]
      }
      return { emoji: rect(".emoji-button"), "emoji-picker": rect('[data-panel="emoji"], [data-slot="popover-content"]') }
    })
    layouts.push({ width, boxes })
    if (width === 390 || width === 1280) {
      await page.mouse.move(0, 0)
      assert.notEqual(await page.locator(".emoji-button").evaluate(node => getComputedStyle(node).backgroundColor), "rgba(0, 0, 0, 0)")
      await searchCats(page)
    }
    if (width < 640) await page.getByRole("button", { name: "Close emoji picker" }).press("Enter")
    else await trigger(page).click()
    await search(page).waitFor({ state: "detached", timeout: 2000 })
    if (width < 640) await page.waitForFunction(() => document.activeElement === document.querySelector(".emoji-button"))
  }
  return layouts
}

async function deleteAfterEmoji(field) {
  await field.fill(" abc")
  await field.evaluate(node => node.setSelectionRange(0, 0))
  await field.pressSequentially(":smile:")
  assert.equal(await field.inputValue(), "😄 abc")
  await field.evaluate(node => node.setSelectionRange(node.selectionStart, node.value.length))
  assert.deepEqual(await selection(field), [2, 6])
  await field.press("Backspace")
  assert.equal(await field.inputValue(), "😄")
}

async function desktop(page, visitor) {
  const field = page.locator(".composer textarea")
  const layouts = await geometry(page)
  const incoming = "literal :smiley_cat: :D"
  visitor.send("PRIVMSG #lounge :" + incoming)
  await page.getByText(incoming, { exact: true }).waitFor()
  await field.fill(":gri")
  await field.press("Escape")
  await field.selectText()
  await field.pressSequentially("@a")
  await page.getByRole("listbox", { name: "People to mention" }).waitFor()
  await field.fill(":gri")
  const choices = await options(page).evaluateAll(nodes => nodes.map(node => [node.firstChild.textContent, node.querySelector(".mention-nick").textContent]))
  assert.equal(choices.length, 8)
  const index = choices.findIndex(([glyph]) => glyph === "😬")
  assert.ok(index >= 0)
  const active = () => options(page).evaluateAll(nodes => nodes.findIndex(node => node.ariaSelected === "true"))
  await field.press("ArrowUp")
  assert.equal(await active(), 7)
  await field.press("ArrowDown")
  assert.equal(await active(), 0)
  for (let i = 0; i < index; i++) await field.press("ArrowDown")
  await field.press("Tab")
  assert.equal(await field.inputValue(), "😬")
  await field.fill(":smiley_cat")
  await field.press("Enter")
  assert.equal(await field.inputValue(), "😺")
  await field.fill(":grimacng")
  await options(page).first().click()
  assert.equal(await field.inputValue(), "😬")
  await field.fill("")
  await field.pressSequentially(":smiley_cat:")
  assert.equal(await field.inputValue(), "😺")
  await field.press("Backspace")
  assert.equal(await field.inputValue(), ":smiley_cat:")
  await deleteAfterEmoji(field)
  await field.fill("")
  await field.pressSequentially(":D")
  await field.press("Shift+Enter")
  assert.equal(await field.inputValue(), "😄\n")
  await field.fill(":sm")
  await field.press("Shift+Enter")
  assert.equal(await field.inputValue(), ":sm\n")
  await field.fill("")
  await field.press(replyKey("Up"))
  await field.fill("reply :gri")
  await field.press("Escape")
  assert.equal(await field.inputValue(), "reply :gri")
  assert.equal(await options(page).count(), 0)
  assert.ok(await page.locator(".reply-bar").isVisible())
  await field.fill("before old after")
  await field.evaluate(node => node.setSelectionRange(7, 10))
  await trigger(page).click()
  await search(page).fill("grinning cat")
  await grid(page).first().hover()
  assert.match(await page.locator(".emoji-panel").textContent(), /grinning cat.*:smiley_cat:/)
  await grid(page).first().click({ modifiers: ["Shift"] })
  assert.equal(await field.inputValue(), "before 😺 after")
  await grid(page).nth(1).click()
  const multiple = await field.inputValue()
  assert.equal(multiple, "before 😺😸 after")
  assert.deepEqual(await selection(field), [11, 11])
  assert.ok(await focus(field))
  assert.ok(await page.locator(".reply-bar").isVisible())
  await field.press("Escape")
  await field.fill("EmojiVi")
  await field.press("Tab")
  assert.equal(await field.inputValue(), "EmojiVisitor: ")
  await trigger(page).click()
  await page.getByRole("button", { name: "Skin tone", exact: true }).click()
  await savePreference(page, "emojiTone", 3, () => page.getByRole("button", { name: "Medium", exact: true }).click())
  await page.keyboard.press("Escape")
  await field.fill("")
  await field.pressSequentially("Web :thumbsup: :D")
  assert.equal(await field.inputValue(), "Web 👍🏽 :D")
  await field.press("Enter")
  await page.getByText("Web 👍🏽 😄", { exact: true }).first().waitFor()
  const settings = await openSettings(page, "chat")
  await savePreference(page, "emoticons", false, () => settings.getByRole("radio", { name: "Keep text" }).click())
  await dismissPanel(page, "settings")
  return { choices, index, multiple, layouts }
}

await phone()
for (const key of ["Tab", "Enter"]) {
  await firstSuggestion(key)
  await firstSuggestion(key, unknown)
}
await firstSuggestion(":", ":smiley_cat:")
await firstSuggestion("Send", ":smile:")
await firstSuggestion("Escape", ":smile")
await firstSuggestion("Enter", ":smile", "failure")
await firstSuggestion("Send", ":smile:", "cancel")
await firstSuggestion("Send", ":smile:", "quote")
const { browser, page } = await openPage(undefined, { reducedMotion: "reduce" })
let visitor
try {
  await page.locator(".room", { hasText: "#lounge" }).first().click()
  visitor = await visitLounge(page, "EmojiVisitor")
  const web = await desktop(page, visitor)
  const delivered = () => visitor.lines.flatMap(line => line.match(/ PRIVMSG #lounge :?(.*)$/)?.slice(1) ?? [])
  assert.deepEqual(delivered(), ["Web 👍🏽 😄"])
  await run(process.argv.slice(2), { BLABBRR__EMOJI: JSON.stringify(web) }, line => console.log(line))
  await page.getByText("Rune 👍🏽 :D", { exact: true }).first().waitFor()
  assert.deepEqual(delivered(), ["Web 👍🏽 😄", "Rune 👍🏽 :D"])
} finally {
  visitor?.close()
  await browser.close()
}
