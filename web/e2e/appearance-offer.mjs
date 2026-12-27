import assert from "node:assert/strict"
import { json } from "node:stream/consumers"

import { openPage, openSettings } from "./browser.mjs"
import { asset } from "./passwords.mjs"

const widths = [1280, 390, 320]
const people = { fox: "user-fox", elm: "user-elm" }
const site = "blabbrr.appearance:"
const plain = "blabbrr"

export function identityServer(snapshot) {
  let person = null
  let identified = true
  const writes = []
  const features = () => ["mention-controls", ...(identified ? ["user-identity"] : [])]
  const account = () => JSON.stringify({ username: person, ...(identified ? { userId: people[person] } : {}) })
  const respond = (address, res) => {
    const path = address.replace(/^\/other(?=\/)/, "")
    const { req } = res
    if (path === "/api/preferences" || path === "/advance") writes.push(path)
    if (path === "/api/auth/login") {
      void json(req).then(({ username }) => {
        person = username
        res.setHeader("Set-Cookie", "session=fixture; Path=/; HttpOnly")
        res.end(account())
      })
    } else if (path === "/api/auth/logout") {
      person = null
      res.writeHead(204).end()
    } else if (path === "/advance") {
      identified = !identified
      res.writeHead(204).end()
    } else if (path === "/api/version") {
      res.end(JSON.stringify({ version: "dev", minimumClientVersion: "0.0.0", features: features() }))
    } else if (path === "/api/events") {
      res.writeHead(200, { "Content-Type": "text/event-stream" })
      res.write("event: snapshot\ndata: " + JSON.stringify({ ...snapshot, features: features() }) + "\n\n")
    } else if (path === "/api/auth/check-setup") res.end('{"setupRequired":false}')
    else if (path === "/api/auth/me") {
      if (person === null) res.writeHead(401).end('{"error":"Sign in again."}')
      else res.end(account())
    } else if (path.startsWith("/api/")) return false
    else asset(path, res)
    return true
  }
  respond.verify = () => assert.deepEqual(writes, ["/advance", "/advance"], "A local appearance must not reach the server")
  return respond
}

const shownTheme = (page) => page.evaluate(() => document.documentElement.dataset.theme)
const look = (page) => page.evaluate(() => {
  const { theme, scheme, variation, text } = document.documentElement.dataset
  return { theme, scheme, variation, text }
})
const profile = (page, key) => page.evaluate((key) => JSON.parse(localStorage.getItem(key)), site + key)

async function signIn(page, username) {
  await page.getByLabel("Username").fill(username)
  await page.getByLabel("Password", { exact: true }).fill("local fixture")
  await page.getByRole("button", { name: "Sign in" }).click()
}

async function signOut(page) {
  const panel = await openSettings(page, "account")
  await panel.getByRole("button", { name: "Sign out" }).click()
  await page.getByLabel("Username").waitFor()
  assert.equal(await shownTheme(page), plain, "The sign-in form keeps the default appearance")
}

async function measure(page, area, keys) {
  const views = []
  for (const width of widths) {
    await page.setViewportSize({ width, height: 800 })
    await page.waitForFunction((width) => {
      const settings = document.querySelector(".settings")
      return innerWidth === width && (!settings || settings.dataset.view === (width < 640 ? "section" : "split")) &&
        document.getAnimations().every((motion) => motion.playState !== "running")
    }, width)
    await page.evaluate(() => document.fonts.ready)
    const boxes = {}
    for (const [key, selector] of Object.entries(keys)) {
      const { x, y, width, height } = await (selector === "" ? area : area.locator(selector)).boundingBox()
      boxes[key] = [x, y, width, height]
    }
    views.push({ width, boxes })
  }
  await page.setViewportSize({ width: 1280, height: 800 })
  return views
}

const words = async (area) => ({
  title: await area.locator("h1, h3").textContent(),
  hint: await area.locator("p:not(.brand)").textContent(),
  actions: await area.getByRole("button").allTextContents(),
})

const seedPrevious = () => {
  localStorage.clear()
  localStorage.setItem("snug.theme", JSON.stringify({ theme: "nord", mode: "dark", variations: {} }))
  localStorage.setItem("snug.text", '"large"')
}

const watchPage = () => {
  window.seen = { chat: false, themes: [] }
  new MutationObserver(() => {
    window.seen.chat ||= document.querySelector(".composer") !== null
    const { theme } = document.documentElement.dataset
    if (window.seen.themes.at(-1) !== theme) window.seen.themes.push(theme)
  }).observe(document, { subtree: true, childList: true, attributes: true, attributeFilter: ["data-theme"] })
}

