import assert from "node:assert/strict"
import { once } from "node:events"
import { readFileSync, statSync } from "node:fs"
import { createServer } from "node:http"
import { fileURLToPath } from "node:url"

import { checkNative } from "../../native/fixtures.mjs"
import { catalog } from "../src/core/presentation/catalog.gen.ts"
import { controlsFor } from "../src/core/presentation/controls.ts"
import { defaultPreferences } from "../src/protocol/wire.ts"
import { dateFormats } from "../src/core/presentation/day.ts"
import { layout, sections, textSizes } from "../src/core/presentation/layout.ts"
import { dismissPanel, kept, measureControls, measureTranscriptRows, nickMenuLabels, openPage, openSettings, readPixels, renderedFonts, replyKey, savePreference, wear, withMessageActions } from "./browser.mjs"
import { identityServer, previousAppearance } from "./appearance-offer.mjs"
import { appearanceScopes, editingServer, sharedAppearance, sharingServer } from "./appearance-sharing.mjs"
import { fontLines, measureChatFonts } from "./chat-fonts.mjs"
import calendar from "./calendar.json" with { type: "json" }
import pickerSteps from "./picker-keys.json" with { type: "json" }
import panelCases from "./panel-cases.json" with { type: "json" }
import { draggedRooms, draggedStream } from "./dragged-rooms.mjs"
import { measureNotice } from "./notices.mjs"
import { passwordServer, refusedPasswords } from "./passwords.mjs"
import { measureGifs } from "./preview-cards.mjs"

const today = new Date().setHours(12, 0, 0, 0)
const midnight = new Date(2024, 0, 1).getTime()
const messages = Array.from({ length: 84 }, (_, i) => ({
  id: i + 1, buffer: 3, nick: "maple", kind: "message", text: "Line " + (i + 1),
  ts: i < 8 ? midnight + (i - 2) * 1000 : today + i * 1000,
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

const choices = {
  ...snapshot,
  preferences: { revision: 1, neverPreview: ["example.org"] },
  buffers: [
    { ...snapshot.buffers[0], previews: "on" },
    { ...rooms.buffers[1], previews: "off" },
    { ...rooms.buffers[1], id: 5, name: "elm", previews: "on", closed: true },
    { ...rooms.buffers[1], id: 6, name: "North", kind: "server", previews: "on" },
  ],
}

const resets = []
function checkResets() {
  assert.deepEqual(resets.splice(0).sort(), ["/api/buffers/3/previews", "/api/buffers/4/previews", "/api/preferences"])
}

async function saveSetting(req, res, path) {
  let body = ""
  for await (const part of req) body += part
  const change = JSON.parse(body)
  if (preferenceSession) {
    assert.equal(path, "/api/preferences")
    assert.equal(req.method, "PATCH")
    preferenceSession.saved.push(change)
    const previous = preferenceSession.prefs
    preferenceSession.prefs = { ...previous, ...change, revision: previous.revision + 1 }
    return res.end(JSON.stringify(preferenceSession.prefs))
  }
  if (path === "/api/preferences" && change.statusMessages) {
    assert.equal(req.method, "PATCH")
    if (change.statusMessages === "each") {
      res.writeHead(503)
      return res.end('{"error":"Unavailable"}')
    }
    assert.equal(change.statusMessages, "hidden")
    return res.end(JSON.stringify({ revision: 2, statusMessages: "hidden" }))
  }
  resets.push(path)
  if (path === "/api/preferences") {
    assert.equal(req.method, "PATCH")
    assert.deepEqual(change, { neverPreview: [] })
    res.end(JSON.stringify({ revision: 2, neverPreview: [] }))
  } else {
    assert.equal(req.method, "PUT")
    assert.deepEqual(change, { previews: "" })
    const buffer = choices.buffers.find(({ id }) => path === `/api/buffers/${id}/previews`)
    assert(buffer)
    res.end(JSON.stringify({ ...buffer, previews: undefined }))
  }
}

function replyHistory(fail = false) {
  const lines = Array.from({ length: rooms.head }, (_, i) => ({
    ...messages[0], id: i + 1, ts: today + i, text: "Line " + (i + 1),
  }))
  lines[3].reply = { to: 3, nick: "maple", snippet: "Line 3", certainty: "explicit" }
  if (fail) {
    for (const line of lines.slice(0, 15)) line.ts -= 86400000
    lines[17].nick = "elm"
    for (const id of [22, 24, 26]) {
      lines[id - 1].reply = { to: id - 6, nick: lines[id - 7].nick, snippet: "Line " + (id - 6), certainty: "explicit" }
    }
  }
  let release
  const ready = new Promise((resolve) => { release = resolve })
  return async (req, res) => {
    if (req.url === "/advance") {
      release()
      res.writeHead(204)
      res.end()
      return
    }
    const older = new URL(req.url, "http://127.0.0.1").searchParams.has("before")
    if (older) {
      server.emit("paging")
      await ready
      if (fail) {
        fail = false
        res.writeHead(503)
        return res.end('{"error":"Unavailable"}')
      }
    }
    res.end(JSON.stringify({ head: rooms.head, messages: older ? lines.slice(0, 3) : lines.slice(3), hasOlder: !older, hasNewer: false }))
  }
}

function sparseHistory(channel, statusMessages, gap = 0, head = 9000) {
  const quietUntil = head % 100 ? head - head % 100 : head - 200
  const lines = Array.from({ length: head }, (_, i) => {
    const id = i + 1
    const activity = id > 200 && id <= quietUntil && (!gap || id % gap !== 0)
    return {
      id, buffer: 3, nick: id % 7 ? "maple" : "elm", ts: today + id * 1000,
      kind: activity ? "join" : "message", text: activity ? "" : "Line " + id,
    }
  })
  const stream = controlledStream([{
    ...channel, head, preferences: { revision: 1, statusMessages },
    buffers: [{ ...channel.buffers[0], newest: head, readUpTo: head, unread: 0 }],
  }])
  const pages = []
  let lastEnd = 0
  const respond = (path, res) => {
    if (path !== "/api/buffers/3/messages") return stream(path, res)
    const params = new URL(res.req.url, "http://127.0.0.1").searchParams
    const limit = Number(params.get("limit"))
    const end = Number(params.get("before") ?? head + 1) - 1
    const start = params.has("after") ? Number(params.get("after")) : Math.max(0, end - limit)
    const messages = lines.slice(start, Math.min(end, start + limit))
    pages.push(start)
    lastEnd = start + messages.length
    assert.ok(pages.length <= 160, "History kept requesting the same pages " + pages.join(","))
    res.setHeader("Content-Type", "application/json")
    res.end(JSON.stringify({ head, messages, hasOlder: start > 0, hasNewer: start + messages.length < head }))
    return true
  }
  respond.verify = () => {
    assert.ok(Math.min(...pages) < 200, "Did not reach chat before activity")
    assert.equal(lastEnd, head, "Did not return to live chat")
  }
  return respond
}

async function scrollSparseHistory(url, keys, head = 9000) {
  const { browser, page } = await openHistory(url, '[data-row="m' + head + '"]', "meridian", { viewport: { width: 1920, height: 990 } })
  try {
    const log = page.locator(".scroller")
    await log.focus()
    await page.mouse.move(820, 500)
    for (const older of [true, false]) {
      let reached = false
      for (let i = 0; i < 80 && !reached; i++) {
        if (keys) await page.keyboard.press(older ? "PageUp" : "PageDown")
        else await page.mouse.wheel(0, older ? -470 : 470)
        reached = await log.evaluate(async (box, { older, head }) => {
          await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)))
          const area = box.getBoundingClientRect()
          return [...box.querySelectorAll('[data-row^="m"]')].some(row => {
            const id = Number(row.dataset.row.slice(1))
            if (older ? id > 200 : id !== head) return false
            const rect = row.getBoundingClientRect()
            return rect.bottom > area.top && rect.top < area.bottom
          })
        }, { older, head })
      }
      assert.ok(reached, older ? "Could not scroll past activity" : "Could not scroll forward to the latest message")
    }
    await page.locator(".pill-bottom").waitFor({ state: "detached", timeout: 3000 })
    return { keys, head }
  } finally {
    await browser.close()
  }
}

function talkAfterJoins(channel) {
  const head = 1200
  const talk = id => id <= 30 || id > 455 || (id > 350 && id <= 354) || (id > 50 && id <= 350 && id % 50 >= 10 && id % 50 <= 45 && id % 5 === 0)
  const lines = Array.from({ length: head }, (_, i) => {
    const id = i + 1
    return { id, buffer: 3, nick: id % 7 ? "maple" : "elm", ts: today + id * 1000, kind: talk(id) ? "message" : "join", text: talk(id) ? "Line " + id : "" }
  })
  lines[head - 1].reply = { to: 5, nick: "elm", snippet: "Line 5", certainty: "explicit" }
  const stream = controlledStream([{
    ...channel, head, preferences: { revision: 1, statusMessages: "hidden" },
    buffers: [{ ...channel.buffers[0], newest: head, readUpTo: head, unread: 0 }],
  }])
  return (path, res) => {
    if (path !== "/api/buffers/3/messages") return stream(path, res)
    const params = new URL(res.req.url, "http://127.0.0.1").searchParams
    const limit = Number(params.get("limit"))
    const around = params.has("around") && Number(params.get("around"))
    const start = around ? Math.max(0, around - limit / 2) : params.has("after") ? Number(params.get("after")) : Math.max(0, Number(params.get("before") ?? head + 1) - 1 - limit)
    const end = around ? around + limit / 2 : params.has("before") ? Number(params.get("before")) - 1 : start + limit
    const messages = lines.slice(start, end)
    res.setHeader("Content-Type", "application/json")
    res.end(JSON.stringify({ head, messages, hasOlder: start > 0, hasNewer: start + messages.length < head }))
    return true
  }
}

async function readBeforeJoins(url) {
  const { browser, page } = await openHistory(url, '[data-row="m1200"]')
  try {
    await page.locator('[data-row="m1200"] .reply-context').click()
    await page.locator('[data-row="m456"]').waitFor({ state: "attached" })
    const shown = await page.locator(".scroller").evaluate(async box => {
      for (let i = 0; i < 10; i++) await new Promise(resolve => requestAnimationFrame(resolve))
      const area = box.getBoundingClientRect()
      const rect = box.querySelector('[data-row="m5"]')?.getBoundingClientRect()
      return !!rect && rect.top >= area.top && rect.bottom <= area.bottom
    })
    assert(shown, "The message being read left the screen while later messages loaded")
  } finally {
    await browser.close()
  }
}

