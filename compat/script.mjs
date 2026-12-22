import assert from "node:assert/strict"
import { once } from "node:events"
import { connect } from "node:net"
import { createInterface } from "node:readline"
import { Readable } from "node:stream"
import { setTimeout as sleep } from "node:timers/promises"

import { createSession } from "@/core/session"
import { messagesOf } from "@/core/timeline"
import { createApi, openStream } from "@/core/transport"
import { fetchEventSource } from "@/native"

import compat from "../internal/compat/compat.json"

const build = { version: process.env.BLABBRR__VERSION, minimumServerVersion: compat.minimumServerVersion }
const account = { username: "silt", password: "correct horse battery" }
const channel = "#script"
const chatter = 130
const stepLimitMs = 15_000

async function until(test, step) {
  const deadline = Date.now() + stepLimitMs
  for (;;) {
    const value = await test()
    if (value) return value
    assert(Date.now() < deadline, "Gave up waiting for " + step)
    await sleep(20)
  }
}

function kindOf(value) {
  if (value === null) return "null"
  return Array.isArray(value) ? "array" : typeof value
}

function recorder() {
  const answers = {}
  const objects = {}
  const note = (fields, path, kind) => {
    const kinds = fields[path] ??= []
    if (!kinds.includes(kind)) kinds.push(kind)
  }
  const add = (name, value, path) => {
    const fields = answers[name] ??= {}
    const kind = kindOf(value)
    note(fields, path, kind)
    if (kind === "array") for (const entry of value) add(name, entry, path + "[]")
    if (kind !== "object") return
    const keys = Object.keys(value).map((key) => /^\d+$/.test(key) ? "*" : key)
    const known = (objects[name] ??= {})[path]
    for (const key of known ?? []) if (!keys.includes(key)) note(fields, path + "." + key, "missing")
    for (const key of keys) if (known && !known.has(key)) note(fields, path + "." + key, "missing")
    objects[name][path] = new Set([...known ?? [], ...keys])
    for (const [index, entry] of Object.values(value).entries()) add(name, entry, path + "." + keys[index])
  }
  return { answers, record: (name, value) => add(name, value, "") }
}

function watched(api, failures) {
  return Object.fromEntries(Object.entries(api).map(([name, method]) => [name, (...args) => {
    const result = method(...args)
    if (result instanceof Promise) result.catch((error) => {
      const expected = error.failure === "offline" || (name === "me" && error.failure === "unauthorized")
      if (error.failure && !expected) failures.push(name + ": " + error.message)
    })
    return result
  }]))
}

async function readEvents(body, record) {
  let type = "message"
  let text = ""
  for await (const line of createInterface({ input: Readable.fromWeb(body) })) {
    if (line.startsWith("event:")) type = line.slice(6).trim()
    else if (line.startsWith("data:")) text += line.slice(5)
    else if (line === "") {
      if (text) record("event " + type, JSON.parse(text))
      type = "message"
      text = ""
    }
  }
}

function network(record, failures) {
  const jar = new Map()
  const streams = []
  let connected = true
  const request = async (input, init = {}) => {
    const url = new URL(input)
    const headers = new Headers(init.headers)
    headers.set("Blabbrr-Client", "rune/" + build.version)
    if (jar.size) headers.set("Cookie", [...jar].map((pair) => pair.join("=")).join("; "))
    const response = await fetch(url, { ...init, headers })
    for (const cookie of response.headers.getSetCookie()) {
      const [, name, value] = /^([^=]+)=([^;]*)/.exec(cookie)
      if (value) jar.set(name, value)
      else jar.delete(name)
    }
    return { url, response }
  }
  const recorded = async (input, init = {}) => {
    if (!connected) throw new TypeError("The script is offline")
    const { url, response } = await request(input, init)
    const query = [...url.searchParams.keys()].sort().join("&")
    const name = (init.method ?? "GET") + " " + url.pathname.replace(/\/\d+(?=\/|$)/g, "/*") + (query && "?" + query) + " " + response.status
    if (response.headers.get("Content-Type")?.startsWith("text/event-stream")) {
      streams.push(url.search)
      const [body, copy] = response.body.tee()
      readEvents(copy, record).catch((error) => { if (error.name !== "AbortError") failures.push(error.message) })
      return new Response(body, response)
    }
    const text = await response.text()
    record(name, text ? JSON.parse(text) : null)
    return new Response(text || null, response)
  }
  return { streams, connect: (online) => { connected = online }, fetch: recorded, unrecorded: request }
}

async function neighbour(nick, address) {
  const [host, port] = address.split(":")
  const socket = connect(Number(port), host)
  await once(socket, "connect")
  const send = (line) => socket.write(line + "\r\n")
  const heard = []
  createInterface({ input: socket }).on("line", (line) => {
    heard.push(line)
    if (line.startsWith("PING")) send(line.replace("PING", "PONG"))
  })
  const answered = (code) => until(() => heard.some((line) => line.split(" ")[1] === code), "the simulator to answer " + nick + " with " + code)
  send("NICK " + nick)
  send("USER " + nick + " 0 * :" + nick)
  await answered("001")
  send("JOIN " + channel)
  await answered("366")
  return { say: (text, target = channel) => send("PRIVMSG " + target + " :" + text), close: () => socket.destroy() }
}

