import assert from "node:assert/strict"
import { existsSync } from "node:fs"

import { chromium } from "playwright-core"

const candidates = [
  process.env.BLABBRR__CHROMIUM,
  chromium.executablePath(),
  "/usr/bin/chromium",
  "/usr/bin/google-chrome",
].filter((candidate) => candidate !== undefined && candidate !== "")

export const baseUrl = process.env.BLABBRR__URL ?? "http://127.0.0.1:7478/"

export const owner = { username: process.env.BLABBRR__E2E_USER ?? "e2e", password: process.env.BLABBRR__E2E_PASSWORD ?? "correct horse battery" }

export const writeHeaders = { "Content-Type": "application/json", "X-Requested-With": "blabbrr-e2e" }

export const nickMenuLabels = ["Mention", "Message", "Search messages", "Whois", "Ignore"]

export const replyKey = direction => (process.platform === "darwin" ? "Meta" : "Control") + "+Arrow" + direction

export async function renderedFonts(page) {
  const session = await page.context().newCDPSession(page)
  await session.send("DOM.enable")
  await session.send("CSS.enable")
  const { root } = await session.send("DOM.getDocument")
  const family = async (selector) => {
    const { nodeId } = await session.send("DOM.querySelector", { nodeId: root.nodeId, selector })
    const { fonts } = await session.send("CSS.getPlatformFontsForNode", { nodeId })
    assert.ok(fonts.length, "No font rendered in " + selector)
    return fonts[0].familyName
  }
  return { family, close: () => session.detach() }
}

function lookTools() {
  const prefix = "blabbrr.appearance:"
  const home = () => {
    const key = Object.keys(localStorage).find((key) => key.startsWith(prefix + "resume:"))
    const { id, username } = JSON.parse(localStorage.getItem(key))
    const site = key.slice((prefix + "resume:").length)
    return prefix + (id === null ? `local:${site}#${username}` : `user:${site}#${id}`)
  }
  window.keptLook = () => JSON.parse(localStorage.getItem(home()))?.choices ?? {}
  window.wearLook = (change) => {
    const key = home()
    localStorage.setItem(key, JSON.stringify({ choices: { ...window.keptLook(), ...change }, held: {}, deferred: false }))
    window.dispatchEvent(new StorageEvent("storage", { key }))
  }
}

function seedLook({ site, username, id, choices }) {
  const prefix = "blabbrr.appearance:"
  if (localStorage.getItem(prefix + "resume:" + site) !== null) return
  localStorage.setItem(prefix + (id === null ? `local:${site}#${username}` : `user:${site}#${id}`), JSON.stringify({ choices, held: {}, deferred: false }))
  localStorage.setItem(prefix + "resume:" + site, JSON.stringify({ tag: "e2e", username, id, choices }))
}

export const plainLook = { theme: "meridian", mode: "dark" }

export const wear = (page, change) => page.evaluate((change) => window.wearLook(change), change)

export const kept = (page) => page.evaluate(() => window.keptLook())

export async function signIn(context, url = baseUrl) {
  const site = new URL(".", url)
  const setup = await context.request.get(new URL("api/auth/check-setup", site).href, { maxRedirects: 0 })
  if (!setup.ok()) {
    throw new Error(`asking whether to set up answered ${setup.status()}`)
  }
  const { setupRequired } = await setup.json()
  const route = setupRequired ? "api/auth/setup" : "api/auth/login"
  const answer = await context.request.post(new URL(route, site).href, { maxRedirects: 0, headers: writeHeaders, data: { ...owner, rememberMe: true } })
  if (!answer.ok()) {
    throw new Error(`${route} answered ${answer.status()} ${await answer.text()}; set BLABBRR__E2E_USER and BLABBRR__E2E_PASSWORD to this blabbrr's account`)
  }
  const { username, userId = null } = await answer.json()
  return { username, id: userId }
}

