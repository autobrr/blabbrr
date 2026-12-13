import assert from "node:assert/strict"

import { catalog } from "../src/core/presentation/catalog.gen.ts"
import { layout, sidePanels, textSizes } from "../src/core/presentation/layout.ts"
import { baseUrl, dismissPanel, measureControls, measureTranscriptRows, openPage, openSettings, renderedFonts, savePreference, withMessageActions } from "./browser.mjs"
import { measurePreviewCards } from "./preview-cards.mjs"
import { ircVisitor } from "./visitor.mjs"

const origin = new URL(baseUrl).origin
assert.match(origin, /^http:\/\/127\.0\.0\.1:\d+$/, "Use make rune-check with the local simulator")
const { browser, page } = await openPage(undefined, { reducedMotion: "reduce" }, {
  prepare: async (context) => {
    await context.route("**/*", (route) => new URL(route.request().url()).origin === origin ? route.continue() : route.abort())
    await context.addInitScript(() => {
      localStorage.setItem("snug.theme", JSON.stringify({ theme: "meridian", mode: "dark", variations: {} }))
    })
  },
})
async function checkSelection(row) {
  await page.mouse.move(700, 500)
  const [idle] = await measureControls(row)
  assert.equal(await row.getAttribute("aria-current"), "page")
  await row.hover()
  const [hover] = await measureControls(row)
  assert.deepEqual(hover.fill, idle.fill, "Hover must keep the selected background")
  assert.deepEqual(hover.ink, idle.ink, "Hover must keep the selected text color")
}

async function sweepMessageActions() {
  const rows = page.locator(".timeline article.row[data-row^='m']")
  const points = await rows.evaluateAll((rows) => {
    const log = document.querySelector(".timeline .scroller").getBoundingClientRect()
    return rows.flatMap((row) => {
      const rect = row.getBoundingClientRect()
      if (rect.top < log.top || rect.bottom > log.bottom) return []
      return [{ x: rect.left + rect.width / 2, y: rect.top + rect.height / 2 }]
    }).slice(0, 6)
  })
  const visited = new Set()
  for (const { x, y } of points) {
    await page.mouse.move(x, y)
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))))
    const { hovered, visible } = await rows.evaluateAll((rows) => ({
      hovered: rows.filter((row) => row.matches(":hover")).map((row) => row.dataset.row),
      visible: rows.filter((row) => row.querySelector(".row-actions")?.getClientRects().length).map((row) => row.dataset.row),
    }))
    assert.deepEqual(visible, hovered, "Only the hovered message should show actions")
    if (hovered.length) visited.add(hovered[0])
  }
  assert(visited.size >= 3)
  await page.locator(".composer textarea").hover()
  assert.equal(await page.locator(".timeline .row-actions:visible").count(), 0)
}

async function measureMessageActions() {
  const field = page.locator(".composer textarea")
  await field.fill("A short original")
  await field.press("Enter")
  const target = page.locator("article.row[data-row^='m'][data-self]").filter({ has: page.locator(".text", { hasText: "A short original" }) }).last()
  await withMessageActions(target, (row) => row.locator("button[aria-label^='Reply to']").click())
  await page.locator(".reply-bar").getByRole("radio", { name: "Quote", exact: true }).click()
  await page.locator(".reply-bar-plan code").waitFor({ timeout: 5000 })
  await field.fill("Checking message actions")
  await field.press("Enter")
  const mine = page.locator("article.row[data-row^='m'][data-self]", { hasText: "Checking message actions" }).last()
  await mine.locator("button.reply-context").waitFor({ timeout: 5000 })
  const focusActions = async () => {
    await page.keyboard.press("Tab")
    await mine.locator("button.reply-context").focus()
    await mine.locator("button.reply-context:focus-visible").waitFor()
  }
  await field.hover()
  await focusActions()
  await mine.locator(".row-actions").waitFor({ state: "visible" })
  const views = []
  for (const width of [1280, 720, 390]) {
    await page.setViewportSize({ width, height: 800 })
    await page.locator((width >= 1280 ? ".app[data-wide][data-people]" : ".panes") + " .composer").waitFor()
    await field.focus()
    await withMessageActions(mine, (row) => row.locator("button.copy").hover())
    await focusActions()
    await field.hover()
    views.push(await mine.evaluate((row) => {
      const origin = row.getBoundingClientRect()
      const box = (node) => {
        const { x, y, width, height } = node.getBoundingClientRect()
        if (!width || !height) throw new Error("Missing message bounds for " + node.className)
        return [x - origin.x, y - origin.y, width, height]
      }
      const reply = row.querySelector(".reply-context")
      const buttons = row.querySelector(".row-actions")
      return {
        width: innerWidth,
        actions: box(buttons),
        reply: box(reply),
        help: reply.title,
        text: box(row.querySelector(".text")),
        buttons: Array.from(buttons.querySelectorAll("button"), (b) => ({
          box: box(b), label: b.getAttribute("aria-label"), title: b.title,
        })),
      }
    }))
  }
  await page.setViewportSize({ width: 1280, height: 800 })
  await page.locator(".app[data-wide][data-people] .composer").waitFor()
  const copy = mine.locator("button.copy")
  const clickCopy = async () => {
    await focusActions()
    await copy.click()
  }
  await page.evaluate(() => Object.defineProperty(navigator, "clipboard", {
    configurable: true,
    value: { writeText: async (text) => { window.copiedMessage = text } },
  }))
  await clickCopy()
  await mine.locator('button[title="Copied"]').waitFor({ timeout: 1200 })
  const copied = await page.evaluate(() => window.copiedMessage)
  assert.ok(copied.includes("A short original"))
  assert.ok(copied.endsWith("Checking message actions"))
  await field.hover()
  assert.equal(await copy.isVisible(), false)
  await mine.locator('button[title="Copy text"]').waitFor({ state: "attached", timeout: 3000 })
  await page.evaluate(() => { navigator.clipboard.writeText = async () => { throw new Error("denied") } })
  await clickCopy()
  assert.equal(await copy.getAttribute("title"), "Copy text")
  await page.evaluate(() => { delete navigator.clipboard })
  await sweepMessageActions()
  await mine.locator("button.reply-context").click()
  await page.waitForSelector(`[data-flash][data-row="${await target.getAttribute("data-row")}"]`, { timeout: 3000 })
  if (await page.locator(".pill-bottom").isVisible()) await page.locator(".pill-bottom").click()
  return { views, transcript: await measureTranscript() }
}

async function measureTranscript() {
  const port = process.env.BLABBRR_SIM_PORT
  assert.match(port, /^\d+$/)
  const nick = "ink" + String(process.pid)
  const guest = ircVisitor(nick, "127.0.0.1:" + port)
  try {
    await guest.ready
    guest.send("JOIN #lounge")
    guest.send("PRIVMSG #lounge :\x01ACTION checks the room\x01")
    guest.send("PRIVMSG #lounge :> A quiet quote")
    guest.send("PRIVMSG #lounge :🔗 \x0304,12https://a.test/\x0309part\x0f \x16swap\x0f \x11mono\x0f \x1eone\x0f \x1etwo\x0f")
    const rows = page.locator("article.row[data-row^='m']", { has: page.locator(".nick", { hasText: nick }) })
    await rows.locator(".text a").last().waitFor({ timeout: 5000 })
    const views = []
    for (const width of [1280, 390]) {
      await page.setViewportSize({ width, height: 800 })
      await page.locator((width === 1280 ? ".app[data-wide]" : ".panes") + " .composer").waitFor()
      await rows.last().hover()
      const samples = await rows.evaluateAll(measureTranscriptRows)
      assert.equal(samples.length, 3)
      assert.ok(samples[1].rule)
      assert.deepEqual(samples[2].links, ["https://a.test/part"])
      views.push({ width, samples })
    }
    return views
  } finally {
    guest.close()
    await page.setViewportSize({ width: 1280, height: 800 })
    await page.locator(".app[data-wide][data-people] .composer").waitFor()
  }
}

async function measureMentions() {
  const field = page.locator(".composer textarea")
  const popup = page.locator(".composer .mentions")
  const options = popup.getByRole("option")
  const snapshots = []
  for (const [width, height] of [[1280, 800], [720, 590], [390, 800]]) {
    await page.setViewportSize({width, height})
    await page.locator((width >= 1280 ? ".app[data-wide][data-people]" : ".panes") + " .composer").waitFor()
    for (const draft of ["@", "🦀 @pperc", "@nobodyhereever"]) {
      await field.fill(draft)
      await popup.waitFor({timeout: 4000})
      if (draft === "@") await options.nth(10).waitFor()
      if (draft.includes("pperc")) await options.filter({ hasText: "CopperComet" }).waitFor()
      await popup.evaluate(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))))
      snapshots.push(await popup.evaluate((menu,draft) => {
        const boxes = {}
        const box = (key, node) => {
          if (!node) return
          const { x,y,width,height } = node.getBoundingClientRect()
          boxes[key] = [x,y,width,height]
        }
        box("composer",document.querySelector(".composer textarea"))
        box("suggestions",menu)
        box("suggestions-list",menu.querySelector(".mentions-list"))
        box("suggestions-note",menu.querySelector(".mentions-note"))
        box("complete-0",menu.querySelector(".mention"))
        if (draft !== "@") box("mention-role-0",menu.querySelector(".mention-role"))
        const owner = menu.querySelector(".mention[aria-selected=true]")
        return {
          width:innerWidth,height:innerHeight,draft,boxes,
          label:menu.querySelector(".mentions-list")?.getAttribute("aria-label"),
          expanded:document.querySelector(".composer textarea").getAttribute("aria-expanded") === "true",
          activity:menu.querySelector(".mention-active")?.textContent,
          note:menu.querySelector(".mentions-note")?.textContent,
          nick:owner?.querySelector(".mention-nick")?.textContent,
          match:owner?.querySelector("mark")?.textContent,
          role:owner?.querySelector(".mention-role")?.textContent,
        }
      }, draft))
    }
    await field.press("Escape")
    await popup.waitFor({state:"hidden"})
    await field.fill("")
  }
  await page.setViewportSize({width:1280,height:800})
  await page.locator(".app[data-wide][data-people] .composer").waitFor()
  await field.fill("@")
  await options.first().waitFor()
  await field.press("ArrowUp")
  await page.waitForFunction(() => document.querySelector(".mention:last-child")?.getAttribute("aria-selected") === "true")
  await field.press("ArrowDown")
  await page.waitForFunction(() => document.querySelector(".mention:first-child")?.getAttribute("aria-selected") === "true")
  await field.press("Escape")
  await field.press("c")
  await popup.waitFor({state:"hidden"})
  await field.fill("")
  await field.fill("@copper")
  await options.first().waitFor()
  await field.press("Tab")
  assert.equal(await field.inputValue(), "CopperComet: ")
  await field.fill("🦀 @pperc")
  await options.first().click()
  assert.equal(await field.inputValue(),"🦀 CopperComet ")
  await field.fill("@copper")
  await field.press("Enter")
  assert.equal(await field.inputValue(),"CopperComet: ")
  await field.fill("")
  return snapshots
}

