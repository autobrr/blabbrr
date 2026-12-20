import assert from "node:assert/strict"
import { readFileSync } from "node:fs"

import { measureControls, readPixels } from "./browser.mjs"
import { measureNotice } from "./notices.mjs"

async function previewMenu(page, card, button) {
  const menu = page.getByRole("menu")
  const entries = menu.getByRole("menuitem")
  const labels = async () => {
    await menu.waitFor()
    return entries.allTextContents()
  }
  const close = async () => {
    await page.keyboard.press("Escape")
    await menu.waitFor({ state: "detached" })
    assert(await card.isVisible())
  }
  await page.mouse.move(2, 2)
  await button.focus()
  await button.press("Enter")
  const actions = await labels()
  assert.equal(actions.length, 2)
  assert.equal(await button.getAttribute("aria-expanded"), "true")
  const focused = (label) => page.waitForFunction((text) => document.querySelector('[role="menuitem"]:focus')?.textContent === text, label)
  await focused(actions[0])
  await page.keyboard.press("ArrowDown")
  await focused(actions[1])
  const metrics = await button.evaluate(async (trigger) => {
    const list = document.querySelector('[role="menu"]')
    let box = trigger.getBoundingClientRect()
    let popup = list.getBoundingClientRect()
    const start = performance.now()
    for (let stable = 0; stable < 2;) {
      await new Promise(requestAnimationFrame)
      if (performance.now() - start > 2000) throw new Error("The preview menu kept moving")
      const next = trigger.getBoundingClientRect()
      const menu = list.getBoundingClientRect()
      const still = next.bottom === box.bottom && next.right === box.right && menu.top === popup.top && menu.right === popup.right
      stable = still ? stable + 1 : 0
      box = next
      popup = menu
    }
    const card = trigger.parentElement.getBoundingClientRect()
    const entry = list.querySelector('[role="menuitem"]')
    const style = getComputedStyle(entry)
    return {
      label: trigger.getAttribute("aria-label"),
      trigger: [card.right - box.right, box.top - card.top, box.width, box.height],
      right: box.right - popup.right, gap: popup.top - box.bottom,
      height: popup.height, itemHeight: entry.getBoundingClientRect().height,
      size: parseFloat(style.fontSize), icon: entry.querySelector("svg").getBoundingClientRect().width,
    }
  })
  await close()
  await button.and(page.locator(":focus")).waitFor()
  assert.equal(await button.getAttribute("aria-expanded"), "false")
  await button.press("ArrowDown")
  assert.deepEqual(await labels(), actions)
  await close()
  await card.click({ button: "right" })
  assert.deepEqual(await labels(), actions)
  await close()
  return { ...metrics, actions }
}

async function measureViewer(page, card) {
  const viewer = page.getByRole("dialog")
  const toolbar = viewer.getByRole("toolbar")
  const labels = () => toolbar.getByRole("button").evaluateAll((nodes) => nodes.map((node) => node.getAttribute("aria-label")))
  const rect = (locator) => locator.evaluate((node) => {
    const box = node.getBoundingClientRect()
    return [box.x, box.y, box.width, box.height]
  })
  const picture = viewer.locator(".image-viewer-picture")
  await card.click()
  await viewer.waitFor()
  await picture.evaluate((node) => node.decode())
  assert(await viewer.evaluate((node) => node === document.activeElement))
  const label = await viewer.getAttribute("aria-label")
  const tools = await labels()
  const fit = await rect(picture)
  const bar = await rect(toolbar)
  const button = await rect(toolbar.getByRole("button").first())
  await toolbar.getByRole("button", { name: tools[0], exact: true }).click()
  await page.waitForFunction((width) => document.querySelector(".image-viewer-picture").getBoundingClientRect().width > width + 1, fit[2])
  const zoomed = await rect(picture)
  const zoomedTools = await labels()
  await toolbar.getByRole("button", { name: zoomedTools[0], exact: true }).click()
  await page.waitForFunction((width) => Math.abs(document.querySelector(".image-viewer-picture").getBoundingClientRect().width - width) < 1, fit[2])
  await toolbar.getByRole("button", { name: tools[3], exact: true }).click()
  const menu = page.getByRole("menu").first()
  await menu.waitFor()
  const actions = await menu.locator(":scope > [role='menuitem']").allTextContents()
  await menu.getByRole("menuitem", { name: actions.at(-1), exact: true }).press("ArrowRight")
  const facts = page.locator(".image-viewer-details [data-slot='dropdown-menu-label']")
  await facts.first().waitFor()
  const details = await facts.allTextContents()
  await page.keyboard.press("Escape")
  await menu.waitFor({ state: "detached" })
  await page.keyboard.press("Escape")
  await viewer.waitFor({ state: "detached" })
  await page.waitForFunction((link) => document.activeElement?.getAttribute("href") === link, await card.getAttribute("href"))
  const window = await page.evaluate(() => [innerWidth, innerHeight])
  return {
    label,
    tools, zoomedTools, actions, details, fit, zoomed,
    toolbar: [window[0] - bar[0] - bar[2], bar[1], bar[2], bar[3]],
    button: [button[2], button[3]],
  }
}

