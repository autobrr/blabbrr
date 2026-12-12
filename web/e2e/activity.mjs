import assert from "node:assert/strict"
import { spawn } from "node:child_process"
import { once } from "node:events"
import { createServer } from "node:http"
import { fileURLToPath } from "node:url"

import { openPage } from "./browser.mjs"

const today = new Date().setHours(12, 0, 0, 0)
const messages = Array.from({ length: 84 }, (_, i) => ({
  id: i + 1, buffer: 3, nick: "maple", kind: "message", text: "Line " + (i + 1),
  ts: today + i * 1000 - (i < 2 ? 86400000 : 0),
}))
Object.assign(messages[2], { kind: "join", text: "" })
Object.assign(messages[3], { kind: "part", nick: "elm", text: "lunch" })
Object.assign(messages[4], { kind: "topic", text: "Coffee break" })
Object.assign(messages[5], { kind: "join", nick: "oak", text: "" })
const head = messages.length
const snapshot = {
  head, networks: [{ id: 1, name: "North", nick: "fox", phase: "ready", revision: 1 }],
  buffers: [{ id: 3, network: 1, kind: "query", name: "maple", readUpTo: 2, newest: head, unread: head - 2, mentions: 0 }],
}
const server = createServer((req, res) => {
  const path = req.url.split("?")[0]
  if (path === "/api/events") {
    res.writeHead(200, { "Content-Type": "text/event-stream" })
    res.write("event: snapshot\ndata: " + JSON.stringify(snapshot) + "\n\n")
    return
  }
  res.setHeader("Content-Type", "application/json")
  switch (path) {
    case "/api/auth/me": return res.end(JSON.stringify({ username: "fox" }))
    case "/api/buffers/3/messages": return res.end(JSON.stringify({ head, messages, hasOlder: false, hasNewer: false }))
    case "/api/buffers/3/read": return res.end(JSON.stringify({ buffer: 3, readUpTo: head, unread: 0, mentions: 0 }))
    case "/api/mention-words": return res.end('{"words":[]}')
    default: res.writeHead(404); res.end("{}")
  }
})

async function measure(url) {
  const { browser, page } = await openPage(undefined, { reducedMotion: "reduce" }, {
    url, signedIn: false, ready: ".pill-top",
    prepare: async (context) => {
      await context.route("**/*", (route) => {
        const request = new URL(route.request().url())
        if (request.origin !== url) return route.abort()
        if (request.pathname.startsWith("/api/")) return route.continue()
        const asset = request.pathname === "/" ? "/index.html" : request.pathname
        return route.fulfill({ path: fileURLToPath(new URL("../dist" + asset, import.meta.url)) })
      })
      await context.addInitScript(() => localStorage.setItem("snug.theme", JSON.stringify({ theme: "meridian", mode: "dark", variations: {} })))
    },
  })
  try {
    await page.evaluate(() => document.fonts.ready)
    const top = page.locator(".pill-top")
    const bottom = page.locator(".pill-bottom")
    const pill = (node) => node.evaluate((button) => {
      const rect = button.getBoundingClientRect()
      const area = button.closest(".timeline").getBoundingClientRect()
      return { label: button.textContent, right: area.right - rect.right, edge: button.matches(".pill-top") ? rect.top - area.top : area.bottom - rect.bottom, height: rect.height }
    })
    const unread = await pill(top)
    const marker = await page.locator(".unread-break").evaluate((node) => {
      const rect = node.getBoundingClientRect()
      const text = node.querySelector("span")
      return { text: text.textContent, height: rect.height, right: rect.right - text.getBoundingClientRect().right, gap: rect.top - node.previousElementSibling.getBoundingClientRect().bottom }
    })
    await top.click()
    await top.waitFor({ state: "hidden" })
    await bottom.waitFor()
    const latest = await pill(bottom)
    const views = []
    const summary = page.locator(".status-fold summary")
    for (const width of [1280, 390]) {
      await page.setViewportSize({ width, height: 800 })
      await page.locator(width === 1280 ? ".app[data-wide]" : ".panes").waitFor()
      await summary.focus()
      await summary.press("Enter")
      await page.locator("details[open] li").first().waitFor()
      views.push(await page.locator(".timeline").evaluate((root) => {
        const origin = root.querySelector(".day-break").getBoundingClientRect()
        const left = root.getBoundingClientRect().left
        const row = (node) => {
          const rect = node.getBoundingClientRect()
          const style = getComputedStyle(node)
          return { box: [rect.left - left, rect.top - origin.top, rect.width, rect.height], text: node.textContent, size: parseFloat(style.fontSize), weight: Number(style.fontWeight), visibility: style.visibility, display: style.display }
        }
        return { width: innerWidth, day: row(root.querySelector(".day-break span")),
          summary: row(root.querySelector("summary")), lines: Array.from(root.querySelectorAll("details li"), row),
          event: row(root.querySelector("[data-kind=topic] .body")), time: row(root.querySelector("[data-kind=topic] time")), single: row(root.querySelector('[data-row="s6"] .body')) }
      }))
      await summary.press("Space")
      await page.locator("details[open]").waitFor({ state: "detached" })
    }
    await bottom.click()
    await bottom.waitFor({ state: "hidden" })
    assert.equal(await top.count(), 0)
    return { unread, marker, latest, views }
  } finally {
    await browser.close()
  }
}

server.listen(0, "127.0.0.1")
await once(server, "listening")
try {
  const port = server.address().port
  const layout = await measure("http://127.0.0.1:" + port)
  const child = spawn("cargo", ["test", "--config", "native/runner.toml", "--locked", "--manifest-path", "native/Cargo.toml",
    "-p", "blabbrr-desktop", "tests::activity_with_history", "--", "--exact", "--ignored"], {
    stdio: "inherit",
    env: { ...process.env, BLABBRR_DEMO_PORT: String(port), BLABBRR_DEMO_PASSWORD: "", BLABBRR_ACTIVITY: JSON.stringify(layout) },
  })
  const [status] = await once(child, "exit")
  process.exitCode = status ?? 1
} finally {
  server.close()
  server.closeAllConnections()
}