function hiddenJoins(channel) {
  const ready = Promise.withResolvers()
  const joins = Array.from({ length: 100 }, (_, i) => ({ ...messages[2], id: i + 2 }))
  const stream = controlledStream([{
    ...channel, head: 101, preferences: { revision: 1, statusMessages: "hidden" },
    buffers: [{ ...channel.buffers[0], newest: 101, readUpTo: 101 }],
  }])
  return (path, res) => {
    if (path === "/advance") {
      ready.resolve()
      res.writeHead(204)
      res.end()
    } else if (path === "/api/buffers/3/messages") {
      const before = new URL(res.req.url, "http://127.0.0.1").searchParams.get("before")
      if (before !== null) assert.equal(before, "2")
      res.setHeader("Content-Type", "application/json")
      const page = { head: 101, messages: before ? [messages[0]] : joins, hasOlder: !before, hasNewer: false }
      void ready.promise.then(() => res.end(JSON.stringify(page)))
    } else return stream(path, res)
    return true
  }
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

function listing(features, stream) {
  const respond = (path, res) => {
    if (path !== "/api/version") return stream(path, res)
    res.end(JSON.stringify({ version: "dev", minimumClientVersion: "0.0.0", features }))
    return true
  }
  return Object.assign(respond, { verify: stream.verify })
}

function lockedOut(mode) {
  return (path, res) => {
    if (path === "/api/auth/me") res.writeHead(401).end('{"error":"Sign in again."}')
    else if (path === "/api/auth/check-setup") res.end(JSON.stringify({ setupRequired: false, mode, oidcAvailable: false, autoRedirect: false }))
    else return false
    return true
  }
}

async function closedGate(url, expected) {
  const { browser, page } = await openHistory(url, ".gate-card .setup-hint")
  try {
    const gate = page.locator(".gate-card")
    const hint = await gate.locator(".setup-hint").textContent()
    assert.equal(hint, expected)
    assert.equal(await gate.locator("input, button").count(), 0)
    return { hint }
  } finally {
    await browser.close()
  }
}

function providerSession() {
  let signedIn = true
  return (path, res) => {
    const policy = { mode: "oidc", oidc: true, oidcAvailable: false, autoRedirect: true }
    if (path === "/api/auth/logout") {
      signedIn = false
      res.writeHead(204)
      res.end()
    } else if (path === "/api/auth/me") {
      if (signedIn) res.end(JSON.stringify({ ...policy, username: "fox", method: "oidc" }))
      else res.writeHead(401).end('{"error":"Sign in again."}')
    } else if (path === "/api/auth/check-setup") {
      res.end(JSON.stringify({ ...policy, setupRequired: false, oidcAvailable: res.req.url.endsWith("?retry=true") }))
    } else return false
    return true
  }
}

async function providerAccount(url) {
  const { browser, page } = await openHistory(url, ".composer")
  try {
    const settings = await openSettings(page, "account")
    const method = await settings.locator(".settings-section[data-section='account'] .settings-hint").textContent()
    assert.match(method, /OpenID Connect/)
    assert.equal(await settings.locator(".account-form").count(), 0)
    await settings.getByRole("button", { name: "Sign out" }).click()
    const gate = page.locator(".gate-card")
    const status = await gate.getByRole("status").textContent()
    assert.match(status, /unavailable/)
    assert.equal(await gate.locator("input[name=password]").count(), 0)
    const retry = gate.getByRole("button", { name: "Try again" })
    const views = []
    for (const width of [1280, 640, 639, 390, 320]) {
      await page.setViewportSize({ width, height: 800 })
      const boxes = await retry.evaluate(button => {
        const { x, y, width, height } = button.getBoundingClientRect()
        return { "retry-provider": [x, y, width, height], password: null, login: null }
      })
      views.push({ width, boxes })
    }
    await retry.click()
    await gate.getByRole("button", { name: "Sign in with OpenID Connect" }).waitFor()
    assert.equal(await gate.locator("input[name=password]").count(), 0)
    return { method, status, views }
  } finally {
    await browser.close()
  }
}

function expiringSession() {
  let stream
  let locked = false
  let attempts = 0
  let username = "fox"
  return (path, res) => {
    if (path === "/advance") {
      locked = true
      stream.end()
      res.writeHead(204)
      res.end()
    } else if (path === "/api/events" && !locked) {
      stream = res
      res.writeHead(200, { "Content-Type": "text/event-stream" })
      res.write("event: snapshot\ndata: " + JSON.stringify(north) + "\n\n")
    } else if (path === "/api/auth/logout") {
      locked = true
      res.writeHead(204)
      res.end()
    } else if (path === "/api/auth/check-setup") {
      res.end(JSON.stringify({ setupRequired: false }))
    } else if (path === "/api/auth/login" && ++attempts > 1) {
      locked = false
      if (attempts === 3) username = "elm"
      res.end(JSON.stringify({ username }))
    } else if (path === "/api/auth/me" && !locked) {
      res.end(JSON.stringify({ username }))
    } else if (["/api/auth/login", "/api/auth/me", "/api/events"].includes(path)) {
      res.writeHead(401)
      res.end('{"error":"Sign in again."}')
    } else return false
    return true
  }
}

function interruptedSession() {
  const expire = expiringSession()
  let sent
  let advances = 0
  let retried = false
  return (path, res) => {
    if (path === "/advance" && ++advances === 2) {
      assert(sent)
      res.writeHead(204)
      res.end()
      return true
    }
    if (path !== "/api/buffers/4/messages" || res.req.method !== "POST") return expire(path, res)
    let body = ""
    res.req.on("data", chunk => { body += chunk })
    res.req.on("end", () => {
      const request = JSON.parse(body)
      assert(request.clientTag)
      if (request.text === "clear this send") {
        res.writeHead(400)
        res.end('{"error":"Not delivered"}')
        return
      }
      assert.equal(request.text, "try this later")
      sent ??= request
      assert.deepEqual(request, sent)
      if (advances === 0) {
        res.writeHead(503)
        res.end('{"error":"Temporarily unavailable"}')
      } else {
        assert.equal(advances, 2)
        assert(!retried)
        retried = true
        res.writeHead(400)
        res.end('{"error":"Retry declined"}')
      }
    })
    return true
  }
}

async function enterChat(page) {
  const keep = page.locator("[data-appearance-offer]").getByRole("button", { name: "Keep", exact: true })
  const field = page.locator(".composer textarea")
  await keep.or(field).waitFor()
  const asked = await keep.isVisible()
  if (asked) await keep.click()
  await field.waitFor()
  return asked
}

async function recoverPending(url) {
  const { browser, page } = await openHistory(url, '.row[data-row="m84"]')
  try {
    const field = page.locator(".composer textarea")
    const visit = name => page.locator(".room", { hasText: name }).first().click()
    const signIn = async () => {
      await page.getByLabel("Username").fill("fox")
      await page.getByLabel("Password", { exact: true }).fill("local fixture")
      await page.getByRole("button", { name: "Sign in" }).click()
    }
    await visit("spruce")
    await field.fill("try this later")
    await field.press("Enter")
    await page.locator('[data-pending="waiting"]').waitFor()
    await visit("maple")
    await advance(url)
    await signIn()
    await page.locator(".gate-card .form-error[data-shown]").waitFor()
    await signIn()
    assert(await enterChat(page), "An older server asks a returning user after a fresh sign-in")
    await page.locator('[data-row="m84"]').waitFor()
    assert.equal(await page.locator("[data-pending]").count(), 0)
    await visit("spruce")
    const row = page.locator('[data-pending="failed"]')
    await row.waitFor()
    const note = await row.locator(".pending-note span").textContent()
    assert.match(note, /session expired/i)
    assert.equal(await row.locator(".text").textContent(), "try this later")
    await advance(url)
    await row.getByRole("button", { name: "Try again" }).click()
    await row.getByText("Not sent: Retry declined").waitFor()
    await advance(url)
    await signIn()
    assert(!await enterChat(page))
    await visit("spruce")
    assert.equal(await page.locator("[data-pending]").count(), 0)
    await field.fill("clear this send")
    await field.press("Enter")
    await row.waitFor()
    const account = await openSettings(page, "account")
    await account.getByRole("button", { name: "Sign out", exact: true }).click()
    await signIn()
    assert(!await enterChat(page))
    await visit("spruce")
    assert.equal(await page.locator("[data-pending]").count(), 0)
    return { note }
  } finally {
    await browser.close()
  }
}

async function recoverDrafts(url) {
  const { browser, page } = await openHistory(url, '.row[data-row="m84"]')
  try {
    const field = page.locator(".composer textarea")
    const visit = name => page.locator(".room", { hasText: name }).first().click()
    const signIn = async ({ refusal = false, asked = false } = {}) => {
      await page.getByLabel("Username").fill("fox")
      await page.getByLabel("Password", { exact: true }).fill("local fixture")
      await page.getByRole("button", { name: "Sign in" }).click()
      if (refusal) await page.locator(".gate-card .form-error[data-shown]").waitFor()
      else assert.equal(await enterChat(page), asked)
    }
    await visit("spruce")
    await field.fill("parked in spruce")
    await visit("maple")
    await field.press(replyKey("Up"))
    await field.fill("unfinished reply")
    const quote = page.locator(".reply-bar-quote").getByText("Quote", { exact: true })
    await quote.click()
    await advance(url)
    await signIn({ refusal: true })
    await signIn({ asked: true })
    const draft = await field.inputValue()
    const target = await page.locator(".reply-bar-target span").innerText()
    assert.equal(await quote.getAttribute("aria-checked"), "true")
    assert.equal(draft, "unfinished reply")
    assert.equal(target, "Line 84")
    await visit("spruce")
    const parked = await field.inputValue()
    assert.equal(parked, "parked in spruce")
    await visit("maple")
    await advance(url)
    await signIn()
    assert.equal(await field.inputValue(), "")
    assert.equal(await page.locator(".reply-bar").count(), 0)
    await visit("spruce")
    assert.equal(await field.inputValue(), "")
    await field.fill("discard on sign out")
    const account = await openSettings(page, "account")
    await account.getByRole("button", { name: "Sign out", exact: true }).click()
    await signIn()
    await visit("spruce")
    assert.equal(await field.inputValue(), "")
    return { draft, target, parked }
  } finally {
    await browser.close()
  }
}

function controlledStream(steps) {
  let stream
  let frame = 0
  const emit = (event, value) => stream?.write("event: " + event + "\ndata: " + JSON.stringify(value) + "\n\n")
  const send = () => {
    const value = steps[frame]
    if (typeof value === "function") return value(emit)
    if (value) {
      const event = value.kind === "message" ? "message" : value.kind === "query" ? "buffer" : "snapshot"
      emit(event, value)
    }
  }
  const advance = () => {
    frame++
    assert(frame < steps.length)
    if (steps[frame] === null) {
      stream?.end()
      stream = undefined
    } else send()
  }
  const respond = (path, res) => {
    if (path === "/api/events") {
      stream = res
      res.writeHead(200, { "Content-Type": "text/event-stream" })
      res.flushHeaders()
      const heartbeat = setInterval(() => {
        if (stream === res && steps[frame]) emit("ping", { at: Date.now() })
      }, 15_000)
      res.once("close", () => clearInterval(heartbeat))
      send()
    } else if (path === "/advance") {
      advance()
      res.writeHead(204)
      res.end()
    } else return false
    return true
  }
  return Object.assign(respond, { advance, emit })
}

const north = {
  ...snapshot,
  buffers: [
    { ...snapshot.buffers[0], readUpTo: head, unread: 0 },
    { ...snapshot.buffers[0], id: 4, name: "spruce", mentionsExcluded: false },
  ],
}
const bothNetworks = {
  ...north,
  networks: [...north.networks, { ...north.networks[0], id: 2, name: "South" }],
  buffers: [...north.buffers,
    { ...snapshot.buffers[0], id: 5, network: 2, name: "cedar" },
    { ...snapshot.buffers[0], id: 6, network: 2, name: "elm", muted: true },
    { ...snapshot.buffers[0], id: 7, network: 2, name: "South", kind: "server", mentionsExcluded: true, readUpTo: 0, newest: 0, unread: 0 },
  ],
}

const ranked = ["owner", "admin", "op", "halfop", "voice", undefined].map((role, i) => ({
  nick: ["ash", "birch", "fir", "maple", "spruce", "pine"][i], role,
}))

async function mentionFocus(url) {
  const results = []
  const resized = []
  const name = 'button[title="Mention fir"]'
  for (const phone of [false, true]) {
    const options = { hasTouch: phone, isMobile: phone, reducedMotion: "no-preference" }
    const { browser, page } = await openHistory(url, ".composer textarea", "meridian", options)
    try {
      const input = page.locator(".composer textarea")
      const member = page.locator(name)
      for (const width of phone ? [390] : [1440, 1040, 720]) {
        await page.setViewportSize({ width, height: 800 })
        await page.locator(width >= 832 ? ".app[data-wide]" : '.panes[data-shown="chat"]').waitFor()
        const docked = width === 1440
        for (const menu of phone ? [false] : [false, true]) {
          if (!phone) await input.fill("hello 🦀   ")
          if (!docked) {
            const show = page.locator(".head-people")
            if (phone) await show.tap()
            else await show.click()
          }
          if (width < 832) await page.locator('.panes[data-shown="end"]').waitFor()
          if (menu) {
            await member.press("Shift+F10")
            await page.getByRole("menuitem", { name: "Mention", exact: true }).press("Enter")
          } else if (phone) await member.tap()
          else await member.click()
          if (width < 832) await page.locator('.panes[data-shown="chat"]').waitFor()
          if (width === 1040) await page.locator('[data-panel="members"]').waitFor({ state: "hidden" })
          if (phone) {
            assert.equal(await input.inputValue(), "fir: ")
            assert.ok(!await input.evaluate((node) => node === document.activeElement))
            continue
          }
          await input.and(page.locator(":focus")).waitFor({ timeout: 2500 })
          await page.keyboard.type("ok")
          const draft = await input.inputValue()
          assert.equal(draft, "hello 🦀 fir ok")
          results.push({ width, menu, draft })
        }
      }
      if (!phone) {
        for (const width of [1040, 720]) {
          await input.fill("a🦀bc")
          await input.press("ArrowLeft")
          if (width === 1040) await input.press("Shift+ArrowLeft")
          await page.setViewportSize({ width, height: 800 })
          await page.locator(width >= 832 ? ".app[data-wide]" : '.panes[data-shown="chat"]').waitFor()
          await input.and(page.locator(":focus")).waitFor({ timeout: 2500 })
          await page.keyboard.insertText("X")
          const draft = await input.inputValue()
          assert.equal(draft, width === 1040 ? "a🦀Xc" : "a🦀bXc")
          resized.push({ width, draft })
        }
      }
    } finally {
      await browser.close()
    }
  }
  return { results, resized }
}

async function roleMarks(url) {
  const { browser, page } = await openHistory(url, '.people-dock .member[title="Mention pine"]')
  try {
    await page.locator('.row[data-row="m84"]').waitFor()
    await page.evaluate(() => document.fonts.ready)
    const views = []
    for (const [width, scheme] of [[1440, "dark"], [1440, "light"], [1140, "dark"], [1140, "light"]]) {
      await page.setViewportSize({ width, height: 1100 })
      const { rows, join, notice } = await page.evaluate(({ members, scheme }) => {
        document.documentElement.dataset.scheme = scheme
        const probe = document.body.appendChild(document.createElement("span"))
        const ink = (el) => {
          probe.style.color = "oklab(from " + getComputedStyle(el).color + " l a b / alpha)"
          const [l, a, b, alpha = 1] = getComputedStyle(probe).color.slice(6, -1).split(/(?: \/ | )/).map(Number)
          return [l, a, b, alpha]
        }
        const mark = (node) => {
          const role = node.querySelector(".role")
          return role ? {
            symbol: role.querySelector("[aria-hidden]").textContent,
            title: role.title, ink: ink(role), weight: Number(getComputedStyle(role).fontWeight),
          } : null
        }
        const relayMark = (name, via) => {
          const mark = name.querySelector(".via-mark")
          if (getComputedStyle(mark).display === "none") return null
          const icon = mark.querySelector("svg").getBoundingClientRect()
          const text = document.createRange()
          text.selectNode(via.previousSibling)
          return {
            title: mark.title, size: icon.width, gap: text.getBoundingClientRect().left - icon.right,
            middle: icon.top + icon.height / 2 - name.closest(".row").getBoundingClientRect().top,
            hidden: via.getBoundingClientRect().width <= 1,
          }
        }
        const result = members.map(({ nick }, i) => {
          const id = 73 + i
          const name = document.querySelector(`[data-row="m${id}"] > .nick`)
          const action = document.querySelector(`[data-row="m${id + 6}"] .action-nick`)
          const member = document.querySelector(`.people-dock .member[title="Mention ${nick}"]`)
          const via = name.querySelector(".via")
          const relay = via && { text: via.textContent, gap: parseFloat(getComputedStyle(via).marginInlineStart), ink: ink(via), mark: relayMark(name, via) }
          const offset = (node) => {
            const row = node.closest(".row")
            return row.querySelector(".body").getBoundingClientRect().top - row.getBoundingClientRect().top
          }
          const text = action.closest(".text")
          const message = name.closest(".row").querySelector(".text")
          const style = getComputedStyle(action)
          return {
            id, nick, relay, author: mark(name), action: mark(action), member: mark(member),
            name: ink(name), inline: ink(action), message: ink(message), body: ink(text),
            weight: style.fontWeight, nameStyle: style.fontStyle, bodyStyle: getComputedStyle(text).fontStyle,
            visible: text.textContent.slice(action.querySelector(".role")?.textContent.length ?? 0),
            separate: getComputedStyle(action.closest(".row").querySelector(".nick")).visibility,
            messageTop: offset(name), actionTop: offset(action),
          }
        })
        const join = ink(document.querySelector('[data-row="s72"] .body'))
        const notice = ink(document.querySelector('[data-row="m71"] .text'))
        probe.remove()
        return { rows: result, join, notice }
      }, { members: ranked, scheme })
      assert.deepEqual(rows.map((row) => row.author?.symbol), ["~", "&", "@", "%", "+", undefined])
      assert.deepEqual(rows.map((row) => row.author?.title), ["Owner", "Admin", "Operator", "Half-operator", "Voiced", undefined])
      const relayed = rows.filter((row) => row.relay)
      assert.equal(relayed.length, 1)
      assert.equal(relayed[0].relay.text, "via bot")
      assert.equal(relayed[0].relay.mark?.title, width === 1440 ? "via bot" : undefined)
      assert.equal(relayed[0].relay.mark?.hidden, width === 1440 ? true : undefined)
      for (const row of rows) {
        assert.deepEqual(row.author, row.action)
        assert.deepEqual(row.author, row.member)
        assert.equal(row.separate, "hidden")
        assert.equal(row.visible, row.nick + " Line " + (row.id + 6))
        assert.equal(row.weight, "700")
        assert.equal(row.nameStyle, "normal")
        assert.equal(row.bodyStyle, "italic")
        assert.deepEqual(row.inline, row.name)
        assert.deepEqual(row.body, row.message)
        assert.notDeepEqual(row.body, join)
        assert.notDeepEqual(row.body, notice)
      }
      views.push({ width, scheme, rows, join, notice })
    }
    return views
  } finally {
    await browser.close()
  }
}

function delayedCommands() {
  let next = Promise.withResolvers()
  return async (req, res) => {
    if (req.url === "/advance") {
      const finish = await next.promise
      next = Promise.withResolvers()
      finish()
      res.writeHead(204)
      res.end()
      return
    }
    let body = ""
    for await (const chunk of req) body += chunk
    const { text } = JSON.parse(body)
    next.resolve(() => {
      res.setHeader("Content-Type", "application/json")
      if (text === "/join #locked") {
        res.writeHead(400)
        res.end('{"error":"Channel locked"}')
      } else {
        res.end('{"messages":[],"partial":false}')
      }
    })
  }
}

async function draftCommands(url) {
  const { browser, page } = await openHistory(url, '.sidebar .room[aria-current="page"]')
  try {
    const field = page.locator(".composer textarea")
    const send = page.locator(".composer .send")
    const error = page.locator(".composer-refusal")
    const to = async (name) => {
      await page.locator(".room", { hasText: name }).first().click()
      await page.locator(`textarea[aria-label="Message ${name}"]`).waitFor()
    }
    const start = async (text) => {
      await field.fill(text)
      await field.press("Enter")
      await page.locator(".composer .send:disabled").waitFor()
    }
    await start("/join #coffee")
    await to("spruce")
    await field.fill("another conversation")
    assert.ok(await send.isEnabled())
    await to("maple")
    assert.ok(await send.isDisabled(), "the command still owns the send button on return")
    await field.fill("next message")
    await advance(url)
    await page.locator(".composer .send:enabled, .composer textarea:placeholder-shown").first().waitFor()
    const draft = await field.inputValue()
    assert.equal(draft, "next message")
    await start("/join #coffee")
    await withMessageActions(page.locator('.row[data-row="m84"]'), row => row.getByRole("button", { name: /^Reply to/ }).click())
    await page.locator(".reply-bar").waitFor()
    await advance(url)
    await page.locator(".composer .send:enabled, .composer textarea:placeholder-shown").first().waitFor()
    assert.ok(await page.locator(".reply-bar").isVisible())
    const reply = await page.locator(".reply-bar-target span").innerText()
    assert.equal(reply, "Line 84")
    await field.press("Escape")
    await field.fill("/join #locked")
    await send.click()
    assert.ok(await field.evaluate((node) => node.matches(":focus")), "Send must return to the draft before the response")
    await advance(url)
    const refusal = await error.innerText()
    assert.equal(refusal, "Channel locked")
    await to("spruce")
    assert.equal(await field.inputValue(), "another conversation")
    assert.ok(await error.isHidden())
    await to("maple")
    assert.ok(await error.isVisible())
    assert.equal(await error.innerText(), refusal)
    await field.fill("new draft")
    assert.ok(await error.isHidden())
    return { draft, reply, refusal }
  } finally {
    await browser.close()
  }
}

const previewLink = "HtTpS://example.invalid:8443/Path"

async function setupLink(url) {
  const { browser, page } = await openHistory(url, ".room")
  try {
    await page.getByRole("button", { name: "Add a network", exact: true }).click()
    const field = page.getByPlaceholder("Find your tracker")
    await field.press("Meta+ArrowDown")
    await page.locator("[cmdk-item]").first().click()
    const help = page.locator('[data-panel="setup"] small a')
    const result = await help.evaluate(node => ({ text: node.parentElement.textContent, link: node.href }))
    assert.equal(result.link, new URL(previewLink).href)
    assert.equal(result.text, "Find it on example.invalid:8443.")
    return result
  } finally {
    await browser.close()
  }
}

async function measureUnderline(page, locator, box) {
  const { x, width } = await locator.evaluate(node => {
    const range = document.createRange()
    range.selectNodeContents(node)
    const rect = range.getBoundingClientRect()
    return { x: Math.ceil(rect.left), width: Math.floor(rect.right) - Math.ceil(rect.left) }
  })
  const clip = { x, y: Math.round(box.y), width, height: Math.round(box.height) + 4 }
  const painted = await readPixels(page, clip, "all")
  await locator.evaluate(node => { node.style.textDecorationLine = "none" })
  const plain = await readPixels(page, clip, "all")
  await locator.evaluate(node => { node.style.removeProperty("text-decoration-line") })
  const rows = Array.from({ length: clip.height }, (_, y) => y).filter(y => {
    let changed = 0
    for (let x = 0; x < width; x++) {
      const start = 4 * (y * width + x)
      if (painted.slice(start, start + 4).some((value, i) => value !== plain[start + i])) changed++
    }
    return changed > width / 4
  })
  return { thickness: rows.length, offset: rows.length ? rows[0] - Math.round(box.height) / 2 : null }
}

const channelMessages = [
  "Join #COFFEE or see " + previewLink + "#section.",
  "Try #support for help. Is #locked invite only?",
  "You need an invitation for that one.",
].map((text, i) => ({ ...messages[81 + i], text }))

function channelStream() {
  const room = (id, name, network = 1) => ({ ...north.buffers[0], kind: "channel", id, name, network })
  const stream = controlledStream([{
    ...bothNetworks, preferences: { revision: 1, linkPreviews: true },
    buffers: [room(3, "#chat"), room(4, "#coffee"), room(5, "#coffee", 2), room(6, "#support", 2)],
  }])
  const commands = []
  const receive = (path, res) => {
    if (path === "/api/buffers/3/preview") {
      const link = new URL(res.req.url, "http://fixture").searchParams.get("link")
      assert.equal(link, previewLink + "#section")
      res.end(JSON.stringify({ link, site: "example.invalid", kind: "page", title: "Coffee guide" }))
    } else if (path.endsWith("/messages") && res.req.method === "POST") {
      assert.equal(path, "/api/buffers/3/messages")
      let body = ""
      res.req.on("data", chunk => { body += chunk })
      res.req.on("end", () => {
        const { text, follow } = JSON.parse(body)
        assert.equal(follow, true)
        commands.push(text)
        if (text === "/join #locked") {
          res.writeHead(400)
          return res.end('{"error":"Invite only"}')
        }
        if (text === "/join #COFFEE") {
          return res.end(JSON.stringify({ messages: [], partial: false, opened: 4 }))
        }
        assert.equal(text, "/join #support")
        stream.emit("buffer", room(7, "#support"))
        res.end(JSON.stringify({ messages: [], partial: false, opened: 7 }))
      })
    } else if (path.endsWith("/members")) {
      res.end(JSON.stringify({ members: [{ nick: "maple" }], may: [] }))
    } else if (path.endsWith("/messages") && path !== "/api/buffers/3/messages") {
      const buffer = Number(path.split("/")[3])
      const text = "Welcome to room " + buffer
      res.end(JSON.stringify({ head, messages: [{ ...messages[0], buffer, text }], hasOlder: false, hasNewer: false }))
    } else return stream(path, res)
    return true
  }
  return Object.assign(receive, { verify: () => assert.deepEqual(commands, ["/join #locked", "/join #COFFEE", "/join #support"]) })
}

async function channelLinks(url) {
  const { browser, page } = await openHistory(url, ".link-preview-card")
  try {
    const link = name => page.getByRole("link", { name, exact: true })
    const support = link("#support")
    const labels = await page.locator(".text a").allTextContents()
    assert.deepEqual(labels, ["#COFFEE", previewLink + "#section", "#support", "#locked"])
    const decoration = target => target.evaluate(node => getComputedStyle(node).textDecorationLine)
    assert.equal(await decoration(support), "none")
    assert.equal(await decoration(page.locator(".text a[href]")), "underline")
    const [rest] = await measureControls(support)
    await support.hover()
    const [hover] = await measureControls(support)
    assert(rest.fill[3] > 0 && hover.fill[3] > rest.fill[3])
    const field = page.locator(".composer textarea")
    await field.fill("still writing")
    await page.clock.install()
    await link("#locked").click()
    await link("#locked").evaluate(node => window.getSelection().selectAllChildren(node))
    await page.clock.fastForward(500)
    await link("#locked").dblclick()
    assert.equal(await page.evaluate(() => window.getSelection().toString()), "locked")
    const [start, end] = await support.evaluate(node => [1, 7].map(offset => {
      const range = document.createRange()
      range.setStart(node.firstChild, offset)
      range.collapse(true)
      const box = range.getBoundingClientRect()
      return [box.x, box.y + box.height / 2]
    }))
    await page.mouse.move(...start)
    await page.mouse.down()
    await page.mouse.move(...end, { steps: 6 })
    await page.mouse.up()
    await page.evaluate(() => {
      document.addEventListener("copy", event => {
        window.copied = event.defaultPrevented ? event.clipboardData.getData("text/plain") : window.getSelection().toString()
        event.preventDefault()
      }, { once: true })
    })
    await page.keyboard.press("ControlOrMeta+c")
    const copied = await page.evaluate(() => window.copied)
    assert.equal(copied, "suppor")
    await support.focus()
    await page.keyboard.press("Tab")
    assert(await link("#locked").evaluate(node => node.matches(":focus-visible")))
    await page.keyboard.press("Enter")
    await page.locator("[data-sonner-toast]", { hasText: "Invite only" }).waitFor()
    await link("#COFFEE").click()
    await page.getByText("Welcome to room 4").waitFor()
    await page.locator(".sidebar .room", { hasText: "#chat" }).click()
    await support.waitFor()
    assert.equal(await field.inputValue(), "still writing")
    await support.press("Enter")
    await page.getByText("Welcome to room 7").waitFor()
    return { labels, copied, rest, hover }
  } finally {
    await browser.close()
  }
}

const article = "https://trail.test/map"
const firstPhoto = "https://pic.test/fox.png"
const secondPhoto = "https://pic.test/mark.png"
const journal = "https://notes.test/walk"
const hidden = "https://quiet.test/news"
const previewList = [article, firstPhoto, journal, secondPhoto]
const sharedLinks = [article, firstPhoto, hidden, article, journal, secondPhoto, "https://later.test/extra"]

function messagePreviewStream(channel) {
  const preferences = { ...channel.preferences, neverPreview: ["quiet.test"] }
  const stream = controlledStream([{ ...channel, preferences }])
  let release
  const photos = new Map([[firstPhoto, { token: "bunny", width: 128, height: 128 }], [secondPhoto, { token: "icon-192", width: 192, height: 192 }]])
  return (path, res) => {
    if (path === "/api/buffers/3/preview") {
      const link = new URL(res.req.url, "http://fixture").searchParams.get("link")
      if (link === "https://empty.test/page") {
        res.writeHead(404)
        res.end('{"error":"Nothing to show"}')
        return true
      }
      assert([...previewList, hidden].includes(link), link)
      const picture = photos.get(link)
      const data = picture ? { kind: "image", picture } : {
        kind: "page", title: link === article ? "A map of the woodland trail" : "Notes from the walk",
        description: link === article ? "Take the path by the stream to reach the old mill." : "We found the first bluebells under the beech trees.",
      }
      const reply = () => res.end(JSON.stringify({ link, site: new URL(link).hostname, ...data }))
      if (link === article) release = reply
      else reply()
    } else if (path === "/advance") {
      release()
      res.writeHead(204)
      res.end()
    } else if (path === "/api/previews/bunny" || path === "/api/previews/icon-192") {
      res.setHeader("Content-Type", "image/png")
      res.end(readFileSync(new URL("../public/" + path.split("/").at(-1) + ".png", import.meta.url)))
    } else if (path === "/api/preferences") {
      let body = ""
      res.req.on("data", chunk => { body += chunk })
      res.req.on("end", () => {
        Object.assign(preferences, JSON.parse(body))
        preferences.revision++
        res.end(JSON.stringify(preferences))
      })
    } else return stream(path, res)
    return true
  }
}

async function messagePreviews(url) {
  const height = 980
  const { browser, page } = await openHistory(url, ".link-preview-card", "meridian", { viewport: { width: 1280, height } })
  try {
    const row = page.locator('[data-row="m84"]')
    const cards = row.locator(".link-preview-card")
    const check = async links => {
      await page.waitForFunction(count => document.querySelectorAll('[data-row="m84"] .link-preview-card').length === count, links.length)
      assert.deepEqual(await cards.evaluateAll(nodes => nodes.map(node => node.href)), links)
    }
    await check(previewList.slice(1))
    const previous = page.locator('[data-row="m83"] .link-preview-card')
    assert.deepEqual(await previous.evaluateAll(nodes => nodes.map(node => node.href)), [journal])
    const log = page.locator(".scroller")
    await log.evaluate(node => {
      node.addEventListener("scroll", () => { node.dataset.scrolled = "true" }, { once: true })
      node.scrollTop = -240
    })
    await page.locator(".scroller[data-scrolled]").waitFor()
    const anchor = page.locator('[data-row="m70"]')
    const before = await anchor.evaluate(node => node.getBoundingClientRect().top)
    await page.request.post(url + "/advance")
    await check(previewList)
    await page.waitForFunction(top => Math.abs(document.querySelector('[data-row="m70"]').getBoundingClientRect().top - top) < 1, before)
    await log.evaluate(node => { node.scrollTop = 0 })
    await row.locator("img").evaluateAll(images => Promise.all([document.fonts.ready, ...images.map(image => image.decode())]))
    const views = []
    for (const width of [1280, 320]) {
      await page.setViewportSize({ width, height })
      await page.locator(width === 1280 ? ".app[data-wide]" : ".panes").waitFor()
      const boxes = await cards.evaluateAll(nodes => {
        const { x, bottom } = nodes[0].closest(".body").querySelector(".text").getBoundingClientRect()
        return nodes.map(node => {
          const rect = node.getBoundingClientRect()
          return [rect.x - x, rect.y - bottom, rect.width, rect.height]
        })
      })
      views.push({ width, boxes })
    }
    await cards.first().focus()
    const actions = []
    for (const [i, link] of previewList.entries()) {
      if (i) await page.keyboard.press("Tab")
      assert(await cards.nth(i).evaluate(node => node === document.activeElement))
      await page.keyboard.press("Tab")
      const button = row.locator(".link-preview-menu").nth(i)
      assert(await button.evaluate(node => node === document.activeElement))
      await page.keyboard.press("Enter")
      const menu = page.getByRole("menu")
      await menu.waitFor()
      const label = await menu.getByRole("menuitem").first().textContent()
      assert(label.includes(new URL(link).hostname))
      actions.push(label)
      await page.keyboard.press("Escape")
      await menu.waitFor({ state: "detached" })
      await button.and(page.locator(":focus")).waitFor()
    }
    const viewers = []
    for (const index of [1, 3]) {
      const card = cards.nth(index)
      await card.press("Enter")
      const viewer = page.getByRole("dialog", { name: /from pic\.test$/ })
      await viewer.waitFor()
      const picture = viewer.locator(".image-viewer-picture")
      await picture.evaluate(node => node.decode())
      assert.equal(await picture.getAttribute("src"), await card.locator("img").getAttribute("src"))
      viewers.push(await viewer.getAttribute("aria-label"))
      await page.keyboard.press("Escape")
      await viewer.waitFor({ state: "detached" })
      await card.and(page.locator(":focus")).waitFor()
    }
    await row.locator(".link-preview-menu").nth(2).press("Enter")
    await page.getByRole("menuitem", { name: actions[2] }).click()
    await check([article, firstPhoto, secondPhoto])
    await page.getByRole("button", { name: "Undo", exact: true }).click()
    await check(previewList)
    return { views, links: previewList, actions, viewers }
  } finally {
    await browser.close()
  }
}

const gifLinks = ["https://sky.test/circle.gif", "https://sky.test/circle.webp", "https://sky.test/circle.apng", firstPhoto, "https://journal.test/sky"]
const wideGif = "https://gallery.test/circle"

function gifStream(channel) {
  const preferences = { ...defaultPreferences, revision: 1, linkPreviews: false }
  const stream = controlledStream([{ ...channel, preferences }])
  const changes = [
    { linkPreviews: true },
    { gifPlayback: "hover-or-tap" },
    { neverPreview: ["journal.test"] },
    { neverPreview: [], gifPlayback: "automatic" },
    { linkPreviews: false },
  ]
  const files = new Map([
    ["gif", ["circle.gif", "image/gif", 180, 88]],
    ["webp", ["circle.webp", "image/webp", 450, 220]],
    ["apng", ["circle.apng", "image/png", 180, 88]],
    ["png", ["bunny.png", "image/png", 128, 128]],
  ])
  const pictures = new Map([...gifLinks, wideGif].map((link, index) => [link, ["gif", "webp", "apng", "png", "gif", "webp"][index]]))
  const fetched = new Set()
  const respond = (path, res) => {
    if (path === "/api/buffers/3/preview") {
      assert(preferences.linkPreviews, "Plain links requested a card")
      const link = new URL(res.req.url, "http://fixture").searchParams.get("link")
      const token = pictures.get(link)
      assert(token, link)
      const [, type, width, height] = files.get(token)
      const page = link === wideGif || link === gifLinks[4]
      res.end(JSON.stringify({
        link, site: new URL(link).hostname, kind: page ? "page" : "image", title: page ? "A trip across the sky" : undefined,
        picture: { token, width, height, type, animated: token !== "png" },
      }))
    } else if (path.startsWith("/api/previews/")) {
      assert(preferences.linkPreviews, "Plain links requested a picture")
      const token = path.split("/").at(-1)
      const [file, type] = files.get(token)
      fetched.add(token)
      const directory = token === "png" ? "../public/" : "../../internal/previews/testdata/"
      res.setHeader("Content-Type", type)
      res.end(readFileSync(new URL(directory + file, import.meta.url)))
    } else if (path === "/advance") {
      const change = changes.shift()
      assert(change)
      Object.assign(preferences, change, { revision: preferences.revision + 1 })
      stream.emit("preferences", preferences)
      res.writeHead(204)
      res.end()
    } else return stream(path, res)
    return true
  }
  return Object.assign(respond, { verify() {
    assert.equal(changes.length, 0)
    assert.deepEqual(fetched, new Set(files.keys()))
  } })
}

async function gifPlayback(url) {
  const { browser, page } = await openHistory(url, '[data-row="m84"]', "meridian", { reducedMotion: "no-preference", viewport: { width: 1280, height: 1320 } })
  try {
    return await measureGifs(page, gifLinks, () => page.request.post(url + "/advance"), switchTheme)
  } finally {
    await browser.close()
  }
}

const previewLooks = ["picture", "wide", "thumb", "words"]
const previewMessages = messages.slice(-4).map((line, i) => ({ ...line, text: "https://example.test/" + previewLooks[i] }))

function previewStream(channel) {
  const stream = controlledStream([channel])
  return (path, res) => {
    if (path === "/api/buffers/3/preview") {
      const link = new URL(res.req.url, "http://fixture").searchParams.get("link")
      const look = new URL(link).pathname.slice(1)
      assert(previewLooks.includes(look))
      const picture = look === "words" ? undefined : look === "thumb"
        ? { token: "small", width: 192, height: 192 } : { token: "large", width: 640, height: 480 }
      res.end(JSON.stringify({
        link, site: "example.test", kind: look === "picture" ? "image" : "page", picture,
        title: "A weekend on the coastal path from the old lighthouse to the fishing village beyond the headland",
        description: look === "wide" ? "https://example.test/" + "coast".repeat(50) :
          "Follow the footpath from the harbour past the old boathouse and across the dunes. The last stretch takes you through a pine forest before the trail drops down to a sheltered beach near the village.",
      }))
    } else if (path === "/api/previews/small" || path === "/api/previews/large") {
      const image = path.endsWith("small") ? "../public/icon-192.png" : "../src/core/media/display-p3.test.png"
      res.setHeader("Content-Type", "image/png")
      res.end(readFileSync(new URL(image, import.meta.url)))
    } else return stream(path, res)
    return true
  }
}

async function previewBounds(url) {
  const height = 1400
  const { browser, page } = await openHistory(url, ".link-preview-card", "meridian", { viewport: { width: 1280, height } })
  try {
    await page.locator(".link-preview-card").nth(3).waitFor()
    await page.locator(".link-preview-picture").nth(2).waitFor()
    await page.locator(".link-preview-picture").evaluateAll(images => Promise.all([document.fonts.ready, ...images.map(image => image.decode())]))
    const chooseSize = async name => {
      await page.keyboard.press("Control+,")
      await page.locator("[data-panel='settings']").waitFor()
      const panel = await openSettings(page, "appearance")
      await panel.locator(`button[role="radio"][data-size="${name}"]`).click()
      await dismissPanel(page, "settings")
      assert.equal(await page.evaluate(() => document.documentElement.dataset.text ?? "default"), name)
    }
    const views = []
    for (const width of [1280, 320]) {
      await page.setViewportSize({ width, height })
      await page.locator(width === 1280 ? ".app[data-wide]" : ".panes").waitFor()
      for (const [size, name] of textSizes.entries()) {
        await chooseSize(name)
        const png = await page.screenshot({ animations: "disabled" })
        const cards = await page.evaluate(async encoded => {
          const image = await createImageBitmap(new Blob([Uint8Array.fromBase64(encoded)], { type: "image/png" }))
          const context = new OffscreenCanvas(image.width, image.height).getContext("2d", { willReadFrequently: true })
          context.drawImage(image, 0, 0)
          return Array.from(document.querySelectorAll(".link-preview-card"), node => {
            const body = node.closest(".body").getBoundingClientRect()
            const box = child => {
              const { x, y, width, height } = child.getBoundingClientRect()
              return [x - body.x, y - body.y, width, height]
            }
            const picture = node.querySelector("img")
            const fields = Array.from(node.querySelectorAll(".link-preview-words > span"), field => {
              const rect = field.getBoundingClientRect()
              const leading = parseFloat(getComputedStyle(field).lineHeight)
              let lines = 0
              for (let y = rect.top + leading / 2; y < rect.bottom; y += leading) {
                const band = context.getImageData(Math.ceil(rect.left), Math.round(y) - 2, Math.floor(rect.width) - 1, 5).data
                if (band.some((value, i) => i % 4 !== 3 && value > 80)) lines++
              }
              return { box: box(field), lines }
            })
            return { look: node.parentElement.dataset.look, box: box(node), image: picture && box(picture), fields }
          })
        }, png.toString("base64"))
        assert.deepEqual(cards.map(card => card.look), previewLooks)
        for (const card of cards.slice(1)) assert.deepEqual(card.fields.map(field => field.lines), [1, 2, 3])
        views.push({ width, size, cards })
      }
    }
    await chooseSize("default")
    return views
  } finally {
    await browser.close()
  }
}

async function activateLinks(url) {
  const { browser, page } = await openHistory(url, ".link-preview-card")
  try {
    await page.evaluate(() => {
      window.activation = []
      const capture = event => {
        const anchor = event.target.closest("a")
        if (anchor && !event.defaultPrevented) window.activation.push([anchor.href, anchor.target])
        event.preventDefault()
      }
      document.addEventListener("click", capture)
      document.addEventListener("auxclick", capture)
    })
    const row = page.locator('[data-row="m84"]')
    const card = row.locator(".link-preview-card")
    const link = row.locator(".text a")
    const title = card.locator(".link-preview-title")
    const line = async locator => (await measureUnderline(page, locator, await locator.boundingBox())).thickness
    const resting = await line(link)
    assert.equal(await line(title), 0)
    await link.hover()
    const hover = await line(link)
    await card.hover()
    const titleHover = await line(title)
    assert(resting > 0 && hover > resting && titleHover > 0, JSON.stringify({ resting, hover, titleHover }))
    const [surface] = await measureControls(card)
    const menu = row.locator(".link-preview-menu")
    const box = await menu.boundingBox()
    await page.mouse.click(box.x - 4, box.y + box.height / 2, { button: "middle" })
    assert.equal(await line(title), 0)
    await page.mouse.click(box.x - 4, box.y + box.height / 2)
    await page.getByRole("menu").waitFor({ timeout: 3000 })
    await page.keyboard.press("Escape")
    await card.hover()
    await row.locator(".link-preview-menu").click({ button: "middle" })
    assert.deepEqual(await page.evaluate(() => window.activation), [])
    await card.click({ button: "middle" })
    await card.click()
    await card.press("Enter")
    await link.click({ button: "middle" })
    await link.click()
    await link.press("Enter")
    await link.hover()
    const focus = async locator => {
      await locator.press("Space")
      return locator.evaluate(node => {
        const style = getComputedStyle(node)
        return [node.matches(":focus-visible"), parseFloat(style.outlineWidth), parseFloat(style.outlineOffset)]
      })
    }
    const inlineFocus = await focus(link)
    await page.keyboard.press("Tab")
    assert(await card.evaluate(node => document.activeElement === node))
    const cardFocus = await focus(card)
    const top = await page.locator(".scroller").evaluate(node => node.scrollTop)
    await page.keyboard.press("Shift+Space")
    await page.waitForFunction(before => document.querySelector(".scroller").scrollTop < before, top, { timeout: 3000 })
    const opened = await page.evaluate(() => window.activation)
    const target = new URL(previewLink).href
    assert.deepEqual(opened, Array.from({ length: 6 }, () => [target, "_blank"]))
    return { opened: opened.map(([href]) => href), resting, hover, titleHover, surface, inlineFocus, cardFocus }
  } finally {
    await browser.close()
  }
}

function shadows(locator) {
  return locator.evaluate(node => {
    const value = getComputedStyle(node).boxShadow
    if (value === "none") return []
    const probe = document.createElement("span")
    document.body.appendChild(probe)
    const layers = value.split(/, (?=[a-z]+\()/).map(layer => {
      const [, color, lengths, inset] = layer.match(/^(.+\)) (.+?)( inset)?$/)
      probe.style.color = "oklab(from " + color + " l a b / alpha)"
      const [l, a, b, alpha = 1] = getComputedStyle(probe).color.slice(6, -1).split(/(?: \/ | )/).map(Number)
      return { ink: [l, a, b, alpha], lengths: lengths.split(" ").map(parseFloat), inset: Boolean(inset) }
    })
    probe.remove()
    return layers
  })
}

async function switchTheme(page, id, mode) {
  await wear(page, { theme: id, mode, variations: {} })
  await page.waitForFunction(({ id, mode }) => document.documentElement.dataset.theme === id &&
    document.querySelector('meta[name="color-scheme"]').content === mode, { id, mode })
}

async function chatShadows(url) {
  const { browser, page } = await openHistory(url, '[data-row="m84"]')
  try {
    const views = []
    await page.evaluate(() => { document.documentElement.dataset.text = "large" })
    const row = page.locator('[data-row="m75"]')
    await page.locator(".composer textarea").fill("@")
    const popup = page.locator(".mentions")
    await popup.waitFor()
    await row.hover()
    await row.locator(".row-actions").waitFor()
    for (const { id, swatch } of catalog.themes) {
      for (const mode of Object.keys(swatch)) {
        await switchTheme(page, id, mode)
        if (!await row.locator(".row-actions").isVisible()) await row.hover()
        const pill = page.locator(".pill-top")
        const [send] = await measureControls(page.locator(".send:enabled"))
        assert(send)
        const sample = {
          id, mode, size: textSizes.indexOf("large"), actions: await shadows(row.locator(".row-actions")), popup: await shadows(popup),
          send: { fill: send.fill, ink: send.ink },
          pill: await shadows(pill), radius: await pill.evaluate(node => parseFloat(getComputedStyle(node).borderTopLeftRadius)),
        }
        if (id === "napster") {
          const { x, y, width, height } = await popup.boundingBox()
          const clip = { x: Math.round(x), y: Math.round(y), width: Math.round(width), height: Math.round(height) }
          const pixels = await pixelCross(page, clip)
          sample.edges = [...pixels.slice(0, 12), ...pixels.slice(4 * clip.width - 12, 4 * clip.width)]
        }
        views.push(sample)
      }
    }
    return views
  } finally {
    await browser.close()
  }
}

async function chatControls(url) {
  const results = []
  for (const theme of ["meridian", "darcula"]) {
    const { browser, page } = await openHistory(url, '[data-row="m84"]', theme, { reducedMotion: "no-preference" })
    try {
      await page.waitForFunction(theme => document.documentElement.dataset.theme === theme, theme)
      const row = page.locator('[data-row="m84"]')
      const bar = row.locator(".row-actions")
      await row.hover()
      await bar.waitFor()
      const [surface] = await measureControls(bar)
      const buttons = []
      for (const button of await bar.locator("button").all()) {
        await row.hover()
        const [normal] = await measureControls(button)
        await button.hover()
        const [hover] = await measureControls(button)
        const motion = await button.evaluate(node => {
          const style = getComputedStyle(node)
          const durations = style.transitionDuration.split(", ")
          const curves = style.transitionTimingFunction.split(", ")
          return style.transitionProperty.split(", ").map((property, i) => ({
            property, duration: parseFloat(durations[i % durations.length]) * 1000, curve: curves[i % curves.length],
          }))
        })
        assert.deepEqual(motion, ["background-color", "color", "scale"].map(property => ({
          property, duration: layout.actionFadeMs, curve: "ease-out",
        })))
        await page.mouse.down()
        const scale = await button.evaluate(node => {
          const style = getComputedStyle(node)
          if (style.transitionDuration !== "0s") throw Error("Press must be instant")
          return Number(style.scale)
        })
        const [press] = await measureControls(button)
        assert.notDeepEqual(normal.ink, hover.ink)
        assert.notDeepEqual(hover.fill, press.fill)
        await page.mouse.move(0, 0)
        await page.mouse.up()
        if (await button.getAttribute("aria-haspopup") === "menu") {
          const menu = page.getByRole("menu")
          await menu.waitFor()
          assert.ok(await button.isVisible(), "Keep the actions visible while their menu is open")
          await page.keyboard.press("Escape")
          await menu.waitFor({ state: "detached" })
        }
        buttons.push({ normal, hover, press, scale })
      }
      assert.equal(buttons.length, 3)
      await page.mouse.move(0, 0)
      const input = page.locator(".composer textarea")
      await input.fill("@")
      const menu = page.locator(".mentions")
      const options = menu.getByRole("option")
      await options.nth(2).waitFor()
      const [popup] = await measureControls(menu)
      const [selected, other] = await measureControls(options)
      assert.equal(await options.first().getAttribute("aria-selected"), "true")
      const [nick] = await measureControls(options.first().locator(".mention-nick"))
      await menu.evaluate(node => node.getAnimations().forEach(animation => animation.finish()))
      await input.fill("🦀 @irc")
      const match = menu.locator(".mention-nick mark")
      await match.waitFor()
      assert.equal(await match.textContent(), "irc")
      const box = await menu.locator(".mention-nick").boundingBox()
      const [{ ink }] = await measureControls(match)
      const underline = { ink, ...await measureUnderline(page, match, box) }
      assert(underline.thickness > 0)
      results.push({ theme, surface, buttons, popup, selected, other, nick, underline })
    } finally {
      await browser.close()
    }
  }
  return results
}

async function copyFeedback(url) {
  const { browser, page, problems } = await openHistory(url, '.row[data-row="m84"]')
  try {
    const row = page.locator('[data-row="m84"]')
    await row.hover()
    const active = async id => {
      const selector = '[data-row="m' + id + '"]'
      await page.locator(selector + ":hover .row-actions").waitFor({ timeout: 3000 })
      assert.equal(await page.locator(".scroller .row-actions:visible").count(), 1)
    }
    await active(84)
    await advance(url)
    await active(85)
    await page.locator(".scroller").evaluate(box => {
      const top = id => box.querySelector('[data-row="m' + id + '"]').getBoundingClientRect().top
      box.scrollTop += top(82) - top(85)
    })
    await active(82)
    await row.hover()
    const copy = row.locator("button.copy")
    await copy.waitFor()
    await page.clock.install({ time: new Date("2026-02-02T12:00:00Z") })
    await page.clock.pauseAt(new Date("2026-02-02T12:00:02Z"))
    await page.evaluate(() => {
      window.writes = []
      Object.defineProperty(navigator, "clipboard", {
        configurable: true,
        value: { writeText: text => new Promise((resolve, reject) => window.writes.push({ text, resolve, reject })) },
      })
    })
    const press = async () => {
      await copy.waitFor()
      const box = await copy.boundingBox()
      await page.mouse.click(box.x + box.width / 2, box.y + box.height / 2)
    }
    const start = async () => {
      const index = await page.evaluate(() => window.writes.length)
      await press()
      assert.equal(await page.evaluate(() => window.writes.length), index + 1)
      return index
    }
    const finish = async (index, accepted) => {
      const raw = await page.evaluate(([index, accepted]) => {
        const write = window.writes[index]
        if (accepted) write.resolve()
        else write.reject(new Error("denied"))
        return write.text
      }, [index, accepted])
      assert.equal(raw, "Line 84")
      await page.clock.runFor(16)
    }
    const labels = []
    const check = async expected => {
      await row.locator(`button.copy[title="${expected}"]`).waitFor({ state: "attached", timeout: 1500 })
      const title = await copy.getAttribute("title")
      labels.push(title)
      assert.equal(title, expected, "Copy feedback step " + labels.length)
    }
    const first = await start()
    await page.clock.runFor(50)
    await check("Copy text")
    await page.mouse.move(0, 0)
    await finish(first, true)
    await row.hover()
    await check("Copied")
    await page.clock.runFor(800)
    await finish(await start(), true)
    await page.clock.runFor(800)
    await check("Copied")
    await page.clock.runFor(800)
    await check("Copy text")
    for (const accepted of [false, true]) {
      const older = await start()
      const newer = await start()
      assert.equal(newer, older + 1)
      await finish(newer, accepted)
      await finish(older, !accepted)
      await check(accepted ? "Copied" : "Copy text")
    }
    await page.evaluate(() => Object.defineProperty(navigator, "clipboard", { value: undefined }))
    await press()
    await page.clock.runFor(16)
    assert.deepEqual(problems.filter(issue => issue.startsWith("pageerror:")), [])
    await check("Copy text")
    return labels
  } finally {
    await browser.close()
  }
}

async function directNames(url) {
  const { browser, page } = await openHistory(url, '[data-row="m84"] .nick-ref')
  try {
    const row = page.locator('[data-row="m84"] .text')
    const samples = []
    for (const [recipient, match] of [["CopperComet", "coppercomet"], ["Spruce", "Spruce"]]) {
      if (samples.length) await advance(url)
      await page.locator(".stage-title h1", { hasText: recipient }).waitFor()
      assert.equal(await row.textContent(), "hey [coppercomet], hello Spruce")
      assert.deepEqual(await row.locator(".nick-ref").allTextContents(), [match])
      const pieces = await row.evaluate(node => Array.from(node.childNodes, part => [part.textContent, part.nodeType === Node.ELEMENT_NODE]))
      const [style] = await measureControls(row.locator(".nick-ref"))
      samples.push({ recipient, pieces, ink: style.ink })
    }
    return samples
  } finally {
    await browser.close()
  }
}

const directRoom = { ...north.buffers[0], id: 4, name: "spruce", mentionsExcluded: false }
function badgeStream() {
  const line = { ...messages.at(-1), buffer: 4, id: head + 1, nick: "spruce" }
  const alert = { ...line, id: head + 2, highlight: true }
  const mentionsOnly = emit => emit("preferences", { revision: 1, unreadBadges: "mentions" })
  const stream = controlledStream([{ ...north, buffers: [north.buffers[0], directRoom] }, line, mentionsOnly, alert])
  const muted = (value) => ({ ...directRoom, newest: alert.id, unread: 2, mentions: 1, muted: value })
  return menuRequests(stream, [
    ["/api/buffers/4/muted", { muted: true }, muted(true)],
    ["/api/buffers/4/muted", { muted: false }, muted(false)],
    ["/api/buffers/4/read", { upTo: alert.id, readVersion: 0 }, { buffer: 4, readUpTo: alert.id, unread: 0, mentions: 0 }],
  ], acknowledgeWrites(stream))
}

function acknowledgeWrites(stream) {
  const network = north.networks[0]
  let revision = network.revision
  return () => stream.emit("network", { ...network, revision: ++revision })
}

function menuRequests(stream, writes, onWrite) {
  const receive = (path, res) => {
    if (res.req.method !== "PUT") return stream(path, res)
    let body = ""
    res.req.on("data", chunk => { body += chunk })
    res.req.on("end", () => {
      const index = writes.findIndex(([target]) => target === path)
      assert.notEqual(index, -1, "Unexpected PUT " + path)
      const [, expected, reply] = writes.splice(index, 1)[0]
      assert.deepEqual(JSON.parse(body), expected, path)
      const result = typeof reply === "function" ? reply() : reply
      res.end(JSON.stringify(result))
      onWrite?.(result)
    })
    return true
  }
  return Object.assign(receive, { verify: () => assert.deepEqual(writes, [], "Missing menu requests") })
}

async function unreadBadges(url) {
  const { browser, page } = await openHistory(url, '[data-row="m84"]')
  try {
    const room = page.locator(".sidebar .room", { hasText: "spruce" })
    const badge = room.locator(".badge")
    const network = room.locator(".room-network")
    const total = page.locator(".sidebar-tools .badge")
    const styles = []
    const sample = async (target) => {
      assert.equal(await target.textContent(), "1")
      const [style] = await measureControls(target)
      const { x, y, width, height } = await target.boundingBox()
      const clip = { x: Math.round(x), y: Math.round(y), width: Math.round(width), height: Math.round(height) }
      const pixels = await readPixels(page, clip, "all")
      const ink = await target.evaluate(node => {
        const context = new OffscreenCanvas(1, 1).getContext("2d")
        context.fillStyle = getComputedStyle(node).color
        context.fillRect(0, 0, 1, 1)
        return [...context.getImageData(0, 0, 1, 1).data]
      })
      const painted = pixels.some((_, at) => {
        const x = (at / 4) % clip.width
        const y = Math.floor(at / 4 / clip.width)
        return at % 4 === 0 && x >= 4 && x < clip.width - 4 && y >= 3 && y < clip.height - 3 &&
          ink.every((value, i) => Math.abs(value - pixels[at + i]) < 51)
      })
      assert.ok(painted, "Missing badge digit in Chromium")
      const at = 4 * (Math.floor(height / 2) * clip.width + 3)
      return { ...style, pixel: pixels.slice(at, at + 4) }
    }
    await page.evaluate(() => document.fonts.ready)
    for (const mention of [false, true]) {
      if (mention) {
        const tag = await network.boundingBox()
        const [name] = await measureControls(room.locator(".room-name"))
        await advance(url)
        await badge.waitFor({ state: "detached" })
        assert.equal(await room.getAttribute("data-unread"), "")
        assert.deepEqual(await network.boundingBox(), tag)
        assert.deepEqual((await measureControls(room.locator(".room-name")))[0], name)
        await page.keyboard.press("Control+k")
        const jump = page.locator('[data-value="goto-4"]')
        await jump.waitFor()
        assert.equal(await jump.locator(".badge").count(), 0)
        await dismissPanel(page, "palette")
        const header = page.locator('[data-group="direct"] .list-label')
        await header.click()
        assert.equal(await header.getAttribute("data-unread"), "")
        assert.equal(await header.locator(".badge").count(), 0)
        await header.click()
      }
      await advance(url)
      await room.locator(mention ? ".badge-mention" : ".badge:not(.badge-mention)").waitFor()
      assert.equal(await total.count(), Number(mention))
      for (const [theme, scheme] of [["meridian", "dark"], ["meridian", "light"], ["kanagawa-wave", "dark"], ["bubblegum", "light"]]) {
        await switchTheme(page, theme, scheme)
        const sidebar = await sample(badge)
        const marker = await badge.boundingBox()
        const tag = await network.boundingBox()
        assert.ok(marker.x + marker.width < tag.x)
        if (mention) assert.deepEqual(await sample(total), sidebar)
        await page.keyboard.press("Control+k")
        const jump = await sample(page.locator('[data-panel="palette"] .badge'))
        await dismissPanel(page, "palette")
        const [name] = await measureControls(room.locator(".room-name"))
        assert.equal(name.weight, 600)
        styles.push({ theme, scheme, mention, sidebar, jump, name })
      }
    }
    const tag = await network.boundingBox()
    for (const closed of [true, false]) {
      const header = page.locator('[data-group="direct"] .list-label')
      await header.click()
      assert.equal(await room.isVisible(), !closed)
      if (closed) assert.equal(await header.locator(".badge").textContent(), "1")
    }
    const actions = []
    for (const [action, shown] of [["Mute spruce", false], ["Unmute spruce", true], ["Mark as read", false]]) {
      await room.click({ button: "right" })
      await page.getByRole("menuitem").first().waitFor()
      actions.push(await page.getByRole("menuitem").allTextContents())
      const response = page.waitForResponse(r => r.request().method() === "PUT" && r.url().includes("/api/buffers/4/"))
      await page.getByRole("menuitem", { name: action, exact: true }).click()
      assert((await response).ok())
      for (const target of [badge, total]) await target.waitFor({ state: shown ? "visible" : "detached" })
      assert.deepEqual(await network.boundingBox(), tag, "the network name stays in place")
      assert.equal(await page.locator('.sidebar .room[aria-current="page"] .room-name').textContent(), "maple")
    }
    await room.click({ button: "right" })
    await page.getByRole("menuitem", { name: "Mute spruce", exact: true }).waitFor()
    assert.deepEqual(await page.getByRole("menuitem").allTextContents(), ["Mute spruce", "Mute for…", "Exclude from Mentions", "Show link previews", "Pin conversation", "Move up", "Close private chat", "Delete conversation and history…"])
    return { styles, actions }
  } finally {
    await browser.close()
  }
}

async function styledLines(url) {
  const { browser, page } = await openHistory(url, '.row[data-row="m84"] .irc .nick-ref')
  try {
    const rows = page.locator('[data-row="m82"], [data-row="m83"], [data-row="m84"]')
    const views = []
    for (const width of [1440, 1140]) {
      await page.setViewportSize({ width, height: 900 })
      await page.evaluate(() => document.fonts.ready)
      await rows.last().scrollIntoViewIfNeeded()
      const samples = await rows.evaluateAll(measureTranscriptRows)
      assert.deepEqual(samples.map(row => row.id), [82, 83, 84])
      assert.ok(samples[2].rule)
      assert.deepEqual(samples[1].links, ["https://example.test/"])
      for (const row of samples) {
        for (const mode of ["light", "dark"]) {
          const name = row[mode].find(piece => piece.text === "ash")
          assert.ok(name.underline && name.strike)
          assert.notDeepEqual(name.color, name.underline)
        }
      }
      views.push({ width, samples })
    }
    return views
  } finally {
    await browser.close()
  }
}

async function pasteCopiedFiles(field, text = "picker-keys.json\r\npanel-cases.json\r\n") {
  const files = ["picker-keys.json", "panel-cases.json"].map(name => ({
    name, bytes: [...readFileSync(new URL("./" + name, import.meta.url))],
  }))
  return field.evaluate((node, { files, text }) => {
    const data = new DataTransfer()
    for (const { name, bytes } of files) data.items.add(new File([new Uint8Array(bytes)], name))
    data.setData("text/plain", text)
    return node.dispatchEvent(new ClipboardEvent("paste", { clipboardData: data, bubbles: true, cancelable: true }))
  }, { files, text })
}

async function composerTransfers(url) {
  const { browser, page, context } = await openHistory(url, '[data-row="m84"]')
  try {
    const field = page.locator(".composer textarea")
    const room = name => page.locator(".sidebar .room", { hasText: name })
    const session = await context.newCDPSession(page)
    const drop = async (target, data) => {
      const { x, y, width, height } = await target.boundingBox()
      for (const type of ["dragEnter", "dragOver", "drop"]) {
        await session.send("Input.dispatchDragEvent", {
          type, x: x + width / 2, y: y + height / 2, data: { dragOperationsMask: 1, items: [], ...data },
        })
      }
    }
    assert.equal(await page.locator(".composer .attach, .composer input[type=file]").count(), 0)
    await field.fill("new draft")
    await field.selectText()
    await page.keyboard.press("ControlOrMeta+c")
    await field.fill("maple draft")
    await room("spruce").evaluate(destination => {
      const composer = document.querySelector(".composer textarea")
      composer.addEventListener("paste", event => {
        document.body.dataset.paste = event.clipboardData.getData("text/plain")
        destination.click()
      }, { once: true })
    })
    await field.press("ControlOrMeta+v")
    assert.equal(await page.locator("body").getAttribute("data-paste"), "new draft")
    await page.locator(".stage-title h1", { hasText: "spruce" }).waitFor()
    assert.equal(await field.inputValue(), "")
    await field.press("ControlOrMeta+v")
    assert.equal(await field.inputValue(), "new draft")
    const text = { items: [{ mimeType: "text/plain", data: " https://example.test/ ☕\nsecond line" }] }
    await drop(field, text)
    const draft = await field.inputValue()
    assert.equal(draft, "new draft https://example.test/ ☕\nsecond line")
    await room("maple").click()
    await page.locator(".stage-title h1", { hasText: "maple" }).waitFor()
    assert.equal(await field.inputValue(), "maple draft")
    assert.equal(await pasteCopiedFiles(field), false)
    const refused = "Uploads are turned off on this server."
    await page.getByText(refused, { exact: true }).waitFor()
    assert.equal(await field.inputValue(), "maple draft")
    await field.evaluate(node => {
      const data = new DataTransfer()
      data.items.add(new File(["image"], "image.png", { type: "image/png" }))
      node.dispatchEvent(new ClipboardEvent("paste", { clipboardData: data, bubbles: true, cancelable: true }))
    })
    assert.equal(await field.inputValue(), "maple draft")
    const files = { files: [fileURLToPath(new URL("./picker-keys.json", import.meta.url))] }
    for (const target of [field, page.locator('[data-row="m84"] .text')]) {
      await drop(target, files)
      await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))))
      assert.equal(page.url(), url + "/")
      assert.equal(await field.inputValue(), "maple draft")
    }
    await room("spruce").click()
    await page.locator(".stage-title h1", { hasText: "spruce" }).waitFor()
    assert.equal(await field.inputValue(), draft)
    return { draft, refused }
  } finally {
    await browser.close()
  }
}

