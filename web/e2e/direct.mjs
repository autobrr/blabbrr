import assert from "node:assert/strict"

import { baseUrl, openPage } from "./browser.mjs"

const origin = new URL(baseUrl).origin
assert.equal(origin, "http://127.0.0.1:" + process.env.BLABBRR__DEMO_PORT)
assert(process.env.BLABBRR__DEMO_DIR)
assert.match(process.env.BLABBRR__SIM_PORT, /^\d+$/)
const address = "127.0.0.1:" + process.env.BLABBRR__SIM_PORT
const { browser, page, problems } = await openPage({ width: 1280, height: 900 }, { reducedMotion: "reduce" }, {
  async prepare(context) {
    await context.route("**/*", route => new URL(route.request().url()).origin === origin ? route.continue() : route.abort())
    await context.addInitScript(() => localStorage.setItem("snug.theme", JSON.stringify({ theme: "meridian", mode: "dark", variations: {} })))
  },
})
page.setDefaultTimeout(7500)
const dialog = page.locator('[data-panel="setup"]')
const field = name => dialog.getByLabel(name, { exact: true })
const button = name => dialog.getByRole("button", { name, exact: true })
const check = name => dialog.getByRole("checkbox", { name, exact: true })
const move = name => button("Move to direct IRC · " + name)
const result = {}
const trust = "Trust this certificate"
const fingerprints = "SHA-256 certificate fingerprints"
const wrong = "ab".repeat(32)
const settings = id => page.evaluate(async id => (await fetch("/api/networks/" + id)).json(), id)

async function refuseFingerprint(server) {
  const more = dialog.locator("summary")
  const tls = check("Encrypt the connection (TLS)")
  await dialog.getByRole("button", { name: /Another network/ }).click()
  assert(!await field(fingerprints).isVisible())
  await field("Server").fill(server)
  await field("Nick").fill("willow")
  await more.click()
  await field(fingerprints).fill("ab:cd")
  await more.click()
  assert.equal(await more.getAttribute("aria-disabled"), "true")
  assert(await field(fingerprints).isVisible())
  await tls.click()
  assert(await field(fingerprints).isVisible())
  await tls.click()
  const error = dialog.locator(".form-error[data-shown]")
  const inView = () => field(fingerprints).evaluate(node => {
    const input = node.getBoundingClientRect()
    const body = node.closest(".sheet-body").getBoundingClientRect()
    return node === document.activeElement && input.top >= body.top && input.bottom <= body.bottom
  })
  const scrollAway = () => dialog.locator(".sheet-body").evaluate(node => { node.scrollTop = 0 })
  await button("Connect").click()
  await error.waitFor()
  assert(await inView(), "Connect must bring the refused fingerprint into view")
  await scrollAway()
  assert(!await inView())
  await field(fingerprints).evaluate(node => node.form.requestSubmit())
  assert(await inView(), "Submitting again must bring the fingerprint back")
  await tls.click()
  await button("Connect").click()
  assert(await inView(), "TLS off must point at the fingerprint")
  await tls.click()
  await error.waitFor({ state: "detached" })
  await button("Connect").click()
  await error.waitFor()
  await field(fingerprints).fill("")
  await error.waitFor({ state: "detached" })
  await field(fingerprints).fill("ab:cd")
  await button("Connect").click()
  await error.waitFor()
  await field("Nick").fill("")
  await field(fingerprints).fill("")
  await error.waitFor({ state: "detached" })
  await field("Nick").fill("willow")
  assert(await field(fingerprints).isVisible())
  await more.click()
  assert(!await field(fingerprints).isVisible())
}

async function certificates(server, pin) {
  await page.click(".add-network")
  await page.setViewportSize({ width: 390, height: 900 })
  await refuseFingerprint(server)
  await button("Back to the tracker list").click()
  await page.setViewportSize({ width: 1280, height: 900 })
  await refuseFingerprint(server)
  await field("Name (optional)").fill("Willow")
  await dialog.locator("summary").click()
  await field(fingerprints).fill(wrong.toUpperCase())
  const added = page.waitForResponse(r => r.url() === origin + "/api/networks/pinned" && r.request().method() === "POST")
  await button("Connect").click()
  const { id } = await (await added).json()
  const network = page.locator(".network", { has: page.locator(".network-name", { hasText: /^Willow$/ }) })
  const review = network.getByRole("button", { name: trust })
  await review.waitFor()
  const detail = await network.locator(".network-detail").innerText()
  assert(detail.includes(pin))
  await review.click()
  const edit = page.locator('[data-panel="edit-network"]')
  const checkTrust = edit.getByRole("checkbox", { name: trust })
  await checkTrust.waitFor()
  assert(!await checkTrust.isChecked())
  assert((await edit.innerText()).includes(pin))
  await checkTrust.click()
  assert.deepEqual((await settings(id)).pins, [wrong])
  const save = async name => {
    await edit.getByRole("button", { name, exact: true }).click()
    await edit.waitFor({ state: "detached" })
  }
  await save("Trust and reconnect")
  await network.locator('[data-phase="ready"]').waitFor()
  assert.deepEqual((await settings(id)).pins, [wrong, pin])
  await network.locator(".network-head").click({ button: "right" })
  await page.getByRole("menuitem", { name: "Edit network" }).click()
  await edit.getByRole("button", { name: "Remove fingerprint 2" }).click()
  await edit.getByRole("button", { name: "Remove fingerprint 1" }).click()
  await save("Save and reconnect")
  await review.click()
  assert.deepEqual((await settings(id)).pins, [])
  await edit.getByLabel(fingerprints).fill(pin.match(/../g).join(":"))
  await save("Save and reconnect")
  await network.locator('[data-phase="ready"]').waitFor()
  assert.deepEqual((await settings(id)).pins, [pin])
  result.certificate = { server, pin, wrong, trust, fingerprints, remove: "Remove fingerprint 2", action: "Trust and reconnect" }
  return id
}
async function discover() {
  await page.click(".add-network")
  await dialog.getByRole("button", { name: /^Import from soju/ }).click()
  await field("Server").fill(address)
  await check("Use an encrypted connection (TLS)").click()
  await field("Username").fill("silt")
  await field("Password").fill("correct horse")
  await button("Find networks").click()
  await dialog.getByRole("list", { name: "Networks in soju" }).waitFor()
}