async function measurePending() {
  const input = page.locator(".composer textarea")
  const bar = page.locator(".reply-bar")
  await input.fill("/me")
  await input.press("Alt+ArrowUp")
  await bar.getByRole("radio", { name: "Name only" }).click()
  const answer = await bar.locator(".reply-bar-target").textContent()
  await page.locator(".composer .send").click()
  const failed = page.locator(".row[data-pending=failed]")
  await failed.waitFor({ timeout: 4000 })
  const views = []
  for (const width of [1440, 1280, 720, 390]) {
    await page.setViewportSize({ width, height: 800 })
    const shell = width >= 1280 ? ".app[data-wide][data-people]" : ".panes"
    await page.locator(shell + " [data-pending=failed]").waitFor({ timeout: 4000 })
    await failed.evaluate(() => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve))))
    views.push(await failed.evaluate((row) => {
      const boxes = {}
      const box = (key, node) => {
        const { x, y, width, height } = node.getBoundingClientRect()
        boxes[key] = [x, y, width, height]
        return node.textContent
      }
      box("pending-body", row.querySelector(".body"))
      box("pending-reply", row.querySelector(".reply-context"))
      box("pending-text", row.querySelector(".text"))
      const note = box("pending-note", row.querySelector(".pending-note span"))
      const actions = Array.from(row.querySelectorAll(".pending-note button"), (node, index) => box("pending-action-" + index, node))
      return { width: innerWidth, boxes, note, actions, nick: row.querySelector(".nick").textContent }
    }))
  }
  const row = await failed.getAttribute("data-row")
  const retry = page.waitForResponse((response) => response.request().method() === "POST" && new URL(response.url()).pathname.endsWith("/messages"))
  await failed.getByRole("button", { name: "Try again" }).click()
  assert.equal((await retry).ok(), false)
  await failed.waitFor()
  assert.equal(await failed.getAttribute("data-row"), row)
  await failed.getByRole("button", { name: "Edit" }).click()
  assert.equal(await input.inputValue(), "/me")
  assert.equal(await bar.locator(".reply-bar-target").textContent(), answer)
  assert.equal(await bar.getByRole("radio", { name: "Name only" }).getAttribute("aria-checked"), "true")
  await input.press("Enter")
  await failed.getByRole("button", { name: "Discard" }).click()
  await failed.waitFor({ state: "hidden" })
  await page.setViewportSize({ width: 1280, height: 800 })
  await page.locator(".app[data-wide][data-people] .composer").waitFor()
  return views
}

async function measureComposer() {
  const field = page.locator(".composer textarea")
  const bar = page.locator(".reply-bar")
  const snapshot = () => page.locator(".composer").evaluate((node) => {
    const boxes = {}
    const box = (key, el) => {
      const { x, y, width, height } = el.getBoundingClientRect()
      boxes[key] = [x, y, width, height]
    }
    const field = node.querySelector("textarea")
    const send = node.querySelector(".send")
    box("composer", field)
    box("send", send)
    const bar = node.querySelector(".reply-bar")
    const choices = []
    if (bar) {
      box("reply-bar", bar)
      box("reply-main", bar.querySelector(".reply-bar-main"))
      box("cancel-reply", bar.querySelector(".icon-button"))
      box("quote-options", bar.querySelector(".reply-bar-quote"))
      for (const item of bar.querySelectorAll('[role="radio"]')) {
        box("quote-option-" + choices.length, item)
        choices.push([item.textContent, item.title, item.getAttribute("aria-checked") === "true"])
      }
    }
    return { width: innerWidth, boxes, label: field.getAttribute("aria-label"), placeholder: field.placeholder, action: send.getAttribute("aria-label"), disabled: send.disabled, choices }
  })
  await field.fill("")
  const blank = await snapshot()
  assert(blank.disabled)
  await field.fill("a reply")
  await field.press("Alt+ArrowUp")
  await bar.locator(".reply-bar-plan code").waitFor({ timeout: 4000 })
  const views = []
  for (const width of [1280, 604, 603, 390]) {
    await page.setViewportSize({ width, height: 800 })
    const shell = width === 1280 ? ".app[data-wide][data-people]" : ".panes"
    await page.locator(shell + " .reply-bar-plan code").waitFor({ timeout: 4000 })
    views.push(await snapshot())
  }
  const modes = []
  for (const name of ["Name only", "Quote", "Auto"]) {
    await bar.getByRole("radio", { name, exact: true }).click()
    await bar.locator(".reply-bar-plan code").waitFor({ timeout: 4000 })
    modes.push((await snapshot()).choices)
  }
  await bar.getByRole("button", { name: "Stop replying" }).click()
  assert.equal(await field.inputValue(), "a reply")
  const lines = []
  for (const count of [2, 4, 8]) {
    await field.fill(Array(count).fill("line").join("\n"))
    lines.push({ count, ...(await snapshot()) })
  }
  await field.fill("")
  await page.setViewportSize({ width: 1280, height: 800 })
  return { blank, views, modes, lines }
}
async function measureSoju(panel) {
  const capture = () => panel.evaluate((node) => {
    const boxes = {}
    const box = (key, el) => {
      const { x, y, width, height } = el.getBoundingClientRect()
      boxes[key] = [x, y, width, height]
      return el.textContent
    }
    const read = (selector) => node.querySelector(selector)
    const login = !read(".soju-list")
    const submit = read("button[type=submit]")
    const action = box(login ? "discover" : "import", submit)
    box("panel-frame", node)
    box("soju-header", read(".sheet-head"))
    box("back", read(".sheet-head button:first-child"))
    box("close", read(".sheet-head button:last-child"))
    box("drawer", read(".sheet-body"))
    box("soju-footer", read(".sheet-foot"))
    const title = box("panel-title", read(".sheet-title"))
    const hint = box("soju-hint", read(".setup-hint"))
    const fields = Array.from(node.querySelectorAll(".form-field"), (field, index) => {
      const key = ["address", "username", "password"][index]
      const input = field.querySelector("input")
      box(key, input)
      const label = box("setup-label-" + key, field.querySelector("label"))
      return { label, placeholder: input.placeholder, secret: input.hasAttribute("data-masked"), hint: field.querySelector("small")?.textContent }
    })
    if (login) {
      box("show-password", read(".form-field button"))
      box("tls", read(".form-check"))
    } else {
      box("soju-list", read(".soju-list"))
      box("another-login", read(".soju-list + button"))
    }
    const rows = Array.from(node.querySelectorAll(".soju-network"), (row) => {
      const name = row.querySelector(".soju-name").textContent
      box("soju-" + name, row)
      box("check-" + name, row.querySelector("button"))
      return { name, checked: row.querySelector("button").getAttribute("aria-checked") === "true", detail: Array.from(row.querySelectorAll(".soju-detail"), (el) => el.textContent) }
    })
    return { boxes, title, hint, fields, rows, action, disabled: submit.disabled }
  })
  const server = panel.getByLabel("Server", { exact: true })
  await server.waitFor()
  const login = await capture()
  const discover = panel.getByRole("button", { name: "Find networks" })
  await discover.click()
  assert(await server.evaluate((node) => node === document.activeElement))
  const port = process.env.BLABBRR_SIM_PORT
  assert.match(port, /^\d+$/)
  await server.fill("127.0.0.1:" + port)
  await panel.getByText("Use an encrypted connection (TLS)").click()
  await panel.getByLabel("Username", { exact: true }).fill("silt")
  const password = panel.getByLabel("Password", { exact: true })
  if (page.viewportSize().width === 1280) {
    await password.fill("wrong horse")
    await password.press("Enter")
    const error = panel.locator(".form-error[data-shown]")
    await error.waitFor({ timeout: 8000 })
    login.error = await error.textContent()
    assert.equal(login.error, "soju did not accept that username and password")
  }
  await password.fill("correct horse")
  await panel.getByRole("button", { name: "Show", exact: true }).click()
  assert.equal(await password.getAttribute("data-masked"), null)
  await discover.click()
  await panel.getByRole("list", { name: "Networks in soju" }).waitFor({ timeout: 4000 })
  const picker = await capture()
  await panel.getByRole("button", { name: "Use another soju login" }).click()
  assert.equal(await server.inputValue(), "127.0.0.1:" + port)
  assert.equal(await password.getAttribute("data-masked"), "")
  assert.equal(await panel.getByRole("checkbox").isChecked(), false)
  return { login, picker }
}