export async function measurePreviewCards(page) {
  const help = page.locator(".room:has-text('#help')")
  await help.click()
  await page.waitForFunction(() => document.querySelector(".stage-title h1")?.textContent === "#help")
  const toggle = async (name) => {
    await help.click({ button: "right" })
    await page.getByRole("menuitem", { name, exact: true }).click()
  }
  await toggle("Show link previews")
  const previews = []
  for (const [look, link] of [["wide", "https://example.com/blabbrr"], ["picture", "https://example.org/harbor.png"], ["words", "https://example.net/notes"]]) {
    const box = page.locator(".composer textarea")
    await box.fill(link)
    await box.press("Enter")
    const preview = page.locator(`.link-preview[data-look="${look}"]`).filter({ has: page.locator(`a[href="${link}"]`) }).last()
    const card = preview.getByRole("link")
    const button = preview.getByRole("button")
    await card.waitFor()
    previews.push(await card.evaluate(async (node) => {
      const picture = node.querySelector("img")
      if (picture) await picture.decode()
      const { width, height } = node.getBoundingClientRect()
      const image = picture?.getBoundingClientRect()
      return { link: node.href, look: node.parentElement.dataset.look, width, height, image: image && [image.width, image.height], title: node.querySelector(".link-preview-title")?.textContent }
    }))
    previews.at(-1).menu = await previewMenu(page, card, button)
    if (look === "picture") {
      previews.at(-1).viewer = await measureViewer(page, card)
    }
    if (look === "wide") {
      const notices = []
      previews.at(-1).notices = notices
      for (const [action, notice] of [
        ["Never preview example.com", "Links to example.com stay plain now"],
        ["Hide link previews in #help", "Link previews are off in #help"],
      ]) {
        if (notices.length === 0) {
          await card.hover()
          await button.click()
        } else {
          await card.click({ button: "right" })
        }
        await page.getByRole("menuitem", { name: action, exact: true }).click()
        await card.waitFor({ state: "hidden" })
        const toast = page.locator("[data-sonner-toast]", { hasText: notice })
        notices.push(await measureNotice(toast))
        await toast.getByRole("button", { name: "Undo" }).click()
        await card.waitFor()
      }
    }
  }
  await toggle("Hide link previews")
  await page.locator(".link-preview").first().waitFor({ state: "hidden" })
  return previews
}

async function gifControl(card) {
  const button = card.locator(".gif-control")
  const [style] = await measureControls(button)
  const { x, y, width, height } = await button.boundingBox()
  const image = await card.locator(".link-preview-picture").boundingBox()
  return { label: await button.getAttribute("aria-label"), bounds: [x - image.x, y - image.y, width, height], fill: style.fill, ink: style.ink }
}