export async function play({ root, irc }) {
  const { answers, record } = recorder()
  const unreadable = []
  const wire = network(record, unreadable)
  const warn = console.warn
  console.warn = (...parts) => unreadable.push(parts.join(" "))
  const refused = () => Object.keys(answers).filter((name) => / [45]\d\d$/.test(name) && name !== "GET /api/auth/me 401")
  const alerts = []
  let wake
  const platform = {
    open: fetchEventSource(root, wire.fetch),
    visible: () => true,
    onShow: () => () => {},
    onNetworkChange: (listener) => { wake = listener; return () => {} },
  }
  const start = () => {
    const api = watched(createApi({ root, fetch: wire.fetch }), unreadable)
    const session = createSession({
      api, build,
      uploadDevice: { site: root + "/", approval: () => false },
      openStream: (handlers) => openStream({ ...handlers, onNotification: (alert) => alerts.push(alert) }, platform),
    })
    session.start()
    return { api, session }
  }
  let { api, session } = start()
  let peer
  const state = () => session.getState()
  const live = () => until(() => {
    assert.equal(state().outdated, null, "The client and the server turned each other away: " + JSON.stringify(state().outdated))
    return state().auth === "open" && state().link === "live" && state().synced
  }, "the first snapshot")
  const room = () => state().buffers.find((buffer) => buffer.name === channel)
  const lines = () => {
    const timeline = room() && state().timelines.get(room().id)
    return timeline?.status === "ready" ? messagesOf(timeline) : []
  }
  const line = (text, step) => until(() => lines().find((message) => message.text === text), step)

  try {
    await until(() => state().auth === "setup", "a server without an account")
    await session.setUp({ ...account, lasting: true })
    await live()
    await session.signOut()
    await until(() => state().auth === "locked", "the sign-in form")
    await session.signIn({ ...account, rememberMe: true, lasting: true })
    await live()

    await session.addNetwork({
      preset: "custom", name: "Script", values: { nick: "silt" }, secrets: {}, joinAnnounce: false,
      address: irc, tls: false, channels: [channel],
    })
    await until(() => state().networks[0]?.phase === "ready" && room() && !room().closed, "the channel")
    peer = await neighbour("zeph", irc)
    for (let count = 1; count <= chatter; count++) peer.say("line " + count)
    session.open(room().id)
    await line("line " + chatter, "the lines of a neighbour")

    session.stop()
    ;({ api, session } = start())
    await live()
    assert(await api.serverVersion(), "The server did not report its version")
    session.open(room().id)
    await line("line " + chatter, "the newest page")
    assert(!lines().some((message) => message.text === "line 1"), "The first page already holds every line, so paging proves nothing")
    session.pageOnce(room().id, "older")
    const first = await line("line 1", "the earlier page")
    session.follow(room().id, true)

    session.send(room().id, { text: "a needle in the haystack", quote: "never" })
    const sent = await until(() => lines().find((message) => message.text === "a needle in the haystack" && message.self), "the server's copy of a sent line")
    session.send(room().id, { text: "an answer", quote: "never", replyTo: { to: first.id, nick: first.nick, snippet: first.text } })
    await until(() => lines().some((message) => message.reply?.to === first.id && message.self), "the server's copy of a reply")
    peer.say("silt: did you find it?")
    await until(() => alerts.length, "the alert for a mention")
    peer.say("only for you", "silt")
    await until(() => state().buffers.find((buffer) => buffer.kind === "query"), "a private conversation")

    await until(() => room().readUpTo >= sent.id && answers["PUT /api/buffers/*/read 200"], "the read marker")
    const { hits } = await api.search("needle", room().id, null)
    assert.deepEqual(hits.map((hit) => hit.id), [sent.id], "Search did not find the sent line")

    const emoticons = !state().preferences.emoticons
    session.changePreferences({ emoticons })
    await until(() => state().savedPreferences.emoticons === emoticons, "the saved preference")
    assert.equal(state().preferencesProblem, null)
    await until(() => answers["event preferences"], "the event for the saved preference")

    wire.connect(false)
    wake()
    await until(() => state().link !== "live", "the connection to drop")
    peer.say("said while you were away")
    await until(async () => {
      const { response } = await wire.unrecorded(root + "/api/buffers/" + room().id + "/messages?limit=5")
      return (await response.json()).messages.some((message) => message.text === "said while you were away")
    }, "the server to hear a line on its own")
    session.send(room().id, { text: "written offline", quote: "never" })
    wire.connect(true)
    wake()
    await line("said while you were away", "the missed line")
    await until(() => lines().some((message) => message.text === "written offline" && message.self), "the line that waited for the reconnect")
    await live()
    assert.match(wire.streams.at(-1), /[?&]after=\d+/, "The reconnect started over instead of resuming")
    assert.equal(state().savedPreferences.emoticons, emoticons, "The reconnect lost the saved preference")

    assert.deepEqual(refused(), [], "The server turned a request down")
    assert.deepEqual(unreadable, [], "The client hid a failure")
    await session.signOut()
    return answers
  } catch (error) {
    error.message += [...new Set([...refused().map((name) => "The server answered " + name), ...unreadable])].map((text) => "\n  " + text).join("")
    throw error
  } finally {
    session.stop()
    peer?.close()
    console.warn = warn
  }
}
