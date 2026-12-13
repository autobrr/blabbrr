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