async function circleAt(page, card, offset) {
  const box = await card.locator(".link-preview-picture, .image-viewer-picture").boundingBox()
  const x = Math.round(box.x + box.width * offset)
  const y = Math.round(box.y + box.height * 0.6)
  const [red] = await readPixels(page, { x, y, width: 1, height: 1 }, "all")
  return red > 200
}

async function firstFrame(page, card) {
  assert.ok(await circleAt(page, card, 1 / 6), "The circle should be on the left in the first frame")
  assert.equal(await circleAt(page, card, 1 / 2), false)
}

async function moving(page, card) {
  const centered = await circleAt(page, card, 1 / 2)
  const end = Date.now() + 3000
  while (Date.now() < end) {
    if (centered !== await circleAt(page, card, 1 / 2)) return
  }
  assert.fail("Frames did not change for " + await card.locator("a").getAttribute("href"))
}

async function tapGif(page, button) {
  const cdp = await page.context().newCDPSession(page)
  const { x, y, width, height } = await button.boundingBox()
  await cdp.send("Emulation.setTouchEmulationEnabled", { enabled: true })
  await cdp.send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: [{ x: x + width / 2, y: y + height / 2 }] })
  await cdp.send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] })
  await cdp.send("Emulation.setTouchEmulationEnabled", { enabled: false })
  await cdp.detach()
}

