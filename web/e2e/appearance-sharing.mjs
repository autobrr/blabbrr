import assert from "node:assert/strict"
import { json } from "node:stream/consumers"

import { dismissPanel, openPage, openSettings, wear } from "./browser.mjs"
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

async function resizeSettings(page, width) {
  await page.setViewportSize({ width, height: 800 })
  await page.waitForFunction((view) => document.querySelector(".settings")?.dataset.view === view &&
    document.getAnimations().every((motion) => motion.playState !== "running"), width < 640 ? "section" : "split")
  await page.evaluate(() => document.fonts.ready)
}

async function measure(page, state) {
  const panel = page.locator(`[data-appearance-share=${state}]`)
  await panel.waitFor()
  const views = []
  for (const width of widths) {
    await resizeSettings(page, width)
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
  await resizeSettings(page, 1280)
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

const following = { theme: "catppuccin", mode: "dark", font: "inter", variations: { catppuccin: "peach" } }
const elsewhere = [{ theme: "kanagawa-wave", font: "fira-code", size: "small" }, { theme: "dracula" }, { theme: "phosphor", size: "larger" }]

export function editingServer(snapshot) {
  let saved = { revision: 1, appearance: following }
  let release
  const streams = new Set()
  const requests = []
  const remote = elsewhere.slice()
  const merge = (change) => {
    const { appearance } = saved
    saved = { revision: saved.revision + 1, appearance: { ...appearance, ...change, variations: { ...appearance.variations, ...change.variations } } }
    for (const stream of streams) stream.write("event: preferences\ndata: " + JSON.stringify(saved) + "\n\n")
  }
  const edit = async (res) => {
    const { changeAppearance: { userId, choices } } = await json(res.req)
    assert.equal(userId, people.fox)
    requests.push(choices)
    if (requests.length === 1) await new Promise((resolve) => { release = resolve })
    if (requests.length === 2) return res.writeHead(503).end('{"error":"Unavailable"}')
    merge(choices)
    res.end(JSON.stringify(saved))
  }
  const features = ["user-identity", "shared-appearance", "shared-appearance-edits"]
  const respond = (path, res) => {
    const { req } = res
    const account = JSON.stringify({ username: "fox", userId: people.fox })
    const signedIn = /session=fox/.test(req.headers.cookie ?? "")
    if (path === "/api/auth/login") {
      req.resume()
      res.setHeader("Set-Cookie", "session=fox; Path=/; HttpOnly")
      res.end(account)
    } else if (path === "/api/auth/check-setup") res.end('{"setupRequired":false}')
    else if (path === "/api/auth/me") {
      if (signedIn) res.end(account)
      else res.writeHead(401).end('{"error":"Sign in again."}')
    } else if (path === "/api/version") res.end(JSON.stringify({ version: "dev", minimumClientVersion: "0.0.0", features }))
    else if (path === "/api/events") {
      streams.add(res)
      res.once("close", () => streams.delete(res))
      res.writeHead(200, { "Content-Type": "text/event-stream" })
      res.write("event: snapshot\ndata: " + JSON.stringify({ ...snapshot, features, preferences: saved }) + "\n\n")
    } else if (path === "/api/preferences" && req.method === "PATCH") void edit(res)
    else if (path === "/advance") {
      if (release) {
        release()
        release = undefined
      } else merge(remote.shift())
      res.writeHead(204).end()
    } else if (path.startsWith("/api/")) return false
    else asset(path, res)
    return true
  }
  respond.verify = () => {
    assert.deepEqual(requests, [{ mode: "light" }, { size: "larger" }, { theme: "catppuccin" }, { variations: { catppuccin: "blue" } }])
    assert.deepEqual(remote, [])
  }
  return respond
}

const scopeGroups = [
  { name: "theme", id: "0", title: "Theme", value: "[data-theme-button]", valueKey: "choose-theme" },
  { name: "mode", id: "mode", title: "Color mode", value: "[data-slot=toggle-group]:not([data-scope])", valueKey: "appearance-modes" },
  { name: "accent", id: "accent", title: "Accent", value: "[data-slot=toggle-group]:not([data-scope])", valueKey: "appearance-accents" },
  { name: "size", id: "1", title: "Text size", value: "[data-slot=toggle-group]:not([data-scope])", valueKey: "setting-options-1" },
  { name: "font", id: "2", title: "Chat font", value: "[data-slot=toggle-group]:not([data-scope])", valueKey: "setting-options-2" },
]

async function measureScopes(page, without = []) {
  const expected = scopeGroups.filter(({ name }) => !without.includes(name))
  await page.mouse.move(0, 0)
  await page.locator("[data-scope=theme]").waitFor()
  const views = []
  for (const width of widths) {
    await resizeSettings(page, width)
    assert.deepEqual(await page.locator("[data-scope]").evaluateAll((nodes) => nodes.map((node) => node.dataset.scope)), expected.map(({ name }) => name))
    const scopes = {}
    for (const group of expected) {
      const { name, title } = group
      scopes[name] = await page.locator(`[data-scope=${name}]`).evaluate(async (node, { name, id, value, valueKey }) => {
        const section = node.closest(".setting")
        section.scrollIntoView({ block: "start" })
        await new Promise((resolve) => { requestAnimationFrame(() => requestAnimationFrame(resolve)) })
        const top = section.getBoundingClientRect().y
        const box = (part) => {
          const { x, y, width, height } = part.getBoundingClientRect()
          return [x, y - top, width, height]
        }
        const choices = [...node.querySelectorAll("[role=radio]")]
        const heading = section.querySelector("h3")
        const control = section.querySelector(value)
        const restriction = section.querySelector("[data-scheme-restriction]")
        const hint = section.querySelector("h3 ~ .settings-hint")
        const [title, scope, chosen, first, explained] = [heading, node, control, choices[0], hint ?? heading].map((part) => part.getBoundingClientRect())
        const probe = document.body.appendChild(document.createElement("span"))
        const ink = (color) => {
          probe.style.color = `oklab(from ${color} l a b / alpha)`
          const [l, a, b, alpha = 1] = getComputedStyle(probe).color.slice(6, -1).split(/(?: \/ | )/).map(Number)
          return [l, a, b, alpha]
        }
        const styles = choices.map((choice) => {
          const css = getComputedStyle(choice)
          const marker = getComputedStyle(choice.firstElementChild)
          return { size: parseFloat(css.fontSize), ink: ink(css.color), marker: ink(marker.borderColor), ring: parseFloat(marker.borderWidth), quiet: ink(css.backgroundColor)[3] === 0 && css.borderWidth === "0px" }
        })
        probe.remove()
        const parts = choices.flatMap((choice) => {
          const key = `scope-${name}-${choice.dataset.scopeChoice}`
          return [[key, choice], [key + "-marker", choice.firstElementChild], [key + "-label", choice.lastElementChild]]
        })
        const item = control.querySelector("[role=radio]")
        return {
          title: heading.textContent,
          hint: hint?.textContent ?? null,
          styles,
          valueSize: name === "accent" ? null : parseFloat(getComputedStyle(item ?? control).fontSize),
          valueHeight: item?.getBoundingClientRect().height ?? null,
          explained: !hint || (explained.top >= title.bottom && explained.top - title.bottom <= parseFloat(getComputedStyle(section).rowGap) + 1),
          row: choices.every((choice) => choice.getBoundingClientRect().top === first.top) ||
            choices.reduce((sum, choice) => sum + choice.getBoundingClientRect().width, parseFloat(getComputedStyle(node).columnGap)) > scope.width,
          grouped: section.getAttribute("aria-labelledby") === heading.id && section.querySelectorAll("h3, [data-scope]").length === 2,
          beside: scope.left >= title.right && scope.top < title.bottom,
          below: scope.top >= explained.bottom && Math.abs(choices[0].firstElementChild.getBoundingClientRect().left - title.left) < 1,
          first: scope.bottom <= chosen.top && !!(node.compareDocumentPosition(control) & Node.DOCUMENT_POSITION_FOLLOWING),
          restriction: restriction?.textContent ?? null,
          boxes: { [`setting-title-${id}`]: box(heading), [valueKey]: box(control), [`scope-${name}`]: box(node), ...(hint && { [`setting-hint-${id}`]: box(hint) }), ...Object.fromEntries(parts.map(([key, part]) => [key, box(part)])) },
          label: node.getAttribute("aria-label"),
          choices: choices.map((choice) => [choice.textContent, choice.getAttribute("aria-checked") === "true"]),
          fits: choices.every((choice) => {
            const text = document.createRange()
            text.selectNodeContents(choice)
            const [label, room] = [text.getBoundingClientRect(), choice.getBoundingClientRect()]
            return label.left >= room.left && label.right <= room.right && room.right <= section.getBoundingClientRect().right
          }),
        }
      }, group)
      const { [name]: seen } = scopes
      assert.equal(seen.title, title)
      assert(seen.grouped, `${title} has its own group at ${width}px`)
      assert(seen.first, `The scope of ${name} comes before its choice at ${width}px`)
      assert(width === 1280 || width === 639 ? seen.beside : seen.below, `The scope of ${name} sits in the wrong place at ${width}px`)
      assert(seen.fits, `The choices of ${name} fit at ${width}px`)
      assert(seen.explained, `The hint of ${name} follows its heading at ${width}px`)
      assert.equal(seen.hint !== null, name === "size" || name === "font")
      assert(seen.row, `The choices of ${name} take a second row only when they need it at ${width}px`)
      const [on, off] = seen.choices[0][1] ? seen.styles : seen.styles.toReversed()
      assert(on.quiet && off.quiet, `The scope of ${name} has no box`)
      assert(on.ring > 2 * off.ring && on.ink.join() !== off.ink.join(), `The selected scope of ${name} stands out`)
      if (seen.valueSize !== null) assert.deepEqual(seen.styles.map(({ size }) => size), [seen.valueSize, seen.valueSize], `The scope of ${name} uses the text size of its choice at ${width}px`)
    }
    assert.equal(scopes.mode.valueHeight, scopes.size.valueHeight, `Color mode is as tall as Text size at ${width}px`)
    views.push({ width, scopes })
  }
  await resizeSettings(page, 1280)
  return views
}

async function touchScopes(browser, page) {
  const context = await browser.newContext({ viewport: { width: 320, height: 640 }, hasTouch: true, isMobile: true, reducedMotion: "reduce", storageState: await page.context().storageState() })
  try {
    const phone = await context.newPage()
    await phone.goto(page.url())
    await phone.locator(".composer").waitFor()
    await openSettings(phone, "appearance")
    const local = phone.locator("[data-scope=mode] [data-scope-choice=device]")
    const boxes = await phone.locator("[data-scope-choice]").evaluateAll((nodes) => nodes.map((node) => node.getBoundingClientRect().height))
    assert(boxes.length === 8 && boxes.every((height) => height >= 44), "The scope choices are large enough for a finger")
    const apart = await phone.locator(".setting:has([data-scope])").evaluateAll((sections) => sections.every((section) => {
      const scope = section.querySelector("[data-scope]").getBoundingClientRect()
      const value = section.querySelector("[data-theme-button], [data-slot=toggle-group]:not([data-scope])").getBoundingClientRect()
      return scope.bottom <= value.top && scope.top >= section.getBoundingClientRect().top
    }))
    assert(apart, "The scope choices leave the setting below them free")
    await local.tap()
    await phone.locator("[data-scope=mode] [data-scope-choice=device][aria-checked=true]").waitFor()
  } finally {
    await context.close()
  }
}

export async function appearanceScopes(url, advance) {
  const { browser, page } = await openPage(undefined, { reducedMotion: "reduce" }, { url: url + "/", signedIn: false, ready: ".gate-card" })
  const result = { states: {}, quick: {} }
  const scope = (name, place) => page.locator(`[data-scope=${name}] [data-scope-choice=${place}]`)
  const until = (expected) => page.waitForFunction((expected) => {
    const { theme, scheme, text, variation } = document.documentElement.dataset
    const shown = { theme, scheme, variation, text: text ?? "default" }
    return Object.entries(expected).every(([key, value]) => shown[key] === value)
  }, expected)
  const record = async (state, name = state) => { result.states[name] = await measure(page, state) }
  const quick = async (name) => {
    const picker = page.locator('[data-panel="appearance"]')
    await picker.evaluate((node) => Promise.allSettled(node.getAnimations().map((motion) => motion.finished)))
    result.quick[name] = await picker.evaluate((node) => {
      const box = (selector) => {
        const { x, y, width, height } = node.querySelector(selector).getBoundingClientRect()
        return [x, y, width, height]
      }
      return { text: node.querySelector("[data-quick-scope]").textContent, boxes: { "appearance-header": box("[data-slot=sheet-header]"), "appearance-search": box("[data-slot=command-input-wrapper]") } }
    })
  }
  try {
    page.setDefaultTimeout(7500)
    await signIn(page, "fox")
    await until({ theme: "catppuccin", scheme: "dark", variation: "peach", text: "default" })
    await openSettings(page, "appearance")
    result.following = await measureScopes(page)
    await record("shared", "following")

    await scope("size", "device").click()
    await page.locator("[data-scope=size] [data-scope-choice=device][aria-checked=true]").waitFor()
    await page.locator("[data-size=larger]").click()
    await until({ text: "larger" })
    result.larger = await measureScopes(page)
    await page.locator("[data-size=large]").click()
    await scope("accent", "device").click()
    await page.locator("[data-scope=accent] [data-scope-choice=device][aria-checked=true]").waitFor()
    await page.locator("[data-font=inter]").click()
    await until({ text: "large" })
    await advance(url)
    await until({ theme: "kanagawa-wave", text: "large" })
    assert.equal((await look(page)).font, "fira-code", "The font follows the other device")
    await page.reload()
    await page.locator(".composer").waitFor()
    await until({ theme: "kanagawa-wave", text: "large" })
    await openSettings(page, "appearance")
    result.mixed = await measureScopes(page)
    await scope("size", "shared").click()
    await until({ text: "small" })

    await page.getByRole("radio", { name: "Light", exact: true }).click()
    await until({ scheme: "light" })
    await record("saving")
    await advance(url)
    await record("shared")
    await page.locator("[data-size=larger]").click()
    await page.locator("[data-appearance-share=unsaved]").waitFor()
    await until({ text: "small" })
    await record("unsaved")
    await dismissPanel(page, "settings")

    await page.getByRole("button", { name: "Change the theme" }).click()
    const picker = page.locator('[data-panel="appearance"]')
    await quick("shared")
    await page.keyboard.press("ArrowDown")
    await page.waitForFunction(() => document.documentElement.dataset.theme !== "kanagawa-wave")
    const tried = (await look(page)).theme
    await advance(url)
    await picker.locator('[cmdk-item][data-value=dracula] [aria-label="In use"]').waitFor()
    assert.equal((await look(page)).theme, tried, "A change from another device leaves the trial alone")
    await page.keyboard.press("Escape")
    await until({ theme: "dracula", scheme: "light" })

    await page.getByRole("button", { name: "Change the theme" }).click()
    await page.keyboard.type("catppuccin")
    await page.keyboard.press("Enter")
    await until({ theme: "catppuccin", variation: "peach" })
    await page.getByRole("button", { name: "Change the theme" }).click()
    await quick("mixed")
    await picker.getByRole("radio", { name: "green", exact: true }).click()
    await until({ variation: "green" })
    await dismissPanel(page, "appearance")
    await openSettings(page, "appearance")
    await scope("accent", "shared").click()
    await until({ variation: "peach" })
    await page.locator(".settings").getByRole("radio", { name: "blue", exact: true }).click()
    await until({ variation: "blue" })
    await page.locator("[data-appearance-share=shared]").waitFor()

    await advance(url)
    await until({ theme: "phosphor", scheme: "dark", text: "larger" })
    result.single = await measureScopes(page, ["accent"])
    for (const { scopes } of result.single) assert.equal(scopes.mode.restriction, "Dark only")
    await scope("mode", "device").click()
    await page.locator("[data-scope=mode] [data-scope-choice=device][data-state=on]").waitFor()
    await scope("mode", "shared").click()
    await touchScopes(browser, page)
    return result
  } finally {
    await browser.close()
  }
}