async function measurePicker(panel) {
  const input = panel.getByRole("combobox")
  await input.waitFor()
  await panel.evaluate((node) => Promise.allSettled(node.getAnimations().map((animation) => animation.finished)))
  const list = page.getByRole("listbox")
  assert.equal(await list.count(), 0)
  const read = () => panel.evaluate((node) => {
    const boxes = {}
    function box(key, element) {
      const { x, y, width, height } = element.getBoundingClientRect()
      boxes[key] = [x, y, width, height]
    }
    const picker = node.querySelector("[data-slot=command]")
    const field = picker.querySelector("input")
    const bar = node.querySelector(".sheet-bar")
    box("panel-frame", node)
    box("setup-header", node.querySelector(".sheet-head"))
    box("panel-title", node.querySelector(".sheet-title"))
    box("close", node.querySelector(".sheet-head button"))
    box("tracker-label", picker.querySelector("p"))
    box("tracker-field", field.parentElement.parentElement)
    box("filter", field)
    box("reveal", picker.querySelector("button"))
    box("tracker-hint", picker.lastElementChild)
    box("custom", bar.firstElementChild)
    box("soju", bar.lastElementChild)
    const texts = [node.querySelector(".sheet-title").textContent, picker.querySelector("p").textContent, field.placeholder, picker.lastElementChild.textContent]
    for (const button of bar.children) texts.push(button.firstChild.textContent, button.lastElementChild.textContent)
    return { boxes, texts }
  })
  const closed = await read()
  const [x, y, width, height] = closed.boxes["tracker-field"]
  const captureField = async () => [...await page.screenshot({
    clip: { x, y, width, height }, animations: "disabled", scale: "css",
  })]
  const customButton = panel.getByRole("button", { name: /Another network/ })
  await input.press("Tab")
  assert(await customButton.evaluate(node => node === document.activeElement))
  const placeholder = await captureField()
  await input.press("ArrowDown")
  await list.waitFor()
  await list.evaluate((node) => Promise.allSettled(node.parentElement.getAnimations().map((animation) => animation.finished)))
  assert.deepEqual(await read(), closed)
  const options = list.getByRole("option")
  const count = await options.count()
  assert(count > 2)
  const overlay = await list.evaluate((node) => {
    const box = (element) => {
      const { x, y, width, height } = element.getBoundingClientRect()
      return [x, y, width, height]
    }
    const rows = node.querySelectorAll("[role=option]")
    return { presets: box(node), "preset-1": box(rows[0]), "preset-2": box(rows[1]) }
  })
  await input.press("ArrowUp")
  await page.waitForFunction(() => document.querySelector("[role=option]:last-child")?.getAttribute("aria-selected") === "true")
  await input.press("ArrowDown")
  await input.fill("absent-0000")
  const empty = await list.innerText()
  assert.equal(await options.count(), 0)
  const query = await captureField()
  await input.press("Escape")
  await list.waitFor({ state: "hidden" })
  assert(await panel.isVisible())
  await customButton.click()
  const custom = await measureSetup(panel)
  await panel.locator("summary").click()
  const more = await measureSetup(panel)
  await panel.getByRole("button", { name: "Back to the tracker list" }).click()
  await input.fill("Redacted")
  await list.getByRole("option", { name: /^Redacted/ }).first().click()
  const preset = await measureSetup(panel)
  await panel.getByLabel("Nick", { exact: true }).fill("silt")
  const username = panel.getByLabel("Site username", { exact: true })
  assert.equal(await username.inputValue(), "silt")
  await username.fill("other")
  await panel.getByLabel("Nick", { exact: true }).fill("renamed")
  await panel.getByLabel("IRC key", { exact: true }).fill("example-key")
  await panel.locator("summary").click()
  await panel.getByText(/Also join #red-announce/).click()
  const previews = await panel.locator(".invite-preview code").allTextContents()
  assert.equal(previews.length, 2)
  assert(previews.every((text) => text.includes("other") && text.includes("••••••") && !text.includes("example-key")))
  assert.equal(await panel.getByLabel("IRC key", { exact: true }).count(), 1)
  await panel.getByRole("button", { name: "Type the whole command instead" }).first().click()
  const command = await panel.getByLabel("Invite command", { exact: true }).inputValue()
  assert(command.includes("other example-key"))
  await panel.getByRole("button", { name: "Fill in the parts instead" }).click()
  assert.deepEqual(await panel.locator(".invite-preview code").allTextContents(), previews)
  await panel.getByRole("button", { name: "Back to the tracker list" }).click()
  await input.waitFor()
  await panel.getByRole("button", { name: /^Import from soju/ }).click()
  const soju = await measureSoju(panel)
  await panel.getByRole("button", { name: "Back to the tracker list" }).click()
  await input.waitFor()
  return { ...closed, placeholder, query, overlay, count, empty, custom, more, preset, previews, command, soju }
}

async function measureSetup(panel) {
  await panel.locator(".sheet-form").waitFor()
  return panel.evaluate((node) => {
    const boxes = {}
    const read = (selector) => node.querySelector(selector)
    const box = (key, element) => {
      const { x, y, width, height } = element.getBoundingClientRect()
      boxes[key] = [x, y, width, height]
    }
    read(".sheet-body").scrollTop = 0
    box("panel-frame", node)
    for (const [key, selector] of Object.entries({
      "setup-header": ".sheet-head", "panel-title": ".sheet-title", back: ".sheet-head button:first-child", close: ".sheet-head button:last-child",
      drawer: ".sheet-body", "setup-hint": ".setup-hint", "setup-footer": ".sheet-foot", create: "button[type=submit]", more: "summary", tls: ".form-check",
    })) {
      const element = read(selector)
      if (!element.closest("details:not([open])") || key === "more") box(key, element)
    }
    const fields = Array.from(node.querySelectorAll(".form-field:not(.invite)")).filter((field) => !field.closest("details:not([open])")).map((field, i) => {
      const input = field.querySelector("input")
      const label = field.querySelector("label")
      box("setup-label-" + i, label)
      box("setup-input-" + i, input)
      return [label.textContent, input.placeholder, input.required, input.hasAttribute("data-masked"), input.value, field.querySelector("small")?.textContent ?? ""]
    })
    const preview = read(".invite-preview code")
    if (preview) box("preview-invite_command", preview)
    return {
      boxes, fields, title: read(".sheet-title").textContent, hint: read(".setup-hint").textContent,
      action: read("button[type=submit]").textContent, preview: preview?.textContent,
    }
  })
}

async function measureEditor(panel) {
  const submit = panel.locator("button[type=submit]")
  await submit.waitFor()
  await panel.evaluate((node) => Promise.allSettled(node.getAnimations().map((animation) => animation.finished)))
  const editor = await panel.evaluate((node) => {
    const boxes = {}
    function box(key, element) {
      const { x, y, width, height } = element.getBoundingClientRect()
      boxes[key] = [x, y, width, height]
    }
    box("panel-frame", node)
    box("edit-header", node.querySelector(".sheet-head"))
    box("panel-title", node.querySelector(".sheet-title"))
    box("close", node.querySelector(".sheet-head button"))
    box("drawer", node.querySelector(".sheet-body"))
    box("edit-hint", node.querySelector(".setup-hint"))
    box("edit-footer", node.querySelector(".sheet-foot"))
    box("save-network", node.querySelector("button[type=submit]"))
    box("tls", node.querySelector(".form-check"))
    const fields = Array.from(node.querySelectorAll(".form-field:not(.invite-list)"), (field, i) => {
      const input = field.querySelector("input")
      box("edit-label-" + i, field.querySelector("label"))
      box("edit-input-" + i, input)
      const show = field.querySelector(".secret-input button")
      if (show) box("edit-show-" + i, show)
      return { label: field.querySelector("label").textContent, placeholder: input.placeholder, required: input.required, secret: input.hasAttribute("data-masked") }
    })
    box("invite-0", node.querySelector(".invite-row input"))
    box("remove-invite-0", node.querySelector(".invite-row > button"))
    box("add-invite", node.querySelector(".invite-list > button"))
    return { boxes, fields, title: node.querySelector(".sheet-title").textContent, tls: node.querySelector(".form-check").textContent }
  })
  editor.save = await submit.textContent()
  const website = panel.getByLabel("Website", { exact: true })
  await website.fill("irc.example.invalid")
  assert.equal(await submit.textContent(), editor.save)
  await website.fill("")
  const password = panel.getByLabel("Account password", { exact: true })
  assert.equal(await password.inputValue(), "")
  await password.fill("discard me")
  await panel.getByRole("button", { name: "Remove the saved one" }).click()
  assert(await password.isDisabled())
  assert.equal(await password.inputValue(), "")
  await panel.getByRole("button", { name: "Keep the saved one" }).click()
  assert(await password.isEnabled())
  assert.equal(await submit.textContent(), editor.save)
  await panel.getByRole("button", { name: "Add an invite command" }).click()
  const command = panel.getByLabel("Invite command 2", { exact: true })
  await command.fill("bot join a|b")
  editor.reconnect = await submit.textContent()
  assert.equal(editor.reconnect, "Save and reconnect")
  if (page.viewportSize().width === 1280) {
    await panel.getByRole("button", { name: "Add an invite command" }).click()
    await panel.getByLabel("Invite command 3", { exact: true }).fill("invalid")
    const sent = page.waitForRequest((request) => request.method() === "PUT" && new URL(request.url()).pathname === "/api/networks/1")
    await submit.click()
    const change = (await sent).postDataJSON()
    assert.deepEqual(change.inviteCommands.slice(1), ["bot join a|b", "invalid"])
    assert(!("accountPassword" in change) && !("serverPassword" in change))
    await panel.locator(".form-error[data-shown]").waitFor({ timeout: 5000 })
    assert.match(await panel.locator(".form-error").textContent(), /invite command/)
    assert.equal(await command.inputValue(), "bot join a|b")
    await panel.getByRole("button", { name: "Remove invite command 3" }).click()
  }
  await panel.getByRole("button", { name: "Remove invite command 2" }).click()
  await command.waitFor({ state: "detached", timeout: 3000 })
  assert.equal(await submit.textContent(), editor.save)
  return editor
}

async function measureRemoval(panel) {
  const read = () => panel.evaluate((node) => {
    const boxes = {}
    const measure = (key, element) => {
      const { x, y, width, height } = element.getBoundingClientRect()
      boxes[key] = [x, y, width, height]
      return element.textContent
    }
    measure("remove-network", node)
    const title = measure("alert-title", node.querySelector("[data-slot=alert-dialog-title]"))
    const warning = measure("alert-warning", node.querySelector("[data-slot=alert-dialog-description]"))
    const failure = node.querySelector("[role=alert]")
    const error = failure && measure("alert-error", failure)
    const keys = ["cancel", "disconnect-instead", "confirm"]
    const buttons = Array.from(node.querySelectorAll("button"), (button, i) => ({
      label: measure(keys[i], button), disabled: button.disabled,
    }))
    return { boxes, title, warning, error, buttons }
  })
  const buttons = panel.getByRole("button")
  assert.equal(await panel.getAttribute("role"), "alertdialog")
  for (const label of ["Cancel", "Disconnect instead", "Remove"]) {
    assert.equal(await panel.locator("button:focus").textContent({ timeout: 2000 }), label)
    await page.keyboard.press("Tab")
  }
  const asking = await read()
  const states = { asking }
  for (const [action, index, method, suffix] of [["disconnect", 1, "PUT", "/connected"], ["remove", 2, "DELETE", ""]]) {
    const url = origin + "/api/networks/1" + suffix
    const release = Promise.withResolvers()
    await page.route(url, async (route) => {
      await release.promise
      await route.fulfill({ status: 409, json: { error: "Network changed" } })
    }, { times: 1 })
    try {
      const [request] = await Promise.all([page.waitForRequest(url, { timeout: 3000 }), buttons.nth(index).click()])
      await panel.locator("button:disabled").first().waitFor({ timeout: 3000 })
      assert.equal(request.method(), method)
      if (action === "disconnect") assert.deepEqual(request.postDataJSON(), { connected: false })
      states[action] = await read()
      assert(states[action].buttons.every((button) => button.disabled))
    } finally {
      release.resolve()
    }
    await panel.getByRole("alert").waitFor({ timeout: 3000 })
    states.failed = await read()
    assert.equal(states.failed.error, "Network changed")
    assert.deepEqual(states.failed.buttons, asking.buttons)
  }
  return states
}

async function measureDividers(panel, selectors) {
  return panel.evaluate((node, selectors) => Object.fromEntries(Object.entries(selectors).map(([key, selector]) => {
    const style = getComputedStyle(selector ? node.querySelector(selector) : node)
    const sides = ["Top", "Right", "Bottom", "Left"].map((side) => Number.parseFloat(style["border" + side + "Width"]))
    if (!sides.some(Boolean)) throw new Error("Missing divider on " + key)
    return [key, sides]
  })), selectors)
}

async function measureSettings(width) {
  await page.setViewportSize({ width, height: 800 })
  await page.keyboard.press("Control+,")
  const panel = page.locator('[data-panel="settings"]')
  await panel.locator(".settings-nav button").first().waitFor()
  await panel.evaluate((node) => Promise.allSettled(node.getAnimations().map((animation) => animation.finished)))
  const read = () => panel.evaluate((node) => {
    const boxes = {}
    function box(key, element) {
      if (!element) { boxes[key] = null; return }
      const { x, y, width, height } = element.getBoundingClientRect()
      boxes[key] = [x, y, width, height]
    }
    for (const [key, selector] of Object.entries({
      "panel-frame": null, "settings-header": ".sheet-head", "panel-title": ".sheet-title",
      close: ".sheet-head button:last-child", sections: ".settings-head button[aria-label='Back to Settings']",
      "settings-nav": ".settings-nav", drawer: ".settings-section",
    })) box(key, selector ? node.querySelector(selector) : node)
    const nav = Array.from(node.querySelectorAll(".settings-nav button"), (button) => {
      const name = button.querySelector(".settings-nav-text span").textContent
      box("section-" + name, button)
      const summary = button.querySelector("small")
      box("summary-" + name, summary)
      if (innerWidth >= 1024 && summary.getBoundingClientRect().height > 2 * Number.parseFloat(getComputedStyle(summary).lineHeight) + 1) {
        throw new Error("Settings summary should fit in two lines on desktop: " + name)
      }
      return { name, summary: summary.textContent, current: button.hasAttribute("aria-current") }
    })
    const pings = node.querySelector(".pings")
    const account = node.querySelector(".account-form")
    const controls = Array.from(node.querySelectorAll(".setting"), (group, i) => {
      if (!pings || i === 0) box("setting-" + i, group)
      box("setting-hint-" + i, group.querySelector(".settings-hint, .pings-hint"))
      box("setting-title-" + i, group.querySelector("h3"))
      box("setting-options-" + i, group.querySelector("[data-slot=toggle-group]"))
      const choices = Array.from(group.querySelectorAll("[data-slot=toggle-group-item]"), (item) => ({
        label: item.textContent, selected: item.getAttribute("data-state") === "on",
      }))
      return { title: group.querySelector("h3").textContent, hint: group.querySelector(".settings-hint, .pings-hint")?.textContent ?? null, choices }
    })
    let alerts = null
    if (pings) {
      const input = pings.querySelector("input")
      const add = pings.querySelector(".pings-add button")
      const nick = pings.querySelector("[data-nick]")
      if (input.disabled || !add.disabled || !nick || nick.querySelector("button")) throw new Error("Expected an empty editor with a permanent nick")
      box("ping-list", pings.querySelector(".word-chips"))
      box("ping-input", input)
      box("ping-add", add)
      alerts = { input: input.getAttribute("aria-label"), add: add.textContent, always: nick.title }
    }
    let profile = null
    if (account) {
      box("account-fields", account)
      const fields = Array.from(account.querySelectorAll(".form-field"), (field, i) => {
        const input = field.querySelector("input")
        box("password-input-" + i, input)
        box("password-label-" + i, field.querySelector("label"))
        box("password-hint-" + i, field.querySelector("small"))
        if (input.type !== "password" || !input.required) throw new Error("Account fields must be masked and required")
        return { label: field.querySelector("label").textContent, hint: field.querySelector("small")?.textContent ?? null }
      })
      const save = account.querySelector("button")
      const logout = node.querySelector(".setting > button")
      box("save-password", save)
      box("logout", logout)
      profile = { fields, change: save.textContent, logout: logout.textContent }
    }
    box("status-example", node.querySelector(".status-example"))
    const networks = Array.from(node.querySelectorAll(".network-card"), (card) => {
      const i = card.dataset.network
      box("network-card-" + i, card)
      box("network-name-" + i, card.querySelector("h3"))
      box("network-status-" + i, card.querySelector("p"))
      box("network-phase-" + i, card.querySelector(".phase-dot"))
      const actions = Array.from(card.querySelectorAll("button"), (button, j) => {
        box("network-button-" + i + "-" + j, button)
        return button.textContent.trim()
      })
      return { label: card.getAttribute("aria-label"), name: card.querySelector("h3").textContent, status: card.querySelector("p").textContent, actions }
    })
    if (networks.length) box("network-button-add", node.querySelector(".network-settings > button"))
    const networkList = node.querySelector(".network-settings ul")?.getAttribute("aria-label") ?? null
    return { boxes, title: node.querySelector(".sheet-title").textContent, nav, controls, networks, networkList, profile, alerts }
  })
  const initial = await read()
  const back = panel.getByRole("button", { name: "Back to Settings" })
  async function section(id) {
    await panel.locator('.settings-nav button[data-section="' + id + '"]').click()
    await panel.locator('.settings-section[data-section="' + id + '"]').waitFor()
    if (initial.controls.length === 0) await page.waitForFunction(() => document.activeElement?.ariaLabel === "Back to Settings")
  }
  async function index(id) {
    if (initial.controls.length) return
    await back.click()
    await page.waitForFunction((id) => document.activeElement?.dataset.section === id, id)
  }
  if (!initial.controls.length) await section("chat")
  const chat = initial.controls.length ? initial : await read()
  if (width === 1280) {
    const active = panel.locator(".settings-nav button[aria-current]")
    await page.mouse.move(1, 1)
    chat.current = (await measureControls(active))[0].fill
    await active.hover()
    chat.hover = (await measureControls(active))[0].fill
    await page.mouse.move(1, 1)
  }
  chat.buttons = await measureControls(panel.locator(".setting").first().getByRole("radio"))
  chat.dividers = await measureDividers(panel, {
    "settings-header": ".sheet-head", "setting-1": ".setting + .setting",
  })
  const examples = []
  if (width === 1280) {
    const toggles = panel.locator(".setting").first().locator("[data-slot=toggle-group-item]")
    const saved = await toggles.evaluateAll((items) => items.findIndex((item) => item.dataset.state === "on"))
    await toggles.first().press("ArrowRight")
    await page.waitForFunction(() => document.activeElement?.textContent === "Show each")
    assert.equal(await toggles.first().getAttribute("data-state"), "on")
    for (const toggle of await toggles.all()) {
      await toggle.click()
      await toggle.evaluate((el) => { if (el.dataset.state !== "on") throw new Error("status preference did not change") })
      examples.push(await panel.locator(".status-example").evaluate((example) =>
        Array.from(example.querySelectorAll(".row > .body"), (el) => el.textContent)))
    }
    await toggles.nth(saved).click()
  }
  await index("chat")
  await section("interface")
  const display = await read()
  const sectionBody = panel.locator(".settings-section")
  assert(await sectionBody.evaluate((body) => body.scrollWidth === body.clientWidth))
  if (initial.controls.length) {
    const menu = panel.locator(".settings-nav button").first()
    const before = await menu.boundingBox()
    await sectionBody.evaluate((body) => { body.scrollTop = body.scrollHeight })
    assert(await sectionBody.evaluate((body) => body.scrollTop > 0))
    assert.deepEqual(await menu.boundingBox(), before)
  }
  await index("interface")
  await section("notifications")
  const word = panel.locator(".pings input:enabled")
  await word.waitFor()
  const notifications = await read()
  await word.fill("a")
  await word.press("Enter")
  const refusal = panel.locator(".pings [role=alert][data-shown]")
  await refusal.waitFor()
  notifications.alerts.refusal = await refusal.textContent()
  assert.equal(await word.inputValue(), "a")
  if (width === 1280) {
    await word.fill("docker")
    await panel.locator(".ping-hit mark").first().waitFor()
    assert((await panel.locator(".ping-hit mark").allTextContents()).every((mark) => mark.toLowerCase() === "docker"))
  }
  await index("notifications")
  await section("networks")
  const networks = await read()
  assert.equal(networks.networks.length, 1)
  for (const [action, dialog] of [["Edit", "edit-network"], ["Add a network", "setup"], ["Remove", "remove-network"]]) {
    await panel.getByRole("button", { name: action, exact: true }).click()
    const child = page.locator('[data-panel="' + dialog + '"]')
    await child.waitFor({ timeout: 5000 })
    await panel.waitFor({ state: "hidden" })
    if (action === "Add a network") networks.picker = await measurePicker(child)
    if (action === "Edit") networks.editor = await measureEditor(child)
    if (action === "Remove") {
      networks.removal = await measureRemoval(child)
      await child.getByRole("button", { name: "Cancel" }).click()
    } else await page.keyboard.press("Escape")
    await child.waitFor({ state: "hidden", timeout: 5000 })
    await panel.locator(".network-card").waitFor({ timeout: 5000 })
  }
  await index("networks")
  await section("account")
  const account = await read()
  const inputs = panel.locator(".account-form input[type=password]")
  assert.equal(await inputs.count(), 3)
  await inputs.first().focus()
  await page.keyboard.press("Tab")
  assert(await inputs.nth(1).evaluate((input) => input === document.activeElement))
  const sevenCodePoints = "abcdef🦀"
  const sample = width === 640 ? [sevenCodePoints, sevenCodePoints] : ["different value", "not the same"]
  const changes = []
  const observe = (request) => {
    if (new URL(request.url()).pathname.endsWith("/api/auth/password")) changes.push(request.method())
  }
  page.on("request", observe)
  await inputs.first().fill("demo current")
  await inputs.nth(1).fill(sample[0])
  await inputs.last().fill(sample[1])
  await inputs.last().press("Enter")
  const error = panel.locator(".account-form [role=alert]")
  await error.waitFor({ timeout: 3000 })
  page.off("request", observe)
  assert.deepEqual(changes, [], "Invalid password changes stay local")
  account.profile.sample = sample
  account.profile.refusal = await error.textContent()
  assert.match(account.profile.refusal, width === 640 ? /at least 8 characters/ : /not the same/)
  await index("account")
  await page.keyboard.press("Escape")
  await panel.waitFor({ state: "hidden" })
  return { width, index: initial.controls.length ? null : initial, chat, display, notifications, networks, account, examples }
}

async function measureAppearance(width) {
  await page.setViewportSize({ width, height: 800 })
  const open = async () => {
    if (width < 832) await page.getByRole("button", { name: "Show networks and channels" }).click()
    await page.getByRole("button", { name: "Change the theme" }).click()
    await panel.locator("[cmdk-item][data-selected=true]").waitFor()
    await panel.evaluate((node) => Promise.allSettled(node.getAnimations().map((animation) => animation.finished)))
  }
  const panel = page.locator('[data-panel="appearance"]')
  const field = panel.getByRole("combobox")
  const current = () => page.evaluate(() => document.documentElement.dataset.theme)
  const preview = (id) => page.waitForFunction((id) => document.documentElement.dataset.theme === id, id, { timeout: 5000 })
  const close = async () => {
    await page.keyboard.press("Escape")
    await panel.waitFor({ state: "hidden" })
  }
  const before = await current()
  await open()
  const measured = await panel.evaluate((node) => {
    const boxes = {}
    for (const [name, selector] of Object.entries({
      "panel-frame": null, "appearance-header": "[data-slot=sheet-header]", "appearance-title": "h2",
      "appearance-intro": "p", "appearance-modes": "[data-slot=toggle-group]", "appearance-search": "[data-slot=command-input-wrapper]",
      "drawer": "[cmdk-list]", "appearance-footer": "p:has(kbd)",
    })) {
      const { x, y, width, height } = (selector === null ? node : node.querySelector(selector)).getBoundingClientRect()
      boxes[name] = [x, y, width, height]
    }
    return {
      boxes, placeholder: node.querySelector("input").placeholder,
      modes: node.querySelector('[role="radiogroup"]').getAttribute("aria-label"),
      selected: node.querySelector('[role="radiogroup"] [role="radio"][aria-checked="true"]').textContent,
      title: node.querySelector("h2").textContent, intro: node.querySelector("p").textContent,
      keys: Array.from(node.querySelectorAll("kbd"), (el) => el.textContent),
      ids: Array.from(node.querySelectorAll("[cmdk-item]"), (el) => el.dataset.value),
      chosen: node.querySelector('[aria-label="In use"]').closest("[cmdk-item]").dataset.value,
    }
  })
  assert.equal(measured.chosen, before)
  assert(await field.isVisible())
  assert(await field.evaluate((input) => input.clientWidth > 120 && input.clientHeight >= 24))
  const chosen = panel.locator('[cmdk-item]:has([aria-label="In use"])')
  assert(await chosen.evaluate((row) => {
    const list = row.closest("[cmdk-list]").getBoundingClientRect()
    const rect = row.getBoundingClientRect()
    return rect.top >= list.top && rect.bottom <= list.bottom
  }), "The saved theme must be visible on open")
  const swatch = chosen.locator("[aria-hidden]").filter({ hasText: "Aa" }).first()
  measured.swatchClipped = await swatch.evaluate((node) => getComputedStyle(node).overflow === "hidden")
  assert(measured.swatchClipped, "Clip the palette preview to its rounded border")
  measured.buttons = await measureControls(panel.getByRole("radiogroup").first().getByRole("radio"))
  measured.dividers = await measureDividers(panel, {
    "panel-frame": null, "appearance-header": "[data-slot=sheet-header]",
    "appearance-search": "[data-slot=command-input-wrapper]", "appearance-footer": "p:has(kbd)",
  })
  await field.fill("zzzxxyy")
  measured.empty = await panel.locator("[cmdk-empty]").textContent()
  await field.fill("ka")
  await panel.locator("[cmdk-item]").first().waitFor()
  measured.matches = await panel.locator("[cmdk-item]").evaluateAll((items) => items.map((item) => item.dataset.value))
  await field.press("ArrowDown")
  await preview(measured.matches[1])
  await field.fill("napster")
  await preview("napster")
  assert(await panel.locator("[data-slot=toggle-group-item]").filter({ hasText: /^Dark$/ }).isDisabled())
  await field.fill("catppuccin")
  await preview("catppuccin")
  const row = panel.locator('[cmdk-item][data-value="catppuccin"]')
  measured.swatch = await row.locator(":scope > span").first().boundingBox()
  measured.row = await row.boundingBox()
  const accents = panel.getByRole("radiogroup", { name: /^Accent colour/ })
  measured.accentGroup = await accents.getAttribute("aria-label")
  measured.accents = await accents.getByRole("radio").evaluateAll((items) => items.map((item) => item.getAttribute("aria-label")))
  measured.activeAccent = await accents.getByRole("radio", { checked: true }).getAttribute("aria-label")
  await close()
  await preview(before)
  return measured
}

async function measureJump(panel) {
  const field = panel.getByRole("combobox")
  const snapshot = () => panel.evaluate((node) => {
    const boxes = {}
    for (const [key, selector] of Object.entries({
      "panel-frame": null, "jump-head": "[data-slot=command-input-wrapper]", drawer: "[cmdk-list]",
      "jump-group": "[cmdk-group-heading]", "jump-item": "[cmdk-item]", "jump-icon": "[cmdk-item] svg",
    })) {
      const { x, y, width, height } = (selector === null ? node : node.querySelector(selector)).getBoundingClientRect()
      boxes[key] = [x, y, width, height]
    }
    const names = (selector) => Array.from(node.querySelectorAll(selector), (el) => el.querySelector(".truncate").textContent)
    const rooms = names('[cmdk-item][data-value^="goto-"]')
    if (!node.querySelector("input").value) {
      delete boxes["jump-item"]
      delete boxes["jump-icon"]
    }
    return {
      boxes,
      rooms,
      names: names('[cmdk-item]:not([data-value^="goto-"])'),
      groups: Array.from(node.querySelectorAll("[cmdk-group-heading]"), (el) => el.textContent),
      placeholder: node.querySelector("input").placeholder,
    }
  })
  const initial = await snapshot()
  initial.dividers = await measureDividers(panel, { "jump-head": "[data-slot=command-input-wrapper]" })
  const otherRooms = await page.locator(".app > .sidebar .room:not([aria-current=page]) .room-name").allTextContents()
  for (const name of otherRooms) assert(initial.rooms.includes(name))
  assert(!initial.rooms.includes(await page.locator(".stage-title h1").textContent()))
  await field.fill("#announce")
  await panel.getByText('Search history for "#announce"', { exact: true }).waitFor()
  const room = await snapshot()
  assert.deepEqual(room.rooms, ["#announce"])
  await field.fill("tracker")
  await panel.getByText("Add a network", { exact: true }).waitFor()
  await panel.getByText('Search history for "tracker"', { exact: true }).waitFor()
  const filtered = await snapshot()
  await field.press("ArrowUp")
  assert.equal(await panel.locator("[cmdk-item][aria-selected=true] .truncate").textContent(), filtered.names.at(-1))
  await field.press("ArrowDown")
  assert.equal(await panel.locator("[cmdk-item][aria-selected=true] .truncate").textContent(), filtered.names[0])
  await panel.locator("[cmdk-item]").nth(1).hover()
  assert.equal(await panel.locator("[cmdk-item][aria-selected=true] .truncate").textContent(), filtered.names[1])
  await field.press("ArrowDown")
  assert.equal(await panel.locator("[cmdk-item][aria-selected=true] .truncate").textContent(), filtered.names[2])
  await page.mouse.move(1, 1)
  await field.fill("zzzxxyz")
  await panel.getByText('Search history for "zzzxxyz"', { exact: true }).waitFor()
  const single = await snapshot()
  return { initial, room, filtered, single }
}

async function measureNetworkGroups() {
  const sidebar = page.locator("nav.sidebar")
  const option = async (name, value) => {
    await page.keyboard.press("Control+,")
    const panel = page.locator('[data-panel="settings"]')
    await panel.locator('.settings-nav button[data-section="interface"]').click()
    await savePreference(page, "networkClick", value, () => panel.getByRole("radio", { name }).click())
    await dismissPanel(page, "settings")
  }
  const fold = sidebar.locator(".network-fold")
  const name = sidebar.locator(".network-head")
  const toggle = async (button) => {
    const read = async () => (await button.getAttribute("aria-expanded")) === "true"
    const open = await read()
    await button.click()
    const closed = await read()
    await sidebar.locator('.room[aria-current="page"]').waitFor()
    await button.click()
    const states = [open, closed, await read()]
    assert.deepEqual(states, [true, false, true])
    return states
  }
  const separate = await toggle(fold)
  await option("Collapses its channels", "fold")
  await fold.waitFor({ state: "detached" })
  const combined = await toggle(name)
  await option("Opens server messages", "messages")
  await fold.waitFor()
  const networkMenu = sidebar.getByRole("button", { name: "Simnet options" })
  await networkMenu.click()
  await page.getByRole("menuitem", { name: "Mute Simnet" }).click()
  const muted = sidebar.locator("section.muted-group")
  const head = muted.locator(".muted-head")
  await head.waitFor()
  const readMuted = () => head.evaluate((node) => ({
    expanded: node.getAttribute("aria-expanded") === "true",
    label: Array.from(node.querySelectorAll("span"), (span) => span.textContent).join(" "),
  }))
  const states = [await readMuted()]
  await head.click()
  states.push(await readMuted())
  await head.click()
  states.push(await readMuted())
  const group = await muted.getAttribute("aria-label")
  await networkMenu.click()
  await page.getByRole("menuitem", { name: "Unmute Simnet" }).click()
  await muted.waitFor({ state: "detached" })
  return { label: await sidebar.getAttribute("aria-label"), separate, combined, group, states }
}

async function measureFonts() {
  const { family, close } = await renderedFonts(page)
  const result = []
  for (const { id, swatch } of catalog.themes) {
    for (const mode of Object.keys(swatch)) {
      await page.evaluate(({ theme, mode }) => {
        const newValue = JSON.stringify({ theme, mode, variations: {} })
        window.dispatchEvent(new StorageEvent("storage", { key: "snug.theme", newValue }))
      }, { theme: id, mode })
      await page.waitForFunction(({ id, mode }) =>
        document.documentElement.dataset.theme === id &&
        document.querySelector('meta[name="color-scheme"]').content === mode, { id, mode })
      await page.evaluate(async () => {
        document.querySelector(".search-filter code").getBoundingClientRect()
        await document.fonts.ready
      })
      result.push({ id, mode, body: await family(".search-tips p"), mono: await family(".search-filter code") })
    }
  }
  await page.evaluate(() => {
    const key = "snug.theme"
    window.dispatchEvent(new StorageEvent("storage", { key, newValue: localStorage.getItem(key) }))
  })
  await page.waitForFunction(() => document.documentElement.dataset.theme === "meridian" &&
    document.querySelector('meta[name="color-scheme"]').content === "dark")
  await close()
  return result
}

async function measureSearch() {
  const cutoff = "after:2001-01-02 before:" + new Date(Date.now() - 2 * 86_400_000).toISOString().slice(0, 10)
  await page.keyboard.press("Control+f")
  const panel = page.locator('[data-panel="search"]')
  const input = panel.getByRole("searchbox")
  await panel.locator(".search-tips").waitFor()
  await panel.evaluate((node) => Promise.all(node.getAnimations().map((animation) => animation.finished)))
  const snapshot = () => panel.evaluate((node) => {
    const boxes = {}
    for (const key of ["search-head", "search-input", "search-scope", "search-results", "search-keys", "search-filter", "hit-day-label", "hit-meta", "hit-text"]) {
      const rect = node.querySelector("." + key)?.getBoundingClientRect()
      if (rect) boxes[key] = [rect.x, rect.y, rect.width, rect.height]
    }
    return {
      boxes,
      placeholder: node.querySelector("input").placeholder,
      scope: node.querySelector('.search-places[role="radiogroup"]').getAttribute("aria-label"),
      selected: node.querySelector('.search-place[role="radio"][aria-checked="true"] .truncate').textContent,
      tabs: Array.from(node.querySelectorAll(".search-place .truncate"), (el) => el.textContent),
      tips: Array.from(node.querySelectorAll(".search-filter code"), (el) => el.textContent),
      keys: Array.from(node.querySelectorAll(".search-keys kbd"), (el) => el.textContent),
      message: node.querySelector(".search-message p, .search-tips p")?.textContent ?? null,
      button: node.querySelector(".search-message button")?.firstChild.textContent ?? null,
      filters: Array.from(node.querySelectorAll(".search-chips .chip"), (el) => el.textContent),
      day: node.querySelector(".hit-day")?.getAttribute("aria-label") ?? null,
      time: node.querySelector(".hit-meta time")?.textContent ?? null,
      firstHit: node.querySelector(".hit")?.id.split("-").at(-1) ?? null,
      showPlace: !!node.querySelector(".hit-place"),
      more: node.querySelector(".more")?.textContent ?? null,
    }
  })
  const initial = await snapshot()
  initial.controls = await measureControls(panel.locator(".search-place, .search-switch kbd"))
  const fonts = await measureFonts()
  initial.dividers = await measureDividers(panel, { "search-head": ".search-head", "search-scope": ".search-scope", "search-keys": ".search-keys" })
  const shadow = await panel.locator(".search-head").evaluate((el) => getComputedStyle(el).boxShadow)
  const focus = /0px -(\d+)px 0px 0px inset$/.exec(shadow)
  assert(focus, "Search needs a visible focus indicator")
  initial.focusHeight = Number(focus[1])
  await input.press("Tab")
  await input.fill(cutoff)
  await panel.locator(".search-chips .chip").nth(1).waitFor()
  await panel.locator('.hit[aria-disabled="false"]').first().waitFor()
  const mentions = await snapshot()
  await input.press("Tab")
  await input.fill("zzzznomatchx9876543")
  const expand = panel.getByRole("button", { name: /Search everywhere/ })
  await expand.waitFor()
  const empty = await snapshot()
  await expand.click()
  await panel.locator(".search-message p", { hasText: /^Nothing matches\.$/ }).waitFor()
  const global = await snapshot()
  assert.ok(await input.evaluate((field) => field === document.activeElement), "Keep typing after expanding the search")
  await input.fill(`docker ${cutoff}`)
  await panel.locator(".hit mark").first().waitFor()
  await panel.locator(".more").waitFor()
  const hits = await snapshot()
  await input.press("ArrowDown")
  assert.equal(await panel.locator(".hit[aria-selected=true]").getAttribute("data-index"), "1")
  await input.press("Shift+Tab")
  await panel.locator(".hit").first().waitFor()
  await panel.locator(".search-scope[data-busy]").waitFor({ state: "hidden" })
  const local = await snapshot()
  assert(!local.showPlace && hits.showPlace)
  const count = await panel.locator(".hit").count()
  await panel.locator(".more").click()
  await page.waitForFunction((before) => document.querySelectorAll(".hit").length > before, count)
  await page.route("**/api/search?*", (route) => route.fulfill({ status: 503, json: { error: "unavailable" } }), { times: 1 })
  await input.fill("hardlinks")
  await input.press("Enter")
  await panel.getByRole("alert").waitFor({ timeout: 6_000 })
  const failure = await snapshot()
  await panel.getByRole("button", { name: "Search again" }).click()
  await panel.locator(".hit mark").first().waitFor()
  assert.ok(await input.evaluate((field) => field === document.activeElement), "Keep typing after retrying the search")
  await input.press("Tab")
  await input.press("Escape")
  await panel.waitFor({ state: "hidden" })
  return { cutoff, initial, mentions, empty, global, hits, local, failure, fonts }
}

async function measurePeople(selector) {
  const panel = page.locator(selector)
  await panel.locator(".member").first().waitFor()
  const { rows, boxes } = await panel.evaluate((node) => {
    const rows = Array.from(node.querySelectorAll(".member"), (member) => {
      const box = member.getBoundingClientRect()
      const nick = member.querySelector(".member-nick").getBoundingClientRect()
      const more = member.parentElement.querySelector(".member-menu")?.getBoundingClientRect()
      return {
        height: box.height,
        inset: member.querySelector(".role") ? nick.x - box.x : null,
        fits: nick.top >= box.top && nick.bottom <= box.bottom && (!more || (more.top >= box.top && more.bottom <= box.bottom)),
      }
    })
    const rect = (selector) => {
      const box = (selector ? node.querySelector(selector) : node)?.getBoundingClientRect()
      return box ? [box.x, box.y, box.width, box.height] : null
    }
    const boxes = {
      "people-panel": rect(), "people-filter": rect(".search-input"), "people-title": rect(".sheet-title"),
      "close-people": rect(".sheet-head button"), "people-total": rect(".members-total"), people: rect(".members"),
      "group-owner": rect('.members-heading[aria-label^="Owners,"]'), "member-CopperComet": rect('button[title="Mention CopperComet"]'),
    }
    return { rows, boxes }
  })
  assert(rows.length, "Missing members in " + selector)
  const invalid = rows.filter((row) => row.height !== 28 || !row.fits)
  assert.deepEqual(invalid, [], "Compact member rows must contain names and moderation buttons in " + selector)
  assert.equal(new Set(rows.map((row) => row.inset).filter((x) => x !== null)).size, 1, "ranked names should line up")
  return boxes
}

try {
  await page.locator(".room").first().waitFor()
  for (const [key, name] of [["k", "palette"], ["f", "search"], [",", "settings"], ["/", "shortcuts"]]) {
    await page.evaluate(() => document.activeElement.blur())
    await page.keyboard.press("Control+" + key)
    const panel = page.locator(`[data-panel="${name}"]`)
    await panel.waitFor()
    await page.keyboard.press(name === "search" ? "Escape" : "Control+" + key)
    await panel.waitFor({ state: "hidden" })
  }
  await page.click(".room:has-text('#lounge')")
  await page.waitForFunction(() => document.querySelector(".stage-title h1")?.textContent === "#lounge" && document.documentElement.dataset.theme === "meridian")
  const member = page.locator('.people-dock button[title="Mention CopperComet"]')
  const composer = page.locator(".composer textarea")
  await member.click()
  assert.equal(await composer.inputValue(), "CopperComet: ")
  await composer.fill("CopperComet: hey 🦀    ")
  await member.click()
  assert.equal(await composer.inputValue(), "CopperComet: hey 🦀 CopperComet ")
  await composer.fill("")
  const networks = {}
  const options = page.locator(".sidebar .network-menu").first()
  await options.hover()
  const grip = page.locator(".sidebar .network-grip").first()
  networks.grip = await grip.evaluate((node) => {
    const box = node.getBoundingClientRect()
    return { width: box.width, opacity: Number(getComputedStyle(node).opacity) }
  })
  assert.equal(networks.grip.opacity, 1)
  await options.click()
  const entries = page.locator('[role="menu"][data-state="open"] [role="menuitem"]')
  await entries.first().waitFor()
  networks.actions = (await entries.allTextContents()).filter((label) => label !== "Mark all as read")
  assert(!networks.actions.some((label) => label.startsWith("Move ")))
  await entries.filter({ hasText: "Edit network" }).hover()
  const triggerBox = await options.boundingBox()
  const menuBox = await page.locator('[role="menu"][data-state="open"]').boundingBox()
  networks.right = triggerBox.x + triggerBox.width - menuBox.x - menuBox.width
  networks.gap = menuBox.y - triggerBox.y - triggerBox.height
  assert(Math.abs(networks.right) < 1)
  networks.openOpacity = await options.evaluate((node) => Number(getComputedStyle(node).opacity))
  assert.equal(networks.openOpacity, 1)
  await entries.filter({ hasText: "Collapse channels" }).click()
  await page.locator(".sidebar .network-row").first().click({ button: "right" })
  await entries.filter({ hasText: "Expand channels" }).click()
  await entries.first().waitFor({ state: "detached" })
  networks.groups = await measureNetworkGroups()
  const search = await measureSearch()
  const settingsViews = []
  for (const width of [1280, 640, 639, 390]) settingsViews.push(await measureSettings(width))
  const appearance = [await measureAppearance(1280), await measureAppearance(720)]
  await page.setViewportSize({ width: 1280, height: 800 })
  await page.locator(".app > .sidebar").waitFor()
  const conversations = {}
  const menuFor = async (name) => {
    await page.locator(".sidebar .room", { hasText: name }).first().click({ button: "right" })
    await entries.first().waitFor()
    return (await entries.allTextContents()).filter((label) => label !== "Mark as read")
  }
  conversations.channel = await menuFor("#help")
  await entries.filter({ hasText: "Channel settings" }).click()
  const channel = page.locator('[data-panel="channel"]')
  await channel.locator(".channel-switches").waitFor()
  await channel.evaluate((node) => Promise.all(node.getAnimations().map((animation) => animation.finished)))
  conversations.switches = await channel.locator(".channel-switches .form-check").evaluateAll((rows) => rows.map((row) => [
    row.querySelector(":scope > span").textContent, row.querySelector("[role=checkbox]").hasAttribute("disabled"), row.querySelector("[role=checkbox]").getAttribute("aria-checked") === "true",
  ]))
  conversations.values = await channel.locator(".channel-value").allTextContents()
  conversations.lists = await channel.locator(".channel-list summary").evaluateAll((rows) => rows.map((row) => Array.from(row.children, (child) => child.textContent).join(" ")))
  conversations.dialog = await channel.boundingBox()
  conversations.title = await channel.locator(".sheet-title").textContent()
  const topic = channel.getByRole("textbox", { name: "Topic" })
  conversations.topic = await topic.inputValue()
  conversations.locked = !(await topic.isEditable())
  assert.equal(conversations.locked, true)
  assert.equal(conversations.topic, "Ask here, wait for an answer.")
  await channel.getByRole("button", { name: "Close" }).click()
  await channel.waitFor({ state: "hidden" })
  assert.equal(await page.locator(".stage-title h1").textContent(), "#lounge")
  const readTopic = async () => {
    const trigger = page.locator(".stage-title .topic-line")
    await trigger.click()
    const dialog = page.locator('[data-panel="topic"]')
    await dialog.waitFor()
    await dialog.evaluate((node) => Promise.all(node.getAnimations().map((animation) => animation.finished)))
    const content = await dialog.evaluate((node) => {
      const body = node.querySelector(".topic-full")
      return {
        title: node.querySelector('[data-slot="dialog-title"]').textContent,
        credit: node.querySelector('[data-slot="dialog-description"]')?.textContent ?? "",
        text: body.textContent,
        links: Array.from(body.querySelectorAll("a"), (a) => a.href),
        bold: Array.from(body.querySelectorAll("[data-bold]"), (span) => span.textContent),
        edit: node.querySelector(".topic-actions button")?.textContent ?? null,
        lineHeight: Number.parseFloat(getComputedStyle(body).lineHeight),
      }
    })
    return { ...content, line: await trigger.textContent(), dialog: await dialog.boundingBox() }
  }
  const lounge = await readTopic()
  assert.deepEqual(lounge.bold, ["No spoilers"])
  assert.deepEqual(lounge.links, ["https://simnet.test/rules"])
  await page.locator(".topic-actions button").click()
  await channel.locator(".channel-switches").waitFor()
  assert.equal(await channel.locator(".sheet-title").textContent(), "#lounge settings")
  await page.keyboard.press("Escape")
  await channel.waitFor({ state: "hidden" })
  await page.locator(".sidebar .network-head").first().click()
  await page.locator(".stage-title .topic-line", { hasText: "Message of the day" }).waitFor()
  await checkSelection(page.locator(".sidebar .network-head").first())
  const server = await readTopic()
  assert.equal(server.edit, null)
  assert(server.text.includes("\n\n"))
  await page.keyboard.press("Escape")
  await page.locator('[data-panel="topic"]').waitFor({ state: "hidden" })
  await page.waitForFunction(() => document.activeElement?.matches(".topic-line"))
  conversations.topics = { lounge, server }
  const rosters = {}
  await page.click(".room:has-text('#announce')")
  await page.locator(".people-dock .sheet-title", { hasText: "#announce" }).waitFor()
  rosters.small = await measurePeople(".people-dock")
  await page.click(".room:has-text('#lounge')")
  await member.waitFor()
  const compose = await measureComposer()
  const pending = await measurePending()
  const suggestions = await measureMentions()
  const messageActions = await measureMessageActions()
  const layouts = []
  const measure = async (width, size) => {
    await page.setViewportSize({ width, height: 800 })
    const expected = sidePanels({ wide: width >= wide, roomy: width >= roomy, channels: true, people: true, hasMembers: true })
    await page.locator(".app > .sidebar").waitFor({ state: expected.channels === "Dock" ? "visible" : "detached" })
    await page.locator(".app > .people-dock").waitFor({ state: expected.people === "Dock" ? "visible" : "detached" })
    await page.waitForSelector(".stage .row[data-lead] .body")
    await page.evaluate(async () => {
      await document.fonts.ready
      await new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done)))
    })
    const measured = await page.evaluate((size) => {
      const rect = (selector) => {
        const box = document.querySelector(selector)?.getBoundingClientRect()
        return box ? [box.x, box.y, box.width, box.height] : null
      }
      const body = document.querySelector(".stage .row[data-lead]:not([data-quote]) .body")
      const message = body.getBoundingClientRect()
      return {
        width: innerWidth, height: innerHeight, size,
        boxes: {
          sidebar: rect(".app > .sidebar"), conversation: rect(".stage"), "people-panel": rect(".app > .people-dock"),
          "jump-to": rect(".app > .sidebar .sidebar-tools .tool:first-child"),
          search: rect(".app > .sidebar .sidebar-tools .tool:nth-child(2)"),
          mentions: rect(".app > .sidebar .sidebar-tools .tool:nth-child(3)"),
          "active-room": rect('.app > .sidebar .room[aria-current="page"]'),
          "add-network": rect(".app > .sidebar .add-network"),
          appearance: rect(".app > .sidebar .sidebar-foot button:nth-child(2)"),
          settings: rect(".app > .sidebar .sidebar-foot button:nth-child(3)"),
          channels: rect(".stage-head > button:first-child"), find: rect(".stage-head > button:nth-last-child(2)"),
          pings: rect(".stage-head > button:last-child"),
          header: rect(".stage-head"), composer: rect(".composer textarea"), send: rect(".composer .send"),
        },
        messageStart: message.x, messageWidth: message.width,
        lineHeight: Number.parseFloat(getComputedStyle(body.querySelector(".text")).lineHeight),
      }
    }, textSizes.indexOf(size))
    assert.equal(Boolean(measured.boxes["people-panel"]), expected.people === "Dock", "People dock at " + width)
    if (expected.people === "Dock") Object.assign(measured.boxes, await measurePeople(".people-dock"))
    layouts.push(measured)
  }
  const wide = layout.wide * 16
  const roomy = layout.roomy * 16
  for (const width of [1280, roomy, roomy - 1, 1040, wide, wide - 1, 720]) await measure(width, "default")
  await page.setViewportSize({ width: 720, height: 760 })
  await page.locator(".head-people").click()
  rosters.narrow = await measurePeople('.panes[data-shown="end"] [data-pane="end"]')
  await page.locator('[data-pane="end"] .sheet-head button').click()
  const dialogs = {}
  await page.setViewportSize({ width: 1040, height: 760 })
  await page.locator(".app > .sidebar").waitFor()
  await page.locator(".head-people").click()
  const sheet = page.locator('[data-panel="members"]')
  await sheet.waitFor()
  await sheet.evaluate((node) => Promise.all(node.getAnimations().map((animation) => animation.finished)))
  rosters.sheet = await measurePeople('[data-panel="members"]')
  await sheet.getByRole("searchbox").fill("copper")
  await sheet.locator(".members-total", { hasText: "1 of " }).waitFor()
  const { total, summary } = await sheet.evaluate((node) => ({
    total: document.querySelector(".head-people span").textContent,
    summary: node.querySelector(".members-total").textContent,
  }))
  assert.equal(summary, `1 of ${total} people`)
  assert.equal(await sheet.locator('[aria-label="Moderate CopperComet"]').count(), 0)
  await sheet.getByRole("searchbox").fill("SiteBridge")
  const trigger = sheet.getByRole("button", { name: "Moderate SiteBridge" })
  const actions = page.locator('[role="menu"][data-state="open"] [role="menuitem"]')
  const moderate = page.locator('[data-panel="moderate"]')
  const nick = sheet.locator('button[title="Mention SiteBridge"]')
  await trigger.waitFor()
  await nick.focus()
  await page.keyboard.press("Shift+F10")
  await actions.first().waitFor()
  rosters.nickActions = (await actions.allTextContents()).slice(0, 3)
  assert.deepEqual(rosters.nickActions, ["Mention", "Message", "Search messages"])
  await page.keyboard.press("Escape")
  await nick.and(page.locator(":focus")).waitFor({ timeout: 3000 })
  await page.keyboard.press("Tab")
  await trigger.and(page.locator(":focus")).waitFor({ timeout: 3000 })
  await page.keyboard.press("Enter")
  await actions.first().waitFor()
  await page.mouse.move(100, 240)
  assert.equal(await sheet.locator(".member-menu[data-state=open]").evaluate((button) => getComputedStyle(button).opacity), "1")
  await page.keyboard.press("Escape")
  await trigger.and(page.locator(":focus")).waitFor({ timeout: 3000 })
  rosters.prompts = {}
  for (const kind of ["Ban", "Quiet", "Kick"]) {
    await trigger.click()
    await actions.first().waitFor()
    rosters.actions = await actions.allTextContents()
    assert.deepEqual(rosters.actions, ["Give op", "Give voice", "Quiet…", "Kick…", "Ban…"])
    await actions.filter({ hasText: kind + "…" }).click()
    await moderate.waitFor()
    rosters.prompts[kind] = await moderate.evaluate((dialog) => ({
      title: dialog.querySelector("h2").textContent,
      mask: dialog.querySelector(".moderate-mask")?.textContent ?? null,
      reason: dialog.querySelector("input")?.maxLength ?? null,
      kick: dialog.querySelector('[role="checkbox"]')?.getAttribute("aria-checked") ?? null,
      width: dialog.offsetWidth,
    }))
    if (kind === "Ban") {
      assert.equal(await moderate.getByRole("checkbox").isChecked(), true)
      await moderate.getByRole("checkbox").click()
      await moderate.getByRole("button", { name: "Cancel" }).click()
    } else await page.keyboard.press("Escape")
    await moderate.waitFor({ state: "hidden" })
    await trigger.and(page.locator(":focus")).waitFor({ timeout: 3000 })
    assert.equal(await sheet.getByRole("searchbox").inputValue(), "SiteBridge")
  }
  await sheet.locator(".sheet-head button").click()
  await sheet.waitFor({ state: "hidden" })
  await page.locator(".head-people:focus").waitFor({ timeout: 3000 })
  const form = page.locator('[data-panel="conversation"]')
  const join = page.locator(".sidebar .network-join").first()
  await join.click()
  await form.waitFor()
  await form.evaluate((node) => Promise.all(node.getAnimations().map((animation) => animation.finished)))
  dialogs.conversation = await form.boundingBox()
  await form.getByLabel("Channel key (optional)").fill("masked")
  assert.equal(await form.getByLabel("Channel key (optional)").evaluate((field) => getComputedStyle(field).webkitTextSecurity), "disc")
  await page.keyboard.press("Escape")
  await form.waitFor({ state: "hidden" })
  for (const [name, shortcut] of [["settings", "Control+,"], ["search", "Control+f"], ["palette", "Control+k"], ["shortcuts", "Control+/"], ["setup", null]]) {
    if (shortcut) await page.keyboard.press(shortcut)
    else await page.getByRole("button", { name: "Add a network", exact: true }).click()
    const panel = page.locator(`[data-panel="${name}"]`)
    await panel.waitFor()
    if (name === "setup") await panel.getByPlaceholder("Find your tracker").waitFor()
    await panel.evaluate((node) => Promise.all(node.getAnimations().map((animation) => animation.finished)))
    dialogs[name] = await panel.boundingBox()
    if (name === "palette") dialogs.jump = await measureJump(panel)
    if (name === "shortcuts") {
      const titles = await panel.locator("dt").allTextContents()
      assert.ok(titles.includes("Next unread conversation") && titles.includes("Recall sent text"))
    }
    await page.keyboard.press("Escape")
    await panel.waitFor({ state: "hidden" })
  }
  await page.setViewportSize({ width: 1280, height: 800 })
  for (const size of textSizes.filter((value) => value !== "default")) {
    const panel = await openSettings(page, "interface")
    await panel.locator(`button[data-size="${size}"]`).click()
    await page.keyboard.press("Escape")
    await panel.waitFor({ state: "hidden" })
    await page.waitForSelector(`html[data-text="${size}"]`)
    await measure(1280, size)
  }
  const settings = await openSettings(page, "interface")
  await settings.locator('button[data-size="default"]').click()
  await page.keyboard.press("Escape")
  await settings.waitFor({ state: "hidden" })
  const previews = await measurePreviewCards(page)
  const port = process.env.BLABBRR_SIM_PORT
  assert.match(port, /^\d+$/)
  await page.getByRole("button", { name: "Add a network", exact: true }).click()
  const setup = page.locator('[data-panel="setup"]')
  await setup.getByRole("button", { name: /^Import from soju/ }).click()
  await setup.getByLabel("Server", { exact: true }).fill(`127.0.0.1:${port}`)
  await setup.getByText("Use an encrypted connection (TLS)").click()
  await setup.getByLabel("Username", { exact: true }).fill("silt")
  await setup.getByLabel("Password", { exact: true }).fill("correct horse")
  await setup.getByRole("button", { name: "Find networks" }).click()
  const choices = setup.getByRole("list", { name: "Networks in soju" })
  await choices.waitFor()
  const soju = []
  for (const [index, label] of [[null, "Import 2 networks"], [0, "Import 1 network"], [1, "Import 0 networks"]]) {
    if (index !== null) await choices.getByRole("checkbox").nth(index).click()
    const button = setup.getByRole("button", { name: label, exact: true })
    await button.waitFor()
    const disabled = await button.isDisabled()
    assert.equal(disabled, index === 1)
    soju.push({ label, disabled })
  }
  await page.keyboard.press("Escape")
  await setup.waitFor({ state: "hidden" })
  await page.keyboard.press("Control+k")
  const palette = page.locator('[data-panel="palette"]')
  await palette.locator("[cmdk-item][aria-selected=true]").waitFor()
  const colors = await page.evaluate(async (themes) => {
    const root = document.documentElement
    const probe = document.createElement("span")
    document.body.appendChild(probe)
    const lab = (selector, property = "color") => {
      const node = document.querySelector(selector)
      for (const motion of node.getAnimations()) if (motion instanceof CSSTransition) motion.finish()
      const color = getComputedStyle(node)[property]
      probe.style.color = `oklab(from ${color} l a b)`
      const value = getComputedStyle(probe).color
      if (!value.startsWith("oklab(")) throw new Error(`Cannot measure ${selector} ${property} in Oklab: ${value}`)
      return value.slice(6, -1).split(" ").map(Number)
    }
    const radius = (selector) => Number.parseFloat(getComputedStyle(document.querySelector(selector)).borderTopLeftRadius)
    const results = []
    for (const { id, swatch, variations } of themes) {
      for (const mode of Object.keys(swatch)) {
        for (const variant of variations.length ? variations : [null]) {
          const variation = variant?.id
          const newValue = JSON.stringify({ theme: id, mode, variations: { [id]: variation } })
          window.dispatchEvent(new StorageEvent("storage", { key: "snug.theme", newValue }))
          const until = performance.now() + 5000
          while (root.dataset.theme !== id || root.dataset.variation !== variation || document.querySelector('meta[name="color-scheme"]').content !== mode) {
            if (performance.now() > until) throw new Error(`Could not apply ${id} in ${mode} mode`)
            await new Promise(requestAnimationFrame)
          }
          results.push({
            id, mode, variation,
            brand: lab(".sidebar .brand"), caption: lab(".stage-title p"),
            activeText: lab('.room[aria-current="page"] .room-name'),
            choiceRadius: radius("[cmdk-item][aria-selected=true]"),
            roomRadius: radius('.room[aria-current="page"]'), toolRadius: radius(".sidebar-foot .add-network"),
            sidebar: lab(".sidebar", "backgroundColor"), active: lab('.room[aria-current="page"]', "backgroundColor"),
            border: lab(".stage-head", "borderBottomColor"),
            chosen: lab("[cmdk-item][aria-selected=true]", "backgroundColor"),
            chosenText: lab("[cmdk-item][aria-selected=true] .truncate"),
          })
        }
      }
    }
    probe.remove()
    return results
  }, catalog.themes)
  await page.keyboard.press("Escape")
  await palette.waitFor({ state: "hidden" })
  await composer.fill("/query CopperComet Hello from Chromium")
  await composer.press("Enter")
  await page.waitForFunction(() => document.querySelector(".stage-title h1")?.textContent === "CopperComet")
  const privateRooms = []
  const query = page.locator('.sidebar .room[aria-current="page"]', { hasText: "CopperComet" })
  const heading = page.locator(".network-rooms").filter({ has: page.locator('.room[aria-current="page"]') }).locator(".list-label")
  await page.evaluate(() => {
    const newValue = JSON.stringify({ theme: "meridian", mode: "dark", variations: {} })
    window.dispatchEvent(new StorageEvent("storage", { key: "snug.theme", newValue }))
  })
  await page.waitForSelector('html[data-theme="meridian"][data-scheme="dark"]')
  for (const [size, value] of textSizes.entries()) {
    await page.evaluate((value) => { document.documentElement.dataset.text = value }, value)
    const { label, row, name } = await heading.evaluate((node) => {
      const box = node.getBoundingClientRect()
      const style = getComputedStyle(node)
      const current = node.closest(".network-rooms").querySelector('.room[aria-current="page"]')
      return {
        label: { text: node.textContent, x: box.x + parseFloat(style.paddingLeft), bottom: box.bottom, top: parseFloat(style.paddingTop) },
        row: current.getBoundingClientRect().toJSON(),
        name: current.querySelector(".room-name").getBoundingClientRect().toJSON(),
      }
    })
    assert.equal(label.text, "Private")
    assert.ok(Math.abs(label.x - name.x) < 0.1)
    assert.ok(Math.abs(label.bottom - row.y) < 0.1, JSON.stringify({ label, row, value }))
    const [room] = await measureControls(query)
    privateRooms.push({ size, label, indent: name.x - row.x, ink: room.ink, style: await measureControls(heading) })
  }
  await checkSelection(query)
  conversations.query = await menuFor("CopperComet")
  await page.getByRole("menuitem", { name: "Close private chat" }).click()
  await page.locator(".room", { hasText: "CopperComet" }).waitFor({ state: "detached" })
  await composer.fill("/query coppercomet")
  await composer.press("Enter")
  await query.waitFor()
  await page.getByText("Hello from Chromium", { exact: true }).first().waitFor()
  await composer.fill("/qu")
  const commands = page.getByRole("listbox", { name: "Commands" })
  await commands.waitFor()
  conversations.commands = await commands.locator(".mention-nick").allTextContents()
  assert.deepEqual(conversations.commands, ["/query", "/quote"])
  await composer.press("ArrowDown")
  await composer.press("ArrowUp")
  await composer.press("Tab")
  assert.equal(await composer.inputValue(), "/query ")
  await composer.fill("/query CopperComet")
  await composer.press("Enter")
  await page.waitForFunction(() => document.querySelector(".composer textarea").value === "")
  await composer.fill("unfinished")
  await composer.press("ArrowUp")
  assert.equal(await composer.inputValue(), "/query CopperComet")
  await composer.press("ArrowDown")
  assert.equal(await composer.inputValue(), "unfinished")
  await composer.fill("")
  await page.click(".room:has-text('#lounge')")
  await page.setViewportSize({ width: 1280, height: 800 })
  await member.click({ button: "right" })
  await page.getByRole("menuitem", { name: "Search messages", exact: true }).click()
  const byNick = page.locator('[data-panel="search"]')
  await byNick.waitFor()
  assert.equal(await byNick.locator("input").first().inputValue(), "from:CopperComet")
  await page.keyboard.press("Escape")
  await byNick.waitFor({ state: "hidden" })
  await member.click({ button: "right" })
  await page.getByRole("menuitem", { name: "Message", exact: true }).click()
  await query.waitFor()
  await options.click()
  await entries.filter({ hasText: "Start a private chat" }).click()
  await form.getByLabel("Nickname").fill("BlueMoon")
  await form.getByRole("button", { name: "Open chat" }).click()
  await page.locator('.sidebar .room[aria-current="page"]', { hasText: "BlueMoon" }).waitFor()
  const moveRoom = async (label) => {
    await menuFor("BlueMoon")
    const result = page.waitForResponse(response => response.url().endsWith("/order") && response.request().method() === "PUT")
    await page.getByRole("menuitem", { name: label, exact: true }).click()
    assert.ok((await result).ok())
  }
  const pin = page.locator(".room", { hasText: "BlueMoon" }).getByLabel("Pinned")
  await moveRoom("Pin conversation")
  await pin.waitFor()
  await moveRoom("Unpin conversation")
  await pin.waitFor({ state: "detached" })
  for (const [action, first] of [["Move down", "CopperComet"], ["Move up", "BlueMoon"]]) {
    await moveRoom(action)
    await page.waitForFunction(name => Array.from(document.querySelectorAll(".sidebar .room-name"))
      .find(node => ["CopperComet", "BlueMoon"].includes(node.textContent))?.textContent === name, first)
  }
  await menuFor("BlueMoon")
  await page.getByRole("menuitem", { name: "Close private chat" }).click()
  await page.locator(".room", { hasText: "BlueMoon" }).waitFor({ state: "detached" })
  await join.click()
  await form.getByLabel("Channel name").fill("garden")
  assert.equal(await form.getByLabel("Channel key (optional)").inputValue(), "")
  await form.getByRole("button", { name: "Join channel", exact: true }).click()
  await page.locator('.sidebar .room[aria-current="page"]', { hasText: "#garden" }).waitFor()
  await composer.fill("/part")
  await composer.press("Enter")
  await page.locator(".room", { hasText: "#garden" }).waitFor({ state: "detached" })
  await page.click(".room:has-text('#lounge')")
  await page.click(".room:has-text('#help')")
  await page.waitForFunction(() => document.querySelector(".stage-title h1")?.textContent === "#help")
  const incoming = page.locator('article.row[data-kind="message"][data-row^="m"]:not([data-self])').last()
  await incoming.waitFor()
  const key = await incoming.getAttribute("data-row")
  const line = page.locator(`article.row[data-row="${key}"]`)
  const more = async (label) => {
    await withMessageActions(line, (row) => row.getByRole("button", { name: "More message actions" }).click())
    await page.getByRole("menuitem", { name: label, exact: true }).click()
  }
  await more("Bookmark message")
  await line.and(page.locator("[data-bookmarked]")).waitFor()
  await page.evaluate(() => Object.defineProperty(navigator, "clipboard", {
    configurable: true, value: { writeText: async text => { window.savedLink = text } },
  }))
  await more("Copy message link")
  await page.waitForFunction(() => window.savedLink)
  const link = new URL(await page.evaluate(() => window.savedLink))
  assert.equal(link.origin, origin)
  assert.equal(link.searchParams.get("message"), key.slice(1))
  assert.ok(Number(link.searchParams.get("buffer")) > 0)
  await page.keyboard.press("Control+k")
  await palette.locator("input").fill("bookmarks")
  await palette.getByText("Show bookmarks", { exact: true }).click()
  const bookmarks = byNick.getByRole("listbox", { name: "Results" })
  await bookmarks.waitFor()
  assert.equal(await byNick.getByRole("searchbox").inputValue(), "is:bookmark")
  assert.equal(await bookmarks.getByRole("option").count(), 1)
  await page.keyboard.press("Escape")
  await byNick.waitFor({ state: "hidden" })
  await more("Remove bookmark")
  await line.and(page.locator("[data-bookmarked]")).waitFor({ state: "detached" })
  const marked = page.waitForResponse(response => response.url().endsWith("/read") && response.request().postDataJSON().from === Number(key.slice(1)))
  await more("Mark as unread")
  const state = await (await marked).json()
  assert.ok(state.unread > 0 && state.readUpTo < Number(key.slice(1)))
  await page.click(".room:has-text('#lounge')")
  await page.keyboard.press("Alt+Shift+ArrowDown")
  await page.waitForFunction(() => document.querySelector(".stage-title h1")?.textContent !== "#lounge")
  await page.click(".room:has-text('#lounge')")
  console.log(JSON.stringify({ compose, pending, suggestions, messageActions, privateRooms, layouts, dialogs, previews, colors, soju, rosters, networks, conversations, search, appearance, settingsViews }))
} finally {
  await browser.close()
}