export async function openPage(viewport = { width: 1280, height: 800 }, options = {}, { url = baseUrl, ready = ".row[data-row]", prepare, look, account, signedIn = true, engine = chromium } = {}) {
  const executablePath = engine === chromium ? candidates.find((candidate) => existsSync(candidate)) : process.env.BLABBRR__WEBKIT ?? engine.executablePath()
  if (executablePath === undefined) {
    throw new Error("no Chromium found: set BLABBRR__CHROMIUM to a Chromium or Chrome binary")
  }
  const args = engine === chromium && options.serviceWorkers === "allow" ? ["--disable-features=NativeNotifications"] : []
  const browser = await engine.launch({ executablePath, args })
  const context = await browser.newContext({ viewport, colorScheme: "dark", serviceWorkers: "block", ...options })
  const holder = signedIn ? await signIn(context, url) : account
  await context.addInitScript(lookTools)
  if (look !== undefined) await context.addInitScript(seedLook, { site: new URL(".", url).href, ...holder, choices: look })
  if (prepare !== undefined) {
    await prepare(context)
  }
  const page = await context.newPage()
  const problems = []
  page.on("console", (message) => {
    if (message.type() === "error" || message.type() === "warning") {
      problems.push(`${message.type()}: ${message.text()}`)
    }
  })
  page.on("pageerror", (error) => problems.push(`pageerror: ${error.message}`))
  await page.goto(url)
  await page.waitForSelector(ready, { timeout: 15_000 })
  return { browser, context, page, problems }
}

export function demoNick(page, expected = null) {
  return page.evaluate(
    (expected) =>
      new Promise((resolve) => {
        const source = new EventSource("api/events")
        const timer = setTimeout(() => finish(null), expected ? 20_000 : 5_000)
        let id
        function finish(nick) {
          clearTimeout(timer)
          source.close()
          resolve(nick)
        }
        source.addEventListener("snapshot", (event) => {
          const network = JSON.parse(event.data).networks?.[0]
          id = network?.id
          if (!expected || network?.nick === expected) finish(network?.nick ?? null)
        })
        source.addEventListener("network", (event) => {
          const network = JSON.parse(event.data)
          if (network.id === id && network.nick === expected) finish(network.nick)
        })
      }),
    expected,
  )
}

export async function activeWorker(page) {
  await page.waitForFunction(() => navigator.serviceWorker.controller?.state === "activated", null, { timeout: 15_000 })
  return page.evaluate(async () => {
    const registration = await navigator.serviceWorker.ready
    return { scope: registration.scope, script: registration.active.scriptURL }
  })
}

export async function savePreference(page, key, value, interact) {
  const [saved] = await Promise.all([
    page.waitForResponse((response) => {
      const request = response.request()
      return request.method() === "PATCH" && response.url().endsWith("/api/preferences") && request.postDataJSON()[key] === value
    }),
    interact(),
  ])
  assert(saved.ok(), `Saving ${key} answered ${saved.status()}`)
  assert.equal((await saved.json())[key], value)
}

export async function withMessageActions(row, interact) {
  const page = row.page()
  const moved = row.and(page.locator(".row:not(:hover)"))
  await row.hover()
  await page.addLocatorHandler(moved, () => row.hover(), { noWaitAfter: true })
  try {
    return await interact(row)
  } finally {
    await page.removeLocatorHandler(moved)
  }
}

export async function waitForPanel(page, name) {
  await page.waitForFunction(
    (name) => document.querySelector(`[data-panel="${name}"]:focus-within`)?.getAnimations().length === 0,
    name,
    { timeout: 3_000 },
  )
}

export async function dismissPanel(page, name) {
  await waitForPanel(page, name)
  await page.keyboard.press("Escape")
  await page.locator(`[data-panel="${name}"]`).waitFor({ state: "detached", timeout: 3_000 })
}

export async function openSettings(page, section = null) {
  const panel = page.locator("[data-panel='settings']")
  if ((await panel.count()) === 0) {
    const gear = page.getByRole("button", { name: "Settings", exact: true })
    if (!(await gear.isVisible()) || (await gear.evaluate((button) => button.closest("[inert]") !== null))) {
      await page.click("[aria-label='Show networks and channels']")
      await page.waitForFunction(() => document.querySelector(".panes")?.dataset.shown !== "chat")
    }
    await gear.click()
    await panel.waitFor()
  }
  if (section !== null) {
    await panel.locator(`.settings-nav button[data-section='${section}']`).click()
    await panel.locator(`.settings-section[data-section='${section}']`).waitFor()
  }
  return panel
}

