import assert from "node:assert/strict"
import { connect } from "node:net"

import { baseUrl, openPage, plainLook } from "./browser.mjs"

const origin = new URL(baseUrl).origin
assert.equal(origin, "http://127.0.0.1:" + process.env.BLABBRR__DEMO_PORT)
assert(process.env.BLABBRR__DEMO_DIR)
assert.match(process.env.BLABBRR__SIM_PORT, /^\d+$/)
const address = "127.0.0.1:" + process.env.BLABBRR__SIM_PORT
const { browser, page, problems } = await openPage({ width: 1280, height: 900 }, { reducedMotion: "reduce" }, {
  look: plainLook,
  async prepare(context) {
    await context.route("**/*", route => new URL(route.request().url()).origin === origin ? route.continue() : route.abort())
  },
})
page.setDefaultTimeout(7500)
const dialog = page.locator('[data-panel="setup"]')
const field = name => dialog.getByLabel(name, { exact: true })
const button = name => dialog.getByRole("button", { name, exact: true })
const check = name => dialog.getByRole("checkbox", { name, exact: true })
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
async function login() {
  await page.click(".add-network")
  await dialog.getByRole("button", { name: /^Import from soju/ }).click()
  await field("Server").waitFor()
}

async function discover() {
  await field("Server").fill(address)
  const tls = check("Use an encrypted connection (TLS)")
  if (await tls.isChecked()) await tls.click()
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
      return dialog?.querySelector(".soju-list") && (innerWidth < 640) === (dialog.clientWidth === innerWidth)
    })
    const layout = await dialog.evaluate(async node => {
      await document.fonts.ready
      await Promise.all(node.getAnimations({ subtree: true }).map(anim => anim.finished))
      node.querySelector(".sheet-body").scrollTop = 0
      const read = selector => node.querySelector(selector)
      const texts = selector => Array.from(node.querySelectorAll(selector), el => el.innerText)
      const action = read("button[type=submit]")
      const progress = read(".soju-progress") !== null
      const boxes = {}
      const box = (key, el) => {
        const { x, y, width, height } = el.getBoundingClientRect()
        boxes[key] = [x, y, width, height]
      }
      for (const [key, el] of [["panel-frame", node], ["drawer", read(".sheet-body")], ["soju-list", read(".soju-list")], ["soju-footer", read(".sheet-foot")], [progress ? "close-progress" : "import", action]]) box(key, el)
      const another = read(".soju-list ~ button, .sheet-foot button[type=button]")
      if (another) box("another-login", another)
      const rows = new Set(node.querySelectorAll(".soju-network [data-field]"))
      const marks = Array.from(node.querySelectorAll("[role=checkbox][data-field]"), el => {
        const key = el.dataset.field
        box((rows.has(el) ? "check-" : "mark-") + key, el)
        return [key, el.getAttribute("aria-checked") === "true", el.disabled]
      })
      const described = node.querySelectorAll("[role=checkbox][data-field][aria-describedby], [role=radiogroup][data-field], [role=group][data-field][aria-describedby]")
      for (const el of described) box("hint-" + el.dataset.field, document.getElementById(el.getAttribute("aria-describedby")))
      for (const el of node.querySelectorAll("input[data-field], [role=group][data-field]")) box(el.dataset.field, el)
      const overflow = [node, ...node.querySelectorAll(".sheet-fields, .form-check, .setup-hint, button, summary, small, .soju-choice")].filter(el => el.scrollWidth > el.clientWidth + 1).map(el => el.textContent)
      return {
        title: read(".sheet-title").textContent, action: action.textContent, disabled: action.disabled, boxes, overflow, marks,
        ways: Array.from(node.querySelectorAll("[role=radio]"), el => [el.innerText, el.getAttribute("aria-checked") === "true"]),
        texts: texts(".sheet-fields :is(small, summary, .form-field > label, .form-check > span, .soju-name, .soju-detail, .soju-summary, .setup-hint:not(:has(.certificate-notice)), button[data-variant=link])"),
        certificate: read(".certificate-notice")?.innerText,
        error: read(".form-error[data-shown]")?.innerText,
        invalid: Array.from(node.querySelectorAll("[aria-invalid=true]"), el => el.dataset.field),
      }
    })
    assert.deepEqual(layout.overflow, [], "overflow on " + step + " at " + width)
    layouts.push({ width, ...layout })
    if (process.env.BLABBRR__DIRECT_SHOTS && (width === 390 || (width === 1280 && layouts.length === 1))) {
      await dialog.screenshot({ path: [process.env.BLABBRR__DIRECT_SHOTS, step + "-" + width + ".png"].join("/"), animations: "disabled" })
    }
  }
  result[step] = layouts.slice(0, -1)
}

const row = name => dialog.locator(".soju-choice", { has: page.locator(".soju-name", { hasText: new RegExp("^" + name + "$") }) })
const pick = name => row(name).locator(".soju-network").getByRole("checkbox")
const inRow = (name, label) => row(name).getByLabel(label, { exact: true })
const section = (name, label) => row(name).locator("summary", { hasText: label })
const focused = locator => locator.evaluate(node => node === document.activeElement)
const requests = []
page.on("request", request => {
  const { pathname } = new URL(request.url())
  if (request.method() !== "GET" && pathname.startsWith("/api/")) requests.push(pathname)
})

