import assert from "node:assert/strict"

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