async function historySelection(url) {
  const pending = once(server, "paging", { signal: AbortSignal.timeout(15000) })
  const { browser, page } = await openHistory(url, '.row[data-row="m103"]')
  try {
    const log = page.getByRole("log")
    const point = (id, offset) => page.locator('[data-row="m' + id + '"] .text').evaluate((node, at) => {
      const range = document.createRange()
      range.setStart(node.firstChild, at)
      range.collapse(true)
      const box = range.getBoundingClientRect()
      return { x: box.x, y: box.y + box.height / 2 }
    }, offset)
    const select = async (from, to) => {
      const start = await point(from, 2)
      const end = await point(to, 4)
      await page.mouse.move(start.x, start.y)
      await page.mouse.down()
      await page.mouse.move(end.x, end.y, { steps: 4 })
      await page.mouse.up()
    }
    const copy = async () => {
      await page.evaluate(() => {
        document.body.dataset.copied = ""
        document.addEventListener("copy", event => {
          document.body.dataset.copied = event.clipboardData.getData("text/plain")
          event.preventDefault()
        }, { once: true })
      })
      await page.keyboard.press("ControlOrMeta+c")
      return page.evaluate(() => document.body.dataset.copied)
    }
    const top = () => log.evaluate(node => { node.scrollTop = -node.scrollHeight })
    await top()
    await pending
    await page.evaluate(() => document.fonts.ready)
    await select(8, 11)
    const initial = await copy()
    assert.equal(initial, "ne 8\nLine 9\nLine 10\nLine")
    await advance(url)
    await page.locator('[data-row="m1"]').waitFor()
    assert.equal(await copy(), initial)
    await log.evaluate(node => { node.scrollTop = 0 })
    assert.ok((await point(11, 4)).y < 0)
    assert.equal(await copy(), initial)
    await top()
    assert.equal(await copy(), initial)
    await select(2, 8)
    const across = await copy()
    const time = await page.locator('[data-row="m4"] time').innerText()
    assert.equal(across, "ne 2\nLine 3\n" + time + "\tmaple\tLine 4\nLine 5\nLine 6\nLine 7\nLine")
    return { initial, across }
  } finally {
    await browser.close()
  }
}

async function copySelection(url) {
  const { browser, page } = await openHistory(url, '.row[data-row="m84"]')
  try {
    const results = []
    for (const width of [1440, 1140]) {
      await page.setViewportSize({ width, height: 900 })
      await page.evaluate(() => document.fonts.ready)
      await page.locator('[data-row="m84"] .text').scrollIntoViewIfNeeded()
      const scheme = width === 1440 ? "dark" : "light"
      const ink = await page.evaluate(scheme => {
        document.documentElement.dataset.scheme = scheme
        const node = document.querySelector('[data-row="m79"] .text')
        const selection = element => getComputedStyle(element, "::selection").backgroundColor
        const color = selection(node)
        if (color !== selection(document.querySelector(".composer textarea"))) throw new Error("Composer selection differs from chat")
        const side = document.querySelector(".sidebar .room")
        const probe = side.appendChild(document.createElement("span"))
        probe.style.color = "color-mix(in oklab, var(--primary) var(--msg-selection-alpha), transparent)"
        if (selection(side) !== getComputedStyle(probe).color) throw new Error("Selection ignores sidebar accent")
        probe.style.color = "oklab(from " + color + " l a b / alpha)"
        const lab = getComputedStyle(probe).color.slice(6, -1).split(/(?: \/ | )/).map(Number)
        probe.remove()
        return lab
      }, scheme)
      const copy = async (mode) => {
        const { down, up } = await page.evaluate(mode => {
          window.getSelection().removeAllRanges()
          const point = (id, offset) => {
            const row = document.querySelector('[data-row="m' + id + '"]')
            const text = id === 80 ? row.querySelector(".via").previousSibling : row.querySelector(".text").firstChild
            const range = document.createRange()
            range.setStart(text, offset)
            range.collapse(true)
            const rect = range.getBoundingClientRect()
            return { x: rect.left + (offset === 0 ? 1 : 0), y: rect.top + rect.height / 2 }
          }
          if (mode === "author") return { down: point(80, 1), up: point(80, 3) }
          const from = point(79, mode === "selection" ? 0 : 2)
          const to = point(mode === "single" ? 79 : 84, mode === "selection" ? 7 : 4)
          return mode === "partial" ? { down: to, up: from } : { down: from, up: to }
        }, mode)
        await page.mouse.move(down.x, down.y)
        await page.mouse.down()
        await page.mouse.move(up.x, up.y, { steps: 8 })
        await page.mouse.up()
        const expected = await page.evaluate((mode) => {
          const author = mode === "author"
          const single = mode === "single"
          const row = (id) => document.querySelector(`[data-row="m${id}"]`)
          const start = author ? row(80).querySelector(".via").previousSibling : row(79).querySelector(".text").firstChild
          const end = single || author ? start : row(84).querySelector(".text").lastChild
          const from = author ? 1 : mode === "selection" ? 0 : 2
          const to = author ? 3 : mode === "selection" ? end.length : 4
          const sel = window.getSelection()
          const backward = mode === "partial"
          if (sel.anchorNode !== (backward ? end : start) || sel.focusNode !== (backward ? start : end) ||
              sel.anchorOffset !== (backward ? to : from) || sel.focusOffset !== (backward ? from : to)) {
            throw new Error("Drag missed the expected endpoints for " + mode)
          }
          document.addEventListener("copy", (event) => {
            document.body.dataset.copied = event.defaultPrevented ? event.clipboardData.getData("text/plain") : sel.toString()
            event.preventDefault()
          }, { once: true })
          if (author) return "in"
          if (single) return "ne"
          const time = row(80).querySelector("time").innerText
          return [
            start.textContent.slice(from), time + "\t@pine via bridge\t🦀 海 hello", "Line 81",
            time + "\t+oak waves", time + "\telm\tmaple Line 7\tLine 83", end.textContent.slice(0, to),
          ].join("\n")
        }, mode)
        await page.keyboard.press("ControlOrMeta+c")
        const copied = await page.evaluate(() => {
          const value = document.body.dataset.copied
          delete document.body.dataset.copied
          return value
        })
        assert.equal(copied, expected)
        return copied
      }
      const selection = await copy("selection")
      const partial = await copy("partial")
      const single = await copy("single")
      const author = await copy("author")
      const field = page.locator(".composer textarea")
      await field.fill("Draft selection")
      await field.press("ControlOrMeta+a")
      const draft = await field.evaluate(node => node.value.slice(node.selectionStart, node.selectionEnd))
      assert.equal(draft, "Draft selection")
      await field.fill("")
      await field.blur()
      results.push({ width, scheme, ink, draft, selection, partial, single, author })
    }
    return results
  } finally {
    await browser.close()
  }
}

async function choiceKeys(url) {
  const phone = await openHistory(url, '.row[data-row="m84"]', "meridian", { hasTouch: true, isMobile: true, viewport: { width: 390, height: 800 } })
  try {
    const input = phone.page.locator(".composer textarea")
    await input.press(replyKey("Up"))
    await input.fill("draft")
    const reply = phone.page.locator(".reply-bar")
    await reply.waitFor()
    await input.blur()
    await reply.getByRole("radio").last().tap()
    assert.ok(!await input.evaluate((node) => node.matches(":focus")), "Choosing a quote must leave the phone keyboard closed")
    await reply.getByRole("button", { name: "Stop replying" }).tap()
    assert.ok(!await input.evaluate((node) => node.matches(":focus")), "Cancelling must leave the phone keyboard closed")
  } finally {
    await phone.browser.close()
  }

  const { browser, page } = await openHistory(url, '.row[data-row="m84"]')
  try {
    const chooseNext = async (group) => {
      const choices = group.getByRole("radio")
      await page.keyboard.press("Shift+Tab")
      await choices.first().and(page.locator(":focus")).waitFor({ timeout: 3000 })
      await page.keyboard.press("ArrowRight")
      await choices.nth(1).and(page.locator(":focus")).waitFor({ timeout: 3000 })
      assert.equal(await choices.first().getAttribute("aria-checked"), "true")
      await page.keyboard.press("Space")
      assert.equal(await choices.nth(1).getAttribute("aria-checked"), "true")
    }
    const input = page.locator(".composer textarea")
    const type = async (text) => {
      assert.ok(await input.evaluate((node) => node.matches(":focus")), "Return to the draft after " + text)
      await page.keyboard.type(text)
    }
    await input.press(replyKey("Up"))
    await input.fill("draft")
    const reply = page.locator(".reply-bar")
    await page.keyboard.press("Shift+Tab")
    assert.ok(await reply.getByRole("button", { name: "Stop replying" }).evaluate((node) => node.matches(":focus")))
    const quotes = await measureControls(reply.getByRole("radio"))
    await chooseNext(reply)
    await type(" quote")
    await reply.getByRole("radio").last().click()
    await type(" name")
    await reply.getByRole("button", { name: "Stop replying" }).click()
    await type(" cancel")
    const draft = await input.inputValue()
    assert.equal(draft, "draft quote name cancel")
    await page.getByRole("button", { name: "Moderate ash" }).click()
    await page.getByRole("menuitem", { name: "Ban…" }).click()
    const prompt = page.getByRole("alertdialog")
    await prompt.getByRole("textbox").and(page.locator(":focus")).waitFor({ timeout: 3000 })
    const scope = await measureControls(prompt.getByRole("radio"))
    await chooseNext(prompt)
    const mask = await page.locator(".moderate-mask").innerText()
    assert.equal(mask, "*!*@chat.example.test")
    const reason = prompt.getByRole("textbox")
    await reason.fill("a reason 🦀")
    const views = []
    for (const width of [1280, 640, 639, 390, 320]) {
      await page.setViewportSize({ width, height: 800 })
      await page.evaluate(() => document.fonts.ready)
      assert.ok(await prompt.isVisible(), "The confirmation must survive a change of member panel")
      assert.equal(await reason.inputValue(), "a reason 🦀")
      assert.equal(await prompt.locator(".moderate-mask").innerText(), mask)
      views.push(await prompt.evaluate((panel) => {
        const box = (selector) => {
          const { x, y, width, height } = (selector ? panel.querySelector(selector) : panel).getBoundingClientRect()
          return [x, y, width, height]
        }
        return {
          width: innerWidth,
          boxes: {
            moderate: box(), "alert-title": box("h2"), "alert-warning": box("p"),
            "moderation-scope": box(".moderate-reach"), "move-mask": box("small"),
            reason: box("input"), "kick-too": box(".form-check"),
            "cancel-move": box("[data-slot=alert-dialog-footer] button:first-child"), "submit-move": box("[type=submit]"),
          },
        }
      }))
    }
    await page.setViewportSize({ width: 390, height: 280 })
    await page.waitForFunction(() => getComputedStyle(document.body).getPropertyValue("--visible-height").trim() === "280px", null, { timeout: 3000 })
    const bounds = await prompt.boundingBox()
    assert.deepEqual(bounds, { x: 16, y: 16, width: 358, height: 248 })
    assert.ok(await reason.evaluate((field) => {
      const rect = field.getBoundingClientRect()
      return field.matches(":focus") && rect.top >= 16 && rect.bottom <= 264
    }), "Keep the focused reason visible above the keyboard")
    await page.keyboard.press("Tab")
    await page.keyboard.press("Tab")
    const cancel = prompt.getByRole("button", { name: "Cancel" })
    await cancel.and(page.locator(":focus")).waitFor({ timeout: 3000 })
    const button = await cancel.boundingBox()
    assert.ok(button.y >= bounds.y && button.y + button.height <= bounds.y + bounds.height)
    await page.keyboard.press("Enter")
    await prompt.waitFor({ state: "hidden", timeout: 3000 })
    const resizes = []
    for (const [from, to] of [[900, 390], [390, 1280], [900, 1280]]) {
      await page.setViewportSize({ width: from, height: 800 })
      await page.locator(".head-people").click()
      if (from === 390) await page.locator('.panes[data-shown="end"]').waitFor()
      await page.getByRole("button", { name: "Moderate ash" }).click()
      await page.getByRole("menuitem", { name: "Ban…" }).click()
      await prompt.getByRole("radio").last().click()
      await reason.fill("keep my reason")
      await page.setViewportSize({ width: to, height: 800 })
      await page.locator(to === 390 ? ".panes" : ".people-dock").waitFor()
      assert.ok(await reason.evaluate((field) => field.matches(":focus")))
      assert.equal(await reason.inputValue(), "keep my reason")
      assert.equal(await prompt.locator(".moderate-mask").innerText(), mask)
      resizes.push({ from, to, reason: await reason.inputValue() })
      await cancel.click()
      await prompt.waitFor({ state: "detached" })
      if (from === 900 && to === 1280) {
        await page.locator(".head-people:focus").waitFor({ timeout: 3000 })
      }
    }
    await page.emulateMedia({ reducedMotion: "no-preference" })
    await page.setViewportSize({ width: 900, height: 800 })
    await page.locator(".head-people").click()
    const sheet = page.locator('[data-panel="members"]')
    const trigger = sheet.getByRole("button", { name: "Moderate ash" })
    await trigger.click()
    await page.getByRole("menu").waitFor()
    await page.keyboard.press("Escape")
    assert.ok(await sheet.evaluate(async (node) => {
      await new Promise(requestAnimationFrame)
      return !node.closest('[aria-hidden="true"]')
    }), "A closed menu must release the member sheet before the next frame")
    await trigger.and(page.locator(":focus")).waitFor({ timeout: 3000 })
    return { draft, mask, scope, quotes, views, bounds, resizes }
  } finally {
    await browser.close()
  }
}

async function replyStyles(url) {
  const results = []
  for (const theme of ["meridian", "darcula"]) {
    const { browser, page } = await openHistory(url, '[data-row="m84"] .reply-context', theme)
    try {
      const field = page.locator(".composer textarea")
      await field.press(replyKey("Up"))
      await page.locator(".reply-bar-plan code").waitFor()
      const inline = page.locator('[data-row="m84"] .reply-context')
      const bar = page.locator(".reply-bar")
      const views = []
      for (const width of [320, 1280]) {
        await page.setViewportSize({ width, height: 800 })
        await page.locator(width === 320 ? ".panes" : ".app[data-wide]").waitFor()
        await page.locator(".reply-bar-plan code").waitFor()
        await page.evaluate(() => document.fonts.ready)
        await field.click()
        assert(await field.evaluate(node => node.matches(":focus-visible") && getComputedStyle(node).outlineWidth === "2px"))
        const [editor, send] = await measureControls(page.locator(".composer-row textarea, .composer-row .send"))
        const box = await field.boundingBox()
        const focus = await readPixels(page, {
          x: Math.round(box.x) - 3, y: Math.round(box.y + box.height / 2), width: 2, height: 1,
        }, "all")
        assert.notDeepEqual(focus.slice(0, 4), focus.slice(4, 8))
        await page.mouse.move(0, 0)
        await inline.scrollIntoViewIfNeeded()
        for (const group of [inline, bar.locator(".reply-bar-main")]) {
          const bounds = await group.evaluate(node => {
            const { left, right } = node.getBoundingClientRect()
            const name = node.querySelector(".reply-nick, strong")
            const text = node.querySelector(".reply-snippet, .reply-bar-target span")
            const child = item => {
              const rect = item.getBoundingClientRect()
              return { left: rect.left, right: rect.right, ellipsis: getComputedStyle(item).textOverflow }
            }
            return { left, right, name: child(name), text: child(text) }
          })
          for (const child of [bounds.name, bounds.text]) {
            assert(child.left >= bounds.left && child.right <= bounds.right + 0.5, "Reply overflow " + JSON.stringify(bounds))
            assert.equal(child.ellipsis, "ellipsis")
          }
          assert(bounds.name.right > bounds.name.left)
          assert(bounds.text.left >= bounds.name.right)
          assert.equal(bounds.text.right > bounds.text.left, width > 320)
        }
        const [panel, main, choices, cancel] = await bar.evaluate(node =>
          [node, ...node.querySelectorAll(".reply-bar-main, .reply-bar-quote, .icon-button")].map(item => item.getBoundingClientRect().toJSON()))
        assert(main.right <= (width === 320 ? cancel : choices).left, "Reply target overlaps controls")
        assert(cancel.width > 0 && cancel.right <= panel.right && panel.right <= width, "Reply cancel clipped")
        const preview = () => measureControls(inline.locator("svg, .reply-nick, .reply-snippet"))
        const normal = await measureControls(inline)
        const resting = await preview()
        const composer = await measureControls(bar.locator(".reply-bar-target span, .reply-bar-plan, code"))
        const surface = await measureControls(bar)
        const plan = await bar.locator(".reply-bar-plan").innerText()
        await inline.hover()
        await page.locator('[data-row="m84"] .reply-context:hover').waitFor()
        const hover = await measureControls(inline)
        const hovering = await preview()
        for (const child of hovering) assert.deepEqual(child.ink, hover[0].ink)
        await page.mouse.down()
        const press = await measureControls(inline)
        await page.mouse.move(0, 0)
        await page.mouse.up()
        views.push({ width, normal: normal[0], resting, hovering, hover: hover[0], press: press[0], composer, surface: surface[0], plan, editor, send, focus })
      }
      const plan = page.waitForResponse(response => new URL(response.url()).pathname === "/api/messages/83/reply-plan")
      await field.press(replyKey("Up"))
      await plan
      await bar.locator(".reply-bar-target strong").filter({ hasText: "maple" }).waitFor()
      await page.waitForFunction(() => !document.querySelector(".reply-bar-plan code"))
      assert.equal((await bar.locator(".reply-bar-plan").textContent()).trim(), "")
      results.push({ theme, views })
    } finally {
      await browser.close()
    }
  }
  return results
}

function blockedReplyStream(channel) {
  const stream = controlledStream([channel])
  const sent = []
  const respond = (path, res) => {
    assert.notEqual(path, "/api/messages/83/reply-plan", "Asked how to quote a blocked reply")
    if (path !== "/api/buffers/3/messages" || res.req.method !== "POST") return stream(path, res)
    let body = ""
    res.req.on("data", (chunk) => { body += chunk })
    res.req.on("end", () => {
      const { text, replyTo, clientTag } = JSON.parse(body)
      sent.push([text, replyTo ?? null])
      const line = { ...messages[83], id: head + sent.length, nick: "fox", text, clientTag, self: true }
      stream.emit("message", line)
      res.setHeader("Content-Type", "application/json")
      res.end(JSON.stringify({ messages: [line] }))
    })
    return true
  }
  respond.verify = () => assert.deepEqual(sent, [["a new message", null], ["an ordinary reply", 84]])
  return respond
}

async function blockedReplies(url) {
  const { browser, page } = await openHistory(url, '[data-row="m84"]')
  const views = []
  let reason
  try {
    const field = page.locator(".composer textarea")
    const blocked = page.locator(".reply-bar").getByRole("alert")
    const send = page.locator(".composer .send")
    const target = page.locator(".reply-bar-target span")
    await field.fill("a new message")
    await page.locator('[data-row="m83"]').hover()
    await page.locator('[data-row="m83"]').getByRole("button", { name: "Reply to maple" }).click()
    await blocked.waitFor()
    reason = await blocked.innerText()
    assert.equal((await page.locator(".reply-bar-target").innerText()).replace(/\s+/g, " "), "Message from maple Line 83")
    assert.equal(await target.innerText(), "Line 83")
    assert.equal(await page.locator(".reply-bar").getByRole("radio").count(), 0)
    assert.ok(await send.isDisabled())
    await page.locator(".composer textarea:focus").waitFor()
    await field.press("Enter")
    await page.locator(".room", { hasText: "spruce" }).first().click()
    await page.locator('textarea[aria-label="Message spruce"]').waitFor()
    assert.equal(await page.locator(".reply-bar").count(), 0)
    await page.locator(".room", { hasText: "#test" }).first().click()
    await blocked.waitFor()
    assert.equal(await field.inputValue(), "a new message")
    for (const width of [1280, 320]) {
      await page.setViewportSize({ width, height: 800 })
      await page.locator(width === 320 ? ".panes" : ".app[data-wide]").waitFor()
      await page.evaluate(() => document.fonts.ready)
      views.push(await page.locator(".reply-bar").evaluate((bar) => {
        const height = (node) => node.getBoundingClientRect().height
        const text = bar.querySelector('[role="alert"]')
        const { left, right } = text.getBoundingClientRect()
        if (left < 0 || right > innerWidth || text.scrollWidth > text.clientWidth) throw new Error("The explanation is clipped")
        return { width: innerWidth, bar: height(bar), blocked: height(text) }
      }))
    }
    await page.setViewportSize({ width: 1280, height: 800 })
    await field.press("Escape")
    assert.equal(await page.locator(".reply-bar").count(), 0)
    assert.equal(await field.inputValue(), "a new message")
    await field.press("Enter")
    await page.locator('[data-row="m85"]').waitFor()
    for (const [key, line] of [["Up", 84], ["Up", 83], ["Up", 82], ["Down", 83], ["Down", 84]]) {
      await field.press(replyKey(key))
      await target.filter({ hasText: "Line " + line }).waitFor()
      assert.equal(await blocked.count(), line === 83 ? 1 : 0)
      await field.fill("an ordinary reply")
      assert.equal(await send.isDisabled(), line === 83)
      await field.fill("")
    }
    await field.fill("an ordinary reply")
    await field.press("Enter")
    await page.locator('[data-row="m86"]').waitFor()
  } finally {
    await browser.close()
  }
  const phone = await openHistory(url, '[data-row="m84"]', "meridian", { viewport: { width: 390, height: 800 }, hasTouch: true, isMobile: true })
  try {
    const field = phone.page.locator(".composer textarea")
    await field.fill("typed on a phone")
    await phone.page.locator('[data-row="m83"]').getByRole("button", { name: "Reply to maple" }).tap()
    assert.equal(await phone.page.locator(".reply-bar").getByRole("alert").innerText(), reason)
    assert.ok(await phone.page.locator(".composer .send").isDisabled())
    await phone.page.getByRole("button", { name: "Stop replying" }).tap()
    assert.equal(await phone.page.locator(".reply-bar").count(), 0)
    assert.equal(await field.inputValue(), "typed on a phone")
    assert.ok(await phone.page.locator(".composer .send").isEnabled())
  } finally {
    await phone.browser.close()
  }
  return { reason, views }
}

async function replyKeys(url) {
  const { browser, page } = await openHistory(url, ".composer textarea")
  try {
    const input = page.locator(".composer textarea")
    const reply = page.locator(".reply-bar")
    const filter = page.getByRole("searchbox", { name: /Find someone/ })
    const text = "keep this draft"
    await input.press(replyKey("Up"))
    await input.fill(text)
    await reply.waitFor()
    await filter.fill("guest")
    await filter.press(replyKey("Down"))
    assert.ok(await reply.isVisible())
    await filter.press("Escape")
    assert.ok(await reply.isVisible())
    assert.equal(await filter.inputValue(), "guest")
    await reply.getByRole("radio").first().press("Escape")
    const target = await reply.locator(".reply-bar-target span").innerText()
    assert.equal(target, "Line 84")
    await input.fill(text + " @gu")
    await page.locator(".mentions-list").waitFor()
    await input.press("Escape")
    await page.locator(".mentions-list").waitFor({ state: "hidden" })
    assert.ok(await reply.isVisible())
    await input.press("Escape")
    assert.ok(await reply.isHidden())
    const draft = await input.inputValue()
    assert.equal(draft, text + " @gu")
    await input.fill("")
    await input.press(replyKey("Up"))
    assert.ok(await reply.isVisible())
    await input.press(replyKey("Down"))
    assert.ok(await reply.isHidden())
    await input.fill("gue")
    const completions = []
    for (let i = 0; i < 2; i++) {
      await page.keyboard.press("Tab")
      completions.push(await input.inputValue())
    }
    assert.deepEqual(completions, ["guest0: ", "guest1: "])
    return { target, draft, completions }
  } finally {
    await browser.close()
  }
}

function mentionHistory() {
  const room = { ...directRoom, newest: 103, readUpTo: 101, unread: 2, mentions: 1 }
  const stream = controlledStream([{ ...north, head: 103, buffers: [north.buffers[0], room] }])
  return menuRequests((path, res) => {
    if (path === "/api/buffers/3/messages") {
      res.end(JSON.stringify({ head: 103, messages, hasOlder: false, hasNewer: false }))
      return true
    }
    if (path !== "/api/search") return stream(path, res)
    const hits = [103, 101].map(id => ({ ...messages.at(-1), id, buffer: 4, text: "Mention " + id, highlight: true }))
    res.end(JSON.stringify({ query: { terms: [], mentions: true }, hits, empty: false }))
    return true
  }, [
    ["/api/buffers/4/read", { mentionsUpTo: 103, readVersion: 0 }, { buffer: 4, readUpTo: 101, mentionsUpTo: 103, unread: 1, mentions: 0 }],
  ])
}

const mentionLines = messages.map(line => ({ ...line, buffer: 4, id: line.id + 200, highlight: line.id === 10 || line.id === 50 }))
const tallMention = mentionLines.map(line => line.id === 210 ? { ...line, text: line.text + " and more".repeat(300) } : line)

function openedMentions() {
  const room = { ...directRoom, newest: 284, readUpTo: 205, unread: 79, mentions: 2 }
  const stream = controlledStream([{ ...north, head: 284, buffers: [north.buffers[0], room] }])
  const read = (ids, unread, mentions) => ({ buffer: 4, readUpTo: 205, readMentions: ids, unread, mentions })
  return menuRequests((path, res) => {
    if (path === "/api/buffers/4/messages") {
      res.end(JSON.stringify({ head: 284, messages: tallMention, hasOlder: false, hasNewer: false }))
      return true
    }
    if (path !== "/api/search") return stream(path, res)
    res.end(JSON.stringify({ query: { terms: [], mentions: true }, hits: tallMention.filter(line => line.highlight).reverse(), empty: false }))
    return true
  }, [
    ["/api/buffers/4/read", { mentions: [250], readVersion: 0 }, read([250], 78, 1)],
    ["/api/buffers/4/read", { mentions: [210], readVersion: 0 }, read([210, 250], 77, 0)],
  ], state => stream.emit("read", state))
}

async function openMention(url) {
  const { browser, page } = await openHistory(url, ".stage-head")
  try {
    const badge = page.locator(".sidebar .room", { hasText: "spruce" }).locator(".badge")
    assert.equal(await badge.textContent(), "2")
    await page.getByRole("button", { name: "Show mentions of you" }).click()
    await page.locator(".hit-unread").nth(1).waitFor()
    assert.equal(await page.locator(".hit-unread").count(), 2)
    await page.locator(".hit", { hasText: "Line 50" }).click()
    await badge.filter({ hasText: /^1$/ }).waitFor()
    await page.getByRole("button", { name: "Show mentions of you" }).click()
    await page.locator(".hit:has(.hit-unread)", { hasText: "Line 10" }).waitFor()
    assert.equal(await page.locator(".hit-unread").count(), 1)
    await page.keyboard.press("Escape")
    const tall = page.locator('[data-row="m210"]')
    await tall.evaluate(row => {
      row.style.height = "5000px"
      row.closest(".content").querySelector('[data-row="m284"]').style.height = "5000px"
      row.closest(".scroller").scrollTop += row.getBoundingClientRect().bottom - row.closest(".scroller").getBoundingClientRect().top - 60
    })
    await page.waitForTimeout(700)
    assert.equal(await badge.textContent(), "1", "The edge of a tall mention leaves it unread")
    for (let i = 0; i < 8; i++) {
      await tall.evaluate(row => { row.closest(".scroller").scrollTop -= 100 })
      await page.waitForTimeout(50)
    }
    await badge.filter({ hasText: /^77$/ }).waitFor()
  } finally {
    await browser.close()
  }
}

async function readMentions(url) {
  const { browser, page } = await openHistory(url, ".stage-head")
  try {
    await page.getByRole("button", { name: "Show mentions of you" }).click()
    const unread = page.locator(".hit-unread")
    await unread.waitFor()
    assert.equal(await unread.textContent(), "Unread")
    assert.equal(await page.locator(".hit:has(.hit-unread) .hit-text").textContent(), "Mention 103")
    const hits = page.locator(".hit")
    const mark = page.getByRole("button", { name: "Mark all mentions as read" })
    for (const width of [320, 390, 423, 424, 639, 640, 673, 674, 1280]) {
      await page.setViewportSize({ width, height: 800 })
      const [tab, action] = await mark.evaluate(button =>
        [document.querySelector(".search-place:has(.search-count)"), button].map(el => el.getBoundingClientRect().toJSON()))
      assert(Math.abs(tab.y + tab.height / 2 - action.y - action.height / 2) < 1, "Mark read shares the tabs row at " + width)
      assert(tab.x + tab.width <= action.x && action.x + action.width <= width, "Mark read fits at " + width)
      const [time, badge, row, next] = await unread.evaluate(label =>
        [label.parentElement.querySelector("time"), label, ...document.querySelectorAll(".hit")].map(el => el.getBoundingClientRect().toJSON()))
      assert(time.right <= badge.x && badge.right <= row.right, "Unread fits after the timestamp at " + width)
      assert.equal(row.height, next.height, "The unread marker keeps the row height at " + width)
    }
    const fill = async () => (await measureControls(hits.first()))[0].fill
    const stripe = () => hits.first().evaluate(row => getComputedStyle(row).boxShadow)
    await hits.first().hover()
    const selected = await fill()
    await page.mouse.down()
    assert.notDeepEqual(await fill(), selected, "Pressing a selected unread hit changes its background")
    await hits.last().hover()
    await page.mouse.up()
    await hits.last().and(page.locator('[aria-selected="true"]')).waitFor()
    const waiting = await fill()
    assert.notDeepEqual(waiting, selected)
    assert.notEqual(await stripe(), "none")
    const badge = await measureControls(unread)
    assert.equal(badge[0].fill[3], 1)
    await mark.click()
    await unread.waitFor({ state: "hidden" })
    assert.equal(await stripe(), "none")
    assert.notDeepEqual(await fill(), waiting)
    assert.equal(await mark.count(), 0)
    assert.equal(await page.locator(".search-count").count(), 0)
    assert.deepEqual(await page.locator(".hit-text").allTextContents(), ["Mention 103", "Mention 101"])
    assert.equal(await page.locator(".sidebar .room", { hasText: "spruce" }).locator(".badge").textContent(), "1")
    return { badge, selected, waiting }
  } finally {
    await browser.close()
  }
}

function cleanupStream() {
  const stream = controlledStream([north])
  const requests = []
  let version = 0
  let checks = 0
  let held
  const respond = (path, res) => {
    if (path === "/advance") {
      if (held) {
        held.resolve()
        held = undefined
      } else {
        held = Promise.withResolvers()
        const room = north.buffers[version === 30 ? 1 : 0]
        for (let i = 0; i < 10; i++) stream.emit("buffer", { ...room, historyVersion: ++version })
      }
      res.writeHead(204)
      res.end()
    } else if (path === "/api/storage/cleanup") {
      const state = ++checks === 1 ? "running" : "done"
      res.end(JSON.stringify({ id: "batch", state, removed: version, total: 40 }))
    } else if (path === "/api/search") {
      const params = new URL(res.req.url, "http://fixture").searchParams
      const q = params.get("q")
      const before = params.get("before")
      requests.push([q, version, before])
      const ids = version >= 20 ? [83, 82] : [84, 83, 82]
      const remaining = q === "is:mention 81" ? [81] : ids.filter(id => !before || id < Number(before))
      const hits = remaining.slice(0, 2).map(id => messages[id - 1])
      const next = q === "is:mention 81" ? undefined : hits.at(-1)?.id ?? 80
      const answer = () => res.end(JSON.stringify({ query: { terms: [], mentions: true }, hits, next, empty: false }))
      if (held && (q === "is:mention" || version === 40)) {
        assert.ok(checks >= 2, "Search refreshed while cleanup was still running")
        stream.emit("buffer", { ...north.buffers[1], historyVersion: version === 40 ? version : 0, mentions: version })
        void held.promise.then(answer)
      } else answer()
    } else return stream(path, res)
    return true
  }
  return Object.assign(respond, {
    verify: () => assert.deepEqual(requests, [
      ["is:mention", 0, null], ["is:mention", 0, "83"],
      ["is:mention", 10, null], ["is:mention", 10, "83"],
      ["is:mention", 20, null], ["is:mention", 20, "82"],
      ["is:mention", 30, null], ["is:mention 81", 30, null], ["is:mention 81", 40, null],
    ]),
  })
}