async function severalTabs(url) {
  const { browser, context, page: left } = await openPage(undefined, { reducedMotion: "reduce" }, { url: url + "/", signedIn: false, ready: ".gate-card" })
  context.setDefaultTimeout(7500)
  const offerIn = (page) => page.locator("[data-appearance-offer]")
  const answer = (page, name) => offerIn(page).getByRole("button", { name, exact: true }).click()
  const account = "**/api/auth/me"
  try {
    await signIn(left, "fox")
    await left.locator(".composer").waitFor()
    await left.evaluate(seedPrevious)
    await context.addInitScript(watchPage)
    const right = await context.newPage()
    let asked = 0
    let release
    const both = new Promise((resolve) => { release = resolve })
    await context.route(account, async (route) => {
      const response = await route.fetch()
      if (++asked === 2) release()
      await both
      await route.fulfill({ response })
    })
    await Promise.all([left.reload(), right.goto(url + "/")])
    await Promise.all([left, right].map((page) => offerIn(page).waitFor()))
    await context.unroute(account)
    const checked = right.waitForResponse(account)
    await left.evaluate((key) => {
      localStorage.setItem(key, JSON.stringify({ ...JSON.parse(localStorage.getItem(key)), tag: "competing" }))
    }, `${site}resume:${url}/`)
    await checked
    await left.waitForTimeout(500)
    for (const page of [left, right]) {
      assert.equal(await page.evaluate(() => window.seen.chat), false, "Tabs that start together both wait for an answer")
      assert.equal(await offerIn(page).count(), 1)
      assert.equal(await shownTheme(page), plain)
    }
    await answer(right, "Keep")
    for (const page of [left, right]) {
      await page.locator(".composer").waitFor()
      await page.waitForFunction(() => document.documentElement.dataset.theme === "nord")
    }

    let late
    const held = new Promise((resolve) => {
      void right.route(account, async (route) => {
        if (late) return route.continue()
        const response = await route.fetch()
        late = () => route.fulfill({ response })
        resolve()
      })
    })
    await right.reload()
    await held
    await signOut(left)
    await right.waitForFunction((plain) => document.documentElement.dataset.theme === plain, plain)
    await right.evaluate(() => { window.seen.themes = [] })
    await late()
    await right.getByLabel("Username").waitFor()
    const seen = await right.evaluate(() => window.seen)
    assert(!seen.chat && !seen.themes.includes("nord"), "A late reply must not bring back a signed-out appearance")
    assert.equal(await profile(right, `resume:${url}/`), null)
    await right.close()

    await left.evaluate(seedPrevious)
    await signIn(left, "elm")
    await offerIn(left).waitFor()
    await left.evaluate(() => {
      Storage.prototype.setItem = () => { throw new DOMException("full", "QuotaExceededError") }
    })
    await answer(left, "Keep")
    await left.locator(".composer").waitFor()
    await left.waitForFunction(() => document.documentElement.dataset.theme === "nord")
    assert.equal(await left.evaluate(() => JSON.parse(localStorage.getItem("snug.theme")).theme), "nord", "An appearance that could not be saved keeps its original")
    await left.reload()
    await offerIn(left).waitFor()
    assert.equal(await shownTheme(left), plain)
    await answer(left, "Don’t keep")
    await left.locator(".composer").waitFor()
    await signOut(left)

    await left.route(account, async (route) => {
      const response = await route.fetch()
      if (!response.ok()) return route.fulfill({ response })
      const { userId, ...rest } = await response.json()
      assert.equal(userId, people.elm)
      await route.fulfill({ response, json: rest })
    })
    await signIn(left, "elm")
    await left.locator(".composer").waitFor()
    await left.evaluate((key) => {
      localStorage.clear()
      localStorage.setItem(key, JSON.stringify({ tag: "older", username: "elm", id: null, choices: {} }))
    }, `${site}resume:${url}/`)
    await left.reload()
    const composer = left.locator(".composer textarea")
    await composer.fill("Unsent")
    await left.evaluate(() => window.wearLook({ theme: "dracula" }))
    await left.waitForFunction(() => document.documentElement.dataset.theme === "dracula")
    await left.unroute(account)
    const identified = left.waitForResponse(account)
    await left.evaluate(() => window.dispatchEvent(new Event("online")))
    await identified
    await openSettings(left, "appearance")
    await offerIn(left).waitFor()
    assert.equal(await shownTheme(left), "dracula", "An open chat keeps its appearance when the server starts to send user IDs")
    assert.equal(await profile(left, `user:${url}/#user-elm`), null)
    await answer(left, "Keep")
    await offerIn(left).waitFor({ state: "detached" })
    assert.equal(await shownTheme(left), "dracula")
    assert.deepEqual((await profile(left, `user:${url}/#user-elm`)).choices, { theme: "dracula" })
    await left.keyboard.press("Escape")
    await left.locator('[data-panel="settings"]').waitFor({ state: "detached" })
    assert.equal(await composer.inputValue(), "Unsent")
    await signOut(left)
  } finally {
    await browser.close()
  }
}

