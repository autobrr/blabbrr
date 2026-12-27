import assert from "node:assert/strict"
import { json } from "node:stream/consumers"

import { openPage, openSettings, wear } from "./browser.mjs"
import { asset } from "./passwords.mjs"

const people = { fox: "user-fox", elm: "user-elm" }
const first = { theme: "nord", mode: "dark", font: "inter" }
const winner = { theme: "dracula", mode: "dark", size: "large" }
const widths = [1280, 640, 639, 390, 320]

export function sharingServer(snapshot) {
  let supported = true
  let failures = 1
  let release
  const saved = Object.fromEntries(Object.keys(people).map((name) => [name, { revision: 1 }]))
  const streams = new Map()
  const requests = []
  const features = () => ["user-identity", ...(supported ? ["shared-appearance"] : [])]
  const personOf = ({ headers }) => /session=(\w+)/.exec(headers.cookie ?? "")?.[1]
  const save = (person, appearance) => {
    saved[person] = { revision: saved[person].revision + 1, appearance }
    for (const [stream, owner] of streams) {
      if (owner === person) stream.write("event: preferences\ndata: " + JSON.stringify(saved[person]) + "\n\n")
    }
  }
  const share = async (person, res) => {
    const { shareAppearance: { userId, choices } } = await json(res.req)
    assert.equal(userId, people[person])
    requests.push([person, choices])
    if (failures-- > 0) return res.writeHead(503).end('{"error":"Unavailable"}')
    if (person === "elm") {
      save(person, winner)
      return res.writeHead(409).end('{"error":"Your devices already share an appearance."}')
    }
    await new Promise((resolve) => { release = resolve })
    save(person, choices)
    res.end(JSON.stringify(saved[person]))
  }
  const respond = (path, res) => {
    const { req } = res
    const person = personOf(req)
    if (path === "/api/auth/login") {
      void json(req).then(({ username }) => {
        res.setHeader("Set-Cookie", `session=${username}; Path=/; HttpOnly`)
        res.end(JSON.stringify({ username, userId: people[username] }))
      })
    } else if (path === "/api/auth/logout") {
      res.setHeader("Set-Cookie", "session=; Path=/; Max-Age=0")
      res.writeHead(204).end()
    } else if (path === "/api/auth/check-setup") res.end('{"setupRequired":false}')
    else if (path === "/api/auth/me") {
      if (person) res.end(JSON.stringify({ username: person, userId: people[person] }))
      else res.writeHead(401).end('{"error":"Sign in again."}')
    } else if (path === "/api/version") {
      res.end(JSON.stringify({ version: "dev", minimumClientVersion: "0.0.0", features: features() }))
    } else if (path === "/api/events") {
      streams.set(res, person)
      res.once("close", () => streams.delete(res))
      res.writeHead(200, { "Content-Type": "text/event-stream" })
      res.write("event: snapshot\ndata: " + JSON.stringify({ ...snapshot, features: features(), preferences: { ...saved[person], ...(supported ? {} : { appearance: undefined }) } }) + "\n\n")
    } else if (path === "/api/preferences") {
      if (req.method === "PATCH") void share(person, res)
      else res.end(JSON.stringify(saved[person]))
    } else if (path === "/advance") {
      if (release) {
        release()
        release = undefined
      } else supported = false
      res.writeHead(204).end()
    } else if (path.startsWith("/api/")) return false
    else asset(path, res)
    return true
  }
  respond.verify = () => assert.deepEqual(requests, [["fox", first], ["fox", first], ["elm", { theme: "darcula", mode: "dark" }]])
  return respond
}

const look = (page) => page.evaluate(() => {
  const { theme, scheme, text } = document.documentElement.dataset
  return { theme, scheme, text, font: document.querySelector("[data-font][data-state=on]")?.dataset.font }
})

async function signIn(page, username) {
  await page.getByLabel("Username").fill(username)
  await page.getByLabel("Password", { exact: true }).fill("local fixture")
  await page.getByRole("button", { name: "Sign in" }).click()
  await page.locator(".composer").waitFor()
}

const parts = {
  "setting-3": null, "setting-title-3": "h3", "setting-hint-3": ".settings-hint:not([role])",
  "share-status": "[role=status]", "share-problem": "[role=alert]", "share-appearance": "button",
}