async function searchCleanup(url) {
  const { browser, page } = await openHistory(url, ".stage-head")
  try {
    await page.getByRole("button", { name: "Show mentions of you" }).click()
    const input = page.getByRole("searchbox", { name: "Search history" })
    const hits = page.locator(".hit-text")
    const selected = page.locator('.hit[aria-selected="true"] .hit-text')
    await page.getByRole("button", { name: "Show older results" }).click()
    await hits.nth(2).waitFor()
    await input.press("ArrowDown")
    await advance(url)
    await page.locator(".search-scope[data-busy]").waitFor()
    assert.deepEqual(await selected.allTextContents(), ["Line 83"])
    await input.press("ArrowDown")
    await input.press("ArrowDown")
    await input.press("ArrowUp")
    assert.ok(await page.locator(".search-results .more").isDisabled())
    await advance(url)
    await page.locator(".search-scope[data-busy]").waitFor({ state: "hidden" })
    assert.deepEqual(await hits.allTextContents(), ["Line 84", "Line 83", "Line 82"])
    assert.deepEqual(await selected.allTextContents(), ["Line 83"])
    await advance(url)
    await page.locator(".search-scope[data-busy]").waitFor()
    await input.press("ArrowUp")
    await input.press("Enter")
    await hits.first().dispatchEvent("click")
    assert.ok(await input.isVisible())
    await input.press("ArrowDown")
    await advance(url)
    await page.locator(".search-scope[data-busy]").waitFor({ state: "hidden" })
    assert.deepEqual(await hits.allTextContents(), ["Line 83", "Line 82"])
    assert.deepEqual(await selected.allTextContents(), ["Line 83"])
    await advance(url)
    await page.locator(".search-scope[data-busy]").waitFor()
    await input.fill("81")
    await page.getByText("Line 81", { exact: true }).and(hits).waitFor()
    await advance(url)
    assert.deepEqual(await selected.allTextContents(), ["Line 81"])
    await advance(url)
    await page.locator(".search-scope[data-busy]").waitFor()
    await input.press("Enter")
    await input.waitFor({ state: "hidden", timeout: 2000 })
    await advance(url)
    return {}
  } finally {
    await browser.close()
  }
}

async function searchEdits(url) {
  const phone = await openHistory(url, ".stage-head", "meridian", { hasTouch: true, isMobile: true, viewport: { width: 390, height: 800 } })
  try {
    await phone.page.locator(".stage-head").getByRole("button", { name: "Search history", exact: true }).tap()
    const panel = phone.page.locator('[data-panel="search"]')
    const input = panel.getByRole("searchbox")
    const tip = panel.locator(".search-filter").first()
    const example = await tip.locator("code").innerText()
    await tip.tap()
    assert.equal(await input.inputValue(), example + " ")
    assert.ok(!await input.evaluate((node) => node === document.activeElement), "Tapping a filter must not open the phone keyboard")
  } finally {
    await phone.browser.close()
  }
  const { browser, page } = await openHistory(url, ".stage-head")
  try {
    const search = page.locator('[data-panel="search"]')
    const input = search.getByRole("searchbox")
    const open = async () => {
      await page.keyboard.press("Control+f")
      await input.waitFor()
    }
    const type = async (expected) => {
      assert.ok(await input.evaluate((node) => node === document.activeElement), "Search must keep accepting text")
      await page.keyboard.type("owl")
      const text = await input.inputValue()
      assert.equal(text, expected + "owl")
      await page.keyboard.press("Escape")
      await search.waitFor({ state: "hidden" })
      return text
    }
    await open()
    const tips = search.locator(".search-filter")
    const examples = await tips.locator("code").allTextContents()
    assert.ok(examples.length > 1)
    const edits = []
    for (const [index, example] of examples.entries()) {
      const prefix = index % 2 ? "   " : ""
      if (prefix) await input.fill(prefix)
      if (index % 2) await tips.nth(index).press("Enter")
      else await tips.nth(index).click()
      edits.push({ prefix, example, text: await type(prefix + example + " ") })
      await open()
    }
    await search.locator(".search-place").first().click()
    return { edits, scoped: await type("") }
  } finally {
    await browser.close()
  }
}

async function pickerKeys(page) {
  const input = page.locator("[cmdk-input]")
  await input.focus()
  const options = page.locator("[cmdk-item]")
  await options.first().waitFor()
  const count = await options.count()
  assert.ok(count > 2)
  const steps = []
  for (const key of pickerSteps) {
    await page.keyboard.press(key)
    const selected = await options.evaluateAll(rows =>
      rows.flatMap((row, i) => row.getAttribute("aria-selected") === "true" ? [i] : []))
    assert.equal(selected.length, 1, key)
    const [index] = selected
    if (key === "End") assert.equal(index, count - 1)
    if (key === "Home") assert.equal(index, 0)
    assert.ok(await input.evaluate((field) => field === document.activeElement))
    const visible = await options.nth(index).evaluate((row) => {
      const list = row.closest("[cmdk-list]").getBoundingClientRect()
      const rect = row.getBoundingClientRect()
      return rect.top >= list.top - 1 && rect.bottom <= list.bottom + 1
    })
    assert.ok(visible, "Keep the selection visible after " + key)
    steps.push({ key, index })
  }
  return steps
}

function pixelCross(page, clip) {
  return readPixels(page, clip, "cross")
}

async function accentPixels(page, selected, first) {
  const { x, y, width, height } = await selected.boundingBox()
  const clip = { x: Math.round(x - 4), y: Math.round(y - 4), width: width + 8, height: height + 8 }
  const pixels = await pixelCross(page, clip)
  assert.equal(pixels.length, 2 * 36 * 4)
  assert.notDeepEqual(pixels.slice(-4), pixels.slice(-12, -8))
  if (first) assert.deepEqual(pixels.slice(0, 8), pixels.slice(8, 16), "Clip the outside of the first accent at the scroll edge")
  return pixels
}

async function swatchStyles(url) {
  const { browser, page } = await openHistory(url, ".composer textarea")
  try {
    const views = []
    const panel = page.locator('[data-panel="appearance"]')
    await page.getByRole("button", { name: "Change the theme" }).click()
    for (const [width, mode] of [[1280, "Light"], [720, "Dark"]]) {
      await page.setViewportSize({ width, height: 800 })
      await panel.getByRole("radio", { name: mode, exact: true }).click()
      await panel.getByRole("radio", { name: mode, checked: true, exact: true }).waitFor()
      await panel.evaluate(node => Promise.allSettled(node.getAnimations().map(animation => animation.finished)))
      const ids = await panel.locator("[cmdk-item]").evaluateAll(nodes => nodes.map(node => node.dataset.value))
      assert.deepEqual(ids, catalog.themes.map(theme => theme.id))
      const swatches = panel.locator('[cmdk-item] > span[aria-hidden]')
      const backgrounds = await measureControls(swatches)
      const sidebars = await measureControls(swatches.locator(":scope > span:first-child"))
      const dots = await measureControls(swatches.locator(":scope > span:last-child > span"))
      const colors = ids.map((id, i) => ({
        id, background: backgrounds[i].fill, foreground: backgrounds[i].ink, sidebar: sidebars[i].fill, primary: dots[i].fill,
      }))
      const [icon] = await measureControls(panel.locator('[aria-label="In use"]'))
      const [sheet] = await measureControls(panel)
      views.push({ width, mode: mode.toLowerCase(), colors, icon: icon.ink, corners: sheet.corners })
    }
    return views
  } finally {
    await browser.close()
  }
}

async function accentChoices(url) {
  const { browser, page } = await openHistory(url, ".composer textarea")
  try {
    await page.getByRole("button", { name: "Change the theme" }).click()
    const panel = page.locator('[data-panel="appearance"]')
    const group = panel.getByRole("radiogroup", { name: /^Accent colour/ })
    const saved = () => kept(page)
    const results = []
    for (const theme of catalog.themes.filter((entry) => entry.variations.length)) {
      await panel.getByRole("combobox").fill(theme.id)
      await page.waitForFunction((id) => document.documentElement.dataset.theme === id, theme.id)
      const before = await saved()
      await group.getByRole("radio", { checked: true }).click()
      assert.deepEqual(await saved(), before, "Pressing the current accent must leave the preview unsaved")
      for (const mode of Object.keys(theme.swatch).sort()) {
        if (theme.scheme === "both") await panel.getByRole("radio", { name: mode === "light" ? "Light" : "Dark", exact: true }).click()
        const samples = []
        for (let step = 1; step <= theme.variations.length; step++) {
          const index = step % theme.variations.length
          const { id } = theme.variations[index]
          const button = group.getByRole("radio", { name: id, exact: true })
          await button.click()
          await page.mouse.move(0, 0)
          await page.waitForFunction(([id, mode]) => document.documentElement.dataset.variation === id &&
            document.querySelector('meta[name="color-scheme"]').content === mode, [id, mode])
          assert.equal(await button.getAttribute("aria-checked"), "true")
          const choice = await saved()
          assert.equal(choice.theme, theme.id)
          assert.equal(choice.variations[theme.id], id)
          samples[index] = { id, pixels: await accentPixels(page, button, index === 0) }
        }
        const controls = await measureControls(group.getByRole("radio"))
        results.push({ id: theme.id, mode, samples, controls, label: await group.getAttribute("aria-label") })
      }
    }
    return results
  } finally {
    await browser.close()
  }
}

async function previewFonts(page) {
  const fonts = await renderedFonts(page)
  const panel = page.locator('[data-panel="appearance"]')
  const field = panel.getByRole("combobox")
  const open = () => page.getByRole("button", { name: "Change the theme" }).click()
  const sample = async (id) => {
    await field.fill(id)
    await page.waitForFunction((id) => document.documentElement.dataset.theme === id, id)
    await page.evaluate(() => document.fonts.ready)
    return {
      chat: await fonts.family('.row[data-row="m84"] .text'),
      picker: await fonts.family('[cmdk-item][data-selected="true"] .truncate'),
      bounds: await panel.locator("[cmdk-list]").boundingBox(),
    }
  }
  await open()
  await sample("the-matrix")
  await field.press("Enter")
  await panel.waitFor({ state: "hidden" })
  await open()
  const start = await sample("the-matrix")
  const perpetuity = await sample("perpetuity")
  const cat = await sample("catppuccin")
  await panel.getByRole("radio", { name: "peach", exact: true }).click()
  const accent = await sample("catppuccin")
  await page.keyboard.press("Escape")
  await panel.waitFor({ state: "hidden" })
  await open()
  const reopened = await sample("catppuccin")
  const back = await sample("the-matrix")
  const shared = await sample("meridian")
  await field.press("Enter")
  await panel.waitFor({ state: "hidden" })
  await fonts.close()
  assert.equal(start.chat, start.picker)
  assert.equal(new Set([start.chat, perpetuity.chat, cat.chat]).size, 3)
  assert.equal(shared.chat, cat.chat)
  for (const view of [perpetuity, cat, accent]) {
    assert.equal(view.picker, start.picker)
    assert.deepEqual(view.bounds, start.bounds)
  }
  assert.equal(reopened.picker, cat.chat)
  assert.equal(back.picker, cat.chat)
  assert.equal(back.chat, start.chat)
  return { start, perpetuity, cat, accent, reopened, back, shared }
}

async function jumpActions(url) {
  const { browser, page } = await openHistory(url, ".people-dock .member")
  try {
    const open = async () => {
      await page.keyboard.press("Control+k")
      await page.locator("[cmdk-input]").waitFor()
    }
    await open()
    const rows = page.locator("[cmdk-item]")
    const keys = await rows.evaluateAll(nodes => nodes.map(node => node.dataset.value))
    const routes = {
      search: "search", mentions: "search", history: "search", modes: "channel", add: "setup", appearance: "appearance",
      settings: "chat", notifications: "notifications", networks: "networks", uploads: "uploads", storage: "storage", account: "account", status: "chat", size: "appearance", font: "appearance", muted: "interface", network: "interface", icons: "interface", badges: "interface",
      bookmarks: "search", quiet: "quiet", shortcuts: "shortcuts",
      markall: "#test", channels: "sidebar", people: "people-dock", "goto-4": "spruce", unread: "spruce",
    }
    assert.deepEqual([...keys, "history"].sort(), Object.keys(routes).sort(), "Exercise every Jump to action")
    const actions = []
    for (const [key, destination] of Object.entries(routes)) {
      if (actions.length) await open()
      const query = key === "history" ? "no such room" : key === "bookmarks" ? "is:bookmark" : ""
      if (key === "history") await page.locator("[cmdk-input]").fill(query)
      const option = page.locator('[cmdk-item][data-value="' + key + '"]')
      const title = await option.locator(".truncate").first().textContent()
      await option.click()
      await page.locator('[data-panel="palette"]').waitFor({ state: "detached" })
      let current = destination
      if (key === "channels" || key === "people") {
        await page.locator(".app > ." + destination).waitFor({ state: "detached" })
      } else if (key === "markall") {
        await page.locator(".sidebar .room .badge").waitFor({ state: "detached" })
        assert.equal(await page.locator(".stage-title h1").textContent(), destination)
      } else if (key === "goto-4" || key === "unread") {
        if (key === "unread") await page.getByText("No other unread conversations.", { exact: true }).waitFor()
        await page.locator(".stage-title h1", { hasText: destination }).waitFor()
      } else {
        const setting = key === "appearance" ? undefined : sections.find(section => section.id === destination)
        const name = setting ? "settings" : destination
        const panel = page.locator('[data-panel="' + name + '"]')
        await panel.waitFor()
        if (setting) {
          assert.equal(await panel.locator("button[aria-current]").getAttribute("data-section"), setting.id, key)
          current = await panel.locator(".settings-heading").textContent()
          assert.equal(current, setting.title, key)
        } else if (name === "search") {
          current = await panel.locator(".search-place[data-state=on]").textContent()
          assert.equal(current, { search: "Everywhere", mentions: "Mentions", history: "Everywhere", bookmarks: "Everywhere" }[key])
          assert.equal(await panel.locator("input").first().inputValue(), query)
        }
        await dismissPanel(page, name)
      }
      actions.push({ key, title, current, query })
    }
    await page.setViewportSize({ width: 390, height: 800 })
    const narrow = []
    for (const [key, view, heading] of [["settings", "index", "Settings"], ["status", "section", "Chat"]]) {
      await open()
      await page.locator('[cmdk-item][data-value="' + key + '"]').click()
      const panel = page.locator('[data-panel="settings"]')
      const title = await panel.locator(".settings-head .sheet-title").textContent()
      assert.equal(title, heading, key + " at 390")
      assert.equal(await panel.locator(".settings").getAttribute("data-view"), view)
      narrow.push({ key, title })
      await dismissPanel(page, "settings")
    }
    return { keys, actions, narrow }
  } finally {
    await browser.close()
  }
}

async function resizingJump(url) {
  const { browser, page } = await openHistory(url, ".people-dock .member")
  try {
    await page.keyboard.press("Control+k")
    const filter = page.locator("[cmdk-input]")
    const selected = page.locator('[cmdk-item][aria-selected="true"]')
    const steps = []
    const resize = async (width, keys, expected) => {
      await page.setViewportSize({ width, height: 800 })
      await page.waitForFunction(({ width, roomy, wide }) => {
        const has = (key) => document.querySelector('[cmdk-item][data-value="' + key + '"]') !== null
        return has("people") === (width >= roomy) && has("channels") === (width >= wide)
      }, { width, roomy: layout.roomy * 16, wide: layout.wide * 16 })
      for (const key of keys) await filter.press(key)
      await page.evaluate(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(() => done()))))
      assert.equal(await selected.count(), 1)
      const id = await selected.getAttribute("id")
      assert.ok(id)
      assert.equal(await filter.getAttribute("aria-activedescendant"), id, "Active choice at " + width)
      assert.equal(await page.locator("[cmdk-list]").getAttribute("aria-activedescendant"), id)
      const key = await selected.getAttribute("data-value")
      assert.equal(key, expected)
      assert.ok(await filter.evaluate((field) => field === document.activeElement))
      assert.ok(await selected.evaluate((row) => {
        const list = row.closest("[cmdk-list]").getBoundingClientRect()
        const rect = row.getBoundingClientRect()
        return rect.top >= list.top - 1 && rect.bottom <= list.bottom + 1
      }), key + " hidden at " + width)
      steps.push({ width, keys, key })
    }
    await filter.waitFor()
    await resize(1280, [], "goto-4")
    await resize(1088, ["End"], "people")
    await resize(1087, [], "goto-4")
    await resize(1088, [], "goto-4")
    await resize(832, ["End"], "channels")
    await resize(831, [], "goto-4")
    await resize(1280, [], "goto-4")

    await resize(1280, ["End", "ArrowUp"], "channels")
    await resize(831, [], "goto-4")
    await resize(1280, [], "goto-4")
    const list = page.locator("[cmdk-list]")
    const options = list.locator("[cmdk-item]")
    await list.evaluate((node) => { node.scrollTop = 24 })
    await options.nth(1).hover()
    await options.first().hover()
    assert.equal(await selected.getAttribute("data-value"), "goto-4")
    assert.equal(await list.evaluate((node) => node.scrollTop), 24, "Hover moved the first choice")
    await filter.press("Enter")
    await page.waitForFunction(() => localStorage.getItem("snug.lastRoom") === "4")
    return steps
  } finally {
    await browser.close()
  }
}

async function dialogKeys(url) {
  const { browser, page } = await openHistory(url, '.sidebar .room[aria-current="page"]')
  try {
    const search = page.locator('[data-panel="search"]')
    await page.locator(".stage-head").getByRole("button", { name: "Search history", exact: true }).click()
    const close = search.getByRole("button", { name: "Close search" })
    const scope = search.locator('.search-place[data-state="on"] .truncate')
    const initial = await scope.innerText()
    await close.press("Tab")
    assert.equal(await scope.innerText(), initial)
    await close.press("Enter")
    await search.waitFor({ state: "hidden" })
    const fonts = await previewFonts(page)
    const panel = page.locator('[data-panel="appearance"]')
    await page.getByRole("button", { name: "Change the theme" }).click()
    await panel.getByRole("combobox").waitFor()
    const themes = await pickerKeys(page)
    const modes = []
    for (const label of ["Light", "Dark"]) {
      const choice = panel.getByRole("radio", { name: label, exact: true })
      await choice.press("Enter")
      assert.ok(await choice.isChecked())
      assert.ok(await panel.isVisible())
      modes.push(await choice.textContent())
    }
    await page.keyboard.press("Escape")
    await panel.waitFor({ state: "hidden" })
    await page.keyboard.press("Control+k")
    const jump = await pickerKeys(page)
    const filter = page.locator("[cmdk-input]")
    await filter.fill("notifications")
    await filter.press("Enter")
    const input = page.getByRole("textbox", { name: "Add a word or phrase that pings you" })
    await input.fill("coffee")
    const pingDraft = await input.inputValue()
    assert.equal(pingDraft, "coffee")
    const addWord = page.locator(".pings-add button")
    assert.ok(await addWord.isEnabled())
    await page.keyboard.press("Escape")
    await input.waitFor({ state: "detached" })
    await page.keyboard.press("Control+k")
    await filter.fill("notifications")
    await filter.press("Enter")
    await page.locator(".pings-add input:enabled").waitFor()
    assert.equal(await input.inputValue(), "")
    assert.ok(await addWord.isDisabled())
    await page.keyboard.press("Escape")
    await page.getByRole("button", { name: "Add a network", exact: true }).click()
    const field = page.getByPlaceholder("Find your tracker")
    for (const key of ["End", "Home", "Control+n"]) {
      await field.press(key)
      assert.equal(await page.locator("[cmdk-item]").count(), 0)
    }
    await field.press("Meta+ArrowDown")
    const trackers = await pickerKeys(page)
    return { modes, themes, jump, trackers, fonts, pingDraft }
  } finally {
    await browser.close()
  }
}

async function editingTopic(url) {
  const { browser, page } = await openHistory(url, '.sidebar .room[aria-current="page"]')
  try {
    await page.locator(".room", { hasText: "#test" }).first().click({ button: "right" })
    await page.getByRole("menuitem", { name: "Channel settings" }).click()
    const panel = page.locator('[data-panel="channel"]')
    await panel.locator(".channel-switches").waitFor()
    const topic = panel.getByRole("textbox", { name: "Topic" })
    const height = async () => (await topic.boundingBox()).height
    const empty = await height()
    const paste = "Weekend 🎉\r\n\nplans\n" + "new topic ".repeat(120)
    await topic.fill(paste)
    const draft = await topic.inputValue()
    assert.equal(draft, "Weekend 🎉 plans " + "new topic ".repeat(120))
    const full = await height()
    assert.ok(full > empty * 2)
    const resume = async () => {
      await page.evaluate(() => {
        Object.defineProperty(document, "hasFocus", { configurable: true, value: () => false })
        window.dispatchEvent(new Event("blur"))
        delete document.hasFocus
        window.dispatchEvent(new Event("focus"))
      })
    }
    for (const locked of [true, false]) {
      await resume()
      await panel.locator(locked ? "textarea:read-only" : "textarea:read-write").waitFor({ timeout: 2500 })
      assert.equal(await topic.inputValue(), draft)
      assert.equal(await panel.getByRole("checkbox", { name: "Moderated" }).isChecked(), locked)
    }
    const limit = panel.getByLabel("User limit")
    await limit.fill("0")
    await limit.press("Enter")
    const error = await panel.getByRole("alert").innerText()
    await panel.getByLabel("Key", { exact: true }).fill("sample")
    assert.equal(await panel.getByRole("alert").innerText(), error)
    await limit.fill("25")
    assert.equal(await panel.getByRole("alert").count(), 0)
    const bans = panel.locator('[data-list="bans"]')
    const expanded = [await bans.evaluate((node) => node.open)]
    await bans.locator("summary").click()
    expanded.push(await bans.evaluate((node) => node.open))
    assert.deepEqual(expanded, [false, true])
    return { empty, full, paste, draft, error, expanded }
  } finally {
    await browser.close()
  }
}

async function movingPanels(url) {
  const { browser, page } = await openHistory(url, '.row[data-row="m84"]')
  try {
    const width = 1160
    const height = 920
    await page.setViewportSize({ width, height })
    await page.locator('.people-dock button[title="Mention ash"]').waitFor()
    await page.evaluate(() => document.fonts.ready)
    const rows = page.locator('.row[data-row="m83"], .row[data-row="m84"], .room:not([aria-current]), .people-dock .member')
    const colors = () => rows.evaluateAll((nodes) => nodes.map((node) => getComputedStyle(node).backgroundColor))
    const idle = await colors()
    assert.equal(idle.length, 6)
    for (const [index, row] of (await rows.all()).entries()) {
      await row.hover()
      const actual = await colors()
      assert.deepEqual(actual.flatMap((color, i) => color === idle[i] ? [] : [i]), [index])
    }
    const last = page.locator('.row[data-row="m84"]')
    const gap = () => last.evaluate((row) => document.querySelector(".composer").getBoundingClientRect().top - row.getBoundingClientRect().bottom)
    const before = await gap()
    const labels = []
    for (const target of [".head-people", ".head-people", '[aria-label="Hide the channel list"]', '[aria-label="Show the channel list"]']) {
      if (target === ".head-people") labels.push(await page.locator(target).getAttribute("aria-label"))
      await page.locator(target).click()
      assert.ok(Math.abs((await gap()) - before) < 2, "The latest message stays above the composer")
    }
    assert.deepEqual(labels, ["Hide the people list", "Show the 3 people in #test"])
    const expectLayout = async (width, channels, people) => {
      await page.setViewportSize({ width, height })
      await page.waitForFunction((wide) => document.querySelector(".app").hasAttribute("data-wide") === wide, width >= 832)
      await page.locator(".app > .sidebar").waitFor({ state: channels ? "visible" : "detached" })
      await page.locator(".app > .people-dock").waitFor({ state: people ? "visible" : "detached" })
      await page.evaluate(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(() => done()))))
      await page.waitForFunction(() => !document.querySelector('.panes:not([data-landing="chat"]), [data-panel="members"][role="dialog"][data-state="open"]'), null, { timeout: 2500 })
    }
    await expectLayout(1087, true, false)
    await page.locator(".head-people").click()
    await page.locator('[data-panel="members"][role="dialog"]').waitFor()
    await expectLayout(1088, true, true)
    await expectLayout(1087, true, false)
    const states = []
    for (const step of panelCases.resizes) {
      const { width, channels, people, click, dismiss } = step
      await expectLayout(width, channels, people)
      await page.keyboard.press("Control+k")
      await page.locator("[cmdk-input]:focus").waitFor()
      await page.locator("[cmdk-item]").first().waitFor()
      const commands = await page.locator('[cmdk-item]:is([data-value="channels"], [data-value="people"])').allTextContents()
      await page.keyboard.press("Control+k")
      await page.locator("[cmdk-item]").first().waitFor({ state: "detached" })
      const state = { step, commands }
      if (click === "channels") {
        await page.locator(".stage-head button").first().click()
        if (width < 832) await page.locator('.panes[data-shown="start"]').waitFor()
      } else if (click === "members") {
        await page.locator(".head-people").click()
        if (width < 832) await page.locator('.panes[data-shown="end"]').waitFor()
        else if (channels && !people) await page.locator('[data-panel="members"][role="dialog"]').waitFor()
      }
      if (width < 832 && click) {
        state.boxes = await page.evaluate((side) => {
          const rect = (selector) => {
            const { x, y, width, height } = document.querySelector(selector).getBoundingClientRect()
            return [x, y, width, height]
          }
          return { conversation: rect(".pane-chat"), [side === "channels" ? "channels-panel" : "people-panel"]: rect(side === "channels" ? '[data-pane="start"]' : '[data-pane="end"]') }
        }, click)
        if (dismiss) {
          state.tap = click === "channels" ? width - 10 : 10
          await page.mouse.click(state.tap, height / 2)
          await page.locator('.panes[data-shown="chat"]').waitFor()
          assert.ok(await page.locator(".pane-chat").evaluate((node) => Math.abs(node.getBoundingClientRect().x) < 1))
        }
      }
      states.push(state)
    }
    assert.deepEqual(states[0].commands, ["Hide the channel list"])
    assert.deepEqual(states[1].commands, ["Hide the channel list", "Hide the people list"])
    assert.deepEqual(states[3].commands, [])
    assert.deepEqual(states[9].commands, ["Hide the channel list", "Show the people list"])
    await expectLayout(390, false, false)
    const gestures = []
    for (const [index, gesture] of panelCases.gestures.entries()) {
      const claimed = await page.evaluate(({ index, gesture }) => gesture.deltas.map((deltaX, i) => {
        const event = new WheelEvent("wheel", { deltaX, deltaY: gesture.dy, ctrlKey: gesture.ctrl, bubbles: true, cancelable: true })
        Object.defineProperty(event, "timeStamp", { value: index * 300 + i * 10 })
        return !document.elementFromPoint(gesture.x ?? 190, 400).dispatchEvent(event)
      }), { index, gesture })
      assert.deepEqual(claimed, gesture.deltas.map(() => !gesture.ctrl && !gesture.dy))
      await page.locator(`.panes[data-shown="${gesture.pane}"]`).waitFor({ timeout: 2500 })
      gestures.push(gesture)
    }
    return { width, height, labels, states, gestures }
  } finally {
    await browser.close()
  }
}

const networkChannels = bothNetworks.buffers.map(room => room.kind === "query" ? { ...room, kind: "channel" } : room)
const orderedRooms = {
  ...bothNetworks,
  buffers: [
    { ...networkChannels[0], name: "#test" },
    ...networkChannels.slice(1),
    { ...networkChannels[4], id: 8, network: 1, name: "North" },
  ],
}

function orderRequests(steps, expected) {
  const stream = controlledStream(steps)
  return menuRequests(stream, expected.map(networks => ["/api/networks/order", { networks }, () => {
    stream.advance()
    return { networks }
  }]))
}

function scrollingNetworks() {
  const networks = [
    orderedRooms.networks[0], { ...orderedRooms.networks[1], id: 3, name: "West", muted: true },
    orderedRooms.networks[1], { ...orderedRooms.networks[1], id: 4, name: "East", muted: true },
  ]
  const buffers = [
    ...orderedRooms.buffers,
    ...[3, 4].flatMap(network => [
      { ...orderedRooms.buffers[4], network, id: network * 10, name: network === 3 ? "West" : "East" },
      { ...orderedRooms.buffers[1], network, id: network * 10 + 1, name: "spruce" + network },
    ]),
  ]
  const expected = [[2, 3, 1, 4], [2, 4, 1, 3]]
  const steps = [[1, 3, 2, 4], ...expected].map((ids, i) => ({
    ...orderedRooms, buffers, networks: ids.map(id => ({ ...networks.find(n => n.id === id), revision: i + 1 })),
  }))
  return orderRequests(steps, expected)
}

async function scrollHeaders(url) {
  const { browser, page } = await openHistory(url, '.sidebar .room[aria-current="page"]', "meridian", { viewport: { width: 1280, height: 320 } })
  try {
    const row = name => page.locator(".sidebar .network-row", { hasText: name })
    const fold = row("South").locator(".network-fold")
    const active = page.locator('.sidebar .room[aria-current="page"]')
    const before = await active.textContent()
    const scroller = page.locator(".sidebar-scroll")
    const names = page.locator(".sidebar .network-name")
    await page.locator(".muted-head").click()
    await fold.click()
    assert.equal(await fold.getAttribute("aria-expanded"), "false")
    await page.evaluate(() => document.fonts.ready)
    const drag = async (moving, neighbor, down, cancel) => {
      await scroller.evaluate((box, down) => { box.scrollTop = down ? 0 : box.scrollHeight }, down)
      const handle = row(moving).locator(".network-head")
      const bounds = await scroller.boundingBox()
      const a = await handle.boundingBox()
      const x = a.x + a.width / 2
      const y = a.y + a.height / 2
      const edge = bounds.y + (down ? bounds.height - 2 : 2)
      const prior = await names.allTextContents()
      const extent = await scroller.evaluate(box => box.scrollHeight)
      assert.ok(y > bounds.y && y < bounds.y + bounds.height)
      await page.mouse.move(x, y)
      await page.mouse.down()
      await page.mouse.move(x + layout.dragSlackPx + 2, y)
      await page.locator(".network-slot[data-lifted]", { hasText: moving }).waitFor()
      await page.mouse.move(x, edge, { steps: 12 })
      await page.waitForFunction(down => {
        const box = document.querySelector(".sidebar-scroll")
        const end = box.scrollHeight - box.clientHeight
        return end > 0 && Math.abs(box.scrollTop - (down ? end : 0)) <= 1
      }, down, { timeout: 5000 })
      await page.waitForFunction(({ name, down }) => {
        const row = [...document.querySelectorAll(".network-name")].find(node => node.textContent === name)
        const transform = getComputedStyle(row.closest(".network-slot")).transform
        return transform !== "none" && new DOMMatrix(transform).m42 * (down ? -1 : 1) > 1
      }, { name: neighbor, down }, { timeout: 3000 })
      assert.deepEqual(await names.allTextContents(), prior)
      assert.equal(await scroller.evaluate(box => box.scrollHeight), extent, "a lifted header cannot extend the list")
      await page.waitForFunction(edge => {
        const grip = document.querySelector(".network-slot[data-lifted] .network-head").getBoundingClientRect()
        return Math.abs(grip.y + grip.height / 2 - edge) < 2
      }, edge, { timeout: 3000 })
      const preview = await names.evaluateAll((headers, pair) => {
        const moved = headers.filter(header => pair.includes(header.textContent))
          .sort((a, b) => a.getBoundingClientRect().top - b.getBoundingClientRect().top)
        return headers.map(header => pair.includes(header.textContent) ? moved.shift().textContent : header.textContent)
      }, [moving, neighbor])
      assert.notDeepEqual(preview, prior)
      if (cancel) await page.keyboard.press("Escape")
      const saved = cancel ? null : page.waitForResponse(r => r.url().endsWith("/api/networks/order"))
      await page.mouse.up()
      if (saved) assert.ok((await saved).ok())
      await page.locator(".network-slot[data-lifted]").waitFor({ state: "detached" })
      assert.deepEqual(await names.allTextContents(), cancel ? prior : preview)
      assert.equal(await active.textContent(), before)
      assert.equal(await fold.getAttribute("aria-expanded"), "false")
      return preview
    }
    const cancelled = await drag("North", "South", true, true)
    await fold.click()
    assert.equal(await fold.getAttribute("aria-expanded"), "true")
    await fold.click()
    const followed = await drag("North", "South", true, false)
    assert.deepEqual(followed, cancelled)
    const muted = await drag("East", "West", false, false)
    await fold.click()
    assert.equal(await fold.getAttribute("aria-expanded"), "true")
    return [followed, muted]
  } finally {
    await browser.close()
  }
}

function orderStream() {
  const expectedOrders = [[2, 1], [1, 2], [2, 1], [1, 2], [2, 1], [1, 2]]
  const steps = expectedOrders.map((ids, i) => ({
    ...orderedRooms,
    networks: ids.map(id => ({ ...orderedRooms.networks.find(n => n.id === id), muted: i >= 4, revision: i + 2 })),
  }))
  steps.splice(4, 0, { ...orderedRooms, networks: orderedRooms.networks.map(n => ({ ...n, muted: true, revision: 5 })) })
  return orderRequests([orderedRooms, ...steps], expectedOrders)
}

async function orderHeaders(url) {
  const { browser, page } = await openHistory(url, '.sidebar .room[aria-current="page"]')
  try {
    const row = name => page.locator(".sidebar .network-row", { hasText: name })
    const names = page.locator(".sidebar .network-name")
    const active = page.locator('.sidebar .room[aria-current="page"]')
    const before = await active.textContent()
    const results = []
    const announcements = async () => (await page.locator('.sidebar p[aria-live="polite"]').allTextContents()).filter(Boolean)
    const move = async (action, control, direction) => {
      const target = row("North").locator(control)
      const saved = page.waitForResponse(r => r.url().endsWith("/api/networks/order"), { timeout: 4000 })
      if (action === "drag") {
        const a = await target.boundingBox()
        const b = await row("South").locator(control).boundingBox()
        const x = a.x + a.width / 2
        await page.mouse.move(x, a.y + a.height / 2)
        await page.mouse.down()
        await page.mouse.move(x + layout.dragSlackPx + 2, a.y + a.height / 2)
        await page.locator(".network-slot[data-lifted]", { hasText: "North" }).waitFor({ state: "attached", timeout: 3000 })
        await page.mouse.move(x, b.y + b.height / 2, { steps: 12 })
        await page.mouse.up()
      } else {
        await target.press("Alt+Arrow" + direction)
      }
      assert((await saved).ok())
      const order = await names.allTextContents()
      assert.deepEqual(order, direction === "Down" ? ["South", "North"] : ["North", "South"])
      assert.equal(await active.textContent(), before)
      assert.equal(await row("North").locator(".network-fold").getAttribute("aria-expanded"), "true")
      if (action === "keys") {
        await target.and(page.locator(":focus")).waitFor({ timeout: 4000 })
        const status = "North is now " + (order.indexOf("North") + 1) + " of " + order.length + "."
        assert.deepEqual(await announcements(), [status])
      } else {
        assert.deepEqual(await announcements(), [], "clear the keyboard announcement after a pointer move")
      }
      await page.evaluate(() => Promise.allSettled(document.getAnimations().filter(a => a instanceof CSSTransition).map(a => a.finished)))
      results.push(order)
    }
    const fold = row("North").locator(".network-fold")
    const gesture = async (dx, dy, lift) => {
      const box = await fold.boundingBox()
      const x = box.x + box.width / 2
      const y = box.y + box.height / 2
      await page.mouse.move(x, y)
      await page.mouse.down()
      if (Math.abs(dy) > 20) await page.mouse.move(x, y + dy / 2)
      await page.mouse.move(x + dx, y + dy)
      assert.equal(await page.locator(".network-slot[data-lifted]").count(), lift, "drag threshold")
      await page.mouse.up()
    }
    await gesture(layout.dragSlackPx, 0, 0)
    assert.equal(await fold.getAttribute("aria-expanded"), "false", "click at threshold")
    await fold.click()
    const now = Date.now()
    await page.clock.install({ time: new Date(now) })
    await page.clock.pauseAt(new Date(now + 2000))
    await gesture(3, 3, 1)
    assert.equal(await fold.getAttribute("aria-expanded"), "true", "diagonal drag release")
    await page.mouse.down()
    await page.mouse.up()
    assert.equal(await fold.getAttribute("aria-expanded"), "false", "a fresh press immediately after a drag")
    await page.clock.resume()
    await fold.click()
    await row("North").locator(".network-menu").press("Alt+ArrowDown")
    await page.getByRole("menu").waitFor({timeout:2000})
    assert.deepEqual(await names.allTextContents(), ["North", "South"], "options open without reordering")
    await page.keyboard.press("Escape")
    await row("North").locator(".network-menu:focus").waitFor({ timeout: 3000 })
    await fold.press("Alt+Shift+ArrowDown")
    assert.deepEqual(await names.allTextContents(), ["North", "South"])
    assert.equal(await active.locator(".room-name").textContent(), "spruce", "next unread from the network header")
    await page.locator(".sidebar .room", { hasText: before }).click()
    await move("keys", ".network-fold", "Down")
    await move("keys", ".network-head", "Up")
    await move("drag", ".network-head", "Down")
    await move("drag", ".network-fold", "Up")
    const delayedRelease = async () => {
      await page.waitForTimeout(100)
      await fold.dispatchEvent("click", { detail: 1 })
      assert.equal(await fold.getAttribute("aria-expanded"), "true", "release click")
    }
    await delayedRelease()
    await fold.press("Space")
    assert.equal(await fold.getAttribute("aria-expanded"), "false", "keyboard after drag")
    await fold.click()
    assert.equal(await fold.getAttribute("aria-expanded"), "true", "new click after drag")
    await page.request.post(url + "/advance")
    await page.locator(".muted-head[aria-expanded=false]").waitFor()
    await gesture(0, 150, 1)
    await delayedRelease()
    assert.deepEqual(await names.allTextContents(), ["North", "South"], "drag onto hidden network")
    await move("keys", ".network-fold", "Down")
    await page.locator(".muted-head").click()
    await page.locator(".muted-head[aria-expanded=true]").waitFor({ timeout: 2000 })
    await row("South").locator(".network-fold").waitFor({ timeout: 2000 })
    await move("drag", ".network-fold", "Up")
    return results
  } finally {
    await browser.close()
  }
}