async function view(step) {
  const layouts = []
  for (const width of [1280, 640, 639, 390, 320, 1280]) {
    await page.setViewportSize({ width, height: 900 })
    await page.waitForFunction(() => {
      const dialog = document.querySelector('[data-panel="setup"]')
      return dialog?.querySelector(".direct-hint, .soju-list") && (innerWidth < 640) === (dialog.clientWidth === innerWidth)
    })
    const layout = await dialog.evaluate(async node => {
      await document.fonts.ready
      await Promise.all(node.getAnimations().map(anim => anim.finished))
      const read = selector => node.querySelector(selector)
      const action = read("button[type=submit]")
      const boxes = {}
      const picker = read(".soju-list")
      const controls = picker
        ? [
            ["soju-list", picker], ["another-login", read(".soju-list ~ button")],
            ...read(".soju-progress")
              ? [["close-progress", action]]
              : [
                  ["move-soju-1", read('.soju-links [aria-label^="Move"][aria-label$="· Lantern"]')],
                  ["move-soju-2", read('.soju-links [aria-label^="Move"][aria-label$="· Harbor"]')],
                  ["import", action],
                ],
            ["soju-footer", read(".sheet-foot")],
          ]
        : [["direct-footer", read(".sheet-foot")], ["direct-next", action]]
      for (const [key, el] of [["panel-frame", node], ["drawer", read(".sheet-body")], ...controls]) {
        const { x, y, width, height } = el.getBoundingClientRect()
        boxes[key] = [x, y, width, height]
      }
      const overflow = [node, read(".sheet-fields"), ...node.querySelectorAll(".form-check, .direct-hint, button")].some(el => el.scrollWidth > el.clientWidth + 1)
      return {
        certificate: read(".direct-hint:has(code)")?.innerText,
        title: read(".sheet-title").textContent, action: action.textContent, disabled: action.disabled, boxes, overflow,
        jobs: Array.from(node.querySelectorAll(".soju-progress"), row => Array.from(row.children, el => el.textContent)),
        hint: read(".soju-progress") ? read(".setup-hint").textContent : undefined,
        labels: Array.from(node.querySelectorAll(".form-field label, .form-check > span:last-child"), el => el.textContent)
      }
    })
    assert(!layout.overflow, "overflow on " + step + " at " + width)
    layouts.push({ width, ...layout })
    if (process.env.BLABBRR__DIRECT_SHOTS && (width === 390 || (width === 1280 && layouts.length === 1))) {
      await dialog.screenshot({ path: [process.env.BLABBRR__DIRECT_SHOTS, step + "-" + width + ".png"].join("/"), animations: "disabled" })
    }
  }
  result[step] = layouts.slice(0, -1)
}

