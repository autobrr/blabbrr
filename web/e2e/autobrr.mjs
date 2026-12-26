import assert from "node:assert/strict"

import { baseUrl, dismissPanel, openPage, openSettings } from "./browser.mjs"

const origin = new URL(baseUrl).origin
assert.equal(origin, "http://127.0.0.1:" + process.env.BLABBRR__DEMO_PORT)
assert(process.env.BLABBRR__DEMO_DIR)
const { browser, page, problems } = await openPage({ width: 1280, height: 900 }, { reducedMotion: "reduce" }, {
  async prepare(context) {
    await context.route("**/*", route => new URL(route.request().url()).origin === origin ? route.continue() : route.abort())
    await context.addInitScript(() => localStorage.setItem("snug.theme", JSON.stringify({ theme: "meridian", mode: "dark", variations: {} })))
  },
})
page.setDefaultTimeout(7500)
const edit = page.locator('[data-panel="edit-network"]')
const prompt = page.locator('[data-panel="autobrr"]')
const button = name => prompt.getByRole("button", { name, exact: true })
const account = edit.getByLabel("Account", { exact: true })
const save = edit.getByRole("button", { name: "Save and reconnect" })
const fromSettings = process.argv.includes("--settings")
async function open() {
  await page.locator(".network-head").click({ button: "right" })
  await page.getByRole("menuitem", { name: "Edit network" }).click()
  await account.waitFor()
}
async function layouts(action) {
  const layouts = []
  for (const width of [1280, 640, 639, 390, 320]) {
    await page.setViewportSize({ width, height: 900 })
    const layout = await prompt.evaluate(async node => {
      await document.fonts.ready
      await Promise.all(node.getAnimations().map(anim => anim.finished))
      const [cancel, submit] = node.querySelectorAll("button")
      const box = el => {
        const { x, y, width, height } = el.getBoundingClientRect()
        return [x, y, width, height]
      }
      return {
        width: innerWidth, title: node.querySelector("h2").textContent, warning: node.querySelector("p").textContent,
        cancel: cancel.textContent, action: submit?.textContent ?? null,
        overflow: node.scrollWidth > node.clientWidth + 1 || node.scrollHeight > node.clientHeight + 1,
        boxes: { autobrr: box(node), "autobrr-cancel": box(cancel), ...(submit && { "autobrr-confirm": box(submit) }) },
      }
    })
    assert.equal(layout.width, width)
    assert.equal(layout.overflow, false)
    assert.equal(layout.action, action)
    assert.match(layout.title, /Simnet/)
    assert.match(layout.warning, /Network password/)
    layouts.push(layout)
  }
  await page.setViewportSize({ width: 1280, height: 900 })
  return layouts
}
try {
  const composer = page.locator(".composer textarea")
  const leave = "/part #announce away for dinner"
  await composer.fill(leave)
  await composer.press("Enter")
  await button("Leave and revoke").waitFor()
  await button("Cancel").click()
  await prompt.waitFor({ state: "detached" })
  assert.equal(await composer.inputValue(), leave)
  await open()
  const original = await account.inputValue()
  await edit.getByLabel("Nick", { exact: true }).fill(fromSettings ? "birch" : "willow")
  await save.click()
  await edit.waitFor({ state: "detached" })
  if (fromSettings) {
    const settings = await openSettings(page, "networks")
    await settings.locator(".network-card").first().getByRole("button", { name: "Edit" }).click()
    await settings.waitFor({ state: "detached" })
  } else {
    await open()
  }
  await account.fill("brook")
  await save.click()
  await button("Cancel").waitFor()
  const warning = await layouts("Save and revoke")
  assert.match(warning[0].warning, /every channel/)
  await page.keyboard.press("Escape")
  await prompt.waitFor({ state: "detached" })
  assert.equal(await account.inputValue(), "brook")
  await save.click()
  await button("Save and revoke").click()
  await edit.waitFor({ state: "detached" })
  await button("Dismiss").waitFor()
  assert.equal(await page.locator('[data-panel="settings"]').count(), 0)
  assert(await button("Dismiss").evaluate(node => node === document.activeElement))
  const revoked = await layouts(null)
  assert.match(revoked[0].warning, /\.\/blabbrr autobrr grant NETWORK CHANNEL/)
  await button("Dismiss").click()
  if (fromSettings) {
    await page.locator('.settings-section[data-section="networks"]').waitFor()
    await dismissPanel(page, "settings")
  }
  await open()
  assert.equal(await account.inputValue(), "brook")
  await account.fill(original)
  await save.click()
  await edit.waitFor({ state: "detached" })
  assert(!await prompt.count())
  assert.deepEqual(problems.filter(problem => !problem.includes("status of 409") && !problem.includes("Service Worker registration blocked")), [])
  console.log(JSON.stringify({ warning, revoked }))
} finally {
  await browser.close()
}