export async function previousAppearance(url, advance) {
  await severalTabs(url)
  const { browser, page } = await openPage(undefined, { reducedMotion: "reduce" }, { url: url + "/", signedIn: false, ready: ".gate-card" })
  page.setDefaultTimeout(7500)
  try {
    await page.evaluate(() => {
      localStorage.setItem("snug.theme", JSON.stringify({ theme: "nord", mode: "dark", variations: { catppuccin: "peach" } }))
      localStorage.setItem("snug.text", '"large"')
      localStorage.setItem("blabbrr.chatFont", "inter")
    })
    await page.reload()
    await page.getByLabel("Username").waitFor()
    assert.equal(await shownTheme(page), plain, "Unclaimed choices stay hidden at the gate")

    const offer = page.locator("[data-appearance-offer]")
    await signIn(page, "fox")
    await offer.waitFor()
    assert.equal(await page.locator(".composer").count(), 0, "The offer comes before chat")
    assert.equal(await shownTheme(page), plain)
    assert(await offer.getByRole("button").first().evaluate((node) => node === document.activeElement))
    const gate = {
      ...await words(offer),
      views: await measure(page, offer, {
        "gate-card": "", "gate-brand": ".brand", "gate-title": "h1", "gate-hint": ".setup-hint",
        "appearance-keep": "button >> nth=0", "appearance-later": "button >> nth=1", "appearance-decline": "button >> nth=2",
      }),
    }
    await page.keyboard.press("Escape")
    await page.locator(".composer").waitFor()
    assert.equal(await shownTheme(page), plain)
    assert.deepEqual(await profile(page, `user:${url}/#user-fox`), { choices: {}, held: {}, deferred: true })

    await openSettings(page, "appearance")
    const settings = {
      ...await words(offer),
      views: await measure(page, offer, {
        "setting-offer": "", "setting-title-offer": "h3", "setting-hint-offer": "p",
        "appearance-keep": "button >> nth=0", "appearance-decline": "button >> nth=1",
      }),
    }
    await page.keyboard.press("Escape")
    await page.locator('[data-panel="settings"]').waitFor({ state: "detached" })
    await signOut(page)

    await signIn(page, "elm")
    await offer.getByRole("button", { name: gate.actions[0], exact: true }).click()
    await page.locator(".composer").waitFor()
    const chosen = { theme: "nord", scheme: "dark", text: "large", variation: undefined }
    assert.deepEqual(await look(page), chosen, "Chat opens with the accepted appearance")
    assert.deepEqual((await profile(page, `user:${url}/#user-elm`)).choices, { theme: "nord", mode: "dark", font: "inter", size: "large", variations: { catppuccin: "peach" } })
    assert.equal(await profile(page, "legacy"), "retired")
    await signOut(page)

    await signIn(page, "fox")
    await page.locator(".composer").waitFor()
    assert.equal(await shownTheme(page), plain, "Another user never sees the accepted appearance")
    assert.equal(await offer.count(), 0)
    await signOut(page)

    await signIn(page, "elm")
    await page.locator(".composer").waitFor()
    assert.deepEqual(await look(page), chosen, "The next sign-in finds the appearance again")
    await page.route("**/api/**", (route) => route.abort())
    await page.reload()
    await page.waitForFunction(() => document.documentElement.dataset.theme === "nord" && document.documentElement.dataset.text === "large")
    await page.unroute("**/api/**")
    await page.reload()
    await page.locator(".composer").waitFor()
    await signOut(page)

    await advance(url)
    await page.reload()
    await page.getByLabel("Username").waitFor()
    await signIn(page, "elm")
    await page.locator(".composer").waitFor()
    assert.equal(await shownTheme(page), plain, "An older server cannot confirm whose appearance it is")
    await page.evaluate(() => window.wearLook({ theme: "dracula" }))
    await page.waitForFunction(() => document.documentElement.dataset.theme === "dracula")
    await page.goto(url + "/other/")
    await page.locator(".composer").waitFor()
    assert.equal(await shownTheme(page), plain, "Another path on the same address has its own appearance")
    await page.goto(url + "/")
    await page.locator(".composer").waitFor()
    assert.equal(await shownTheme(page), "dracula", "The older server’s session continues with its own appearance")

    await advance(url)
    await page.reload()
    await offer.waitFor()
    assert.equal(await page.locator(".composer").count(), 0)
    assert.equal(await shownTheme(page), "nord", "The confirmed user returns to their own appearance")
    await offer.getByRole("button", { name: gate.actions[2], exact: true }).click()
    await page.locator(".composer").waitFor()
    assert.equal(await shownTheme(page), "nord")
    assert.equal(await profile(page, `local:${url}/#elm`), null)
    return { gate, settings }
  } finally {
    await browser.close()
  }
}