function networkStream() {
  const initial = { ...bothNetworks, buffers: networkChannels, preferences: { revision: 1, gatherMuted: false } }
  const stream = controlledStream([initial, north])
  const south = initial.networks[1]
  const read = id => ["/api/buffers/" + id + "/read", { upTo: head, readVersion: 0 }, { buffer: id, readUpTo: head, unread: 0, mentions: 0 }]
  const muted = (value, revision) => ({
    network: { ...south, muted: value, revision },
    buffers: initial.buffers.filter(b => b.network === south.id).map(b => ({ ...b, muted: value || !!b.muted, readUpTo: b.newest, unread: 0 })),
  })
  const acknowledgeRead = acknowledgeWrites(stream)
  return menuRequests((path, res) => {
    if (path !== "/api/buffers/7/messages") return stream(path, res)
    assert.equal(res.req.method, "GET")
    res.end(JSON.stringify({ head, messages: [{ ...messages.at(-1), buffer: 7, text: "Welcome to South" }], hasOlder: false, hasNewer: false }))
    return true
  }, [
    read(5), read(6),
    ["/api/networks/2/connected", { connected: false }, { ...south, phase: "stopped", revision: 2 }],
    ["/api/networks/2/connected", { connected: true }, { ...south, revision: 3 }],
    ["/api/networks/2/muted", { muted: true }, muted(true, 4)],
    ["/api/networks/2/muted", { muted: false }, muted(false, 5)],
  ], reply => {
    if ("readUpTo" in reply) {
      stream.emit("read", reply)
      acknowledgeRead()
    } else {
      stream.emit("network", reply.network ?? reply)
      for (const buffer of reply.buffers ?? []) stream.emit("buffer", buffer)
    }
  })
}

async function networkProblemDots(url) {
  const { browser, page } = await openHistory(url, ".sidebar .network-head")
  try {
    await page.evaluate(() => document.fonts.ready)
    const expectedDots = ["none", "problem", "busy", "busy", "busy", "off"]
    const expectedTooltips = [null, "Reconnecting: connection refused", "Connecting", "Signing in", "Joining channels", "Switched off"]
    const styles = []
    for (const [theme, scheme] of [["meridian", "dark"], ["meridian", "light"]]) {
      await switchTheme(page, theme, scheme)
      assert.equal(await page.locator(".sidebar .network-phase").count(), 0)
      const sidebarDots = await measureControls(page.locator(".sidebar .network-head .phase-dot"))
      const sidebarMeta = await page.locator(".sidebar .network-head").evaluateAll((heads) =>
        heads.map((head) => {
          const dot = head.querySelector(".phase-dot")
          const rect = dot.getBoundingClientRect()
          return {
            phase: head.dataset.phase,
            dot: dot.dataset.dot,
            title: head.getAttribute("title"),
            text: head.textContent.trim(),
            width: rect.width,
            height: rect.height,
          }
        }),
      )
      assert.equal(sidebarMeta.length, 6)
      assert.deepEqual(sidebarMeta.map((entry) => entry.dot), expectedDots)
      assert.deepEqual(sidebarMeta.map((entry) => entry.title), expectedTooltips)
      assert.deepEqual(sidebarMeta.map((entry) => entry.text), ["RReadyNet", "PProblemNet", "DDialNet", "AAuthNet", "JJoinNet", "OOffNet"])
      const size = sidebarDots[1].height
      for (const [index, entry] of sidebarMeta.entries()) {
        assert.ok(Math.abs(entry.width - size) < 0.2 && Math.abs(entry.height - size) < 0.2)
        assert.equal(sidebarDots[index].fill[3], entry.dot === "none" ? 0 : 1)
      }
      const panel = await openSettings(page, "networks")
      await panel.locator(".network-card").first().waitFor()
      const cardDots = await measureControls(panel.locator(".network-card .phase-dot"))
      const cardMeta = await panel.locator(".network-card").evaluateAll((cards) =>
        cards.map((card) => {
          const dot = card.querySelector(".phase-dot")
          const status = card.querySelector("p")
          const rect = dot.getBoundingClientRect()
          return {
            phase: card.dataset.phase,
            dot: dot.dataset.dot,
            title: status.getAttribute("title"),
            width: rect.width,
            height: rect.height,
            x: rect.x,
          }
        }),
      )
      assert.equal(cardMeta.length, 6)
      assert.deepEqual(cardMeta.map((entry) => entry.dot), expectedDots)
      assert.deepEqual(cardMeta.map((entry) => entry.title), expectedTooltips)
      assert.deepEqual(cardDots[1].fill, sidebarDots[1].fill)
      for (const [index, entry] of cardMeta.entries()) {
        assert.equal(cardDots[index].fill[3], entry.dot === "none" ? 0 : 1)
        assert.ok(Math.abs(entry.width - size) < 0.2 && Math.abs(entry.height - size) < 0.2)
        assert.ok(Math.abs(entry.x - cardMeta[0].x) < 0.2)
      }
      await dismissPanel(page, "settings")
      styles.push({
        theme,
        scheme,
        size,
        tooltips: expectedTooltips,
        sidebar: sidebarDots.map((dot) => dot.fill),
        settings: cardDots.map((dot) => dot.fill),
      })
    }
    return styles
  } finally {
    await browser.close()
  }
}

const pinMoves = [
  { name: "wren", label: "Move up", keys: true, id: 6, sent: { from: "pinned", to: "pinned", view: "mixed", before: 5 }, pinned: [3, 6, 5, 7] },
  { name: "lark", label: "Move up", id: 7, sent: { from: "pinned", to: "pinned", view: "mixed", before: 5 }, pinned: [3, 6, 7, 5] },
  { name: "wren", label: "Move down", keys: true, id: 6, sent: { from: "pinned", to: "pinned", view: "mixed", after: 7 }, pinned: [3, 7, 6, 5] },
  { name: "oak", label: "Move up", id: 9, sent: { from: "direct", to: "direct", view: "direct", visible: [8, 9], before: 8 }, direct: [9, 10, 8] },
  { name: "#help", label: "Move up", id: 5, sent: { from: "pinned", to: "pinned", view: "mixed", before: 6 }, notice: "The list changed. Try moving the conversation again." },
  { name: "wren", label: "Unpin conversation", keys: true, id: 6, sent: { from: "pinned", to: "direct", restore: true }, pinned: [3, 7, 5], direct: [9, 6, 10, 8] },
  { name: "wren", label: "Pin conversation", keys: true, id: 6, sent: { from: "direct", to: "pinned", restore: true }, pinned: [3, 7, 6, 5], direct: [9, 10, 8] },
  { name: "lark", label: "Unpin conversation", id: 7, sent: { from: "pinned", to: "direct", restore: true }, notice: "The list changed. Try unpinning the conversation again." },
  { name: "oak", label: "Pin conversation", id: 9, sent: { from: "direct", to: "pinned", restore: true }, notice: "The list changed. Try pinning the conversation again." },
]

function pinnedStream() {
  const networks = ["North", "South", "East"].map((name, i) => ({ ...north.networks[0], id: i + 1, name, muted: name === "East" }))
  const room = (id, network, name, extra) => ({ ...north.buffers[0], id, network, name, kind: name.startsWith("#") ? "channel" : "query", ...(id > 3 && { newest: 0, readUpTo: 0 }), ...extra })
  const features = ["mention-controls", "conversation-order", "conversation-pins"]
  const initial = {
    ...snapshot, networks, features, preferences: { revision: 1, gatherMuted: true },
    buffers: [
      room(3, 1, "#test", { pinned: true, position: 1 }), room(5, 1, "#help", { pinned: true, position: 2 }),
      room(6, 2, "wren", { pinned: true, position: 1 }), room(7, 3, "lark", { pinned: true, position: 1, newest: 4, unread: 4, mentions: 4 }),
      room(8, 1, "pine"), room(9, 2, "oak"), room(10, 3, "fir"),
    ],
    order: { pinned: [3, 5, 6, 7], channels: [], direct: [8, 10, 9] },
  }
  const older = { pinned: [5, 7, 6, 3], channels: [], direct: [9, 10, 8] }
  const stream = controlledStream([initial, emit => {
    emit("conversations-ordered", older)
    emit("buffers-ordered", { buffers: [5, 3], pinned: true })
  }, null, { ...initial, networks: networks.toReversed(), order: older }])
  const waiting = [...pinMoves]
  let order = initial.order
  const respond = (path, res) => {
    if (path === "/api/version") {
      res.end(JSON.stringify({ version: "dev", minimumClientVersion: "0.0.0", features }))
      return true
    }
    if (res.req.method !== "PUT") return stream(path, res)
    let body = ""
    res.req.on("data", chunk => { body += chunk })
    res.req.on("end", () => {
      const { id, sent, pinned, direct } = waiting.shift()
      assert.equal(path, "/api/buffers/" + id + "/place")
      assert.deepEqual(JSON.parse(body), sent)
      if (!pinned && !direct) {
        res.writeHead(409)
        return res.end('{"error":"the conversation list changed. Try moving it again"}')
      }
      res.writeHead(204)
      res.end()
      order = { ...order, ...(pinned && { pinned }), ...(direct && { direct }) }
      stream.emit("conversations-ordered", order)
      stream.emit("buffers-ordered", { buffers: id === 5 ? [5, 3] : [id], pinned: sent.to === "pinned" })
    })
    return true
  }
  return Object.assign(respond, { verify: () => assert.deepEqual(waiting, [], "Missing moves") })
}

async function mixedPins(url) {
  const { browser, page } = await openHistory(url, '.sidebar .room[aria-current="page"]')
  try {
    const names = (group) => page.locator(`.sidebar [data-group="${group}"] .room-name`).allTextContents()
    const row = (name) => page.locator(".sidebar .room", { hasText: name })
    const entries = page.locator('[role="menu"][data-state="open"] [role^="menuitem"]')
    const shown = async () => ({ pinned: await names("pinned"), direct: await names("direct") })
    const reaches = (group, list) => page.waitForFunction(([group, list]) =>
      [...document.querySelectorAll(`.sidebar [data-group="${group}"] .room-name`)].map(node => node.textContent).join() === list, [group, list.join()])
    const initial = await shown()
    assert.deepEqual(initial, { pinned: ["#test", "#help", "wren", "lark"], direct: ["pine", "oak"] })
    await row("lark").getByLabel("Muted").waitFor()
    assert.equal(await page.locator('[data-group="pinned"] .badge').count(), 0, "a muted pin stays quiet")
    const nameOf = { 3: "#test", 5: "#help", 6: "wren", 7: "lark", 8: "pine", 9: "oak" }
    const composer = page.locator(".composer textarea")
    await composer.fill("kept while moving")
    const steps = []
    for (const { name, label, keys, pinned, direct, notice } of pinMoves) {
      const room = row(name)
      if (keys) {
        await room.focus()
        await page.keyboard.press("Shift+F10")
      } else await room.click({ button: "right" })
      await entries.first().waitFor()
      const menu = await entries.allTextContents()
      const item = page.getByRole("menuitem", { name: label, exact: true })
      if (keys) await item.press("Enter")
      else await item.click()
      await entries.first().waitFor({ state: "detached" })
      if (pinned) await reaches("pinned", pinned.map(id => nameOf[id]))
      if (direct) await reaches("direct", direct.flatMap(id => nameOf[id] ?? []))
      if (notice) await page.getByText(notice).waitFor()
      if (keys) await room.and(page.locator(":focus")).waitFor({ timeout: 3000 })
      steps.push({ name, menu, notice, ...await shown() })
    }
    await page.locator(".muted-head").click()
    const quiet = page.locator(".sidebar .network", { hasText: "East" }).locator(".room-name")
    await quiet.first().waitFor()
    assert.deepEqual(await quiet.allTextContents(), ["fir"], "the Muted group leaves its pins in Pinned")
    await page.locator(".muted-head").click()
    await page.request.post(url + "/advance")
    await reaches("pinned", ["#help", "lark", "wren", "#test"])
    const older = await shown()
    await page.request.post(url + "/advance")
    await page.request.post(url + "/advance")
    await page.waitForFunction(() => document.querySelector(".sidebar .network-name")?.textContent === "South")
    assert.deepEqual(await shown(), older, "a reconnect and a new network order keep the pins")
    assert.equal(await composer.inputValue(), "kept while moving")
    return { initial, steps, older }
  } finally {
    await browser.close()
  }
}

const listNames = { 3: "#test", 5: "#help", 8: "pine", 9: "oak", 10: "fir", 11: "#den", 12: "#fern", 13: "#alder", 14: "#bay", 15: "ash", 16: "wren", 17: "North", 18: "South" }
const listCalls = [
  { path: "/api/buffers/5/place", body: { from: "channels", to: "channels", view: "network", network: 1, visible: [3, 5], before: 3 }, channels: [5, 11, 3, 12, 13] },
  { path: "/api/conversations/reset", body: { list: "channels", network: 1 }, channels: [11, 5, 3, 12, 13] },
  { path: "/api/conversations/reset", body: { list: "direct" }, direct: [10, 9, 8] },
  { path: "/api/buffers/8/place", body: { from: "direct", to: "direct", view: "direct", visible: [9, 8], before: 9 }, direct: [10, 8, 9] },
  { path: "/api/conversations/reset", body: { list: "channels", network: 2 } },
]

function listStream() {
  const networks = ["North", "South", "East"].map((name, i) => ({ ...north.networks[0], id: i + 1, name, muted: name === "East" }))
  const room = (id, network, extra) => ({ ...north.buffers[0], id, network, name: listNames[id], kind: listNames[id].startsWith("#") ? "channel" : "query", ...(id > 3 && { newest: 0, readUpTo: 0 }), ...extra })
  const buffers = [
    room(3, 1), room(5, 1, { newest: 2, unread: 2 }), room(11, 1), room(12, 2), room(13, 2),
    room(8, 1), room(9, 2), room(10, 3), room(16, 2, { pinned: true, position: 1 }),
    room(17, 1, { kind: "server" }), room(18, 2, { kind: "server" }),
  ]
  const arrivals = [room(14, 1), room(15, 2)]
  let order = { pinned: [16], channels: [3, 11, 5, 12, 13], direct: [8, 10, 9] }
  const features = ["mention-controls", "conversation-order", "conversation-reset"]
  const initial = { ...snapshot, networks, preferences: { revision: 1, gatherMuted: true }, buffers, order, features }
  const steps = [initial, emit => {
    order = { ...order, channels: [14, ...order.channels], direct: [...order.direct, 15] }
    emit("conversations-ordered", order)
    for (const buffer of arrivals) emit("buffer", buffer)
    emit("message", { id: head + 1, buffer: 9, nick: "oak", kind: "message", text: "a new line", ts: Date.now() })
  }, null, emit => emit("snapshot", { ...initial, buffers: [...buffers, ...arrivals], order }), emit => {
    for (const network of networks.filter(network => !network.muted)) emit("network", { ...network, muted: true })
  }]
  const stream = controlledStream(steps)
  const waiting = [...listCalls]
  const respond = (path, res) => {
    if (path === "/api/version") {
      res.end(JSON.stringify({ version: "dev", minimumClientVersion: "0.0.0", features }))
      return true
    }
    if (!path.endsWith("/place") && path !== "/api/conversations/reset") return stream(path, res)
    let raw = ""
    res.req.on("data", chunk => { raw += chunk })
    res.req.on("end", () => {
      const { path: expected, body, ...change } = waiting.shift() ?? assert.fail("Unexpected " + path + " " + raw)
      assert.equal(path, expected)
      assert.equal(res.req.method, path.endsWith("/place") ? "PUT" : "POST")
      assert.deepEqual(JSON.parse(raw), body)
      if (!change.channels && !change.direct) {
        res.writeHead(409)
        return res.end('{"error":"those conversations are no longer in the list"}')
      }
      res.writeHead(204)
      res.end()
      order = { ...order, ...change }
      stream.emit("conversations-ordered", order)
      if (change.channels) stream.emit("buffers-ordered", { buffers: change.channels.slice(0, 3), pinned: false })
    })
    return true
  }
  return Object.assign(respond, { verify: () => assert.deepEqual(waiting, [], "Missing requests") })
}

async function listOrders(url) {
  const { browser, page } = await openHistory(url, '.sidebar .room[aria-current="page"]')
  try {
    const network = (name) => page.locator(".sidebar .network", { has: page.locator(".network-name", { hasText: name }) })
    const head = (name) => network(name).locator(".network-row")
    const direct = page.locator('.sidebar [data-group="direct"]')
    const directOptions = direct.getByRole("button", { name: "Direct messages options" })
    const composer = page.locator(".composer textarea")
    const entries = page.locator('[role="menu"][data-state="open"] [role^="menuitem"]')
    const dialog = page.locator('[data-panel="reset-order"]')
    const focused = (control) => control.and(page.locator(":focus")).waitFor({ timeout: 3000 })
    const shown = async () => ({
      north: await network("North").locator(".tuck-row:not([inert]) .room-name").allTextContents(),
      south: await network("South").locator(".tuck-row:not([inert]) .room-name").allTextContents(),
      direct: await direct.locator(".tuck-row:not([inert]) .room-name").allTextContents(),
    })
    const reaches = async (wanted) => {
      let last
      for (let i = 0; i < 100; i++) {
        last = await shown()
        if (Object.entries(wanted).every(([key, list]) => last[key].join() === list.join())) return last
        await page.waitForTimeout(30)
      }
      assert.deepEqual(last, { ...last, ...wanted })
    }
    const keyboardMenu = async (control) => {
      await control.focus()
      await page.keyboard.press("Shift+F10")
      await entries.first().waitFor()
      return entries.allTextContents()
    }
    const choose = async (label) => {
      await page.getByRole("menuitem", { name: label, exact: true }).press("Enter")
      await entries.first().waitFor({ state: "detached" })
    }
    const sorting = (menu) => menu.find(label => label.includes("alphabetically"))
    const asked = async () => {
      await dialog.waitFor()
      assert.equal(await dialog.getAttribute("role"), "alertdialog")
      await focused(dialog.getByRole("button", { name: "Cancel", exact: true }))
    }
    const measured = async (trigger, label) => {
      await keyboardMenu(trigger)
      await choose(label)
      await asked()
      const widths = {}
      for (const width of [1280, 390]) {
        await page.setViewportSize({ width, height: 800 })
        await dialog.evaluate(async node => {
          await new Promise(requestAnimationFrame)
          await Promise.allSettled(node.getAnimations().map(animation => animation.finished))
        })
        widths[width] = await dialog.evaluate(node => {
          const boxes = {}
          const measure = (key, element) => {
            const { x, y, width, height } = element.getBoundingClientRect()
            boxes[key] = [x, y, width, height]
            return element.textContent
          }
          measure("reset-order", node)
          const title = measure("alert-title", node.querySelector("[data-slot=alert-dialog-title]"))
          const warning = measure("alert-warning", node.querySelector("[data-slot=alert-dialog-description]"))
          const buttons = Array.from(node.querySelectorAll("button"), (button, i) => measure(["cancel-reset", "confirm-reset"][i], button))
          return { boxes, title, warning, buttons }
        })
      }
      await page.setViewportSize({ width: 1280, height: 800 })
      await page.keyboard.press("Escape")
      await dialog.waitFor({ state: "detached" })
      return widths
    }
    const confirm = async () => {
      await dialog.getByRole("button").last().click()
      await dialog.waitFor({ state: "detached" })
    }

    await page.evaluate(() => document.fonts.ready)
    await composer.fill("kept while sorting")
    const initial = await reaches({ north: ["#test", "#den", "#help"], south: ["#fern", "#alder"], direct: ["pine", "oak"] })
    const heading = await direct.evaluate(node => Object.fromEntries([["direct-row", ".direct-row"], ["directClosed", ".list-label"], ["manage-direct-trigger", ".direct-options"]]
      .map(([key, selector]) => {
        const { x, y, width, height } = node.querySelector(selector).getBoundingClientRect()
        return [key, [x, y, width, height]]
      })))

    await network("North").locator(".network-fold").click()
    await reaches({ north: ["#test", "#help"] })
    const help = page.locator(".sidebar .room", { hasText: "#help" })
    const channelMenu = await keyboardMenu(help)
    await choose("Move up")
    await reaches({ north: ["#help", "#test"] })
    await focused(help)
    await network("North").locator(".network-fold").click()
    const moved = await reaches({ north: ["#help", "#den", "#test"] })

    const northHead = head("North").locator(".network-head")
    const networkLabels = await keyboardMenu(northHead)
    const channelReset = sorting(networkLabels)
    await choose(channelReset)
    await asked()
    await page.keyboard.press("Escape")
    await dialog.waitFor({ state: "detached" })
    await focused(northHead)
    const channels = await measured(northHead, channelReset)
    assert.deepEqual(await shown(), moved, "cancelling keeps the order")
    await head("North").getByRole("button", { name: "North options" }).click()
    await entries.first().waitFor()
    await choose(channelReset)
    await asked()
    await confirm()
    const sortedChannels = await reaches({ north: ["#den", "#help", "#test"], south: initial.south, direct: initial.direct })
    await focused(head("North").getByRole("button", { name: "North options" }))

    const title = direct.locator(".list-label")
    const arrow = await title.locator("svg").boundingBox()
    const pinArrow = await page.locator('.sidebar [data-group="pinned"] .list-label svg').boundingBox()
    assert.equal(arrow.x, pinArrow.x)
    const trigger = await directOptions.boundingBox()
    assert.ok(trigger.x + trigger.width <= arrow.x, "the options button leaves the arrow free")
    const directLabels = await keyboardMenu(title)
    const directReset = sorting(directLabels)
    await choose(directReset)
    await asked()
    await dialog.getByRole("button", { name: "Cancel", exact: true }).click()
    await dialog.waitFor({ state: "detached" })
    await focused(title)
    const chats = await measured(title, directReset)
    assert.deepEqual(await shown(), sortedChannels)
    await directOptions.click()
    await entries.first().waitFor()
    const sidebar = await page.locator(".sidebar").boundingBox()
    const menu = await page.locator('[role="menu"][data-state="open"]').boundingBox()
    assert.ok(menu.x >= sidebar.x && menu.x + menu.width <= sidebar.x + sidebar.width, "the menu fits in the sidebar")
    await choose(directReset)
    await asked()
    await confirm()
    const sortedDirect = await reaches({ north: sortedChannels.north, direct: ["oak", "pine"] })
    await focused(directOptions)
    const pine = page.locator(".sidebar .room", { hasText: "pine" })
    await keyboardMenu(pine)
    await choose("Move up")
    const movedAgain = await reaches({ north: sortedChannels.north, direct: ["pine", "oak"] })
    await focused(pine)

    await keyboardMenu(head("South").locator(".network-head"))
    await choose(channelReset)
    await asked()
    await dialog.getByRole("button").last().click()
    const refusal = await dialog.getByRole("alert").textContent()
    assert.deepEqual(await shown(), movedAgain, "a refused reset keeps the saved order")
    await page.keyboard.press("Escape")
    await dialog.waitFor({ state: "detached" })

    await advance(url)
    const arrived = await reaches({ north: ["#bay", "#den", "#help", "#test"], south: initial.south, direct: ["pine", "oak", "ash"] })
    await page.locator(".sidebar .room", { hasText: "oak" }).locator(".badge").waitFor()
    await advance(url)
    await advance(url)
    await page.locator(".sidebar .room", { hasText: "oak" }).locator(".badge").waitFor({ state: "detached" })
    assert.deepEqual(await shown(), arrived, "a reconnect keeps both orders")
    assert.deepEqual(await page.locator('.sidebar [data-group="pinned"] .room-name').allTextContents(), ["wren"])
    await advance(url)
    await page.locator(".sidebar .muted-group .network").first().waitFor({ state: "attached" })
    await direct.locator(".room").first().waitFor({ state: "detached" })
    assert.equal(await direct.getByRole("button", { name: "Direct messages", exact: true }).count(), 0)
    assert.deepEqual(await keyboardMenu(directOptions), directLabels)
    await choose(sorting(directLabels))
    await asked()
    await page.keyboard.press("Escape")
    await dialog.waitFor({ state: "detached" })
    await focused(directOptions)
    assert.equal(await composer.inputValue(), "kept while sorting")
    return { initial, heading, channelMenu, networkLabels, directLabels, channels, chats, moved, sortedChannels, sortedDirect, movedAgain, refusal, arrived }
  } finally {
    await browser.close()
  }
}

const chatNames = { 3: "#test", 8: "pine", 9: "oak", 10: "fir", 11: "ash", 12: "elm", 13: "alder", 14: "wren", 15: "cedar", 16: "birch", 17: "larch" }
const chatState = (id) => ({ id, newest: 0, historyVersion: 0, readUpTo: 0, readVersion: 0, unread: 0, mentions: 0, pinned: false, stateVersion: id })

function chatStream() {
  const networks = ["North", "South", "East"].map((name, i) => ({ ...north.networks[0], id: i + 1, name, muted: name === "East" }))
  const room = (id, network, extra) => ({ ...north.buffers[0], id, network, name: chatNames[id], kind: id === 3 ? "channel" : "query", ...(id > 3 && { newest: 0, readUpTo: 0, stateVersion: id }), ...extra })
  let buffers = [
    room(3, 1), room(8, 1), room(9, 2), room(10, 3), room(11, 1), room(12, 2), room(13, 2),
    room(14, 2, { pinned: true, position: 1 }), room(15, 1, { newest: 2, unread: 2 }), room(16, 1, { newest: 3, unread: 1, mentions: 1, muted: true }), room(17, 3),
  ]
  const order = { pinned: [14], channels: [3], direct: [8, 9, 10, 11, 12, 13, 15, 16, 17] }
  let features = ["mention-controls", "conversation-order", "conversation-reset", "conversation-close"]
  let last = head
  const initial = () => ({ ...snapshot, head: last, networks, preferences: { revision: 1, gatherMuted: true }, buffers, order, features })
  const change = (id, extra) => {
    buffers = buffers.map((entry) => entry.id === id ? { ...entry, ...extra } : entry)
    return buffers.find((entry) => entry.id === id)
  }
  const close = (id) => change(id, { closed: true, stateVersion: 100 + id })
  const steps = [emit => emit("snapshot", initial()), emit => {
    if (last > head) return emit("snapshot", initial())
    change(12, { newest: ++last, unread: 1 })
    emit("message", { id: last, buffer: 12, nick: "elm", kind: "message", text: "a new line", ts: Date.now() })
  }, null, emit => emit("snapshot", initial())]
  const stream = controlledStream(steps)
  const waiting = [[10, 12, 17], [11, 13]]
  let advances = 0
  const respond = (path, res) => {
    if (path === "/advance" && ++advances === 2) features = features.slice(0, 3)
    if (path === "/api/version") {
      res.end(JSON.stringify({ version: "dev", minimumClientVersion: "0.0.0", features }))
      return true
    }
    const page = /^\/api\/buffers\/(\d+)\/messages$/.exec(path)
    if (page && page[1] !== "3") {
      res.end(JSON.stringify({ head, messages: [], hasOlder: false, hasNewer: false }))
      return true
    }
    if (path !== "/api/conversations/close") return stream(path, res)
    let raw = ""
    res.req.on("data", chunk => { raw += chunk })
    res.req.on("end", () => {
      const ids = waiting.shift() ?? assert.fail("Unexpected " + raw)
      assert.equal(res.req.method, "POST")
      assert.deepEqual(JSON.parse(raw), { chats: ids.map(chatState) })
      if (!waiting.length) {
        close(11)
        res.writeHead(200, { "Content-Type": "application/json", "Content-Length": 100 })
        res.write("{")
        return setTimeout(() => res.destroy(), 50)
      }
      res.writeHead(200, { "Content-Type": "application/json" })
      res.end(JSON.stringify({ chats: ids.map(id => ({ id, outcome: id === 12 ? "changed" : "closed" })) }))
      for (const id of [10, 17]) stream.emit("buffer", close(id))
    })
    return true
  }
  return Object.assign(respond, { verify: () => assert.deepEqual(waiting, [], "Missing requests") })
}

const settledChats = (node) => node.evaluate(async element => {
  do {
    await new Promise(requestAnimationFrame)
    await Promise.allSettled(element.getAnimations({ subtree: true }).map(animation => animation.finished))
  } while (element.getBoundingClientRect().bottom > innerHeight)
})

const readChats = (page) => page.locator('[data-panel="chats"]').evaluate((node) => {
  const boxes = {}
  const box = (key, element) => {
    const { x, y, width, height } = element.getBoundingClientRect()
    boxes[key] = [x, y, width, height]
    return element.textContent
  }
  const read = (selector) => node.querySelector(selector)
  read(".sheet-body").scrollTop = 0
  box("panel-frame", node)
  box("chats-header", read(".sheet-head"))
  box("drawer", read(".sheet-body"))
  box("chats-footer", read(".sheet-foot"))
  for (const [key, selector] of [["chats-list", ".soju-list"], ["chats-filter", "[role=searchbox]"], ["chats-networks", ".moderate-reach"]]) {
    if (read(selector)) box(key, read(selector))
  }
  const title = box("panel-title", read(".sheet-title"))
  const hint = box("chats-hint", read(".setup-hint"))
  const hints = Array.from(node.querySelectorAll(".sheet-fields .setup-hint"), (line) => line.textContent)
  const networks = Array.from(node.querySelectorAll(".moderate-choice"), (option, index) => {
    box("network-" + index, option)
    return { label: option.textContent, checked: option.getAttribute("aria-checked") === "true" }
  })
  const find = read("[role=searchbox]").placeholder
  const [all, clear] = Array.from(node.querySelectorAll(".sheet-fields > div:not(.moderate-reach) button"), (button) => ({ label: button.textContent, disabled: button.disabled }))
  const submit = read("button[type=submit]")
  const rows = Array.from(node.querySelectorAll(".soju-network"), (row, index) => {
    box("row-" + index, row)
    const check = row.querySelector("button")
    return {
      name: row.querySelector(".soju-name").textContent,
      detail: Array.from(row.querySelectorAll(".soju-detail"), (line) => line.textContent),
      checked: check.getAttribute("aria-checked") === "true", disabled: check.disabled,
    }
  })
  return { boxes, title, hint, notes: hints.slice(1), find, networks, all, clear, rows, action: { label: submit.textContent, disabled: submit.disabled }, result: read("[role=status]").textContent }
})

async function chatWidths(page, node, read) {
  const widths = {}
  for (const width of [390, 1280]) {
    await page.setViewportSize({ width, height: 800 })
    await page.locator('[data-panel="chats"][data-slot="' + (width === 390 ? "drawer" : "dialog") + '-content"]').waitFor()
    await settledChats(node)
    widths[width] = await read(page)
  }
  return widths
}

const readClosePrompt = (page) => page.locator('[data-panel="close-chats"]').evaluate((node) => {
  const boxes = {}
  const box = (key, element) => {
    const { x, y, width, height } = element.getBoundingClientRect()
    boxes[key] = [x, y, width, height]
    return element.textContent
  }
  box("close-chats-prompt", node)
  const title = box("alert-title", node.querySelector("[data-slot=alert-dialog-title]"))
  const [warning, counts] = Array.from(node.querySelectorAll("[data-slot=alert-dialog-description] p"), (line, i) => box(["alert-warning", "close-chats-counts"][i], line))
  const check = node.querySelector(".form-check")
  const drafts = check && { label: box("close-drafts", check), checked: check.querySelector("button").getAttribute("aria-checked") === "true" }
  const footer = Array.from(node.querySelectorAll("[data-slot=alert-dialog-footer] button"))
  const buttons = footer.map((button, i) => box(["cancel-close-chats", "confirm-close-chats"][i], button))
  return { boxes, title, warning, counts, drafts, buttons, blocked: footer.at(-1).disabled }
})

async function manageChats(url) {
  const { browser, page } = await openHistory(url, '.sidebar .room[aria-current="page"]')
  try {
    const direct = page.locator('.sidebar [data-group="direct"]')
    const room = (name) => page.locator(".sidebar .room", { has: page.locator(".room-name", { hasText: name }) })
    const composer = page.locator(".composer textarea")
    const panel = page.locator('[data-panel="chats"]')
    const prompt = page.locator('[data-panel="close-chats"]')
    const focused = (control) => control.and(page.locator(":focus")).waitFor({ timeout: 3000 })
    const action = panel.locator("button[type=submit]")
    const choice = (name) => panel.getByRole("checkbox", { name: new RegExp("^" + name + " ") })
    const result = panel.getByRole("status")
    const openPrompt = async () => {
      await action.click()
      await prompt.waitFor()
      assert.equal(await prompt.getAttribute("role"), "alertdialog")
      await focused(prompt.getByRole("button", { name: "Cancel", exact: true }))
    }
    await page.evaluate(() => document.fonts.ready)
    await room("pine").click()
    await composer.fill("kept while closing")
    await room("oak").click()
    await page.waitForFunction(() => document.querySelector(".composer textarea")?.value === "")
    await direct.getByRole("button", { name: "Direct messages options" }).click()
    const command = page.getByRole("menuitem").first()
    const entry = await command.textContent()
    await command.click()
    await panel.waitFor()
    const initial = await chatWidths(page, panel, readChats)

    await choice("fir").focus()
    await page.keyboard.press("Space")
    await panel.getByRole("button", { name: "Clear selection" }).click()
    const cleared = await readChats(page)
    assert.deepEqual(cleared.rows, initial[1280].rows)
    await panel.getByRole("button", { name: /^Select all read/ }).click()
    for (const name of ["ash", "alder"]) await choice(name).click()
    const selected = await readChats(page)

    await openPrompt()
    const asked = await chatWidths(page, prompt, readClosePrompt)
    await page.keyboard.press("Escape")
    await prompt.waitFor({ state: "detached" })
    await panel.waitFor()
    await focused(action)
    assert.deepEqual((await readChats(page)).rows, selected.rows, "cancelling keeps the selection")
    await openPrompt()
    await advance(url)
    await prompt.getByText(/Unread: 1/).waitFor()
    const changed = await readClosePrompt(page)
    await prompt.getByRole("button").last().click()
    await prompt.waitFor({ state: "detached" })
    await result.filter({ hasText: "Closed 2" }).waitFor()
    await choice("fir").waitFor({ state: "detached" })
    await settledChats(panel)
    const closed = await chatWidths(page, panel, readChats)
    const detail = (shown, name) => shown.rows.find((row) => row.name === name).detail.at(-1)
    assert.equal(detail(closed[1280], "elm"), "Skipped · 1 unread")
    await page.keyboard.press("Escape")
    await panel.waitFor({ state: "detached" })
    await room("elm").locator(".badge").waitFor()

    await page.keyboard.press("Control+k")
    await page.keyboard.type("private chats")
    const jump = await page.locator('[data-panel="palette"] [role="option"]').first().textContent()
    await page.keyboard.press("Enter")
    await panel.waitFor()
    assert.equal(await result.textContent(), "")
    await panel.getByRole("button", { name: /^Select all read/ }).click()
    await openPrompt()
    await prompt.getByRole("button").last().click()
    await result.filter({ hasText: "Could not close" }).waitFor()
    await choice("ash").waitFor({ state: "detached" })
    const retried = await readChats(page)
    assert.equal(detail(retried, "alder"), "Not closed")
    await advance(url)
    await advance(url)
    await panel.waitFor({ state: "detached" })
    await direct.getByRole("button", { name: "Direct messages options" }).click()
    const older = await page.locator('[role="menu"][data-state="open"] [role^="menuitem"]').allTextContents()
    assert(!older.includes(entry), "an older server cannot close chats together")
    await page.keyboard.press("Escape")
    await room("pine").click()
    await page.waitForFunction(() => document.querySelector(".composer textarea")?.value === "kept while closing")
    return { entry, initial, selected, asked, changed, closed, jump, retried, older }
  } finally {
    await browser.close()
  }
}

