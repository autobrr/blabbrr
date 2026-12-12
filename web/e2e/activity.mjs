import assert from "node:assert/strict"
import { spawn } from "node:child_process"
import { once } from "node:events"
import { createServer } from "node:http"
import { fileURLToPath } from "node:url"

import { textSizes } from "../src/core/presentation/layout.ts"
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
const rooms = {
  ...snapshot, head: 103,
  buffers: ["maple", "spruce"].map((name, i) => ({
    ...snapshot.buffers[0], id: i + 3, name, newest: i ? 103 : 0, readUpTo: i ? 103 : 0, unread: 0,
  })),
}

function failingHistory() {
  const held = []
  let released = 0
  const answered = new Set()
  return (req, res) => {
    if (req.url === "/advance") {
      released++
      for (const fail of held.splice(0)) fail()
      res.writeHead(204)
      res.end()
      return
    }
    const { pathname, searchParams } = new URL(req.url, "http://127.0.0.1")
    const empty = pathname.includes("/3/")
    const side = empty ? "initial" : searchParams.has("before") ? "older" : searchParams.has("after") ? "newer" : null
    if (side !== null && !answered.has(side)) {
      answered.add(side)
      const fail = () => {
        res.writeHead(503)
        res.end('{"error":"Unavailable"}')
      }
      if (released < (empty ? 1 : 2)) held.push(fail)
      else fail()
      return
    }
    const ids = empty ? [] : [side === "older" ? 101 : side === "newer" ? 103 : 102]
    const lines = ids.map((id) => ({ ...messages[0], id, buffer: 4, text: "Line " + id, ts: today + id }))
    res.end(JSON.stringify({ head: rooms.head, messages: lines, hasOlder: side === null, hasNewer: side === null }))
  }
}

let failure
const server = createServer((req, res) => {
  const path = req.url.split("?")[0]
  if (path === "/api/events") {
    res.writeHead(200, { "Content-Type": "text/event-stream" })
    res.write("event: snapshot\ndata: " + JSON.stringify(failure ? rooms : snapshot) + "\n\n")
    return
  }
  res.setHeader("Content-Type", "application/json")
  if (failure && (path === "/advance" || path.endsWith("/messages"))) return failure(req, res)
  switch (path) {
    case "/api/auth/me": return res.end(JSON.stringify({ username: "fox" }))
    case "/api/buffers/3/messages": return res.end(JSON.stringify({ head, messages, hasOlder: false, hasNewer: false }))
    case "/api/buffers/4/read": return res.end(JSON.stringify({ buffer: 4, readUpTo: 103, unread: 0, mentions: 0 }))
    case "/api/buffers/3/read": return res.end(JSON.stringify({ buffer: 3, readUpTo: head, unread: 0, mentions: 0 }))
    case "/api/mention-words": return res.end('{"words":[]}')
    default: res.writeHead(404); res.end("{}")
  }
})

function openHistory(url, ready) {
  return openPage(undefined, { reducedMotion: "reduce" }, {
    url, signedIn: false, ready,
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
}

async function measure(url) {
  const { browser, page } = await openHistory(url, ".pill-top")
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

async function retries(url) {
  const { browser, page } = await openHistory(url, ".skeleton")
  try {
    const capture = async (sizes = ["default"]) => {
      const views = []
      for (const width of [390, 1280]) {
        await page.setViewportSize({ width, height: 800 })
        await page.locator(width === 1280 ? ".app[data-wide]" : ".panes").waitFor()
        await page.evaluate(() => document.fonts.ready)
        for (const size of sizes) {
          await page.evaluate((value) => { document.documentElement.dataset.text = value }, size)
          views.push(await page.locator(".timeline").evaluate((root, size) => {
            const area = root.getBoundingClientRect()
            const box = (node) => {
              const { x, y, width, height } = node.getBoundingClientRect()
              return [x - area.x, y - area.bottom, width, height]
            }
            const boxes = {}
            const labels = {}
            for (const [i, line] of root.querySelectorAll(".skeleton span").entries()) boxes["placeholder-" + i] = box(line)
            const empty = root.querySelector(".timeline-empty")
            if (empty) {
              boxes["history-before"] = box(empty)
              labels["history-empty"] = empty.textContent
            }
            for (const edge of root.querySelectorAll(".edge")) {
              const side = edge.previousElementSibling ? "after" : "before"
              boxes["history-" + side] = box(edge)
              labels["history-" + side + "-text"] = edge.querySelector("span").textContent
              const button = edge.querySelector("button")
              if (button) labels["retry-" + side] = button.textContent
            }
            return { width: innerWidth, size, boxes, labels }
          }, textSizes.indexOf(size)))
        }
      }
      return views
    }
    const advance = async () => assert.equal((await fetch(url + "/advance", { method: "POST" })).status, 204)
    const loading = await capture()
    assert.equal(Object.keys(loading[0].boxes).length, 10)
    await advance()
    const retry = page.locator(".edge[role=alert] button")
    await retry.waitFor()
    const failed = await capture()
    await retry.press("Enter")
    await page.locator(".timeline-empty").waitFor()
    const empty = await capture()
    await page.locator(".room", { hasText: "spruce" }).first().click()
    await page.locator(".edge[data-tone=busy]").nth(1).waitFor()
    const paging = await capture()
    await advance()
    await retry.nth(1).waitFor()
    const errors = await capture()
    await retry.last().click()
    await page.locator(".edge[data-tone=quiet]").waitFor()
    await page.locator(".edge").nth(1).waitFor({ state: "detached" })
    assert.deepEqual(await page.locator(".row .body").allTextContents(), ["Line 101", "Line 102", "Line 103"])
    const ready = await capture(textSizes)
    return { loading, failed, empty, paging, errors, ready }
  } finally {
    await browser.close()
  }
}

async function run(test, read) {
  const port = server.address().port
  const layout = await read("http://127.0.0.1:" + port)
  if (failure) failure = failingHistory()
  const child = spawn("cargo", ["test", "--config", "native/runner.toml", "--locked", "--manifest-path", "native/Cargo.toml",
    "-p", "blabbrr-desktop", "tests::" + test, "--", "--exact", "--ignored"], {
    stdio: "inherit",
    env: { ...process.env, BLABBRR_DEMO_PORT: String(port), BLABBRR_DEMO_PASSWORD: "", BLABBRR_ACTIVITY: JSON.stringify(layout) },
  })
  const [status] = await once(child, "exit")
  assert.equal(status, 0, test)
}

server.listen(0, "127.0.0.1")
await once(server, "listening")
try {
  await run("activity_with_history", measure)
  failure = failingHistory()
  await run("history_retries", retries)
} finally {
  server.close()
  server.closeAllConnections()
}
