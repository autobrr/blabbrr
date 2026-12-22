import assert from "node:assert/strict"
import { baseUrl, openPage } from "./browser.mjs"

const origin = new URL(baseUrl).origin
assert.match(origin, /^http:\/\/127\.0\.0\.1:\d+$/)
const { browser, page } = await openPage(undefined, {}, {
  signedIn: false,
  ready: ".gate-card",
  prepare: async (context) => {
    await context.route("**/*", (route) => new URL(route.request().url()).origin === origin ? route.continue() : route.abort())
    await context.addInitScript(() => {
      localStorage.setItem("snug.theme", JSON.stringify({ theme: "meridian", mode: "dark", variations: {} }))
    })
  },
})

async function measure(mode) {
  const form = page.locator("form.gate-card")
  await form.waitFor()
  await page.waitForFunction(() => document.activeElement?.name === "username")
  await page.evaluate(() => document.fonts.ready)
  const views = []
  for (const [width, height] of [[1280, 800], [390, 844], [320, 420]]) {
    await page.setViewportSize({ width, height })
    await page.waitForFunction(() => document.querySelector(".gate").clientHeight === innerHeight)
    views.push(await form.evaluate((node) => {
      const boxes = {}
      const box = (key, el) => {
        if (!el) return
        const { x, y, width, height } = el.getBoundingClientRect()
        boxes[key] = [x, y, width, height]
        return el.textContent
      }
      box("gate-card", node)
      const brand = box("gate-brand", node.querySelector(".brand"))
      const title = box("gate-title", node.querySelector("h1"))
      const hint = box("gate-hint", node.querySelector(".setup-hint"))
      const fields = Array.from(node.querySelectorAll(".form-field"), (group) => {
        const input = group.querySelector("input")
        const key = input.name
        box(key, input)
        const label = box(key + "-label", group.querySelector("label"))
        const note = box(key + "-hint", group.querySelector("small"))
        return { key, label, note, secret: input.type === "password" }
      })
      const remember = box("remember", node.querySelector(".form-check"))
      const checked = node.querySelector('[role="checkbox"]')?.getAttribute("aria-checked")
      box("gate-feedback", node.querySelector(".form-error"))
      const action = box("login", node.querySelector("button[type=submit]"))
      return { width: innerWidth, height: innerHeight, boxes, brand, title, hint, fields, remember, checked, action }
    }))
  }
  await page.setViewportSize({ width: 1280, height: 800 })
  const submit = form.locator("button[type=submit]")
  const errors = []
  const reject = async () => {
    await submit.click()
    const notice = form.locator('[role="alert"][data-shown]')
    await notice.waitFor()
    errors.push({ reason: await notice.textContent(), field: await page.evaluate(() => document.activeElement.name) })
  }
  await reject()
  await page.getByLabel("Username").fill("demo")
  await reject()
  const password = page.getByLabel("Password", { exact: true })
  if (mode === "setup") {
    await password.fill("🦀".repeat(7))
    await reject()
    await password.fill("abcdefgh")
    await reject()
    await page.getByLabel("Password again").fill("12345678")
    await reject()
    await page.getByLabel("Password again").fill("abcdefgh")
  } else {
    await password.fill("abcdefgh")
    const remember = form.getByRole("checkbox")
    await remember.click()
    assert.equal(await remember.getAttribute("aria-checked"), "false")
  }
  let finish
  const pending = new Promise((resolve) => { finish = resolve })
  const bodies = []
  const sent = (rememberMe) => ({ username: "demo", password: "abcdefgh", ...(mode === "login" && { rememberMe }) })
  await page.route("**/api/auth/" + mode, async (route) => {
    bodies.push(route.request().postDataJSON())
    await pending
    await route.fulfill({ status: 400, json: { error: "Rejected" } })
  })
  await password.press("Enter")
  await form.locator("button[type=submit]:disabled").waitFor()
  const busy = await submit.textContent()
  await password.press("Enter")
  finish()
  await form.locator("button[type=submit]:enabled").waitFor()
  assert.equal(await form.locator('[role="alert"]').textContent(), "Rejected")
  assert.deepEqual(bodies, [sent(false)])
  if (mode === "login") {
    await form.getByRole("checkbox").click()
    const answer = page.waitForResponse("**/api/auth/login")
    await submit.click()
    await answer
    assert.deepEqual(bodies, [sent(false), sent(true)])
  }
  return { views, errors, busy }
}

try {
  page.setDefaultTimeout(5000)
  await page.route("**/api/auth/me", (route) => route.fulfill({ status: 503 }), { times: 1 })
  await page.reload()
  await page.getByText("The server did not answer.").waitFor()
  assert.equal(await page.locator(".gate input").count(), 0)
  await page.getByRole("button", { name: "Try again" }).click()
  const setup = await measure("setup")
  await page.route("**/api/auth/check-setup", (route) => route.fulfill({ json: { setupRequired: false } }))
  await page.reload()
  const login = await measure("login")
  console.log(JSON.stringify({ login, setup }))
} finally {
  await browser.close()
}