export async function measureGifs(page, links, advance, switchTheme) {
  const cards = page.locator('[data-row="m84"] .link-preview')
  const gif = cards.first()
  const link = gif.locator(".link-preview-card")
  const control = gif.locator(".gif-control")
  const copy = page.locator('[data-row="m83"] .link-preview')
  const wide = page.locator('[data-row="m82"] .link-preview')
  const thumb = cards.nth(4)
  const still = card => card.getByRole("button", { name: "Play GIF", exact: true }).waitFor()
  const playing = card => card.getByRole("button", { name: "Pause GIF", exact: true }).waitFor()
  const away = () => page.mouse.move(2, 2)
  const opacity = () => control.evaluate(node => Number(getComputedStyle(node).opacity))
  assert.equal(await page.locator(".link-preview").count(), 0)
  await page.evaluate(() => {
    window.openedPreviews = []
    const capture = event => {
      const anchor = event.target.closest("a.link-preview-card")
      if (!anchor || event.defaultPrevented) return
      window.openedPreviews.push(anchor.href)
      event.preventDefault()
    }
    document.addEventListener("click", capture)
    document.addEventListener("auxclick", capture)
  })
  await advance()
  await playing(wide)
  await playing(copy)
  await playing(thumb)
  await cards.nth(3).locator("img").evaluate(node => node.decode())
  assert.deepEqual(await cards.locator("a").evaluateAll(nodes => nodes.map(node => node.href)), links)
  assert.equal(await cards.nth(3).locator(".gif-control").count(), 0)
  await away()
  assert.equal(await opacity(), 0)
  for (const card of [gif, cards.nth(1), cards.nth(2), wide, thumb]) await moving(page, card)
  await link.hover()
  assert.equal(await opacity(), 1)
  await away()
  const shown = visible => page.evaluate(visible => {
    if (visible) delete document.hidden
    else Object.defineProperty(document, "hidden", { configurable: true, value: true })
    document.dispatchEvent(new Event("visibilitychange"))
  }, visible)
  await shown(false)
  await page.locator(".gif-control").first().waitFor({ state: "detached" })
  assert.equal(await page.locator(".link-preview-picture > img").count(), 0)
  await firstFrame(page, gif)
  await shown(true)
  await playing(gif)
  const scroll = top => page.locator(".scroller").evaluate((node, y) => { node.scrollTop = y }, top)
  await scroll(-200)
  await thumb.locator(".gif-control").waitFor({ state: "detached" })
  assert.equal(await thumb.locator("canvas:not([hidden])").count(), 1)
  await playing(gif)
  await scroll(0)
  await playing(thumb)
  const views = []
  for (const theme of ["meridian", "darcula"]) {
    await switchTheme(page, theme, "dark")
    await link.focus()
    assert.equal(await opacity(), 1)
    await page.keyboard.press("Tab")
    assert(await control.evaluate(node => document.activeElement === node && node.matches(":focus-visible")))
    assert.equal(await opacity(), 1)
    const pause = await gifControl(gif)
    await page.emulateMedia({ reducedMotion: "reduce" })
    await still(gif)
    const play = await gifControl(gif)
    views.push({ theme, pause, play, wide: await gifControl(wide), thumb: await gifControl(thumb) })
    await firstFrame(page, gif)
    await page.emulateMedia({ reducedMotion: "no-preference" })
    await playing(gif)
  }
  await advance()
  await still(gif)
  await still(copy)
  await firstFrame(page, gif)
  await control.dispatchEvent("pointerover", { pointerType: "mouse" })
  await playing(gif)
  await shown(false)
  await control.waitFor({ state: "detached" })
  await shown(true)
  await control.waitFor()
  assert.equal(await control.getAttribute("aria-label"), "Play GIF")
  const badge = thumb.locator(".gif-control")
  await badge.dispatchEvent("pointerover", { pointerType: "mouse" })
  await playing(thumb)
  await scroll(-200)
  await badge.waitFor({ state: "detached" })
  await scroll(0)
  await badge.waitFor()
  assert.equal(await badge.getAttribute("aria-label"), "Play GIF")
  await link.hover()
  await playing(gif)
  await moving(page, gif)
  await away()
  await still(gif)
  await firstFrame(page, gif)
  await control.press("Enter")
  await playing(gif)
  await still(copy)
  await still(thumb)
  await moving(page, gif)
  await control.press("Space")
  await link.hover()
  await still(gif)
  await firstFrame(page, gif)
  await away()
  await page.setViewportSize({ width: 390, height: 1320 })
  await page.locator(".panes").waitFor()
  await tapGif(page, control)
  await playing(gif)
  await page.locator(".composer textarea").focus()
  assert.equal(await opacity(), 1)
  const phone = await gifControl(gif)
  await tapGif(page, control)
  await still(gif)
  await page.setViewportSize({ width: 1280, height: 1320 })
  await page.locator(".app[data-wide]").waitFor()
  await thumb.locator(".gif-control").press("Enter")
  await playing(thumb)
  await still(copy)
  await still(gif)
  assert.deepEqual(await page.evaluate(() => window.openedPreviews), [])
  assert.equal(await page.locator(".image-viewer").count(), 0)
  await link.click()
  const viewer = page.locator(".image-viewer")
  await viewer.waitFor()
  await viewer.locator("canvas.image-viewer-picture").waitFor()
  await firstFrame(page, viewer)
  const downloading = page.waitForEvent("download")
  await viewer.getByRole("button", { name: "Download", exact: true }).click()
  const file = await downloading
  assert.equal(file.suggestedFilename(), "circle.gif")
  assert.deepEqual(readFileSync(await file.path()), readFileSync(new URL("../../internal/previews/testdata/circle.gif", import.meta.url)))
  await firstFrame(page, viewer)
  await page.keyboard.press("Escape")
  await viewer.waitFor({ state: "detached" })
  await link.and(page.locator(":focus")).waitFor()
  await link.click({ button: "middle" })
  await link.click({ modifiers: ["ControlOrMeta"] })
  assert.deepEqual(await page.evaluate(() => window.openedPreviews), [links[0], links[0]])
  await away()
  await page.locator(".sidebar .room", { hasText: "spruce" }).click()
  await gif.waitFor({ state: "detached" })
  await page.locator(".sidebar .room", { hasText: "#test" }).click()
  await playing(thumb)
  await still(gif)
  await advance()
  await thumb.waitFor({ state: "detached" })
  await advance()
  await playing(thumb)
  await still(gif)
  await playing(copy)
  await moving(page, copy)
  await firstFrame(page, gif)
  await advance()
  await page.locator(".link-preview").first().waitFor({ state: "detached" })
  return { views, phone, links }
}