async function choose() {
  await view("picker")
  await dialog.getByRole("radio", { name: "Move to blabbrr" }).click()
  await button("Move 2 networks").waitFor()
  await view("move")
  await pick("Harbor").click()
  await button("Move 1 network").waitFor()
  await pick("Lantern").click()
  assert(await button("Move networks").isDisabled())
  await pick("Lantern").click()
  await pick("Harbor").click()
  await section("Harbor", "Connection details").click()
  assert.match(await inRow("Harbor", "IRC server").inputValue(), /^127\.0\.0\.1:\d+$/)
  await inRow("Harbor", "IRC account").fill("silt")
  await section("Harbor", "Connection details").click()
  await section("Lantern", "Connection details").click()
  const nick = inRow("Lantern", "Nick")
  const lantern = await nick.inputValue()
  await nick.fill("")
  requests.length = 0
  await button("Move 2 networks").click()
  const password = inRow("Harbor", "IRC password")
  await password.waitFor()
  assert(await focused(password), "The refused field must take the focus")
  assert(await password.evaluate(node => node.hasAttribute("data-masked")))
  await view("refusal")
  assert.deepEqual(result.refusal[0].invalid, ["soju-0-password"])
  await inRow("Harbor", "IRC account").fill("")
  await dialog.locator(".form-error[data-shown]").waitFor({ state: "detached" })
  await button("Move 2 networks").click()
  await dialog.getByText("Lantern: Enter your nick.", { exact: true }).waitFor()
  assert(await focused(nick), "The next problem must take the focus")
  await nick.fill(lantern)
  await section("Lantern", "Connection details").click()
  assert.deepEqual(requests, [], "A refused form must not reach the server")
  await section("Harbor", "Connection details").click()
  await section("Lantern", "Channels and invites").click()
  assert(await inRow("Lantern", "#beacon").isChecked())
  await inRow("Lantern", "#berth · Parted · Detached").click()
  await view("channels")
}

async function start(label) {
  const reply = page.waitForResponse(response => response.request().method() === "POST" && response.url().startsWith(origin + "/api/soju/"))
  await button(label).click()
  const response = await reply
  assert.equal(response.status(), 202)
  await button("Close").last().waitFor()
  return { sent: response.request().postDataJSON(), answer: await response.json() }
}

async function resume(name) {
  const socket = connect(Number(process.env.BLABBRR__SIM_PORT), "127.0.0.1")
  socket.setTimeout(5000, () => socket.destroy(Error("soju did not answer")))
  const login = Buffer.from(["", "silt/" + name, "correct horse"].join("\0")).toString("base64")
  socket.write(["CAP REQ :sasl", "NICK resume", "USER resume 0 * :resume", "AUTHENTICATE PLAIN", "AUTHENTICATE " + login, "CAP END", "PRIVMSG BouncerServ :network update -enabled true", ""].join("\r\n"))
  for await (const chunk of socket) if (String(chunk).includes("updated network")) return
}

try {
  await login()
  await discover()
  await choose()
  const { sent, answer } = await start("Move 2 networks")
  assert.deepEqual(sent.networks.map(network => [network.network, network.channels.map(channel => channel.name)]), [[0, ["#dock"]], [0, ["#beacon", "#berth"]]])
  assert(!JSON.stringify(answer).includes("correct horse"))
  const [harbor, lantern] = answer.moves.map(move => move.network)
  await dialog.getByText("1 network moved. 1 network didn’t move.").waitFor({ timeout: 30_000 })
  await dialog.getByText("Added 472 old messages").waitFor({ timeout: 30_000 })
  await view("progress")
  await page.keyboard.press("Escape")
  await dialog.waitFor({ state: "detached" })
  await page.click(".add-network")
  await dialog.getByRole("button", { name: /^Import from soju/ }).click()
  await button("Try again · Harbor").click()
  const trustIt = check(trust)
  await trustIt.waitFor()
  assert(!await trustIt.isChecked())
  await view("retry")
  const pin = result.retry[0].certificate.match(/[a-f0-9]{64}/)[0]
  const server = await (async () => {
    await section("Harbor", "Connection details").click()
    return inRow("Harbor", "IRC server").inputValue()
  })()
  let release
  const held = new Promise(resolve => { release = resolve })
  await page.route("**/api/soju/moves", async route => {
    await held
    await route.fulfill({ status: 400, json: { error: "Late" } })
  }, { times: 1 })
  const slow = page.waitForRequest("**/api/soju/moves")
  await button("Move 1 network").click()
  await slow
  await button("Back").click()
  const late = page.waitForResponse("**/api/soju/moves")
  release()
  await late
  await button("Try again · Harbor").click()
  await trustIt.waitFor()
  assert.equal(await dialog.locator(".form-error[data-shown]").count(), 0)
  await trustIt.click()
  const again = await start("Move 1 network")
  assert.deepEqual([again.sent.network, again.sent.pins], [harbor, [pin]])
  await dialog.getByText("2 networks moved.", { exact: true }).waitFor({ timeout: 30_000 })
  await view("moved")
  assert.deepEqual((await settings(harbor)).pins, [pin])
  await button("Import more networks").click()
  await field("Server").waitFor()
  assert.equal(await field("Password").inputValue(), "")
  await discover()
  await view("done")
  assert(await button("Import networks").isDisabled())
  await page.keyboard.press("Escape")
  await dialog.waitFor({ state: "detached" })
  const willow = await certificates(server, pin)
  for (const name of ["Lantern", "Harbor"]) await resume(name)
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