const filteredChats = [
  { id: 8, network: 1, name: "Fiona", newest: 40, readUpTo: 40, newestAt: midnight },
  { id: 9, network: 2, name: "Fiona", newest: 41, readUpTo: 41, newestAt: midnight },
  { id: 10, network: 1, name: "fir", newest: 42, readUpTo: 42, newestAt: midnight - 1, pinned: true, muted: true },
  { id: 11, network: 2, name: "ash", pinned: true },
  { id: 12, network: 1, name: "elm" },
  { id: 13, network: 2, name: "alder", newest: 43, newestAt: midnight, unread: 2 },
  { id: 14, network: 1, name: "birch", newest: 44, newestAt: midnight, unread: 1, mentions: 1 },
  { id: 15, network: 2, name: "oak", newest: 45, readUpTo: 45, newestAt: midnight },
  { id: 16, network: 1, name: "pine", newest: 46, readUpTo: 46, newestAt: midnight },
].map((chat) => ({ kind: "query", newest: 0, readUpTo: 0, unread: 0, mentions: 0, stateVersion: chat.id, ...chat }))

function filterStream() {
  const networks = ["North", "South"].map((name, i) => ({ ...north.networks[0], id: i + 1, name }))
  const buffers = [
    { ...north.buffers[0], kind: "channel", name: "#test" },
    { ...north.buffers[0], id: 4, kind: "server", name: "North", newest: 0, readUpTo: 0 },
    ...filteredChats,
  ]
  const order = { pinned: [10, 11], channels: [3], direct: [8, 9, 12, 13, 14, 15, 16] }
  const features = ["mention-controls", "conversation-order", "conversation-reset", "conversation-close"]
  const chat = (id) => filteredChats.find((entry) => entry.id === id)
  const late = { id: head + 1, buffer: 9, nick: "Fiona", kind: "message", text: "One more thing", ts: midnight + 26 * 3_600_000 }
  const stream = controlledStream([
    { ...snapshot, networks, preferences: { revision: 1, gatherMuted: true }, buffers, order, features },
    emit => emit("message", late),
    emit => { for (const id of [10, 15]) emit("buffer", { ...chat(id), stateVersion: 200 + id }) },
  ])
  const chosen = [9, 8, 10, 13, 14, 15, 16]
  let closed = false
  const respond = (path, res) => {
    if (path === "/api/version") {
      res.end(JSON.stringify({ version: "dev", minimumClientVersion: "0.0.0", features }))
      return true
    }
    const page = /^\/api\/buffers\/(\d+)\/messages$/.exec(path)
    if (page && page[1] !== "3") {
      const { id, name, newest, newestAt } = chat(Number(page[1])) ?? { newest: 0 }
      const lines = newest ? [{ id: newest, buffer: id, nick: name, kind: "message", text: "Kept history", ts: newestAt }] : []
      res.end(JSON.stringify({ head, messages: lines, hasOlder: false, hasNewer: false }))
      return true
    }
    if (path !== "/api/conversations/close") return stream(path, res)
    let raw = ""
    res.req.on("data", chunk => { raw += chunk })
    res.req.on("end", () => {
      assert(!closed, "Unexpected " + raw)
      closed = true
      assert.deepEqual(JSON.parse(raw).chats, chosen.map((id) => {
        const { newest, readUpTo, unread, mentions, pinned = false } = chat(id)
        return { ...chatState(id), newest, readUpTo, unread, mentions, pinned }
      }), "Closing sends each chat as it was when the person chose it")
      res.writeHead(200, { "Content-Type": "application/json" })
      res.end(JSON.stringify({ chats: chosen.map(id => ({ id, outcome: id === 9 ? "changed" : "closed" })) }))
      for (const id of chosen.slice(1)) stream.emit("buffer", { ...chat(id), closed: true, unread: 0, mentions: 0, stateVersion: 100 + id })
    })
    return true
  }
  return Object.assign(respond, { verify: () => assert(closed, "Nothing was closed") })
}

async function filterChats(url) {
  const { browser, page } = await openHistory(url, '.sidebar .room[aria-current="page"]')
  try {
    const room = (name) => page.locator(".sidebar .room", { has: page.locator(".room-name", { hasText: name }) })
    const composer = page.locator(".composer textarea")
    const panel = page.locator('[data-panel="chats"]')
    const prompt = page.locator('[data-panel="close-chats"]')
    const focused = (control) => control.and(page.locator(":focus")).waitFor({ timeout: 3000 })
    const action = panel.locator("button[type=submit]")
    const filter = panel.getByRole("searchbox", { name: "Find a nickname" })
    const network = (name) => panel.getByRole("radio", { name, exact: true })
    const choice = (name) => panel.getByRole("checkbox", { name: new RegExp("^" + name + " ") })
    const names = (shown) => shown.rows.map((row) => row.name)
    const picked = (shown) => shown.rows.filter((row) => row.checked).map((row) => row.name)

    await page.evaluate(() => document.fonts.ready)
    await room("oak").click()
    await composer.fill("kept for oak")
    await room("pine").click()
    await page.waitForFunction(() => document.querySelector(".composer textarea")?.value === "")
    await page.locator('.sidebar [data-group="direct"]').getByRole("button", { name: "Direct messages options" }).click()
    await page.getByRole("menuitem").first().click()
    await panel.waitFor()
    const everything = await chatWidths(page, panel, readChats)
    assert.deepEqual(names(everything[1280]), ["fir", "ash", "Fiona", "Fiona", "elm", "alder", "birch", "oak", "pine"])
    assert.equal(everything[1280].rows.find((row) => row.name === "elm").detail[0], "North · No history")

    await filter.click()
    await page.keyboard.type("fio")
    await page.keyboard.press("Enter")
    await focused(filter)
    assert.equal(await prompt.count(), 0, "Enter in the filter asks nothing")
    const duplicates = await readChats(page)
    assert.deepEqual(duplicates.rows.map((row) => row.detail[0].split(" · ")[0]), ["North", "South"])
    await network("South").click()
    await choice("Fiona").click()
    const south = await readChats(page)
    assert.deepEqual([names(south), picked(south)], [["Fiona"], ["Fiona"]])

    await filter.fill("zzz")
    const none = await chatWidths(page, panel, readChats)
    assert.equal(none[1280].rows.length, 0)
    assert.equal(none[1280].action.label, "Close 1 chat")
    await network("All networks").click()
    await filter.fill("fi")
    await panel.getByRole("button", { name: /^Select all read/ }).click()
    const added = await readChats(page)
    assert.deepEqual(picked(added), ["Fiona", "Fiona"], "Select all read adds to the selection and leaves the pinned chat")
    await filter.fill("")
    for (const name of ["fir", "alder", "birch", "oak", "pine"]) await choice(name).click()
    const exceptions = await chatWidths(page, panel, readChats)
    assert.equal(exceptions[1280].action.label, "Close 7 chats")

    await advance(url)
    const before = exceptions[1280].rows[3].detail[0]
    await page.waitForFunction((before) => document.querySelectorAll('[data-panel="chats"] .soju-network')[3].querySelector(".soju-detail").textContent !== before, before)
    const arrived = await readChats(page)
    assert.deepEqual(picked(arrived), picked(exceptions[1280]))

    const openPrompt = async () => {
      await action.click()
      await focused(prompt.getByRole("button", { name: "Cancel", exact: true }))
    }
    const consent = prompt.getByRole("checkbox", { name: "Close 1 chat with a draft" })
    await openPrompt()
    const asked = await chatWidths(page, prompt, readClosePrompt)
    assert(asked[1280].blocked, "drafts need their own confirmation")
    await consent.click()
    const accepted = await readClosePrompt(page)
    assert.deepEqual([accepted.drafts.checked, accepted.blocked], [true, false])
    await page.keyboard.press("Escape")
    await prompt.waitFor({ state: "detached" })
    await focused(action)
    await openPrompt()
    assert((await readClosePrompt(page)).blocked, "cancelling forgets the confirmed draft")
    await consent.click()
    await prompt.getByRole("button").last().click()
    await panel.getByRole("status").filter({ hasText: "Closed 6" }).waitFor()
    await choice("pine").waitFor({ state: "detached" })
    await settledChats(panel)
    const closed = await chatWidths(page, panel, readChats)
    assert.deepEqual(names(closed[1280]), ["ash", "Fiona", "elm"])
    const next = await page.locator(".stage-title h1").textContent()
    await advance(url)
    await choice("oak").waitFor()
    const reopened = await readChats(page)
    assert.deepEqual(names(reopened), ["fir", "ash", "Fiona", "elm", "oak"])
    await page.keyboard.press("Escape")
    await panel.waitFor({ state: "detached" })
    await room("oak").click()
    await page.waitForFunction(() => document.querySelector(".composer textarea")?.value === "kept for oak")
    await page.locator('.row[data-row="m45"]').waitFor()
    return { everything, duplicates, south, none, added, exceptions, arrived, asked, accepted, closed, next, reopened }
  } finally {
    await browser.close()
  }
}

async function readNetwork(url) {
  const { browser, page } = await openHistory(url, '.sidebar .room[aria-current="page"]', "darcula")
  try {
    const row = (name) => page.locator(".sidebar .network-row", { hasText: name })
    const entries = page.locator('[role="menu"][data-state="open"] [role^="menuitem"]')
    const menu = async (name) => {
      await row(name).click({ button: "right" })
      await entries.first().waitFor()
      return entries.allTextContents()
    }
    const choose = async (label) => {
      await page.getByRole("menuitem", { name: label, exact: true }).click()
      await entries.first().waitFor({ state: "detached" })
    }
    await page.evaluate(() => document.fonts.ready)
    const keyboardMenu = async (control) => {
      await control.focus()
      await page.keyboard.press("Shift+F10")
      await entries.first().waitFor()
      const labels = await entries.allTextContents()
      await page.keyboard.press("Escape")
      await entries.first().waitFor({ state: "detached" })
      await control.and(page.locator(":focus")).waitFor({ timeout: 3000 })
      return labels
    }
    const room = page.locator(".sidebar .room", { hasText: "cedar" })
    const roomActions = await keyboardMenu(room)
    const south = row("South")
    const header = south.locator(".network-head")
    await header.focus()
    const focused = await south.evaluate((node) => ({
      grip: Number(getComputedStyle(node.querySelector(".network-grip")).opacity),
      options: Number(getComputedStyle(node.querySelector(".network-menu")).opacity),
    }))
    assert.deepEqual(focused, { grip: 0, options: 1 })
    const keyboard = await keyboardMenu(header)
    assert.deepEqual(await keyboardMenu(south.locator(".network-fold")), keyboard)
    const before = await menu("South")
    assert.deepEqual(keyboard, before)
    await entries.first().hover()
    const style = await entries.first().evaluate((item) => {
      const menu = item.closest('[role="menu"]')
      const probe = document.body.appendChild(document.createElement("span"))
      const lab = (color) => {
        probe.style.color = "oklab(from " + color + " l a b / alpha)"
        const [l, a, b, alpha = 1] = getComputedStyle(probe).color.slice(6, -1).split(/(?: \/ | )/).map(Number)
        return [l, a, b, alpha]
      }
      const style = {
        height: menu.getBoundingClientRect().height,
        radius: parseFloat(getComputedStyle(menu).borderRadius),
        rowRadius: parseFloat(getComputedStyle(item).borderRadius),
        divider: lab(getComputedStyle(menu.querySelector('[role="separator"]')).backgroundColor),
        icon: lab(getComputedStyle(item.nextElementSibling.querySelector("svg")).color),
        highlight: lab(getComputedStyle(item).backgroundColor),
      }
      probe.remove()
      return style
    })
    const reads = Promise.all([5, 6].map(id => page.waitForResponse(r => r.url().endsWith("/api/buffers/" + id + "/read"))))
    await choose("Mark all as read")
    assert.ok((await reads).every(response => response.ok()))
    const after = await menu("South")
    assert.deepEqual(after, before.filter((text) => text !== "Mark all as read"))
    await choose("Collapse channels")
    await room.waitFor({ state: "hidden" })
    const folded = await menu("South")
    await choose("Expand channels")
    await room.waitFor()
    assert.ok((await menu("North")).includes("Mark all as read"))
    await page.keyboard.press("Escape")
    await entries.first().waitFor({ state: "detached" })
    const changes = []
    assert.deepEqual(await menu("South"), after)
    for (const [label, next, endpoint] of [
      ["Disconnect", "Connect", "connected"], ["Connect", "Disconnect", "connected"],
      ["Mute South", "Unmute South", "muted"], ["Unmute South", "Mute South", "muted"],
    ]) {
      const updated = page.waitForResponse(r => r.url().endsWith("/api/networks/2/" + endpoint))
      await choose(label)
      assert.ok((await updated).ok())
      const muted = label === "Mute South"
      await room.and(page.locator(muted ? "[data-muted]" : ":not([data-muted])")).waitFor({ timeout: 3000 })
      assert.equal(await page.locator(".sidebar .room[data-muted]", { hasText: "elm" }).count(), 1)
      const actions = await menu("South")
      assert.deepEqual(actions, after.map(item => item === label ? next : item))
      assert.equal(await page.locator(".stage-title h1").textContent(), "maple")
      changes.push({ actions, muted })
    }
    await choose("Open server messages")
    await page.locator(".row .text", { hasText: "Welcome to South" }).waitFor()
    assert.equal(await page.locator(".stage-title h1").textContent(), "South")
    await menu("South")
    await advance(url)
    await row("South").waitFor({ state: "detached" })
    await entries.first().waitFor({ state: "detached" })
    return { before, after, folded, style, focused, roomActions, changes }
  } finally {
    await browser.close()
  }
}

function relayHistory() {
  const line = (enabled) => ({
    ...messages.at(-1),
    ...(enabled ? { nick: "ivy", via: "Bridge", text: "hello" } : { nick: "Bridge", text: "[ivy] hello" }),
  })
  let stream
  let enabled = false
  return async (req, res, path) => {
    if (path === "/api/events") {
      stream = res
      res.writeHead(200, { "Content-Type": "text/event-stream" })
      const buffer = { ...snapshot.buffers[0], kind: "channel", name: "#test", unread: 0, readUpTo: head }
      res.write("event: snapshot\ndata: " + JSON.stringify({ ...snapshot, buffers: [buffer] }) + "\n\n")
    } else if (path === "/api/buffers/3/messages") {
      res.end(JSON.stringify({ head, messages: [messages.at(-2), line(enabled)], hasOlder: false, hasNewer: false }))
    } else if (path === "/api/buffers/3/relays" || path === "/advance") {
      if (path !== "/advance") {
        let raw = ""
        for await (const chunk of req) raw += chunk
        assert.equal(req.method, "PUT")
        assert.deepEqual(JSON.parse(raw), { nick: "Bridge", relay: !enabled })
      }
      enabled = !enabled
      const update = { buffer: 3, messages: [line(enabled)] }
      stream.write("event: revised\ndata: " + JSON.stringify(update) + "\n\n")
      res.writeHead(204)
      res.end()
    } else {
      res.end(JSON.stringify({ members: [], may: [] }))
    }
  }
}

let relay
async function measureRelay(url) {
  const { browser, page } = await openHistory(url, '.row[data-row="m84"] .nick')
  try {
    const menu = page.getByRole("menuitem")
    const author = page.locator('.row[data-row="m84"] .nick')
    const result = []
    for (const nick of ["Bridge", "ivy"]) {
      await author.filter({ hasText: nick }).waitFor()
      await author.click()
      assert.equal(await page.getByRole("dialog").count(), 0)
      assert.equal(await page.getByRole("menu").count(), 0)
      const bar = page.locator('[data-row="m84"] .row-actions')
      const buttons = await bar.locator("button:not(.message-more)").evaluateAll((rows) => rows.map((row) => row.title))
      assert.equal(buttons.length, 2)
      await bar.getByRole("button", { name: "More message actions" }).click()
      await menu.first().waitFor()
      buttons.push(...await menu.allTextContents())
      assert.deepEqual(buttons.slice(2), ["Bookmark message", "Copy message link", "Mark as unread"])
      await page.keyboard.press("Escape")
      await menu.first().waitFor({ state: "hidden" })
      await author.click({ button: "right" })
      const relayItem = menu.filter({ hasText: "relay" })
      await relayItem.waitFor()
      const choices = await menu.allTextContents()
      assert.deepEqual(choices.slice(0, -1), nick === "ivy" ? [] : nickMenuLabels)
      result.push(await relayItem.evaluate((entry, buttons) => ({
        actions: [...buttons, entry.textContent],
        label: entry.textContent,
        height: entry.getBoundingClientRect().height,
        icon: entry.querySelector("svg").getBoundingClientRect().width,
      }), buttons))
      await relayItem.click()
      await relayItem.waitFor({ state: "detached" })
    }
    await page.locator('.row[data-row="m84"] .text', { hasText: "[ivy] hello" }).waitFor()
    return result
  } finally {
    await browser.close()
  }
}

let settingsReads = 0
let historyLines = messages
let delayed
let roster
let may = []
let stageStream
let failure
const fileHost = "https://files.example.test/pub/"
const movedHost = "https://moved.example.test/pub/"
let uploadLimit = 0
let uploadBase = fileHost
let uploads = []
const cleaned = []
let heldUpload
let cancelledUpload

async function takeUpload(req, res) {
  const query = new URL(req.url, "http://fixture").searchParams
  const name = query.get("name")
  const approved = query.get("readBase")
  assert.equal(query.get("configuration"), approved === fileHost ? "first" : "second")
  if (approved !== uploadBase) {
    assert.equal(approved, fileHost)
    assert.equal(uploadBase, movedHost)
    assert.equal(name, "panel-cases.json")
    res.writeHead(409, { "Content-Type": "application/json" })
    return res.end(JSON.stringify({ code: "destination_changed" }))
  }
  const chunks = []
  for await (const chunk of req) chunks.push(chunk)
  const bytes = Buffer.concat(chunks)
  const size = bytes.length
  if (uploadBase === movedHost) assert.deepEqual(bytes, readFileSync(new URL("./panel-cases.json", import.meta.url)))
  if (name === "image.png") assert.deepEqual(bytes, readFileSync(new URL("../public/icon-192.png", import.meta.url)))
  if (name === "clip.mov") assert.equal(bytes.toString(), "original video")
  if (req.headers["content-type"]?.startsWith("image/")) {
    assert.match(name, /^[a-f0-9-]{36}\.(png|webp|jpeg)$/)
    const format = name.split(".").at(-1)
    assert.equal(req.headers["content-type"], "image/" + format)
    if (format === "png") {
      assert.equal(bytes.toString("ascii", 1, 4), "PNG")
      assert(!bytes.includes("eXIf") && !bytes.includes("iCCP") && !bytes.includes("cICP"))
    } else if (format === "jpeg") {
      assert.equal(bytes.readUInt16BE(), 0xffd8)
      assert.equal(bytes.readUInt16BE(bytes.length - 2), 0xffd9)
      assert(!bytes.includes("Exif") && !bytes.includes("Photoshop") && !bytes.includes("xmpmeta"))
    } else {
      assert.equal(bytes.toString("ascii", 8, 12), "WEBP")
      assert(bytes.includes("VP8 "))
    }
    assert(size <= uploadLimit)
    cleaned.push({ format, bytes })
  } else uploads.push({ name, size, type: req.headers["content-type"], requestedWith: req.headers["x-requested-with"] })
  if (name === "browser.mjs") {
    res.once("close", cancelledUpload.closed.resolve)
    cancelledUpload.received.resolve()
    return
  }
  if (name === "notices.mjs") await new Promise(resolve => heldUpload.resolve(resolve))
  res.setHeader("Content-Type", "application/json")
  if (name === "calendar.json" && uploads.filter(item => item.name === name).length !== 2) {
    res.writeHead(201)
    return res.end("{")
  }
  const saved = name.replaceAll(" ", "-")
  res.writeHead(201)
  res.end(JSON.stringify({ url: uploadBase + "uploads/k3wq9d2mzp7abc5x/" + encodeURIComponent(saved), name: saved, size }))
}

async function checkDisplayP3(images) {
  const { browser, page } = await openPage(undefined, {}, { url: "data:text/html,<canvas></canvas>", ready: "canvas", signedIn: false })
  try {
    for (const { format, bytes } of images) {
      const sample = await page.evaluate(async data => {
        const image = await createImageBitmap(new Blob([Uint8Array.fromBase64(data)]))
        const ctx = document.querySelector("canvas").getContext("2d", { colorSpace: "srgb" })
        ctx.drawImage(image, -310, -360)
        return { width: image.width, height: image.height, green: [...ctx.getImageData(0, 0, 1, 1).data] }
      }, bytes.toString("base64"))
      assert.equal(sample.width, 640)
      assert.equal(sample.height, 480)
      const srgb = [0, 203, 11, 255]
      assert(sample.green.every((value, i) => Math.abs(value - srgb[i]) <= 3), format + " green swatch " + sample.green)
    }
  } finally {
    await browser.close()
  }
}

function uploadStream(start) {
  uploadBase = fileHost
  const stream = controlledStream([start])
  const held = heldUpload = Promise.withResolvers()
  const cancel = cancelledUpload = { received: Promise.withResolvers(), closed: Promise.withResolvers() }
  const network = start.networks[0]
  let revision = network.revision
  const phase = phase => Promise.resolve(() => stream.emit("network", { ...network, phase, revision: ++revision }))
  const steps = [
    phase("stopped"), phase("ready"),
    cancel.received.promise, phase("stopped"), cancel.closed.promise, phase("ready"),
    held.promise, Promise.resolve(() => { uploadBase = movedHost }), Promise.resolve(() => { uploadBase = "chat" }),
  ]
  return (path, res) => {
    if (res.req.method === "POST") assert(!path.endsWith("/messages"), "an attachment sent a chat message")
    if (path !== "/advance") return stream(path, res)
    void steps.shift().then(release => {
      release?.()
      res.writeHead(204)
      res.end()
    })
    return true
  }
}

const server = createServer(serveActivity)

function serveActivity(req, res) {
  const path = req.url.split("?")[0].replace(/^\/other(?=\/api\/)/, "")
  if (path === "/api/uploads" && req.method === "POST") return void takeUpload(req, res)
  if (path === "/empty/api/auth/me") {
    res.writeHead(401)
    return res.end('{"error":"Sign in again."}')
  }
  if (path === "/empty/api/auth/check-setup") return res.end(JSON.stringify({ setupRequired: true }))
  if (relay && ["/advance", "/api/events", "/api/buffers/3/messages", "/api/buffers/3/members", "/api/buffers/3/relays"].includes(path)) {
    return relay(req, res, path)
  }
  if (delayed && req.method === "POST" && (path === "/advance" || path === "/api/buffers/3/messages")) return delayed(req, res)
  if (stageStream?.(path, res)) return
  if (path === "/api/events") {
    res.writeHead(200, { "Content-Type": "text/event-stream" })
    res.write("event: snapshot\ndata: " + JSON.stringify(failure ? rooms : snapshot) + "\n\n")
    return
  }
  res.setHeader("Content-Type", "application/json")
  if (failure && (path === "/advance" || path.endsWith("/messages"))) return failure(req, res)
  switch (path) {
    case "/api/auth/me": {
      const localHosting = uploadLimit > 0 ? { status: "enabled", readBase: uploadBase, configuration: uploadBase === fileHost ? "first" : "second", limit: uploadLimit } : { status: "disabled", limit: 0 }
      return res.end(JSON.stringify({ username: "fox", uploadLimit, localHosting }))
    }
    case "/api/preferences":
    case "/api/buffers/3/previews":
    case "/api/buffers/4/previews": return saveSetting(req, res, path)
    case "/api/buffers/3/preview": return res.end(JSON.stringify({ link: previewLink, site: "example.invalid", kind: "page", title: "A local preview" }))
    case "/api/buffers/3/muted":
      res.writeHead(503)
      return res.end('{"error":"Unavailable"}')
    case "/api/buffers/3/settings": {
      const locked = ++settingsReads === 2
      return res.end(JSON.stringify({ settings: { topicLock: locked, moderated: locked, lists: [{ name: "bans", entries: [] }] }, may: locked ? [] : ["topicLock", "moderated", "limit", "key"] }))
    }
    case "/api/buffers/3/members": return res.end(JSON.stringify({ members: roster ?? [{ nick: "ash" }, { nick: "birch" }, { nick: "fir" }], may }))
    case "/api/buffers/3/messages": return res.end(JSON.stringify({ head, messages: historyLines, hasOlder: false, hasNewer: false }))
    case "/api/messages/83/reply-plan": return res.end(JSON.stringify({ prefix: "", quoted: false }))
    case "/api/messages/84/reply-plan": return res.end(JSON.stringify({ prefix: "maple: ", quoted: false }))
    case "/api/buffers/4/messages": return res.end(JSON.stringify({ head, messages: [], hasOlder: false, hasNewer: false }))
    case "/api/buffers/4/read": return res.end(JSON.stringify({ buffer: 4, readUpTo: 103, unread: 0, mentions: 0 }))
    case "/api/buffers/5/read":
    case "/api/buffers/6/read":
      return res.end(JSON.stringify({ buffer: Number(path.split("/")[3]), readUpTo: head, unread: 0, mentions: 0 }))
    case "/api/buffers/3/read": return res.end(JSON.stringify({ buffer: 3, readUpTo: head, unread: 0, mentions: 0 }))
    case "/api/storage": return res.end(JSON.stringify({
      revision: 0, default: { days: 0, count: 0, includeEarlier: false },
      fileBytes: 4096, databaseBytes: 4096, walBytes: 0, reusableBytes: 0,
      expired: 0, paused: false, lastCheck: 0, networks: [], rooms: [],
    }))
    case "/api/search": return res.end(JSON.stringify({ query: { terms: [], mentions: true }, hits: [], empty: true }))
    case "/api/presets": return res.end(JSON.stringify({
      source: "fixture",
      presets: Array.from({ length: 20 }, (_, i) => ({
        id: "fixture-" + i, name: "Fixture " + i, network: "Network " + i, address: "irc.example.test", tls: true, announce: [],
        keyPage: previewLink,
        fields: [{ name: "invite_command", label: "Invite", default: "Bot join IRCKEY", fill: ["IRCKEY"], required: true, secret: true }],
      })),
      custom: { id: "custom", name: "Another network", network: "Any IRC server", address: "", tls: true, fields: [], announce: [] },
    }))
    case "/api/mention-words": return res.end('{"words":[]}')
    case "/api/version": return res.end(JSON.stringify({ version: "dev", minimumClientVersion: "0.0.0", features: ["mention-controls"] }))
    default: res.writeHead(404); res.end("{}")
  }
}

function openHistory(url, ready, theme = "meridian", options = {}) {
  return openPage(undefined, { reducedMotion: "reduce", ...options }, {
    url, signedIn: false, ready, look: { theme, mode: "dark" }, account: { username: "fox", id: null },
    prepare: async (context) => {
      await context.route("**/*", (route) => {
        const request = new URL(route.request().url())
        if (request.origin !== url) return route.abort()
        if (request.pathname.startsWith("/api/")) return route.continue()
        const asset = request.pathname === "/" ? "/index.html" : request.pathname
        return route.fulfill({ path: fileURLToPath(new URL("../dist" + asset, import.meta.url)) })
      })
    },
  })
}

const newerText = "Storage settings did not load. Update or reload blabbrr to use them."
const newerLines = [
  ...messages.slice(-8, -3),
  { ...messages[81], kind: "poll", text: "Lunch at noon?" },
  { ...messages[82], nick: "elm", role: "helper", reply: { to: 7, nick: "maple", snippet: "Line 7", certainty: "likely" } },
  { ...messages[83], text: "Notes at " + previewLink },
]

function newerStream() {
  const thread = { id: 9, network: 1, kind: "thread", name: "quiet corner", readUpTo: 0, newest: head, unread: 4, mentions: 2 }
  const moved = { ...north.buffers[0], id: 8, kind: "channel", name: "#zone" }
  const photos = {
    version: { id: "p", configuration: "first", credential: "one" }, service: "chibisafe", name: "Photos", allowed: true,
    uploadBase: "https://put.example.invalid/", readBase: "https://read.example.invalid/", credential: "vaulted",
  }
  const uploads = destination => ({ services: ["chibisafe"], destinations: [destination], default: "" })
  const features = ["soju-history", "soju-move", "soju-setup", "time-travel"]
  const stream = controlledStream([{
    head, features, uploads: uploads(photos), preferences: { revision: 1, statusMessages: "digest", linkPreviews: true },
    networks: [...snapshot.networks, { id: 2, name: "South", nick: "fox", phase: "paused", detail: "Connection refused", revision: 1 }],
    buffers: [{ ...north.buffers[0], kind: "channel", name: "#test" }, thread, moved, north.buffers[1]],
  }, emit => {
    emit("buffer", { ...moved, kind: "thread" })
    emit("buffer", { ...thread, newest: head + 1, unread: 5 })
    emit("message", { ...messages[83], id: head + 1, buffer: thread.id, text: "Not for this client", highlight: true })
    emit("upload-destinations", uploads({ ...photos, version: { by: "a newer server" } }))
    emit("message", { ...messages[83], id: head + 2, text: "Still here" })
  }])
  const answers = {
    "/api/auth/me": { username: "fox", mode: "passkey", method: "passkey", uploadLimit: 1024, localHosting: { status: "enabled", readBase: "chat", configuration: "first", limit: 1024 } },
    "/api/buffers/3/members": { members: [{ nick: "elm", role: "helper" }, { nick: "maple", role: "op" }] },
    "/api/buffers/3/preview": { link: previewLink, site: "example.invalid", kind: "video", title: "A newer card" },
    "/api/networks/1": {
      id: 1, name: "North", address: "irc.example.invalid:6697", tls: true, nick: "fox", account: "fox", connected: true,
      hasAccountPassword: true, hasServerPassword: false, accountPasswordState: "vaulted", serverPasswordState: "none",
    },
    "/api/version": { version: "dev", minimumClientVersion: "1.0.0", features },
    "/api/soju/preview": { networks: [{
      soju: "7", state: "resting", network: 0, name: "Harbor", address: "irc.example.invalid:6697", tls: true, nick: "fox", username: "fox", realname: "",
      login: "token", paused: false, history: "archived", complete: true,
      channels: [{ name: "#dock", state: "archived", detached: false, hidden: false, join: true, inviteOnly: false, key: "none", checked: true }],
    }] },
    "/api/search": { query: { terms: ["line"] }, hits: [{ ...messages[78], buffer: thread.id, text: "Line in a thread" }, messages[79], { ...messages[77], buffer: moved.id, text: "Line in #zone" }], empty: false },
    "/api/storage": {
      revision: 0, default: { days: 0, count: 0, includeEarlier: false }, pressure: "tight",
      fileBytes: 4096, databaseBytes: 4096, walBytes: 0, reusableBytes: 0, expired: 0, paused: false, lastCheck: 0, networks: [], rooms: [],
    },
  }
  let previews = 0
  const respond = (path, res) => {
    if (path === "/api/buffers/3/preview") previews++
    if (!answers[path]) return stream(path, res)
    res.setHeader("Content-Type", "application/json")
    res.end(JSON.stringify(answers[path]))
    return true
  }
  respond.verify = () => assert(previews > 0, "Never asked for the link preview")
  return respond
}

async function newerServer(url) {
  const { browser, page } = await openHistory(url, '[data-row="m84"]')
  try {
    const rooms = () => page.locator(".sidebar .room").evaluateAll(items => items.map(item => item.querySelector(".room-name").textContent).sort())
    const names = await rooms()
    assert.deepEqual(names, ["#test", "#zone", "spruce"])
    const network = page.locator(".sidebar .network-head", { hasText: "South" })
    const waiting = await network.getAttribute("title")
    assert.equal(waiting, "Reconnecting: Connection refused")
    assert.equal(await page.locator('[data-row="m82"]').getAttribute("data-kind"), "notice")
    assert.equal(await page.locator('[data-row="m83"] .reply-snippet').textContent(), "Line 7")
    assert.equal(await page.locator('[data-row="m84"]').getByRole("link").getAttribute("href"), previewLink)
    const attach = page.getByRole("button", { name: "Attach a file" })
    await attach.waitFor()
    const settings = await openSettings(page, "uploads")
    const destinations = settings.getByRole("region", { name: "Destinations", exact: true })
    const photos = "Chibisafe · Replace unreadable key"
    await destinations.getByText(photos).waitFor()
    await dismissPanel(page, "settings")

    await page.locator(".sidebar .network-head", { hasText: "North" }).locator("xpath=..").click({ button: "right" })
    await page.getByRole("menuitem", { name: "Edit network" }).click()
    const password = page.locator('[data-panel="edit-network"]').getByPlaceholder("Unreadable. Retype it.")
    await password.waitFor()
    assert.equal(await password.count(), 1)
    await dismissPanel(page, "edit-network")

    await page.locator(".add-network").click()
    const setup = page.locator('[data-panel="setup"]')
    await setup.getByRole("button", { name: /^Import from soju/ }).click()
    for (const [name, value] of [["Server", "soju.example.invalid"], ["Username", "fox"], ["Password", "temporary"]]) {
      await setup.getByLabel(name, { exact: true }).fill(value)
    }
    await setup.getByRole("button", { name: "Find networks" }).click()
    await setup.getByRole("radio", { name: "Move to blabbrr" }).click()
    await setup.locator("summary", { hasText: "Channels and invites" }).click()
    const dock = await setup.locator("label", { hasText: "#dock" }).innerText()
    assert.equal(dock, "#dock · Unknown")
    await dismissPanel(page, "setup")

    await page.keyboard.press("Control+f")
    const input = page.getByRole("searchbox", { name: "Search history" })
    await input.fill("line")
    const hit = page.locator(".hit-text")
    await hit.first().waitFor()
    const found = await hit.allTextContents()
    assert.deepEqual(found, ["Line 80", "Line in #zone"])
    await advance(url)
    await page.locator('[data-row="m86"]').waitFor()
    const hits = await hit.allTextContents()
    assert.deepEqual(hits, ["Line 80"])
    await dismissPanel(page, "search")
    const left = await rooms()
    assert.deepEqual(left, ["#test", "spruce"])
    await attach.waitFor({ state: "detached" })
    assert.equal(await page.getByText("Not for this client").count(), 0)
    assert.equal(await page.locator("[data-sonner-toast]").count(), 0)

    await openSettings(page, "account")
    const account = await settings.locator(".settings-section[data-section='account'] .settings-hint").textContent()
    assert.equal(account, "You are signed in as fox.")
    assert.equal(await settings.locator(".account-form").count(), 0)
    await openSettings(page, "uploads")
    const uploads = await destinations.locator(".settings-hint").textContent()
    assert.equal(uploads, "Uploads are off. Update or reload blabbrr to read your destinations.")
    assert.equal(await destinations.getByRole("button").count(), 0)
    await openSettings(page, "storage")
    const history = settings.locator(".storage-settings")
    await history.getByText(newerText).waitFor()
    const storage = await history.getByRole("status").textContent()
    assert.equal(storage, newerText)
    assert.equal(await history.getByRole("button").count(), 0)
    await dismissPanel(page, "settings")
    await page.locator('[data-row="m86"]').waitFor()
    assert.equal(await page.locator(".link-preview").count(), 0)
    return { names, left, photos, dock, waiting, found, hits, account, uploads, storage }
  } finally {
    await browser.close()
  }
}

