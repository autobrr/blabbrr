import assert from "node:assert/strict"
import { readFileSync } from "node:fs"
import { extname } from "node:path"

import { openPage, openSettings } from "./browser.mjs"

const sample = "local fixture"
const widths = [1280, 390, 320]
const types = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml" }

function asset(path, res) {
  const file = path === "/" ? "/index.html" : path
  const body = readFileSync(new URL("../dist" + file, import.meta.url))
  res.writeHead(200, { "Content-Type": types[extname(file)] ?? "application/octet-stream" }).end(body)
}

export function passwordServer() {
  let stage = "setup"
  const received = []
  const respond = (path, res) => {
    const local = res.req.headers.host.startsWith("127.0.0.1:")
    if (["/api/auth/setup", "/api/auth/login", "/api/auth/password"].includes(path)) {
      received.push((local ? "local " : "remote ") + path)
      stage = "open"
      res.end('{"username":"fox"}')
    } else if (path === "/advance") {
      stage = "locked"
      res.writeHead(204).end()
    } else if (path === "/api/auth/me" && stage !== "open") res.writeHead(401).end('{"error":"Sign in again."}')
    else if (path === "/api/auth/check-setup") res.end(JSON.stringify({ setupRequired: stage === "setup" }))
    else if (path.startsWith("/api/")) return false
    else asset(path, res)
    return true
  }
  respond.verify = () => assert.deepEqual(received, ["local /api/auth/login", "local /api/auth/password"])
  return respond
}

async function measure(page, form, keys) {
  const views = []
  for (const width of widths) {
    await page.setViewportSize({ width, height: 800 })
    await page.waitForFunction(width => {
      const settings = document.querySelector(".settings")
      const view = width < 640 ? "section" : "split"
      return innerWidth === width && (!settings || settings.dataset.view === view) &&
        document.getAnimations().every((motion) => motion.playState !== "running")
    }, width)
    const boxes = {}
    for (const [key, selector] of Object.entries(keys)) {
      const { x, y, width, height } = await form.locator(selector).boundingBox()
      boxes[key] = [x, y, width, height]
    }
    views.push({ width, boxes })
  }
  await page.setViewportSize({ width: 1280, height: 800 })
  return views
}

async function refuse(page, form, inputs, keys) {
  for (const input of await inputs.all()) await input.fill(sample)
  await inputs.last().press("Enter")
  const notice = form.locator("[role=alert][data-shown]")
  await notice.waitFor()
  assert.deepEqual(await inputs.evaluateAll((all) => all.map((input) => input.value)), await inputs.evaluateAll((all) => all.map(() => "")))
  assert(await form.locator("button[type=submit]").isEnabled())
  return { reason: await notice.textContent(), views: await measure(page, form, keys) }
}

async function refuseGate(page) {
  const form = page.locator(".gate-card")
  await form.getByLabel("Username").fill("fox")
  const remember = form.getByRole("checkbox")
  const asked = await remember.count()
  if (asked) await remember.click()
  const refused = await refuse(page, form, form.locator("input[type=password]"), {
    username: "input[name=username]", password: "input[name=password]", "gate-feedback": ".form-error", login: "button[type=submit]",
  })
  assert.equal(await form.getByLabel("Username").inputValue(), "fox")
  if (asked) assert.equal(await remember.getAttribute("aria-checked"), "false")
  return refused
}

export async function refusedPasswords(url, advance) {
  const remote = `http://[::ffff:7f00:1]:${new URL(url).port}`
  const visit = async (address, ready, use) => {
    const { browser, page } = await openPage(undefined, { reducedMotion: "reduce" }, {
      url: address, signedIn: false, ready,
      prepare: (context) => context.addInitScript(() => localStorage.setItem("snug.theme", JSON.stringify({ theme: "meridian", mode: "dark", variations: {} }))),
    })
    try {
      return await use(page)
    } finally {
      await browser.close()
    }
  }
  const change = async (page) => {
    const panel = await openSettings(page, "account")
    const form = panel.locator(".account-form")
    return { page, form, inputs: form.locator("input[type=password]") }
  }
  const setup = await visit(remote, ".gate-card", refuseGate)
  await advance(url)
  const login = await visit(remote, ".gate-card", refuseGate)
  await visit(url, ".gate-card", async (page) => {
    await page.getByLabel("Username").fill("fox")
    await page.getByLabel("Password", { exact: true }).fill(sample)
    await page.getByRole("button", { name: "Sign in" }).click()
    await page.locator(".composer").waitFor()
    const { inputs } = await change(page)
    for (const input of await inputs.all()) await input.fill(sample)
    await inputs.last().press("Enter")
    await page.getByText("Password changed. Every other device is signed out.").waitFor()
  })
  const account = await visit(remote, ".composer", async (page) => {
    const { form, inputs } = await change(page)
    return refuse(page, form, inputs, {
      "password-input-0": "input[type=password] >> nth=0", "password-input-2": "input[type=password] >> nth=2",
      "password-feedback": ".form-error", "save-password": "button[type=submit]",
    })
  })
  for (const { reason } of [setup, login, account]) assert.match(reason, /^Connect over HTTPS to .+ README\.$/)
  assert.match(setup.reason, /blabbrr create-user/)
  return { remote, setup, login, account }
}