async function measure(page, state) {
  const panel = page.locator(`[data-appearance-share=${state}]`)
  await panel.waitFor()
  const views = []
  for (const width of widths) {
    await page.setViewportSize({ width, height: 800 })
    await page.waitForFunction((view) => document.querySelector(".settings")?.dataset.view === view &&
      document.getAnimations().every((motion) => motion.playState !== "running"), width < 640 ? "section" : "split")
    await page.evaluate(() => document.fonts.ready)
    views.push({
      width,
      ...await panel.evaluate(async (node, parts) => {
        node.scrollIntoView({ block: "end" })
        await new Promise((resolve) => { requestAnimationFrame(() => requestAnimationFrame(resolve)) })
        const boxes = {}
        const words = {}
        for (const [key, selector] of Object.entries(parts)) {
          const part = selector ? node.querySelector(selector) : node
          const shown = part?.checkVisibility() ?? false
          const { x, y, width, height } = shown ? part.getBoundingClientRect() : {}
          boxes[key] = shown ? [x, y, width, height] : null
          if (selector) words[key] = shown ? part.textContent : null
        }
        return { boxes, words, busy: node.querySelector("button")?.getAttribute("aria-disabled") === "true" }
      }, parts),
    })
  }
  await page.setViewportSize({ width: 1280, height: 800 })
  return { state, views }
}

export async function sharedAppearance(url, advance) {
  const signedOut = { url: url + "/", signedIn: false, ready: ".gate-card" }
  const { browser, page } = await openPage(undefined, { reducedMotion: "reduce" }, signedOut)
  const panels = {}
  const read = async (state) => { panels[state] = await measure(page, state) }
  const press = () => page.locator("[data-appearance-share] button").click()
  try {
    page.setDefaultTimeout(7500)
    await signIn(page, "fox")
    await wear(page, first)
    await openSettings(page, "appearance")
    await read("ready")
    await press()
    await read("failed")
    assert.deepEqual(await look(page), { theme: "nord", scheme: "dark", text: undefined, font: "inter" }, "A failed request keeps the appearance")
    await press()
    await read("pending")
    assert(await page.locator("[data-appearance-share] button").evaluate((node) => node === document.activeElement), "The button keeps focus while it waits")
    await page.keyboard.press("Enter")
    await wear(page, { theme: "darcula" })
    await advance(url)
    await read("saved")
    assert.deepEqual(await look(page), { theme: "darcula", scheme: "dark", text: undefined, font: "inter" }, "A change made during the request stays")

    const other = await openPage(undefined, { reducedMotion: "reduce" }, signedOut)
    try {
      other.page.setDefaultTimeout(7500)
      await signIn(other.page, "fox")
      await openSettings(other.page, "appearance")
      await other.page.locator("[data-appearance-share=shared]").waitFor()
      await other.page.waitForFunction(() => document.documentElement.dataset.theme === "nord")
      assert.deepEqual(await look(other.page), { theme: "nord", scheme: "dark", text: undefined, font: "inter" }, "A new device follows the shared appearance")
      await other.page.route("**/api/**", (route) => route.abort())
      await other.page.reload()
      await other.page.waitForFunction(() => document.documentElement.dataset.theme === "nord")
    } finally {
      await other.browser.close()
    }

    await page.keyboard.press("Escape")
    await page.locator('[data-panel="settings"]').waitFor({ state: "detached" })
    await page.reload()
    await page.locator(".composer").waitFor()
    await openSettings(page, "appearance")
    await read("shared")
    await openSettings(page, "account")
    await page.getByRole("button", { name: "Sign out" }).click()
    await page.getByLabel("Username").waitFor()

    await signIn(page, "elm")
    assert.equal((await look(page)).theme, "blabbrr", "Another user keeps a separate appearance")
    await wear(page, { theme: "darcula", mode: "dark" })
    await openSettings(page, "appearance")
    await page.locator("[data-appearance-share=ready]").waitFor()
    await press()
    await read("conflict")
    await page.waitForFunction(() => document.documentElement.dataset.text === "large")
    assert.equal((await look(page)).theme, "darcula", "The device that lost keeps its own choices")

    await advance(url)
    await page.reload()
    await page.locator(".composer").waitFor()
    await openSettings(page, "appearance")
    assert.equal(await page.locator("[data-appearance-share]").count(), 0, "An older server has nothing to share")
    return panels
  } finally {
    await browser.close()
  }
}