async function open(name) {
  await move(name).click()
  const server = field("IRC server")
  await server.waitFor()
  assert.match(await server.inputValue(), /^127\.0\.0\.1:\d+$/)
  assert.notEqual(await server.inputValue(), address)
  for (const label of ["SASL password", "Server password"]) {
    assert.equal(await field(label).inputValue(), "")
    assert(await field(label).evaluate(node => node.hasAttribute("data-masked")))
  }
}
async function chooseConnection() {
  const targets = [{ id: 21, name: "West", channels: [] }, { id: 22, name: "East", channels: [] }]
  await page.route(origin + "/api/soju/review", async route => {
    const response = await route.fetch()
    await route.fulfill({ response, json: { ...await response.json(), targets } })
  }, { times: 1 })
  await move("Harbor").click()
  const choices = dialog.getByRole("radio")
  await choices.first().waitFor()
  assert(await button("Review connection").isDisabled())
  await choices.first().click()
  await page.keyboard.press("ArrowDown")
  assert(await choices.last().isChecked())
  assert(await choices.last().evaluate(node => node === document.activeElement))
  result.choice = { targets, label: await dialog.locator(".sheet-title").textContent(), selected: targets[1].name }
  await button("Review connection").click()
  await dialog.getByText(/Keep the conversations and read positions in East/).waitFor()
  await button("Back").click()
  await button("Back to networks").click()
}
async function confirm() {
  await button("Review switch").click()
  const switchNow = button("Connect and switch")
  assert(await switchNow.isDisabled())
  await check("I backed up blabbrr").click()
  assert(await switchNow.isDisabled())
  await check("I paused this network in soju").click()
  assert(await switchNow.isEnabled())
}
async function switchToDirect(name, failed = false) {
  if (failed) {
    await page.route(origin + "/api/soju/move", async route => {
      await page.keyboard.press("Control+k")
      await route.continue()
    }, { times: 1 })
  }
  const reply = page.waitForResponse(response => response.url() === origin + (name === "Harbor" ? "/api/soju/move/pinned" : "/api/soju/move"))
  await button(name === "Harbor" ? "Trust and retry" : "Connect and switch").click()
  const response = await reply
  const body = response.request().postDataJSON()
  assert(!JSON.stringify(body).includes("correct horse"))
  const value = await response.json()
  assert.equal(response.status(), failed ? 400 : 200)
  if (failed) {
    assert(await dialog.isVisible(), "Jump to must leave a pending switch open")
    const error = dialog.locator(".form-error[data-shown]")
    await error.waitFor()
    result.error = await error.textContent()
    return
  }
  assert.equal(value.name, name)
  assert(value.id > 1)
  await dialog.waitFor({ state: "detached" })
  await page.locator(".network-name", { hasText: new RegExp("^" + name + "$") }).waitFor()
  return value.id
}

try {
  await discover()
  await view("picker")
  await chooseConnection()
  await open("Harbor")
  await field("SASL password").fill("temporary")
  assert(await button("Choose channels").isDisabled())
  await button("Back to networks").click()
  await open("Harbor")
  await button("Choose channels").click()
  assert(!await check("#dock · Disconnected").isChecked())
  await check("#dock · Disconnected").click()
  await confirm()
  const refusal = page.waitForResponse(r => r.url() === origin + "/api/soju/move")
  await button("Connect and switch").click()
  const failedTrial = await refusal
  assert.equal(failedTrial.status(), 400)
  const { untrusted } = await failedTrial.json()
  assert.match(untrusted, /^[a-f0-9]{64}$/)
  const server = failedTrial.request().postDataJSON().address
  await dialog.getByText(untrusted, { exact: false }).waitFor()
  await view("refusal")
  await button(trust).click()
  assert((await dialog.innerText()).includes(untrusted))
  await view("trust")
  const harbor = await switchToDirect("Harbor")
  assert.deepEqual((await settings(harbor)).pins, [untrusted])
  const willow = await certificates(server, untrusted)
  await discover()
  assert.equal(await move("Harbor").count(), 0)
  const response = page.waitForResponse(response => response.url() === origin + "/api/soju/imports")
  await button("Import 1 network").click()
  const imported = (await (await response).json()).networks[0]
  assert.equal(imported.name, "Lantern")
  await dialog.getByText("472 messages added").waitFor()
  await view("progress")
  await button("Import more networks").click()
  await field("Server").waitFor()
  await page.keyboard.press("Escape")
  await dialog.waitFor({ state: "detached" })
  await discover()
  await open("Lantern")
  await view("login")
  await field("IRC username").fill("silt-user")
  await button("Choose channels").click()
  assert(await check("#beacon").isChecked())
  const detached = check("#berth · Parted · Detached · Hidden")
  assert(!await detached.isChecked())
  await detached.click()
  await view("channels")
  await confirm()
  await view("review")
  await switchToDirect("Lantern", true)
  await button("Back").click()
  await check("Enter channel keys").click()
  const key = field("Key for #berth")
  assert(await key.evaluate(node => node.hasAttribute("data-masked")))
  await key.fill("ticket")
  await field("Other channels").fill("#extra")
  await confirm()
  const lantern = await switchToDirect("Lantern")
  assert.equal(imported.id, lantern)
  await discover()
  assert.equal(await move("Lantern").count(), 0)
  assert(await button("Import 0 networks").isDisabled())
  const remaining = problems.filter(problem => !problem.includes("status of 400") && !problem.includes("Service Worker registration blocked"))
  assert.deepEqual(remaining, [])
  for (const id of [harbor, lantern, willow]) {
    const status = await page.evaluate(async id => (await fetch("/api/networks/" + id, { method: "DELETE", headers: { "X-Requested-With": "blabbrr-e2e" } })).status, id)
    assert.equal(status, 204)
  }
  console.log(JSON.stringify(result))
} finally {
  await browser.close()
}