function deviceStream(unreadChannel) {
  const stream = controlledStream([unreadChannel])
  const changes = [Promise.withResolvers(), Promise.withResolvers()]
  let submitted = 0
  let answered = 0
  let expired = false
  let refused = 0
  const respond = (path, res) => {
    if (path === "/api/auth/password") {
      const index = submitted++
      void changes[index].promise.then(() => {
        res.writeHead(index ? 200 : 409, { "Content-Type": "application/json" })
        res.end(JSON.stringify(index ? { username: "fox" } : { error: "The password change was refused" }))
      })
    } else if (path === "/advance") {
      if (answered < changes.length) changes[answered++].resolve()
      else expired = true
      res.writeHead(204)
      res.end()
    } else if (path === "/api/auth/me" && expired) {
      refused++
      res.writeHead(401)
      res.end('{"error":"Sign in again."}')
      if (refused === 2) expired = false
    } else return stream(path, res)
    return true
  }
  respond.verify = () => {
    if (submitted) assert.equal(refused, 2, "the queued alert and the tap both checked the expired session")
  }
  return respond
}

async function devicePermission(url) {
  const { browser, page } = await openHistory(url, ".composer textarea")
  try {
    await page.route(url + "/api/push", route => route.fulfill({ json: { publicKey: "AQID" } }))
    await page.route(url + "/api/push/devices", route => route.fulfill({ status: 204 }))
    await page.evaluate(() => {
      let device = null
      window.access = "default"
      Object.defineProperty(Notification, "permission", { get: () => window.access })
      Notification.requestPermission = () => new Promise(resolve => {
        window.answer = (result) => { window.access = result; resolve(result) }
      })
      const pushManager = {
        getSubscription: async () => device,
        subscribe: async ({ applicationServerKey }) => {
          device = {
            options: { applicationServerKey }, endpoint: "https://127.0.0.1:0/fixture",
            toJSON: () => ({ keys: { p256dh: "a", auth: "b" } }),
            unsubscribe: async () => { device = null },
          }
          return device
        },
      }
      Object.defineProperty(navigator.serviceWorker, "ready", { value: Promise.resolve({ pushManager }) })
    })
    const panel = await openSettings(page, "notifications")
    const read = async (kind, busy = false) => {
      const alerts = panel.locator(`.alerts[data-standing="${kind}"][aria-busy="${busy}"]`)
      await alerts.waitFor({ timeout: 8000 })
      return alerts.evaluate(node => ({
        hint: node.querySelector("p").textContent,
        actions: Array.from(node.querySelectorAll("button"), button => [button.textContent, button.disabled]),
      }))
    }
    const off = await read("off")
    await panel.locator(".alerts button").click()
    const pending = await read("off", true)
    await page.evaluate(() => window.answer("granted"))
    const on = await read("on")
    const reopen = async (permission, kind) => {
      await page.keyboard.press("Escape")
      await panel.waitFor({ state: "detached" })
      await page.evaluate(value => { window.access = value }, permission)
      await openSettings(page, "notifications")
      return read(kind)
    }
    const blocked = await reopen("denied", "blocked")
    assert.deepEqual(blocked.actions, [])
    assert.deepEqual(await reopen("granted", "on"), on)
    return { off, pending, on, blocked }
  } finally {
    await browser.close()
  }
}

const unreadCases = [
  { at: 0, row: "m1", marker: 1 },
  { at: 23, row: "m23", marker: 24 },
  { at: 30, row: "s29", marker: 31 },
  { at: 35, row: "m34", marker: 36 },
  { at: 50, row: "m48", marker: 52, statusMessages: "hidden" },
  { at: 0, row: "m52", marker: 52, statusMessages: "hidden", paged: true },
]

function unreadHistory() {
  let index = 0
  const log = Array.from({ length: 200 }, (_, i) => ({
    ...messages[83], id: i + 1, kind: i < 51 ? "join" : "message", text: "Message " + (i + 1),
  }))
  return (path, res) => {
    if (path === "/api/buffers/3/messages" && unreadCases[index - 1]?.paged) {
      const params = new URL(res.req.url, "http://127.0.0.1").searchParams
      if (params.has("around")) assert.equal(params.get("unread"), "1")
      const limit = Number(params.get("limit"))
      const before = Number(params.get("before") ?? log.length + 1) - 1
      const start = params.has("around") ? 0 : params.has("after") ? Number(params.get("after")) : Math.max(0, before - limit)
      const end = params.has("around") ? limit / 2 : Math.min(before, start + limit)
      res.setHeader("Content-Type", "application/json")
      res.end(JSON.stringify({ head: log.length, messages: log.slice(start, end), hasNewer: end < log.length, hasOlder: start > 0 }))
      return true
    }
    if (path !== "/api/events") return false
    const { at, statusMessages = "grouped", paged } = unreadCases[index++]
    const newest = paged ? log.length : head
    const state = {
      ...snapshot, head: newest,
      preferences: { revision: 1, statusMessages },
      buffers: [{ ...snapshot.buffers[0], readUpTo: at, unread: newest - at }, north.buffers[1]],
    }
    return controlledStream([state])(path, res)
  }
}

async function unreadLandings(url) {
  const visits = []
  for (const { at, row, marker } of unreadCases) {
    const { browser, page } = await openHistory(url, ".pill-top", "meridian", { viewport: { width: 1280, height: 560 } })
    try {
      await page.locator(".pill-top").click()
      const line = page.locator('[data-row="unread-' + marker + '"]')
      await page.waitForFunction(marker => {
        const node = document.querySelector('[data-row="unread-' + marker + '"]')
        if (!node) return false
        const area = node.closest(".scroller").getBoundingClientRect()
        const rect = node.getBoundingClientRect()
        return rect.top >= area.top && rect.bottom <= area.bottom
      }, marker, { timeout: 5000 })
      await page.locator(".pill-top").waitFor({ state: "detached", timeout: 3000 })
      const offset = await line.evaluate(node => node.getBoundingClientRect().top - node.closest(".scroller").getBoundingClientRect().top)
      assert.ok(offset >= 0 && offset < 250, "Unread jump missed " + row)
      let restored
      if (at === 30) {
        await page.locator('[data-row="s31"]').evaluate(node => {
          const log = node.closest(".scroller")
          log.scrollTop += node.getBoundingClientRect().top - log.getBoundingClientRect().top + 3
        })
        await page.locator(".room", { hasText: "spruce" }).first().click()
        await page.locator(".stage-title h1", { hasText: "spruce" }).waitFor()
        await page.locator(".room", { hasText: "maple" }).first().click()
        await page.locator('[data-row="s29"] li').nth(3).waitFor({ state: "attached" })
        restored = await page.locator('[data-row="s29"]').evaluate(node =>
          node.getBoundingClientRect().top - node.closest(".scroller").getBoundingClientRect().top)
        assert.ok(Math.abs(restored + 3) <= 1, "Reopening lost the merged activity row at " + restored)
      }
      visits.push({ at, row, marker, offset, restored })
    } finally {
      await browser.close()
    }
  }
  return visits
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
    const unread = { ...await pill(top), shadows: await shadows(top) }
    const marker = await page.locator(".unread-break").evaluate((node) => {
      const rect = node.getBoundingClientRect()
      const text = node.querySelector("span")
      return { text: text.textContent, height: rect.height, right: rect.right - text.getBoundingClientRect().right, gap: rect.top - node.previousElementSibling.getBoundingClientRect().bottom }
    })
    await top.click()
    await top.waitFor({ state: "hidden" })
    assert.equal(await page.locator(".unread-break").count(), 1, "Jump erased the unread marker")
    await bottom.waitFor()
    const latest = { ...await pill(bottom), shadows: await shadows(bottom) }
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
        const times = ["m7", "m8", "m9", "m5"].map((id) => {
          const node = root.querySelector(`[data-row="${id}"] time`)
          return { id: id.slice(1), text: node.textContent, title: node.title, display: getComputedStyle(node).display }
        })
        return { width: innerWidth, times, today: root.querySelector('[data-row="day-9"] span').textContent, day: row(root.querySelector(".day-break span")),
          summary: row(root.querySelector("summary")), lines: Array.from(root.querySelectorAll("details li"), row),
          event: row(root.querySelector("[data-kind=topic] .body")), time: row(root.querySelector("[data-kind=topic] time")), single: row(root.querySelector('[data-row="s6"] .body')) }
      }))
      await summary.press("Space")
      await page.locator("details[open]").waitFor({ state: "detached" })
    }
    await bottom.click()
    await bottom.waitFor({ state: "hidden" })
    assert.equal(await top.count(), 0)
    const samples = await page.evaluate(({ styles, locales, dates }) =>
      locales.flatMap((locale) => Object.entries(styles).flatMap(([style, options]) => {
        const formatter = new Intl.DateTimeFormat(locale, { ...options, timeZone: "UTC" })
        return dates.map((date) => [locale, style, date, formatter.format(Date.parse(date))])
      })), { styles: dateFormats, ...calendar })
    await checkNative("blabbrr-core", "dates::matches_intl", { BLABBRR__DATES: JSON.stringify(samples) })
    return { unread, marker, latest, views }
  } finally {
    await browser.close()
  }
}

async function returnToStart(url) {
  const { browser, page } = await openHistory(url, '[data-row="m84"]')
  try {
    const log = page.getByRole("log")
    const first = page.locator('[data-row="m1"]')
    const offset = () => first.evaluate((row) => row.getBoundingClientRect().top - row.closest(".scroller").getBoundingClientRect().top)
    const results = []
    for (const inset of [0, 20]) {
      await log.evaluate((node, inset) => { node.scrollTop = -node.scrollHeight + node.clientHeight + inset }, inset)
      await page.locator(".pill-bottom").waitFor()
      await page.evaluate(() => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve))))
      const before = await offset()
      assert.ok(before > 0 && before < 150)
      await page.locator(".room", { hasText: "spruce" }).first().click()
      await page.getByText("Nothing has been said here yet.", { exact: true }).waitFor({ timeout: 3000 })
      await page.locator(".room", { hasText: "maple" }).first().click()
      await first.waitFor()
      const after = await offset()
      assert.ok(Math.abs(after - before) <= 1, "Returning to the first message moved it from " + before + " to " + after)
      results.push({ inset, before, after })
    }
    return results
  } finally {
    await browser.close()
  }
}

async function messageHighlights(url) {
  const { browser, page } = await openHistory(url, '[data-row="m84"] .reply-context', "darcula")
  try {
    await page.clock.install({ time: new Date("2026-02-02T12:00:00Z") })
    await page.clock.pauseAt(new Date("2026-02-02T12:00:02Z"))
    const results = []
    for (const id of [79, 80]) {
      const row = page.locator('[data-row="m' + id + '"]')
      const reply = page.locator('[data-row="m' + (id + 4) + '"] .reply-context')
      const sample = async time => {
        const stripe = await row.evaluate((node, time) => {
          if (time !== null) {
            const animation = node.getAnimations().find(a => a.animationName === "landed")
            animation.pause()
            animation.currentTime = time
          }
          const shadow = getComputedStyle(node).boxShadow
          if (shadow === "none") return null
          const [color, width] = shadow.split(/(?<=\)) /)
          if (!shadow.endsWith(" inset")) throw new Error("Expected an inset highlight " + shadow)
          const probe = document.body.appendChild(document.createElement("span"))
          probe.style.color = "oklab(from " + color + " l a b / alpha)"
          const [l, a, b, alpha = 1] = getComputedStyle(probe).color.slice(6, -1).split(/(?: \/ | )/).map(Number)
          probe.remove()
          return { width: parseFloat(width), ink: [l, a, b, alpha] }
        }, time)
        const [style] = await measureControls(row)
        return { fill: style.fill, stripe }
      }
      await page.mouse.move(0, 0)
      const idle = await sample(null)
      await row.hover()
      const hover = await sample(null)
      assert.equal(!!idle.stripe, id === 79)
      if (id === 79) assert.deepEqual(hover, idle)
      else assert.notDeepEqual(hover, idle)
      await reply.click()
      await row.and(page.locator("[data-flash]")).waitFor()
      const start = await sample(0)
      assert.ok(start.stripe && start.stripe.width > 0)
      const times = [100, 450, 900, 1500]
      const frames = []
      for (const time of times) frames.push({ time, ...await sample(time) })
      assert.deepEqual(start.fill, frames[0].fill)
      assert.notDeepEqual(start.fill, frames[2].fill)
      await row.hover()
      const over = await sample(1500)
      await reply.press("Enter")
      await row.and(page.locator("[data-flash]")).waitFor()
      assert.deepEqual(await sample(0), start)
      assert.deepEqual(await sample(1500), over)
      await page.mouse.move(0, 0)
      await page.clock.runFor(layout.flashMs + 50)
      assert.deepEqual(await sample(null), idle)
      results.push({ id, idle, hover, start, frames, over })
    }
    await page.clock.resume()
    const hover = async row => {
      await row.hover()
      const [style] = await measureControls(row)
      return style.fill
    }
    const event = await hover(page.locator('[data-row="m78"]'))
    await page.locator(".composer textarea").fill("pending message")
    await page.locator(".composer .send").click()
    const pending = await hover(page.locator('[data-pending="failed"]'))
    assert.deepEqual(event, results[1].hover.fill)
    assert.deepEqual(pending, event)
    return { results, event, pending }
  } finally {
    await browser.close()
  }
}

async function followReplies(url) {
  const { browser, page } = await openHistory(url, '[data-row="m84"]')
  try {
    const results = []
    await page.clock.install({ time: new Date("2026-02-02T12:00:00Z") })
    await page.clock.pauseAt(new Date("2026-02-02T12:00:02Z"))
    for (const [id, target, next] of [[84, 80, 85], [83, 43, 86]]) {
      await page.locator('[data-row="m' + id + '"] .reply-context').click()
      const row = page.locator('[data-row="m' + target + '"]')
      await row.and(page.locator("[data-flash]")).waitFor()
      if (id === 84) {
        const first = await row.evaluateHandle(line => line.getAnimations().find(item => item.animationName === "landed"))
        assert.equal(await first.evaluate(animation => animation.effect.getTiming().duration), layout.flashMs)
        await page.clock.runFor(1100)
        await page.locator('[data-row="m84"] .reply-context').click()
        const restarted = await row.evaluate((line, old) => line.getAnimations().some(item => item.animationName === "landed" && item !== old), first)
        assert.ok(restarted, "Repeated reply did not restart its animation")
        await page.clock.runFor(1100)
        assert.ok(await row.evaluate(line => line.hasAttribute("data-flash")), "Repeated reply lost its highlight")
        await page.clock.runFor(800)
        assert.ok(await row.evaluate(line => !line.hasAttribute("data-flash")), "Reply highlight never expired")
        await page.clock.resume()
      }
      const offset = () => row.evaluate((line) => line.getBoundingClientRect().top - line.closest(".scroller").getBoundingClientRect().top)
      const before = await offset()
      await advance(url)
      await page.locator('[data-row="m' + next + '"]').waitFor({ state: "attached" })
      const bottom = await page.getByRole("log").evaluate((log) => Math.abs(log.scrollTop) <= 1)
      assert.equal(bottom, id === 84)
      const pill = await page.locator(".pill-bottom").allTextContents()
      assert.deepEqual(pill, bottom ? [] : ["1 new message"])
      const after = await offset()
      if (!bottom) assert.ok(Math.abs(after - before) <= 1)
      results.push({ id, target, next, bottom, pill, before, after })
      if (!bottom) {
        await page.locator(".pill-bottom").click()
        assert.equal(await page.locator("[data-flash]").count(), 0, "Latest retained a reply highlight")
      }
    }
    return results
  } finally {
    await browser.close()
  }
}

async function jumpWhilePaging(url) {
  const pending = once(server, "paging", { signal: AbortSignal.timeout(15000) })
  const { browser, page } = await openHistory(url, '.row[data-row="m103"]')
  try {
    const log = page.getByRole("log")
    const views = []
    for (const id of [22, 24, 26]) {
      const width = id === 24 ? 390 : 1280
      await page.setViewportSize({ width, height: 800 })
      await page.locator(width === 390 ? ".panes" : ".app[data-wide]").waitFor()
      await log.evaluate((node) => { node.scrollTop = -node.scrollHeight })
      const row = page.locator('[data-row="m' + id + '"]')
      if (id === 22) await pending
      else if (id === 24) {
        await advance(url)
        await page.locator(".edge[role=alert]").waitFor()
      }
      await row.locator(".reply-context").click()
      const landed = page.locator('[data-flash][data-row="m' + (id - 6) + '"]')
      const offset = await landed.evaluate((node) => node.getBoundingClientRect().top - node.closest(".scroller").getBoundingClientRect().top)
      assert.ok(Math.abs(offset - (await log.boundingBox()).height * layout.targetOffsetRatio) <= 1)
      views.push({ id, width, offset })
    }
    return views
  } finally {
    await browser.close()
  }
}

async function pastHiddenJoins(url) {
  const { browser, page } = await openHistory(url, ".skeleton")
  try {
    await advance(url)
    await page.locator('.row[data-row="m1"]').waitFor()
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
            const first = root.querySelector('[data-row="m101"]')
            const timestampOffset = first && box(first.querySelector("time"))[1] - box(first.querySelector(".nick"))[1]
            return { width: innerWidth, size, boxes, labels, timestampOffset }
          }, textSizes.indexOf(size)))
        }
      }
      return views
    }
    const loading = await capture()
    assert.equal(Object.keys(loading[0].boxes).length, 10)
    await advance(url)
    const retry = page.locator(".edge[role=alert] button")
    await retry.waitFor()
    const failed = await capture()
    await retry.press("Enter")
    await page.locator(".timeline-empty").waitFor()
    const empty = await capture()
    await page.locator(".room", { hasText: "spruce" }).first().click()
    await page.locator(".edge[data-tone=busy]").nth(1).waitFor()
    const paging = await capture()
    await advance(url)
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

async function imageSettings(url) {
  const { browser, page } = await openHistory(url, '[data-row="m84"]')
  try {
    const panel = await openSettings(page, "uploads")
    for (const [key, value, name] of [["imageFormat", "jpeg", "JPEG"], ["imageQuality", 95, "95"], ["imageEdge", 1024, "1024 px"]]) {
      const choice = panel.getByRole("radio", { name, exact: true })
      await choice.focus()
      await savePreference(page, key, value, () => page.keyboard.press("Space"))
    }
    await dismissPanel(page, "settings")
    const paste = async path => page.locator(".composer textarea").evaluate((field, source) => {
      const data = new DataTransfer()
      data.items.add(new File([Uint8Array.fromBase64(source)], "photo.png", { type: "image/png" }))
      field.dispatchEvent(new ClipboardEvent("paste", { clipboardData: data, bubbles: true, cancelable: true }))
    }, readFileSync(new URL(path, import.meta.url)).toString("base64"))
    await paste("../src/core/media/display-p3.test.png")
    await page.getByRole("button", { name: "Allow uploads" }).click()
    await page.waitForFunction(() => document.querySelector(".composer textarea").value.endsWith(".jpeg "))
    await page.setViewportSize({ width: 390, height: 800 })
    await page.locator(".panes .composer textarea").waitFor()
    const dialog = page.locator('[data-panel="upload"]')
    for (const label of ["Cancel", "Use PNG"]) {
      await paste("../public/icon-192.png")
      await dialog.getByRole("button", { name: "Use PNG" }).waitFor()
      assert.equal(await dialog.getByRole("button").count(), 2)
      assert.equal(cleaned.length, 1)
      await dialog.getByRole("button", { name: label }).click()
      await dialog.waitFor({ state: "hidden" })
    }
    await page.waitForFunction(() => document.querySelector(".composer textarea").value.endsWith(".png "))
    await paste("../src/core/media/mirror.test.heic")
    await page.waitForFunction(() => document.querySelector(".composer textarea").value.endsWith(".jpeg "))
    return preferenceSession.prefs
  } finally {
    await browser.close()
  }
}

async function syncedImages() {
  preferenceSession = { saved: [], prefs: preferences }
  uploadBase = fileHost
  uploadLimit = 1 << 20
  await run("transfers::synced_images", imageSettings, () => controlledStream([{ ...snapshot, preferences: preferenceSession.prefs }]))
  assert.deepEqual(preferenceSession.saved, [{ imageFormat: "jpeg" }, { imageQuality: 95 }, { imageEdge: 1024 }])
  preferenceSession = undefined
  uploadLimit = 0
  const results = cleaned.splice(0)
  assert.deepEqual(results.map(image => image.format), ["jpeg", "png", "jpeg", "jpeg", "png", "jpeg", "jpeg"])
  for (const { bytes } of [results.pop(), ...results.splice(2, 1)]) {
    const frame = bytes.indexOf(Buffer.from([0xff, 0xc0]))
    assert(frame > 0)
    assert.equal(bytes.readUInt16BE(frame + 5), 512)
    assert.equal(bytes.readUInt16BE(frame + 7), 384)
  }
  const { bytes } = results.pop()
  const frame = bytes.indexOf(Buffer.from([0xff, 0xc0]))
  assert(frame > 0)
  assert.equal(bytes.readUInt16BE(frame + 5), 256)
  assert.equal(bytes.readUInt16BE(frame + 7), 1024)
  const table = bytes.indexOf(Buffer.from([0xff, 0xdb]))
  assert(table > 0)
  assert.equal(bytes[table + 5], 2, "JPEG quality 95")
  await checkDisplayP3(results.filter(image => image.format === "jpeg"))
}

async function composerUploads(url) {
  uploads = []
  const { browser, page, context } = await openHistory(url, '[data-row="m84"]')
  try {
    const field = page.locator(".composer textarea")
    const attach = page.locator(".composer .attach")
    const toast = page.locator("[data-sonner-toast] [data-title]")
    const room = name => page.locator(".sidebar .room", { hasText: name })
    const fixture = name => fileURLToPath(new URL("./" + name, import.meta.url))
    const link = name => fileHost + "uploads/k3wq9d2mzp7abc5x/" + name
    const session = await context.newCDPSession(page)
    const drop = async (target, names) => {
      const { x, y, width, height } = await target.boundingBox()
      for (const type of ["dragEnter", "dragOver", "drop"]) {
        await session.send("Input.dispatchDragEvent", {
          type, x: x + width / 2, y: y + height / 2, data: { dragOperationsMask: 1, items: [], files: names.map(fixture) },
        })
      }
    }
    const reads = async (text) => {
      await page.waitForFunction(wanted => document.querySelector(".composer textarea")?.value === wanted, text)
      return text
    }
    const box = async (target) => {
      const { x, y, width, height } = await target.boundingBox()
      return [x, y, width, height]
    }
    const control = { label: await attach.getAttribute("aria-label"), hint: await attach.getAttribute("title") }
    const boxes = { attach: await box(attach), field: await box(field), send: await box(page.locator(".composer .send")) }

    const dialog = page.locator('[data-panel="upload"]')
    const cancel = dialog.getByRole("button", { name: "Cancel" })
    const action = name => dialog.getByRole("button", { name, exact: true })
    const modeBoxes = async () => {
      await action("Optimized").waitFor()
      const cases = []
      for (const width of [320, 390, 639, 640, 1280]) {
        await page.setViewportSize({ width, height: 800 })
        cases.push({ width, boxes: {
          "upload-dialog": await box(dialog), "upload-cancel": await box(cancel),
          "upload-optimized": await box(action("Optimized")), "upload-resolution": await box(action("Original resolution")),
          "upload-original": await box(action("Original file")),
          ...(await action("Choose files").count() ? { "upload-confirm": await box(action("Choose files")) } : {}),
        } })
      }
      return cases
    }
    const approve = async (label, values) => {
      const confirm = dialog.getByRole("button", { name: label })
      await confirm.waitFor()
      assert.equal(await cancel.evaluate(node => node === document.activeElement), true)
      assert.deepEqual(await dialog.locator("p[dir=ltr]").allTextContents(), values)
      const layouts = []
      for (const width of [320, 390, 639, 640, 1280]) {
        await page.setViewportSize({ width, height: 800 })
        layouts.push({ width, boxes: {
          "upload-dialog": await box(dialog), "upload-cancel": await box(cancel), "upload-confirm": await box(confirm),
          ...Object.fromEntries(await Promise.all(values.map(async (_, i) => ["upload-value-" + i, await box(dialog.locator("p[dir=ltr]").nth(i))]))),
        } })
      }
      const title = await dialog.getByRole("heading").innerText()
      const warning = await dialog.locator('[data-slot="alert-dialog-description"]').innerText()
      await page.keyboard.press("Tab")
      assert.equal(await confirm.evaluate(node => node === document.activeElement), true)
      await page.keyboard.press("Enter")
      await dialog.waitFor({ state: "detached" })
      return { title, warning, layouts, label, values }
    }
    await drop(field, ["calendar.json"])
    await cancel.waitFor()
    await page.keyboard.press("Escape")
    await dialog.waitFor({ state: "detached" })
    assert.deepEqual(uploads, [])
    assert.equal(await field.inputValue(), "")

    await field.fill("look at this")
    await field.evaluate(node => node.setSelectionRange(4, 4))
    const chooser = page.waitForEvent("filechooser")
    await attach.click()
    const menu = await modeBoxes()
    await page.keyboard.press("Tab")
    assert(await action("Choose files").evaluate(node => node === document.activeElement))
    await page.keyboard.press("Enter")
    await (await chooser).setFiles(fixture("picker-keys.json"))
    const destination = await approve("Allow uploads", [url + "/", fileHost + "uploads/"])
    const picked = await reads("look " + link("picker-keys.json") + " at this")
    assert.equal(await field.evaluate(node => node.selectionStart), picked.length - " at this".length)
    assert.equal(await field.evaluate(node => node === document.activeElement), true)

    const nextOriginal = async () => {
      await attach.click()
      await action("Original file").click()
      await page.getByText("Next paste or drop here uses Original file for images.").waitFor()
    }
    await nextOriginal()
    await page.locator(".upload-status button").click()
    await nextOriginal()
    await drop(page.locator('[data-row="m84"] .text'), ["../public/icon-192.png", "panel-cases.json"])
    await dialog.getByText("icon-192.png").waitFor()
    await cancel.click()
    const dropped = await reads("look " + link("picker-keys.json") + " " + link("panel-cases.json") + " at this")

    await nextOriginal()
    const image = [...readFileSync(fixture("../public/icon-192.png"))]
    await field.evaluate((node, image) => {
      node.setSelectionRange(node.value.length, node.value.length)
      const data = new DataTransfer()
      data.items.add(new File([new Uint8Array(image)], "image.png", { type: "image/png" }))
      node.dispatchEvent(new ClipboardEvent("paste", { clipboardData: data, bubbles: true, cancelable: true }))
    }, image)
    const original = await approve("Original file", ["image.png"])
    const photo = await reads(dropped + " " + link("image.png") + " ")
    const video = { name: "clip.mov", mimeType: "video/quicktime", buffer: Buffer.from("original video") }
    await page.locator(".composer input[type=file]").setInputFiles([video, video])
    await dialog.getByText("clip.mov").waitFor()
    await cancel.click()
    await dialog.getByText("clip.mov").waitFor()
    await dialog.getByRole("button", { name: "Original file" }).click()
    const pasted = await reads(photo + link("clip.mov") + " ")
    await field.fill("Files ")
    assert.equal(await pasteCopiedFiles(field, "just some text"), true)
    assert.equal(await pasteCopiedFiles(field), false)
    const copied = await reads("Files " + link("picker-keys.json") + " " + link("panel-cases.json") + " ")
    await field.fill("")
    await drop(field, ["../src/core/media/display-p3.test.png"])
    await page.waitForFunction(() => document.querySelector(".composer textarea").value.endsWith(".webp "))
    await page.locator(".composer input[type=file]").setInputFiles(fixture("../src/core/media/display-p3.test.png"))
    const imageModes = await modeBoxes()
    await action("Original resolution").click()
    await page.waitForFunction(() => document.querySelector(".composer textarea").value.endsWith(".png "))
    assert.deepEqual(cleaned.map(image => image.format), ["webp", "png"])
    await field.fill(pasted)
    const sent = uploads.length

    await drop(field, ["activity.mjs"])
    await toast.filter({ hasText: "activity.mjs" }).waitFor()
    const large = await toast.textContent()
    const status = page.locator(".upload-status .composer-note")
    const retry = page.getByRole("button", { name: "Choose again" })
    const stop = page.locator(".upload-status button:last-child")
    const layouts = async () => {
      const result = []
      for (const width of [320, 390, 1280]) {
        await page.setViewportSize({ width, height: 800 })
        await page.evaluate(async () => { await document.fonts.ready; await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))) })
        const boxes = { "upload-stop": await box(stop) }
        if (await retry.count()) boxes["upload-retry"] = await box(retry)
        for (const [x, y, w, h] of Object.values(boxes)) assert(x >= 0 && x + w <= width && y + h <= 800, JSON.stringify({ width, boxes }))
        const note = await status.innerText()
        if (boxes["upload-retry"]) {
          const [x, , w, h] = boxes["upload-retry"]
          assert.equal(boxes["upload-stop"][0], x + w)
          assert.equal(h, 32)
          assert.equal(note, width === 320 || width === 390 ? "calendar.json may be public." : "Couldn’t confirm the upload of calendar.json. It may be public.")
          if (width === 390) assert((await box(status))[3] <= 24)
        }
        result.push({ width, boxes, note })
      }
      return result
    }
    await drop(field, ["calendar.json", "panel-cases.json"])
    const mixed = await reads(pasted + link("panel-cases.json") + " ")
    await retry.waitFor()
    const failed = await status.innerText()
    assert.match(failed, /calendar\.json.*may be public/)
    assert.deepEqual(uploads.slice(sent).map(upload => upload.name), ["calendar.json", "panel-cases.json"])
    const failures = await layouts()
    const again = page.waitForEvent("filechooser")
    await retry.press("Enter")
    const choice = await again
    assert(!choice.isMultiple())
    await choice.setFiles(fixture("calendar.json"))
    const retried = await reads(mixed + link("calendar.json") + " ")
    await drop(field, ["calendar.json"])
    await retry.waitFor()
    assert.equal(await status.innerText(), failed)
    const account = await openSettings(page, "account")
    const warning = await account.locator(".setting").last().locator(".settings-hint").innerText()
    assert(warning.includes("Files may stay public after you sign out."))
    assert(!warning.includes("calendar.json"))
    await dismissPanel(page, "settings")
    const disconnected = async () => {
      await advance(url)
      await page.locator(".composer-off button", { hasText: "Connect" }).waitFor()
      assert.equal(await field.count(), 0)
      assert.equal(await retry.count(), 0)
    }
    await disconnected()
    assert.equal(await status.innerText(), failed)
    assert.equal(await stop.getAttribute("aria-label"), "Dismiss")
    const stoppedFailures = await layouts()
    await stop.click()
    await status.waitFor({ state: "hidden" })
    await advance(url)
    assert.equal(await field.inputValue(), retried)
    await drop(field, ["browser.mjs"])
    await advance(url)
    assert.equal(await stop.getAttribute("aria-label"), "Cancel upload")
    const pending = await layouts()
    await disconnected()
    const stoppedPending = await layouts()
    assert.equal(await status.innerText(), "Uploading browser.mjs…")
    assert.equal(await stop.getAttribute("aria-label"), "Cancel upload")
    await page.setViewportSize({ width: 390, height: 800 })
    await page.locator(".panes").waitFor()
    const [x, y, w, h] = await box(stop)
    await session.send("Emulation.setTouchEmulationEnabled", { enabled: true })
    await session.send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: [{ x: x + w / 2, y: y + h / 2 }] })
    await session.send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] })
    await session.send("Emulation.setTouchEmulationEnabled", { enabled: false })
    await advance(url)
    await status.waitFor({ state: "hidden" })
    await advance(url)
    assert.equal(await field.inputValue(), retried)
    await page.setViewportSize({ width: 1280, height: 800 })
    await page.locator(".panes").waitFor({ state: "detached" })
    await field.waitFor()
    await drop(field, ["notices.mjs"])
    await status.waitFor()
    const note = await status.textContent()
    await field.fill("edited since " + retried)
    await room("spruce").click()
    await page.locator(".stage-title h1", { hasText: "spruce" }).waitFor()
    assert.equal(await status.count(), 0)
    await field.fill("spruce draft")
    await advance(url)
    await room("maple").click()
    await page.locator(".stage-title h1", { hasText: "maple" }).waitFor()
    const maple = await reads("edited since " + retried + link("notices.mjs") + " ")
    assert.equal(await status.count(), 0)
    await room("spruce").click()
    await page.locator(".stage-title h1", { hasText: "spruce" }).waitFor()
    assert.equal(await field.inputValue(), "spruce draft")
    await advance(url)
    await field.evaluate(node => node.setSelectionRange(node.value.length, node.value.length))
    const refused = page.waitForResponse(response => response.url().includes("/api/uploads?") && response.status() === 409)
    await drop(field, ["panel-cases.json"])
    await refused
    await action("Allow uploads").waitFor()
    assert.equal(await field.inputValue(), "spruce draft")
    assert.equal(uploads.at(-1).name, "notices.mjs")
    const moved = await approve("Allow uploads", [url + "/", movedHost + "uploads/"])
    await page.waitForFunction(() => document.querySelector(".composer textarea").value.includes("panel-cases.json"))
    const resumed = await field.inputValue()
    assert.equal(resumed, "spruce draft " + movedHost + "uploads/k3wq9d2mzp7abc5x/panel-cases.json ")
    await field.fill("spruce draft")
    await advance(url)
    const refreshed = page.waitForResponse(response => response.url().endsWith("/api/auth/me"))
    await page.evaluate(() => window.dispatchEvent(new Event("online")))
    await refreshed
    await attach.waitFor()
    await drop(field, ["calendar.json"])
    await dialog.getByText(url + "/", { exact: true }).waitFor()
    const changed = await dialog.locator("p[dir=ltr]").allTextContents()
    assert.deepEqual(changed, [url + "/"])
    await cancel.click()
    assert.equal(await field.inputValue(), "spruce draft")
    const sizes = Object.fromEntries(["picker-keys.json", "panel-cases.json", "calendar.json", "browser.mjs", "notices.mjs"].map(name => [name, statSync(fixture(name)).size]))
    assert.deepEqual(uploads, [
      ...["picker-keys.json", "panel-cases.json"].map(name => ({ name, size: sizes[name] })),
      { name: "image.png", size: image.length }, { name: "clip.mov", size: video.buffer.length },
      ...["picker-keys.json", "panel-cases.json", "calendar.json", "panel-cases.json", "calendar.json", "calendar.json", "browser.mjs", "notices.mjs", "panel-cases.json"].map(name => ({ name, size: sizes[name] })),
    ].map(upload => ({ ...upload, type: "application/octet-stream", requestedWith: "blabbrr" })))
    return { menu, imageModes, destination, original, moved, resumed, changed, control, boxes, picked, dropped, pasted, copied, large, mixed, failed, failures, retried, pending, stoppedFailures, stoppedPending, warning, note, maple, requests: uploads.splice(0) }
  } finally {
    await browser.close()
  }
}

async function advance(url) {
  assert.equal((await fetch(url + "/advance", { method: "POST", signal: AbortSignal.timeout(10_000) })).status, 204)
}