export async function readPixels(page, clip, mode) {
  const image = await page.screenshot({ clip, animations: "disabled", scale: "css" })
  return page.evaluate(async ({ encoded, mode }) => {
    const png = Uint8Array.from(atob(encoded), (value) => value.charCodeAt(0))
    const bitmap = await createImageBitmap(new Blob([png], { type: "image/png" }))
    const canvas = new OffscreenCanvas(bitmap.width, bitmap.height)
    const context = canvas.getContext("2d")
    context.drawImage(bitmap, 0, 0)
    if (mode === "all") return [...context.getImageData(0, 0, bitmap.width, bitmap.height).data]
    const horizontal = context.getImageData(0, Math.floor(bitmap.height / 2), bitmap.width, 1)
    const vertical = context.getImageData(Math.floor(bitmap.width / 2), 0, 1, bitmap.height)
    return [...horizontal.data, ...vertical.data]
  }, { encoded: image.toString("base64"), mode })
}

export function measureTranscriptRows(rows) {
  const probe = document.body.appendChild(document.createElement("span"))
  const lab = (color) => {
    probe.style.color = "oklab(from " + color + " l a b / alpha)"
    const [l, a, b, alpha = 1] = getComputedStyle(probe).color.slice(6, -1).split(/(?: \/ | )/).map(Number)
    return [l, a, b, alpha]
  }
  const samples = rows.map((row) => {
    const p = row.querySelector(".text")
    const origin = row.getBoundingClientRect()
    const box = (node) => {
      const { x, y, width, height } = node.getBoundingClientRect()
      return [x - origin.x, y - origin.y, width, height]
    }
    const sample = { id: Number(row.dataset.row.slice(1)), text: p.textContent, box: box(p), color: lab(getComputedStyle(p).color) }
    if (row.matches("[data-quote]")) {
      const body = row.querySelector(".body")
      const rule = getComputedStyle(body, "::before")
      const [x, y, , h] = box(body)
      const top = parseFloat(rule.top)
      sample.rule = [x, y + top, parseFloat(rule.width), h - top - parseFloat(rule.bottom)]
      sample.ruleColor = lab(rule.backgroundColor)
    }
    const links = p.querySelectorAll("a")
    if (links.length) sample.links = Array.from(links, a => a.href)
    if (p.querySelector(".irc")) {
      const root = document.documentElement
      const before = root.dataset.scheme
      for (const scheme of ["light", "dark"]) {
        root.dataset.scheme = scheme
        for (const motion of row.getAnimations({ subtree: true })) if (motion instanceof CSSTransition) motion.finish()
        sample[scheme] = Array.from(p.querySelectorAll(".irc"), (node) => {
          const parent = getComputedStyle(node)
          const style = getComputedStyle(node.querySelector(".nick-ref") ?? node)
          const link = node.closest("a")
          const decoration = link ? getComputedStyle(link) : parent
          return {
            text: node.textContent, color: lab(style.color), bg: lab(parent.backgroundColor),
            size: parseFloat(style.fontSize), weight: Number(style.fontWeight),
            mono: style.fontFamily.includes("monospace"), italic: style.fontStyle === "italic",
            underline: decoration.textDecorationLine.includes("underline") ? lab(decoration.textDecorationColor) : null,
            strike: parent.textDecorationLine.includes("line-through") ? lab(parent.textDecorationColor) : null,
          }
        })
      }
      root.dataset.scheme = before
    }
    return sample
  })
  probe.remove()
  return samples
}

export async function measureControls(controls) {
  return controls.evaluateAll((nodes) => {
    const probe = document.body.appendChild(document.createElement("span"))
    const lab = (color) => {
      probe.style.color = "oklab(from " + color + " l a b / alpha)"
      const [l, a, b, alpha = 1] = getComputedStyle(probe).color.slice(6, -1).split(/(?: \/ | )/).map(Number)
      return [l, a, b, alpha]
    }
    const result = nodes.map((node) => {
      for (const transition of node.getAnimations()) if (transition instanceof CSSTransition) transition.finish()
      const style = getComputedStyle(node)
      const sides = ["Top", "Right", "Bottom", "Left"].map((side) => Number.parseFloat(style["border" + side + "Width"]))
      const corners = ["TopLeft", "TopRight", "BottomRight", "BottomLeft"].map((corner) => Number.parseFloat(style["border" + corner + "Radius"]))
      return {
        height: node.getBoundingClientRect().height,
        corners, sides, border: sides.some(Boolean) ? lab(style.borderTopColor) : null,
        fill: lab(style.backgroundColor), ink: lab(style.color),
        weight: Number(style.fontWeight), size: Number.parseFloat(style.fontSize), line: Number.parseFloat(style.lineHeight),
      }
    })
    probe.remove()
    return result
  })
}