async function captureStage(page, checkPosition) {
  const views = []
  for (const width of [390, 1280]) {
    await page.setViewportSize({ width, height: 800 })
    await page.locator(width === 1280 ? ".app[data-wide]" : ".panes").waitFor()
    await page.evaluate(() => document.fonts.ready)
    await checkPosition?.()
    views.push(await page.locator(".stage").evaluate((root) => {
      const boxes = {}
      const labels = {}
      const styles = {}
      const probe = document.body.appendChild(document.createElement("span"))
      const lab = (color) => {
        probe.style.color = "oklab(from " + color + " l a b / alpha)"
        const [l, a, b, alpha = 1] = getComputedStyle(probe).color.slice(6, -1).split(/(?: \/ | )/).map(Number)
        return [l, a, b, alpha]
      }
      const read = (key, selector, role) => {
        const node = root.querySelector(selector)
        if (!node) {
          boxes[key] = null
          return
        }
        const { x, y, width, height } = node.getBoundingClientRect()
        boxes[key] = [x, y, width, height]
        if (role === "empty") return
        labels[key] = node.getAttribute("aria-label") ?? node.textContent
        const css = getComputedStyle(node)
        if (role === "text") styles[key] = { size: parseFloat(css.fontSize), weight: Number(css.fontWeight), ink: lab(css.color) }
        if (role === "filled") styles[key] = { fill: lab(css.backgroundColor) }
      }
      read("stage-blank", ".stage-blank", "empty")
      read("welcome-title", ".welcome h2", "text")
      read("welcome-description", ".welcome p", "text")
      read("welcome-add", ".welcome button", "filled")
      read("connection-status", ".banner[role=status]", "filled")
      read("find", '.stage-head [aria-label="Search history"]')
      read("pings", '.stage-head [aria-label="Show mentions of you"]')
      if (!root.querySelector(".timeline")) read("stage-title", ".stage-title h1", "text")
      probe.remove()
      return { width: innerWidth, boxes, labels, styles }
    }))
  }
  return views
}

async function welcome(url) {
  const { browser, page } = await openHistory(url, '.stage-blank[aria-busy=true]')
  try {
    await page.locator(".banner[role=status]").waitFor()
    const waiting = await captureStage(page)
    await advance(url)
    const add = page.locator(".welcome button")
    await add.waitFor()
    assert.equal(await add.textContent(), "Add a network")
    const intro = await captureStage(page)
    await add.press("Enter")
    const setup = page.locator('[data-panel="setup"]')
    await setup.getByPlaceholder("Find your tracker").waitFor()
    await page.keyboard.press("Escape")
    await setup.waitFor({ state: "hidden" })
    const search = page.locator('[data-panel="search"]')
    for (const [label, scope] of [["Search history", "Everywhere"], ["Show mentions of you", "Mentions"]]) {
      await page.locator(".stage-head").getByRole("button", { name: label, exact: true }).press("Enter")
      const selected = search.locator('.search-place[data-state="on"] .truncate')
      await selected.waitFor()
      assert.equal(await selected.textContent(), scope)
      assert.equal(await search.locator(".search-place").count(), 2)
      await search.getByRole("button", { name: "Close search" }).click()
      await search.waitFor({ state: "hidden" })
    }
    await advance(url)
    await page.locator('.stage-blank[aria-busy=false]').waitFor()
    return { waiting, intro, blank: await captureStage(page) }
  } finally {
    await browser.close()
  }
}

function lostAcknowledgement() {
  let echo
  let retry
  let advances = 0
  const resume = Promise.withResolvers()
  const resent = Promise.withResolvers()
  return (path, res) => {
    if (path === "/api/events") {
      if (!echo) return controlledStream([north])(path, res)
      assert.equal(new URL(res.req.url, "http://127.0.0.1").searchParams.get("after"), String(head))
      res.writeHead(200, { "Content-Type": "text/event-stream" })
      res.flushHeaders()
      resume.promise.then(async () => {
        const buffers = north.buffers.map(room => room.id === echo.buffer ? { ...room, newest: echo.id } : room)
        res.write("event: snapshot\ndata: " + JSON.stringify({ ...north, buffers, head: echo.id }) + "\n\n")
        await resent.promise
        res.write("event: reset\ndata: " + JSON.stringify({ head: echo.id }) + "\n\n")
      })
    } else if (path === "/api/buffers/3/messages" && res.req.method === "POST") {
      let body = ""
      res.req.on("data", (chunk) => { body += chunk })
      res.req.on("end", () => {
        const { clientTag, text } = JSON.parse(body)
        assert(clientTag && text === "send once")
        if (!echo) {
          echo = { ...messages[83], id: head + 1, nick: "fox", text, clientTag, self: true }
          res.writeHead(504)
          res.end('{"error":"Lost acknowledgement"}')
        } else {
          assert.equal(clientTag, echo.clientTag)
          assert(!retry)
          retry = res
          resent.resolve()
        }
      })
    } else if (path === "/api/buffers/3/messages" && echo) {
      res.end(JSON.stringify({ messages: [...messages, echo], head: echo.id, hasOlder: false, hasNewer: false }))
    } else if (path === "/advance") {
      if (++advances === 1) resume.resolve()
      else {
        assert.equal(advances, 2)
        assert(retry)
        retry.end(JSON.stringify({ messages: [echo], partial: false }))
      }
      res.writeHead(204)
      res.end()
    } else return false
    return true
  }
}

async function confirmedSend(url) {
  const { browser, page } = await openHistory(url, '[data-row="m84"]')
  try {
    const field = page.locator(".composer textarea")
    await field.fill("send once")
    await field.press("Enter")
    const waiting = await page.waitForFunction(() => {
      const row = document.querySelector('[data-pending="waiting"]')
      return row && {
        draft: document.querySelector(".composer textarea").value,
        text: row.querySelector(".text").textContent,
        actions: row.querySelectorAll("button").length,
        note: row.querySelector('[role="status"]').textContent,
      }
    })
    const { note, ...state } = await waiting.jsonValue()
    assert.deepEqual(state, { draft: "", text: "send once", actions: 0 })
    assert(note)
    await advance(url)
    await page.locator('[data-row="m85"]').waitFor()
    assert.equal(await page.locator("[data-pending]").count(), 0)
    assert.equal(await page.getByText("send once", { exact: true }).count(), 1)
    await advance(url)
    return { note }
  } finally {
    await browser.close()
  }
}

async function dropped(url) {
  const { browser, page } = await openHistory(url, ".row .body")
  try {
    const field = page.locator(".composer textarea")
    await field.fill("still writing")
    const row = page.locator('.row[data-row="m36"]')
    const offset = () => row.evaluate((node) => node.getBoundingClientRect().top - node.closest(".scroller").getBoundingClientRect().top)
    await row.evaluate((node) => {
      const box = node.closest(".scroller")
      box.scrollTop += node.getBoundingClientRect().top - box.getBoundingClientRect().top + 2
    })
    const reading = await offset()
    assert.ok(Math.abs(reading + 2) <= 1)
    const banner = page.locator(".banner[role=status]")
    assert.equal(await banner.count(), 0)
    await advance(url)
    await banner.waitFor()
    assert.ok(Math.abs(await offset() - reading) <= 1, "The connection warning keeps the first visible message in place")
    const offline = await captureStage(page, async () => {
      assert.ok(Math.abs(await offset() - reading) <= 1, "Resizing the offline chat keeps its position")
    })
    assert(await page.locator(".row .body").count())
    assert.equal(await field.inputValue(), "still writing")
    const atRemoval = await row.evaluateHandle((node) => {
      const banner = document.querySelector(".banner[role=status]")
      const reading = { offset: null }
      const observer = new MutationObserver(() => {
        if (banner.isConnected) return
        observer.disconnect()
        reading.offset = node.getBoundingClientRect().top - node.closest(".scroller").getBoundingClientRect().top
      })
      observer.observe(banner.parentElement, { childList: true })
      return reading
    })
    await advance(url)
    await banner.waitFor({ state: "detached" })
    const first = await atRemoval.evaluate((state) => state.offset)
    assert.ok(first !== null && Math.abs(first - reading) <= 1, "Removing the warning must keep the first visible message in place before the next frame")
    assert.equal(await field.inputValue(), "still writing")
    assert.ok(Math.abs(await offset() - reading) <= 1, "Reconnecting keeps the first visible message in place")
    return { offline, reading }
  } finally {
    await browser.close()
  }
}

async function previewChoices(url) {
  const { browser, page } = await openHistory(url, ".room:has-text('maple')")
  try {
    const panel = await openSettings(page, "chat")
    const groups = panel.locator(".preview-exceptions")
    const expected = await groups.evaluateAll((sections) => sections.map((section) => {
      const title = section.querySelector("h4")
      const above = section.previousElementSibling.getBoundingClientRect().bottom
      return {
        title: title.textContent, gap: title.getBoundingClientRect().top - above,
        entries: [...section.querySelectorAll("li")].map((chip) => {
          const name = chip.querySelector("span")
          const remove = chip.querySelector("button")
          const icon = chip.querySelector(":scope > svg")
          return {
            name: name.textContent, network: name.getAttribute("title"), description: chip.querySelector(".sr-only")?.textContent,
            choice: icon ? (icon.classList.contains("lucide-eye-off") ? "off" : "on") : null,
            icon: icon?.getBoundingClientRect().width, height: chip.getBoundingClientRect().height,
            size: parseFloat(getComputedStyle(name).fontSize), remove: remove.getAttribute("aria-label"),
            help: remove.title, button: remove.getBoundingClientRect().width,
          }
        }),
      }
    }))
    assert.deepEqual(expected.map((g) => g.entries.map((e) => [e.name, e.choice])), [[["example.org", null]], [["maple", "on"], ["spruce", "off"]]])
    for (const { entries } of expected) {
      for (const { remove } of entries) {
        const button = panel.getByRole("button", { name: remove, exact: true })
        const saved = page.waitForResponse((reply) => {
          const path = new URL(reply.url()).pathname
          return path === "/api/preferences" || path.endsWith("/previews")
        })
        await button.click()
        assert((await saved).ok())
        await button.waitFor({ state: "detached" })
      }
    }
    assert.equal(await groups.count(), 0)
    checkResets()
    return expected
  } finally {
    await browser.close()
  }
}

const preferences = { ...defaultPreferences, revision: 1 }
const preferenceEdits = controlsFor(preferences, { margin: true, activity: true }).flatMap(control => {
  const ordered = control.choices.toSorted((a, b) => Number(a.id === control.selected) - Number(b.id === control.selected))
  assert(ordered.length > 1 && ordered.at(-1).id === control.selected)
  return ordered.map(choice => ({ section: control.section, key: control.key, ...choice }))
})
let preferenceSession
function preferenceStream() {
  preferenceSession = { saved: [], prefs: preferences }
  return listing(["margin", "activity"], controlledStream([{ ...snapshot, features: ["margin", "activity"], preferences }]))
}

function checkPreferences() {
  assert.deepEqual(preferenceSession.saved, preferenceEdits.map(edit => edit.change))
  preferenceSession = undefined
}

async function changePreferences(url) {
  const { browser, page } = await openHistory(url, ".row .body")
  try {
    for (const { section, key, change, label } of preferenceEdits) {
      const panel = await openSettings(page, section)
      const choice = panel.getByRole("radio", { name: label, exact: true })
      await savePreference(page, key, change[key], () => choice.click())
      assert.equal(await choice.getAttribute("aria-checked"), "true", key)
    }
    checkPreferences()
    return preferenceEdits
  } finally {
    await browser.close()
  }
}

function marginHistory() {
  const kinds = ["message", "join", "join", "join", "message", "topic", "part", "message"]
  const lines = kinds.map((kind, i) => ({
    ...messages[0], id: i + 1, ts: today + i, kind, nick: kind === "message" ? "maple" : "n" + (i + 1), text: kind === "message" ? "Line " + (i + 1) : "",
  }))
  let release
  const ready = new Promise((resolve) => { release = resolve })
  return async (req, res) => {
    if (req.url === "/advance") {
      release()
      return res.writeHead(204).end()
    }
    const older = new URL(req.url, "http://127.0.0.1").searchParams.has("before")
    if (older) await ready
    res.end(JSON.stringify({ head: lines.length, messages: older ? lines.slice(0, 3) : lines.slice(3), hasOlder: !older, hasNewer: false }))
  }
}

function marginStream() {
  const stream = controlledStream([{
    ...snapshot, head: 8, preferences: { revision: 1, statusMessages: "margin" },
    buffers: [{ ...snapshot.buffers[0], kind: "channel", name: "#test", readUpTo: 8, newest: 8, unread: 0 }],
  }])
  return (path, res) => path === "/api/events" && stream(path, res)
}

async function marginBar(url) {
  const { browser, page } = await openHistory(url, ".row .body")
  try {
    const bar = page.getByRole("group", { name: "Joins and leaves" })
    const read = async (count) => {
      const lines = bar.locator(".margin-lines > p")
      await page.waitForFunction(count => document.querySelectorAll(".margin-lines > p").length === count, count)
      return lines.allTextContents()
    }
    assert.equal(await page.locator(".row-event").count(), 1)
    const ring = () => bar.evaluate((node) => getComputedStyle(node).outlineStyle)
    await bar.focus()
    const newest = await read(1)
    await page.keyboard.press("ArrowUp")
    const older = await read(1)
    assert.equal(await ring(), "solid")
    assert.notDeepEqual(older, newest)
    await advance(url)
    const extended = await read(3)
    assert.equal(extended.at(-1), older[0])
    await page.keyboard.press("Escape")
    await read(0)
    const mark = await page.locator(".margin-marks").last().boundingBox()
    await page.mouse.move(mark.x + mark.width - 6, mark.y + mark.height / 2)
    assert.deepEqual(await read(1), newest)
    const looks = () => page.evaluate(() => {
      const opacity = (selector) => Array.from(new Set(Array.from(document.querySelectorAll(selector), (node) => getComputedStyle(node).opacity))).map(Number)
      return {
        chat: opacity(".timeline .row"),
        others: opacity(".margin-marks:not([data-held])"),
        held: opacity(".margin-marks[data-held]"),
        grown: Array.from(document.querySelectorAll(".margin-marks[data-held] > .margin-mark"), (node) => getComputedStyle(node).scale).filter((scale) => scale !== "none"),
        keys: Array.from(document.querySelectorAll(".margin-keys kbd"), (node) => node.textContent),
      }
    })
    await page.locator(".composer textarea").focus()
    const hovered = await looks()
    assert.deepEqual(hovered, { chat: [0.3], others: [0.3], held: [1], grown: [], keys: [] })
    const popup = await page.locator(".margin-callout").boundingBox()
    const inside = [popup.x + popup.width / 2, popup.y + popup.height / 2]
    const gap = [popup.x + popup.width + 6, 200]
    for (const point of [gap, inside, gap, inside]) {
      await page.mouse.move(...point)
      await page.waitForTimeout(100)
      assert.deepEqual(await read(1), newest)
      assert.deepEqual(await looks(), hovered)
    }
    await page.mouse.move(600, 200)
    await read(0)
    assert.deepEqual((await looks()).chat, [1])
    await page.mouse.move(...gap)
    await page.waitForTimeout(100)
    await read(0)
    await page.mouse.move(mark.x + mark.width - 6, mark.y + mark.height / 2)
    await read(1)
    await page.mouse.down()
    await page.mouse.up()
    assert(await bar.evaluate((node) => node === document.activeElement))
    assert.equal(await ring(), "none")
    const clicked = await looks()
    assert.deepEqual(clicked, { ...hovered, keys: ["↑", "↓", "Esc"] })
    assert(await page.evaluate(() =>
      document.querySelector(".margin-callout").getBoundingClientRect().bottom <= document.querySelector(".scroller").getBoundingClientRect().bottom))
    await page.mouse.click(...inside)
    assert.deepEqual(await read(1), newest)
    await page.mouse.move(600, 200)
    assert.deepEqual(await read(1), newest)
    const short = (await page.locator(".margin-callout").boundingBox()).height
    await page.emulateMedia({ reducedMotion: "no-preference" })
    await page.keyboard.press("ArrowUp")
    assert.deepEqual(await read(3), extended)
    const growing = await page.evaluate(() => {
      const motions = document.getAnimations()
      for (const motion of motions) {
        motion.pause()
        motion.currentTime = 0
      }
      const box = document.querySelector(".margin-callout").getBoundingClientRect()
      const keys = document.querySelector(".margin-keys").getBoundingClientRect()
      for (const motion of motions) motion.finish()
      return { height: box.height, below: box.bottom - keys.bottom }
    })
    assert(Math.abs(growing.height - short) < 1 && Math.abs(growing.below) < 3, JSON.stringify({ short, growing }))
    await page.emulateMedia({ reducedMotion: "reduce" })
    assert.equal(await ring(), "none")
    await page.mouse.move(mark.x + mark.width - 6, mark.y + mark.height / 2)
    assert.deepEqual(await read(3), extended)
    await page.mouse.down()
    await page.mouse.up()
    assert.deepEqual(await read(1), newest)
    await page.mouse.down()
    await page.mouse.up()
    await read(0)
    await page.mouse.down()
    await page.mouse.up()
    await read(1)
    await page.mouse.click(600, 200)
    await read(0)
    await page.evaluate(() => { document.querySelector(".timeline").style.maxBlockSize = "100px" })
    const track = page.locator(".scroll-track")
    const thumb = page.locator(".scroll-thumb")
    const scrollTop = () => page.locator(".scroller").evaluate((node) => node.scrollTop)
    const shows = (value) => page.waitForFunction((value) => document.querySelector(".scroll-track").hasAttribute("data-shown") === value, value)
    await shows(false)
    const lane = await track.evaluate((node) => {
      const { left, width } = node.getBoundingClientRect()
      const { top, bottom } = document.querySelector(".scroller").getBoundingClientRect()
      return { x: left + width / 2, top, bottom, rows: Math.max(...Array.from(document.querySelectorAll(".row"), (row) => row.getBoundingClientRect().right)) - left }
    })
    assert.equal(lane.rows, 0)
    await page.mouse.move(lane.x, lane.bottom - 20)
    await page.waitForTimeout(150)
    await shows(false)
    await page.mouse.wheel(0, -20)
    await shows(true)
    const rest = await thumb.boundingBox()
    assert(rest.y >= lane.top && rest.y + rest.height <= lane.bottom, JSON.stringify({ rest, lane }))
    const before = await scrollTop()
    await page.mouse.move(lane.x, rest.y + rest.height / 2)
    await page.mouse.down()
    await page.mouse.move(lane.x - 100, rest.y + rest.height / 2 - 10)
    await page.waitForFunction((before) => document.querySelector(".scroller").scrollTop < before, before)
    const moved = await thumb.boundingBox()
    assert(Math.abs(rest.y - moved.y - 10) < 2, JSON.stringify({ rest, moved }))
    await page.waitForTimeout(1000)
    await shows(true)
    await page.mouse.up()
    await shows(false)
    await page.evaluate(() => { document.querySelector(".timeline").style.maxBlockSize = "" })
    await page.evaluate(() => { document.querySelector(".timeline").style.inlineSize = "360px" })
    await page.mouse.move(0, 0)
    await read(0)
    const narrow = await page.locator(".margin-marks").last().boundingBox()
    await page.mouse.move(narrow.x + narrow.width - 6, narrow.y + narrow.height / 2)
    await read(1)
    assert(await page.evaluate(() =>
      document.querySelector(".margin-callout").getBoundingClientRect().left >= document.querySelector(".scroller").getBoundingClientRect().left))
    return { newest, older, extended, hovered, clicked }
  } finally {
    await browser.close()
  }
}

async function failedPreference(url) {
  const { browser, page } = await openHistory(url, ".row .body")
  try {
    const panel = await openSettings(page, "chat")
    await panel.getByRole("radio", { name: "Show each" }).click()
    const alert = panel.getByRole("alert").filter({ hasText: /./ })
    await alert.waitFor()
    const web = await alert.evaluate((node) => ({
      message: node.textContent, size: parseFloat(getComputedStyle(node).fontSize),
      gap: node.getBoundingClientRect().top + parseFloat(getComputedStyle(node).paddingTop) - node.previousElementSibling.getBoundingClientRect().bottom,
    }))
    assert.equal(await page.getByText(web.message, { exact: true }).count(), 1)
    await openSettings(page, "account")
    assert.equal(await panel.getByText(web.message).count(), 0)
    await openSettings(page, "interface")
    await alert.waitFor()
    await openSettings(page, "chat")
    const saved = page.waitForResponse((reply) => reply.url().endsWith("/api/preferences"))
    await panel.getByRole("radio", { name: "Hide", exact: true }).click()
    assert((await saved).ok())
    await alert.waitFor({ state: "hidden" })
    return web
  } finally {
    await browser.close()
  }
}

async function sessionNotice(url) {
  const { browser, page } = await openHistory(url, ".row .body")
  try {
    const field = page.locator(".composer textarea")
    await field.fill("still writing")
    const before = await field.boundingBox()
    await page.locator(".room", { hasText: "maple" }).first().click({ button: "right" })
    await page.getByRole("menuitem", { name: "Mute maple", exact: true }).click()
    const toast = page.locator("[data-sonner-toast]")
    await toast.waitFor()
    assert.deepEqual(await field.boundingBox(), before)
    assert.equal(await field.inputValue(), "still writing")
    const desktop = await measureNotice(toast)
    await page.setViewportSize({ width: 390, height: 800 })
    await page.locator(".panes").waitFor()
    return [desktop, await measureNotice(toast)]
  } finally {
    await browser.close()
  }
}

async function signOutOffline() {
  const old = createServer(serveActivity)
  const stop = async () => {
    const closed = once(old, "close")
    old.close()
    old.closeAllConnections()
    await closed
  }
  const listen = async () => {
    old.listen(0, "127.0.0.1")
    await once(old, "listening")
    return "http://127.0.0.1:" + old.address().port
  }
  try {
    const { browser, page } = await openHistory(await listen(), ".composer")
    try {
      const settings = await openSettings(page, "account")
      await stop()
      const logout = settings.getByRole("button", { name: "Sign out" })
      await logout.click()
      assert.equal(await settings.locator(".form-error[data-shown]").textContent(), "The server cannot be reached. You’re still signed in.")
      assert(await logout.isEnabled())
    } finally {
      await browser.close()
    }

    const original = await listen()
    const replies = [204, "timeout", 503, "timeout", 503, 204]
    const logoutStarted = Promise.withResolvers()
    let rotated = false
    let stream
    stageStream = (path, res) => {
      if (path === "/api/events") stream = res
      if (path === "/advance") {
        void stop().then(() => res.writeHead(204).end())
      } else if (path === "/api/auth/me") res.writeHead(401).end("{}")
      else if (path === "/api/auth/check-setup") res.end('{"setupRequired":false}')
      else if (path === "/api/auth/login") {
        res.setHeader("Set-Cookie", "session=fixture; Path=/; HttpOnly")
        res.end('{"username":"fox"}')
      } else if (path === "/api/auth/password") {
        if (rotated) {
          res.writeHead(401).end("{}")
          return true
        }
        void logoutStarted.promise.then(() => {
          res.setHeader("Set-Cookie", "session=rotated; Path=/; HttpOnly")
          res.end('{"username":"fox"}')
          rotated = true
        })
      } else if (path === "/api/auth/logout") {
        assert.equal(res.req.method, "POST")
        assert.equal(res.req.headers.cookie, "session=fixture")
        const reply = replies.shift()
        if (reply === "timeout") {
          stream.end()
          logoutStarted.resolve()
        } else res.writeHead(reply).end()
      } else return false
      return true
    }
    await checkNative("blabbrr-desktop", "tests::provider::sign_out_offline", {
      BLABBRR__DEMO_PORT: String(server.address().port), BLABBRR__URL: original,
    })
    assert.deepEqual(replies, [])
    assert(rotated)
  } finally {
    stageStream = undefined
    if (old.listening) await stop()
  }
}

async function run(test, read, steps, lines = messages, history) {
  const startStream = typeof steps === "function" ? steps : () => steps && controlledStream(steps)
  failure = history?.()
  historyLines = lines
  const port = server.address().port
  stageStream = startStream()
  settingsReads = 0
  const layout = await read("http://127.0.0.1:" + port)
  stageStream?.verify?.()
  stageStream = startStream()
  settingsReads = 0
  failure = history?.()
  if (relay) relay = relayHistory()
  await checkNative("blabbrr-desktop", "tests::" + test, {
    BLABBRR__DEMO_PORT: String(port), BLABBRR__DEMO_PASSWORD: "", BLABBRR__ACTIVITY: JSON.stringify(layout),
  })
  stageStream?.verify?.()
  stageStream = undefined
}

server.listen(0, "127.0.0.1")
await once(server, "listening")
try {
  const channel = { ...north, buffers: [{ ...north.buffers[0], kind: "channel", name: "#test" }, north.buffers[1]] }
  const wrapped = messages.map((line, i) => i % 3 === 2 || line.kind !== "message" ? line : {
    ...line, text: "This message should wrap to a different height when switching layouts. ".repeat(1 + i % 4) + line.text,
  })
  await signOutOffline()
  await run("passwords::refused_over_http", url => refusedPasswords(url, advance), passwordServer)
  await run("appearance_offer::returning_users", url => previousAppearance(url, advance), () => identityServer(snapshot))
  await run("appearance_sharing::one_look_for_every_device", url => sharedAppearance(url, advance), () => sharingServer(snapshot))
  await run("appearance_sharing::one_setting_for_one_device", url => appearanceScopes(url, advance), () => editingServer(snapshot))
  await run("passwordless_account", url => closedGate(url, "Sign-in is unavailable."), () => lockedOut("none"))
  await run("newer::sign_in", url => closedGate(url, "This server’s sign-in needs a newer version of blabbrr. Update or reload blabbrr."), () => lockedOut("passkey"))
  await run("newer::chat", newerServer, newerStream, newerLines)
  await run("provider_account", providerAccount, providerSession)
  await run("order_headers", orderHeaders, orderStream)
  await run("sidebar::scroll_headers", scrollHeaders, scrollingNetworks)
  await run("sidebar_read_network", readNetwork, networkStream)
  await run("sidebar::mixed_pins", mixedPins, pinnedStream)
  await run("sidebar::list_orders", listOrders, listStream)
  await run("sidebar::dragged_rooms", async url => draggedRooms(await openHistory(url, ".composer"), () => advance(url)), () => draggedStream(north, controlledStream))
  await run("sidebar::manage_chats", manageChats, chatStream)
  await run("sidebar::filter_chats", filterChats, filterStream)
  const phaseNetworks = {
    head,
    networks: [
      { id: 1, name: "ReadyNet", nick: "fox", phase: "ready", revision: 1 },
      { id: 2, name: "ProblemNet", nick: "fox", phase: "waiting", detail: "connection refused", revision: 1 },
      { id: 3, name: "DialNet", nick: "fox", phase: "connecting", revision: 1 },
      { id: 4, name: "AuthNet", nick: "fox", phase: "authenticating", revision: 1 },
      { id: 5, name: "JoinNet", nick: "fox", phase: "joining", revision: 1 },
      { id: 6, name: "OffNet", nick: "fox", phase: "stopped", detail: "Switched off", revision: 1 },
    ],
    buffers: [
      { id: 3, network: 1, kind: "query", name: "maple", readUpTo: head, newest: head, unread: 0, mentions: 0 },
    ],
  }
  await run("sidebar::network_problem_dots", networkProblemDots, [phaseNetworks, null])
  const marked = messages.slice()
  marked[77] = { ...marked[77], kind: "topic", text: "Topic" }
  marked[78] = { ...marked[78], highlight: true }
  for (const id of [83, 84]) {
    marked[id - 1] = { ...marked[id - 1], reply: { to: id - 4, nick: "maple", snippet: "Line " + (id - 4), certainty: "explicit" } }
  }
  delayed = (_, res) => {
    res.writeHead(400)
    res.end('{"error":"Not sent"}')
  }
  await run("message_highlights", messageHighlights, [north], marked.slice(-8))
  delayed = undefined
  await run("connection_warning", dropped, [snapshot, null, snapshot])
  await run("moving_panels", movingPanels, [channel], wrapped)
  const dm = { ...north.buffers[0], name: "CopperComet" }
  await run("sidebar::direct_names", directNames, [{ ...north, buffers: [dm] }, { ...dm, name: "Spruce" }],
    messages.map(line => line.id === head ? { ...line, text: "hey [coppercomet], hello Spruce" } : line))
  await run("sidebar::unread_badges", unreadBadges, badgeStream)
  await run("transfers::composer_transfers", composerTransfers, [{ ...north, buffers: [north.buffers[0], directRoom] }])
  assert.deepEqual(uploads, [])
  uploadLimit = 64 << 10
  let web
  await run("transfers::composer_uploads", async (url) => web = await composerUploads(url), () => uploadStream({ ...north, buffers: [north.buffers[0], directRoom] }))
  assert.deepEqual(uploads, web.requests)
  assert.deepEqual(cleaned.map(image => image.format), ["webp", "png", "webp", "png"])
  await checkDisplayP3(cleaned.splice(0))
  await syncedImages()
  uploadLimit = 0
  await run("mention_focus", mentionFocus, [channel])
  await run("chat_controls", chatControls, [channel])
  await run("chat_shadows", chatShadows, [{ ...channel, buffers: [{ ...snapshot.buffers[0], kind: "channel", name: "#test" }] }])
  roster = ranked
  const speakers = messages.map((line, i) => i < 72 ? line : {
    ...line, ...ranked[i % 6], self: i % 6 === 0, kind: i < 78 ? "message" : "action",
  })
  speakers[70] = { ...speakers[70], kind: "notice" }
  speakers[71] = { ...speakers[71], kind: "join", text: "" }
  speakers[77].via = "bot"
  await run("role_marks", roleMarks, [channel], speakers)
  roster = undefined
  delayed = delayedCommands()
  await run("draft_commands", draftCommands, [north])
  delayed = undefined
  const styled = messages.map(m => {
    if (m.id < 82) return m
    const style = [
      { text: m.id === 84 ? "> hello " : "hello ", bold: true },
      { text: "ash", underline: true, strike: true },
      { text: " and ", italic: true },
      { text: "birch", underline: true },
      { text: " code ", mono: true },
      { text: "end", strike: true, fg: "#772288" },
      { text: " " }, { text: "https://example.test/", bold: true },
    ]
    return { ...m, kind: m.id === 83 ? "action" : "message", style, text: style.map(span => span.text).join("") }
  })
  await run("styled_lines", styledLines, [channel], styled)
  roster = Array.from({ length: 16 }, (_, i) => ({ nick: "guest" + i }))
  const excerpt = messages.map((m) => m.id < 79 ? m : { ...m, nick: "elm" })
  Object.assign(excerpt[79], { nick: "pine", role: "op", via: "bridge", text: "🦀 海 hello" })
  Object.assign(excerpt[80], { nick: "pine", role: "op", via: "bridge" })
  Object.assign(excerpt[81], { nick: "oak", role: "voice", kind: "action", text: "waves" })
  excerpt[82].reply = { to: 7, nick: "maple", snippet: "Line 7", certainty: "explicit" }
  const linked = { ...channel, preferences: { revision: 1, linkPreviews: true } }
  await run("setup_link", setupLink, [channel])
  await run("channel_links", channelLinks, channelStream, channelMessages)
  await run("message_previews", messagePreviews, () => messagePreviewStream(linked), [
    ...messages.slice(0, -2),
    { ...messages.at(-2), text: "https://empty.test/page " + journal },
    { ...messages.at(-1), text: sharedLinks.join(" ") },
  ])
  await run("gifs::playback", gifPlayback, () => gifStream(channel), [
    ...messages.slice(0, -3),
    { ...messages.at(-3), text: wideGif },
    { ...messages.at(-2), text: gifLinks[0] },
    { ...messages.at(-1), text: gifLinks.join(" ") },
  ])
  await run("preview_bounds", previewBounds, () => previewStream(linked), previewMessages)
  await run("activate_links", activateLinks, [linked], messages.map(m => m.id === 84 ? { ...m, text: previewLink } : m))
  const arrivals = [85, 86].map((id) => ({ ...messages[83], id, text: "Line " + id, ts: today + id * 1000 }))
  await run("copy_feedback", copyFeedback, [channel, arrivals[0]])
  await run("copy_selection", copySelection, [channel], excerpt)
  const longName = "W".repeat(32)
  const longReply = messages.slice()
  longReply[83] = {
    ...longReply[83], nick: longName,
    reply: { to: 7, nick: longName, snippet: "A long snippet ".repeat(8), certainty: "explicit" },
  }
  await run("reply_styles", replyStyles, [north], longReply)
  await run("reply_keys", replyKeys, [channel])
  await run("blocked_replies", blockedReplies, () => blockedReplyStream(channel), messages.map(line => line.id === 83 ? { ...line, audienceUnknown: true } : line))
  roster = [{ nick: "ash", host: "chat.example.test" }]
  may = ["ban"]
  await run("recover_drafts", recoverDrafts, expiringSession)
  await run("recover_pending", recoverPending, interruptedSession)
  const unreadChannel = { ...channel, buffers: [{ ...channel.buffers[0], readUpTo: 2, unread: head - 2 }, channel.buffers[1]] }
  await run("device_permission", devicePermission, () => deviceStream(unreadChannel))
  await run("choice_keys", choiceKeys, [channel])
  may = []
  roster = undefined
  await run("read_mentions", readMentions, mentionHistory)
  await run("open_mention", openMention, openedMentions)
  await run("search_edits", searchEdits, [channel])
  await run("search_cleanup", searchCleanup, cleanupStream)
  const extraRooms = ["cedar", "elm"].map((name, i) => ({ ...north.buffers[1], id: i + 5, name }))
  await run("swatch_styles", swatchStyles, [north])
  await run("accent_choices", accentChoices, [north])
  await run("fonts::chat_fonts", (url) => measureChatFonts(url, openHistory), [north], fontLines(messages))
  await run("jump_actions", jumpActions, () => menuRequests(controlledStream([channel]), [
    ["/api/buffers/4/read", { upTo: head, readVersion: 0 }, { buffer: 4, readUpTo: head, unread: 0, mentions: 0 }],
  ]))
  await run("resizing_jump", resizingJump, [channel])
  await run("dialog_keys", dialogKeys, [{ ...channel, buffers: [...channel.buffers, ...extraRooms] }])
  await run("editing_topic", editingTopic, [channel])
  relay = relayHistory()
  await run("change_relay_on_author", measureRelay)
  relay = undefined
  await run("empty_stage", welcome, [null, { head: 0, networks: [], buffers: [] }, { ...snapshot, buffers: [] }])
  await run("confirmed_send", confirmedSend, lostAcknowledgement)
  await run("preview_exceptions", previewChoices, [choices])
  checkResets()
  await run("change_preferences", changePreferences, preferenceStream)
  checkPreferences()
  await run("margin_bar", marginBar, marginStream, messages, marginHistory)
  await run("failed_preference", failedPreference)
  await run("session_notice", sessionNotice)
  await run("activity_with_history", measure)
  const unreadLines = messages.filter(line => line.id !== 35).map(line =>
    [29, 30, 31, 32, 49, 50, 51].includes(line.id) ? { ...line, kind: "join", text: "" } :
      line.id === 23 ? { ...line, text: "A long message that wraps. ".repeat(200) } : line)
  await run("unread_landings", unreadLandings, unreadHistory, unreadLines)
  const replies = messages.slice()
  for (const [id, to] of [[84, 80], [83, 43]]) {
    replies[id - 1] = { ...messages[id - 1], reply: { to, nick: "maple", snippet: "Line " + to, certainty: "explicit" } }
  }
  await run("return_to_start", returnToStart, [north])
  await run("follow_replies", followReplies, [north, ...arrivals], replies)
  await run("transfers::history_selection", historySelection, undefined, messages, replyHistory)
  await run("jump_while_paging", jumpWhilePaging, undefined, messages, () => replyHistory(true))
  await run("history_retries", retries, undefined, messages, failingHistory)
  await run("past_hidden_joins", pastHiddenJoins, () => hiddenJoins(channel))
  await run("read_before_joins", readBeforeJoins, () => talkAfterJoins(channel))
  await run("sparse_history", url => scrollSparseHistory(url, false, 5000), () => sparseHistory(channel, "hidden", 24, 5000))
  await run("grouped_history", url => scrollSparseHistory(url, true), () => sparseHistory(channel, "grouped"))
  await run("empty_history", url => scrollSparseHistory(url, false, 8802), () => sparseHistory(channel, "hidden", 0, 8802))
  for (const test of ["paging_from_history_notice", "paging_from_reply"]) {
    failure = replyHistory()
    await checkNative("blabbrr-desktop", "tests::" + test, {
      BLABBRR__DEMO_PORT: String(server.address().port), BLABBRR__DEMO_PASSWORD: "",
    })
  }
} finally {
  server.close()
  server.closeAllConnections()
}
